package main

// aliastool — строчная утилита MagicOS для алиасов шелла входа. Показывает
// алиасы из rc-файла (~/.bashrc или ~/.zshrc): F или Enter правит команду
// выбранного алиаса, a добавляет новый (имя + команда), x убирает с
// подтверждением. Свои алиасы утилита держит в блоке-маркерах rc-файла.

import (
	"errors"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"magicos/internal/theme"
)

// NameLimit — самое длинное имя алиаса, в знаках.
const NameLimit = 64

// CommandLimit — самая длинная команда, в знаках: с запасом, команды сюда
// вставляют целиком.
const CommandLimit = 4096

// Виды.
const (
	viewList    = iota // список алиасов
	viewAddName        // ввод нового имени
	viewAddCmd         // ввод команды нового алиаса
	viewEditCmd        // правка команды выбранного алиаса
)

// Сообщения.
type pulseMsg time.Time

type model struct {
	st    theme.Styles
	store *store

	rows   []entry
	view   int
	cursor int
	top    int  // первая видимая строка списка
	ask    bool // «delete?» у выбранной строки

	field   []rune // поле ввода: имя при добавлении, команда при добавке и правке
	pos     int    // каретка в поле: индекс следующего знака
	newName string // viewAddCmd: имя, введённое на предыдущем шаге
	editing entry  // viewEditCmd: строка, которую правим

	width, height int
	quit          bool
	status        string
	statusErr     bool
	help          bool // h зажата: подсказки сеткой
	releases      bool // терминал сообщает об отпускании клавиш

	now     time.Time
	picked  time.Time // когда поле получило выбор: каретка коротко гаснет
	ticking bool
}

func newModel(s *store) model {
	m := model{st: theme.New(), store: s, now: time.Now()}
	m.rebuildRows(entry{})
	return m
}

func (m model) Init() tea.Cmd { return tea.RequestBackgroundColor }

func pulse() tea.Cmd {
	return tea.Every(theme.PulseFrame, func(t time.Time) tea.Msg { return pulseMsg(t) })
}

// rebuildRows — строки из файла, отсортированные по имени. Выбор — на алиасе
// keep (имя, а у одинаковых имён — и та же строка файла); пустой keep —
// остаётся на выбранном; такого больше нет — выбор в конец списка.
func (m *model) rebuildRows(keep entry) {
	if sel, ok := m.selected(); ok && keep.name == "" {
		keep = sel
	}
	m.rows = m.store.entries()
	slices.SortStableFunc(m.rows, func(a, b entry) int {
		return strings.Compare(strings.ToLower(a.name), strings.ToLower(b.name))
	})
	same := func(e entry) bool { return e.name == keep.name }
	m.cursor = slices.IndexFunc(m.rows, func(e entry) bool { return same(e) && e.line == keep.line })
	if m.cursor < 0 {
		m.cursor = slices.IndexFunc(m.rows, same)
	}
	switch {
	case m.cursor >= 0:
	case keep.name != "":
		m.cursor = len(m.rows) - 1 // выбранной строки больше нет — выбор в конце
	case len(m.rows) > 0:
		m.cursor = 0
	}
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	next, cmd := m.update(msg)
	next.scroll()
	return next, cmd
}

// scroll — видимое окно списка вслед за выбором.
func (m *model) scroll() {
	n := m.listHeight()
	m.top = min(max(m.top, m.cursor-n+1), max(m.cursor, 0), max(len(m.rows)-n, 0))
}

// listHeight — сколько строк списка влезает в терминал: без строки
// состояния и подсказок. Высота неизвестна — все.
func (m model) listHeight() int {
	if m.height <= 0 {
		return max(len(m.rows), 1)
	}
	n := m.height - 1
	if m.status != "" {
		n--
	}
	return max(n, 1)
}

func (m model) update(msg tea.Msg) (model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.BackgroundColorMsg:
		m.st = theme.ForBackground(msg.Color)

	case tea.KeyboardEnhancementsMsg:
		m.releases = msg.SupportsEventTypes()

	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height

	case pulseMsg:
		m.now = time.Time(msg)
		if m.view == viewList {
			m.ticking = false // поля нет — карточке мигать нечем
			return m, nil
		}
		return m, pulse()

	case tea.KeyReleaseMsg:
		// Отпустили h (Alt могли отпустить раньше) — сетка подсказок уходит.
		if k := theme.Key(tea.KeyPressMsg(msg)); m.help && m.releases && k == "h" {
			m.help = false
		}

	case tea.PasteMsg:
		if m.view != viewList {
			m.paste(msg.Content)
		}

	case tea.KeyPressMsg:
		return m.key(msg)
	}
	return m, nil
}

