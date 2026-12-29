package main

import (
	"net"
	"time"

	tea "charm.land/bubbletea/v2"

	"mos/internal/menuwin"
	"mos/internal/notify"
	"mos/internal/theme"
)

// QueryLimit — самый длинный запрос поиска, в знаках.
const QueryLimit = 64

// SlotRows — строк в сетке слотов: две колонки, 1…5 слева, 6…0 справа.
const SlotRows = NSlots / 2

// Сообщения.
type (
	appsMsg  []app // свежий список приложений
	pulseMsg time.Time
	stateMsg struct { // состояние из файла: прочитано или вместе с правками записано
		st    state
		err   error
		saved bool // это была запись
	}
	watchMsg struct{ conn net.Conn } // подписка на события окон sway
)

// slotMenu — меню слотов (alt+a, alt+f): куда положить приложение.
type slotMenu struct {
	open bool
	id   string // приложение, которое кладём
	name string
	sel  int // выбранный слот
	ask  int // слот с вопросом «replace?» (занят другим); -1 — вопроса нет
}

type model struct {
	apps  []app
	byID  map[string]int // id → номер в apps
	query []rune
	found []int // номера приложений (apps), подходящих под запрос, по порядку
	sel   int   // выбранная строка в found
	top   int   // первая видимая строка списка

	// Выбор в сетке слотов (только при пустом запросе: при наборе слоты
	// спрятаны).
	inSlots bool
	slot    int

	wins    []window // окна sway: что уже запущено
	watch   net.Conn // подписка на события окон sway; nil — sway недоступен
	opening bool     // Enter уже выполняется: второй ничего не добавит

	st       state          // слоты и частота запусков (launch.json)
	stateErr string         // файл не читается: видно всё время, пока его не поправят, и менять нечего
	syncing  bool           // файл сейчас читается или пишется
	changes  []func(*state) // правки, которые ждут своей записи: пишутся по очереди
	touched  bool           // после показа уже что-то нажали: выбор больше не прыгает
	menu     slotMenu

	width, height int
	sty           theme.Styles
	now           time.Time
	picked        time.Time // когда поле поиска получило ввод: каретка коротко гаснет
	shown         bool      // окно на экране (фокус у него): идёт мигание каретки
	ticking       bool
	help          bool // alt+h зажата: подсказки сеткой
	releases      bool // терминал сообщает об отпускании клавиш

	err string // что-то не вышло: подпись в нижней рамке
}

func newModel(apps []app, st state, stateErr error) model {
	m := model{st: st, sty: theme.New(), now: time.Now()}
	m.setStateErr(stateErr)
	m.setApps(apps)
	m.reset()
	return m
}

// Busy — приложение запускается или состояние ещё не записано (menuwin.Model).
func (m model) Busy() bool { return m.opening || m.syncing }

func (m model) Init() tea.Cmd {
	return tea.Batch(tea.RequestBackgroundColor, loadWindows(), func() tea.Msg {
		conn, _ := watchWindows() // sway недоступен — просто без отметок «запущено»
		return watchMsg{conn}
	})
}

// running — окна приложения a (пусто — не запущено).
func (m model) running(a app) []window { return windowsOf(a, m.wins) }

// reload перечитывает приложения в фоне: их могли поставить или удалить,
// пока лаунчер был спрятан.
func reload() tea.Cmd {
	return func() tea.Msg { return appsMsg(loadApps(systemEnv())) }
}

func pulse() tea.Cmd {
	return tea.Every(theme.PulseFrame, func(t time.Time) tea.Msg { return pulseMsg(t) })
}

func (m *model) setStateErr(err error) {
	m.stateErr = ""
	if err != nil {
		m.stateErr = "state · " + err.Error()
	}
}

// change меняет состояние: на экране сразу, в файле — по его свежему
// содержимому. Файл не читается — ничего не меняется: сохранить нельзя.
func (m *model) change(fn func(*state)) tea.Cmd {
	if m.stateErr != "" {
		return nil
	}
	fn(&m.st)
	m.changes = append(m.changes, fn)
	return m.sync()
}

// sync записывает правки, которые ждут, а если их нет — перечитывает файл:
// его могло поменять другое окно лаунчера. Одновременно идёт только что-то
// одно.
func (m *model) sync() tea.Cmd {
	if m.syncing {
		return nil
	}
	m.syncing = true
	fns := m.changes
	m.changes = nil
	return func() tea.Msg {
		if len(fns) == 0 {
			st, err := loadState()
			return stateMsg{st: st, err: err}
		}
		st, err := updateState(func(s *state) {
			for _, fn := range fns {
				fn(s)
			}
		})
		return stateMsg{st: st, err: err, saved: true}
	}
}

