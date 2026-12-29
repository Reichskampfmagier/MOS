package main

import (
	"fmt"
	"image/color"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"mos/internal/theme"
)

// timeNow — текущее время (для относительных дат); в тестах подменяется.
var timeNow = time.Now

// hints — подсказки клавиш (этап 2). «h help» здесь нет: theme.HintBar
// сам подставит его, когда строка не влезет. Подсказки меню (s/v) — в
// menuHints, когда меню открыто.
func hints() []theme.KeyHint {
	return []theme.KeyHint{
		{Key: "↑↓", Do: "move"},
		{Key: "ctrl+↑↓", Do: "5 rows"},
		{Key: "shift+↑↓", Do: "top/end"},
		{Key: "←", Do: "up"},
		{Key: "→", Do: "open"},
		{Key: "enter", Do: "cd"},
		{Key: "esc", Do: "quit"},
		{Key: "s", Do: "sort"},
		{Key: "v", Do: "columns"},
		{Key: "ctrl+f", Do: "find"},
		{Key: "space", Do: "select"},
		{Key: "ctrl+space", Do: "add"},
		{Key: "shift+space", Do: "range"},
		{Key: "ctrl+a", Do: "all"},
		{Key: "x", Do: "to trash"},
		{Key: "t", Do: "open trash"},
		{Key: "n", Do: "rename"},
		{Key: "f", Do: "open"},
		{Key: "ctrl+c", Do: "copy"},
		{Key: "ctrl+x", Do: "cut"},
		{Key: "ctrl+v", Do: "paste"},
		{Key: "alt+c", Do: "copy name"},
		{Key: "ctrl+z", Do: "undo"},
	}
}

// binHints — подсказки в корзине (T).
func binHints() []theme.KeyHint {
	return []theme.KeyHint{
		{Key: "f", Do: "restore"},
		{Key: "x", Do: "delete"},
		{Key: "t", Do: "back"},
		{Key: "↑↓", Do: "move"},
		{Key: "ctrl+↑↓", Do: "5 rows"},
		{Key: "shift+↑↓", Do: "top/end"},
		{Key: "←", Do: "up"},
		{Key: "→", Do: "open"},
		{Key: "q", Do: "quit"},
		{Key: "s", Do: "sort"},
		{Key: "v", Do: "columns"},
		{Key: "ctrl+f", Do: "find"},
		{Key: "space", Do: "select"},
		{Key: "ctrl+space", Do: "add"},
		{Key: "shift+space", Do: "range"},
		{Key: "ctrl+a", Do: "all"},
		{Key: "ctrl+c", Do: "copy"},
		{Key: "alt+c", Do: "copy name"},
		{Key: "ctrl+z", Do: "undo"},
	}
}

// menuHints — подсказки при открытом меню: буквы его вариантов.
func (m model) menuHints() []theme.KeyHint {
	esc := "close"
	if m.menu == menuCollide {
		esc = "cancel" // совпавшие не вставляются
	}
	h := []theme.KeyHint{{Key: "esc", Do: esc}, {Key: "space", Do: "pick"}} // Enter — то же, что пробел
	for _, it := range m.menuItems() {
		h = append(h, theme.KeyHint{Key: it.key, Do: it.name})
	}
	return h
}

// blockW — ширина окна, если терминал шире: строки не тянутся до края
// (как у volume).
const blockW = 92

// blockWidth — ширина окна: в узком терминале — уже.
func (m model) blockWidth() int {
	if m.width > 0 {
		return min(m.width, blockW)
	}
	return blockW
}

