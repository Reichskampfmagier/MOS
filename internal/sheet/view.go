package sheet

import (
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"mos/internal/theme"
)

// Вид листа: строка с адресом и содержимым ячейки, буквы столбцов между линиями, номера
// строк слева, данные. Линии между ячейками тусклее рамки; линия под строкой —
// подчёркивание: места она не занимает.

// Look — как рисовать.
type Look struct {
	St    theme.Styles
	Now   time.Time
	Focus bool // клавиши идут сюда
	// Joint — стык j тусклой линии столбца с линией рамки (┬ ┼); lit — линию тянут.
	// nil — знаком цвета рамки.
	Joint func(j string, lit bool) string
}

func splitLines(s string) []string { return strings.Split(s, "\n") }

func blanks(n int) string { return strings.Repeat(" ", max(n, 0)) }

// address — что выделено: B7, B2:C5, B, B:D, 3.
func (t *Tab) address() string {
	r := span(t.mark, t.cur)
	pair := func(a, b string) string {
		if a == b {
			return a
		}
		return a + ":" + b
	}
	switch t.whole {
	case Columns:
		return pair(colName(r.A.Col), colName(r.B.Col))
	case Rows:
		return pair(rowName(r.A.Row), rowName(r.B.Row))
	}
	if !t.many() {
		return t.now().anchor(t.cur).String()
	}
	return t.selected().String()
}

// Rules — номера строк, где линии во всю ширину: они входят в рамку.
func (t *Tab) Rules() []int { return []int{1, headLines - 1} }

// Sep — линия между столбцами: X — от начала листа, Strong — цвета рамки (у номеров строк
// и закреплённых столбцов), Lit — её тянут.
type Sep struct {
	X           int
	Strong, Lit bool
}

// Seps — линии между столбцами: стыки с рамкой.
func (t *Tab) Seps() []Sep {
	if !t.Ready() {
		return nil
	}
	var out []Sep
	if x := t.gutter() - 1; x < t.w {
		out = append(out, Sep{X: x, Strong: true})
	}
	frozen := t.frozen()
	for _, c := range t.cols() {
		if x := t.gutter() + c.x + c.w; x < t.w {
			out = append(out, Sep{x, c.col == frozen.Col, t.press.width > 0 && t.press.col == c.col})
		}
	}
	return out
}

// View — лист: h строк по w знаков (Resize).
func (t *Tab) View(l Look) []string {
	st := l.St
	if t.fail != "" {
		s := lipgloss.Place(t.w, t.h, lipgloss.Center, lipgloss.Center, st.Error.Render(ansi.Truncate(theme.GlyphError+" "+t.fail, max(t.w-2, 0), "…")))
		return t.fit(splitLines(s))
	}
	if t.doc == nil {
		return t.fit(nil) // ещё читается
	}
	rule := func(j string) string {
		var list []theme.Patch
		for _, s := range t.Seps() {
			text := ""
			if l.Joint != nil && !s.Strong {
				text = l.Joint(j, s.Lit)
			} else {
				text = lipgloss.NewStyle().Foreground(st.Line).Render(j)
			}
			list = append(list, theme.Patch{X: s.X, W: 1, Text: text})
		}
		return theme.Splice(st.FrameLine(t.w), list...)
	}
	out := []string{t.contentLine(l), rule("┬"), t.lettersLine(l), rule("┼")}
	out = append(t.fit(out)[:min(len(out), t.h)], t.grid(l)...)
	for len(out) < t.h {
		out = append(out, blanks(t.w))
	}
	if t.field != nil && !t.field.name && t.field.page == t.page {
		out = t.fieldOver(l, out)
	}
	if t.win != nil {
		box := t.winBox(st)
		x, y := t.near(t.selected().A, lipgloss.Width(box[0]), len(box))
		out = put(out, box, x, y, t.w)
	}
	return out
}

// fit — ровно h строк по w знаков.
func (t *Tab) fit(rows []string) []string {
	out := make([]string, t.h)
	for i := range out {
		if i < len(rows) {
			out[i] = ansi.Truncate(rows[i], t.w, "")
			out[i] += blanks(t.w - lipgloss.Width(out[i]))
		} else {
			out[i] = blanks(t.w)
		}
	}
	return out
}

