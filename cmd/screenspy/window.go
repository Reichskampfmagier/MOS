package main

import (
	"slices"
	"strconv"
	"time"

	tea "charm.land/bubbletea/v2"

	"mos/internal/screenspy"
	"mos/internal/theme"
)

// PollEvery — как часто перечитывать состояние: время записи идёт по
// секундам, а службы и мониторы меняются и без окна.
const PollEvery = time.Second

// folderLimit — самая длинная папка в знаках.
const folderLimit = 200

type (
	pulseMsg time.Time
	pollMsg  struct{}
	// loadedMsg — состояние перечитано; gen — какой правкой окна оно начато.
	loadedMsg struct {
		gen  int
		snap snapshot
		err  error
	}
	// doneMsg — закончилось долгое действие, snap — состояние после него.
	doneMsg struct {
		err     error
		snap    snapshot
		loadErr error
	}
)

// Вопросы у строки (CLAUDE.md, «Подтверждение»): клавиша действия ставит
// вопрос, подтверждает всегда Enter.
const (
	askStart = "start?"         // F на строке recording, запись не идёт (зелёный)
	askStop  = "stop and save?" // F на строке recording, запись идёт (оранжевый)
	askReset = "reset?"         // R на строке клавиши
)

type model struct {
	b    backend
	snap snapshot
	err  string // последнее действие не удалось; "" — всё хорошо
	bad  string // состояние не прочиталось; видна, пока так и есть
	gen  int    // номер правки: состояние, прочитанное до неё, уже старое

	tab    tab
	cursor int

	field   *field // правится строка с ячейками; nil — нет
	text    []rune // правится папка; nil — нет
	textRow row
	capture bool      // ждём новое сочетание клавиш
	ask     string    // вопрос у строки под курсором; "" — нет
	choice  *picker   // открытый список вариантов; nil — закрыт
	picked  time.Time // когда начали правку папки или ввод клавиши (мигание)
	busy    string    // идёт долгое действие: «starting…», «stopping…»; пока идёт — другого не начать
	busyTab tab       // чьё оно: записи, повтора или noTab
	leaving bool      // выйти, когда долгое действие кончится

	help     bool // h зажата: подсказки сеткой (если строкой не влезли)
	releases bool // терминал сообщает об отпускании клавиш

	width   int
	height  int
	st      theme.Styles
	now     time.Time
	ticking bool
	quit    bool
}

// noTab — долгое действие, о котором в сводке не пишется (смена клавиши).
const noTab tab = -1

func newModel(b backend) model {
	m := model{b: b, st: theme.New(), now: time.Now()}
	m.show(b.load())
	return m
}

// show — новое состояние s. Курсор остаётся на своей строке, даже если
// мониторов стало больше или меньше; строки больше нет — вопрос и ввод
// клавиши снимаются, чтобы не достаться чужой.
func (m *model) show(s snapshot, err error) {
	was, ok := m.row()
	m.snap, m.bad = s, ""
	if err != nil {
		m.bad = err.Error()
	}
	i := slices.Index(m.rows(), was)
	if ok && i < 0 {
		m.ask, m.capture, m.choice = "", false, nil
	}
	if i < 0 {
		i = min(m.cursor, len(m.rows())-1)
	}
	m.cursor = i
}

// load — перечитать состояние в фоне: sway или systemd могут не отвечать.
func (m model) load() tea.Cmd {
	b, gen := m.b, m.gen
	return func() tea.Msg {
		s, err := b.load()
		return loadedMsg{gen, s, err}
	}
}

// do — долгое действие в фоне: пока идёт, в сводке у вкладки t — label.
func (m model) do(label string, t tab, act func() error) (tea.Model, tea.Cmd) {
	m.busy, m.busyTab = label, t
	m.gen++
	b := m.b
	return m, func() tea.Msg {
		err := act()
		s, loadErr := b.load()
		return doneMsg{err, s, loadErr}
	}
}

// free — можно ли начать новое долгое действие; нет — об этом ошибка.
func (m *model) free() bool {
	if m.busy != "" {
		m.err = "still " + m.busy
	}
	return m.busy == ""
}