// Вид — строки под командой, без боковых линий: сверху путь и позиция,
// снизу подсказки внутри линии (как у superfetch в строчной форме), под
// ними отступ: окно чуть выше низа терминала, пока место есть.
func (m model) View() tea.View {
	if m.quit {
		v := tea.NewView("") // пустой кадр — меню стирается
		v.KeyboardEnhancements = theme.Keyboard
		return v
	}
	lines := m.frameLines(m.blockWidth())
	frame := strings.Join(lines, "\n") + theme.GapIn(m.height, len(lines))
	m.frame.Drawn(theme.FrameLines(frame)) // кадр мог поднять окно — для мыши
	v := tea.NewView(frame)
	v.KeyboardEnhancements = theme.Keyboard // клавиши на любой раскладке
	v.MouseMode = tea.MouseModeCellMotion   // колесо и клики
	v.ReportFocus = true                    // о конце операции — уведомлением, если окно не в фокусе
	return v
}

// frameLines — окно без отступа под ним: верхняя линия, содержимое,
// ошибка или вопрос, строка операции, подсказки. Ни одна строка не шире w,
// и вместе их не больше, чем влезает в терминал.
func (m model) frameLines(w int) []string {
	st := m.st
	hint, grid := m.hintLine(st, w)
	var tail []string
	if msg := m.messageLine(st, w); msg != "" {
		tail = append(tail, msg)
	}
	if m.opShown() {
		tail = append(tail, m.opLine(w))
	}
	tail = append(tail, hint)
	body, focus := m.body(st, w), m.menuSel
	if m.menu == menuCollide {
		focus++ // над вариантами — заголовок
	}
	if grid != nil {
		body, focus = grid, 0
	}
	if m.height > 0 {
		body = clip(body, max(m.height-1-len(tail), 1), focus)
	}
	lines := append(append([]string{m.topLine(st, w)}, body...), tail...)
	if m.height > 0 && len(lines) > m.height {
		lines = lines[:m.height] // совсем низкий терминал: подсказки уступают
	}
	for i, l := range lines {
		if ansi.StringWidth(l) > w {
			lines[i] = ansi.Truncate(l, w, "")
		}
	}
	return lines
}

// clip — не больше n строк, и строка focus среди них: меню и подсказки в
// низком терминале.
func clip(lines []string, n, focus int) []string {
	if len(lines) <= n {
		return lines
	}
	from := clamp(focus-n+1, 0, len(lines)-n)
	return lines[from : from+n]
}

// hintLine — нижняя линия: подсказки строкой, как в mnt, и та же «─», что
// наверху: строка начинается и кончается чертой у краёв, вокруг текста —
// по пробелу. Справа — счётчик выделения («N sel») и метка буфера
// («N copied»/«N cut»): только когда есть что показать, нейтральным серым
// (оранжевый — только сортировка и операции). Они забирают место у
// подсказок, а в узком окне, где не влезло бы и «h help», уступают ему.
// grid — сетка подсказок вместо содержимого, пока зажата h.
func (m model) hintLine(st theme.Styles, w int) (line string, grid []string) {
	h := m.hintKeys()
	var marks []string
	if n := len(m.sel); n > 0 {
		marks = append(marks, st.Row.Render(fmt.Sprintf("%d sel", n)))
	}
	if n := len(m.bufList); n > 0 {
		mark := fmt.Sprintf("%d copied", n)
		if m.bufCut {
			mark = fmt.Sprintf("%d cut", n)
		}
		marks = append(marks, st.Row.Render(mark))
	}
	tail := ""
	if len(marks) > 0 {
		tail = " " + strings.Join(marks, " · ") + " " + st.FrameLine(1)
		if w-3-ansi.StringWidth(tail) < ansi.StringWidth(theme.HintsKey) {
			tail = ""
		}
	}
	room := w - 3 - ansi.StringWidth(tail)
	bar, fits := theme.HintBar(h, max(room, 0))
	if m.help && !fits {
		for _, g := range st.HintGrid(h, w-2) {
			grid = append(grid, "  "+g)
		}
	}
	left := st.FrameLine(1) + " " + st.Hint.Render(bar) + " "
	return left + st.FrameLine(max(w-ansi.StringWidth(left)-ansi.StringWidth(tail), 0)) + tail, grid
}

