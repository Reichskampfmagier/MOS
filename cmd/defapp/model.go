package main

import (
	"os"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"magicos/internal/theme"
)

// QueryLimit — самый длинный запрос поиска или введённый тип, в знаках.
const QueryLimit = 64

// pickMin — столько строк в списке приложений показывается и в низком
// терминале: ради них уменьшается отступ снизу.
const pickMin = 10

// Виды.
const (
	viewList = iota // связи
	viewAdd         // ввод нового типа
	viewPick        // выбор приложения для типа
)

// Сообщения.
type pulseMsg time.Time

// row — связь на экране: typ — расширение или сам ключ, name — имя
// приложения (или его id), note — что с ней не так или откуда она.
type row struct {
	assoc
	typ, name, note string
	dead            bool // такого типа не бывает: связь ничего не делает
}

type model struct {
	st    theme.Styles
	store *mimeStore
	list  []assoc // действующие связи из файлов
	mm    mimeMap
	apps  []appInfo
	names map[string]string

	rows   []row
	view   int
	cursor int
	first  int  // первая видимая строка связей
	ask    bool // «delete?» у выбранной строки

	field    []rune // вид добавления: вводимый тип
	query    []rune // вид выбора: фильтр приложений
	order    []int  // вид выбора: номера приложений (apps), подходящие типу — сверху
	found    []int  // вид выбора: номера подходящих под фильтр приложений
	sel      int
	top      int
	pickKeys []string // вид выбора: какие типы подвязываем
	pickName string   // вид выбора: как они подписаны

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

func newModel(store *mimeStore, list []assoc, mm mimeMap, l appList) model {
	mm.addKnown(l.apps)
	m := model{st: theme.New(), store: store, list: list, mm: mm, apps: l.apps, names: l.names, now: time.Now()}
	m.rebuildRows("")
	return m
}

func (m model) Init() tea.Cmd { return tea.RequestBackgroundColor }

func pulse() tea.Cmd {
	return tea.Every(theme.PulseFrame, func(t time.Time) tea.Msg { return pulseMsg(t) })
}

// rebuildRows — строки из файла, отсортированные по типу. Выбор
// остаётся на прежнем ключе; selKey переносит его на указанный.
func (m *model) rebuildRows(selKey string) {
	keep := selKey
	if keep == "" && m.cursor >= 0 && m.cursor < len(m.rows) {
		keep = m.rows[m.cursor].key
	}
	m.rows = nil
	for _, a := range m.list {
		m.rows = append(m.rows, m.newRow(a))
	}
	slices.SortFunc(m.rows, func(a, b row) int {
		if c := strings.Compare(strings.ToLower(a.typ), strings.ToLower(b.typ)); c != 0 {
			return c
		}
		return strings.Compare(a.key, b.key)
	})
	m.cursor = -1
	for i := range m.rows {
		if keep != "" && m.rows[i].key == keep {
			m.cursor = i
			break
		}
	}
	switch {
	case m.cursor >= 0:
	case keep != "" && len(m.rows) > 0:
		m.cursor = len(m.rows) - 1 // выбранной строки больше нет — выбор в конце
	case len(m.rows) > 0:
		m.cursor = 0
	}
}

// newRow — строка связи a. Приложений может быть несколько: действует первое,
// которое есть в системе.
func (m model) newRow(a assoc) row {
	r := row{assoc: a, typ: m.mm.toType(a.key), dead: !mimeRe.MatchString(a.key)}
	for i, id := range splitApps(a.value) {
		name := m.names[id]
		if i == 0 || name != "" {
			r.name = id
		}
		if name != "" {
			r.name = name
			break
		}
	}
	switch {
	case r.dead:
		r.note = "unknown type"
	case a.file != m.store.path:
		r.note = shortPath(a.file)
	}
	return r
}

// shortPath — путь для подписи: домашняя папка — «~».
func shortPath(p string) string {
	if home, err := os.UserHomeDir(); err == nil {
		if rest, ok := strings.CutPrefix(p, home+"/"); ok {
			return "~/" + rest
		}
	}
	return p
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	next, cmd := m.update(msg)
	next.scroll()
	return next, cmd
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
		m.paste(msg.Content)

	case tea.KeyPressMsg:
		m.status, m.statusErr = "", false // о прошлом действии уже прочитали
		return m.key(msg)
	}
	return m, nil
}

