package main

import (
	"fmt"
	"image/color"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"magicos/internal/clock"
	"magicos/internal/theme"
)

// screen — экран часов. Экраны идут по кругу: ← и → листают.
type screen int

const (
	scrTime screen = iota
	scrTimer
	scrAlarm
	scrCalendar
	scrStopwatch
	nScreens
)

var screenNames = [nScreens]string{"time", "timer", "alarm", "calendar", "stopwatch"}

// Цифры 1–5 открывают экраны в том порядке, в каком стоят вкладки:
// 1 — time, 2 — timer, 3 — alarm, 4 — calendar, 5 — stopwatch. Цифра
// подписана у вкладки маленькой степенью.

// screenKey — цифра, которая открывает экран s.
func screenKey(s screen) int { return int(s) + 1 }

// keyScreen — экран, который открывает клавиша k; false — это не цифра экрана.
func keyScreen(k string) (screen, bool) {
	if len(k) != 1 || k[0] < '1' || k[0] > '0'+byte(nScreens) {
		return 0, false
	}
	return screen(k[0] - '1'), true
}

type (
	tickMsg  time.Time // смена секунды
	pulseMsg struct {  // смена фазы мигания
		gen int // какая это заявка (model.pulseGen): отменённые не в счёт
		at  time.Time
	}
	paintMsg struct{} // пора напечатать крупный текст поверх кадра
	readyMsg struct{} // терминал не ответил о клавиатуре — печатаем и так
)

// ReadyAfter — сколько ждать ответа терминала, прежде чем печатать крупный
// текст без него.
const ReadyAfter = 500 * time.Millisecond

// tick будит окно ровно тогда, когда на экране сменится цифра: на смене
// секунды часов или секунды идущего таймера — что раньше. У таймера
// секунды отсчитываются от его момента окончания, а не от часов.
func (m model) tick() tea.Cmd {
	now := time.Now()
	return tea.Tick(nextChange(now, m.timers).Sub(now), func(t time.Time) tea.Msg { return tickMsg(t) })
}

// nextChange — ближайший после now момент, когда сменится цифра на экране.
func nextChange(now time.Time, timers []clock.Timer) time.Time {
	next := now.Truncate(time.Second).Add(time.Second)
	for _, t := range timers {
		if t.Status != clock.Run {
			continue
		}
		left := time.UnixMilli(t.Deadline).Sub(now)
		if left <= 0 {
			continue
		}
		step := left % time.Second // через столько остаток станет целым
		if step == 0 {
			step = time.Second
		}
		if at := now.Add(step); at.Before(next) {
			next = at
		}
	}
	return next
}

// PaintDelay — через сколько после перерисовки всего экрана печатать
// крупный текст: чтобы он лёг поверх готового кадра, а не под него.
const PaintDelay = 60 * time.Millisecond

