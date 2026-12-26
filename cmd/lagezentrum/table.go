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
	total  int
	widths []int // по содержимому, без полей

	picked    bool   // ячейка выбрана; нет — курсора нет, пока не щёлкнут или не нажмут стрелку
	row, col  int    // курсор
	key       string // его строка: после перечитывания он на ней же
	top, left int    // первая видимая строка и первый видимый столбец после имени
	click     time.Time

	field  *cellField // что сейчас вводится (tablefield.go)
	ask    string     // вопрос у строки курсора: «delete?»
	making string     // заметка, которую сейчас создают: файла ещё может не быть
	keep   []string   // только что созданные строки: видны и мимо фильтра
	drag   int        // тянут правую границу столбца drag-1; 0 — нет
	dragW  int        // её ширина сейчас и до того
	was    int
	pull   *colPull // столбец тянут за заголовок (tablepull.go)

	side sideState // боковое меню (side.go)

	log     tableLog // история правок (tableedit.go)
	pending int      // сколько правок ещё пишется
	edits   int      // сколько их было всего
	dirty   bool     // правка не записалась: на экране не то, что на диске
}

// Самые широкие столбцы, пока ширину не выбрали.
const (
	TableNameMax = 40
	TableColMax  = 30
	tableHead    = 2 // строк над записями: заголовок и линия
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
	t.rows, t.total, t.fields, t.widths = nil, 0, nil, nil
	t.field, t.ask, t.drag, t.pull = nil, "", 0, nil
	t.side.close()
}

