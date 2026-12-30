package main

import (
	"errors"
	"time"

	tea "charm.land/bubbletea/v2"

	"mos/internal/menuwin"
	"mos/internal/notify"
	"mos/internal/theme"
)

// QueryLimit — самый длинный запрос поиска, в знаках.
const QueryLimit = 64

// Вопросы у строки: их подтверждает Enter.
const (
	askNone   = iota
	askDelete // alt+x: «delete?» у выбранной записи
	askClear  // alt+r: «clear?» — вся история, кроме закрепов
)

// Сообщения.
type (
	// loadedMsg — свежие история и закрепы.
	loadedMsg struct {
		gen     int
		hist    []entry
		pins    []pin
		pinned  map[string]bool // номера записей истории, которые закреплены
		keep    string          // какую строку выбрать ("" — ту же, что была)
		err     error           // история не прочиталась
		pinsErr error           // файл закрепов не прочитался
	}
	// currentMsg — что сейчас в буфере.
	currentMsg struct {
		gen int
		id  string // запись истории, которая сейчас в буфере ("" — никакая)
		cur []byte
	}
	copiedMsg struct{ err error } // запись положена в буфер (или нет)
	doneMsg   struct {            // закрепы или история изменились (или нет)
		err  error
		keep string // какую строку потом выбрать
	}
	pulseMsg time.Time
)

// row — строка списка: закреп (pin ≥ 0) или запись истории (hist ≥ 0).
type row struct{ pin, hist int }

type model struct {
	pins   []pin
	hist   []entry
	pinned map[string]bool // записи истории, которые закреплены: в списке их нет
	sums   *sums
	curID  string
	cur    []byte

	// Пока идёт чтение или действие (busy), клавиши ждут в queue и
	// выполняются по свежему списку: быстрые win+v, Enter берут новую
	// запись, а не ту, что была первой в прошлый раз.
	gen    int  // номер последнего чтения: ответы прошлых не нужны
	busy   bool // список сейчас сменится
	opened bool // окно только что показали: выбор будет на первой строке
	queue  []tea.Msg

	query []rune
	rows  []row // подходящие под запрос: сначала закрепы, потом история
	npins int   // сколько из rows — закрепы
	sel   int
	top   int
	ask   int // вопрос у выбранной строки (askDelete) или у всей истории (askClear)

	width, height int
	sty           theme.Styles
	now           time.Time
	picked        time.Time // когда поле поиска получило ввод: каретка коротко гаснет
	shown         bool
	ticking       bool
	help          bool // alt+h зажата: подсказки сеткой
	releases      bool // терминал сообщает об отпускании клавиш

	err     string // что-то не вышло: подпись в нижней рамке
	pinsErr string // файл закрепов не читается: видно всё время, пока его не поправят
}

func newModel() model {
	return model{sums: &sums{}, busy: true, opened: true, sty: theme.New(), now: time.Now()}
}

// Busy — идёт чтение или действие (menuwin.Model).
func (m model) Busy() bool { return m.busy }

func (m model) Init() tea.Cmd { return tea.Batch(tea.RequestBackgroundColor, m.load("")) }

// reload заново читает историю и закрепы; потом выбирается строка keep
// ("" — та же, что сейчас).
func (m *model) reload(keep string) tea.Cmd {
	m.gen++
	m.busy = true
	return m.load(keep)
}

func (m model) load(keep string) tea.Cmd {
	gen, sums, pins := m.gen, m.sums, m.pins
	return func() tea.Msg {
		msg := loadedMsg{gen: gen, keep: keep}
		if msg.pins, msg.pinsErr = loadPins(); msg.pinsErr != nil {
			msg.pins = pins // прежние, если были, остаются на экране
		}
		msg.hist, msg.err = listHistory()
		msg.pinned = sums.pinned(msg.hist, msg.pins)
		return msg
	}
}

// readCurrent читает буфер — отдельно от истории: программа, у которой он
// сейчас, может отвечать долго. В буфере — та запись истории, содержимое
// которой совпадает с ним; проверяется только первая: всё скопированное
// служба сразу кладёт наверх.
func (m model) readCurrent() tea.Cmd {
	gen, first := m.gen, ""
	if len(m.hist) > 0 {
		first = m.hist[0].ID
	}
	return func() tea.Msg {
		msg := currentMsg{gen: gen, cur: current()}
		if first != "" && len(msg.cur) > 0 {
			if data, err := decode(first); err == nil && same(data, msg.cur) {
				msg.id = first
			}
		}
		return msg
	}
}

