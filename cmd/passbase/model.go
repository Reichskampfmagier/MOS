package main

import (
	"errors"
	"slices"
	"time"

	tea "charm.land/bubbletea/v2"

	"mos/internal/lagebase"
	"mos/internal/menuwin"
	"mos/internal/notify"
	"mos/internal/theme"
)

// QueryLimit — самый длинный запрос поиска, в знаках.
const QueryLimit = 64

// checkEvery — как часто окно смотрит, не открыли ли (или закрыли) архив и не
// кончился ли срок кармана.
const checkEvery = time.Second

type (
	// loadedMsg — свежие имена строк и что в кармане.
	loadedMsg struct {
		gen     int
		path    string
		rows    []listed
		err     error // база недоступна
		held    held
		heldErr error
	}
	putMsg struct { // строка в кармане (или нет)
		gen int
		err error
	}
	clearedMsg struct{ err error } // карман пуст (или нет)
	pulseMsg   time.Time
)

type model struct {
	all  []listed // строки базы по алфавиту
	path string   // её файл
	held held     // что в кармане
	lost error    // почему базы нет

	// Пока идёт чтение или действие (busy), клавиши ждут в queue: быстрые
	// win+p, Enter берут строку из свежего списка.
	gen    int
	busy   bool
	opened bool // окно только что показали: выбор будет на первой строке
	queue  []tea.Msg

	query []rune
	rows  []listed // подходящие под запрос; первая — та, что в кармане
	sel   int
	top   int
	ask   bool // alt+x: «clear?»

	width, height int
	sty           theme.Styles
	now           time.Time
	checked       time.Time
	picked        time.Time // когда поле поиска получило ввод: каретка коротко гаснет
	shown         bool
	ticking       bool
	help          bool // alt+h зажата: подсказки сеткой
	releases      bool // терминал сообщает об отпускании клавиш

	err string // что-то не вышло: подпись в нижней рамке
}

func newModel() model {
	return model{busy: true, opened: true, sty: theme.New(), now: time.Now()}
}

// Busy — идёт чтение или действие (menuwin.Model).
func (m model) Busy() bool { return m.busy }

func (m model) Init() tea.Cmd { return tea.Batch(tea.RequestBackgroundColor, m.load()) }

func (m *model) reload() tea.Cmd {
	m.gen++
	m.busy, m.checked = true, m.now
	return m.load()
}

func (m model) load() tea.Cmd {
	gen := m.gen
	return func() tea.Msg {
		msg := loadedMsg{gen: gen}
		msg.path, msg.rows, msg.err = listRows()
		msg.held, msg.heldErr = showHeld()
		return msg
	}
}

func pulse() tea.Cmd {
	return tea.Every(theme.PulseFrame, func(t time.Time) tea.Msg { return pulseMsg(t) })
}

// refilter заново подбирает строки под запрос; выбор — первая. Строка в
// кармане — всегда первой, и без базы — тоже.
func (m *model) refilter() {
	vs := theme.QueryVariants(string(m.query))
	m.rows = nil
	if m.held.ID != "" && theme.MatchQuery(m.held.Name, vs) {
		m.rows = append(m.rows, listed{m.held.ID, m.held.Name})
	}
	for _, r := range m.all {
		if r.ID != m.held.ID && theme.MatchQuery(r.Name, vs) {
			m.rows = append(m.rows, r)
		}
	}
	m.sel, m.top = 0, 0
	m.scroll()
}