// put — box поверх rows ширины w от знака x строки y.
func put(rows, box []string, x, y, w int) []string {
	for i, b := range box {
		if n := min(lipgloss.Width(b), w-x); n > 0 && y+i >= 0 && y+i < len(rows) {
			rows[y+i] = theme.Splice(rows[y+i], theme.Patch{X: x, W: n, Text: ansi.Truncate(b, n, "")})
		}
	}
	return rows
}

// contentLine — адрес и полное содержимое ячейки; здесь же вопрос, ошибка словами и имя
// страницы, пока его набирают.
func (t *Tab) contentLine(l Look) string {
	st := l.St
	head := func(s string) string { return " " + st.Selected.Render(s) + "  " }
	fail := func(s string) string { return "  " + st.Error.Render(theme.GlyphError+" "+s) }
	if f := t.field; f != nil {
		s := ""
		if f.name {
			s = head("page name")
		} else {
			s = head(f.c.String())
		}
		tail := ""
		if f.err != "" {
			tail = fail(f.err)
		} else if a := f.about(); a != "" {
			tail = "  " + st.Dim.Render(a)
		}
		room := max(t.w-lipgloss.Width(s)-lipgloss.Width(tail)-1, 8)
		return s + f.line(st, l.Now, st.Row, room, false) + tail
	}
	chip := ""
	if t.ask != "" {
		chip = st.Chip(theme.Alert, t.ask)
	}
	s := ""
	switch {
	case t.none:
	case t.onPages:
		s = head(theme.Safe(t.page)) + chip
	case t.whole != Cells:
		s = head(map[Whole]string{Columns: "column ", Rows: "row "}[t.whole]+t.address()) + chip
	default:
		p := t.now()
		c := p.anchor(t.cur)
		s = head(t.address()) + st.Row.Render(theme.Safe(t.doc.edit(p, c)))
		if e := t.doc.cell(p, c).Err; e != "" {
			s += fail(e)
		}
	}
	if n := t.note; n != "" {
		s += fail(n)
	} else if t.unsaved != "" {
		s += fail("not saved: " + t.unsaved)
	}
	return ansi.Truncate(s, t.w, "…")
}

// sep — линия между столбцами.
func sep(st theme.Styles, strong bool) lipgloss.Style {
	if strong {
		return lipgloss.NewStyle().Foreground(st.Line)
	}
	return lipgloss.NewStyle().Foreground(st.Shade(st.Line))
}

// lettersLine — буквы столбцов; у столбца курсора — ярче, выделенные — инверсией.
func (t *Tab) lettersLine(l Look) string {
	st := l.St
	var b strings.Builder
	b.WriteString(blanks(t.gutter()-1) + sep(st, true).Render("│"))
	r := span(t.mark, t.cur)
	frozen := t.frozen()
	for _, c := range t.cols() {
		in := c.col >= r.A.Col && c.col <= r.B.Col && t.whole != Rows && !t.onPages && !t.none
		style := st.Header
		switch {
		case in && t.whole == Columns && l.Focus:
			style = st.List.Cursor
		case in && l.Focus:
			style = st.Selected
		}
		name := ansi.Truncate(colName(c.col), c.w, "")
		left := (c.w - len(name)) / 2
		b.WriteString(style.Render(blanks(left) + name + blanks(c.w-left-len(name))))
		if t.gutter()+c.x+c.w < t.w {
			line := sep(st, c.col == frozen.Col)
			if t.press.width > 0 && t.press.col == c.col { // её тянут — ярче
				line = lipgloss.NewStyle().Foreground(st.Gray[2])
			}
			b.WriteString(line.Render("│"))
		}
	}
	return b.String()
}

// ink — вид куска строки листа.
type ink struct {
	kind   byte // n — номер, | — линия, иначе ячейка
	strong bool // линия рамки, а не тусклая
	on     byte // s — строка выделена, c — под курсором, m — в выделенном
	err    bool
	bold   bool
	under  byte // линия снизу: l — тусклая, f — под закреплённой строкой
}