// hintKeys — какие клавиши сейчас действуют.
func (m model) hintKeys() []theme.KeyHint {
	switch {
	case m.confirm != "":
		esc := "cancel"
		if m.ask == askCancel {
			esc = "go on" // «cancel?» и «esc cancel» рядом сбивали бы
		}
		return []theme.KeyHint{{Key: "enter", Do: "confirm"}, {Key: "esc", Do: esc}}
	case m.renameInput:
		return []theme.KeyHint{{Key: "enter", Do: "rename"}, {Key: "esc", Do: "cancel"}}
	case m.filterInput:
		return []theme.KeyHint{{Key: "↓", Do: "files"}, {Key: "esc", Do: "clear"}}
	case m.menu != menuNone:
		return m.menuHints()
	case m.bin != nil:
		return binHints()
	}
	return hints()
}

// opLine — строка операции: оранжевый ◌ и «operations in process: copy
// 43%», мигает каждые полсекунды. За ней — вопрос о ней («cancel?»,
// «wait?»), что будет после неё или как её отменить.
func (m model) opLine(w int) string {
	st := m.opStyles()
	text := "operations in process: " + m.op.text()
	after := "  " + m.st.Dim.Render("c cancel")
	switch {
	case m.ask == askWait || m.ask == askCancel:
		after = " " + m.st.Chip(theme.Progress, m.confirm)
	case m.leave == leaveCd:
		after = "  " + m.st.Dim.Render("then cd")
	case m.leave == leaveQuit:
		after = "  " + m.st.Dim.Render("then quit")
	}
	room := w - 4 - ansi.StringWidth(after)
	if room < ansi.StringWidth(text) { // узко — без вступления
		text = ansi.Truncate(m.op.text(), max(room, 1), "…")
	}
	return "  " + st.Glyph(theme.Progress) + " " + lipgloss.NewStyle().Foreground(st.Color(theme.Progress)).Render(text) + after
}

// pasteWaits — вставка ждёт решения о совпадениях, а меню открыть нельзя:
// человек занят полем, другим меню или вопросом.
func (m model) pasteWaits() bool { return len(m.pend.collide) > 0 && m.menu != menuCollide }

// questionBelow — вопрос стоит под списком: не у строки и не об операции.
func (m model) questionBelow() bool {
	return m.confirm != "" && m.askRow < 0 && m.ask != askWait && m.ask != askCancel
}

// messageLine — строка под списком: причина неудачи и вопрос, если он не
// у строки. Места на всё не хватает — обрезается причина, вопрос виден
// целиком. Нечего сказать — пусто.
func (m model) messageLine(st theme.Styles, w int) string {
	chip := ""
	if m.questionBelow() {
		q := m.questionText()
		if room := w - len(indent) - 2; ansi.StringWidth(q) > room { // длинное имя — короткий вопрос с числом
			q = ansi.Truncate(q, max(room, 1), "…")
			if ansi.StringWidth(m.confirm) <= room {
				q = m.confirm
			}
		}
		state := theme.Alert
		if m.ask == askSkip {
			state = theme.Inactive
		}
		chip = st.Chip(state, q)
	}
	room := w - len(indent) - ansi.StringWidth(chip)
	text := ""
	switch {
	case m.err != "":
		text = st.Error.Render(ansi.Truncate(safe(m.err), max(room-1, 0), "…"))
	case m.pasteWaits():
		text = st.Dim.Render(ansi.Truncate("paste waits: "+m.collideHead(w), max(room-1, 0), "…"))
	}
	switch {
	case text == "" && chip == "":
		return ""
	case text != "" && chip != "":
		text += " "
	}
	return indent + text + chip
}