// synced принимает состояние из файла. Не записалось — на экран
// возвращается то, что в файле на самом деле.
func (m model) synced(msg stateMsg) (tea.Model, tea.Cmd) {
	m.syncing = false
	if msg.saved && msg.err != nil {
		m, cmd := m.failed("save · " + msg.err.Error())
		reread := m.sync()
		return m, tea.Batch(cmd, reread)
	}
	m.setStateErr(msg.err)
	if msg.err != nil {
		m.changes = nil
		return m, nil // на экране — то, что прочиталось в прошлый раз
	}
	m.st = msg.st
	for _, fn := range m.changes {
		fn(&m.st) // нажатое, пока файл читался
	}
	m.place()
	var cmd tea.Cmd
	if len(m.changes) > 0 {
		cmd = m.sync()
	}
	return m, cmd
}

// failed — действие не вышло: ошибка в окне, а если его уже спрятали —
// уведомлением.
func (m model) failed(err string) (model, tea.Cmd) {
	m.err = err
	if m.shown {
		return m, nil
	}
	return m, func() tea.Msg { notify.Error("launch", err); return nil }
}

func (m *model) setApps(apps []app) {
	m.apps = apps
	m.byID = make(map[string]int, len(apps))
	for i, a := range apps {
		m.byID[a.ID] = i
	}
}

// slotsShown — видна ли сетка слотов: только при пустом запросе.
func (m model) slotsShown() bool { return len(m.query) == 0 }

// slotApp — приложение в слоте i; ok — слот не пустой и приложение есть
// в системе.
func (m model) slotApp(i int) (app, bool) {
	k, ok := m.byID[m.st.Slots[i]]
	if !ok || m.st.Slots[i] == "" {
		return app{}, false
	}
	return m.apps[k], true
}

// reset — как при каждом показе: пустой запрос, выбор в начале.
func (m *model) reset() {
	m.query = m.query[:0]
	m.err = ""
	m.menu = slotMenu{}
	m.help = false
	m.touched = false
	m.refilter()
	m.place()
}

// place ставит выбор туда, где он при показе: на слот 1, если хоть один слот
// занят, иначе в начало списка. Уже что-то нажали — выбор не трогается.
func (m *model) place() {
	if m.touched {
		return
	}
	m.inSlots, m.slot = false, 0
	for i := range NSlots {
		if _, ok := m.slotApp(i); ok {
			m.inSlots = true
			break
		}
	}
}

// refilter заново подбирает приложения под запрос; выбор — первое.
func (m *model) refilter() {
	m.found = search(m.apps, string(m.query), m.rank())
	m.sel, m.top = 0, 0
	if !m.slotsShown() {
		m.inSlots = false
	}
}

// rank — частота запусков на сейчас: для порядка результатов поиска.
func (m model) rank() func(id string) float64 {
	now := m.now
	st := m.st
	return func(id string) float64 { return st.score(id, now) }
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.BackgroundColorMsg:
		m.sty = theme.ForBackground(msg.Color)

	case tea.KeyboardEnhancementsMsg:
		m.releases = msg.SupportsEventTypes()

	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.scroll()

	case tea.FocusMsg:
		// Окно показали (win+d): запрос — заново, список, окна и слоты — свежие.
		m.shown = true
		m.now = time.Now()
		m.reset()
		m.picked = m.now
		cmds := []tea.Cmd{reload(), loadWindows(), m.sync()}
		if !m.ticking {
			m.ticking = true
			cmds = append(cmds, pulse())
		}
		return m, tea.Batch(cmds...)

	case tea.BlurMsg:
		m.shown = false // окно спрятали: мигание останавливается

	case pulseMsg:
		m.now = time.Time(msg)
		if !m.shown {
			m.ticking = false
			return m, nil
		}
		return m, pulse()

	case appsMsg:
		id := m.selectedID()
		m.setApps(msg)
		m.found = search(m.apps, string(m.query), m.rank())
		m.sel = 0
		for i, k := range m.found {
			if m.apps[k].ID == id {
				m.sel = i
			}
		}
		m.scroll()
		m.place()

	case stateMsg:
		return m.synced(msg)

	case watchMsg:
		m.watch = msg.conn
		return m, nextWindowEvent(m.watch)

	case windowEventMsg:
		if !m.shown { // спрятано: окна перечитаются при показе
			return m, nextWindowEvent(m.watch)
		}
		return m, tea.Batch(loadWindows(), nextWindowEvent(m.watch))

	case windowsMsg:
		if msg.err == nil {
			m.wins = msg.wins
		}

	case focusedMsg:
		m.opening = false
		if msg.err != nil {
			return m.failed("focus · " + msg.err.Error())
		}
		m.reset()
		return m, menuwin.Hide()

	case launchedMsg:
		m.opening = false
		if msg.err != nil {
			return m.failed(msg.err.Error()) // окно остаётся: видно, что не вышло
		}
		now := time.Now()
		save := m.change(func(s *state) { s.launched(msg.id, now) })
		m.reset()
		return m, tea.Sequence(save, menuwin.Hide()) // в терминале Hide — выход: сначала записать

	case tea.KeyReleaseMsg:
		// Отпустили h (Alt могли отпустить раньше) — сетка подсказок уходит.
		if k := theme.Key(tea.KeyPressMsg(msg)); m.help && m.releases && (k == "alt+h" || k == "h") {
			m.help = false
		}

	case tea.PasteMsg:
		if !m.menu.open {
			m.paste(msg.Content)
		}

	case tea.KeyPressMsg:
		m.touched = true
		if m.menu.open {
			return m.menuKey(msg)
		}
		return m.key(msg)
	}
	return m, nil
}

