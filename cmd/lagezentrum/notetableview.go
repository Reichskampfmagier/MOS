package main

import (
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"mos/internal/theme"
)

// Вид таблицы в заметке (notetable.go): рамка цветом рамок, столбцы и строки — теми же
// линиями, что у базы данных (tableview.go):
//
//	┌─────────┬───────┐   строка не из файла
//	│ дата    │  вода │   заголовок
//	├─────────┼───────┤   на месте чёрточек
//	│ 23 ноя  │  5 °C │   записи; линия под каждой, кроме последней, — подчёркивание
//	└─────────┴───────┘   строка не из файла
//
// Места в сетке Neovim помечены (notetable.lua): sp первой клетки — noteMark, а в самих
// клетках записано, какая это таблица и какая строка.

// noteMark — sp клеток строки таблицы.
const noteMark = headMark + 0x50

// NoteColMin — столбец сжимается, пока он шире этого; дальше таблица листается вбок.
const NoteColMin = 10

// NoteColEmpty — ширина столбца, где ещё нет ни одного значения.
const NoteColEmpty = 8

// Строки рамки: сверху и снизу. Остальные — номера строк таблицы.
const (
	noteTop    = -1
	noteBottom = -2
)

// noteRow — строка таблицы в строке r сетки: чья и какая.
func (s *screen) noteRow(r int) (id, row int, ok bool) {
	if r < 0 || r >= len(s.cells) || len(s.cells[r]) == 0 || s.attrs[s.cells[r][0].hl].sp != noteMark {
		return 0, 0, false
	}
	var b strings.Builder
	for _, c := range s.cells[r] {
		if s.attrs[c.hl].sp != noteMark {
			break
		}
		b.WriteString(c.text)
	}
	left, right, _ := strings.Cut(b.String(), ":")
	id, err := strconv.Atoi(left)
	switch right {
	case "t":
		return id, noteTop, err == nil
	case "b":
		return id, noteBottom, err == nil
	}
	row, bad := strconv.Atoi(right)
	return id, row, err == nil && bad == nil
}

// ——— Текст ячейки ———

// notePart — кусок ячейки одного вида.
type notePart struct {
	text                            string
	bold, italic, strike, code, hot bool   // hot — маркер ==…==
	link                            string // куда ведёт ссылка
}

// noteParts — ячейка без знаков разметки: **…**, *…*, _…_, ~~…~~, ==…==, `…`, [[…]].
func noteParts(s string) []notePart { return noteInline(s, notePart{}) }

var noteSigns = []string{"***", "___", "**", "__", "~~", "==", "*", "_"}

func noteInline(s string, look notePart) []notePart {
	var out []notePart
	var plain strings.Builder
	put := func(p notePart) {
		if p.text != "" {
			out = append(out, p)
		}
	}
	flush := func() {
		p := look
		p.text = plain.String()
		plain.Reset()
		put(p)
	}
next:
	for i := 0; i < len(s); {
		switch {
		case s[i] == '\\' && i+1 < len(s) && strings.IndexByte("\\`*_{}[]()#+-.!~=|<>", s[i+1]) >= 0:
			plain.WriteByte(s[i+1])
			i += 2
			continue
		case s[i] == '`':
			n := len(s[i:]) - len(strings.TrimLeft(s[i:], "`"))
			for j := i + n; j < len(s); {
				k := strings.IndexByte(s[j:], '`')
				if k < 0 {
					break
				}
				j += k
				m := len(s[j:]) - len(strings.TrimLeft(s[j:], "`"))
				if m == n {
					flush()
					p := look
					p.text, p.code = strings.TrimSpace(s[i+n:j]), true
					put(p)
					i = j + n
					continue next
				}
				j += m
			}
			plain.WriteString(s[i : i+n])
			i += n
			continue
		case strings.HasPrefix(s[i:], "[["):
			if at := wikiRe.FindStringIndex(s[i:]); at != nil && at[0] == 0 {
				if target, text := noteLinkText(s[i+2 : i+at[1]-2]); target != "" {
					flush()
					p := look
					p.text, p.link = text, target
					put(p)
					i += at[1]
					continue
				}
			}
		}
		for _, sign := range noteSigns {
			if !strings.HasPrefix(s[i:], sign) {
				continue
			}
			end := noteClose(s, i, sign)
			if end < 0 {
				break
			}
			flush()
			in := look
			switch sign {
			case "***", "___":
				in.bold, in.italic = true, true
			case "**", "__":
				in.bold = true
			case "*", "_":
				in.italic = true
			case "~~":
				in.strike = true
			case "==":
				in.hot = true
			}
			out = append(out, noteInline(s[i+len(sign):end], in)...)
			i = end + len(sign)
			continue next
		}
		plain.WriteByte(s[i])
		i++
	}
	flush()
	return out
}