type model struct {
	scr    screen
	width  int
	height int
	st     theme.Styles
	now    time.Time
	layout string // где стоял крупный текст в прошлый раз

	// Кадр собирается один раз за обновление (repaint), а нужен трижды:
	// крупному тексту, проверке его мест и View.
	frame string
	big   []bigText
	drawn bool // frame и big — от нынешнего состояния

	// ready — окно уже на своём экране и можно печатать крупный текст.
	// До этого он попал бы в обычный экран терминала и остался бы там
	// после выхода. Признак — ответ терминала о клавиатуре: Bubble Tea
	// спрашивает его сразу после перехода на свой экран.
	ready    bool
	releases bool // терминал сообщает об отпускании клавиш
	help     bool // показаны подсказки (h, если строкой не влезли)

	pulseAt  time.Time // когда следующий кадр мигания; нулевое — не назначен
	pulseGen int       // номер последней заявки на него
	deaf     time.Time // до этого момента клавиши, кроме Esc, не слушаем (ringing.go)

	// Таймеры, будильники, секундомеры.
	client   *clock.Client
	changes  <-chan struct{} // сигналы службы «списки изменились»
	timers   []clock.Timer
	sel      uint32 // выбранный таймер
	alarms   []clock.Alarm
	alarmSel uint32 // выбранный будильник
	watches  []clock.Stopwatch
	watchSel uint32 // выбранный секундомер
	events   []clock.Event
	eventSel uint32   // выбранное событие
	cal      calendar // что показывает экран календаря
	ed       editor   // редактор табло (на текущем экране)
	name     naming   // ввод имени (на текущем экране)
	volume   int      // громкость сигнала в службе, %
	listed   bool     // списки уже приходили хоть раз
	place    bool     // встать на своё место на экране (clock --place)

	// Картинки (циферблат): умеет ли терминал, размер знака в пикселях,
	// последний нарисованный циферблат (общий для всех копий модели).
	gfx          bool
	cellW, cellH int
	dials        *dialCache
	strips       *stripCache               // полоски-картинки (strips.go)
	set          settings                  // настройки (S на экране времени)
	confirm      question                  // вопрос «delete?» у строки (confirm.go)
	confirmDel   func(*clock.Client) error // что сделать, если Enter подтвердит
	confirmAsk   string                    // сам вопрос: «delete?», «reset?»
	sleep        clock.Sleep               // время сна (из службы)
	daylight     bool                      // показывать ли световой день (из службы)
	compact      bool                      // компактный режим: только время и дата (compact.go)
	compactDef   bool                      // открывать ли окно в компактном режиме (из службы)
	trouble      string                    // что не так у самой службы («not saved: …»)
	err          string                    // служба недоступна
	actErr       string                    // не удалось последнее действие
}

func newModel() model {
	return model{st: theme.New(), now: clock.Now(), gfx: theme.GraphicsOK(), dials: &dialCache{}, strips: newStripCache(),
		volume: clock.DefaultVolume, sleep: clock.DefaultSleep, daylight: clock.DefaultDaylight}
}

func (m model) Init() tea.Cmd {
	cmds := []tea.Cmd{tea.RequestBackgroundColor, m.tick(), connect,
		tea.Tick(ReadyAfter, func(time.Time) tea.Msg { return readyMsg{} })}
	if m.place {
		cmds = append(cmds, placeWindow)
	}
	return tea.Batch(cmds...)
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	m.drawn = false
	mm, cmd := m.update(msg)
	m = mm.(model)
	// Кадр мигания нужен раньше, чем назначен, — новая заявка, прежняя
	// отменяется.
	now := time.Now()
	if next := m.nextPulse(now); !next.IsZero() && (m.pulseAt.IsZero() || next.Before(m.pulseAt)) {
		m.pulseAt = next
		m.pulseGen++
		gen := m.pulseGen
		cmd = tea.Batch(cmd, tea.Tick(next.Sub(now), func(t time.Time) tea.Msg { return pulseMsg{gen, t} }))
	}
	return m, cmd
}