// reset — как при каждом показе: пустой запрос, выбор в начале.
func (m *model) reset() {
	m.query, m.queue, m.err, m.ask, m.help = nil, nil, "", false, false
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

	case tea.FocusMsg: // окно показали (win+p)
		m.shown = true
		m.now = time.Now()
		m.reset()
		m.picked, m.opened = m.now, true
		cmds := []tea.Cmd{m.reload()}
		if !m.ticking {
			m.ticking = true
			cmds = append(cmds, pulse())
		}
		return m, tea.Batch(cmds...)

	case tea.BlurMsg:
		m.shown, m.ask, m.queue = false, false, nil

	case pulseMsg:
		m.now = time.Time(msg)
		if !m.shown {
			m.ticking = false
			return m, nil
		}
		if !m.busy && m.now.Sub(m.checked) >= checkEvery && m.stale() {
			return m, tea.Batch(pulse(), m.reload())
		}
		return m, pulse()

	case loadedMsg:
		if msg.gen == m.gen {
			return m.loaded(msg)
		}

	case putMsg:
		if msg.err != nil {
			return m.failed(msg.err.Error())
		}
		if msg.gen != m.gen { // окно успели спрятать и открыть снова: оно уже другое
			return m, m.reload()
		}
		m.busy = false
		m.reset()
		return m, menuwin.Hide()

	case clearedMsg:
		if msg.err != nil {
			return m.failed("clear · " + msg.err.Error())
		}
		return m, m.reload()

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

// stale — список на экране уже не тот: базы не было и её ждут, она пропала
// или кончился срок кармана.
func (m model) stale() bool {
	return m.lost != nil || !lagebase.IsFile(m.path) || m.held.ID != "" && !m.now.Before(m.held.Until)
}

// loaded принимает свежий список. Окно только что показали — выбрана первая
// строка, иначе выбор остаётся на своей. Потом выполняются клавиши, которые
// ждали списка.
func (m model) loaded(msg loadedMsg) (tea.Model, tea.Cmd) {
	keep, at := "", m.sel
	if r, ok := m.selected(); ok {
		keep = r.ID
	}
	m.all, m.path, m.lost, m.held = msg.rows, msg.path, msg.err, msg.held
	m.refilter()
	if i := slices.IndexFunc(m.rows, func(r listed) bool { return r.ID == keep }); !m.opened {
		if i < 0 {
			i, m.ask = min(at, max(len(m.rows)-1, 0)), false
		}
		m.sel = i
		m.scroll()
	}
	m.ask = m.ask && m.held.ID != ""
	m.opened, m.busy = false, false
	if msg.heldErr != nil {
		m.err, m.queue = "pocket · "+msg.heldErr.Error(), nil
	}
	var cmds []tea.Cmd
	for len(m.queue) > 0 && !m.busy {
		next := m.queue[0]
		m.queue = m.queue[1:]
		mm, cmd := m.Update(next)
		m = mm.(model)
		cmds = append(cmds, cmd)
	}
	return m, tea.Batch(cmds...)
}

// failed — действие не вышло: ошибка и свежий список. Окно уже спрятано —
// ошибку показывает уведомление.
func (m model) failed(err string) (tea.Model, tea.Cmd) {
	m.err, m.queue = err, nil
	cmds := []tea.Cmd{m.reload()}
	if !m.shown {
		cmds = append(cmds, func() tea.Msg { notify.Error("passbase", err); return nil })
	}
	return m, tea.Batch(cmds...)
}

// paste вставляет скопированное в поиск.
func (m model) paste(text string) model {
	m.ask = false
	q, _, ok := theme.PasteText(text, m.query, len(m.query), QueryLimit)
	if !ok {
		m.err = "paste · too long"
		return m
	}
	m.typed(q)
	return m
}

func (m *model) typed(q []rune) {
	m.query, m.err, m.picked = q, "", m.now
	m.refilter()
}

// key — нажатая клавиша. Буквы и цифры — текст поиска; команды — с Alt.
// «clear?» подтверждает Enter; повторное alt+x ничего не меняет.
func (m model) key(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	k := theme.Key(msg)
	if m.ask {
		switch {
		case k == "enter":
			m.ask, m.busy, m.err = false, true, ""
			return m, func() tea.Msg { return clearedMsg{clearPocket()} }
		case k == "esc" || k == "backspace" && len(m.query) == 0:
			m.ask = false
			return m, nil
		case k == "alt+x":
			return m, nil
		}
		m.ask = false
	}
	switch k {
	case "esc", "ctrl+c":
		m.reset()
		return m, menuwin.Hide()
	case "enter":
		r, ok := m.selected()
		if !ok {
			return m, nil
		}
		if !m.inBase(r) { // осталась только в кармане
			if m.lost == nil {
				m.err = errNoRow.Error()
			}
			return m, nil
		}
		m.busy, m.err = true, ""
		gen := m.gen
		return m, func() tea.Msg {
			e, err := readRow(r.ID)
			if err == nil && len(e.Values) == 0 {
				err = errors.New("nothing to paste")
			}
			if err == nil {
				err = putRow(e)
			}
			return putMsg{gen, err}
		}
	case "alt+x":
		if m.ask = m.held.ID != ""; m.ask { // вопрос — у самой строки: она первая, если её не спрятал поиск
			if len(m.rows) == 0 || m.rows[0].ID != m.held.ID {
				m.typed(nil)
			}
			m.sel = 0
			m.scroll()
		}
		return m, nil
	case "alt+h":
		m.help = !m.help || m.releases // без сообщений об отпускании — переключатель
		return m, nil
	case "up":
		m.move(-1)
		return m, nil
	case "down":
		m.move(1)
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
		m.typed(q)
	}
	return m, nil
}

// inBase — строка r есть в базе: та, что в кармане, может остаться и без неё.
func (m model) inBase(r listed) bool {
	return slices.ContainsFunc(m.all, func(x listed) bool { return x.ID == r.ID })
}

func (m *model) move(d int) {
	m.sel = min(max(m.sel+d, 0), max(len(m.rows)-1, 0))
	m.scroll()
}

// scroll сдвигает видимую часть так, чтобы выбор был виден.
func (m *model) scroll() {
	h := max(m.listHeight(), 1)
	m.top = max(min(m.top, m.sel), m.sel-h+1)
	m.top = max(min(m.top, len(m.rows)-h), 0)
}

func (m model) selected() (listed, bool) {
	if m.sel < 0 || m.sel >= len(m.rows) {
		return listed{}, false
	}
	return m.rows[m.sel], true
}