// build — строки, столбцы и их ширина для вида t.view.
func (t *table) build() {
	t.ready, t.err = true, ""
	if i, err := t.db.FindView(t.name); err == nil {
		t.view = i
	}
	t.view = min(t.view, len(t.db.Views)-1) // вида больше нет — тот, что на его месте
	t.name = t.db.Views[t.view].Name
	col := "" // курсор остаётся в своём столбце
	if t.col > 0 && t.col <= len(t.fields) {
		col = t.fields[t.col-1].Name
	}
	t.rows, t.total = t.db.Rows(t.view, t.notes, t.shownAlways()...)
	t.fields, t.kinds, t.widths = nil, nil, []int{ansi.StringWidth(nameTitle)}
	for _, f := range t.db.Fields(t.view) {
		if !f.Hidden {
			t.fields = append(t.fields, f)
			t.kinds = append(t.kinds, t.db.KindOf(f.Name))
			t.widths = append(t.widths, ansi.StringWidth(fieldTitle(f.Name)))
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
		t.widths[0] = max(t.widths[0], ansi.StringWidth(safeName(r.Name)))
		for i := range t.fields {
			s, _ := t.cell(r, i+1)
			t.widths[i+1] = max(t.widths[i+1], ansi.StringWidth(s))
		}
	}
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
	t.checkField()
	t.checkSide()
	switch {
	case t.adding():
	case len(t.rows) == 0:
		t.picked = false
	case t.key != "" && t.rowAt(t.key) >= 0: // ключ без курсора — отмена: показать, что вернулось
		t.picked = true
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
	t.picked = true
	t.moveTo(row, col)
}

// unpick — ничего не выбрано; таблица остаётся прокрученной, как была.
func (t *table) unpick() {
	t.picked = false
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
	if t.row < len(t.rows) {
		t.key = t.rows[t.row].Key()
	}
}

// tableSpan — столбец на экране: где начинается и сколько занимает с полями;
// после него — линия.
type tableSpan struct{ col, x, w int }

// spans — видимые столбцы в ширине w: имя всегда, остальные — начиная с
// t.left. Последний бывает обрезан краем.
func (t *table) spans(w int) []tableSpan {
	if len(t.widths) == 0 {
		return nil
	}
	name := t.widths[0] + 2
	if len(t.fields) > 0 {
		wide := w * 2 / 5
		if t.drag == 1 || t.db.Views[t.view].NameWidth > 0 { // ширину выбрали
			wide = w * 4 / 5
		}
		name = min(name, max(wide, 12))
	}
	out := []tableSpan{{0, 0, min(name, w)}}
	for x, c := out[0].w+1, 1+t.left; c < len(t.widths); c++ {
		cw := min(t.widths[c]+2, w-x)
		if cw < min(t.widths[c]+2, 6) { // от столбца виден лишь краешек
			break
		}
		out = append(out, tableSpan{c, x, cw})
		x += cw + 1
	}
	return out
}

// fit — прокрутка такая, чтобы курсор, если он есть, был виден в таблице w×h;
// столбец тянут — чтобы был виден он.
func (t *table) fit(w, h int) {
	col := t.col
	if p := t.pulled(); p > 0 {
		col = p
	}
	h = max(h-tableHead, 1)
	t.top = max(min(t.top, t.count()-h), 0)
	if t.picked {
		t.top = max(min(t.top, t.row), t.row-h+1)
	}
	t.left = max(min(t.left, len(t.fields)-1), 0)
	if col > 0 {
		t.left = min(t.left, col-1)
	}
	whole := func() bool {
		s := t.spans(w)
		last := s[len(s)-1]
		return last.col > col || last.col == col && last.w == t.widths[col]+2
	}
	for len(t.widths) > 0 && col > 0 && t.left < col-1 && !whole() {
		t.left++
	}
	for t.left > 0 { // справа пусто — показать больше
		t.left--
		if s := t.spans(w); s[len(s)-1].col < len(t.fields) || s[len(s)-1].w < t.widths[len(t.fields)]+2 {
			t.left++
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
	page := max(m.layout().h-tableHead, 1)
	switch k {
	case "esc", "backspace":
		if !t.picked || m.help { // Esc сначала закрывает подсказки
			return m, nil, false
		}
		m.err = ""
		t.unpick()
	case "up":
		t.moveTo(t.row-1, t.col)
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
	case "enter", "alt+enter", "ctrl+enter":
		if t.col == 0 {
			m, cmd := m.tableOpen(t)
			return m, cmd, true
		}
		if k == "enter" {
			m, cmd := m.editCell(t, "")
			return m, cmd, true
		}
	default:
		if mm, cmd, ok := m.editKey(t, msg, k); ok {
			return mm, cmd, true
		}
		return m, nil, tableOff(k)
	}
	return m, nil, true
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
	if t == nil || l.small || l.inSide(x) || m.menu || m.help || x < l.editX || x >= l.editX+l.editW || y < 1+tableHead || y > l.h {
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

// ColMin и ColMax — пределы ширины столбца, которую тянут мышью.
const (
	ColMin = 3
	ColMax = 200
)

// tableEdge — граница столбца под мышью: какого и его ширина. Тянуть её можно
// только в write: ширина записана в базе.
func (m model) tableEdge(x, y int) (col, w int, ok bool) {
	t, l := m.drawnTable(), m.layout()
	if t == nil || l.inSide(x) || l.small || m.menu || !m.set.Write || y < 1 || y > l.h || y >= 1+tableHead+max(len(t.rows)-t.top, 0) {
		return 0, 0, false
	}
	for _, s := range t.spans(l.editW) {
		if x-l.editX == s.x+s.w && x < l.editX+l.editW {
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
	col, w := t.drag-1, t.dragW
	field := database.FileName
	if col > 0 {
		field = t.fields[col-1].Name
	}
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

// tableClick — клик: курсор на ячейку; второй по имени — открыть, как Enter.
func (m model) tableClick(row, col int) (model, tea.Cmd) {
	t, now := m.shownTable(), time.Now()
	t.ask = ""
	if col < 0 { // правее столбцов — строка та же
		col = t.col
	}
	again := t.picked && row == t.row && col == t.col && now.Sub(t.click) <= DoubleClick
	t.pick(row, col)
	t.click = now
	if again {
		t.click = time.Time{}
		if col == 0 {
			return m.tableOpen(t)
		}
		return m.editCell(t, "")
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
	h := max(m.layout().h-tableHead, 1)
	button := ms.Button
	if ms.Mod.Contains(tea.ModShift) {
		button = map[tea.MouseButton]tea.MouseButton{tea.MouseWheelUp: tea.MouseWheelLeft, tea.MouseWheelDown: tea.MouseWheelRight}[button]
	}
	switch button {
	case tea.MouseWheelUp:
		t.top = max(t.top-3, 0)
	case tea.MouseWheelDown:
		t.top = max(min(t.top+3, len(t.rows)-h), 0)
	case tea.MouseWheelLeft:
		if t.moveTo(t.row, t.col-1); !t.picked {
			t.left = max(t.left-1, 0)
		}
	case tea.MouseWheelRight:
		if t.moveTo(t.row, t.col+1); !t.picked {
			t.left++ // лишнее уберёт fit
		}
	}
	t.moveTo(max(min(t.row, t.top+h-1), t.top), t.col)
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
		if m.set.Write {
			h = append(h, theme.KeyHint{Key: "ctrl+a", Do: "new"}, theme.KeyHint{Key: "ctrl+z", Do: "undo"}, theme.KeyHint{Key: "ctrl+shift+z", Do: "redo"})
		}
		return h, false
	case !m.set.Write || t == nil || t.err != "":
		return []theme.KeyHint{{Key: "↑↓←→", Do: "move"}, {Key: "enter", Do: "open"}, {Key: "esc", Do: "unselect"}}, false
	}
	return []theme.KeyHint{{Key: "↑↓←→", Do: "move"}, {Key: "enter", Do: "open/edit"}, {Key: "ctrl+a", Do: "new"},
		{Key: "ctrl+n", Do: "rename"}, {Key: "x", Do: "delete"}, {Key: "ctrl+c/v", Do: "copy/paste"},
		{Key: "ctrl+z", Do: "undo"}, {Key: "ctrl+shift+z", Do: "redo"}, {Key: "esc", Do: "unselect"}}, false
}