func (m model) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.BackgroundColorMsg:
		m.st = theme.ForBackground(msg.Color)
		return m.repaint()

	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.cellW, m.cellH = theme.CellSize()
		return m.repaint()

	case tickMsg:
		m.now = clock.Local(time.Time(msg))
		m, cmd := m.repaint()
		return m, tea.Batch(cmd, m.tick())

	case pulseMsg:
		if msg.gen != m.pulseGen {
			return m, nil
		}
		m.pulseAt = time.Time{} // следующий назначит Update
		m.now = clock.Local(msg.at)
		return m.repaint()

	case paintMsg:
		return m, m.paint()

	case tea.KeyboardEnhancementsMsg:
		m.releases = msg.SupportsEventTypes()
		return m.becomeReady()

	case readyMsg:
		return m.becomeReady()

	case tea.KeyReleaseMsg:
		if m.help && m.releases && theme.Key(tea.KeyPressMsg(msg)) == "h" {
			m.help = false
			return m.repaint()
		}

	case connMsg:
		if msg.err != nil {
			m.client = nil
			m.err = busError(msg.err)
			mm, cmd := m.repaint()
			return mm, tea.Batch(cmd, tea.Tick(RetryEvery, func(time.Time) tea.Msg { return retryMsg{} }))
		}
		if m.client != nil {
			msg.c.Close() // уже подключились
			return m, nil
		}
		m.client, m.changes = msg.c, msg.ch
		return m, tea.Batch(m.list(), waitChange(m.changes))

	case changedMsg:
		return m, tea.Batch(m.list(), waitChange(m.changes))

	case retryMsg:
		if m.client == nil {
			return m, connect
		}
		return m, m.list()

	case volSetMsg:
		mm, err := m.volumeDone(msg)
		if err != nil {
			mm.actErr = busError(err)
		}
		return mm.repaint()

	case listsMsg:
		m.actErr = ""
		if msg.actErr != nil {
			m.actErr = busError(msg.actErr)
		}
		if msg.err != nil {
			// Служба не отвечает: списки пустые, пробуем снова.
			m.err = busError(msg.err)
			m.timers, m.sel, m.alarms, m.alarmSel, m.ed = nil, 0, nil, 0, editor{}
			m.watches, m.watchSel, m.events = nil, 0, nil
			mm, cmd := m.repaint()
			return mm, tea.Batch(cmd, tea.Tick(RetryEvery, func(time.Time) tea.Msg { return retryMsg{} }))
		}
		m.err = ""
		old := m.ringing()
		m.setLists(msg)
		var size tea.Cmd
		switch {
		case !m.listed:
			// Окно только открылось — сразу туда, где звенит (часто его
			// и открыла служба, потому что сработало). Не звенит и так
			// настроено — в компактный режим.
			m.listed = true
			if !m.goRinging(nil) && m.compactDef {
				m, size = m.enterCompact()
			}
		case m.typing():
			// Посреди ввода экран не меняется: мигает вкладка.
		default:
			if m.goRinging(old) && m.compact {
				m, size = m.leaveCompact()
			}
		}
		// Остаток идущего таймера считается от m.now. Без свежего времени
		// он вышел бы больше настоящего (5-секундный показал бы 6).
		m.now = clock.Now()
		mm, paint := m.repaint()
		return mm, tea.Batch(size, paint)

	case tea.PasteMsg:
		if m.name.on {
			return m.namePaste(msg.Content)
		}

	case tea.KeyPressMsg:
		k := theme.Key(msg)
		if k == "ctrl+c" {
			return m, tea.Quit
		}
		if time.Now().Before(m.deaf) && k != "esc" {
			return m, nil // печатали в другом окне, а это выскочило
		}
		if msg.IsRepeat && !m.name.on && !repeats(k) {
			return m, nil // зажатая A не создаёт секундомеры десятками
		}
		if m.compact {
			switch k {
			case "d": // из компактного режима — назад в полный вид
				return m.leaveCompact()
			case "q":
				return m, tea.Quit
			}
			return m, nil
		}
		if m.name.on {
			return m.nameKey(msg) // в имени h, q и другие буквы — просто буквы
		}
		if mm, cmd, done := m.confirmKey(k); mm.confirm != m.confirm {
			m = mm    // вопрос «delete?» снят
			if done { // Enter — удалить, Esc — только снять вопрос
				mm, paint := m.repaint()
				return mm, tea.Batch(cmd, paint)
			}
		}
		if k == "h" && !m.hintsFit() {
			// Подсказки видны, пока h зажата. Если терминал не сообщает
			// об отпускании, h включает и выключает их.
			m.help = !m.help || m.releases
			return m.repaint()
		}
		if m.ed.on {
			return m.editKey(k) // в редакторе ←/→ — блоки, а не экраны
		}
		if m.set.on {
			return m.settingsKey(k) // ←/→, цифры — в настройках, esc — назад
		}
		if k == "s" && m.scr == scrTime {
			return m.openSettings()
		}
		if k == "d" && m.scr == scrTime {
			return m.enterCompact()
		}
		if s, ok := keyScreen(k); ok {
			m.scr = s // экран по цифре — откуда угодно, кроме ввода цифр и текста
			return m.repaint()
		}
		tab := k == "left" || k == "right" // ←→ — вкладки, и из событий тоже
		if m.scr == scrCalendar && m.cal.list != noList && !tab {
			return m.listKey(k) // список событий: esc — назад, а не выход
		}
		if m.scr == scrCalendar && m.cal.menu && !tab {
			return m.menuKey(k) // меню дня: esc — назад, а не выход
		}
		if m.scr == scrCalendar && m.cal.picking {
			return m.pickKey(k) // при выборе дня ←/→ — дни, а не экраны
		}
		switch k {
		case "q", "esc", "backspace":
			return m, tea.Quit
		case "left":
			m.scr = (m.scr + nScreens - 1) % nScreens
			return m.repaint()
		case "right":
			m.scr = (m.scr + 1) % nScreens
			return m.repaint()
		}
		if k == "alt+up" || k == "alt+down" {
			return m, m.moveKey(k)
		}
		switch m.scr {
		case scrTimer:
			return m.timerKey(k)
		case scrAlarm:
			return m.alarmKey(k)
		case scrStopwatch:
			return m.watchKey(k)
		case scrCalendar:
			return m.calendarKey(k)
		}
	}
	return m, nil
}

