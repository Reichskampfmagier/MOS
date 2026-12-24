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
// docs/specs/database.md. Пока — просмотр: ходить, прокручивать, открывать
// заметки; правка — следующий этап.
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
	view  int

	// Собранное из них (build). Столбец 0 — имя, дальше — fields.
	fields []database.Field
	kinds  []database.Kind
	rows   []database.Row
	total  int
	widths []int // по содержимому, без полей

	row, col  int    // курсор
	key       string // его строка: после перечитывания он на ней же
	top, left int    // первая видимая строка и первый видимый столбец после имени
	click     time.Time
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
	if p := m.active(i); !isTable(p) {
		return p
	}
	return ""
}

// shownTable — таблица на экране; nil — её нет.
func (m model) shownTable() *table { return m.tables[m.table()] }

func (t *table) fail(err error) {
	*t = table{ready: true, err: safeName(err.Error()), key: t.key, row: t.row, col: t.col}
}

// build — строки, столбцы и их ширина для вида t.view.
func (t *table) build() {
	t.ready, t.err = true, ""
	t.view = min(t.view, len(t.db.Views)-1)
	t.rows, t.total = t.db.Rows(t.view, t.notes)
	t.fields, t.kinds, t.widths = nil, nil, []int{ansi.StringWidth(nameTitle)}
	for _, f := range t.db.Fields(t.view) {
		if !f.Hidden {
			t.fields = append(t.fields, f)
			t.kinds = append(t.kinds, t.db.KindOf(f.Name))
			t.widths = append(t.widths, ansi.StringWidth(fieldTitle(f.Name)))
		}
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
	for i, f := range t.fields {
		if t.widths[i+1] = min(t.widths[i+1], TableColMax); f.Width > 0 {
			t.widths[i+1] = f.Width
		}
	}
	if i := slices.IndexFunc(t.rows, func(r database.Row) bool { return r.Key() == t.key }); i >= 0 {
		t.row = i
	}
	t.moveTo(t.row, t.col)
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

// moveTo — курсор на ячейку (в пределах).
func (t *table) moveTo(row, col int) {
	t.row = max(min(row, len(t.rows)-1), 0)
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
		name = min(name, max(w*2/5, 12))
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

// fit — прокрутка такая, чтобы курсор был виден в таблице w×h.
func (t *table) fit(w, h int) {
	h = max(h-tableHead, 1)
	t.top = max(min(t.top, t.row, len(t.rows)-h), t.row-h+1, 0)
	t.left = max(min(t.left, len(t.fields)-1), 0)
	if t.col > 0 {
		t.left = min(t.left, t.col-1)
	}
	whole := func() bool {
		s := t.spans(w)
		last := s[len(s)-1]
		return last.col > t.col || last.col == t.col && last.w == t.widths[t.col]+2
	}
	for len(t.widths) > 0 && t.col > 0 && t.left < t.col-1 && !whole() {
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

// tableOff — сочетания дерева и текста, которым в таблице пока нечего делать:
// в дерево из неё они не уходят.
func tableOff(k string) bool { return treeKeys[k] || textKeys[k] }

// tableKey — клавиша таблицы; ok — клавиша была для неё.
func (m model) tableKey(k string) (model, tea.Cmd, bool) {
	t := m.shownTable()
	if t == nil {
		return m, nil, tableOff(k)
	}
	page := max(m.layout().h-tableHead, 1)
	switch k {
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
	default:
		return m, nil, tableOff(k)
	}
	return m, nil, true
}

// tableOpen — открыть заметку строки под курсором — в новой вкладке, чтобы
// таблица осталась; уже открыта — перейти к ней.
func (m model) tableOpen(t *table) (model, tea.Cmd) {
	if t.row >= len(t.rows) || t.rows[t.row].File == "" || m.ed == nil || m.nvimDown {
		return m, nil
	}
	m.err = ""
	m = m.openNew(t.rows[t.row].File)
	return m, m.saveTree()
}

// tableAt — ячейка под мышью; ok — мышь над строкой таблицы.
func (m model) tableAt(x, y int) (row, col int, ok bool) {
	t, l := m.shownTable(), m.layout()
	if t == nil || l.small || m.menu || m.help || x < l.editX || x >= l.editX+l.editW || y < 1+tableHead || y > l.h {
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

// tableClick — клик: курсор на ячейку; второй по имени — открыть, как Enter.
func (m model) tableClick(row, col int) (model, tea.Cmd) {
	t, now := m.shownTable(), time.Now()
	if col < 0 { // правее столбцов — строка та же
		col = t.col
	}
	again := row == t.row && col == t.col && now.Sub(t.click) <= DoubleClick
	t.moveTo(row, col)
	t.click = now
	if again {
		t.click = time.Time{}
		if col == 0 {
			return m.tableOpen(t)
		}
	}
	return m, nil
}

// tableWheel — колесо листает таблицу, с Shift — вбок; курсор остаётся в
// видимом.
func (m model) tableWheel(ms tea.Mouse) model {
	t := m.shownTable()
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
		t.moveTo(t.row, t.col-1)
	case tea.MouseWheelRight:
		t.moveTo(t.row, t.col+1)
	}
	t.moveTo(max(min(t.row, t.top+h-1), t.top), t.col)
	return m
}

// tableHints — подсказки таблицы.
func tableHints() []theme.KeyHint {
	return []theme.KeyHint{{Key: "↑↓←→", Do: "move"}, {Key: "enter", Do: "open"}}
}