func (m model) rows() []row { return tabRows(m.tab, m.snap) }

func poll() tea.Cmd { return tea.Tick(PollEvery, func(time.Time) tea.Msg { return pollMsg{} }) }

func (m model) Init() tea.Cmd { return tea.Batch(tea.RequestBackgroundColor, poll(), m.tick()) }

// animating — нужен ли таймер мигания: идёт запись (мигает до тёмного),
// долгое действие (оранжевое), правка или ввод клавиши.
func (m model) animating() bool {
	rec, _ := m.snap.recording()
	return len(rec) > 0 || len(stopping(m.snap.state)) > 0 || m.busy != "" || m.field != nil || m.text != nil || m.capture
}

func (m *model) tick() tea.Cmd {
	if m.ticking || !m.animating() {
		return nil
	}
	m.ticking = true
	return tea.Every(theme.PulseFrame, func(t time.Time) tea.Msg { return pulseMsg(t) })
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
		m.now, m.ticking = time.Time(msg), false
	case pollMsg:
		return m, m.load()
	case loadedMsg:
		if msg.gen == m.gen {
			m.show(msg.snap, msg.err)
		}
		m.now = time.Now()
		return m, tea.Batch(poll(), m.tick())
	case doneMsg:
		m.busy = ""
		m.gen++ // состояние, прочитанное посреди действия, уже старое
		if msg.err != nil {
			m.err = msg.err.Error()
		}
		m.show(msg.snap, msg.loadErr)
		if m.leaving {
			m.quit = true
			return m, tea.Quit
		}
	case tea.PasteMsg:
		if m.text != nil {
			if t, _, ok := theme.PasteText(msg.Content, m.text, len(m.text), folderLimit); ok {
				m.text, m.err = t, ""
			} else {
				m.err = "pasted text is too long"
			}
		}
	case tea.KeyReleaseMsg:
		if m.help && m.releases && theme.Key(tea.KeyPressMsg(msg)) == "h" {
			m.help = false
		}
	case tea.KeyPressMsg:
		mm, cmd := m.key(msg)
		m = mm.(model)
		return m, tea.Batch(cmd, m.tick())
	}
	return m, m.tick()
}

// row — строка под курсором.
func (m model) row() (row, bool) {
	rs := m.rows()
	if m.cursor < 0 || m.cursor >= len(rs) {
		return row{}, false
	}
	return rs[m.cursor], true
}

func (m model) key(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	k := theme.Key(msg)
	if k == "ctrl+c" {
		m.quit = true
		return m, tea.Quit
	}
	switch {
	case m.ask != "":
		return m.askKey(k)
	case m.capture:
		return m.captureKey(msg, k)
	case m.text != nil:
		return m.textKey(msg, k)
	case m.field != nil:
		return m.fieldKey(k)
	case m.choice != nil:
		return m.choiceKey(k)
	}
	switch k {
	case "q", "esc", "backspace": // вне полей Backspace — то же, что Esc
		if m.busy != "" && m.busyTab == tabReplay {
			// Повторы переключаются в несколько шагов (звук переходит к другому
			// монитору): выйти посередине — оставить их как попало.
			m.leaving = true
			return m, nil
		}
		m.quit = true
		return m, tea.Quit
	case "h":
		m.help = !m.help || m.releases // без сообщений об отпускании — переключатель
		return m, nil
	}
	m.err = ""
	r, _ := m.row()
	switch k {
	case "up", "k":
		m.cursor = max(m.cursor-1, 0)
	case "down", "j":
		m.cursor = min(m.cursor+1, len(m.rows())-1)
	case "left":
		m.setTab((m.tab + nTabs - 1) % nTabs)
	case "right":
		m.setTab((m.tab + 1) % nTabs)
	case "1", "2", "3":
		m.setTab(tab(k[0] - '1'))
	case "f":
		if r.kind == rRecord {
			// Запись — действие с вопросом: F ставит его, Enter подтверждает.
			if len(stopping(m.snap.state)) == 0 && m.free() {
				m.ask = askStart
				if m.recording() {
					m.ask = askStop
				}
			}
			return m, nil
		}
		return m.act()
	case "enter":
		if r.kind == rRecord {
			return m, nil // клавиша действия — никогда не Enter
		}
		return m.act()
	case "r":
		// Сброс — только с подтверждением: R ставит вопрос, Enter
		// подтверждает. Сбрасывается клавиша действия.
		if r.kind == rKey && m.snap.conf.Key(r.action) != screenspy.DefaultKeys[r.action] {
			m.ask = askReset
		}
	}
	return m, nil
}

