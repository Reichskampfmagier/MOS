package main

import (
	"errors"
	"slices"
	"time"

	tea "charm.land/bubbletea/v2"

	"mos/internal/disktool"
	"mos/internal/polkit"
	"mos/internal/theme"
)

// Вкладки.
type tab int

const (
	tabSummary tab = iota
	tabAuto
	tabManual
	nTabs
)

var tabNames = [nTabs]string{"summary", "auto-clean", "manual-clean"}

// volumes — разделы /home и /; shared — один на двоих.
type volumes struct {
	home, root disktool.Volume
	shared     bool
}

// backend — система: в тестах — подставная.
type backend interface {
	volumes() (volumes, error)
	usage(volumes) (home, root disktool.Usage)
	items() (home, root []disktool.Item)
	autoHome() (disktool.Auto, error)
	autoRoot() (disktool.Auto, error)
	saveHome(change func(*disktool.Auto)) error
	saveRoot(what autoKind, value int) error // спрашивает пароль
	// clean очищает строки: системные — вместе, с одним паролем, строки
	// /home — по одной.
	clean(items []disktool.Item) (freed int64, err error)
	nextAuth() polkit.Request
}

// errCanceled — от пароля отказались: очистка не начинается вовсе.
var errCanceled = errors.New("canceled")

type (
	pulseMsg   time.Time
	volumesMsg struct {
		v   volumes
		err error
	}
	usageMsg struct {
		gen        int
		home, root disktool.Usage
	}
	itemsMsg struct {
		gen        int
		home, root []disktool.Item
	}
	autoMsg struct {
		home, root disktool.Auto
		err        error
	}
	savedMsg struct{ err error }
	// cleanedMsg — очищен первый шаг из steps.
	cleanedMsg struct {
		freed int64
		err   error
	}
	authRequestMsg struct{ req polkit.Request }
	authResultMsg  struct {
		req polkit.Request
		err error
	}
	authGoneMsg struct{ req polkit.Request }
)

type model struct {
	b   backend
	st  theme.Styles
	now time.Time

	tab    tab
	cursor int

	vols           volumes
	known          bool // место на разделах прочитано
	usageHome      disktool.Usage
	usageRoot      disktool.Usage
	counted        bool // сводка посчитана
	itemsHome      []disktool.Item
	itemsRoot      []disktool.Item
	listed         bool // список очистки готов
	stale          bool // после очистки список ещё не пересчитан: отметить и запустить нельзя
	gen            int  // номер подсчёта: ответ прошлого — уже старый
	autoHome       disktool.Auto
	autoRoot       disktool.Auto
	marked         map[string]bool // отмеченные строки очистки (Item.Key)
	choosing       bool            // выбирается значение строки автоочистки
	choice         int
	picked         time.Time
	saving         bool
	unlocked       bool              // строка clear открыта: Enter запустит
	steps          [][]disktool.Item // очистка идёт: что осталось, первое — сейчас
	freed          int64
	cleaned        bool // очистка кончилась: показать, сколько освободили
	leaving        bool // выйти, когда очистка кончится
	auth           *authField
	err, bad       string // действие не удалось; место не прочиталось
	help, releases bool
	quit, ticking  bool
	width, height  int
	pics           [2]*theme.Pics // миниатюры: /home и /
}

// picID — номера картинок в терминале: у каждой миниатюры свой ряд.
const picID = 0x10C600

func newModel(b backend) model {
	return model{b: b, st: theme.New(), now: time.Now(), marked: map[string]bool{}, pics: [2]*theme.Pics{theme.NewPics(picID), theme.NewPics(picID + 0x1000)}}
}

func (m model) Init() tea.Cmd {
	b := m.b
	return tea.Batch(tea.RequestBackgroundColor, m.readVolumes(), m.waitAuth(), func() tea.Msg {
		h, err := b.autoHome()
		r, rerr := b.autoRoot()
		return autoMsg{h, r, errors.Join(err, rerr)}
	})
}

