package main

import (
	"slices"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"magicos/internal/database"
	"magicos/internal/theme"
)

// Таблица — вкладка с базой данных (.database) на месте редактора. План —
// .scratch/lagezentrum-database/spec.md. Здесь — курсор, клавиши и мышь; правка ячеек —
// tablefield.go, запись на диск — tableedit.go, вид — tableview.go.
//
// Файл базы Neovim не открывает: под таблицей у него пустой буфер, как у пустой
// вкладки. Таблица занимает вкладку целиком, в двойной вкладке её не бывает.

// table — база данных на экране. Общая у копий модели: меняет её только Update.
type table struct {
	ready bool   // прочитана
	err   string // не прочиталась
	text  string
	db    database.Database
	notes []database.Note
	gone  map[string]bool // источники, папки которых нет
	view  int
	name  string // имя вида: номера сдвигаются

	// Собранное из них (build). Столбец 0 — имя, дальше — fields.
	fields []database.Field
	kinds  []database.Kind
	rows   []database.Row
	left   []int        // сколько строк без фильтра и после каждого условия (database.Rows)
	widths []int        // по содержимому, без полей
	totals []tableTotal // итог под каждым столбцом
	foot   bool         // строка итогов есть

	head     bool   // курсор — на заголовке столбца col, а не в строках
	plus     bool   // под строками — «+ add»
	picked   bool   // ячейка выбрана; нет — курсора нет, пока не щёлкнут или не нажмут стрелку
	row, col int    // курсор
	key      string // его строка: после перечитывания он на ней же
	top      int    // первая видимая строка
	first    int    // сколько столбцов после имени ушло за левый край
	click    time.Time

	field  *cellField // что сейчас вводится (tablefield.go)
	ask    string     // вопрос у строки курсора: «delete?»
	making string     // заметка, которую сейчас создают: файла ещё может не быть
	keep   []string   // только что созданные строки: видны и мимо фильтра
	drag   int        // тянут правую границу столбца drag-1; 0 — нет
	dragW  int        // её ширина сейчас и до того
	was    int
	pull   *colPull       // столбец тянут за заголовок (tablepull.go)
	room   int            // ширина таблицы на экране (fit)
	froze  map[string]int // ширина столбцов, пока что-то тянут: свободное место ждёт, пока отпустят

	side sideState // боковое меню (side.go)
	card cardState // и его экран row (siderow.go)

	log     tableLog // история правок (tableedit.go)
	pending int      // сколько правок ещё пишется
	edits   int      // сколько их было всего
	dirty   bool     // правка не записалась: на экране не то, что на диске
}

// Самые широкие столбцы, пока ширину не выбрали.
const (
	TableNameMax = 40
	TableColMax  = 30
	tableHead    = 4 // строк над записями: запрос, линия, заголовок и линия
)

// isTable — файл p показывается таблицей.
func isTable(p string) bool {
	t, ok := typeOf(p)
	return ok && t.kind == kindData
}

// table — база данных в текущей вкладке; "" — там не она.
func (m model) table() string {
	if i := m.curTab(); i >= 0 && isTable(m.tabs[i]) {
		return m.tabs[i]
	}
	return ""
}

// textFile — что показать Neovim во вкладке i: у таблицы и пустой — ничего.
func (m model) textFile(i int) string {
	if p := m.active(i); !ownTab(p) {
		return p
	}
	return ""
}

// shownTable — таблица на экране; nil — её нет.
func (m model) shownTable() *table { return m.tables[m.table()] }

func (t *table) fail(err error) {
	t.ready, t.err, t.text, t.dirty = true, safeName(err.Error()), "", false
	t.rows, t.left, t.fields, t.widths, t.totals, t.foot = nil, nil, nil, nil, nil, false
	t.field, t.ask, t.drag, t.pull, t.froze, t.head = nil, "", 0, nil, nil, false
	t.side.close()
}

