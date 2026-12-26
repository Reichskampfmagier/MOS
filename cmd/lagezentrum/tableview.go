package main

import (
	"fmt"
	"path/filepath"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"magicos/internal/database"
	"magicos/internal/theme"
)

// Вид таблицы: строка запроса (viewtabs.go), заголовок, линия, строки, под ними
// «+ add». Между столбцами и строками — линии
// тусклее рамки. Линия под строкой — подчёркивание: места она не занимает.
// Под иконкой её нет: картинка kitty занимает там и цвет линии. Имя файла ярче остального, имя записи —
// нет. Ячейка под курсором — чёрным по белому.

// nameIconW — место иконки перед именем, NameIconMin — уже столбец — её нет.
const (
	nameIconW   = 3
	NameIconMin = 8
)

// nameTitle — заголовок столбца с именем.
const nameTitle = "name"

// fieldTitle — заголовок столбца: сведения о файле — своим словом.
func fieldTitle(name string) string {
	return safeName(strings.TrimPrefix(name, database.FilePrefix))
}

// checkGlyph — галочка: ● или ○.
func checkGlyph(v string) string { return theme.Glyph(onOff(v == "true")) }

// cell — текст ячейки; odd — значение не подходит виду столбца или не понято:
// оно тусклое.
func (t *table) cell(r database.Row, col int) (text string, odd bool) {
	if col == 0 {
		return safeName(r.Name), false
	}
	name, kind := t.fields[col-1].Name, t.kinds[col-1]
	v := r.Values[name]
	switch {
	case r.Locked[name]:
		return "…", true
	case kind == database.Check:
		switch {
		case v.Empty() || v[0] == "false":
			return checkGlyph("false"), true
		case v[0] == "true":
			return checkGlyph("true"), false
		}
	case v.Empty():
		return "", false
	case kind == database.Date && kind.Fits(v):
		s, _ := dateText(v[0])
		return s, false
	}
	return safeName(v.String()), !kind.Fits(v)
}

// tableRows — таблица: l.h строк по l.editW знаков.
func (m model) tableRows(st theme.Styles, l layout) []string {
	t, w := m.shownTable(), l.editW
	center := func(s string) []string {
		return fitRows(strings.Split(lipgloss.Place(w, l.h, lipgloss.Center, lipgloss.Center, s), "\n"), w, l.h)
	}
	switch {
	case t == nil || !t.ready:
		return fitRows(nil, w, l.h) // ещё читается
	case t.err != "":
		return center(st.Error.Render(ansi.Truncate(theme.GlyphError+" "+t.err, w-2, "…")))
	}
	spans := t.spans(w)
	rows := []string{t.queryLine(st, w), m.tableHeader(st, t, spans, w), m.tableCross(st, st.FrameLine(w), "┼", t.seps(w))}
	for i := t.top; i < t.lines() && len(rows) < l.h; i++ {
		under := len(rows) < l.h-1 // у нижней строки окна линия — сама рамка
		rows = append(rows, m.tableLine(st, t, spans, w, i, m.focus == focusEditor && t.picked && !t.head && i == t.row, under))
	}
	if len(t.rows) == 0 && !t.adding() {
		word := "empty"
		if t.left[0] > 0 {
			word = "no matches"
		}
		word = " " + st.Dim.Render(word)
		if m.set.Write {
			word += st.Hint.Render(" · ctrl+a new")
		}
		rows = append(rows, word)
	}
	return m.cellOverlay(st, t, l, fitRows(rows, w, l.h))
}

// tableSep — линия между столбцами: тусклее линий рамки.
func tableSep(st theme.Styles, dragged bool) lipgloss.Style {
	if dragged { // её тянут — ярче
		return lipgloss.NewStyle().Foreground(st.Gray[2])
	}
	return lipgloss.NewStyle().Foreground(st.Shade(st.Line))
}

// lit — линию между столбцами a и b тянут или она у столбца, который двигают.
func (t *table) lit(a, b int) bool {
	p := t.pulled()
	return t.drag-1 == a || p > 0 && (p == a || p == b)
}

// tableJoints — стыки линий между столбцами с линиями рамки: сверху, под
// заголовком, снизу.
var tableJoints = []string{"┬", "┼", "┴"}

