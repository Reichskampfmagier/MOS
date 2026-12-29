package main

import (
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"mos/internal/theme"
)

// Вид бокового меню таблицы (side.go).

// sideBar — граница между таблицей и меню; пока её тянут — ярче.
func (m model) sideBar(st theme.Styles) string {
	if m.dragSide {
		return ansi.Style{}.ForegroundColor(st.Gray[2]).Styled("│")
	}
	return joint(st, "│")
}

// sideRows — меню: l.h строк по l.sideW знаков.
func (m model) sideRows(st theme.Styles, l layout) []string {
	if m.graphOn() {
		return m.graphSideRows(st, l) // graphside.go
	}
	if m.panelOn() {
		return m.panelRows(st, l) // notepanel.go
	}
	t := m.shownTable()
	if t == nil {
		return fitRows(nil, l.sideW, l.h)
	}
	if t.side.row {
		return m.cardRows(st, t, l) // siderow.go
	}
	_, gap, ok := m.sidePlace(t)
	if !ok {
		gap = -1
	}
	return m.sideList(st, l, &t.side, t.sideRows(m.write()), gap)
}

// sideList — строки rows меню side; gap — между какими ляжет столбец, который тянут.
func (m model) sideList(st theme.Styles, l layout, side *sideState, rows []sideRow, gap int) []string {
	cur := -1 // без фокуса курсора нет
	if m.focus == focusSide && side.input == nil {
		cur = side.index(rows)
	}
	var out []string
	for i := side.top; i < len(rows) && len(out) < l.h; i++ {
		line := m.sideLine(st, side, rows[i], l.sideW, i == cur)
		if gap == i+1 && !m.graphics() {
			line = underlined(line) // куда ляжет столбец — без картинок (treemarks.go)
		}
		out = append(out, line)
	}
	return fitRows(out, l.sideW, l.h)
}

// sideLine — строка меню шириной w: курсор, треугольник, ● или ○, имя, справа —
// значение.
func (m model) sideLine(st theme.Styles, side *sideState, r sideRow, w int, cursor bool) string {
	if r.kind == rowLine {
		return pad(strings.Repeat(" ", r.pad)+joint(st, strings.Repeat("─", max(w-r.pad-1, 0))), w)
	}
	s := st.List.File
	switch {
	case r.kind == rowSection:
		s = st.Header
	case r.dim:
		s = st.Dim
	case r.kind != rowColumn && r.kind != rowView && r.kind != rowSource:
		s = st.Row
	}
	in := side.input
	here := in != nil && in.at == r.key
	if here && in.prefix != "" { // введённая часть — вместо прежнего
		r.text, r.value, r.parts = in.prefix, "", [3]string{}
		s = st.Row
	}
	if in != nil && r.kind == rowItem && r.item == in.sel {
		cursor = true
	}
	mark := " "
	if cursor {
		s, mark = m.cursorStyle(st), theme.GlyphCursor
	}
	if here && !in.typing && r.kind != rowAsk && len(in.list) > 0 { // из неё раскрыт список: инверсия, › — в списке
		s, mark, cursor = lipgloss.NewStyle().Foreground(st.Bg).Background(st.Inverse), " ", true
	}
	b := s.Render(mark + strings.Repeat(" ", r.pad-1))
	used := r.pad
	if r.fold {
		k := markFolded
		if r.open {
			k = markUnfolded
		}
		b += m.markCells(k, s)
		used += 2
	}
	if r.dots {
		b += s.Foreground(st.Color(r.dot)).Render(theme.Glyph(r.dot) + " ")
		used += 2
	}
	if r.kind == rowAsk {
		chip := st.Chip(theme.Alert, r.text)
		if in != nil && in.list[0].letter == "" { // не вопрос, а чему выбирают вид
			chip = " " + st.List.File.Render(safeName(r.text))
		}
		return pad(b[:0]+strings.Repeat(" ", max(r.pad-1, 0))+chip, w)
	}
	if here && in.typing { // поле — на месте имени или значения
		if in.prefix != "" {
			p := ansi.Truncate(safeName(r.text), max(w-used-SideFieldMin, 1), "…") + "  "
			b += s.Render(p)
			used += ansi.StringWidth(p)
		}
		used--
		b = ansi.Truncate(b, used, "")
		return pad(b+in.field.line(st, m.now, max(w-used-1, 1)), w)
	}
	right, rw := "", 0
	switch {
	case cursor && side.ask:
		right = st.Chip(theme.Alert, "delete?")
		rw = lipgloss.Width(right)
	case r.value != "":
		v := ansi.Truncate(safeName(r.value), max(w-used-ansi.StringWidth(r.text)-2, 6), "…")
		vs := st.Dim
		if r.kind != rowSection {
			vs = st.Row
		}
		if cursor {
			vs = s
		}
		right, rw = vs.Render(v), ansi.StringWidth(v)
	}
	room := max(w-used-rw-1-btoi(rw > 0), 0)
	if r.kind == rowRule && r.parts[0] != "" {
		return pad(b+ruleLine(st, s, r, room, cursor)+s.Render(strings.Repeat(" ", btoi(rw > 0)))+right+s.Render(" "), w)
	}
	name := safeName(r.text)
	if n := ansi.StringWidth(name); r.kind == rowSource && n > room { // у пути важнее конец
		name = ansi.TruncateLeft(name, n-room+1, "…")
	}
	name = ansi.Truncate(name, room, "…")
	b += s.Render(name + strings.Repeat(" ", max(w-used-rw-1-ansi.StringWidth(name), 0)))
	return pad(b+right+s.Render(" "), w)
}

// ruleLine — условие шириной w; сравнение — тусклее поля и значения.
func ruleLine(st theme.Styles, s lipgloss.Style, r sideRow, w int, cursor bool) string {
	op := s
	if !cursor {
		op = st.Dim
	}
	line := s.Render(safeName(r.parts[0])+" ") + op.Render(r.parts[1])
	if v := safeName(r.parts[2]); v != "" {
		line += s.Render(" " + v)
	}
	line = ansi.Truncate(line, w, "…")
	return line + s.Render(strings.Repeat(" ", max(w-lipgloss.Width(line), 0)))
}

// SideFieldMin — столько места остаётся полю за уже введённой частью условия.
const SideFieldMin = 12