// build — строки, столбцы и их ширина для вида t.view.
func (t *table) build() {
	t.ready, t.err, t.card.stale = true, "", true
	if i, err := t.db.FindView(t.name); err == nil {
		t.view = i
	}
	t.view = min(t.view, len(t.db.Views)-1) // вида больше нет — тот, что на его месте
	t.name = t.db.Views[t.view].Name
	col := "" // курсор остаётся в своём столбце
	if t.col > 0 && t.col <= len(t.fields) {
		col = t.fields[t.col-1].Name
	}
	t.rows, t.left = t.db.Rows(t.view, t.notes, t.shownAlways()...)
	t.fields, t.kinds, t.widths = nil, nil, []int{ansi.StringWidth(nameTitle)}
	for _, f := range t.db.Fields(t.view) {
		if !f.Hidden {
			t.fields = append(t.fields, f)
			t.kinds = append(t.kinds, t.db.KindOf(f.Name))
			t.widths = append(t.widths, ansi.StringWidth(t.heading(f.Name)))
		}
	}
	if c := t.column(col); c > 0 {
		t.col = c
	}
	for _, l := range t.db.Views[t.view].Sort { // место под стрелку
		if i := t.column(l.Field); i >= 0 {
			t.widths[i] += sortMarkW + 1
		}
	}
	for _, r := range t.rows {
		t.widths[0] = max(t.widths[0], nameIconW+ansi.StringWidth(safeName(r.Name)))
		for i := range t.fields {
			s, _ := t.cell(r, i+1)
			t.widths[i+1] = max(t.widths[i+1], ansi.StringWidth(s))
		}
	}
	t.countTotals()
	t.widths[0] = min(t.widths[0], TableNameMax)
	if w := t.db.Views[t.view].NameWidth; w > 0 {
		t.widths[0] = w
	}
	for i, f := range t.fields {
		if t.widths[i+1] = min(t.widths[i+1], TableColMax); f.Width > 0 {
			t.widths[i+1] = f.Width
		}
	}
	if t.drag > len(t.widths) {
		t.drag = 0
	} else if t.drag > 0 {
		t.widths[t.drag-1] = t.dragW
	}
	t.keepPull()
	if t.drag == 0 && t.pull == nil {
		t.froze = nil
	}
	t.checkField()
	t.checkSide()
	switch {
	case t.adding():
	case t.key != "" && t.rowAt(t.key) >= 0: // ключ без курсора — отмена: показать, что вернулось
		t.picked, t.head = true, false
	case len(t.rows) == 0 && !t.head:
		t.picked = false
	}
	if t.adding() {
		t.row = len(t.rows)
	} else if i := t.rowAt(t.key); i >= 0 {
		t.row = i
	} else {
		t.ask = "" // строки, о которой спрашивали, больше нет
	}
	t.moveTo(t.row, t.col)
}

// rowAt — где строка key; -1 — её нет.
func (t *table) rowAt(key string) int {
	return slices.IndexFunc(t.rows, func(r database.Row) bool { return r.Key() == key })
}

// shownAlways — строки, которых фильтр не прячет: созданные здесь и та, что
// правится.
func (t *table) shownAlways() []string {
	if t.field != nil && t.field.key != "" {
		return append(slices.Clone(t.keep), t.field.key)
	}
	return t.keep
}

// adding — внизу строка с именем новой записи.
func (t *table) adding() bool { return t.field != nil && t.field.key == "" }

// count — сколько строк на экране, вместе с новой.
func (t *table) count() int { return len(t.rows) + btoi(t.adding()) }

// lines — то же вместе с «+ add»: новая запись встаёт на его место.
func (t *table) lines() int { return len(t.rows) + btoi(t.adding() || t.plus) }

// body — сколько строк базы помещается в таблицу высотой h: внизу бывают итоги.
func (t *table) body(h int) int { return max(h-tableHead-btoi(t.foot), 1) }