// limit — предел поля ввода, которое сейчас открыто.
func (m model) limit() int {
	if m.view == viewAddName {
		return NameLimit
	}
	return CommandLimit
}

// paste — вставка в поле на место каретки. Не влезает — поле прежнее.
func (m *model) paste(text string) {
	m.status, m.statusErr = "", false
	out, pos, ok := theme.PasteText(text, m.field, m.pos, m.limit())
	if !ok {
		m.status, m.statusErr = "too long", true
		return
	}
	m.field, m.pos = out, pos
}

// openField — поле ввода view с текстом text, каретка в конце и мигает.
func (m *model) openField(view int, text string) tea.Cmd {
	m.view, m.help = view, false
	m.field = []rune(text)
	m.pos = len(m.field)
	m.picked = m.now
	return m.beginPulse()
}

func (m model) key(msg tea.KeyPressMsg) (model, tea.Cmd) {
	m.status, m.statusErr = "", false // о прошлом действии уже прочитали
	switch m.view {
	case viewAddName:
		return m.addNameKey(msg)
	case viewAddCmd, viewEditCmd:
		return m.cmdKey(msg)
	}
	return m.listKey(msg)
}

// listKey — нажатая клавиша. Вопрос («delete?») подтверждает Enter;
// повторное нажатие клавиши действия его не меняет; Esc только снимает
// его, любая другая клавиша — тоже снимает и делает своё.
func (m model) listKey(msg tea.KeyPressMsg) (model, tea.Cmd) {
	k := theme.Key(msg)
	if k == "backspace" {
		k = "esc" // Backspace вне текстовых полей — то же, что Esc
	}
	if m.ask {
		switch k {
		case "enter":
			return m.delete()
		case "esc":
			m.ask = false
			return m, nil
		case "x":
			return m, nil // двойное нажатие не выполняет действие
		}
		m.ask = false
	}
	switch k {
	case "q", "ctrl+c", "esc":
		m.quit = true
		return m, tea.Quit
	case "up", "k":
		m.move(-1)
	case "down", "j":
		m.move(+1)
	case "enter", "f":
		if e, ok := m.selected(); ok && !m.byHand(e) {
			m.editing = e
			return m, m.openField(viewEditCmd, e.value)
		}
	case "a":
		return m, m.openField(viewAddName, "")
	case "x":
		if e, ok := m.selected(); ok && !m.byHand(e) {
			m.ask = true
		}
	case "h":
		m.help = !m.help || m.releases // без сообщений об отпускании — переключатель
	}
	return m, nil
}

// byHand — строку алиаса e утилита не меняет: «edit by hand».
func (m *model) byHand(e entry) bool {
	if e.locked {
		m.status = ErrLocked.Error()
	}
	return e.locked
}

// delete — подтверждённый «delete?»: убрать алиас из файла.
func (m model) delete() (model, tea.Cmd) {
	m.ask = false
	e, ok := m.selected()
	if !ok {
		return m, nil
	}
	m.saved(m.store.remove(e), entry{})
	return m, nil
}

// saved — итог правки файла: список — заново из файла, выбор — на keep.
func (m *model) saved(err error, keep entry) {
	m.rebuildRows(keep)
	m.status, m.statusErr = "saved · restart shell", false
	if err != nil {
		m.status, m.statusErr = "not saved · "+err.Error(), true
	}
}

// backToList — из поля обратно к списку алиасов.
func (m model) backToList() (model, tea.Cmd) {
	m.view = viewList
	return m, nil
}

// beginPulse — тик мигания каретки: если тик уже назначен, новый не нужен.
func (m *model) beginPulse() tea.Cmd {
	if m.ticking {
		return nil
	}
	m.ticking = true
	return pulse()
}

func (m *model) move(d int) {
	if len(m.rows) == 0 {
		return
	}
	m.cursor = min(max(m.cursor+d, 0), len(m.rows)-1)
}

