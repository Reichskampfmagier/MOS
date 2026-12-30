package main

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"mos/internal/database"
	"mos/internal/theme"
)

// Над таблицей: виды в верхней линии рамки, справа от вкладок, и строка запроса —
// что показано и сколько строк остаётся после каждого условия:
//
//	─ 1 Книги ─────────────── all  reading  finished ─
//	 from Книги 40 › status is reading 3
//
// Порядок видов — как в файле базы. Не влезают — видны те, что вокруг открытого.

// viewSpan — где подпись в верхней линии, вида или экрана панели: столбцы [x0, x1) от начала линии.
type viewSpan struct {
	name   string
	x0, x1 int
}

// viewsLine — подписи видов, не шире room, с «─» в конце, и где каждая.
func (t *table) viewsLine(st theme.Styles, room int) (string, []viewSpan) {
	var names []string
	for _, v := range t.db.Views {
		names = append(names, v.Name)
	}
	return namesLine(st, names, t.view, st.Selected.Background(st.MarkBg[theme.Inactive]), room)
}

// namesLine — имена для верхней линии, открытое (cur) — стилем on; не влезают — те, что
// вокруг него, не влезает и одно — пусто.
func namesLine(st theme.Styles, all []string, cur int, on lipgloss.Style, room int) (string, []viewSpan) {
	var names []string
	for _, s := range all {
		names = append(names, ansi.Truncate(safeName(s), max(room-3, 0), "…"))
	}
	width := func(from, to int) int {
		n := 1
		for _, s := range names[from : to+1] {
			n += ansi.StringWidth(s) + 2
		}
		return n
	}
	if room < 4 {
		return "", nil
	}
	from, to := 0, cur
	for from < cur && width(from, to) > room {
		from++
	}
	for to+1 < len(names) && width(from, to+1) <= room {
		to++
	}
	var b strings.Builder
	var spans []viewSpan
	x := 0
	for i := from; i <= to; i++ {
		s := lipgloss.NewStyle().Foreground(st.Gray[1])
		if i == cur {
			s = on
		}
		w := ansi.StringWidth(names[i]) + 2
		b.WriteString(s.Render(" " + names[i] + " "))
		spans = append(spans, viewSpan{all[i], x, x + w})
		x += w
	}
	return b.String() + st.FrameLine(1), spans
}

// tabsLine — вкладки в линии шириной w и где каждая; у таблицы справа — её виды, у
// листа расчётов — страницы.
func (m model) tabsLine(st theme.Styles, w int) (string, []tabSpan) {
	s, tabs, _ := m.topParts(st, w)
	return s, tabs
}

// topParts — то же и где подписи видов. Видам — сколько оставили вкладки, но не
// меньше половины.
func (m model) topParts(st theme.Styles, w int) (string, []tabSpan, []viewSpan) {
	s, tabs := m.tabsPart(st, w)
	names := func(int) (string, []viewSpan) { return "", nil }
	if t := m.shownTable(); t != nil && t.ready && t.err == "" {
		names = func(room int) (string, []viewSpan) { return t.viewsLine(st, room) }
	} else if x := m.shownSheet(); x != nil && x.Ready() {
		names = func(room int) (string, []viewSpan) { return x.sheetPages(st, room) }
	} else {
		return s, tabs, nil
	}
	used := 3
	if len(tabs) > 0 {
		used = tabs[len(tabs)-1].x1
	}
	views, spans := names(max(w-used-1, w/2))
	vw := lipgloss.Width(views)
	if used+vw+1 > w {
		s, tabs = m.tabsPart(st, w-vw)
	}
	for i := range spans {
		spans[i].x0 += w - vw
		spans[i].x1 += w - vw
	}
	return ansi.Truncate(s, w-vw, "") + views, tabs, spans
}

// viewAt — вид, по подписи которого щёлкнули.
func (m model) viewAt(x, y int) (string, bool) {
	l := m.layout()
	if y != 0 || l.small || m.menu || m.help || l.inSide(x) || m.drawnTable() == nil {
		return "", false
	}
	_, _, spans := m.topParts(m.st, l.editW)
	return spanAt(spans, x-l.editX)
}

// spanAt — чья подпись в столбце x.
func spanAt(spans []viewSpan, x int) (string, bool) {
	for _, s := range spans {
		if x >= s.x0 && x < s.x1 {
			return s.name, true
		}
	}
	return "", false
}

// nearView — вид левее или правее; дальше края — никуда.
func (m model) nearView(t *table, d int) (model, tea.Cmd) {
	i := t.view + d
	if i < 0 || i >= len(t.db.Views) {
		return m, nil
	}
	return m.showView(t, t.db.Views[i].Name)
}

// queryLine — строка запроса шириной w: откуда строки и условия вида, после
// каждого — сколько осталось. Не влезает — середина сворачивается в «…».
func (t *table) queryLine(st theme.Styles, w int) string {
	var from []string
	for _, s := range t.db.Sources {
		from = append(from, safeName(s.Folder))
	}
	head := "from " + strings.Join(from, ", ")
	if len(from) == 0 {
		head = "records"
	}
	step := func(i int, s string) string { return st.Dim.Render(s+" ") + st.Row.Render(fmt.Sprint(t.left[i])) }
	parts := []string{step(0, head)}
	for i, r := range t.db.Steps(t.view) {
		s := ""
		if r.Group != "" {
			s = fmt.Sprintf("%s (%d)", groupTitle(r.Group), database.CountRules(r.Rules))
		} else {
			p := t.ruleParts(r)
			s = safeName(strings.TrimSpace(strings.Join(p[:], " ")))
		}
		parts = append(parts, step(i+1, s))
	}
	sep, room := st.Dim.Render(" › "), max(w-2, 1)
	line := strings.Join(parts, sep)
	for cut := 2; lipgloss.Width(line) > room && cut < len(parts); cut++ { // убрать условия за первым
		line = parts[0] + sep + st.Dim.Render("…") + sep + strings.Join(parts[cut:], sep)
	}
	if n := lipgloss.Width(line); n > room {
		tail := room / 2
		line = ansi.Truncate(line, room-tail-1, "") + st.Dim.Render("…") + ansi.TruncateLeft(line, n-tail, "")
	}
	return " " + line
}