func pulse() tea.Cmd {
	return tea.Every(theme.PulseFrame, func(t time.Time) tea.Msg { return pulseMsg(t) })
}

// refilter заново подбирает строки под запрос; выбор — первая.
func (m *model) refilter() {
	vs := theme.QueryVariants(string(m.query))
	m.rows = nil
	for i, p := range m.pins {
		if theme.MatchQuery(p.Preview, vs) {
			m.rows = append(m.rows, row{pin: i, hist: -1})
		}
	}
	m.npins = len(m.rows)
	for i, e := range m.hist {
		if !m.pinned[e.ID] && theme.MatchQuery(e.Preview, vs) {
			m.rows = append(m.rows, row{pin: -1, hist: i})
		}
	}
	m.sel, m.top = 0, 0
	m.scroll()
}

// reset — как при каждом показе: пустой запрос, выбор в начале.
func (m *model) reset() {
	m.query = nil
	m.queue = nil
	m.err = ""
	m.ask = askNone
	m.help = false
	m.refilter()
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
		// Окно показали (win+v): запрос — заново, история — свежая.
		m.shown = true
		m.now = time.Now()
		m.reset()
		m.picked = m.now
		m.opened = true
		cmds := []tea.Cmd{m.reload("")}
		if !m.ticking {
			m.ticking = true
			cmds = append(cmds, pulse())
		}
		return m, tea.Batch(cmds...)

	case tea.BlurMsg:
		m.shown = false
		m.ask = askNone
		m.queue = nil

	case pulseMsg:
		m.now = time.Time(msg)
		if !m.shown {
			m.ticking = false
			return m, nil
		}
		return m, pulse()

	case loadedMsg:
		if msg.gen != m.gen {
			return m, nil // уже читается заново
		}
		return m.loaded(msg)

	case currentMsg:
		if msg.gen == m.gen {
			m.curID, m.cur = msg.id, msg.cur
		}

	case copiedMsg:
		if msg.err != nil {
			return m.failed("copy · "+msg.err.Error(), "") // окно остаётся: видно, что не вышло
		}
		m.busy = false
		m.reset()
		return m, menuwin.Hide()

	case doneMsg:
		if msg.err != nil {
			return m.failed(msg.err.Error(), msg.keep)
		}
		cmd := m.reload(msg.keep)
		return m, cmd

	case tea.KeyReleaseMsg:
		if k := theme.Key(tea.KeyPressMsg(msg)); m.help && m.releases && (k == "alt+h" || k == "h") {
			m.help = false
		}

	case tea.PasteMsg:
		if m.busy {
			m.queue = append(m.queue, msg)
			return m, nil
		}
		return m.paste(msg.Content), nil

	case tea.KeyPressMsg:
		switch theme.Key(msg) {
		case "esc", "ctrl+c", "alt+h": // не про список: ждать его незачем
		default:
			if m.busy {
				m.queue = append(m.queue, msg)
				return m, nil
			}
		}
		return m.key(msg)
	}
	return m, nil
}

// loaded принимает свежий список. Окно только что показали — выбрана
// первая строка, иначе выбор остаётся на своей. Потом выполняются
// клавиши, которые ждали этого списка.
func (m model) loaded(msg loadedMsg) (tea.Model, tea.Cmd) {
	keep, at := msg.keep, m.sel
	if keep == "" {
		keep = m.selectedKey()
	}
	m.hist, m.pins, m.pinned = msg.hist, msg.pins, msg.pinned
	m.pinsErr = ""
	if msg.pinsErr != nil {
		m.pinsErr = "pins · " + msg.pinsErr.Error()
	}
	m.refilter()
	if !m.opened {
		m.sel = at
		m.selectKey(keep)
	}
	m.opened, m.busy = false, false
	if msg.err != nil {
		m.err = "history · " + msg.err.Error()
		m.queue = nil // список не свежий: вслепую ничего не делаем
	}
	cmds := []tea.Cmd{m.readCurrent()}
	for len(m.queue) > 0 && !m.busy {
		next := m.queue[0]
		m.queue = m.queue[1:]
		mm, cmd := m.Update(next)
		m = mm.(model)
		cmds = append(cmds, cmd)
	}
	return m, tea.Batch(cmds...)
}