func (m model) readVolumes() tea.Cmd {
	b := m.b
	return func() tea.Msg { v, err := b.volumes(); return volumesMsg{v, err} }
}

// count — посчитать, чем занято и что очистить: в фоне, по очереди видно.
func (m model) count() tea.Cmd {
	b, v, gen := m.b, m.vols, m.gen
	return tea.Batch(
		func() tea.Msg { h, r := b.usage(v); return usageMsg{gen, h, r} },
		func() tea.Msg { h, r := b.items(); return itemsMsg{gen, h, r} },
	)
}

func (m model) waitAuth() tea.Cmd {
	b := m.b
	return func() tea.Msg { return authRequestMsg{b.nextAuth()} }
}

// cleaning — очистка идёт.
func (m model) cleaning() bool { return len(m.steps) > 0 }

func (m *model) tick() tea.Cmd {
	if m.ticking || !(m.cleaning() || m.choosing || m.auth != nil) {
		return nil
	}
	m.ticking = true
	return tea.Every(theme.PulseFrame, func(t time.Time) tea.Msg { return pulseMsg(t) })
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	m, cmd := m.update(msg)
	if m.quit {
		return m, cmd
	}
	cmds := []tea.Cmd{cmd, m.tick()}
	for i, spec := range m.picSpecs() {
		cmds = append(cmds, m.pics[i].Sync([]theme.PicSpec{spec}))
	}
	return m, tea.Batch(cmds...)
}

func (m model) update(msg tea.Msg) (model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.BackgroundColorMsg:
		m.st = theme.ForBackground(msg.Color)
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		for _, p := range m.pics {
			p.Reset() // прежняя картинка — другого размера
		}
	case tea.KeyboardEnhancementsMsg:
		m.releases = msg.SupportsEventTypes()
	case tea.RawMsg:
		for _, p := range m.pics {
			p.Delivered(msg)
		}
	case pulseMsg:
		m.now, m.ticking = time.Time(msg), false
	case volumesMsg:
		if msg.err != nil {
			m.bad = msg.err.Error()
			return m, nil
		}
		m.vols, m.known, m.bad = msg.v, true, ""
		m.gen++
		return m, m.count()
	case usageMsg:
		if msg.gen == m.gen {
			m.usageHome, m.usageRoot, m.counted = msg.home, msg.root, true
		}
	case itemsMsg:
		if msg.gen == m.gen {
			m.setItems(msg.home, msg.root)
		}
	case autoMsg:
		m.autoHome, m.autoRoot = msg.home, msg.root
		if msg.err != nil {
			m.err = msg.err.Error()
		}
	case savedMsg:
		m.saving = false
		if msg.err != nil && !errors.Is(msg.err, errCanceled) {
			m.err = msg.err.Error()
		}
		b := m.b
		return m, func() tea.Msg {
			h, err := b.autoHome()
			r, rerr := b.autoRoot()
			return autoMsg{h, r, errors.Join(err, rerr)}
		}
	case cleanedMsg:
		return m.stepDone(msg)
	case authRequestMsg:
		if (m.saving || m.cleaning()) && m.auth == nil {
			m.auth = newAuth(msg.req)
			return m, tea.Batch(m.waitAuth(), m.auth.watch())
		}
		go msg.req.Cancel() // пароль сейчас никто не ждёт — отказ
		return m, m.waitAuth()
	case authGoneMsg:
		if m.auth.of(msg.req) {
			m.clearAuth()
		}
	case authResultMsg:
		if a := m.auth; a.of(msg.req) {
			a.checking, a.picked = false, time.Now()
			if msg.err != nil && !errors.Is(msg.err, polkit.ErrCanceled) {
				a.err = msg.err.Error()
			}
		}
	case tea.PasteMsg:
		if a := m.auth; a != nil && !a.checking {
			a.paste(msg.Content)
		}
	case tea.KeyReleaseMsg:
		if m.help && m.releases && theme.Key(tea.KeyPressMsg(msg)) == "h" {
			m.help = false
		}
	case tea.KeyPressMsg:
		return m.key(msg)
	}
	return m, nil
}