// askKey — у строки вопрос: Enter подтверждает; повторное нажатие той же
// клавиши ничего не меняет; Esc и любая другая клавиша снимают вопрос и
// больше ничего не делают.
func (m model) askKey(k string) (tea.Model, tea.Cmd) {
	q := m.ask
	switch {
	case k == "enter":
		m.ask = ""
		if q == askReset {
			return m.setKey("")
		}
		if m.recording() != (q == askStop) {
			return m, nil // запись тем временем началась или кончилась сама: вопрос был о другом
		}
		return m.toggleRecording()
	case (k == "f" && q != askReset) || (k == "r" && q == askReset):
		return m, nil
	}
	m.ask = ""
	return m, nil
}

// recording — идёт ли запись.
func (m model) recording() bool { return len(recording(m.snap.state)) > 0 }

// setTab — другая вкладка; курсор не уходит за последнюю строку.
func (m *model) setTab(t tab) {
	m.tab = t
	m.cursor = min(m.cursor, len(m.rows())-1)
}

// act — Enter (или F) на строке: переключатель — сразу, без вопроса;
// клавиша — ждать новое сочетание; папка — править текст; остальное —
// править в строке.
func (m model) act() (tea.Model, tea.Cmd) {
	r, ok := m.row()
	if !ok {
		return m, nil
	}
	switch r.kind {
	case rRecAudio:
		return m.save(func(c *screenspy.Settings) error { c.Record.Audio = !c.Record.Audio; return nil }, nil)
	case rSign:
		return m.save(func(c *screenspy.Settings) error { c.Record.NoSign = !c.Record.NoSign; return nil }, nil)
	case rMonitor:
		return m.switchReplay(r.output, !m.snap.state.Replay[r.output].Enabled)
	case rSound:
		var restart []string
		if o := screenspy.AudioOutput(m.snap.replayEnabled()); m.snap.state.Replay[o].Running() {
			restart = []string{o}
		}
		return m.save(func(c *screenspy.Settings) error { c.Replay.Sound = !c.Replay.Sound; return nil }, restart)
	case rKey:
		m.capture, m.picked = true, time.Now()
		return m, nil
	case rFolder:
		m.text, m.textRow, m.picked = []rune(folderValue(r, m.snap.conf)), r, time.Now()
		return m, nil
	}
	if m.choice = newPicker(r, m.snap); m.choice != nil {
		return m, nil
	}
	if layout(r, m.snap) != nil {
		m.field = newField(r, m.snap)
	}
	return m, nil
}

// save — поменять настройки; restart — работающие повторы, которым нужны
// новые параметры. Не вышло — правка остаётся открытой.
func (m model) save(change func(*screenspy.Settings) error, restart []string) (tea.Model, tea.Cmd) {
	if len(restart) > 0 && !m.free() {
		return m, nil
	}
	c, err := m.b.save(change)
	if err != nil {
		m.err = err.Error()
		return m, nil
	}
	m.snap.conf, m.err = c, ""
	m.gen++
	m.field, m.text = nil, nil
	if len(restart) == 0 {
		return m, nil
	}
	b := m.b
	return m.do("restarting…", tabReplay, func() error { return b.replayRestart(restart) })
}

// restarts — работающие повторы, которые правка строки r перезапустит:
// накопленное в памяти пропадёт.
func (m model) restarts(r row) []string {
	if r.tab != tabReplay {
		return nil
	}
	switch r.kind {
	case rBuffer, rFPS, rBitrate, rFolder:
		return m.snap.running()
	}
	return nil
}