// fieldName — поле столбца col: database.FileName или имя столбца.
func (t *table) fieldName(col int) string {
	if col > 0 && col <= len(t.fields) {
		return t.fields[col-1].Name
	}
	return database.FileName
}

// column — какой по счёту столбец поля; -1 — не показан.
func (t *table) column(field string) int {
	if field == database.FileName {
		return 0
	}
	if i := slices.IndexFunc(t.fields, func(f database.Field) bool { return f.Name == field }); i >= 0 {
		return i + 1
	}
	return -1
}

// pick — выбрать ячейку.
func (t *table) pick(row, col int) {
	t.picked, t.head = true, false
	t.moveTo(row, col)
}

// pickHead — курсор на заголовок столбца.
func (t *table) pickHead(col int) {
	t.picked, t.head, t.ask = true, true, ""
	t.moveTo(0, col)
}

// unpick — ничего не выбрано; таблица остаётся прокрученной, как была.
func (t *table) unpick() {
	t.picked, t.head = false, false
	t.moveTo(0, 0)
}

// moveTo — курсор на ячейку (в пределах); ничего не выбрано — его нет.
func (t *table) moveTo(row, col int) {
	if !t.picked {
		t.row, t.col, t.key = 0, 0, ""
		return
	}
	t.row = max(min(row, t.count()-1), 0)
	t.col = max(min(col, len(t.fields)), 0)
	t.key = ""
	if t.row < len(t.rows) && !t.head {
		t.key = t.rows[t.row].Key()
	}
}

// wide — ширина столбцов на экране в таблице шириной w, без полей: своя и доля
// свободного места (View.Free). Пока тянут границу или столбец, она стоит: иначе
// всё ехало бы из-под мыши.
func (t *table) wide(w int) []int {
	out := slices.Clone(t.widths)
	if len(out) == 0 {
		return out
	}
	v := t.db.Views[t.view]
	if len(t.fields) > 0 {
		most := w * 2 / 5
		if t.drag == 1 || v.NameWidth > 0 { // ширину выбрали
			most = w * 4 / 5
		}
		out[0] = min(out[0], max(most, 12)-2)
	}
	if t.froze != nil {
		for i := range out {
			if x, ok := t.froze[t.fieldName(i)]; ok && i != t.drag-1 {
				out[i] = x
			}
		}
		return out
	}
	free := w + 1
	for _, x := range out {
		free -= x + 3
	}
	if free <= 0 {
		return out
	}
	var to []int
	if v.Free.Field != "" && t.column(v.Free.Field) >= 0 {
		to = []int{t.column(v.Free.Field)}
	} else if v.Free.Last {
		to = []int{len(out) - 1}
	} else {
		for i := range out {
			if i == 0 && v.NameWidth == 0 || i > 0 && t.fields[i-1].Width == 0 {
				to = append(to, i)
			}
		}
	}
	for i, c := range to {
		out[c] += free/len(to) + btoi(i < free%len(to))
	}
	return out
}

// freeze — запомнить ширину столбцов: их начали тянуть.
func (t *table) freeze() {
	t.froze = nil
	at := map[string]int{}
	for i, x := range t.wide(t.room) {
		at[t.fieldName(i)] = x
	}
	t.froze = at
}

// tableSpan — столбец на экране: где начинается и сколько занимает с полями;
// после него — линия.
type tableSpan struct{ col, x, w int }

// spans — видимые столбцы в ширине w: имя всегда, остальные — начиная с
// t.first. Последний бывает обрезан краем.
func (t *table) spans(w int) []tableSpan {
	wide := t.wide(w)
	if len(wide) == 0 {
		return nil
	}
	out := []tableSpan{{0, 0, min(wide[0]+2, w)}}
	for x, c := out[0].w+1, 1+t.first; c < len(wide); c++ {
		cw := min(wide[c]+2, w-x)
		if cw < min(wide[c]+2, 6) { // от столбца виден лишь краешек
			break
		}
		out = append(out, tableSpan{c, x, cw})
		x += cw + 1
	}
	return out
}