// repeats — повторять ли действие, пока клавиша k зажата: только у стрелок.
func repeats(k string) bool {
	switch k {
	case "up", "down", "left", "right", "alt+up", "alt+down":
		return true
	}
	return false
}

// typing — в окне сейчас что-то вводят.
func (m model) typing() bool { return m.ed.on || m.name.on || m.set.ed.on }

// hintWidth — сколько места под подсказки внизу окна.
func (m model) hintWidth() int {
	if m.width >= 24 && m.height >= 8 {
		return m.width - 6 // рамка, уголки и по пробелу вокруг подписи
	}
	return m.width
}

// hintsFit — влезают ли все подсказки строкой внизу.
func (m model) hintsFit() bool {
	_, fits := theme.HintBar(m.hints(), m.hintWidth())
	return fits
}

// gridShown — подсказки показаны сеткой: h зажата, а строкой они не влезли.
func (m model) gridShown() bool { return m.help && !m.hintsFit() }

// gridFull — сетке подсказок нужно всё место w×h: на экране времени, в
// настройках — всегда, на экранах со списком — если на месте списка ей тесно.
func (m model) gridFull(st theme.Styles, w, h int) bool {
	return m.gridShown() && (m.scr == scrTime || len(st.HintGrid(m.hints(), w)) > h-TimerUpper-1)
}

// becomeReady — окно на своём экране: печатаем крупный текст заново.
func (m model) becomeReady() (tea.Model, tea.Cmd) {
	if m.ready {
		return m, nil
	}
	m.ready = true
	m.layout = ""
	return m.repaint()
}

// repaint печатает крупный текст. Если он переехал (другой экран, другой
// размер окна), сначала стирается весь экран — иначе старый крупный текст
// так и остался бы висеть: рисовалка Bubble Tea о нём не знает.
func (m model) repaint() (model, tea.Cmd) {
	m.frame, m.big = m.render()
	m.drawn = true
	key := fmt.Sprint(m.width, m.height, m.scr, len(m.big))
	for _, b := range m.big {
		key += fmt.Sprint(b.at, b.scale, len(b.text()))
	}
	if key == m.layout {
		return m, m.paint() // на том же месте — просто поверх
	}
	m.layout = key
	// Картинку циферблата рисовалка тоже не знает: убрать её вместе с кадром.
	m.dials.gone()
	m.strips.gone()
	return m, tea.Sequence(tea.Raw(deleteImages()), tea.ClearScreen,
		tea.Tick(PaintDelay, func(time.Time) tea.Msg { return paintMsg{} }))
}