// paste — вставка в поле. Не влезает — поле прежнее.
func (m *model) paste(text string) {
	field := &m.field
	switch m.view {
	case viewList:
		return
	case viewPick:
		field = &m.query
	}
	m.status, m.statusErr = "", false
	out, _, ok := theme.PasteText(text, *field, len(*field), QueryLimit)
	if !ok {
		m.status, m.statusErr = "too long", true
		return
	}
	*field = out
	if m.view == viewPick {
		m.refilter()
	}
}

func (m model) key(msg tea.KeyPressMsg) (model, tea.Cmd) {
	switch m.view {
	case viewAdd:
		return m.addKey(msg)
	case viewPick:
		return m.pickKeyMsg(msg)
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
		if r, ok := m.selected(); ok {
			return m.openPick([]string{r.key}, r.typ)
		}
	case "a":
		return m.openAdd()
	case "x":
		if r, ok := m.selected(); ok {
			if !r.own { // удалять нечего: связь не из своего файла
				m.status = "set in " + shortPath(r.file)
				return m, nil
			}
			m.ask = true
		}
	case "h":
		m.help = !m.help || m.releases // без сообщений об отпускании — переключатель
	}
	return m, nil
}

// delete — подтверждённый «delete?»: убрать связь из файла.
func (m model) delete() (model, tea.Cmd) {
	m.ask = false
	r, ok := m.selected()
	if !ok {
		return m, nil
	}
	m.saved(m.store.remove(r.key), "")
	return m, nil
}

// saved — итог правки файла: связи — заново из файлов, выбор — на selKey. Не
// вышло — подпись в строке состояния.
func (m *model) saved(err error, selKey string) {
	list, lerr := m.store.load()
	if lerr == nil {
		m.list = list
	}
	m.rebuildRows(selKey)
	if err == nil {
		err = lerr
	}
	if err != nil {
		m.status, m.statusErr = "save · "+err.Error(), true
	}
}

// openPick — список приложений для типов keys с подписью name. Поле
// получается выделенным: каретка начинает мигать (m.picked), буквы фильтруют
// список. Сверху — приложения, которые называют эти типы своими.
func (m model) openPick(keys []string, name string) (model, tea.Cmd) {
	for _, k := range keys {
		if !mimeRe.MatchString(k) {
			m.status = "unknown type"
			return m, nil
		}
		for _, a := range m.list {
			if a.key == k && a.locked { // свой файл слабее: запись в нём ничего бы не изменила
				m.status = "set in " + shortPath(a.file) + " · edit by hand"
				return m, nil
			}
		}
	}
	m.pickKeys, m.pickName, m.query = keys, name, m.query[:0]
	m.help = false
	m.view = viewPick
	m.picked = m.now
	m.order = make([]int, len(m.apps))
	for i := range m.order {
		m.order[i] = i
	}
	slices.SortStableFunc(m.order, func(a, b int) int { return m.apps[b].handles(keys) - m.apps[a].handles(keys) })
	m.refilter()
	cmd := m.beginPulse()
	return m, cmd
}

// openAdd — поле ввода нового типа.
func (m model) openAdd() (model, tea.Cmd) {
	m.field = m.field[:0]
	m.help = false
	m.view = viewAdd
	m.picked = m.now
	cmd := m.beginPulse()
	return m, cmd
}

// backToList — из поля обратно к списку связей.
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

// refilter — подбирает приложения под запрос (по имени или id);
// выбор — первое.
func (m *model) refilter() {
	q := strings.ToLower(string(m.query))
	m.found = m.found[:0]
	for _, i := range m.order {
		a := m.apps[i]
		if q == "" || strings.Contains(strings.ToLower(a.Name), q) || strings.Contains(strings.ToLower(a.ID), q) {
			m.found = append(m.found, i)
		}
	}
	m.sel, m.top = 0, 0
}

func (m *model) move(d int) {
	if len(m.rows) == 0 {
		return
	}
	m.cursor = min(max(m.cursor+d, 0), len(m.rows)-1)
}

// moveSel сдвигает выбор приложения в виде выбора на d строк.
func (m *model) moveSel(d int) {
	if len(m.found) == 0 {
		return
	}
	m.sel = min(max(m.sel+d, 0), len(m.found)-1)
}

// scroll сдвигает видимую часть обоих списков так, чтобы выбор был виден.
func (m *model) scroll() {
	fit := func(top, sel, count, n int) int {
		return max(min(max(min(top, sel), sel-n+1), count-n), 0)
	}
	m.first = fit(m.first, m.cursor, len(m.rows), m.listHeight())
	m.top = fit(m.top, m.sel, len(m.found), m.pickHeight())
}