// noteClose — где закрывается знак sign, открытый в s[at:]; -1 — это не разметка.
func noteClose(s string, at int, sign string) int {
	from := at + len(sign)
	word := func(i int) bool { // буква или цифра: «_» внутри слова — просто знак
		return i >= 0 && i < len(s) && (s[i] >= 0x80 || s[i] >= '0' && s[i] <= '9' || s[i]|0x20 >= 'a' && s[i]|0x20 <= 'z')
	}
	if from >= len(s) || s[from] == ' ' || sign[0] == '_' && word(at-1) {
		return -1
	}
	for j := from; j < len(s); j++ {
		if s[j] == '\\' {
			j++
			continue
		}
		if j == from || !strings.HasPrefix(s[j:], sign) || s[j-1] == ' ' || sign[0] == '_' && word(j+len(sign)) {
			continue
		}
		if len(sign) == 1 && (s[j-1] == sign[0] || j+1 < len(s) && s[j+1] == sign[0]) { // это «**»
			continue
		}
		return j
	}
	return -1
}

// noteLinkText — куда ведёт «имя|подпись» и что видно; как в format.lua.
func noteLinkText(body string) (target, text string) {
	target, text, named := strings.Cut(body, "|")
	target = strings.TrimSpace(strings.TrimSuffix(target, `\`))
	if named && text != "" {
		return target, text
	}
	file, head, cut := strings.Cut(target, "#")
	if i := strings.LastIndexByte(file, '/'); i >= 0 && i+1 < len(target) {
		file = file[i+1:]
	}
	if cut {
		file += "#" + head
	}
	return target, file
}

func notePartsWidth(parts []notePart) (w int) {
	for _, p := range parts {
		w += ansi.StringWidth(safeName(p.text))
	}
	return w
}

// ——— Столбцы ———

// widths — ширины столбцов с полями в месте room (без наружной рамки): не влезают —
// самые широкие сжимаются.
func (t *noteTable) widths(room int) []int {
	out := make([]int, t.cols)
	sum := t.cols - 1
	for i := range out {
		out[i] = t.wide[i] + 2
		if i == t.typed.col {
			out[i] = max(out[i], t.typed.w)
		}
		sum += out[i]
	}
	for sum > room {
		most, next := 0, 0 // самая большая ширина и следующая за ней
		for _, w := range out {
			if w > most {
				most, next = w, most
			} else if w < most {
				next = max(next, w)
			}
		}
		if most <= NoteColMin {
			break
		}
		n := 0
		for _, w := range out {
			n += btoi(w == most)
		}
		cut := max(min(most-max(next, NoteColMin), (sum-room)/n), 1)
		for i := range out {
			if out[i] == most && sum > room {
				out[i] -= cut
				sum -= cut
			}
		}
	}
	return out
}

// spans — видимые столбцы в ширине w вместе с рамкой: x — от её левого края; all —
// видны все.
func (t *noteTable) spans(w int) (out []tableSpan, all bool) {
	wide := t.widths(w - 2)
	x := 1
	for c := min(t.first, t.cols-1); c < t.cols; c++ {
		if x >= w-1 {
			return out, false
		}
		out = append(out, tableSpan{c, x, min(wide[c], w-1-x)})
		if x+wide[c] > w-1 {
			return out, false
		}
		x += wide[c] + 1
	}
	// Долистали до конца, и место осталось — оно сжатым столбцам, с последнего.
	for i, free := len(out)-1, w-x; i >= 0 && free > 0; i-- {
		n := min(free, max(t.wide[out[i].col]+2-out[i].w, 0))
		out[i].w += n
		free -= n
		for k := i + 1; k < len(out); k++ {
			out[k].x += n
		}
	}
	return out, t.first == 0
}

// fit — столбец col виден целиком, а справа нет пустого места, пока слева что-то
// спрятано.
func (t *noteTable) fit(col, w int) {
	wide := t.widths(w - 2)
	need := func(from, to int) int { // столбцы [from, to] с линиями между ними
		n := to - from
		for c := from; c <= to; c++ {
			n += wide[c]
		}
		return n
	}
	t.first = max(min(t.first, col), 0)
	for t.first < col && need(t.first, col) > w-2 {
		t.first++
	}
	for t.first > 0 && need(t.first-1, t.cols-1) <= w-2 {
		t.first--
	}
}

// noteTyped — что набирают: столбец и сколько нужно полю. Столбец растёт вместе с ним.
type noteTyped struct{ col, w int }

func fieldW(f *cellField) int { return ansi.StringWidth(safeName(string(f.text))) + 3 }

// syncNotes — таблица листается вбок за курсором.
func (m model) syncNotes() {
	for _, t := range m.notes.all {
		t.typed = noteTyped{}
	}
	if t := m.noteOn(); t != nil && !m.layout().small {
		if f := m.notes.field; f != nil {
			t.typed = noteTyped{m.notes.col, fieldW(f)}
		}
		t.fit(m.notes.col, m.layout().textW)
	}
}

// ——— Рисование ———

// drawNotes — таблицы файла на своих местах среди строк rows колонки l.
func (m model) drawNotes(st theme.Styles, l layout, rows []string) {
	if m.notes == nil {
		return
	}
	s := m.scr.part(l)
	for r := range rows {
		id, row, ok := s.noteRow(r)
		if !ok {
			continue
		}
		rows[r] = spaces(l.textW)
		if t := m.notes.all[id]; t != nil && row < len(t.raw) {
			rows[r] = pad(m.noteRowText(st, t, row, l.textW), l.textW)
		}
	}
}

// noteRowText — строка row таблицы в колонке шириной w.
func (m model) noteRowText(st theme.Styles, t *noteTable, row, w int) string {
	n := m.notes
	spans, all := t.spans(w)
	last := spans[len(spans)-1]
	end := last.x + last.w // правая линия рамки
	here := n.id == t.id && !n.off && m.focus == focusEditor && m.noteOn() == t
	lit := func(a, b int) bool { return here && n.press.pull && (a == n.col || b == n.col) }

	if j, ok := map[int]string{noteTop: "┌┬┐", 1: "├┼┤", noteBottom: "└┴┘"}[row]; ok {
		part := []rune(j)
		var b strings.Builder
		b.WriteString(joint(st, string(part[0])))
		for i, sp := range spans {
			if i > 0 {
				b.WriteString(m.tableJoint(st, string(part[1]), lit(spans[i-1].col, sp.col)))
			}
			b.WriteString(st.FrameLine(sp.w))
		}
		return b.String() + joint(st, string(part[2]))
	}

	head := row == 0
	cursor := here && row == n.row
	under := !head && row < len(t.raw)-1
	lined := func(s lipgloss.Style) lipgloss.Style {
		if under {
			s = s.Underline(true).UnderlineColor(st.Shade(st.Line))
		}
		return s
	}
	marked := func(col int) bool { return cursor && n.run.has(col) }
	picked := n.sel[t.id] // выделена вместе с текстом вокруг
	back := func(s lipgloss.Style, on, mark bool) lipgloss.Style {
		switch {
		case mark:
			return s.Background(st.MarkBg[theme.Inactive])
		case picked:
			return s.Background(selBg(st))
		case on && !head:
			return s.Background(st.Tint[theme.Inactive])
		}
		return s
	}
	var b strings.Builder
	b.WriteString(joint(st, "│"))
	for i, sp := range spans {
		if i > 0 {
			sep := tableSep(st, lit(spans[i-1].col, sp.col))
			b.WriteString(lined(back(sep, cursor, marked(sp.col) && marked(spans[i-1].col))).Render("│"))
		}
		style := st.Row
		if head {
			style = st.Header
			if here && sp.col == n.col {
				style = st.Selected
			}
		}
		style = back(style, cursor, marked(sp.col))
		if cursor && sp.col == n.col {
			style = st.List.Cursor
			if n.press.pull {
				style = st.Selected.Background(st.MarkBg[theme.Inactive])
			}
		}
		b.WriteString(m.noteCell(st, t, row, sp, lined(style)))
	}
	out := b.String() + joint(st, "│")
	if !all && head { // за краем есть ещё столбцы
		edge := func(sign string) string { return st.Dim.Render(sign) }
		if t.first > 0 {
			out = edge("‹") + ansi.TruncateLeft(out, 1, "")
		}
		if last.col < t.cols-1 || last.w < t.widths(w - 2)[last.col] {
			out = ansi.Truncate(out, end, "") + edge("›")
		}
	}
	if !cursor {
		return out
	}
	if n.field != nil {
		x, fw := t.fieldPlace(n, w)
		return overlay([]string{pad(out, w)}, []string{n.field.line(st, m.now, fw)}, x, 0, w)[0]
	}
	if n.ask != "" {
		chip := " " + st.Chip(theme.Alert, n.ask) + " "
		x := 1
		for _, sp := range spans {
			if sp.col == n.col {
				x = sp.x
			}
		}
		return overlay([]string{pad(out, w)}, []string{chip}, max(min(x, w-lipgloss.Width(chip)), 0), 0, w)[0]
	}
	return out
}

// fieldPlace — где поле ввода в строке шириной w: во всю ячейку, а набранное не влезло —
// поверх соседних.
func (t *noteTable) fieldPlace(n *noteTables, w int) (x, fw int) {
	spans, _ := t.spans(w)
	for _, sp := range spans {
		if sp.col == n.col {
			fw = min(max(sp.w, fieldW(n.field)), w)
			return max(min(sp.x, w-fw), 0), fw
		}
	}
	return 0, min(CellW, w)
}

// noteCell — ячейка с полями по знаку; не влезло — «…».
func (m model) noteCell(st theme.Styles, t *noteTable, row int, at tableSpan, style lipgloss.Style) string {
	room := max(at.w-2, 0)
	parts := t.parts[row][at.col]
	full := notePartsWidth(parts)
	left := 0
	switch {
	case full >= room:
	case t.just[at.col] == noteRight:
		left = room - full
	case t.just[at.col] == noteCenter:
		left = (room - full) / 2
	}
	var b strings.Builder
	b.WriteString(style.Render(spaces(1 + left)))
	used := left
	inked := func(s lipgloss.Style) bool { return s.GetBackground() == st.List.Cursor.GetBackground() }(style)
	for _, p := range parts {
		text := safeName(p.text)
		if full > room { // место под «…» — у того, на ком кончилось
			text = ansi.Truncate(text, max(room-1-used, 0), "")
		}
		if text == "" {
			continue
		}
		s := style.Bold(style.GetBold() || p.bold).Italic(p.italic).Strikethrough(p.strike)
		if p.link != "" {
			s = s.Underline(true).UnderlineColor(s.GetForeground())
			if !inked && m.noteMissing(t, p.link) {
				s = s.Foreground(st.Gray[1]).UnderlineColor(st.Gray[1])
			}
		}
		if !inked && p.code {
			s = s.Background(st.ButtonBg[theme.Inactive])
		}
		if !inked && p.hot {
			s = s.Background(st.ButtonBgOn[theme.Inactive])
		}
		b.WriteString(s.Render(text))
		used += ansi.StringWidth(text)
	}
	if full > room && room > 0 {
		b.WriteString(style.Render("…"))
		used++
	}
	b.WriteString(style.Render(spaces(max(room-used, 0) + 1)))
	return ansi.Truncate(b.String(), at.w, "")
}

// noteMissing — ссылка ведёт в никуда.
func (m model) noteMissing(t *noteTable, target string) bool {
	name, _ := cutLink(target)
	return name != "" && m.files != nil && m.files.find(name, t.path) == ""
}

// ——— Мышь ———

// noteSpot — ячейка таблицы под мышью: рамка и чёрточки — ближняя строка, правее и
// левее таблицы — крайний столбец.
func (m model) noteSpot(ms tea.Mouse) (t *noteTable, row, col int, ok bool) {
	l, r, x, ok := m.gridAt(ms.X, ms.Y)
	if !ok || m.scr == nil || m.notes == nil {
		return nil, 0, 0, false
	}
	id, row, ok := m.scr.part(l).noteRow(r)
	t = m.notes.all[id]
	if !ok || t == nil {
		return nil, 0, 0, false
	}
	switch {
	case row == noteTop, row == 1:
		row = 0
	case row == noteBottom || row >= len(t.raw):
		row = t.step(len(t.raw), 0)
	}
	return t, row, t.columnAt(x, l.textW), true
}

// columnAt — столбец у клетки x строки шириной w.
func (t *noteTable) columnAt(x, w int) int {
	spans, _ := t.spans(w)
	for _, sp := range spans {
		if x <= sp.x+sp.w {
			return sp.col
		}
	}
	return spans[len(spans)-1].col
}
