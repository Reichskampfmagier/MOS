package main

import (
	"time"

	tea "charm.land/bubbletea/v2"
)

// Мышь в таблице заметки: щелчок выбирает ячейку, двойной в write — правит, с Ctrl —
// открывает ссылку. Потянули по строке — выделяются ячейки, в write за заголовок —
// переезжает столбец.

// noteFieldAt — мышь над открытым полем.
func (m model) noteFieldAt(ms tea.Mouse) bool {
	n := m.notes
	l, r, x, ok := m.gridAt(ms.X, ms.Y)
	if n == nil || n.field == nil || !ok || m.scr == nil {
		return false
	}
	t := n.all[n.id]
	id, row, ok := m.scr.part(l).noteRow(r)
	if t == nil || !ok || id != n.id || row != n.row {
		return false
	}
	fx, fw := t.fieldPlace(n, l.textW)
	return x >= fx && x < fx+fw
}

// noteClick — нажата левая кнопка; ok — на таблице.
func (m model) noteClick(ms tea.Mouse) (model, tea.Cmd, bool) {
	t, row, col, ok := m.noteSpot(ms)
	if !ok || m.inConflict() {
		return m, nil, false
	}
	n := m.notes
	same := n.id == t.id && n.row == row && n.col == col && !n.off
	twice := same && time.Since(n.click) < DoubleClick
	n.click = time.Now()
	m.err = ""
	if ms.Mod.Contains(tea.ModShift) && n.id == t.id && n.row == row {
		n.mark(t, col)
		return m, nil, true
	}
	m.noteGo(t, row, col)
	if ms.Mod.Contains(tea.ModCtrl) && t.path == m.file {
		mm, cmd := m.noteFollow(t, true)
		return mm, cmd, true
	}
	if twice && m.write() {
		return m, m.noteStart(t), true
	}
	n.press = notePress{on: true, from: col, x: ms.X}
	return m, nil, true
}

// noteDrag — мышь идёт с нажатой на таблице кнопкой.
func (m model) noteDrag(ms tea.Mouse) model {
	n := m.notes
	t := n.all[n.id]
	if t == nil || n.field != nil || ms.Button != tea.MouseLeft {
		return m.noteUp()
	}
	l := m.layout()
	l = l.on(l.half(n.press.x))
	col := t.columnAt(ms.X-l.textX, l.textW)
	if n.row == 0 && m.write() {
		if col != n.col {
			n.press.pull = true
			t.show(n.press.from, col)
			n.col = col
		}
		return m
	}
	if col != n.col {
		n.mark(t, col)
	}
	return m
}

// show — столбец from стоит на экране на месте to; в файле — пока нет.
func (t *noteTable) show(from, to int) {
	t.parse()
	for i := range t.parts {
		t.cells[i] = placed(t.cells[i], from, to)
		t.parts[i] = placed(t.parts[i], from, to)
	}
	t.wide, t.just = placed(t.wide, from, to), placed(t.just, from, to)
}

// noteUp — кнопку отпустили: столбец, который тянули, встаёт на место.
func (m model) noteUp() model {
	n := m.notes
	p := n.press
	n.press = notePress{}
	if t := n.all[n.id]; t != nil && p.pull {
		to := n.col
		t.parse()
		m.noteMoveColumn(t, p.from, to)
	}
	return m
}

// noteDrop — столбец, который тянули, — обратно.
func (n *noteTables) unpull() {
	if t := n.all[n.id]; t != nil && n.press.pull {
		t.parse()
		n.col = n.press.from
	}
	n.press = notePress{}
}
