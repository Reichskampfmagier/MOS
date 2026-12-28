package main

import (
	_ "embed"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"mos/internal/database"
	"mos/internal/theme"
)

// Таблица в заметке: обычная таблица Markdown в тексте .md и журнала. Чёрточек не
// видно никогда: её строки скрыты, а поверх нарисована таблица (notetableview.go).
//
// Текст, прокрутка и отмена — у Neovim (notetable.lua), строка под курсором — тоже
// его. Здесь — ячейка под курсором, клавиши, мышь и ввод: пока курсор в таблице,
// клавиши до Neovim не доходят. Просьбы к нему пронумерованы (seq): ответ на прежнюю
// просьбу старше того, что уже на экране, и пропускается.
//
// Строки таблицы считаются, как в файле: 0 — заголовок, 1 — чёрточки, записи — с 2.

//go:embed notetable.lua
var noteTableLua string

const noteFirst = 2 // первая запись

// noteTables — таблицы открытых заметок и курсор в них. Общие у копий модели.
type noteTables struct {
	all map[int]*noteTable
	seq int

	waiting int               // просьба, после которой таблица другая: пока не ответили, клавиши ждут
	late    []tea.KeyPressMsg // эти клавиши

	edited int // просьба с последней правкой и её файл
	path   string

	id, row, col int  // где курсор; id 0 — не в таблице
	off          bool // выделение сняли, а уйти некуда: дальше текста нет (read)
	leaving      int  // просьба, которой уходили

	run   *noteRun
	field *cellField // что вводится — в ячейке row, col
	ask   string     // вопрос у курсора
	press notePress
	click time.Time
	sel   map[int]bool // таблицы внутри выделенного текста
}

func newNoteTables() *noteTables { return &noteTables{all: map[int]*noteTable{}} }

// noteTable — таблица: строки файла и ячейки из них.
type noteTable struct {
	id    int
	path  string
	raw   []string
	cells [][]string // по строкам; у чёрточек — они сами
	cols  int
	first int // сколько столбцов ушло за левый край

	parts [][][]notePart // ячейки без знаков разметки (notetableview.go)
	wide  []int          // самая широкая ячейка столбца
	just  []noteJust     // к какому краю он прижат
	typed noteTyped
}

// noteJust — к какому краю прижат столбец.
type noteJust int

const (
	noteLeft noteJust = iota
	noteCenter
	noteRight
)

// noteRun — выделенные ячейки одной строки, от from до to; on — их правят подряд.
type noteRun struct {
	from, to int
	on       bool
}

func (r *noteRun) has(col int) bool {
	return r != nil && col >= min(r.from, r.to) && col <= max(r.from, r.to)
}

// notePress — кнопка мыши нажата на ячейке: потянут — выделение, за заголовок в
// write — столбец.
type notePress struct {
	on   bool
	pull bool // тянут столбец
	from int  // каким он был
	x    int  // где нажали
}

// nvimNoteTablesMsg — таблицы файла path: номер и строки каждой.
type nvimNoteTablesMsg struct {
	path string
	seq  int
	list []noteTable
}

// nvimNoteAtMsg — курсор на строке row таблицы id; 0 — он в тексте.
type nvimNoteAtMsg struct{ id, row, seq int }

// nvimNoteNewMsg — номер таблицы, которую только что вставили (insert.go).
type nvimNoteNewMsg int

// nvimNoteStrayMsg — клавиша, которая дошла до Neovim, когда курсор был уже в таблице.
type nvimNoteStrayMsg string

// nvimNotePasteMsg — так же вставка.
type nvimNotePasteMsg string

// nvimNoteSelMsg — какие таблицы внутри выделенного текста.
type nvimNoteSelMsg []int

func parseNoteTables(path string, seq int, v any) nvimNoteTablesMsg {
	out := nvimNoteTablesMsg{path: path, seq: seq}
	list, _ := v.([]any)
	for _, it := range list {
		x, ok := it.([]any)
		if !ok || len(x) != 2 {
			continue
		}
		t := noteTable{id: toInt(x[0])}
		lines, _ := x[1].([]any)
		for _, l := range lines {
			t.raw = append(t.raw, toStr(l))
		}
		if len(t.raw) >= noteFirst {
			out.list = append(out.list, t)
		}
	}
	return out
}

// ——— Разбор ———