// freeLines — сколько строк терминала остаётся списку, если под ним ещё
// extra строк; 0 — высота терминала неизвестна.
func (m model) freeLines(extra int) int {
	if m.height <= 0 {
		return 0
	}
	if m.status != "" {
		extra++
	}
	return max(m.height-extra, 1)
}

// listHeight — сколько строк связей влезает на экран: под ними подсказки.
func (m model) listHeight() int {
	if n := m.freeLines(1); n > 0 {
		return n
	}
	return max(len(m.rows), 1)
}

// pickHeight — сколько строк приложений: кроме подсказок есть поле, и пока
// терминал высокий, остаётся отступ снизу.
func (m model) pickHeight() int {
	if n := m.freeLines(2); n > 0 {
		return max(n-theme.BottomGap-1, min(n, pickMin))
	}
	return max(len(m.found), 1)
}

func (m model) selected() (row, bool) {
	if m.cursor < 0 || m.cursor >= len(m.rows) {
		return row{}, false
	}
	return m.rows[m.cursor], true
}

// addKey — поле нового типа: буквы — просто буквы, Enter открывает список
// приложений для введённого типа, Esc отменяет. Пустое поле — отмена.
func (m model) addKey(msg tea.KeyPressMsg) (model, tea.Cmd) {
	switch theme.Key(msg) {
	case "esc":
		return m.backToList()
	case "ctrl+c":
		m.quit = true
		return m, tea.Quit
	case "enter":
		if len(m.field) == 0 {
			return m.backToList()
		}
		// Тип, которого нет, не сохраняем: связь ничего бы не делала.
		keys := m.mm.toMime(string(m.field))
		switch len(keys) {
		case 0:
			m.status, m.statusErr = "unknown type", true
			return m, nil
		case 1:
			return m.openPick(keys, m.mm.toType(keys[0]))
		}
		return m.openPick(keys, strings.ToLower(strings.TrimSpace(string(m.field))))
	}
	if out, ok := theme.EditText(msg, m.field, QueryLimit); ok {
		m.field = out
	}
	return m, nil
}

// pickKeyMsg — список приложений: буквы — фильтр, Enter подвязывает
// выбранное приложение, Esc возвращает.
func (m model) pickKeyMsg(msg tea.KeyPressMsg) (model, tea.Cmd) {
	switch theme.Key(msg) {
	case "esc":
		return m.backToList()
	case "ctrl+c":
		m.quit = true
		return m, tea.Quit
	case "enter":
		return m.bind()
	case "up":
		m.moveSel(-1)
		return m, nil
	case "down":
		m.moveSel(+1)
		return m, nil
	case "pgup":
		m.moveSel(-m.pickHeight())
		return m, nil
	case "pgdown":
		m.moveSel(m.pickHeight())
		return m, nil
	case "home":
		m.sel = 0
		return m, nil
	case "end":
		m.sel = max(len(m.found)-1, 0)
		return m, nil
	}
	if out, ok := theme.EditText(msg, m.query, QueryLimit); ok {
		m.query = out
		m.refilter()
	}
	return m, nil
}

// bind — подвязать выбранное приложение к типам и записать файл.
func (m model) bind() (model, tea.Cmd) {
	if m.sel < 0 || m.sel >= len(m.found) {
		return m, nil
	}
	m.view = viewList
	m.saved(m.store.set(m.pickKeys, m.apps[m.found[m.sel]].ID), m.pickKeys[0])
	return m, nil
}