// failed — действие не вышло: ошибка и свежий список. То, что нажали
// следом, рассчитывало на удачу и отменяется. Окно уже спрятано — ошибку
// показывает уведомление.
func (m model) failed(err, keep string) (tea.Model, tea.Cmd) {
	m.err = err
	m.queue = nil
	cmds := []tea.Cmd{m.reload(keep)}
	if !m.shown {
		cmds = append(cmds, func() tea.Msg { notify.Error("clip", err); return nil })
	}
	return m, tea.Batch(cmds...)
}

// do выполняет действие в фоне; клавиши ждут его конца, поэтому действия
// идут по очереди. keep — какую строку потом выбрать.
func (m *model) do(name, keep string, f func() error) tea.Cmd {
	m.busy = true
	m.err = ""
	return func() tea.Msg {
		err := f()
		if err != nil {
			err = errors.New(name + " · " + err.Error())
		}
		return doneMsg{err, keep}
	}
}

// paste вставляет скопированное в поиск.
func (m model) paste(text string) model {
	m.ask = askNone
	q, _, ok := theme.PasteText(text, m.query, len(m.query), QueryLimit)
	if !ok {
		m.err = "paste · too long"
		return m
	}
	m.query = q
	m.err = ""
	m.picked = m.now
	m.refilter()
	return m
}