// inks — готовые цвета: вид собирается один раз на кадр, а не для каждой ячейки.
type inks struct {
	st   theme.Styles
	list map[ink][2]string // что включить и что выключить
}

func (k *inks) of(i ink) [2]string {
	if s, ok := k.list[i]; ok {
		return s
	}
	st := k.st
	var s lipgloss.Style
	switch i.kind {
	case 'n':
		switch s = st.Header; i.on {
		case 'c':
			s = st.List.Cursor
		case 's':
			s = st.Selected
		}
	case '|':
		s = sep(st, i.strong)
	default:
		if s = st.Row; i.err {
			s = st.Error
		}
		if i.on == 'c' {
			s = st.List.Cursor
		}
		s = s.Bold(i.bold)
	}
	if i.on == 'm' {
		s = s.Background(st.MarkBg[theme.Inactive])
	}
	if i.under != 0 {
		c := st.Shade(st.Line)
		if i.under == 'f' {
			c = st.Line
		}
		s = s.Underline(true).UnderlineColor(c)
	}
	on, off, _ := strings.Cut(s.Render("x"), "x")
	k.list[i] = [2]string{on, off}
	return k.list[i]
}

// inkLine — строка из кусков; соседние одного вида — одним куском.
type inkLine struct {
	inks *inks
	b    strings.Builder
	cur  ink
	open bool
}

func (l *inkLine) add(i ink, s string) {
	if !l.open || i != l.cur {
		l.end()
		l.b.WriteString(l.inks.of(i)[0])
		l.cur, l.open = i, true
	}
	l.b.WriteString(s)
}

func (l *inkLine) end() string {
	if l.open {
		l.b.WriteString(l.inks.of(l.cur)[1])
		l.open = false
	}
	return l.b.String()
}

// grid — строки данных на экране.
func (t *Tab) grid(l Look) []string {
	st, p, w := l.St, t.now(), t.gutter()
	rows, cols, frozen := t.rows(), t.cols(), t.frozen()
	sel, picked := t.marks()
	corners, cursor := span(t.mark, t.cur), p.anchor(t.cur)
	atCell := l.Focus && t.whole == Cells && !t.onPages && !t.none && t.field == nil
	inks := &inks{st, map[ink][2]string{}}
	width := w // сколько знаков в строке
	if n := len(cols); n > 0 {
		if width += cols[n-1].x + cols[n-1].w; width < t.w {
			width++
		}
	}
	tail := blanks(t.w - width)
	var empty string // пробелы пустых ячеек
	for _, c := range cols {
		if c.w > len(empty) {
			empty = blanks(c.w)
		}
	}
	out := make([]string, len(rows))
	for i, r := range rows {
		line := inkLine{inks: inks}
		line.b.Grow(t.w * 3)
		var under byte
		if i < len(rows)-1 || len(rows) < t.body() { // под последней линию рисует рамка
			if under = 'l'; r == frozen.Row {
				under = 'f'
			}
		}
		num := ink{kind: 'n', under: under}
		if r >= corners.A.Row && r <= corners.B.Row && t.whole != Columns && !t.onPages && !t.none && l.Focus {
			if num.on = 's'; t.whole == Rows {
				num.on = 'c'
			}
		}
		n := rowName(r)
		line.add(num, blanks(w-2-len(n))+n+" ")
		line.add(ink{kind: '|', strong: true, under: under}, "│")
		for k := 0; k < len(cols); {
			c := Ref{cols[k].col, r}
			m, merged := p.merged(c)
			wide, next := cols[k].w, k+1
			for merged && next < len(cols) && m.has(Ref{cols[next].col, r}) {
				wide += 1 + cols[next].w
				next++
			}
			end := cols[next-1]
			at, text := c, true
			if merged { // текст — в первой видимой строке объединённой
				at = m.A
				text = r == m.A.Row || i == 0 || rows[i-1] < m.A.Row
			}
			low := under
			if merged && r < m.B.Row {
				low = 0
			}
			look := ink{under: low}
			in := sel.has(c) || picked.has(c)
			if atCell && at == cursor {
				look.on = 'c'
			} else if in {
				look.on = 'm'
			}
			s := ""
			if text && p.used[at] {
				cell := t.doc.cell(p, at)
				look.err, look.bold = cell.Err != "", cell.Bold
				s = fitCell(cell, wide)
			} else if wide <= len(empty) {
				s = empty[:wide]
			} else {
				s = blanks(wide)
			}
			line.add(look, s)
			if w+end.x+end.w < t.w {
				edge := ink{kind: '|', strong: end.col == frozen.Col, under: low}
				right := Ref{end.col + 1, r}
				if sel.has(c) && sel.has(right) || picked.has(c) && picked.has(right) {
					edge.on = 'm'
				}
				line.add(edge, "│")
			}
			k = next
		}
		if out[i] = line.end() + tail; width > t.w { // окно уже номеров строк
			out[i] = ansi.Truncate(out[i], t.w, "")
		}
	}
	return out
}

