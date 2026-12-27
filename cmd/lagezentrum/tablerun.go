package main

import (
	"slices"

	tea "charm.land/bubbletea/v2"

	"mos/internal/database"
)

// Правка подряд: Shift+←/→ или мышь выделяют ячейки одной строки, Enter правит
// самую левую, следующий Enter сохраняет и сразу открывает следующую. После
// последней выделения нет, курсор — на ней. Esc бросает нынешнюю ячейку и
// заканчивает: сохранённое остаётся. Галочки и сведения о файле пропускаются.
//
// С самим выделением в базе работает только Enter; Shift+←/→ его меняют, отмена
// работает как обычно, остальные клавиши его снимают.

// cellRun — выделенные ячейки строки курсора. Столбцы — по именам: пока правят,
// таблицу собирают заново.
type cellRun struct {
	from   string   // от какого столбца выделяли
	fields []string // выделенные, слева направо
	left   []string // идёт правка: что ещё впереди
	on     bool     // правка идёт
}

// marked — ячейка столбца col выделена.
func (t *table) marked(col int) bool {
	return t.run != nil && slices.Contains(t.run.fields, t.fieldName(col))
}

// markTo — выделить от столбца, где начали, до col; там и курсор.
func (t *table) markTo(col int) {
	from := t.fieldName(t.col)
	if t.run != nil {
		from = t.run.from
	}
	t.moveTo(t.row, col)
	a, b := t.column(from), t.col
	if a < 0 || a == b { // выделенная одна — это просто курсор
		return
	}
	t.run = &cellRun{from: from}
	for c := min(a, b); c <= max(a, b); c++ {
		t.run.fields = append(t.run.fields, t.fieldName(c))
	}
}

// startRun — Enter на выделенном: править подряд.
func (m model) startRun(t *table) (model, tea.Cmd) {
	r := t.run
	if !m.write() || t.row >= len(t.rows) {
		return m, nil
	}
	r.left = slices.DeleteFunc(slices.Clone(r.fields), func(f string) bool {
		return t.fixed(t.column(f)) || t.db.KindOf(f) == database.Check || t.rows[t.row].Locked[f]
	})
	r.on = true
	return m.nextRun(t)
}

// nextRun — открыть следующую ячейку; её нет — правка подряд кончилась.
func (m model) nextRun(t *table) (model, tea.Cmd) {
	for r := t.run; r != nil && len(r.left) > 0; {
		c := t.column(r.left[0])
		r.left = r.left[1:]
		if c >= 0 {
			t.col = c
			return m.enterCell(t)
		}
	}
	t.run = nil
	return m, nil
}

// runKey — Enter или Tab посреди правки подряд: сохранить и дальше. У multi
// Enter ставит и снимает варианты, дальше — Tab.
func (m model) runKey(t *table, k string) (model, tea.Cmd) {
	f, r := t.field, t.run
	var saved tea.Cmd
	switch {
	case f.pick && (k == "enter" || len(f.text) > 0):
		if m, saved = m.pickItem(t); k == "enter" && t.field != nil {
			return m, saved
		}
		t.closeCell()
	default:
		if f.date != nil && k == "enter" {
			f.date.take()
		}
		mm, cmd, ok := m.saveCell(t)
		if !ok {
			return mm, cmd
		}
		m, saved = mm, cmd
	}
	if t.rowAt(f.key) != t.row { // строка с новым значением ушла из вида
		return m, saved
	}
	t.run = r
	m, cmd := m.nextRun(t)
	return m, tea.Batch(saved, cmd)
}

// moveColumn — Alt+←/→ на заголовке: столбец — на место соседа. У края — ничего.
func (m model) moveColumn(t *table, d int) (model, tea.Cmd) {
	if c := t.col + d; c < 0 || c >= len(t.fields) {
		return m, nil
	}
	field, view := t.fieldName(t.col), t.name
	return m.tableDo(t, tableOp{field: field, view: view, change: func(db *database.Database) error {
		return db.MoveField(db.ViewAt(view), field, d)
	}})
}
