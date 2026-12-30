package sheet

import (
	"strconv"
)

// Ходьба и выделение. Выделенное — прямоугольник между курсором и вторым углом;
// объединённая ячейка входит в него целиком. На букве столбца или номере строки
// выделены они сами.

// Step — на столько ячеек идёт Ctrl со стрелкой.
const Step = 5

// selected — выделенное; у столбцов и строк целиком — до края листа.
func (t *Tab) selected() Range {
	r := span(t.mark, t.cur)
	switch t.whole {
	case Columns:
		r.A.Row, r.B.Row = 1, MaxRows
	case Rows:
		r.A.Col, r.B.Col = 1, MaxCols
	default:
		r = t.now().grow(r)
	}
	return r
}

// grow — r вместе с объединёнными ячейками, которых касается.
func (p *page) grow(r Range) Range {
	for again := true; again; {
		again = false
		for _, m := range p.merges {
			if now := join(r, m); r.meets(m) && now != r {
				r, again = now, true
			}
		}
	}
	return r
}

func join(a, b Range) Range {
	return Range{Ref{min(a.A.Col, b.A.Col), min(a.A.Row, b.A.Row)}, Ref{max(a.B.Col, b.B.Col), max(a.B.Row, b.B.Row)}}
}

// many — выделено больше одной ячейки.
func (t *Tab) many() bool {
	p := t.now()
	return t.whole != Cells || p.anchor(t.cur) != p.anchor(t.mark) || t.cur != t.mark && !t.sameMerge()
}

func (t *Tab) sameMerge() bool {
	m, ok := t.now().merged(t.cur)
	return ok && m.has(t.mark)
}

// moved — ячейка через n от c; спрятанные не в счёт, объединённая — одна.
func (p *page) moved(c Ref, dc, dr int) Ref {
	step := func(at *int, d, most int, hidden map[int]bool) bool {
		for i := *at + d; i >= 1 && i <= most; i += d {
			if !hidden[i] {
				*at = i
				return true
			}
		}
		return false
	}
	sign := func(n int) int { return min(max(n, -1), 1) }
	for ; dc != 0; dc -= sign(dc) {
		if m, ok := p.merged(c); ok {
			if c.Col = m.A.Col; dc > 0 {
				c.Col = m.B.Col
			}
		}
		if !step(&c.Col, sign(dc), MaxCols, p.hidCols) {
			break
		}
	}
	for ; dr != 0; dr -= sign(dr) {
		if m, ok := p.merged(c); ok {
			if c.Row = m.A.Row; dr > 0 {
				c.Row = m.B.Row
			}
		}
		if !step(&c.Row, sign(dr), MaxRows, p.hidRows) {
			break
		}
	}
	return c
}

// moveTo — курсор на c; more — выделенное тянется за ним.
func (t *Tab) moveTo(c Ref, more bool) {
	t.none = false
	if t.cur = c; !more {
		t.mark = c
	}
	t.follow()
}

// step — стрелка: dc столбцов, dr строк. С края данных курсор уходит на заголовки.
func (t *Tab) step(dc, dr int, more bool) {
	p := t.now()
	switch t.whole {
	case Columns:
		if dr != 0 {
			if dr > 0 {
				t.whole = Cells
				t.moveTo(Ref{t.cur.Col, p.moved(Ref{1, 0}, 0, 1).Row}, false)
			} else if !more {
				t.onPages, t.whole, t.mark = true, Cells, t.cur
			}
			return
		}
	case Rows:
		if dc != 0 {
			if dc > 0 {
				t.whole = Cells
				t.moveTo(Ref{p.moved(Ref{0, 1}, 1, 0).Col, t.cur.Row}, false)
			}
			return
		}
	default:
		to := p.moved(t.cur, dc, dr)
		if to == t.cur && !more {
			if dc < -1 || dr < -1 { // шаг по пять на заголовок не проваливается
				return
			}
			if dr < 0 {
				t.whole = Columns
			} else if dc < 0 {
				t.whole = Rows
			}
			t.mark = t.cur
			t.follow()
			return
		}
	}
	t.moveTo(p.moved(t.cur, dc, dr), more)
}

// show — открыть страницу name: курсор — где был на ней.
func (t *Tab) show(name string) {
	if name == t.page {
		return
	}
	t.typed = Ref{}
	if t.page != "" {
		t.places[t.page] = t.place
	}
	if p := t.doc.page(name); p == nil {
		name = t.doc.Pages()[0]
	}
	t.page = name
	if t.place = start; t.places[name].cur != (Ref{}) {
		t.place = t.places[name]
	}
	t.follow()
}

// nearPage — страница через d; дальше края — никуда.
func (t *Tab) nearPage(d int) {
	names := t.doc.Pages()
	for i, n := range names {
		if n == t.page && i+d >= 0 && i+d < len(names) {
			t.show(names[i+d])
			return
		}
	}
}

// ——— Что на экране ———

// headLines — строк над данными: содержимое ячейки, буквы столбцов и линии под ними.
const headLines = 4

// Столбцы: сколько знаков занимает обычный и пределы, когда ширину меняют мышью.
const (
	colPlain = 10
	colMin   = 4
	colMax   = 120
)

// colWide — ширина столбца на экране, с полями по знаку.
func (p *page) colWide(col int) int {
	w := p.widths[col]
	if w == 0 {
		w = p.width
	}
	if w == 0 {
		return colPlain
	}
	return min(max(int(w+0.5)+1, colMin), colMax)
}