// setItems — новый список очистки. Безопасное отмечено заранее; что человек
// отметил или снял сам, остаётся.
func (m *model) setItems(home, root []disktool.Item) {
	// Список сменился — подтверждать нужно заново: иначе Enter удалил бы то,
	// чего человек не видел.
	m.itemsHome, m.itemsRoot, m.listed, m.stale, m.unlocked = home, root, true, false, false
	for _, it := range m.items() {
		if _, ok := m.marked[it.Key()]; !ok || it.Busy {
			m.marked[it.Key()] = it.Safe()
		}
	}
	m.cursor = min(m.cursor, max(m.rows()-1, 0))
}

func (m model) items() []disktool.Item { return slices.Concat(m.itemsHome, m.itemsRoot) }

// chosen — отмеченное и сколько оно занимает.
func (m model) chosen() (out []disktool.Item, size int64) {
	for _, it := range m.items() {
		if m.marked[it.Key()] && !it.Busy {
			out, size = append(out, it), size+it.Size
		}
	}
	return out, size
}

// rows — сколько строк под курсором у вкладки: у ручной последняя — clear.
func (m model) rows() int {
	switch m.tab {
	case tabAuto:
		return len(autoRows)
	case tabManual:
		if m.listed {
			return len(m.items()) + 1
		}
	}
	return 0
}

func (m model) onClear() bool { return m.tab == tabManual && m.listed && m.cursor == len(m.items()) }

func (m *model) setTab(t tab) { m.tab, m.cursor, m.cleaned = t, 0, false }

func (m model) key(msg tea.KeyPressMsg) (model, tea.Cmd) {
	k := theme.Key(msg)
	if k == "ctrl+c" {
		return m.exit()
	}
	switch {
	case m.auth != nil:
		return m.authKey(msg, k)
	case m.choosing:
		return m.choiceKey(k)
	case m.unlocked:
		// Открыта строка clear: Enter запускает, повторное X ничего не
		// меняет, всё остальное только запирает.
		if k == "x" {
			return m, nil
		}
		m.unlocked = false
		if k == "enter" {
			return m.startCleaning()
		}
		return m, nil
	}
	switch k {
	case "q", "esc", "backspace":
		if m.cleaning() {
			m.leaving = true // удалять посреди шага не бросаем
			return m, nil
		}
		return m.exit()
	case "h":
		m.help = !m.help || m.releases
		return m, nil
	}
	m.err = ""
	switch k {
	case "left":
		m.setTab((m.tab + nTabs - 1) % nTabs)
	case "right":
		m.setTab((m.tab + 1) % nTabs)
	case "1", "2", "3":
		m.setTab(tab(k[0] - '1'))
	case "up", "k":
		m.cursor = max(m.cursor-1, 0)
	case "down", "j":
		m.cursor = max(min(m.cursor+1, m.rows()-1), 0)
	case "enter", "f":
		if m.tab == tabAuto && !m.saving {
			r := autoRows[m.cursor]
			m.choosing, m.choice, m.picked = true, slices.Index(r.values, r.get(m.autoHome, m.autoRoot)), time.Now()
		}
	case "space":
		if m.tab == tabManual && !m.cleaning() && !m.stale && m.cursor < len(m.items()) {
			if it := m.items()[m.cursor]; it.Busy {
				m.err = it.Name + " is in use: close the program first"
			} else {
				m.marked[it.Key()] = !m.marked[it.Key()]
			}
			m.cleaned = false
		}
	case "x":
		if m.tab == tabManual && m.listed && !m.cleaning() && !m.stale {
			if its, _ := m.chosen(); len(its) == 0 {
				m.err = "nothing is selected"
				break
			}
			m.cursor, m.unlocked, m.cleaned = len(m.items()), true, false
		}
	}
	return m, nil
}