func (m model) selected() (entry, bool) {
	if m.cursor < 0 || m.cursor >= len(m.rows) {
		return entry{}, false
	}
	return m.rows[m.cursor], true
}

// addNameKey — поле имени: буквы — просто буквы, Enter проверяет имя
// (валидность и дубль) и открывает поле команды, Esc отменяет.
func (m model) addNameKey(msg tea.KeyPressMsg) (model, tea.Cmd) {
	switch theme.Key(msg) {
	case "esc":
		return m.backToList()
	case "ctrl+c":
		m.quit = true
		return m, tea.Quit
	case "enter":
		name := string(m.field)
		if !validName(name) {
			m.status, m.statusErr = "bad name", true
			return m, nil
		}
		for _, e := range m.store.entries() {
			if e.name == name {
				m.status, m.statusErr = "exists", true
				return m, nil
			}
		}
		m.newName = name
		return m, m.openField(viewAddCmd, "")
	}
	m.edit(msg)
	return m, nil
}

// cmdKey — поле команды: буквы — просто буквы, Enter пишет файл,
// Esc отменяет. Пустая команда — «empty command», из поля не выходим.
func (m model) cmdKey(msg tea.KeyPressMsg) (model, tea.Cmd) {
	switch theme.Key(msg) {
	case "esc":
		return m.backToList()
	case "ctrl+c":
		m.quit = true
		return m, tea.Quit
	case "enter":
		if len(m.field) == 0 {
			m.status, m.statusErr = "empty command", true
			return m, nil
		}
		return m.commit()
	}
	m.edit(msg)
	return m, nil
}

// edit — клавиша правит поле: буквы — на месте каретки, ←/→ двигают её.
func (m *model) edit(msg tea.KeyPressMsg) {
	if out, pos, ok := theme.EditCaret(msg, m.field, m.pos, m.limit()); ok {
		m.field, m.pos = out, pos
		m.picked = m.now
	}
}

// commit — записать введённую команду: новый алиас (viewAddCmd) или правку
// выбранного (viewEditCmd); выбор встаёт на эту строку. Команда прежняя —
// писать нечего. Не вышло — поле остаётся открытым, чтобы набранное не
// пропало; только если самой строки в файле больше нет — назад к списку.
func (m model) commit() (model, tea.Cmd) {
	value := string(m.field)
	keep := m.editing
	var err error
	if m.view == viewEditCmd {
		if value == keep.value {
			return m.backToList()
		}
		err = m.store.set(keep, value)
	} else {
		keep = entry{name: m.newName}
		err = m.store.add(m.newName, value)
	}
	m.saved(err, keep)
	if err == nil || errors.Is(err, ErrChanged) {
		m.view = viewList
	}
	return m, nil
}

// hints — подсказки клавиш для того, что сейчас на экране.
func (m model) hints() []theme.KeyHint {
	switch m.view {
	case viewAddName:
		return []theme.KeyHint{{Key: "enter", Do: "next"}, {Key: "esc", Do: "cancel"}}
	case viewAddCmd, viewEditCmd:
		return []theme.KeyHint{{Key: "enter", Do: "save"}, {Key: "esc", Do: "cancel"}}
	}
	switch {
	case m.ask:
		return []theme.KeyHint{{Key: "enter", Do: "delete"}, {Key: "esc", Do: "cancel"}}
	case m.cursor < 0:
		return []theme.KeyHint{{Key: "a", Do: "add"}, {Key: "q", Do: "quit"}}
	}
	if e, ok := m.selected(); ok && e.locked { // её меняют руками
		return []theme.KeyHint{{Key: "↑↓", Do: "move"}, {Key: "a", Do: "add"}, {Key: "q", Do: "quit"}}
	}
	return []theme.KeyHint{
		{Key: "↑↓", Do: "move"},
		{Key: "f", Do: "change"},
		{Key: "a", Do: "add"},
		{Key: "x", Do: "delete"},
		{Key: "q", Do: "quit"},
	}
}

func (m model) View() tea.View {
	if m.quit {
		v := tea.NewView("") // пустой кадр — окно стирается
		v.KeyboardEnhancements = theme.Keyboard
		return v
	}
	v := tea.NewView(m.render())
	v.KeyboardEnhancements = theme.Keyboard // клавиши на любой раскладке
	return v
}