// toggleRecording — запись идёт — остановить всю, нет — начать на мониторе,
// выбранном в окне (с фокусом, названном или всех). Остановка ждёт, пока
// файлы дописаны, поэтому идёт в фоне, а строка мигает оранжевым.
func (m model) toggleRecording() (tea.Model, tea.Cmd) {
	b := m.b
	if !m.free() {
		return m, nil
	}
	if rec := recording(m.snap.state); len(rec) > 0 {
		return m.do("stopping…", tabRecord, func() error { return b.recordStop(rec) })
	}
	targets := recordTargets(m.snap.conf.Record.Output, m.snap.outputs)
	if len(targets) == 0 {
		m.err = "no monitor to record"
		return m, nil
	}
	return m.do("starting…", tabRecord, func() error { return b.recordStart(targets) })
}

// switchReplay — включить или выключить повтор монитора. Если звук должен
// перейти к другому монитору (сменился первый из включённых), тот
// перезапускается: сам переключённый и так начал с нужным звуком.
func (m model) switchReplay(output string, on bool) (tea.Model, tea.Cmd) {
	if !m.free() {
		return m, nil
	}
	b, before := m.b, m.snap.soundOutput()
	label := "stopping…"
	if on {
		label = "starting…"
	}
	return m.do(label, tabReplay, func() error {
		if err := b.replaySwitch(output, on); err != nil {
			return err
		}
		s, _ := b.load() // чего не прочитали, покажет само окно
		after := s.soundOutput()
		if after == before {
			return nil
		}
		var restart []string
		for _, o := range []string{before, after} {
			if o != "" && o != output && s.state.Replay[o].Running() {
				restart = append(restart, o)
			}
		}
		if len(restart) == 0 {
			return nil
		}
		return b.replayRestart(restart)
	})
}

// fieldKey — клавиши, пока правится строка с ячейками.
func (m model) fieldKey(k string) (tea.Model, tea.Cmd) {
	f := m.field
	switch k {
	case "esc", "backspace", "q":
		m.field, m.err = nil, ""
	case "left":
		f.move(-1)
	case "right":
		f.move(+1)
	case "up", "k":
		f.step(+1)
	case "down", "j":
		f.step(-1)
	case "enter", "f":
		return m.saveField()
	default:
		if len(k) == 1 && k[0] >= '0' && k[0] <= '9' {
			f.digit(int(k[0] - '0'))
		}
	}
	return m, nil
}

// choiceKey — клавиша в открытом списке вариантов.
func (m model) choiceKey(k string) (tea.Model, tea.Cmd) {
	p := *m.choice
	picked, done := p.Press(k)
	if m.choice = &p; done {
		m.choice = nil
	}
	if picked < 0 {
		return m, nil
	}
	return m.save(func(c *screenspy.Settings) error { p.set[picked](c); return nil }, nil)
}

// saveField — сохранить строку; параметры повтора перезапускают
// работающие повторы.
func (m model) saveField() (tea.Model, tea.Cmd) {
	return m.save(m.field.apply, m.restarts(m.field.row))
}

// folderValue — своя папка строки (пусто — по умолчанию).
func folderValue(r row, c screenspy.Settings) string {
	switch r.tab {
	case tabRecord:
		return c.Record.Folder
	case tabReplay:
		return c.Replay.Folder
	}
	return c.Shots.Folder
}

// textKey — правка папки (theme.EditText). Пустое поле — папка по
// умолчанию. Папка повтора перезапускает работающие повторы.
func (m model) textKey(msg tea.KeyPressMsg, k string) (tea.Model, tea.Cmd) {
	switch k {
	case "esc":
		m.text, m.err = nil, ""
		return m, nil
	case "enter":
		v, err := screenspy.CleanFolder(string(m.text))
		if err != nil {
			m.err = err.Error()
			return m, nil
		}
		return m.save(func(c *screenspy.Settings) error {
			switch m.textRow.tab {
			case tabRecord:
				c.Record.Folder = v
			case tabReplay:
				c.Replay.Folder = v
			default:
				c.Shots.Folder = v
			}
			return nil
		}, m.restarts(m.textRow))
	}
	if t, ok := theme.EditText(msg, m.text, folderLimit); ok {
		m.text = t
	}
	return m, nil
}