// choiceKey — выбор значения автоочистки: сохраняет Enter.
func (m model) choiceKey(k string) (model, tea.Cmd) {
	r := autoRows[m.cursor]
	switch k {
	case "esc", "backspace", "q":
		m.choosing = false
	case "left":
		m.choice, m.picked = max(m.choice-1, 0), time.Now()
	case "right":
		m.choice, m.picked = min(m.choice+1, len(r.values)-1), time.Now()
	case "enter", "f":
		m.choosing = false
		v := r.values[m.choice]
		if v == r.get(m.autoHome, m.autoRoot) {
			return m, nil
		}
		m.saving = true
		b := m.b
		return m, func() tea.Msg {
			if r.root {
				return savedMsg{b.saveRoot(r.kind, v)}
			}
			return savedMsg{b.saveHome(func(a *disktool.Auto) { r.kind.Set(a, v) })}
		}
	}
	return m, nil
}

// startCleaning — сначала системное: пароль спрашивается в начале, а не
// посреди очистки.
func (m model) startCleaning() (model, tea.Cmd) {
	its, _ := m.chosen()
	var root []disktool.Item
	m.steps, m.freed, m.cleaned, m.err = nil, 0, false, ""
	for _, it := range its {
		if it.Root() {
			root = append(root, it)
		}
	}
	if len(root) > 0 {
		m.steps = append(m.steps, root)
	}
	for _, it := range its {
		if !it.Root() {
			m.steps = append(m.steps, []disktool.Item{it})
		}
	}
	return m, m.runStep()
}

func (m model) runStep() tea.Cmd {
	if !m.cleaning() {
		return nil
	}
	b, its := m.b, m.steps[0]
	return func() tea.Msg { n, err := b.clean(its); return cleanedMsg{n, err} }
}

// stepDone — шаг кончился. Не удалось что-то одно — остальное всё равно
// чистится; отказались от пароля — не чистится ничего.
func (m model) stepDone(msg cleanedMsg) (model, tea.Cmd) {
	m.freed += msg.freed
	if msg.err != nil && !errors.Is(msg.err, errCanceled) {
		if m.err != "" {
			m.err += "; "
		}
		m.err += msg.err.Error()
	}
	if m.steps = m.steps[1:]; errors.Is(msg.err, errCanceled) || m.leaving {
		m.steps = nil
	}
	if m.cleaning() {
		return m, m.runStep()
	}
	if m.leaving {
		return m.exit()
	}
	if m.cleaned = !errors.Is(msg.err, errCanceled); m.cleaned {
		m.stale = true
		m.marked = map[string]bool{} // корзину в следующий раз отметят заново
	}
	return m, m.readVolumes()
}

func (m model) exit() (model, tea.Cmd) {
	if m.auth != nil {
		m.dropAuth()
	}
	m.quit = true
	return m, tea.Sequence(tea.Raw(m.pics[0].Forget()+m.pics[1].Forget()), tea.Quit)
}

func (m model) View() tea.View {
	v := tea.NewView("")
	if !m.quit {
		v = tea.NewView(m.render())
	}
	v.KeyboardEnhancements = theme.Keyboard
	return v
}

func (m model) hints() []theme.KeyHint {
	switch {
	case m.auth != nil:
		return []theme.KeyHint{{Key: "enter", Do: "confirm"}, {Key: "esc", Do: "cancel"}}
	case m.choosing:
		return []theme.KeyHint{{Key: "←→", Do: "choose"}, {Key: "enter", Do: "save"}, {Key: "esc", Do: "cancel"}}
	case m.unlocked:
		return []theme.KeyHint{{Key: "enter", Do: "clear"}, {Key: "esc", Do: "lock"}}
	}
	tail := []theme.KeyHint{{Key: "←→", Do: "tabs"}, {Key: "q", Do: "quit"}}
	switch m.tab {
	case tabAuto:
		return append([]theme.KeyHint{{Key: "↑↓", Do: "select"}, {Key: "enter", Do: "change"}}, tail...)
	case tabManual:
		return append([]theme.KeyHint{{Key: "↑↓", Do: "select"}, {Key: "space", Do: "mark"}, {Key: "x", Do: "unlock clear"}}, tail...)
	}
	return tail
}