// fit — прокрутка такая, чтобы курсор, если он есть, был виден в таблице w×h;
// столбец тянут — чтобы был виден он. write — под строками есть «+ add»; за
// последней строкой видно и его.
func (t *table) fit(w, h int, write bool) {
	t.room, t.plus = w, write
	col := t.col
	if p := t.pulled(); p > 0 {
		col = p
	}
	h = t.body(h)
	t.top = max(min(t.top, t.lines()-h), 0)
	if t.picked && !t.head {
		low := t.row
		if h > 1 && t.row == len(t.rows)-1 {
			low = t.lines() - 1
		}
		t.top = max(min(t.top, t.row), low-h+1)
	}
	t.first = max(min(t.first, len(t.fields)-1), 0)
	if col > 0 {
		t.first = min(t.first, col-1)
	}
	wide := t.wide(w)
	whole := func() bool {
		s := t.spans(w)
		last := s[len(s)-1]
		return last.col > col || last.col == col && last.w == wide[col]+2
	}
	for len(wide) > 0 && col > 0 && t.first < col-1 && !whole() {
		t.first++
	}
	for t.first > 0 { // справа пусто — показать больше
		t.first--
		if s := t.spans(w); s[len(s)-1].col < len(t.fields) || s[len(s)-1].w < wide[len(t.fields)]+2 {
			t.first++
			break
		}
	}
}

// tableOff — сочетания дерева и текста: в дерево из таблицы они не уходят, даже
// когда делать им нечего.
func tableOff(k string) bool { return treeKeys[k] || textKeys[k] }

// tableKey — клавиша таблицы; ok — клавиша была для неё.
func (m model) tableKey(msg tea.KeyPressMsg, k string) (model, tea.Cmd, bool) {
	t := m.shownTable()
	if t == nil || !t.ready || t.err != "" {
		return m, nil, tableOff(k)
	}
	if t.field != nil {
		m, cmd := m.cellKey(t, msg, k) // tablefield.go
		return m, cmd, true
	}
	if t.ask != "" {
		if k == "x" {
			return m, nil, true // повторное нажатие ничего не меняет
		}
		t.ask = ""
		if k == "enter" {
			m, cmd := m.deleteRow(t)
			return m, cmd, true
		}
		return m, nil, true // любая другая клавиша только снимает вопрос
	}
	if k == "ctrl+z" {
		if mm, cmd, ok := m.tableBack(t); ok { // links.go
			return mm, cmd, true
		}
	}
	if d, ok := map[string]int{"ctrl+left": -1, "ctrl+right": 1}[k]; ok {
		m, cmd := m.nearView(t, d)
		return m, cmd, true
	}
	if t.head {
		return m.headerKey(t, msg, k)
	}
	if !t.picked {
		switch k {
		case "up", "down", "left", "right", "ctrl+up", "ctrl+down", "shift+up", "shift+down", "pgup", "pgdown", "home", "end":
			if len(t.rows) > 0 { // первая клавиша — на первую ячейку
				t.pick(0, 0)
			}
			return m, nil, true
		case "enter", "alt+enter", "ctrl+enter", "x", "ctrl+n", "ctrl+c", "ctrl+v":
			return m, nil, true // не над чем
		}
	}
	page := t.body(m.layout().h)
	switch k {
	case "esc", "backspace":
		if !t.picked || m.help { // Esc сначала закрывает подсказки
			return m, nil, false
		}
		m.err = ""
		t.unpick()
	case "up":
		if t.row == 0 {
			t.pickHead(t.col)
		} else {
			t.moveTo(t.row-1, t.col)
		}
	case "down":
		t.moveTo(t.row+1, t.col)
	case "left":
		t.moveTo(t.row, t.col-1)
	case "right":
		t.moveTo(t.row, t.col+1)
	case "ctrl+up":
		t.moveTo(t.row-TreeJump, t.col)
	case "ctrl+down":
		t.moveTo(t.row+TreeJump, t.col)
	case "shift+up":
		t.moveTo(0, t.col)
	case "shift+down":
		t.moveTo(len(t.rows)-1, t.col)
	case "pgup":
		t.moveTo(t.row-page, t.col)
	case "pgdown":
		t.moveTo(t.row+page, t.col)
	case "home":
		t.moveTo(t.row, 0)
	case "end":
		t.moveTo(t.row, len(t.fields))
	case "enter":
		m, cmd := m.enterCell(t)
		return m, cmd, true
	case "ctrl+enter":
		m, cmd := m.openHere(t)
		return m, cmd, true
	case "alt+enter":
	default:
		if mm, cmd, ok := m.editKey(t, msg, k); ok {
			return mm, cmd, true
		}
		return m, nil, tableOff(k)
	}
	return m, nil, true
}

