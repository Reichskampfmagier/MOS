package sheet

import (
	"time"

	tea "charm.land/bubbletea/v2"
)

// Мышь: щелчок ставит курсор, с Shift или протянутый — выделяет, двойной — правит.
// Граница столбца в строке с буквами тянется. Координаты — от левого верхнего угла листа.

type press struct {
	on    bool
	pick  bool // выбирается адрес для формулы
	at    time.Time
	cell  Ref
	col   int // чью границу тянут
	from  int // где взялись
	was   int
	width int // какой стала ширина; 0 — границу не тянут
}

// doubleClick — второй щелчок по той же ячейке не позже этого — правка.
const doubleClick = 400 * time.Millisecond

// spot — что под мышью: ячейка, буква столбца (Row 0) или номер строки (Col 0).
func (t *Tab) spot(x, y int) (c Ref, edge bool, ok bool) {
	if x < 0 || x >= t.w || y < headLines-2 || y >= t.h || y == headLines-1 {
		return c, false, false
	}
	if y >= headLines {
		rows := t.rows()
		if y-headLines >= len(rows) {
			return c, false, false
		}
		c.Row = rows[y-headLines]
	}
	if x < t.gutter() {
		return c, false, c.Row > 0
	}
	for _, s := range t.cols() {
		at := x - t.gutter()
		if at < s.x+s.w {
			c.Col = s.col
			return c, false, true
		}
		if at == s.x+s.w {
			c.Col = s.col
			return c, true, true
		}
	}
	return c, false, false
}

// Click — нажата левая кнопка.
func (t *Tab) Click(x, y int, mod tea.KeyMod, write bool) (cmd tea.Cmd) {
	if t.doc == nil || t.clash != nil {
		return nil
	}
	write = write && !t.doc.heavy
	t.note, t.ask = "", ""
	if t.win != nil {
		bw, bh := winInner+2, t.win.height()
		bx, by := t.near(t.selected().A, bw, bh)
		if x >= bx && x < bx+bw && y >= by && y < by+bh {
			return t.winClick(y - by)
		}
		t.win = nil
		return nil
	}
	c, edge, ok := t.spot(x, y)
	if f := t.field; f != nil {
		if ok && !edge && c.Col > 0 && c.Row > 0 && f.canPick() && !(t.page == f.page && c == f.c) {
			from := c
			if f.pick != nil && mod.Contains(tea.ModShift) {
				from = f.pick.a
			}
			t.press = press{on: true, pick: true}
			t.pickAt(from, c)
			return nil
		}
		if fx, fy, _, seen := t.cellPlace(f.c); seen && !f.name && t.page == f.page && y == fy && x >= fx && ok && c == f.c {
			return nil
		}
		if cmd, ok = t.save(); !ok {
			return nil
		}
		if c, edge, ok = t.spot(x, y); !ok {
			return cmd
		}
	}
	if !ok {
		return cmd
	}
	t.onPages = false
	if edge && c.Row == 0 {
		if write {
			w := t.now().colWide(c.Col)
			t.press = press{on: true, col: c.Col, from: x, was: w, width: w}
		}
		return cmd
	}
	more := mod.Contains(tea.ModShift)
	switch {
	case c.Row == 0:
		more = more && t.whole == Columns
		t.whole, c.Row = Columns, max(t.top.Row, 1)
	case c.Col == 0:
		more = more && t.whole == Rows
		t.whole, c.Col = Rows, max(t.top.Col, 1)
	default:
		more = more && t.whole == Cells
		t.whole = Cells
	}
	double := !more && t.whole == Cells && t.press.cell == c && time.Since(t.press.at) < doubleClick
	t.press = press{on: true, cell: c, at: time.Now()}
	if t.moveTo(c, more); double && write {
		t.press = press{}
		t.open("")
	}
	return cmd
}

// Drag — мышь ведут с нажатой кнопкой; false — листа это не касается.
func (t *Tab) Drag(x, y int) bool {
	if !t.press.on || t.doc == nil {
		return false
	}
	if t.press.width > 0 {
		t.press.width = min(max(t.press.was+x-t.press.from, colMin), colMax)
		return true
	}
	// За краем — крайняя ячейка: страница едет следом.
	c, _, ok := t.spot(min(max(x, t.gutter()), t.w-1), min(max(y, headLines), t.h-1))
	if !ok {
		return true
	}
	switch {
	case t.press.pick:
		if t.field != nil && t.field.pick != nil {
			t.pickAt(t.field.pick.a, c)
		}
	case t.whole == Columns:
		t.moveTo(Ref{c.Col, t.cur.Row}, true)
	case t.whole == Rows:
		t.moveTo(Ref{t.cur.Col, c.Row}, true)
	default:
		t.moveTo(c, true)
	}
	return true
}

// Release — кнопку отпустили: ширина столбца — в файл.
func (t *Tab) Release() (cmd tea.Cmd, ok bool) {
	was := t.press
	t.press.on, t.press.width = false, 0
	if !was.on || t.doc == nil {
		return nil, false
	}
	if was.width > 0 && was.width != was.was {
		page := t.page
		return t.try(func(b *Book) error { return b.setWidth(b.page(page), was.col, fileWidth(was.width)) }), true
	}
	return nil, true
}

// Wheel — колесо: dc столбцов, dr строк.
func (t *Tab) Wheel(dc, dr int) {
	if t.doc != nil && t.win == nil && t.clash == nil {
		t.scroll(dc, dr)
	}
}

// ShowPage — щелчок по имени страницы.
func (t *Tab) ShowPage(name string) tea.Cmd {
	var cmd tea.Cmd
	if t.doc == nil || t.clash != nil {
		return nil
	}
	if f := t.field; f == nil || !f.canPick() {
		var ok bool
		if cmd, ok = t.Finish(); !ok {
			return nil
		}
	}
	t.onPages = false
	t.show(name)
	return cmd
}