// hints — подсказки клавиш для того, что сейчас на экране.
func (m model) hints() []theme.KeyHint {
	switch m.view {
	case viewAdd:
		return []theme.KeyHint{{Key: "enter", Do: "add"}, {Key: "esc", Do: "cancel"}}
	case viewPick:
		return []theme.KeyHint{{Key: "↑↓", Do: "move"}, {Key: "enter", Do: "choose"}, {Key: "esc", Do: "back"}}
	}
	switch {
	case m.ask:
		return []theme.KeyHint{{Key: "enter", Do: "delete"}, {Key: "esc", Do: "cancel"}}
	case m.cursor < 0:
		return []theme.KeyHint{{Key: "a", Do: "add"}, {Key: "q", Do: "quit"}}
	}
	r := m.rows[m.cursor]
	hints := []theme.KeyHint{{Key: "↑↓", Do: "move"}}
	if !r.locked && !r.dead {
		hints = append(hints, theme.KeyHint{Key: "f", Do: "change"})
	}
	hints = append(hints, theme.KeyHint{Key: "a", Do: "add"})
	if r.own {
		hints = append(hints, theme.KeyHint{Key: "x", Do: "delete"})
	}
	return append(hints, theme.KeyHint{Key: "q", Do: "quit"})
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
	case viewAdd:
		add(m.fieldLine(st, w, "type: ", string(m.field), ""))
	case viewPick:
		add(m.fieldLine(st, w, theme.Safe(m.pickName)+": ", string(m.query), "filter"))
		m.pickRows(st, w, add)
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

// fieldLine — поле ввода: подпись, текст и мигающая каретка на месте
// следующего знака; поле пусто — каретка перед приглашением. У текста, что
// шире экрана (w), виден конец.
func (m model) fieldLine(st theme.Styles, w int, label, text, placeholder string) string {
	caret := lipgloss.NewStyle().Foreground(st.Blink(m.now, m.picked)).Render(theme.GlyphCaret)
	b := "  " + st.Header.Render(label)
	if text != "" {
		text = theme.Safe(text)
		if over := ansi.StringWidth(text) - max(w-3-lipgloss.Width(label), 2); over > 0 {
			text = ansi.TruncateLeft(text, over+1, "…")
		}
		return b + st.Selected.Render(text) + caret
	}
	b += caret
	if placeholder != "" {
		b += st.Dim.Render(placeholder)
	}
	return b
}

// listRows — строки связей («txt — nano»), сколько влезает: выбранная
// подсвечена, у неё же чип вопроса, если стоит «delete?»; тусклым — те, что
// не из своего файла или не действуют, с пометкой. Фон — от курсора до конца
// самой длинной строки, с полем справа.
func (m model) listRows(st theme.Styles, w int, add func(string)) {
	if len(m.rows) == 0 {
		add("  " + st.Dim.Render("no associations"))
		return
	}
	typW := 0
	for _, r := range m.rows {
		typW = max(typW, lipgloss.Width(theme.Safe(r.typ)))
	}
	end := min(m.first+m.listHeight(), len(m.rows))
	texts := map[int]string{}
	full := 0
	for i := m.first; i < end; i++ {
		r := m.rows[i]
		text := theme.Safe(r.typ)
		text += strings.Repeat(" ", typW-lipgloss.Width(text))
		if r.name != "" {
			text += " — " + theme.Safe(r.name)
		}
		if r.note != "" {
			text += " · " + theme.Safe(r.note)
		}
		texts[i] = strings.TrimRight(text, " ")
		full = max(full, lipgloss.Width(texts[i]))
	}
	for i := m.first; i < end; i++ {
		if i != m.cursor {
			s := st.Row
			if m.rows[i].note != "" {
				s = st.Dim
			}
			add("  " + s.Render(texts[i]))
			continue
		}
		chip := ""
		if m.ask {
			chip = " " + m.st.Chip(theme.Alert, "delete?")
		}
		// Вопрос виден всегда: место под него отнимается у длинной строки.
		add(selectedLine(st, texts[i], min(full, w-3-lipgloss.Width(chip))) + chip)
	}
}

// selectedLine — выбранная строка: курсор и фон шириной full.
func selectedLine(st theme.Styles, text string, full int) string {
	text = ansi.Truncate(text, max(full, 1), "…")
	return st.Cursor.Render(theme.GlyphCursor) +
		st.Highlight(theme.Inactive).Render(" "+text+strings.Repeat(" ", max(full-lipgloss.Width(text), 0))+" ")
}

// pickRows — строки приложений в виде выбора, с окном по высоте экрана.
// Фон выбранного — до конца самой длинной видимой строки, с полем справа.
func (m model) pickRows(st theme.Styles, w int, add func(string)) {
	if len(m.found) == 0 {
		add("  " + st.Dim.Render("no apps"))
		return
	}
	end := min(m.top+m.pickHeight(), len(m.found))
	name := func(i int) string { return theme.Safe(m.apps[m.found[i]].Name) }
	full := 0
	for i := m.top; i < end; i++ {
		full = max(full, lipgloss.Width(name(i)))
	}
	for i := m.top; i < end; i++ {
		if i != m.sel {
			add("  " + st.Row.Render(name(i)))
			continue
		}
		add(selectedLine(st, name(i), min(full, w-3)))
	}
}
