package main

import (
	"os/exec"
	"slices"
	"strconv"
	"time"

	tea "charm.land/bubbletea/v2"

	"magicos/internal/layouts"
	"magicos/internal/theme"
)

// Сообщения.
type (
	// kbdMsg — sway сообщил о смене раскладки.
	kbdMsg struct {
		k  swayKeyboard
		ch <-chan swayEvent
	}
	// appliedMsg — команда sway выполнена (k — раскладки после неё).
	appliedMsg struct {
		undo *undo // не nil — ничего не изменилось: вернуть, как было
		err  error
		k    swayKeyboard
		kerr error
	}
	// undo — что было до изменения, от которого отказался sway.
	undo struct {
		ls     []layout
		cursor int
		radial bool
	}
	pulseMsg time.Time
)

type model struct {
	cat []layout // все раскладки xkeyboard-config
	ls  []layout // свои раскладки, по порядку
	// active — какая из ls включена; -1 — неизвестно.
	active int
	names  []string // те же раскладки, как их называет sway

	cursor  int             // -1 — строка radial menu, иначе номер раскладки
	radial  bool            // смена раскладки круговым меню
	infield bool            // подпись раскладки прямо в поле ввода
	ask     int             // строка с вопросом «remove?»; -1 — вопроса нет
	add     *layouts.Picker // поиск «add layout»; nil — закрыт
	busy    bool            // sway выполняет команду

	status string // строка под списком
	isErr  bool   // status — ошибка

	st       theme.Styles
	width    int
	height   int
	now      time.Time
	ticking  bool
	help     bool // h зажата
	releases bool // терминал сообщает об отпускании клавиш
	quit     bool
	events   <-chan swayEvent
}

// Строки настроек над списком: курсор на них — отрицательный.
const (
	rowRadial  = -2 // radial menu
	rowInfield = -1 // in-field hint
)

func newModel(cat, ls []layout, k swayKeyboard, radial, infield bool, events <-chan swayEvent) model {
	m := model{
		cat: cat, ls: ls, active: -1, radial: radial, infield: infield, ask: -1,
		st: theme.New(), events: events, now: time.Now(),
	}
	m.sync(k)
	m.cursor = max(m.active, 0)
	if len(ls) == 0 {
		m.cursor = rowRadial
	}
	return m
}

// sync берёт у sway, какая раскладка включена. Если раскладок у sway
// столько же, сколько в списке, номер совпадает с нашим.
func (m *model) sync(k swayKeyboard) {
	m.active, m.names = -1, k.Names
	if len(k.Names) == len(m.ls) && k.Active >= 0 && k.Active < len(m.ls) {
		m.active = k.Active
	}
}

// wait — ждать следующего сообщения sway о раскладке.
func wait(ch <-chan swayEvent) tea.Cmd {
	if ch == nil {
		return nil
	}
	return func() tea.Msg {
		for ev := range ch {
			if k, ok := ev.keyboard(); ok {
				return kbdMsg{k, ch}
			}
		}
		return nil // sway закрыл поток: дальше без слежения
	}
}

func pulse() tea.Cmd {
	return tea.Every(theme.PulseFrame, func(t time.Time) tea.Msg { return pulseMsg(t) })
}

// animating — есть ли что-то мигающее: идёт команда или открыт поиск
// (место ввода гаснет раз в секунду).
func (m model) animating() bool { return m.busy || m.add != nil }

// tick запускает мигание, если оно нужно и ещё не идёт.
func (m *model) tick() tea.Cmd {
	if m.ticking || !m.animating() {
		return nil
	}
	m.ticking, m.now = true, time.Now()
	return pulse()
}