// headerKey — клавиша, пока курсор на заголовке.
func (m model) headerKey(t *table, msg tea.KeyPressMsg, k string) (model, tea.Cmd, bool) {
	switch k {
	case "left":
		t.pickHead(t.col - 1)
	case "right":
		t.pickHead(t.col + 1)
	case "home":
		t.pickHead(0)
	case "end":
		t.pickHead(len(t.fields))
	case "esc", "backspace":
		if m.help { // Esc сначала закрывает подсказки
			return m, nil, false
		}
		m.err = ""
		t.unpick()
	case "down", "ctrl+down", "pgdown", "shift+down":
		m.err = ""
		if len(t.rows) == 0 {
			t.unpick()
			break
		}
		to := map[string]int{"ctrl+down": TreeJump - 1, "pgdown": t.body(m.layout().h) - 1, "shift+down": len(t.rows)}[k]
		t.pick(min(t.top+to, len(t.rows)-1), t.col)
	case "up", "ctrl+up", "shift+up", "pgup", "enter", "alt+enter", "ctrl+enter", "x", "ctrl+n", "ctrl+c", "ctrl+v":
	case "ctrl+a", "ctrl+z", "ctrl+shift+z":
		if mm, cmd, ok := m.editKey(t, msg, k); ok {
			return mm, cmd, true
		}
	default:
		return m, nil, tableOff(k)
	}
	return m, nil, true
}

// enterCell — Enter или двойной щелчок: имя — переименовать, значение — править.
func (m model) enterCell(t *table) (model, tea.Cmd) {
	if t.col > 0 {
		return m.editCell(t, "")
	}
	if !m.set.Write {
		return m, nil
	}
	return m.renameRow(t)
}

// openHere — Ctrl+Enter или щелчок с Ctrl: на имени — открыть файл, на значении —
// ссылку в нём.
func (m model) openHere(t *table) (model, tea.Cmd) {
	if t.col > 0 {
		return m.openLink(t, t.fieldName(t.col)) // links.go
	}
	return m.tableOpen(t)
}

// tableOpen — открыть заметку строки под курсором — в новой вкладке, чтобы
// таблица осталась; уже открыта — перейти к ней. У записи — сначала создать её.
func (m model) tableOpen(t *table) (model, tea.Cmd) {
	if t.row < len(t.rows) && t.rows[t.row].File == "" && m.set.Write {
		return m.makeNote(t, t.rows[t.row].Key(), "", "") // tonote.go
	}
	if t.row >= len(t.rows) || t.rows[t.row].File == "" || t.rows[t.row].File == t.making || m.ed == nil || m.nvimDown {
		return m, nil
	}
	m.err = ""
	m = m.openNew(t.rows[t.row].File)
	return m, m.saveTree()
}