// marks — выделенное и ячейки, которые выбирают для формулы.
func (t *Tab) marks() (sel, picked Range) {
	none := Range{Ref{0, 0}, Ref{-1, -1}}
	sel, picked = none, none
	if f := t.field; f != nil {
		if f.run != (Range{}) && f.page == t.page {
			sel = f.run
		}
		if f.pick != nil && f.pick.page == t.page {
			picked = t.now().grow(span(f.pick.a, f.pick.b))
		}
		return sel, picked
	}
	if t.many() && !t.onPages {
		sel = t.selected()
	}
	return sel, picked
}

// fitCell — содержимое ячейки шириной w, с полями по знаку. Число, которое не влезло, —
// решётками: обрезанное читалось бы другим числом.
func fitCell(c Cell, w int) string {
	room := w - 2
	if room < 1 {
		return blanks(w)
	}
	s := theme.Safe(strings.NewReplacer("\r\n", " ", "\n", " ", "\t", " ").Replace(c.Text))
	if n := ansi.StringWidth(s); n > room {
		if c.Number {
			s = strings.Repeat("#", room)
		} else {
			s = ansi.Truncate(s, room, "…")
		}
	}
	gap := room - ansi.StringWidth(s)
	left := 0
	switch {
	case c.Align == "center":
		left = gap / 2
	case c.Align == "right" || c.Align == "" && c.Number:
		left = gap
	}
	return " " + blanks(left) + s + blanks(gap-left) + " "
}

// cellPlace — где ячейка c на экране; ok — false: её не видно.
func (t *Tab) cellPlace(c Ref) (x, y, w int, ok bool) {
	m, _ := t.now().merged(c)
	for i, r := range t.rows() {
		if r != c.Row {
			continue
		}
		for _, s := range t.cols() {
			if s.col == c.Col {
				x, y, w, ok = t.gutter()+s.x, headLines+i, s.w, true
			} else if ok && s.col <= m.B.Col {
				w += s.w + 1
			}
		}
	}
	return x, y, w, ok
}

// fieldMin — поле ввода не уже: в узкой ячейке набранного не видно.
const fieldMin = 24