// key — нажатая клавиша. Буквы и цифры — текст поиска; команды — с Alt.
// Вопрос («delete?», «clear?») подтверждает Enter; повторное нажатие
// клавиши действия его не меняет; Esc только снимает его, любая другая
// клавиша — тоже снимает и делает своё.
func (m model) key(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	k := theme.Key(msg)
	asked := m.ask
	if asked != askNone {
		switch {
		case k == "enter":
			m.ask = askNone
			return m.confirm(asked)
		case k == "esc" || k == "backspace" && len(m.query) == 0:
			m.ask = askNone
			return m, nil
		case k == "alt+x" && asked == askDelete, k == "alt+r" && asked == askClear:
			return m, nil // двойное нажатие не выполняет действие
		}
		m.ask = askNone
	}
	switch k {
	case "esc", "ctrl+c":
		m.reset()
		return m, menuwin.Hide()
	case "enter":
		return m.copySelected()
	case "alt+f": // закрепить или снять закреп
		return m.togglePin()
	case "alt+x":
		if len(m.rows) > 0 {
			m.ask = askDelete
		}
		return m, nil
	case "alt+r":
		if len(m.hist) > 0 {
			m.ask = askClear
		}
		return m, nil
	case "alt+up":
		return m.movePin(-1)
	case "alt+down":
		return m.movePin(+1)
	case "alt+h":
		m.help = !m.help || m.releases // без сообщений об отпускании — переключатель
		return m, nil
	case "up":
		m.move(-1)
		return m, nil
	case "down":
		m.move(+1)
		return m, nil
	case "pgup":
		m.move(-max(m.listHeight()-1, 1))
		return m, nil
	case "pgdown":
		m.move(max(m.listHeight()-1, 1))
		return m, nil
	case "home":
		m.move(-len(m.rows))
		return m, nil
	case "end":
		m.move(len(m.rows))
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

// copySelected кладёт выбранную запись в буфер; потом окно прячется.
func (m model) copySelected() (tea.Model, tea.Cmd) {
	r, ok := m.selected()
	if !ok {
		return m, nil
	}
	m.err = ""
	m.busy = true
	if r.pin >= 0 {
		p := m.pins[r.pin]
		return m, func() tea.Msg { return copiedMsg{copyData(p.content(), p.Mime)} }
	}
	e, old := m.hist[r.hist], m.hist
	return m, func() tea.Msg {
		data, err := decodeEntry(e, old)
		if err == nil {
			err = copyData(data, e.Mime)
		}
		return copiedMsg{err}
	}
}

// togglePin — alt+f: запись истории — закрепить (в конец закрепов),
// закреп — снять сразу: это легко вернуть, он снова в истории.
func (m model) togglePin() (tea.Model, tea.Cmd) {
	r, ok := m.selected()
	if !ok {
		return m, nil
	}
	if r.pin >= 0 {
		p := m.pins[r.pin]
		cmd := m.do("unpin", "", func() error { return unpin(p) })
		return m, cmd
	}
	e, old := m.hist[r.hist], m.hist
	m.busy = true
	m.err = ""
	return m, func() tea.Msg {
		data, err := decodeEntry(e, old)
		p := newPin(e, data)
		if err == nil {
			err = addPin(p)
		}
		if err != nil {
			return doneMsg{err: errors.New("pin · " + err.Error())}
		}
		return doneMsg{keep: pinKey(p)} // выбор — на новом закрепе
	}
}

// confirm выполняет подтверждённое Enter действие.
func (m model) confirm(what int) (tea.Model, tea.Cmd) {
	switch what {
	case askClear: // вся история; закрепы остаются
		cmd := m.do("clear", "", wipe)
		return m, cmd
	case askDelete:
		r, ok := m.selected()
		if !ok {
			return m, nil
		}
		var f func() error
		if r.hist >= 0 {
			e := m.hist[r.hist]
			f = func() error { return deleteEntries([]entry{e}) }
		} else {
			p := m.pins[r.pin]
			f = func() error { return deletePin(p) }
		}
		cmd := m.do("delete", "", f)
		return m, cmd
	}
	return m, nil
}

// movePin — alt+↑/↓: сдвинуть выбранный закреп. Только без запроса:
// порядок видно целиком.
func (m model) movePin(d int) (tea.Model, tea.Cmd) {
	r, ok := m.selected()
	if !ok || r.pin < 0 || len(m.query) > 0 {
		return m, nil
	}
	if j := r.pin + d; j < 0 || j >= len(m.pins) {
		return m, nil
	}
	p := m.pins[r.pin]
	cmd := m.do("order", pinKey(p), func() error { return shiftPin(p.sum, d) })
	return m, cmd
}

// move сдвигает выбор на d строк.
func (m *model) move(d int) {
	if len(m.rows) == 0 {
		return
	}
	m.sel = min(max(m.sel+d, 0), len(m.rows)-1)
	m.scroll()
}

// scroll сдвигает видимую часть так, чтобы выбор был виден.
func (m *model) scroll() {
	h := max(m.listHeight(), 1)
	if m.sel >= m.npins {
		h-- // линия между закрепами и историей — тоже строка
	}
	h = max(h, 1)
	m.top = min(m.top, m.sel)
	m.top = max(m.top, m.sel-h+1)
	m.top = max(min(m.top, len(m.rows)-h), 0)
}

// selected — выбранная строка.
func (m model) selected() (row, bool) {
	if m.sel < 0 || m.sel >= len(m.rows) {
		return row{}, false
	}
	return m.rows[m.sel], true
}

// selectedKey — чем узнать выбранную строку, когда список перечитан:
// закреп — по содержимому, запись истории — по номеру.
func (m model) selectedKey() string {
	r, ok := m.selected()
	switch {
	case !ok:
		return ""
	case r.pin >= 0:
		return pinKey(m.pins[r.pin])
	}
	return "hist\x00" + m.hist[r.hist].ID
}

func pinKey(p pin) string { return "pin\x00" + string(p.sum[:]) }

func (m *model) selectKey(k string) {
	old := m.sel
	for i := range m.rows {
		m.sel = i
		if m.selectedKey() == k {
			m.scroll()
			return
		}
	}
	m.sel = min(old, max(len(m.rows)-1, 0)) // строки больше нет — выбор на том же месте
	if m.ask != askNone {                   // вопрос был не об этой строке, и Enter, который ждал, — тоже
		m.ask, m.queue = askNone, nil
	}
	m.scroll()
}

// isCurrent — в буфере ли сейчас строка r.
func (m model) isCurrent(r row) bool {
	if r.pin >= 0 {
		return same(m.pins[r.pin].content(), m.cur)
	}
	return m.hist[r.hist].ID == m.curID
}