// topLine — верхняя линия: путь (~ вместо дома, длинный путь обрезается
// слева), справа — индикатор сортировки и позиция; между ними — линия «─». Слева черта «─» и
// пробел, справа от текста — тоже пробел: отступы симметричны (как у
// superfetch: «─ путь ─»). Пока поиск не снят, вместо пути — поле
// поиска: «find» и текст; с кареткой, пока фокус в поле, без неё — когда
// фокус в списке. Имя при переименовании рисуется в строке файла.
func (m model) topLine(st theme.Styles, w int) string {
	pos := fmt.Sprintf("%d/%d", m.cursor+1, len(m.view))
	var left string
	switch {
	case m.filterInput:
		caret := lipgloss.NewStyle().Foreground(st.Blink(m.now, m.picked)).Render(theme.GlyphCaret)
		left = st.Dim.Render("find") + " " + safeRunes(m.filterText[:m.filterPos]) + caret + safeRunes(m.filterText[m.filterPos:])
	case m.filter != "":
		left = st.Dim.Render("find") + " " + safeRunes(m.filterText)
	case m.bin != nil:
		left = safe(displayPath(m.binPath()))
	default:
		left = safe(displayPath(m.dir))
	}
	// Справа — индикатор сортировки и, через черту, позиция. В очень узком
	// терминале индикатор уступает место пути: позиция важнее.
	// В корзине левее индикатора — оранжевое «trash»; оно уступает последним.
	sep := " " + st.FrameLine(1) + " "
	right := m.sortIndicator(st) + sep + pos
	short := pos
	if m.bin != nil {
		mark := st.SortKey.Render("trash") + sep
		right, short = mark+right, mark+pos
	}
	if w-7-ansi.StringWidth(right) < 6 {
		right = short
	}
	if w-7-ansi.StringWidth(right) < 1 {
		right = pos
	}
	rw := ansi.StringWidth(right)
	maxPath := max(w-7-rw, 1) // две крайние черты, пробелы, путь и средняя «─»
	if n := ansi.StringWidth(left) - maxPath + 1; n > 0 {
		left = ansi.TruncateLeft(left, n, "…")
	}
	gap := max(w-6-ansi.StringWidth(left)-rw, 0)
	return st.FrameLine(1) + " " + left + " " + st.FrameLine(gap) + " " + right + " " + st.FrameLine(1)
}

// sortIndicator — индикатор сортировки в верхней линии: ключ и стрелка
// направления (sortArrow: в kitty — картинкой). Ключ имени — «A-z», размера и
// дат — как в меню S (size, created, modified). Оранжевый — роль SortKey.
func (m model) sortIndicator(st theme.Styles) string {
	by, _ := m.sorting()
	key := map[string]string{"name": "A-z", "btime": "created", "mtime": "modified", "dtime": "deleted"}[by]
	if key == "" {
		key = by
	}
	return st.SortKey.Render(key+" ") + m.sortArrow(st)
}

// body — строки содержимого. При открытом меню S/V — варианты меню вместо
// списка. Иначе: список; когда он длиннее окна, сверху и снизу указатели
// «↑ N more» / «↓ N more» (как в clock); пустая папка — «empty»; не
// читается — «no access»; ещё читается — «loading…».
func (m model) body(st theme.Styles, w int) []string {
	if m.menu != menuNone {
		return m.menuBody(st, w)
	}
	lo, hi := m.window()
	cw := m.colWidths(w)
	rows := make([]string, 0, hi-lo+2)
	if lo > 0 && m.pointers() {
		rows = append(rows, moreLine(st, "↑", lo))
	}
	for i := lo; i < hi; i++ {
		rows = append(rows, m.rowLine(st, w, i, cw))
	}
	if hi < len(m.view) && m.pointers() {
		rows = append(rows, moreLine(st, "↓", len(m.view)-hi))
	}
	switch {
	case m.gone:
		rows = append(rows, indent+st.Error.Render("folder gone"))
	case m.noAccess:
		rows = append(rows, indent+st.Error.Render("no access"))
	case m.reading && len(m.entries) == 0:
		rows = append(rows, indent+st.Dim.Render("loading…"))
	case len(m.view) == 0:
		rows = append(rows, indent+st.Dim.Render("empty"))
	}
	return rows
}