// paste вставляет скопированное в поиск.
func (m *model) paste(text string) {
	m.touched = true
	q, _, ok := theme.PasteText(text, m.query, len(m.query), QueryLimit)
	if !ok {
		m.err = "paste · too long"
		return
	}
	m.query = q
	m.err = ""
	m.picked = m.now
	m.refilter()
}

// key — нажатая клавиша. Буквы и цифры — текст поиска; команды — с Alt.
func (m model) key(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	k := theme.Key(msg)
	if i, ok := altSlot(k); ok { // alt+1 … alt+0 — приложение из слота
		if a, ok := m.slotApp(i); ok {
			return m.start(a, open)
		}
		return m, nil
	}
	switch k {
	case "esc", "ctrl+c":
		m.reset()
		return m, menuwin.Hide()
	case "enter":
		if a, ok := m.selected(); ok {
			return m.start(a, open)
		}
		return m, nil
	case "shift+enter": // новый экземпляр, даже если уже запущено
		if a, ok := m.selected(); ok {
			return m.start(a, launch)
		}
		return m, nil
	case "alt+h":
		m.help = !m.help || m.releases // без сообщений об отпускании — переключатель
		return m, nil
	case "alt+a", "alt+f": // положить в слот или переложить
		if a, ok := m.selected(); ok && m.stateErr == "" {
			m.menu = slotMenu{open: true, id: a.ID, name: a.label(), ask: -1}
			if j := m.st.slotOf(a.ID); j >= 0 {
				m.menu.sel = j
			} else {
				m.menu.sel = m.firstFree()
			}
		}
		return m, nil
	case "alt+x": // убрать из слота — сразу: это легко вернуть
		if a, ok := m.selected(); ok && m.st.slotOf(a.ID) >= 0 {
			cmd := m.change(func(s *state) { s.unpin(a.ID) })
			return m, cmd
		}
		return m, nil
	case "up":
		m.move(-1)
		return m, nil
	case "down":
		m.move(+1)
		return m, nil
	case "left", "right":
		if m.inSlots {
			m.slot = (m.slot + SlotRows) % NSlots // в другую колонку, в том же ряду
		}
		return m, nil
	case "pgup":
		m.move(-max(m.listHeight()-1, 1))
		return m, nil
	case "pgdown":
		m.move(max(m.listHeight()-1, 1))
		return m, nil
	case "backspace":
		if len(m.query) == 0 {
			return m, nil // на пустом запросе — ничего (а не Esc)
		}
	}
	if q, ok := theme.EditText(msg, m.query, QueryLimit); ok {
		m.query = q
		m.err = ""
		m.picked = m.now
		m.refilter()
	}
	return m, nil
}

// start выполняет действие над приложением: open или launch.
func (m model) start(a app, do func(app) tea.Cmd) (tea.Model, tea.Cmd) {
	if m.opening {
		return m, nil
	}
	m.opening = true
	m.err = ""
	return m, do(a)
}