// fieldOver — поле поверх ячейки, под ним — подсказки функций.
func (t *Tab) fieldOver(l Look, rows []string) []string {
	f, st := t.field, l.St
	x, y, w, ok := t.cellPlace(f.c)
	if !ok {
		return rows
	}
	w = min(max(w, fieldMin, ansi.StringWidth(string(f.text))+3), t.w-t.gutter())
	x = max(min(x, t.w-w), t.gutter())
	bg := lipgloss.NewStyle().Background(st.MarkBg[theme.Inactive])
	rows = put(rows, []string{bg.Render(" ") + f.line(st, l.Now, bg.Foreground(st.Gray[3]), w-1, true)}, x, y, t.w)
	list := f.hints()
	if len(list) == 0 {
		return rows
	}
	inner := 0
	for _, h := range list {
		inner = max(inner, len(h.name)+len(h.args)+6)
	}
	var lines []string
	for i, h := range list {
		name, args, mark := st.Row, st.Dim, " "
		if i == min(f.hint, len(list)-1) {
			name, args, mark = st.Selected, st.Row, st.Cursor.Render(theme.GlyphCursor)
		}
		line := " " + mark + " " + name.Render(h.name) + args.Render("("+h.args+")")
		if i == min(f.hint, len(list)-1) {
			line = st.RowOn(theme.Inactive, line, inner)
		}
		lines = append(lines, line)
	}
	box := splitLines(st.Panel(inner+2, st.FrameLine(inner), lines, st.FrameLine(inner)))
	bx, by := x, y+1
	if by+len(box) > t.h && y-len(box) >= headLines {
		by = y - len(box)
	}
	return put(rows, box, max(min(bx, t.w-inner-2), 0), by, t.w)
}

// line — набранное с кареткой шириной w; длинное сдвигается так, чтобы каретка была
// видна. fill — фон до конца.
func (f *field) line(st theme.Styles, now time.Time, style lipgloss.Style, w int, fill bool) string {
	room := max(w-2, 1)
	before, after := theme.Safe(string(f.text[:f.pos])), theme.Safe(string(f.text[f.pos:]))
	keep := min(ansi.StringWidth(after), room/2)
	if n := ansi.StringWidth(before); n > room-keep {
		before = ansi.TruncateLeft(before, n-(room-keep)+1, "…")
	}
	after = ansi.Truncate(after, max(room-ansi.StringWidth(before), 0), "…")
	s := style.Render(before) + style.Foreground(st.Blink(now, f.picked)).Render(theme.GlyphCaret) + style.Render(after)
	if fill {
		s += style.Render(blanks(w - lipgloss.Width(s)))
	}
	return s
}

// near — место окошка w×h у ячейки c: под ней, а не влезает — рядом.
func (t *Tab) near(c Ref, w, h int) (x, y int) {
	if t.whole == Columns {
		c.Row = 0
	} else if cols := t.cols(); t.whole == Rows && len(cols) > 0 {
		c.Col = cols[0].col
	}
	x, y = t.gutter(), headLines
	if cx, cy, cw, ok := t.cellPlace(t.now().anchor(c)); ok {
		if x, y = cx, cy+1; y+h > t.h { // сбоку: сама ячейка остаётся видна
			x, y = cx+cw+1, max(t.h-h, 0)
			if x+w > t.w {
				x = max(cx-w-1, 0)
			}
		}
	} else if t.whole == Columns {
		for _, s := range t.cols() {
			if s.col == c.Col {
				if x += s.x + s.w + 1; x+w > t.w {
					x = max(t.gutter()+s.x-w-1, 0)
				}
			}
		}
	}
	return max(min(x, t.w-w), 0), max(min(y, t.h-h), 0)
}

// ClashSel — выбранный ответ на вопрос о чужой правке: 0 — взять, 1 — оставить своё.
func (t *Tab) ClashSel() int { return t.clashSel }

// Pages — страницы для верхней линии: имена, какая открыта и стоит ли на ней курсор.
func (t *Tab) Pages() (names []string, cur int, on bool) {
	if t.doc == nil {
		return nil, 0, false
	}
	names = t.doc.Pages()
	for i, n := range names {
		if n == t.page {
			cur = i
		}
	}
	return names, cur, t.onPages
}

// Status — подписи нижней линии.
func (t *Tab) Status(l Look) (out []string) {
	if t.doc == nil {
		return nil
	}
	if t.doc.heavy {
		out = append(out, l.St.Row.Render("large file: read only"))
	}
	if s := t.doc.lost.String(); s != "" {
		out = append(out, l.St.Row.Render(s))
	}
	if t.slow(l.Now) {
		st := l.St.Pulse(l.Now)
		out = append(out, lipgloss.NewStyle().Foreground(st.Color(theme.Progress)).Render(theme.Glyph(theme.Progress)+" counting"))
	}
	return out
}