// collideHead — что совпало: «x.txt exists» или «3 exist»; место не в
// открытой папке (ушли из неё или вещь возвращается из корзины) — и где
// это, если оно одно на всех.
func (m model) collideHead(w int) string {
	all, where := m.pend.collide, ""
	dir := filepath.Dir(all[0].dst)
	other := func(t transfer) bool { return filepath.Dir(t.dst) != dir }
	if dir != m.dir && !slices.ContainsFunc(all, other) {
		where = " in " + safe(displayPath(dir))
	}
	if len(all) != 1 {
		return fmt.Sprintf("%d exist", len(all)) + where
	}
	return ansi.Truncate(safe(filepath.Base(all[0].dst)), max(w-9, 1), "…") + " exists" + where
}

// menuBody — варианты открытого меню (вместо списка): буква и имя;
// выбранная строка — с фоном. Над вариантами меню совпадения — что
// совпало (collideHead).
func (m model) menuBody(st theme.Styles, w int) []string {
	items := m.menuItems()
	rows := make([]string, 0, len(items)+1)
	if m.menu == menuCollide {
		rows = append(rows, "  "+st.Header.Render(ansi.Truncate(m.collideHead(w), max(w-2, 1), "…")))
	}
	for i, it := range items {
		rows = append(rows, m.menuRow(st, w, it, i == m.menuSel))
	}
	return rows
}

// menuOption — вариант меню: буква, имя, состояние (вкл/выкл).
type menuOption struct {
	key, name string
	on        bool
}

// menuItems — варианты открытого меню.
func (m model) menuItems() []menuOption {
	switch m.menu {
	case menuSort:
		by, _ := m.sorting()
		items := []menuOption{
			{key: "n", name: "name", on: by == "name"},
			{key: "s", name: "size", on: by == "size"},
			{key: "c", name: "created", on: by == "btime"},
			{key: "m", name: "modified", on: by == "mtime"},
		}
		if m.binRoot() {
			items = append(items, menuOption{key: "d", name: "deleted", on: by == "dtime"})
		}
		return items
	case menuColumns:
		shown := m.shownCols() // колонка сортировки видна всегда — и в меню включена
		return []menuOption{
			{key: "s", name: "size", on: shown.size},
			{key: "c", name: "created", on: shown.created},
			{key: "m", name: "modified", on: shown.modified},
		}
	case menuCollide:
		return []menuOption{
			{key: "r", name: "replace"},
			{key: "s", name: "skip"},
			{key: "k", name: "keep both"},
		}
	case menuCopyText:
		return []menuOption{
			{key: "n", name: "name"},
			{key: "p", name: "path"},
		}
	}
	return nil
}

// menuRow — строка варианта меню: буква и имя. Глиф (● вкл / ○ нет) —
// только в меню колонок V: там варианты включаются и выключаются; в
// остальных меню вариант — действие, состояния у него нет.
func (m model) menuRow(st theme.Styles, w int, it menuOption, sel bool) string {
	text := it.key + " " + it.name
	if m.menu == menuColumns {
		glyph := theme.GlyphInactive
		if it.on {
			glyph = theme.GlyphActive
		}
		text = it.key + " " + glyph + " " + it.name
	}
	if sel {
		hl := st.Highlight(theme.Inactive)
		pad := max(w-2-ansi.StringWidth(text), 0)
		return "  " + hl.Render(text+strings.Repeat(" ", pad))
	}
	return "  " + st.Row.Render(text)
}