// jointKey — ключ картинки стыка: размер клетки и цвет; lit — линия столбца яркая.
func (m model) jointKey(j string, lit bool) string {
	return fmt.Sprint("joint", m.cw, m.ch, m.st.Line, j, lit)
}

// tableJoint — стык j: линия рамки своего цвета, линия столбца — тусклее.
// Картинкой, если она уже у терминала, иначе знаком цвета рамки, а если линию
// столбца тянут (lit) — её цвета.
func (m model) tableJoint(st theme.Styles, j string, lit bool) string {
	if k := m.jointKey(j, lit); m.cw > 0 && m.sortPics != nil && m.sortPics.Sent(k) {
		return theme.PlaceholderRow(m.sortPics.ID(k), 0, 1)
	}
	if lit {
		return tableSep(st, true).Render(j)
	}
	return joint(st, j)
}

// tableCross — линия s, где в столбцах at её пересекают линии таблицы. Там
// подпись — линия столбца под неё просто уходит.
func (m model) tableCross(st theme.Styles, s, j string, at []sepAt) string {
	for _, a := range at {
		x := a.x
		if ansi.Strip(ansi.Cut(s, x, x+1)) == "─" {
			s = ansi.Truncate(s, x, "") + m.tableJoint(st, j, a.lit) + ansi.TruncateLeft(s, x+1, "")
		}
	}
	return s
}

// drawnTable — таблица сейчас на экране: не подсказки и не ошибка.
func (m model) drawnTable() *table {
	if t := m.shownTable(); t != nil && t.ready && t.err == "" && !m.help {
		return t
	}
	return nil
}

// seps — где линии между столбцами, от начала таблицы шириной w.
func (t *table) seps(w int) []sepAt {
	var out []sepAt
	spans := t.spans(w)
	for i, s := range spans[1:] {
		out = append(out, sepAt{s.x - 1, t.lit(spans[i].col, s.col)})
	}
	return out
}

// sepAt — линия между столбцами: где она и яркая ли.
type sepAt struct {
	x   int
	lit bool
}

// sortMark — две маленькие стрелки у столбца, по которому идёт сортировка.
// Картинкой, если она уже у терминала. on — на заголовке курсор.
func (m model) sortMark(st theme.Styles, on bool) string {
	if key := m.sortPairKey(&st); m.cw > 0 && m.sortPics != nil && m.sortPics.Sent(key) {
		pic := theme.PlaceholderRow(m.sortPics.ID(key), 0, sortMarkW)
		if on {
			pic = ansi.Style{}.BackgroundColor(st.SelBg).Styled(pic)
		}
		return pic
	}
	s := st.Row
	if on {
		s = st.List.Cursor
	}
	return s.Render(theme.GlyphAsc + theme.GlyphDesc)
}

const sortMarkW = 2

// sortPairKey — ключ картинки стрелок: размер клетки и цвет.
func (m model) sortPairKey(st *theme.Styles) string {
	return fmt.Sprint("pair", m.cw, m.ch, st.Row.GetForeground())
}

// tableHeader — имена столбцов; у тех, по которым идёт сортировка, — стрелки.
// За краем есть ещё столбцы — «‹» и «›».
func (m model) tableHeader(st theme.Styles, t *table, spans []tableSpan, w int) string {
	var b strings.Builder
	used, wide := 0, t.wide(w)
	for i, s := range spans {
		if i > 0 {
			b.WriteString(tableSep(st, t.lit(spans[i-1].col, s.col)).Render("│"))
			used++
		}
		title := nameTitle
		if s.col > 0 {
			title = fieldTitle(t.fields[s.col-1].Name)
		}
		on := m.focus == focusEditor && t.picked && t.head && s.col == t.col
		arrow := ""
		for _, l := range t.db.Views[t.view].Sort {
			if t.column(l.Field) == s.col {
				arrow = m.sortMark(st, on)
			}
		}
		if s.w < sortMarkW+4 { // столбец виден краешком
			arrow = ""
		}
		head := st.Header
		if on {
			head = st.List.Cursor
		}
		if s.col > 0 && s.col == t.pulled() { // его двигают
			head = st.Selected.Background(st.MarkBg[theme.Inactive])
		}
		if arrow == "" {
			b.WriteString(head.Render(t.place(title, s)))
		} else { // стрелки — у правого края столбца
			at := s
			at.w -= sortMarkW + 1
			cell := t.place(title, at)
			b.WriteString(head.Render(cell) + arrow + head.Render(" "))
		}
		used += s.w
	}
	line := b.String() + strings.Repeat(" ", max(w-used, 0))
	if last := spans[len(spans)-1]; last.col < len(t.fields) || last.w < wide[last.col]+2 && last.col > 0 {
		line = ansi.Truncate(line, w-1, "") + st.Dim.Render("›")
	}
	if t.first > 0 {
		x := spans[0].w - 1
		line = ansi.Truncate(line, x, "") + st.Dim.Render("‹") + ansi.TruncateLeft(line, x+1, "")
	}
	return line
}