// noteCells — ячейки строки таблицы. «\|» — просто знак.
func noteCells(l string) []string {
	l = strings.TrimSpace(l)
	l = strings.TrimPrefix(l, "|")
	var out []string
	var b strings.Builder
	open := true // последняя ячейка ещё не закрыта чертой
	for i := 0; i < len(l); i++ {
		switch {
		case l[i] == '\\' && i+1 < len(l):
			if l[i+1] != '|' {
				b.WriteByte('\\')
			}
			i++
			b.WriteByte(l[i])
			open = true
		case l[i] == '|':
			out = append(out, strings.TrimSpace(b.String()))
			b.Reset()
			open = false
		default:
			b.WriteByte(l[i])
			open = true
		}
	}
	if open {
		out = append(out, strings.TrimSpace(b.String()))
	}
	return out
}

// noteLine — обратно: строка файла.
func noteLine(cells []string) string {
	var b strings.Builder
	b.WriteString("|")
	for _, c := range cells {
		b.WriteString(" " + noteEscape(c) + " |")
	}
	return b.String()
}

// line — строка файла с отступом, какой был у строки row: таблица бывает в списке.
func (t *noteTable) line(row int, cells []string) string {
	raw := t.raw[min(row, len(t.raw)-1)]
	return raw[:len(raw)-len(strings.TrimLeft(raw, " \t"))] + noteLine(cells)
}