// rowLine — строка списка. Признаки разнесены по разным средствам:
//   - тип — «/» в конце имени папки, жирный (List.Dir); само имя папки
//     синее (List.DirName); имя файла — самый яркий серый (List.File);
//   - выделение — глиф GlyphSelect в колонке глифа и подложка на всю
//     ширину строки (List.Selected); стиль имени не меняется;
//   - курсор — инверсия на всю ширину рамки (List.Cursor); глиф виден
//     внутри инверсии;
//   - в буфере обмена — фон строки (скопировано — зелёный, вырезано —
//     красный) и глиф: GlyphCopied или GlyphCut, у выделенной — её глиф.
//     Под курсором этот фон — только у клетки глифа;
//   - вопрос («trash?») — подпись в конце своей строки.
//
// Слева у каждой строки колонка глифа в один знак (indent), у
// невыделенных — пробел. Имена не сдвигаются ни от курсора, ни от
// выделения. При переименовании строка
// показывает только поле имени.
// Колонки (V): имя слева, размер и дата справа, выровнены по ширине
// всей view (colWidths).
func (m model) rowLine(st theme.Styles, w int, i int, cw colWidths) string {
	e := m.view[i]
	// Пока вводится поиск, курсор — в поле: строку списка не отмечаем,
	// иначе кажется, что курсор в двух местах. ↓ возвращает его в список.
	cursor := i == m.cursor && !m.filterInput
	if m.renameInput && cursor {
		// Переименование: в строке только имя — поле ввода с кареткой
		// на месте ввода (←/→ двигают её).
		caret := lipgloss.NewStyle().Foreground(st.Blink(m.now, m.picked)).Render(theme.GlyphCaret)
		before, after := fitField(safeRunes(m.renameText[:m.renamePos]), safeRunes(m.renameText[m.renamePos:]), w-len(indent)-1)
		return indent + before + caret + after
	}
	chip := ""
	if i == m.askRow {
		chip = " " + st.Chip(theme.Alert, m.confirm) // «trash?», «delete forever?» — красный
		w = max(w-ansi.StringWidth(chip), len(indent)+1)
		cw = m.colWidths(w)
	}
	name, cols := fitName(e, w-len(indent)), ""
	if cw.show.any() {
		name, cols = m.columnLine(e, w, cw)
	}
	selected := m.sel[e.name]
	glyph := indent // колонка глифа
	// Подложка строки: в буфере — цвет буфера (MarkBg), иначе выделение —
	// серая. Выделение в буфере видно по глифу.
	var bg, bufBg color.Color
	if m.inBuf(e) {
		glyph, bufBg = theme.GlyphCopied, st.MarkBg[theme.Active]
		if m.bufCut {
			glyph, bufBg = theme.GlyphCut, st.MarkBg[theme.Seen]
		}
		bg = bufBg
	}
	if selected {
		glyph = theme.GlyphSelect
		if bg == nil {
			bg = st.ListSelBg
		}
	}
	mark := st.List.SelectMark // глиф вне инверсии: яркий серый
	if cursor {
		s := st.List.Cursor
		if bufBg == nil {
			glyph = s.Render(glyph)
		} else {
			glyph = mark.Background(bufBg).Render(glyph)
		}
		room := w - len(indent)
		text := ansi.Truncate(name+cols, room, "…")
		text += strings.Repeat(" ", max(room-ansi.StringWidth(text), 0))
		if !e.dir {
			return glyph + s.Render(text) + chip
		}
		pre, post := splitSlash(text, ansi.StringWidth(name))
		return glyph + renderName(s, s.Inherit(st.List.Dir), pre, post) + chip
	}
	colStyle := st.Row
	pad := strings.Repeat(" ", max(w-len(indent)-ansi.StringWidth(name+cols), 0))
	file := st.List.File
	dir := st.List.DirName // имя папки — синее
	if bg != nil {
		glyph = mark.Background(bg).Render(glyph)
		file = file.Background(bg)
		dir = dir.Background(bg)
		colStyle = colStyle.Background(bg)
	}
	if bg != nil || chip != "" {
		cols += pad
	}
	if cols != "" {
		cols = colStyle.Render(cols)
	}
	if !e.dir {
		return glyph + file.Render(name) + cols + chip
	}
	pre, post := splitSlash(name, ansi.StringWidth(name))
	return glyph + renderName(dir, dir.Inherit(st.List.Dir), pre, post) + cols + chip
}