// fileWidth — ширина столбца для файла, чтобы на экране он занял n знаков.
func fileWidth(n int) float64 { return float64(n - 1) }

// colSpan — столбец на экране: место от начала данных.
type colSpan struct{ col, x, w int }

// gutter — место номеров строк, вместе с линией за ними.
func (t *Tab) gutter() int {
	return max(len(strconv.Itoa(t.top.Row+t.h)), 3) + 3
}

// cols — столбцы, которым хватило места от номеров до края; последний бывает обрезан.
func (t *Tab) cols() []colSpan {
	var out []colSpan
	p, x, room := t.now(), 0, t.w-t.gutter()
	add := func(col int) bool {
		if p.hidCols[col] {
			return true
		}
		if x >= room {
			return false
		}
		w := p.colWide(col)
		if t.press.width > 0 && t.press.col == col {
			w = t.press.width
		}
		out = append(out, colSpan{col, x, min(w, room-x)})
		x += w + 1
		return true
	}
	frozen := t.frozen()
	for c := 1; c <= frozen.Col; c++ {
		add(c)
	}
	for c := max(t.top.Col, frozen.Col+1); c <= MaxCols && add(c); c++ {
	}
	return out
}

// wide — сколько занимают первые n столбцов; больше limit — точно уже неважно.
func (p *page) wide(n, limit int) (w int) {
	for c := 1; c <= n && w <= limit; c++ {
		if !p.hidCols[c] {
			w += p.colWide(c) + 1
		}
	}
	return w
}

// frozen — закреплённые столбцы и строки; заняли бы больше половины экрана — их нет.
func (t *Tab) frozen() Ref {
	p := t.now()
	f := p.freeze
	if p.wide(f.Col, t.w) > (t.w-t.gutter())/2 {
		f.Col = 0
	}
	if f.Row > t.body()/2 {
		f.Row = 0
	}
	return f
}

// body — строк данных на экране.
func (t *Tab) body() int { return max(t.h-headLines, 0) }

// rows — номера строк на экране.
func (t *Tab) rows() []int {
	p, frozen := t.now(), t.frozen()
	var out []int
	for r := 1; r <= frozen.Row; r++ {
		if !p.hidRows[r] {
			out = append(out, r)
		}
	}
	for r := max(t.top.Row, frozen.Row+1); r <= MaxRows && len(out) < t.body(); r++ {
		if !p.hidRows[r] {
			out = append(out, r)
		}
	}
	return out
}

// seen — ячейки на экране.
func (t *Tab) seen() Range {
	cols, rows := t.cols(), t.rows()
	if len(cols) == 0 || len(rows) == 0 {
		return Range{Ref{1, 1}, Ref{30, 100}}
	}
	return Range{Ref{cols[0].col, rows[0]}, Ref{cols[len(cols)-1].col, rows[len(rows)-1]}}
}

// Resize — место листа на экране.
func (t *Tab) Resize(w, h int) {
	if w != t.w || h != t.h {
		t.w, t.h = w, h
		if t.doc != nil {
			t.follow()
		}
	}
}

// follow — сдвинуть страницу, чтобы курсор был виден.
func (t *Tab) follow() {
	if !t.none {
		t.reveal(t.cur)
	}
}

// unpick — ничего не выбрано.
func (t *Tab) unpick() { t.whole, t.mark, t.none = Cells, t.cur, true }

// pick — снова выбрать ячейку: где курсор был, а если там не видно — первую на экране.
func (t *Tab) pick() {
	c := t.now().anchor(t.cur)
	if _, _, _, ok := t.cellPlace(c); !ok {
		c = t.now().anchor(t.seen().A)
	}
	t.moveTo(c, false)
}

func (t *Tab) reveal(c Ref) {
	if t.w == 0 || t.h == 0 {
		return
	}
	p, frozen := t.now(), t.frozen()
	if t.whole != Columns && c.Row > frozen.Row && t.body() > 0 {
		t.top.Row = max(min(t.top.Row, c.Row), frozen.Row+1)
		rows := t.rows()
		if n := len(rows); n > 0 && rows[n-1] < c.Row { // ниже экрана: курсор — в последней строке
			room := t.body()
			for r := 1; r <= frozen.Row; r++ {
				if !p.hidRows[r] {
					room--
				}
			}
			top := c.Row
			for r := c.Row - 1; r > frozen.Row && room > 1; r-- {
				if !p.hidRows[r] {
					top = r
					room--
				}
			}
			t.top.Row = top
		}
	}
	if t.whole != Rows && c.Col > frozen.Col {
		t.top.Col = max(min(t.top.Col, c.Col), frozen.Col+1)
		room, fixed := t.w-t.gutter(), p.wide(frozen.Col, t.w)
		used, top := 0, c.Col // столько влезает левее курсора
		for col := c.Col; col > frozen.Col; col-- {
			if p.hidCols[col] {
				continue
			}
			if used += p.colWide(col) + 1; used-1 > room-fixed && col != c.Col {
				break
			}
			top = col
		}
		t.top.Col = max(t.top.Col, top)
	}
}

// scroll — колесо: страница едет до края листа, курсор на месте.
func (t *Tab) scroll(dc, dr int) {
	frozen := t.frozen()
	at := Ref{max(t.top.Col, frozen.Col+1) + dc, max(t.top.Row, frozen.Row+1) + dr}
	t.top = Ref{min(max(at.Col, frozen.Col+1), MaxCols), min(max(at.Row, frozen.Row+1), MaxRows)}
}