// place — текст в ячейке с полями по знаку; числа — по правому краю.
func (t *table) place(s string, at tableSpan) string {
	room := max(at.w-2, 0)
	s = ansi.Truncate(s, room, "…")
	gap := strings.Repeat(" ", room-ansi.StringWidth(s))
	if at.col > 0 && t.kinds[at.col-1] == database.Number {
		s = gap + s
	} else {
		s += gap
	}
	return ansi.Truncate(" "+s+" ", at.w, "")
}

// tableLine — строка таблицы. Строка курсора — на тусклом фоне, его ячейка —
// чёрным по белому. under — под ней линия. Строка за последней — «+ add».
func (m model) tableLine(st theme.Styles, t *table, spans []tableSpan, w, i int, cursor, under bool) string {
	var b strings.Builder
	lined := func(s lipgloss.Style) lipgloss.Style {
		if under {
			s = s.Underline(true).UnderlineColor(st.Shade(st.Line))
		}
		return s
	}
	used := 0
	var r database.Row // строка новой записи пуста
	last := i >= len(t.rows)
	if !last {
		r = t.rows[i]
	}
	if last && !t.adding() {
		under = false
	}
	for j, s := range spans {
		if j > 0 {
			sep := tableSep(st, t.lit(spans[j-1].col, s.col))
			if cursor {
				sep = sep.Background(st.Tint[theme.Inactive])
			}
			b.WriteString(lined(sep).Render("│"))
			used++
		}
		text, odd := "", false
		if !last {
			text, odd = t.cell(r, s.col)
		} else if s.col == 0 && !t.adding() {
			text, odd = "+ add", true
		}
		style := st.Row
		switch {
		case odd:
			style = st.Dim
		case s.col == 0 && r.File != "":
			style = st.List.File
		}
		if cursor {
			style = style.Background(st.Tint[theme.Inactive])
			if s.col == t.col {
				style = st.List.Cursor
			}
		}
		if s.col == 0 && !last && s.w >= NameIconMin {
			b.WriteString(m.nameIcon(st, r, style, cursor && t.col == 0))
			at := s
			at.w -= nameIconW + 1
			name := t.place(text, tableSpan{0, 0, at.w + 1})
			b.WriteString(lined(style).Render(strings.TrimPrefix(name, " ")))
			used += s.w
			continue
		}
		b.WriteString(lined(style).Render(t.place(text, s)))
		used += s.w
	}
	rest := lipgloss.NewStyle()
	if cursor {
		rest = rest.Background(st.Tint[theme.Inactive])
	}
	return b.String() + lined(rest).Render(strings.Repeat(" ", max(w-used, 0)))
}

// nameIcon — поле ячейки и иконка перед именем: файл какого вида или запись. on —
// под курсором.
func (m model) nameIcon(st theme.Styles, r database.Row, s lipgloss.Style, on bool) string {
	k, c := markRecord, st.Gray[1]
	if ft, ok := typeOf(r.File); ok && r.File != "" {
		k, c = ft.mark, iconColor(&st, ft)
	}
	if on {
		c = st.Bg
	}
	return s.Render(" ") + m.markCells(k, s.Foreground(c)) + s.Render(" ")
}

// tableItems — подписи нижней линии: файл, вид, сколько строк видно из всех.
func (m model) tableItems(st theme.Styles) []string {
	item := func(s string) string { return " " + st.Row.Render(s) + " " }
	left := []string{item(safeName(filepath.Clean(m.table())))}
	if t := m.shownTable(); t != nil && t.ready && t.err == "" {
		left = append(left, item(modeName(m.set.Write)), item(safeName(t.db.Views[t.view].Name)), item(fmt.Sprintf("%d / %d", len(t.rows), t.left[0])))
	}
	return left
}