// splitSlash — текст строки папки до и после её «/»: «/» — последний
// знак имени, которое кончается на ширине end (дальше — пробелы и
// колонки). post начинается с «/».
func splitSlash(text string, end int) (pre, post string) {
	head := ansi.Truncate(text, end, "")
	i := strings.LastIndex(head, "/")
	if i < 0 {
		return text, ""
	}
	return text[:i], text[i:]
}

// renderName — строка папки: всё обычным стилем base, только «/» в конце
// имени — стилем dir (List.Dir: жирно).
func renderName(base, dir lipgloss.Style, pre, post string) string {
	if post == "" {
		return base.Render(pre)
	}
	out := dir.Render("/")
	if pre != "" {
		out = base.Render(pre) + out
	}
	if rest := post[1:]; rest != "" {
		out += base.Render(rest)
	}
	return out
}

// Отступ слева у строк списка — колонка глифа в один знак: у выделенной
// строки в ней GlyphSelect, у лежащей в буфере — GlyphCopied или
// GlyphCut, у остальных пробел. Указатели «↑ N more»,
// «empty» и ошибка стоят с тем же отступом.
const indent = " "

// fitName — имя строки шириной не больше n: у папки «/» в конце, он не
// обрезается.
func fitName(e entry, n int) string {
	if !e.dir {
		return ansi.Truncate(safe(e.label()), max(n, 1), "…")
	}
	return ansi.Truncate(safe(e.label()), max(n-1, 1), "…") + "/"
}

// fitField — текст поля до и после каретки в ширину n (без каретки):
// каретка видна всегда. Не влезает — после каретки остаётся до половины
// места, текст до неё обрезается слева, после — справа, обрезанное — «…».
func fitField(before, after string, n int) (string, string) {
	n = max(n, 2)
	bw, aw := ansi.StringWidth(before), ansi.StringWidth(after)
	if bw+aw <= n {
		return before, after
	}
	if aw > n-min(bw, n/2) {
		after = ansi.Truncate(after, max(n-min(bw, n/2), 1), "…")
		aw = ansi.StringWidth(after)
	}
	if over := bw + aw - n; over > 0 {
		before = ansi.TruncateLeft(before, over+1, "…")
	}
	return before, after
}

// colWidths — какие колонки влезают в окно (show) и их ширины: максимумы
// по всей view, чтобы колонки стояли столбиком.
type colWidths struct {
	size, created, modified int
	from, deleted           int
	show                    cols
}

// minName — уже этого имя ради колонок не сжимается: лишние колонки
// уходят, сначала даты, потом размер. minFrom — то же для папки, откуда
// удалено: она обрезается слева, конец пути важнее.
const (
	minName = 12
	minFrom = 10
)