// tableAt — ячейка под мышью; ok — мышь над строкой таблицы.
func (m model) tableAt(x, y int) (row, col int, ok bool) {
	t, l := m.shownTable(), m.layout()
	if t == nil || l.small || l.inSide(x) || m.menu || m.help || x < l.editX || x >= l.editX+l.editW || y < 1+tableHead || y > tableHead+t.body(l.h) {
		return 0, 0, false
	}
	row = t.top + y - 1 - tableHead
	col = -1
	for _, s := range t.spans(l.editW) {
		if x-l.editX >= s.x && x-l.editX <= s.x+s.w {
			col = s.col
		}
	}
	return row, col, row < len(t.rows)
}

// plusAt — мышь над «+ add» под строками.
func (m model) plusAt(x, y int) bool {
	t, l := m.drawnTable(), m.layout()
	return t != nil && t.plus && !t.adding() && !l.small && !l.inSide(x) && !m.menu && m.set.Write &&
		y == 1+tableHead+len(t.rows)-t.top && y > tableHead && y <= tableHead+t.body(l.h) && x >= l.editX && x < l.editX+t.spans(l.editW)[0].w
}

// headAt — столбец, над заголовком которого мышь.
func (m model) headAt(x, y int) (col int, ok bool) {
	t, l := m.drawnTable(), m.layout()
	if t == nil || l.small || l.inSide(x) || m.menu || y != tableHead-1 || x < l.editX || x >= l.editX+l.editW {
		return 0, false
	}
	for _, s := range t.spans(l.editW) {
		if x >= l.editX+s.x && x < l.editX+s.x+s.w {
			return s.col, true
		}
	}
	return 0, false
}

// ColMin и ColMax — пределы ширины столбца, которую тянут мышью.
const (
	ColMin = 3
	ColMax = 200
)

// tableEdge — граница столбца под мышью: какого и его ширина. Тянуть её можно
// только в write: ширина записана в базе. Последний столбец доходит до рамки, а её
// тянет панель, — у него граница — последний знак заголовка.
func (m model) tableEdge(x, y int) (col, w int, ok bool) {
	t, l := m.drawnTable(), m.layout()
	if t == nil || l.inSide(x) || l.small || m.menu || !m.set.Write || y < tableHead-1 || y > l.h || !t.foot && y >= 1+tableHead+max(t.lines()-t.top, 0) {
		return 0, 0, false
	}
	for _, s := range t.spans(l.editW) {
		if x-l.editX == s.x+s.w && x < l.editX+l.editW {
			return s.col, s.w - 2, true
		}
		if y <= tableHead && x-l.editX == l.editW-1 && s.x+s.w == l.editW && s.col == len(t.fields) && s.w == t.wide(l.editW)[s.col]+2 {
			return s.col, s.w - 2, true
		}
	}
	return 0, 0, false
}

// dragEdge — границу тянут: столбец до знака x.
func (m model) dragEdge(t *table, x int) {
	l := m.layout()
	for _, s := range t.spans(l.editW) {
		if s.col == t.drag-1 {
			t.dragW = max(min(x-l.editX-s.x-2, l.editW-s.x-2, ColMax), ColMin)
			t.widths[s.col] = t.dragW
		}
	}
}

// dropEdge — границу отпустили: ширина записывается в вид.
func (m model) dropEdge(t *table) (model, tea.Cmd) {
	w, field := t.dragW, t.fieldName(t.drag-1)
	t.drag = 0
	if w == t.was {
		t.build() // щёлкнули, но не тянули
		return m, nil
	}
	view := t.db.Views[t.view].Name
	return m.tableDo(t, tableOp{key: t.key, field: field, view: view, change: func(db *database.Database) error {
		return db.SetWidth(db.ViewAt(view), field, w)
	}})
}

// tableClick — клик: курсор на ячейку; второй — как Enter, с Ctrl — как
// Ctrl+Enter.
func (m model) tableClick(row, col int, mod tea.KeyMod) (model, tea.Cmd) {
	t, now := m.shownTable(), time.Now()
	t.ask = ""
	if col < 0 { // правее столбцов — строка та же
		col = t.col
	}
	again := t.picked && !t.head && row == t.row && col == t.col && now.Sub(t.click) <= DoubleClick
	t.pick(row, col)
	t.click = now
	if mod.Contains(tea.ModCtrl) {
		t.click = time.Time{}
		return m.openHere(t)
	}
	if again {
		t.click = time.Time{}
		return m.enterCell(t)
	}
	return m, nil
}