func (m model) Init() tea.Cmd {
	return tea.Batch(tea.RequestBackgroundColor, wait(m.events))
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.BackgroundColorMsg:
		m.st = theme.ForBackground(msg.Color)

	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height

	case tea.KeyboardEnhancementsMsg:
		m.releases = msg.SupportsEventTypes()

	case pulseMsg:
		m.now = time.Time(msg)
		if !m.animating() {
			m.ticking = false
			return m, nil
		}
		return m, pulse()

	case kbdMsg:
		// Пока идёт своя команда, промежуточные раскладки не в счёт; с другими
		// именами — не та клавиатура (экранная, удалённый доступ).
		if !m.busy && slices.Equal(msg.k.Names, m.names) {
			m.sync(msg.k)
		}
		return m, wait(msg.ch)

	case appliedMsg:
		m.busy = false
		if u := msg.undo; u != nil {
			m.ls, m.cursor, m.radial = u.ls, u.cursor, u.radial
		}
		if msg.err != nil {
			m.status, m.isErr = msg.err.Error(), true
		}
		if msg.kerr == nil {
			m.sync(msg.k)
		}

	case tea.KeyReleaseMsg:
		if m.help && m.releases && theme.Key(tea.KeyPressMsg(msg)) == "h" {
			m.help = false
		}

	case tea.PasteMsg:
		if m.add != nil {
			m.status, m.isErr = "", false
			if !m.add.Paste(msg.Content) {
				m.status, m.isErr = "too long", true
			}
		}

	case tea.KeyPressMsg:
		return m.key(msg)
	}
	return m, nil
}

func (m model) key(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	k := theme.Key(msg)
	if k == "ctrl+c" {
		return m.exit()
	}
	m.status, m.isErr = "", false
	if m.add != nil {
		return m.pickKey(msg, k)
	}
	if k == "backspace" {
		k = "esc" // вне текстовых полей Backspace — то же, что Esc
	}

	// Вопрос «remove?» подтверждает только Enter; повторное X ничего не
	// меняет, любая другая клавиша снимает вопрос.
	if m.ask >= 0 {
		ask := m.ask
		switch k {
		case "x":
			return m, nil
		case "enter":
			m.ask = -1
			return m.remove(ask)
		}
		m.ask = -1
		if k == "esc" {
			return m, nil
		}
	}

	switch k {
	case "esc", "q":
		return m.exit()
	case "h":
		m.help = !m.help || m.releases // без сообщений об отпускании — переключатель
	case "up", "k":
		m.cursor = max(m.cursor-1, rowRadial)
	case "down", "j":
		m.cursor = min(m.cursor+1, len(m.ls)-1)
	case "enter":
		switch m.cursor {
		case rowRadial:
			return m.setRadial(!m.radial)
		case rowInfield:
			return m.setInfield(!m.infield)
		}
		return m.switchTo(m.cursor)
	case "left", "right":
		switch m.cursor { // ← off, → on: как кнопки стоят
		case rowRadial:
			return m.setRadial(k == "right")
		case rowInfield:
			return m.setInfield(k == "right")
		}
	case "x":
		if m.cursor >= 0 && len(m.ls) > 1 && !m.busy {
			m.ask = m.cursor
		}
	case "a":
		if !m.canAdd() {
			m.status = strconv.Itoa(MaxLayouts) + " layouts max"
			return m, nil
		}
		if !known(m.ls) {
			m.status, m.isErr = errUnknown.Error(), true
			return m, nil
		}
		if !m.busy {
			m.add = layouts.NewPicker(time.Now())
			return m, m.tick()
		}
	case "alt+up":
		return m.reorder(-1)
	case "alt+down":
		return m.reorder(+1)
	}
	return m, nil
}

// setRadial — включить или выключить смену раскладки круговым меню
// и сохранить. Не сохранилось — остаётся как было.
func (m model) setRadial(on bool) (tea.Model, tea.Cmd) {
	if on == m.radial || m.busy {
		return m, nil
	}
	if !known(m.ls) {
		m.status, m.isErr = errUnknown.Error(), true
		return m, nil
	}
	was := m.undo()
	m.radial, m.busy = on, true
	ls := m.ls
	return m, tea.Batch(m.tick(), func() tea.Msg {
		var msg appliedMsg
		if msg.err = applyRadial(ls, on); msg.err != nil {
			msg.undo = &was
		} else if on {
			msg.err = startShell()
		}
		msg.k, msg.kerr = readSway(ls)
		return msg
	})
}

// applyRadial — win+space открывает меню или включает следующую раскладку:
// сначала sway, и только если он принял, — в файлы. Не вышло — всё, как было.
func applyRadial(ls []layout, on bool) error {
	err := bindWinSpace(on)
	if err == nil {
		err = saveLayouts(ls, on)
	}
	if err == nil {
		if err = saveFlag(RadialFile, on); err != nil {
			saveLayouts(ls, !on)
		}
	}
	if err != nil {
		bindWinSpace(!on)
	}
	return err
}

// bindWinSpace — сочетание win+space в sway сейчас, без файлов.
func bindWinSpace(radial bool) error {
	err := swaymsg(winSpace(radial)...)
	if err == nil && !radial {
		swaymsg(unbindRelease) // ошибка — его и не было
	}
	return err
}