func (m model) render() string {
	st := m.st.Pulse(m.now)
	w := m.width
	if w <= 0 {
		w = 80
	}
	var out []string
	add := func(s string) { out = append(out, ansi.Truncate(s, w, "…")) }

	hints := m.hints()
	bar, fits := theme.HintBar(hints, w-2)

	switch m.view {
	case viewAddName:
		add(m.fieldLine(st, "name: ", w))
	case viewAddCmd:
		add(m.fieldLine(st, m.newName+": ", w))
	case viewEditCmd:
		add(m.fieldLine(st, theme.Safe(m.editing.name)+": ", w))
	default:
		if m.help && !fits {
			for _, r := range st.HintGrid(hints, w-2) {
				add("  " + r)
			}
		} else {
			m.listRows(st, w, add)
		}
	}

	if m.status != "" {
		s := st.Dim
		if m.statusErr {
			s = st.Error
		}
		add("  " + s.Render(theme.Safe(m.status)))
	}
	if m.view != viewList && !fits {
		add("  " + st.Hint.Render(theme.HintLine(hints))) // не влезает — обрезаем
	} else {
		add("  " + st.Hint.Render(bar))
	}
	return strings.Join(out, "\n") + theme.GapIn(m.height, len(out)) // окно чуть выше низа терминала
}

// fieldLine — поле ввода шириной w: подпись, текст и мигающая каретка на
// месте следующего знака. Длинный текст обрезается так, чтобы каретка была
// видна.
func (m model) fieldLine(st theme.Styles, label string, w int) string {
	caret := lipgloss.NewStyle().Foreground(st.Blink(m.now, m.picked)).Render(theme.GlyphCaret)
	before, after := theme.Safe(string(m.field[:m.pos])), theme.Safe(string(m.field[m.pos:]))
	before, after = fitField(before, after, w-2-lipgloss.Width(label)-1)
	return "  " + st.Header.Render(label) + st.Selected.Render(before) + caret + st.Selected.Render(after)
}

// fitField — текст поля до и после каретки в ширину n: после каретки
// остаётся до половины места, лишнее по краям — «…».
func fitField(before, after string, n int) (string, string) {
	n = max(n, 2)
	bw, aw := ansi.StringWidth(before), ansi.StringWidth(after)
	if bw+aw <= n {
		return before, after
	}
	after = ansi.Truncate(after, max(n-min(bw, n/2), 1), "…")
	if over := bw + ansi.StringWidth(after) - n; over > 0 {
		before = ansi.TruncateLeft(before, over+1, "…")
	}
	return before, after
}

// listRows — строки алиасов («имя — команда»), сколько влезает: выбранная
// подсвечена, у неё же чип вопроса, если стоит «delete?»; строки, которые
// меняют только руками, тусклые. Фон — от курсора до конца самой длинной
// строки, с полем справа.
func (m model) listRows(st theme.Styles, w int, add func(string)) {
	if len(m.rows) == 0 {
		add("  " + st.Dim.Render("no aliases"))
		return
	}
	nameW := 0
	for _, r := range m.rows {
		nameW = max(nameW, lipgloss.Width(theme.Safe(r.name)))
	}
	end := min(m.top+m.listHeight(), len(m.rows))
	texts := make([]string, len(m.rows))
	full := 0
	for i := m.top; i < end; i++ {
		r := m.rows[i]
		name := theme.Safe(r.name)
		text := name + strings.Repeat(" ", nameW-lipgloss.Width(name))
		if r.value != "" {
			text += " — " + theme.Safe(r.value)
		}
		texts[i] = text
		full = max(full, lipgloss.Width(text))
	}
	for i := m.top; i < end; i++ {
		text := texts[i]
		if i != m.cursor {
			row := st.Row
			if m.rows[i].locked {
				row = st.Dim
			}
			add("  " + row.Render(strings.TrimRight(text, " ")))
			continue
		}
		chip := ""
		if m.ask {
			chip = " " + m.st.Chip(theme.Alert, "delete?")
		}
		// Вопрос виден всегда: место под него отнимается у длинной команды.
		full = min(full, max(w-3-lipgloss.Width(chip), 1))
		text = ansi.Truncate(text, full, "…")
		hl := st.Highlight(theme.Inactive)
		add(st.Cursor.Render(theme.GlyphCursor) +
			hl.Render(" "+text+strings.Repeat(" ", full-lipgloss.Width(text))+" ") + chip)
	}
}