// paint — команда напечатать весь крупный текст текущего кадра.
func (m model) paint() tea.Cmd {
	_, big := m.shown()
	if !m.ready || len(big) == 0 {
		return nil
	}
	var b strings.Builder
	for _, x := range big {
		at := x.at
		if x.dial != nil {
			if data := m.dials.fresh(*x.dial); data != nil {
				b.WriteString(theme.Image(at, DialImageID, data))
			}
			continue
		}
		if x.strip != nil {
			if data := m.strips.fresh(*x.strip); data != nil {
				at.Col += x.strip.shift.Col
				at.Row += x.strip.shift.Row
				if x.strip.under {
					b.WriteString(theme.ImageUnder(at, x.strip.id, data))
				} else {
					b.WriteString(theme.Image(at, x.strip.id, data))
				}
			}
			continue
		}
		for _, p := range x.parts {
			if x.den > 0 {
				b.WriteString(theme.SizedFracOn(at, x.scale, x.num, x.den, p.text, p.c, x.bg, x.bold))
				at.Col += theme.SizedFracWidth(p.text, x.scale, x.num, x.den)
				continue
			}
			b.WriteString(theme.SizedOn(at, x.scale, p.text, p.c, x.bg, x.bold))
			at.Col += theme.SizedWidth(p.text, x.scale)
		}
	}
	return tea.Raw(b.String())
}

// bigText — крупный текст и место, где он стоит на экране. Текст может
// состоять из кусков разного цвета (на табло мигает один блок цифр).
type bigText struct {
	parts []bigPart
	scale int
	// num/den — дробный размер: шрифт в scale·num/den раз больше обычного
	// (theme.SizedFracOn); den 0 — просто scale.
	num, den int
	bold     bool
	bg       color.Color // фон под всем текстом; nil — без фона
	at       theme.Spot
	dial     *dialSpec  // не текст, а картинка циферблата
	strip    *stripSpec // не текст, а полоска-картинка
}

type bigPart struct {
	text string
	c    color.Color
}

// text — весь текст целиком.
func (b bigText) text() string {
	var s string
	for _, p := range b.parts {
		s += p.text
	}
	return s
}

func (m model) View() tea.View {
	content, _ := m.shown()
	v := tea.NewView(content)
	v.AltScreen = true
	v.KeyboardEnhancements = theme.Keyboard // клавиши на любой раскладке
	return v
}

// shown — готовый кадр от repaint, а если состояние с тех пор менялось —
// новый.
func (m model) shown() (string, []bigText) {
	if m.drawn {
		return m.frame, m.big
	}
	return m.render()
}

// render собирает кадр и список крупного текста, который надо напечатать
// поверх кадра.
func (m model) render() (string, []bigText) {
	st := m.st.Pulse(m.now)
	if m.compact {
		frame, big := m.compactView(st)
		return locate(frame, big)
	}
	if m.panelLook() {
		frame, big := m.panelView(st)
		return locate(frame, big)
	}
	hint, fits := theme.HintBar(m.hints(), m.hintWidth())
	if m.name.on && !fits {
		hint = theme.HintLine(m.hints()) // h сейчас — буква имени; обрежется
	}
	hint = st.Hint.Render(hint)

	// Слишком тесно для рамки: вкладка, содержимое, подсказки.
	h := max(m.height-2, 0)
	body, big := m.body(st, m.width, h)
	body = strings.Join(clip(strings.Split(body, "\n"), h), "\n")
	frame := lipgloss.JoinVertical(lipgloss.Center,
		lipgloss.PlaceHorizontal(m.width, lipgloss.Center,
			m.tabs(st, m.width, func(n int) string { return strings.Repeat(" ", n) })),
		lipgloss.Place(m.width, h, lipgloss.Center, lipgloss.Center, body),
		lipgloss.PlaceHorizontal(m.width, lipgloss.Center, ansi.Truncate(hint, m.width, "…")),
	)
	return locate(frame, big)
}

// clip — не больше h строк: лишнее вытолкнуло бы из окна нижнюю линию.
func clip(rows []string, h int) []string { return rows[:min(len(rows), max(h, 0))] }