// colWidths — ширины видимых колонок (shownCols) в окне шириной w. Не
// меньше знака «—», которым показано отсутствие значения.
func (m model) colWidths(w int) colWidths {
	c := m.shownCols()
	cw := colWidths{size: 1, created: 1, modified: 1, from: 1, deleted: 1, show: c}
	if !c.any() {
		return cw
	}
	now := timeNow()
	name := 0 // самое длинное имя: место, лишнее ему, достаётся пути
	for _, e := range m.view {
		if c.from {
			cw.from = max(cw.from, ansi.StringWidth(safe(e.from)))
			name = max(name, ansi.StringWidth(safe(e.label()))+1)
		}
		if c.deleted {
			cw.deleted = max(cw.deleted, ansi.StringWidth(fmtDate(e.deleted, now)))
		}
		if c.size && !e.dir && e.size >= 0 {
			cw.size = max(cw.size, ansi.StringWidth(fmtSize(e.size)))
		}
		if c.created {
			cw.created = max(cw.created, ansi.StringWidth(fmtDate(e.btime, now)))
		}
		if c.modified {
			cw.modified = max(cw.modified, ansi.StringWidth(fmtDate(e.mtime, now)))
		}
	}
	room := func() int {
		n := w - len(indent)
		if cw.show.size {
			n -= cw.size + len(colSep)
		}
		if cw.show.created {
			n -= cw.created + len(colSep)
		}
		if cw.show.modified {
			n -= cw.modified + len(colSep)
		}
		if cw.show.deleted {
			n -= cw.deleted + len(colSep)
		}
		if cw.show.from {
			n -= cw.from + len(colSep)
		}
		return n
	}
	from := cw.from
	cw.from = min(from, minFrom)
	for _, on := range []*bool{&cw.show.created, &cw.show.modified, &cw.show.size, &cw.show.from, &cw.show.deleted} {
		if room() >= minName {
			break
		}
		*on = false
	}
	if cw.show.from { // имени и пути вместе — всё, что осталось, поровну
		both := room() + cw.from
		cw.from = min(from, max(both-max(name, minName), both/2))
	}
	return cw
}

// colSep — отступ перед каждой колонкой.
const colSep = "  "

// columnLine — строка с колонками: имя слева (дополнено пробелами до
// своей ширины) и колонки размера и даты справа, выровненные по правому
// краю окна (ширины — colWidths). Перед каждой колонкой — разделитель в
// два пробела; он входит в ширину колонок, поэтому строка ровно в ширину
// окна и колонки не обрезаются. Имя папки обрезается так же, как у
// файлов, «/» остаётся. Имя и колонки — отдельно: rowLine красит их
// по-разному.
func (m model) columnLine(e entry, w int, cw colWidths) (name, cols string) {
	c := cw.show
	var b strings.Builder
	if c.from { // путь — с левого края: так видно, что из одной папки
		from := safe(e.from)
		if from == "" {
			from = "—"
		}
		if n := ansi.StringWidth(from) - cw.from; n > 0 {
			from = ansi.TruncateLeft(from, n+1, "…")
		}
		b.WriteString(colSep + from + strings.Repeat(" ", max(cw.from-ansi.StringWidth(from), 0)))
	}
	if c.size {
		size := "—"
		if !e.dir && e.size >= 0 {
			size = fmtSize(e.size)
		}
		b.WriteString(colSep + strings.Repeat(" ", max(cw.size-ansi.StringWidth(size), 0)) + size)
	}
	col := func(text string, width int) {
		b.WriteString(colSep + strings.Repeat(" ", max(width-ansi.StringWidth(text), 0)) + text)
	}
	if c.created { // нет даты создания (файловая система не хранит) — «—»
		col(fmtDate(e.btime, timeNow()), cw.created)
	}
	if c.modified {
		col(fmtDate(e.mtime, timeNow()), cw.modified)
	}
	if c.deleted {
		col(fmtDate(e.deleted, timeNow()), cw.deleted)
	}
	cols = b.String()
	nameW := max(w-len(indent)-ansi.StringWidth(cols), 1)
	name = fitName(e, nameW)
	name += strings.Repeat(" ", max(nameW-ansi.StringWidth(name), 0))
	return name, cols
}

// moreLine — указатель скрытых строк: «↑ 3 more» (как в clock).
func moreLine(st theme.Styles, arrow string, n int) string {
	return indent + st.Dim.Render(fmt.Sprintf("%s %d more", arrow, n))
}

// displayPath — путь для верхней строки: дом показывается как ~/,
// вложенная папка — ~/имя.
func displayPath(dir string) string {
	home, err := os.UserHomeDir()
	if err == nil && home != "" {
		if dir == home {
			return "~/"
		}
		if rest, ok := strings.CutPrefix(dir, home+string(filepath.Separator)); ok {
			return "~" + string(filepath.Separator) + rest
		}
	}
	return dir
}