func noteEscape(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) { // и «\|»: черта уже записана как надо
			b.WriteString(s[i : i+2])
			i++
			continue
		}
		if s[i] == '|' {
			b.WriteByte('\\')
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// parse — ячейки из строк файла. Ячеек меньше, чем столбцов, — остальные пустые;
// больше — лишние не видны, но остаются.
func (t *noteTable) parse() {
	t.cells, t.parts = make([][]string, len(t.raw)), make([][][]notePart, len(t.raw))
	t.cols = len(noteCells(t.raw[0]))
	t.wide, t.just = make([]int, t.cols), make([]noteJust, t.cols)
	for i, l := range t.raw {
		c := noteCells(l)
		for len(c) < t.cols {
			c = append(c, "")
		}
		t.cells[i], t.parts[i] = c, make([][]notePart, t.cols)
		for k := range t.cols {
			if t.parts[i][k] = noteParts(c[k]); i != 1 {
				t.wide[k] = max(t.wide[k], notePartsWidth(t.parts[i][k]))
			}
		}
	}
	for k := range t.just {
		if !slices.ContainsFunc(t.cells[noteFirst:], func(c []string) bool { return c[k] != "" }) {
			t.wide[k] = max(t.wide[k], NoteColEmpty) // пустой столбец — не щёлка
		}
		t.just[k] = t.side(k)
	}
}

func (t *noteTable) cell(row, col int) string {
	if row < 0 || row >= len(t.cells) || col < 0 || col >= t.cols {
		return ""
	}
	return t.cells[row][col]
}

// side — к какому краю прижат столбец: как записано в чёрточках («--:»), а не
// записано ничего — вправо, если все значения начинаются с цифры.
func (t *noteTable) side(col int) noteJust {
	rule := t.cell(1, col)
	switch l, r := strings.HasPrefix(rule, ":"), strings.HasSuffix(rule, ":"); {
	case l && r && len(rule) > 1:
		return noteCenter
	case r:
		return noteRight
	case l:
		return noteLeft
	}
	some := false
	for i := noteFirst; i < len(t.cells); i++ {
		s := strings.TrimLeft(t.cells[i][col], "*_~=`-−+")
		if s == "" {
			continue
		}
		if s[0] < '0' || s[0] > '9' {
			return noteLeft
		}
		some = true
	}
	if some {
		return noteRight
	}
	return noteLeft
}

// step — строка через d записей от row; чёрточек среди них нет.
func (t *noteTable) step(row, d int) int {
	i := max(row-1, 0) + d // 0 — заголовок, 1… — записи
	i = max(min(i, len(t.raw)-noteFirst), 0)
	if i == 0 {
		return 0
	}
	return i + 1
}

// ——— Курсор ———

// noteOn — таблица под курсором; nil — он в тексте или идёт выделение текста.
func (m model) noteOn() *noteTable {
	n := m.notes
	if n == nil || n.id == 0 || m.file == "" || m.table() != "" || m.graphOn() || m.ed == nil || m.nvimDown {
		return nil
	}
	if m.scr != nil {
		if w := m.scr.word(); m.scr.cmdLineOn() || w == "visual" || w == "select" {
			return nil
		}
	}
	t := n.all[n.id]
	if t == nil || t.path != m.file {
		return nil
	}
	return t
}

// noteTablesCame — таблицы файла после правки или открытия.
func (m model) noteTablesCame(msg nvimNoteTablesMsg) model {
	n, path := m.notes, m.relFile(msg.path)
	if msg.seq < n.edited && path == n.path { // до правки, которая уже на экране
		return m
	}
	was := map[int]*noteTable{}
	for id, t := range n.all {
		if t.path == path {
			was[id] = t
			delete(n.all, id)
		}
	}
	for i := range msg.list {
		t := msg.list[i]
		t.path = path
		if old := was[t.id]; old != nil {
			t.first = old.first
			if t.id == n.id && !slices.Equal(old.raw, t.raw) { // таблицу сменили не отсюда
				n.drop()
			}
		}
		t.parse()
		n.all[t.id] = &t
	}
	n.clamp()
	return m
}

// drop — таблица другая: вводить, спрашивать и выделять больше нечего.
func (n *noteTables) drop() {
	n.field, n.ask, n.run, n.press = nil, "", nil, notePress{}
}

func (n *noteTables) clamp() {
	t := n.all[n.id]
	if t == nil {
		n.id = 0
		n.drop()
		return
	}
	n.row = max(min(n.row, len(t.raw)-1), 0)
	n.col = max(min(n.col, t.cols-1), 0)
}

// noteCame — Neovim сказал, где курсор. Ждали отмены или новой таблицы — теперь
// клавиши, которые нажали тем временем.
func (m model) noteCame(msg nvimNoteAtMsg) (model, tea.Cmd) {
	m = m.noteAt(msg)
	n := m.notes
	if n.waiting == 0 || msg.seq < n.waiting {
		return m, nil
	}
	late := n.late
	n.waiting, n.late = 0, nil
	var cmds []tea.Cmd
	for _, k := range late {
		var cmd tea.Cmd
		m, cmd = m.key(k)
		cmds = append(cmds, cmd)
	}
	return m, tea.Batch(cmds...)
}

// noteUndo — общая с текстом отмена: undo или redo.
func (m model) noteUndo(cmd string) {
	m.ed.lua("lagezentrum_table_undo(...)", m.notes.wait(), cmd)
}

// wait — номер просьбы, ответа на которую ждут клавиши.
func (n *noteTables) wait() int {
	n.seq++
	n.waiting = n.seq
	return n.seq
}

// noteAt — курсор туда, где он у Neovim.
func (m model) noteAt(msg nvimNoteAtMsg) model {
	n := m.notes
	if msg.seq < n.seq {
		return m
	}
	n.off = n.off && msg.id != 0 && msg.seq == n.leaving // ушли, а Neovim остался: некуда
	if msg.id == n.id && msg.row == n.row {
		return m
	}
	if n.press.pull {
		n.unpull()
	}
	n.drop()
	if msg.id != n.id {
		n.col = 0
	}
	n.id, n.row = msg.id, msg.row
	if n.row == 1 {
		n.row = 0
	}
	n.clamp()
	return m
}

// noteGo — курсор на строку row, столбец col.
func (m model) noteGo(t *noteTable, row, col int) {
	n := m.notes
	n.run, n.ask, n.off = nil, "", false
	n.col = max(min(col, t.cols-1), 0)
	if row != n.row || n.id != t.id {
		n.id, n.row = t.id, row
		m.noteSync(t)
	}
}

// noteSync — курсор Neovim — туда же.
func (m model) noteSync(t *noteTable) {
	n := m.notes
	n.seq++
	m.ed.lua("lagezentrum_table_go(...)", n.seq, t.id, n.row)
}

// noteLeave — из таблицы в текст под ней или над ней. В write он появится, если его
// нет, а в read после конца файла просто снимается выделение.
func (m model) noteLeave(t *noteTable, down bool) {
	n := m.notes
	n.drop()
	n.id, n.off = 0, down
	n.seq++
	n.leaving = n.seq
	m.ed.lua("lagezentrum_table_leave(...)", n.seq, t.id, down)
}

// mark — Shift+←/→ и мышь: выделить ячейки строки до столбца col.
func (n *noteTables) mark(t *noteTable, col int) {
	col = max(min(col, t.cols-1), 0)
	from := n.col
	if n.run != nil {
		from = n.run.from
	}
	n.col, n.ask, n.off, n.run = col, "", false, nil
	if from != col {
		n.run = &noteRun{from: from, to: col}
	}
}

// ——— Клавиши ———

// noteKeyOn — клавиша — таблице в заметке; ok — false: она не для неё.
func (m model) noteKeyOn(msg tea.KeyPressMsg, k string) (model, tea.Cmd, bool) {
	if n := m.notes; n.waiting > 0 && m.focus == focusEditor && !m.help {
		n.late = append(n.late, msg) // таблица сейчас станет другой
		return m, nil, true
	}
	t := m.noteOn()
	if t == nil || m.focus != focusEditor || m.help {
		return m, nil, false
	}
	mm, cmd, ok := m.noteKey(t, msg, k)
	if ok || !m.write() || k == "alt+left" || k == "alt+right" || k == "alt+v" || k == "esc" || treeKeys[k] && m.layout().tree && m.tree.kids != nil {
		return mm, cmd, ok
	}
	return mm, cmd, true // до скрытого текста клавиша дойти не должна
}

func (m model) noteKey(t *noteTable, msg tea.KeyPressMsg, k string) (model, tea.Cmd, bool) {
	n := m.notes
	if n.press.pull { // клавиша, пока тянут столбец, — он вернулся на место
		n.unpull()
		if k == "esc" {
			return m, nil, true
		}
	}
	if n.off { // под таблицей текста нет: стрелка возвращает выделение
		switch k {
		case "up", "left", "right":
			n.off = false
			return m, nil, true
		case "down", "esc", "backspace", "enter":
			return m, nil, true
		}
		return m, nil, false
	}
	if mm, cmd, ok := m.noteEditKey(t, msg, k); ok { // notetableedit.go
		return mm, cmd, true
	}
	page := max(m.layout().h-tableHead, 1)
	switch k {
	case "up":
		if n.row == 0 {
			m.noteLeave(t, false)
			break
		}
		m.noteGo(t, t.step(n.row, -1), n.col)
	case "down":
		if n.row == t.step(n.row, 1) {
			m.noteLeave(t, true)
			break
		}
		m.noteGo(t, t.step(n.row, 1), n.col)
	case "left", "shift+tab":
		m.noteGo(t, n.row, n.col-1)
	case "right", "tab":
		m.noteGo(t, n.row, n.col+1)
	case "home":
		m.noteGo(t, n.row, 0)
	case "end":
		m.noteGo(t, n.row, t.cols-1)
	case "shift+left":
		n.mark(t, n.col-1)
	case "shift+right":
		n.mark(t, n.col+1)
	case "ctrl+up":
		m.noteGo(t, t.step(n.row, -TreeJump), n.col)
	case "ctrl+down":
		m.noteGo(t, t.step(n.row, TreeJump), n.col)
	case "pgup":
		m.noteGo(t, t.step(n.row, -page), n.col)
	case "pgdown":
		m.noteGo(t, t.step(n.row, page), n.col)
	case "ctrl+home", "ctrl+end":
		n.drop()
		m.ed.lua("lagezentrum_move(...)", map[string]string{"ctrl+home": "top", "ctrl+end": "bottom"}[k])
	case "esc", "backspace":
		m.err = ""
		if n.run != nil {
			n.run = nil
			break
		}
		m.noteLeave(t, true)
	case "enter", "ctrl+enter": // в write Enter правит (noteEditKey)
		mm, cmd := m.noteFollow(t, k == "ctrl+enter")
		return mm, cmd, true
	case "ctrl+c":
		if s := n.copied(t); s != "" {
			return m, copyText(s), true
		}
	default:
		return m, nil, false
	}
	return m, nil, true
}

// noteFollow — открыть первую ссылку ячейки; newTab — в новой вкладке.
func (m model) noteFollow(t *noteTable, newTab bool) (model, tea.Cmd) {
	n := m.notes
	link := valueLink(database.Value{t.cell(n.row, n.col)})
	if link == "" || m.files == nil {
		return m, nil
	}
	return m.followFrom(t.path, t.path, strings.TrimSuffix(link, `\\`), newTab)
}

// picked — столбец col выделен, а выделения нет — под курсором.
func (n *noteTables) picked(col int) bool { return n.run.has(col) || n.run == nil && col == n.col }

// copied — выделенные ячейки или ячейка курсора, как их кладёт в буфер Excel.
func (n *noteTables) copied(t *noteTable) string {
	var out []string
	for c := range t.cols {
		if n.picked(c) {
			out = append(out, t.cell(n.row, c))
		}
	}
	return strings.Join(out, "\t")
}

// noteStray — клавиша вернулась из Neovim: она для таблицы.
func (m model) noteStray(key string) (model, tea.Cmd) {
	msg, ok := strayKey(key)
	if t := m.noteOn(); t != nil && ok {
		mm, cmd, _ := m.noteKey(t, msg, theme.Key(msg))
		return mm, cmd
	}
	return m, nil
}

// strayKey — клавиша из записи Neovim (keytrans).
func strayKey(s string) (tea.KeyPressMsg, bool) {
	codes := map[string]rune{"Up": tea.KeyUp, "Down": tea.KeyDown, "Left": tea.KeyLeft, "Right": tea.KeyRight, "CR": tea.KeyEnter,
		"Tab": tea.KeyTab, "BS": tea.KeyBackspace, "Del": tea.KeyDelete, "Home": tea.KeyHome, "End": tea.KeyEnd,
		"PageUp": tea.KeyPgUp, "PageDown": tea.KeyPgDown, "Space": tea.KeySpace, "Esc": tea.KeyEscape}
	if s == "<lt>" {
		s = "<"
	}
	if r := []rune(s); len(r) == 1 {
		return tea.KeyPressMsg{Code: r[0], Text: s}, true
	}
	name, ok := strings.CutPrefix(strings.TrimSuffix(s, ">"), "<")
	if !ok {
		return tea.KeyPressMsg{}, false
	}
	var mod tea.KeyMod
	for len(name) > 2 && name[1] == '-' {
		mod |= map[byte]tea.KeyMod{'S': tea.ModShift, 'C': tea.ModCtrl, 'M': tea.ModAlt, 'A': tea.ModAlt}[name[0]]
		name = name[2:]
	}
	code, ok := codes[name]
	if r := []rune(strings.ToLower(name)); !ok && len(r) == 1 && mod != 0 {
		code, ok = r[0], true
	}
	k := tea.KeyPressMsg{Code: code, Mod: mod}
	if name == "Space" && mod == 0 {
		k.Text = " "
	}
	return k, ok
}

// noteHints — подсказки таблицы; own — только они.
func (m model) noteHints() (h []theme.KeyHint, own, ok bool) {
	t := m.noteOn()
	if t == nil || m.focus != focusEditor {
		return nil, false, false
	}
	n := m.notes
	move := []theme.KeyHint{{Key: "↑↓←→", Do: "move"}}
	switch {
	case n.field != nil:
		if n.run != nil && n.run.on {
			return []theme.KeyHint{{Key: "enter", Do: "next"}, {Key: "esc", Do: "cancel"}}, true, true
		}
		return []theme.KeyHint{{Key: "enter", Do: "save"}, {Key: "esc", Do: "cancel"}, {Key: "tab", Do: "next"}}, true, true
	case n.ask != "":
		return []theme.KeyHint{{Key: "enter", Do: "delete"}, {Key: "esc", Do: "cancel"}}, true, true
	case n.press.pull:
		return []theme.KeyHint{{Key: "esc", Do: "cancel"}}, true, true
	case !m.write():
		return append(move, theme.KeyHint{Key: "shift+←→", Do: "select"}, theme.KeyHint{Key: "enter", Do: "open link"}, theme.KeyHint{Key: "ctrl+c", Do: "copy"}, theme.KeyHint{Key: "esc", Do: "to text"}), false, true
	case n.row == 0:
		return append(move, theme.KeyHint{Key: "enter", Do: "rename"}, theme.KeyHint{Key: "ctrl+a", Do: "new column"}, theme.KeyHint{Key: "x", Do: "delete"},
			theme.KeyHint{Key: "alt+←→", Do: "move column"}, theme.KeyHint{Key: "shift+←→", Do: "select"}, theme.KeyHint{Key: "ctrl+c/v", Do: "copy/paste"},
			theme.KeyHint{Key: "ctrl+z", Do: "undo"}, theme.KeyHint{Key: "esc", Do: "to text"}), false, true
	}
	return append(move, theme.KeyHint{Key: "enter", Do: "edit"}, theme.KeyHint{Key: "ctrl+a", Do: "new row"}, theme.KeyHint{Key: "x", Do: "delete row"},
		theme.KeyHint{Key: "alt+↑↓", Do: "move row"}, theme.KeyHint{Key: "shift+←→", Do: "select"}, theme.KeyHint{Key: "ctrl+c/v", Do: "copy/paste"},
		theme.KeyHint{Key: "del", Do: "clear"}, theme.KeyHint{Key: "ctrl+enter", Do: "open link"}, theme.KeyHint{Key: "ctrl+z", Do: "undo"}, theme.KeyHint{Key: "esc", Do: "to text"}), false, true
}