// locate находит в кадре места под крупный текст (theme.Locate). Текст,
// чьё место не поместилось, не печатается.
func locate(frame string, big []bigText) (string, []bigText) {
	frame, spots := theme.Locate(frame)
	var fit []bigText
	for i, b := range big {
		if at, ok := spots[i]; ok {
			b.at = at
			fit = append(fit, b)
		}
	}
	return frame, fit
}

// body — содержимое текущего экрана, не больше w×h, и крупный текст в нём
// (номер в списке = номер места в theme.Reserve).
func (m model) body(st theme.Styles, w, h int) (string, []bigText) {
	if m.gridFull(st, w, h) || m.gridShown() && !m.scr.isList() {
		// Подсказки на месте содержимого (у списков — на месте списка).
		return lipgloss.JoinVertical(lipgloss.Left, st.HintGrid(m.hints(), w)...), nil
	}
	if m.set.on {
		return m.settingsView(st, w, h)
	}
	switch m.scr {
	case scrTime:
		return m.timeView(st, w, h)
	case scrTimer:
		return m.timerView(st, w, h)
	case scrAlarm:
		return m.alarmView(st, w, h)
	case scrStopwatch:
		return m.watchView(st, w, h)
	case scrCalendar:
		return m.calendarView(st, w, h)
	}
	return "", nil
}

// TenthsEvery — как часто сменяются десятые доли секундомера.
const TenthsEvery = 100 * time.Millisecond

// nextPulse — когда после now на экране сменится фаза мигания (или десятые
// доли секундомера): ровно тогда и нужен кадр, а не двадцать раз в секунду.
// Нулевое время — мигать нечему.
func (m model) nextPulse(now time.Time) time.Time {
	var next time.Time
	soon := func(at time.Time) {
		if next.IsZero() || at.Before(next) {
			next = at
		}
	}
	every := func(d time.Duration) { soon(now.Truncate(d).Add(d)) } // мигание идёт по часам
	blink := func(picked time.Time) {                               // а у того, что вводится, — от выбора поля
		in := now.Sub(picked) % theme.BlinkPeriod
		if in < theme.BlinkOff {
			soon(now.Add(theme.BlinkOff - in))
		} else {
			soon(now.Add(theme.BlinkPeriod - in))
		}
	}
	if m.anyRinging() {
		every(theme.AlertHalf) // мигает вкладка
	}
	switch {
	case m.set.on:
		if m.set.ed.on {
			blink(m.set.ed.picked)
		}
	case m.ed.on:
		blink(m.ed.picked)
	case m.name.on:
		blink(m.name.picked)
	case m.scr == scrCalendar && m.cal.picking && !m.cal.menu && m.cal.list == noList:
		blink(m.cal.picked) // мигает выбранный день
	}
	if m.watchesRunning() && !m.set.on && !m.compact {
		switch m.scr {
		case scrTime:
			every(theme.SlowHalf) // мигает кнопка STW
		case scrStopwatch:
			every(TenthsEvery)
		}
	}
	return next
}

// tabs — все вкладки по кругу: текущая ровно по центру, по две соседние
// с каждой стороны. Края добиваются до одной ширины через fill (линией
// рамки или пробелами). Если не влезают в w — только текущая.
func (m model) tabs(st theme.Styles, w int, fill func(int) string) string {
	at := func(d int) screen { return screen((int(m.scr) + d + int(nScreens)) % int(nScreens)) }
	// Вкладка, где что-то сработало, мигает красным (st уже мигает, Pulse).
	// Перед названием — цифра-степень, которая открывает вкладку, цветом
	// первого акцента.
	tab := func(d int) string {
		s, name := st.Dim, screenNames[at(d)]
		if d == 0 {
			s = st.Selected
		}
		if m.screenRinging(at(d)) {
			s = lipgloss.NewStyle().Foreground(st.Color(theme.Alert))
		}
		n := screenKey(at(d))
		return lipgloss.NewStyle().Foreground(st.Accent).Render(theme.Superscript(n)) + s.Render(name)
	}
	plain := func(d int) string { return theme.Superscript(screenKey(at(d))) + screenNames[at(d)] }
	left := plain(-2) + "   " + plain(-1)
	right := plain(1) + "   " + plain(2)
	side := max(lipgloss.Width(left), lipgloss.Width(right))
	cur := tab(0)
	s := fill(side-lipgloss.Width(left)) + " " + tab(-2) + "   " + tab(-1) + "   " + cur + "   " +
		tab(1) + "   " + tab(2) + " " + fill(side-lipgloss.Width(right))
	if lipgloss.Width(s) > w {
		return fill(1) + " " + cur + " " + fill(1)
	}
	return s
}