// captureKey — ждём новое сочетание: Esc или Backspace — отмена (вне
// текстовых полей Backspace — то же, что Esc), остальное — назначить.
// Клавиша, без которой не обойтись в программах (второй Enter подряд, буква),
// без Ctrl, Alt или Win не назначается — ждём дальше.
// Вернуть клавишу по умолчанию — R на строке, потом Enter.
func (m model) captureKey(msg tea.KeyPressMsg, k string) (tea.Model, tea.Cmd) {
	if k == "esc" || k == "backspace" {
		m.capture, m.err = false, ""
		return m, nil
	}
	combo, ok := swayCombo(msg)
	if !ok {
		return m, nil // одни модификаторы или неизвестная клавиша — ждём дальше
	}
	if _, err := screenspy.NormalizeKey(combo); err != nil {
		m.err = err.Error()
		return m, nil
	}
	m.capture, m.err = false, ""
	return m.setKey(combo)
}

// setKey — назначить клавишу строки под курсором; "" — по умолчанию.
func (m model) setKey(combo string) (tea.Model, tea.Cmd) {
	r, ok := m.row()
	if !ok || r.kind != rKey || !m.free() {
		return m, nil
	}
	b := m.b
	return m.do("changing the key…", noTab, func() error { return b.setKey(r.action, combo) })
}

// hints — подсказки клавиш.
func (m model) hints() []theme.KeyHint {
	switch {
	case m.ask != "":
		do := map[string]string{askStart: "start recording", askStop: "stop and save", askReset: "reset to default"}[m.ask]
		return []theme.KeyHint{{Key: "enter", Do: do}, {Key: "esc", Do: "cancel"}}
	case m.capture:
		return []theme.KeyHint{{Key: "keys", Do: "new combination"}, {Key: "esc", Do: "cancel"}}
	case m.text != nil:
		return []theme.KeyHint{
			{Key: "enter", Do: "save"}, {Key: "empty", Do: "default"}, {Key: "esc", Do: "cancel"},
		}
	case m.choice != nil:
		return theme.ChoiceHints
	case m.field != nil && len(m.field.cells) == 1:
		return []theme.KeyHint{{Key: "↑↓ 0-9", Do: "value"}, {Key: "enter", Do: "save"}, {Key: "esc", Do: "cancel"}}
	case m.field != nil:
		return []theme.KeyHint{
			{Key: "←→", Do: "field"}, {Key: "↑↓ 0-9", Do: "value"},
			{Key: "enter", Do: "save"}, {Key: "esc", Do: "cancel"},
		}
	}
	r, _ := m.row()
	var hs []theme.KeyHint
	hs = append(hs, theme.KeyHint{Key: "↑↓", Do: "select"})
	switch {
	case r.kind == rRecord:
		do := "start"
		if m.recording() {
			do = "stop"
		}
		hs = append(hs, theme.KeyHint{Key: "f", Do: do})
	case r.toggle():
		hs = append(hs, theme.KeyHint{Key: "enter", Do: "on/off"})
	case r.kind == rRecOutput || r.kind == rClean:
		hs = append(hs, theme.KeyHint{Key: "enter", Do: "change"})
	case r.kind == rKey:
		hs = append(hs, theme.KeyHint{Key: "enter", Do: "change key"})
		if m.snap.conf.Key(r.action) != screenspy.DefaultKeys[r.action] {
			hs = append(hs, theme.KeyHint{Key: "r", Do: "reset"})
		}
	default:
		hs = append(hs, theme.KeyHint{Key: "enter", Do: "edit"})
	}
	return append(hs,
		theme.KeyHint{Key: "←→ 1-" + strconv.Itoa(int(nTabs)), Do: "tabs"},
		theme.KeyHint{Key: "q", Do: "quit"},
	)
}

func (m model) View() tea.View {
	v := tea.NewView("") // при выходе — пустой кадр: блок стирается, как в mnt
	if !m.quit {
		v = tea.NewView(render(m))
	}
	v.KeyboardEnhancements = theme.Keyboard // клавиши на любой раскладке
	return v
}