// altSlot — номер слота для alt+1 … alt+0.
func altSlot(k string) (int, bool) {
	if len(k) != len("alt+1") || k[:4] != "alt+" || k[4] < '0' || k[4] > '9' {
		return 0, false
	}
	return (int(k[4]-'0') + 9) % 10, true
}

// firstFree — первый пустой слот; все заняты — первый.
func (m model) firstFree() int {
	for i, id := range m.st.Slots {
		if id == "" {
			return i
		}
	}
	return 0
}

// menuKey — клавиша в меню слотов. Цифра или Enter выбирает слот; занятый
// другим приложением — вопрос «replace?», его подтверждает Enter. Esc
// снимает вопрос, без вопроса — закрывает меню; любая другая клавиша
// тоже снимает вопрос.
func (m model) menuKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	k := theme.Key(msg)
	if k == "backspace" {
		k = "esc" // Backspace вне поля — то же, что Esc
	}
	asked := m.menu.ask
	m.menu.ask = -1
	switch k {
	case "esc":
		if asked < 0 {
			m.menu = slotMenu{}
		}
		return m, nil
	case "up":
		m.menu.sel = (m.menu.sel + NSlots - 1) % NSlots
		return m, nil
	case "down":
		m.menu.sel = (m.menu.sel + 1) % NSlots
		return m, nil
	case "left", "right":
		m.menu.sel = (m.menu.sel + SlotRows) % NSlots
		return m, nil
	case "enter":
		if asked >= 0 {
			return m.pinTo(asked) // подтверждение
		}
		return m.chooseSlot(m.menu.sel)
	}
	if len(k) == 1 && k[0] >= '0' && k[0] <= '9' {
		i := (int(k[0]-'0') + 9) % 10
		m.menu.sel = i
		if asked == i {
			m.menu.ask = i // та же цифра ещё раз — вопрос остаётся, подтверждает Enter
			return m, nil
		}
		return m.chooseSlot(i)
	}
	return m, nil
}

// chooseSlot — выбран слот i: пустой или свой — сразу, занятый другим —
// вопрос.
func (m model) chooseSlot(i int) (tea.Model, tea.Cmd) {
	if id := m.st.Slots[i]; id != "" && id != m.menu.id {
		if _, ok := m.byID[id]; ok { // приложения из слота уже нет — место свободно
			m.menu.ask = i
			return m, nil
		}
	}
	return m.pinTo(i)
}

// pinTo кладёт приложение меню в слот i и закрывает меню. Выбор — на нём.
func (m model) pinTo(i int) (tea.Model, tea.Cmd) {
	id := m.menu.id
	cmd := m.change(func(s *state) { s.pin(id, i) })
	m.menu = slotMenu{}
	if m.inSlots {
		m.slot = i
	}
	return m, cmd
}

// move сдвигает выбор на d строк. При пустом запросе сетка слотов и
// список — одно целое: вниз из нижнего ряда слотов — в список, вверх из
// начала списка — в нижний ряд слотов.
func (m *model) move(d int) {
	if m.inSlots {
		row := m.slot%SlotRows + d
		switch {
		case row < 0:
			row = 0
		case row >= SlotRows:
			if len(m.found) > 0 {
				m.inSlots = false
				m.sel = min(row-SlotRows, len(m.found)-1)
				m.scroll()
				return
			}
			row = SlotRows - 1
		}
		m.slot = m.slot/SlotRows*SlotRows + row
		return
	}
	if len(m.found) == 0 {
		if m.slotsShown() && d < 0 {
			m.inSlots, m.slot = true, SlotRows-1
		}
		return
	}
	if m.sel+d < 0 && m.slotsShown() {
		m.inSlots, m.slot = true, SlotRows-1
		return
	}
	m.sel = min(max(m.sel+d, 0), len(m.found)-1)
	m.scroll()
}

// scroll сдвигает видимую часть списка так, чтобы выбор был виден.
func (m *model) scroll() {
	h := max(m.listHeight(), 1)
	m.top = min(m.top, m.sel)
	m.top = max(m.top, m.sel-h+1)
	m.top = max(min(m.top, len(m.found)-h), 0)
}

// selected — выбранное приложение: в слоте или в списке.
func (m model) selected() (app, bool) {
	if m.inSlots {
		return m.slotApp(m.slot)
	}
	if m.sel < 0 || m.sel >= len(m.found) {
		return app{}, false
	}
	return m.apps[m.found[m.sel]], true
}

func (m model) selectedID() string {
	a, _ := m.selected()
	return a.ID
}