// Дата: «⁴Mon 23 ¹¹Nov 2026». Перед днём недели маленькой цифрой-степенью —
// какой он по счёту в месяце (4-й понедельник), перед месяцем — его номер
// в году. Так же цифры стоят у вкладок.
func dateLine(t time.Time) string {
	nth := (t.Day()-1)/7 + 1
	return fmt.Sprintf("%s%s %d %s%s %d", theme.Superscript(nth), t.Format("Mon"), t.Day(),
		theme.Superscript(int(t.Month())), t.Format("Jan"), t.Year())
}

// Размер крупного текста на экране времени: во сколько раз больше обычного.
const (
	TimeScale = 4
	DateScale = 1
)

// timeView — экран времени: слева аналоговый циферблат (dial.go), справа
// крупное время, линия, под ней дата помельче. Каждому — по половине
// экрана. Циферблату не хватает места — только цифровые часы посередине;
// крупно не влезает в w×h — обычным шрифтом.
func (m model) timeView(st theme.Styles, w, h int) (string, []bigText) {
	clock := m.now.Format("15:04:05")
	d1 := dateLine(m.now)

	width := max(theme.SizedWidth(clock, TimeScale), theme.SizedWidth(d1, DateScale))
	height := TimeScale + 3 + DateScale // + пустая, линия, пустая
	if width > w || height > h {
		return lipgloss.JoinVertical(lipgloss.Center,
			st.Selected.Render(clock),
			st.Selected.Render(d1),
		), nil
	}
	center := func(s string) string { return lipgloss.PlaceHorizontal(width, lipgloss.Center, s) }
	digital := lipgloss.JoinVertical(lipgloss.Left,
		center(theme.Reserve(0, clock, TimeScale)),
		"",
		st.AccentLine(width),
		"",
		center(theme.Reserve(1, d1, DateScale)),
	)
	big := []bigText{
		{parts: []bigPart{{clock, st.Gray[3]}}, scale: TimeScale, bold: true},
		{parts: []bigPart{{d1, st.Gray[3]}}, scale: DateScale, bold: true},
	}
	left := w / 2
	if width > w-left {
		return digital, big // циферблату нет места
	}
	var face string
	if m.gfx && m.cellW > 0 && m.cellH > 0 {
		// Картинка: квадрат во всю высоту, но не шире левой половины.
		side := min(h*m.cellH, (left-2)*m.cellW)
		rows, cols := (side+m.cellH-1)/m.cellH, (side+m.cellW-1)/m.cellW
		if rows >= DialMinRows {
			face = theme.ReserveBox(len(big), cols, rows)
			big = append(big, bigText{dial: &dialSpec{size: side, t: m.now, st: st, marks: m.dialMarks(st)}})
		}
	} else if rows := min(h, left/2-1); rows >= DialMinRows {
		face = dial(st, m.now, rows) // точками: вдвое шире, чем выше, и с полем
	}
	if face != "" {
		digital = lipgloss.JoinHorizontal(lipgloss.Center,
			lipgloss.PlaceHorizontal(left, lipgloss.Center, face),
			lipgloss.PlaceHorizontal(w-left, lipgloss.Center, digital))
	}
	return digital, big
}