// startShell — меню рисует графический слой: не запущен — запустить.
// Переменная — для тестов.
var startShell = func() error {
	return exec.Command("systemctl", "--user", "start", "--no-block", ShellUnit).Run()
}

// undo — как сейчас: чтобы вернуть, если sway откажет.
func (m model) undo() undo { return undo{m.ls, m.cursor, m.radial} }

// setInfield — включить или выключить подпись раскладки прямо в поле.
// Помощника (layouttool --indicator) запускает и останавливает quickshell,
// следя за файлом настройки.
func (m model) setInfield(on bool) (tea.Model, tea.Cmd) {
	if on == m.infield {
		return m, nil
	}
	if err := saveFlag(InfieldFile, on); err != nil {
		m.status, m.isErr = err.Error(), true
		return m, nil
	}
	m.infield = on
	return m, nil
}

// pickKey — клавиши при открытом поиске раскладки (layouts.Picker).
func (m model) pickKey(msg tea.KeyPressMsg, k string) (tea.Model, tea.Cmd) {
	l, picked, done := m.add.Key(msg, k, m.candidates())
	if done {
		m.add = nil
	}
	if !picked {
		return m, nil
	}
	next := append(slices.Clone(m.ls), l)
	return m.apply(next, len(next)-1)
}

// candidates — раскладки для добавления: каких ещё нет в списке и
// которые подходят под поиск.
func (m model) candidates() []layout {
	if m.add == nil {
		return layouts.NewPicker(time.Time{}).Candidates(m.cat, m.ls)
	}
	return m.add.Candidates(m.cat, m.ls)
}

// switchTo включает раскладку i — сразу, без вопроса.
func (m model) switchTo(i int) (tea.Model, tea.Cmd) {
	if m.busy || i == m.active {
		return m, nil
	}
	m.busy = true
	ls := m.ls
	return m, tea.Batch(m.tick(), func() tea.Msg {
		err := swaymsg(switchCmd(i))
		k, kerr := readSway(ls)
		return appliedMsg{err: err, k: k, kerr: kerr}
	})
}

// remove убирает раскладку i (после вопроса и Enter). Последнюю убрать
// нельзя: без раскладки клавиатура не печатает.
func (m model) remove(i int) (tea.Model, tea.Cmd) {
	if i < 0 || i >= len(m.ls) || len(m.ls) < 2 {
		return m, nil
	}
	next := slices.Delete(slices.Clone(m.ls), i, i+1)
	return m.apply(next, min(m.cursor, len(next)-1))
}

// reorder сдвигает выбранную раскладку вверх или вниз. Порядок — это и
// порядок переключения, а первая включается при входе.
func (m model) reorder(dir int) (tea.Model, tea.Cmd) {
	j := m.cursor + dir
	if m.cursor < 0 || j < 0 || j >= len(m.ls) {
		return m, nil
	}
	next := slices.Clone(m.ls)
	next[m.cursor], next[j] = next[j], next[m.cursor]
	return m.apply(next, j)
}

// apply ставит новый список раскладок (выбор — на строке cursor): сначала
// sway, и только если он принял, — в файл. Включённой остаётся та же
// раскладка, если она есть. Пока идёт прошлая команда — ничего не меняет.
func (m model) apply(next []layout, cursor int) (tea.Model, tea.Cmd) {
	if m.busy {
		return m, nil
	}
	if !known(next) {
		m.status, m.isErr = errUnknown.Error(), true
		return m, nil
	}
	active := 0
	if m.active >= 0 {
		for i, l := range next {
			if l.ID() == m.ls[m.active].ID() {
				active = i
			}
		}
	}
	was, wasActive := m.undo(), m.active
	m.ls, m.cursor, m.busy = next, cursor, true
	return m, tea.Batch(m.tick(), func() tea.Msg {
		msg := appliedMsg{err: setLayouts(next, active, was.ls, wasActive)}
		if msg.err != nil {
			msg.undo = &was // sway не принял — ничего не изменилось
			msg.k, msg.kerr = readSway(was.ls)
			return msg
		}
		msg.err = saveLayouts(next, was.radial) // sway уже с новым списком: его и показываем
		msg.k, msg.kerr = readSway(next)
		return msg
	})
}

func (m model) exit() (tea.Model, tea.Cmd) {
	m.quit = true
	return m, tea.Quit
}