// tableWheel — колесо листает таблицу, с Shift — вбок; курсор остаётся в
// видимом.
func (m model) tableWheel(ms tea.Mouse) model {
	t := m.shownTable()
	if t.field != nil {
		if t.field.date != nil {
			m.dateWheel(t, ms) // datefield.go
		}
		return m
	}
	h := t.body(m.layout().h)
	button := ms.Button
	if ms.Mod.Contains(tea.ModShift) {
		button = map[tea.MouseButton]tea.MouseButton{tea.MouseWheelUp: tea.MouseWheelLeft, tea.MouseWheelDown: tea.MouseWheelRight}[button]
	}
	switch button {
	case tea.MouseWheelUp:
		t.top = max(t.top-3, 0)
	case tea.MouseWheelDown:
		t.top = max(min(t.top+3, t.lines()-h), 0)
	case tea.MouseWheelLeft:
		if t.moveTo(t.row, t.col-1); !t.picked {
			t.first = max(t.first-1, 0)
		}
	case tea.MouseWheelRight:
		if t.moveTo(t.row, t.col+1); !t.picked {
			t.first++ // лишнее уберёт fit
		}
	}
	if !t.head {
		t.moveTo(max(min(t.row, t.top+h-1, len(t.rows)-1), t.top), t.col)
	}
	return m
}

// tableHints — подсказки таблицы; own — только они: идёт ввод или стоит вопрос.
func (m model) tableHints() (h []theme.KeyHint, own bool) {
	t := m.shownTable()
	switch {
	case t != nil && t.pull != nil:
		return []theme.KeyHint{{Key: "esc", Do: "cancel"}}, true
	case t != nil && t.field != nil:
		return t.field.hints(), true
	case t != nil && t.ask != "":
		return []theme.KeyHint{{Key: "enter", Do: "delete"}, {Key: "esc", Do: "cancel"}}, true
	case t != nil && t.err == "" && !t.picked:
		h = []theme.KeyHint{{Key: "↑↓←→", Do: "select"}}
		h = append(h, theme.KeyHint{Key: "ctrl+←→", Do: "view"})
		if m.set.Write {
			h = append(h, theme.KeyHint{Key: "ctrl+a", Do: "new"}, theme.KeyHint{Key: "ctrl+z", Do: "undo"}, theme.KeyHint{Key: "ctrl+shift+z", Do: "redo"})
		}
		return h, false
	case t != nil && t.err == "" && t.head:
		return []theme.KeyHint{{Key: "←→", Do: "columns"}, {Key: "↓", Do: "rows"}, {Key: "ctrl+←→", Do: "view"}, {Key: "esc", Do: "unselect"}}, false
	case !m.set.Write || t == nil || t.err != "":
		return []theme.KeyHint{{Key: "↑↓←→", Do: "move"}, {Key: "ctrl+enter", Do: "open"}, {Key: "ctrl+←→", Do: "view"}, {Key: "esc", Do: "unselect"}}, false
	}
	return []theme.KeyHint{{Key: "↑↓←→", Do: "move"}, {Key: "enter", Do: "edit"}, {Key: "ctrl+enter", Do: "open"}, {Key: "ctrl+a", Do: "new"},
		{Key: "ctrl+n", Do: "rename"}, {Key: "x", Do: "delete"}, {Key: "ctrl+c/v", Do: "copy/paste"},
		{Key: "ctrl+z", Do: "undo"}, {Key: "ctrl+shift+z", Do: "redo"}, {Key: "ctrl+←→", Do: "view"}, {Key: "esc", Do: "unselect"}}, false
}
