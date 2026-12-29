package main

import (
	"fmt"
	"image/color"
	"math"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"mos/internal/theme"
)

// Окно — строчное, без рамки, как layouttool и mnt: сверху схема, под
// линией — таблица мониторов или меню рабочих столов.
const (
	WindowW = 80 // ширина окна, если терминал шире
	NarrowW = 68 // уже — настройки столбиком под монитором
	SchemaW = 64 // самая широкая схема
	SchemaH = 8  // и самая высокая
	labelIn = 2  // отступ подписей
	valCol  = 14 // начало значений столбиком
)

// Столбцы таблицы: подпись и ширина.
var columns = [nCols]struct {
	name string
	w    int
}{{"resolution", 12}, {"refresh", 11}, {"scale", 7}, {"rotation", 10}, {"bright", 8}}

func (m model) windowW() int {
	if m.width > 0 {
		return min(m.width, WindowW)
	}
	return WindowW
}

func (m model) narrow() bool { return m.windowW() < NarrowW }

// schemaH — высота схемы: в низком терминале ниже, в совсем низком её нет.
func (m model) schemaH() int {
	switch {
	case m.height <= 0 || m.height >= 26:
		return SchemaH
	case m.height >= 20:
		return 5
	}
	return 0
}

func (m model) View() tea.View {
	s := ""
	if !m.quit { // пустой кадр — окно стирается
		s = m.render()
	}
	v := tea.NewView(s)
	v.KeyboardEnhancements = theme.Keyboard // клавиши на любой раскладке
	return v
}

func fg(c color.Color) lipgloss.Style { return lipgloss.NewStyle().Foreground(c) }

func pad(s string, n int) string {
	s = ansi.Truncate(s, n, "…")
	return s + strings.Repeat(" ", max(n-lipgloss.Width(s), 0))
}

func (m model) render() string {
	m.st = m.st.Pulse(m.now)
	st, w, s := m.st, m.windowW(), m.cur()
	var out []string
	add := func(l string) { out = append(out, ansi.Truncate(l, w, "…")) }
	indent := strings.Repeat(" ", labelIn)

	// Схема.
	if h := m.schemaH(); h > 0 {
		p, sel, lines := s.places(), m.row, m.boxLines(nil, 0)
		if m.move != nil {
			p = m.move.now
		}
		if m.deskMenu {
			sel = -1
			if m.drow >= deskMons {
				sel = p.order()[m.drow-deskMons]
			}
			if m.ws.Fixed {
				lines = m.boxLines(s.share(m.ws), m.ws.sizeFor(s.on()))
			}
		}
		for _, l := range m.schema(p, sel, min(w-2*labelIn, SchemaW), h, lines) {
			add(indent + l)
		}
	}

	// Линия с подписью; справа — какой набор макета показан.
	title := "monitors"
	switch {
	case m.deskMenu:
		title = "workspaces"
	case m.move != nil:
		title = "move " + s.Mons[m.row].Name
	}
	t := fg(st.Gray[2]).Render(" " + title + " ")
	demo := fg(st.Gray[0]).Render(fmt.Sprintf(" tab · mock-up %d/%d: %s ", m.set+1, len(m.sets), s.Name))
	if m.be != nil {
		demo = ""
	}
	line := w - 2 - lipgloss.Width(t) - lipgloss.Width(demo)
	if line < 1 {
		demo, line = "", w-1-lipgloss.Width(t)
	}
	add(st.FrameLine(1) + t + st.FrameLine(line) + demo + st.FrameLine(1))

	hints := m.hints()
	_, fits := theme.HintBar(hints, w-labelIn)
	var body []string
	at := 0 // строка тела с курсором
	switch {
	case m.help && !fits:
		for _, r := range st.HintGrid(hints, w-labelIn) {
			body = append(body, indent+r)
		}
	case m.deskMenu:
		body, at = m.deskLines(w)
	default:
		body, at = m.tableLines(w)
	}
	if m.height > 0 { // не влезает — видна часть вокруг курсора
		room := max(m.height-len(out)-2, 1)
		if len(body) > room {
			from := min(max(at-room/2, 0), len(body)-room)
			body = body[from : from+room]
		}
	}
	for _, l := range body {
		add(l)
	}
	if m.status != "" {
		c := st.Header
		if m.isErr {
			c = st.Error
		}
		add(indent + c.Render(m.status))
	}
	if fits {
		add(indent + hintLine(st, hints))
	} else {
		add(indent + st.Hint.Render(theme.HintsKey))
	}
	return strings.Join(out, "\n") + theme.GapIn(m.height, len(out))
}

// cells — значения монитора по столбцам.
func (m *model) cells(i int) [nCols]string {
	c := m.cur().Conf[i]
	bright := "—"
	if m.cur().Mons[i].HasBright {
		bright = strconv.Itoa(c.Bright) + " %"
	}
	return [nCols]string{c.resText(), rateText(c.Rate), scaleText(c.Scale), c.rotText(), bright}
}

// tableLines — таблица мониторов; второе — строка, где курсор.
func (m *model) tableLines(w int) ([]string, int) {
	if m.narrow() {
		return m.stackLines(w)
	}
	st, s := m.st, m.cur()
	nameW := w - 6
	head := ""
	for _, c := range columns {
		nameW -= c.w
		head += pad(c.name, c.w)
	}
	out := []string{st.Dim.Render("      " + pad("monitor", nameW) + head)}
	at := 0
	for i, mon := range s.Mons {
		cur := i == m.row
		if cur {
			at = len(out)
		}
		out = append(out, m.monRow(i, mon, nameW, w, cur))
		if cur {
			x := 6 + nameW
			for _, c := range columns[:m.col] {
				x += c.w
			}
			under := m.underLines(min(x, w-34), w)
			if len(under) > 0 && m.menu != nil {
				at += 1 + m.menu.sel
			}
			out = append(out, under...)
		}
	}
	return out, at
}

func state(c config) theme.State {
	if c.On {
		return theme.Active
	}
	return theme.Off
}

// keepChip — «keep? 12» у строки монитора; "" — вопроса нет.
func (m *model) keepChip(i int) string {
	if m.keep == nil || m.keep.row != i {
		return ""
	}
	left := KeepWait - m.now.Sub(m.keep.since)
	return " " + m.st.Chip(theme.Alert, fmt.Sprintf("keep? %2d", int(math.Ceil(max(left, 0).Seconds()))))
}

// monRow — монитор одной строкой таблицы.
func (m *model) monRow(i int, mon monitor, nameW, w int, cur bool) string {
	st, c := m.st, m.cur().Conf[i]
	bg, text, dim := lipgloss.NewStyle(), st.Row, st.Header
	lead, glyph := "  ", st.Glyph(state(c))
	if cur {
		bg = st.Highlight(state(c))
		text, dim = bg, bg.Foreground(st.Gray[1])
		lead, glyph = st.CursorOn(state(c))+bg.Render(" "), st.GlyphOn(state(c))
	}
	r := lead + glyph + text.Render(fmt.Sprintf(" %d ", i+1)+pad(mon.Name, nameW))
	if c.On {
		for col, v := range m.cells(i) {
			cell := pad(ansi.Truncate(v, columns[col].w-1, "…"), columns[col].w)
			if cur && col == m.col && m.adv < 0 && m.move == nil && m.keep == nil {
				r += st.List.Cursor.Render(cell)
			} else {
				r += dim.Render(cell)
			}
		}
	} else {
		r += dim.Render("off")
	}
	chip := m.keepChip(i)
	r = ansi.Truncate(r, w-lipgloss.Width(chip), "")
	return r + bg.Render(strings.Repeat(" ", max(w-lipgloss.Width(r)-lipgloss.Width(chip), 0))) + chip
}

// stackLines — узкий терминал: мониторы списком, настройки — под выбранным.
func (m *model) stackLines(w int) ([]string, int) {
	st, s := m.st, m.cur()
	var out []string
	at := 0
	for i, mon := range s.Mons {
		c := s.Conf[i]
		r := "  " + st.Glyph(state(c)) + " " + st.Row.Render(fmt.Sprintf("%d %s", i+1, mon.Name))
		if i == m.row {
			r = "  " + st.Glyph(state(c)) + " " + st.Selected.Render(fmt.Sprintf("%d %s", i+1, mon.Name))
			if !c.On {
				r = st.Cursor.Render(theme.GlyphCursor) + r[1:]
			}
			at = len(out)
		}
		if !c.On {
			r += st.Header.Render("  off")
		}
		chip := m.keepChip(i)
		out = append(out, ansi.Truncate(r, w-lipgloss.Width(chip), "…")+chip)
		if i != m.row || !c.On {
			continue
		}
		for col, v := range m.cells(i) {
			if col != m.col || m.adv >= 0 || m.move != nil {
				out = append(out, "    "+st.Header.Render(pad(columns[col].name, valCol))+st.Row.Render(v))
				continue
			}
			at = len(out)
			hl := st.Highlight(theme.Inactive)
			l := st.CursorOn(theme.Inactive) + hl.Render("   "+pad(columns[col].name, valCol)+v)
			l += hl.Render(strings.Repeat(" ", max(w-lipgloss.Width(l), 0)))
			if m.menu != nil {
				l = st.Origin(l, w)
			}
			out = append(out, l)
			if m.menu != nil {
				at += 1 + m.menu.sel
				out = append(out, m.underLines(6, w)...)
			}
		}
		if m.adv >= 0 {
			at = len(out) + m.adv
			out = append(out, m.underLines(4, w)...)
		}
	}
	return out, at
}

// underLines — что раскрыто под строкой: список значений или advanced.
func (m *model) underLines(x, w int) []string {
	switch {
	case m.menu != nil:
		return m.menuLines(x, w)
	case m.adv >= 0:
		return m.advLines(w)
	}
	return nil
}

func (m *model) menuLines(x, w int) []string {
	st := m.st
	tw := 0
	for _, o := range m.menu.items {
		tw = max(tw, lipgloss.Width(o.text))
	}
	in := strings.Repeat(" ", max(x-4, 0))
	var out []string
	for i, o := range m.menu.items {
		g := theme.Inactive
		if o.now {
			g = theme.Active
		}
		text := " " + pad(o.text, tw) + " "
		if i == m.menu.sel {
			hl := st.Highlight(g)
			out = append(out, st.RowOn(g, in+st.Cursor.Render(theme.GlyphCursor)+hl.Render(" ")+st.GlyphOn(g)+hl.Render(text)+hl.Foreground(st.Gray[1]).Render(o.note+" "), w))
			continue
		}
		out = append(out, in+"  "+st.Glyph(g)+st.Row.Render(text)+st.Dim.Render(o.note))
	}
	return out
}

func (m *model) advLines(w int) []string {
	st := m.st
	var out []string
	for i, it := range m.advItems() {
		buttons := st.Button(theme.Inactive, "off", !it.on) + " " + st.Button(theme.Active, "on", it.on)
		out = append(out, m.buttonRow(it.name, buttons, it.note, i == m.adv, 4, w))
	}
	return out
}

// buttonRow — подпись, кнопки и пояснение; in — отступ, w — ширина.
func (m *model) buttonRow(name, buttons, note string, cur bool, in, w int) string {
	st := m.st
	if !cur {
		return strings.Repeat(" ", in) + st.Header.Render(pad(name, valCol-labelIn)) + buttons + "  " + st.Dim.Render(note)
	}
	hl := st.Highlight(theme.Inactive)
	return st.RowOn(theme.Inactive, strings.Repeat(" ", in-2)+st.Cursor.Render(theme.GlyphCursor)+hl.Render(" "+pad(name, valCol-labelIn))+buttons+
		hl.Foreground(st.Gray[1]).Render("  "+note+" "), w)
}

// deskLines — меню рабочих столов; второе — строка, где курсор.
func (m *model) deskLines(w int) ([]string, int) {
	st, s := m.st, m.cur()
	indent := strings.Repeat(" ", labelIn)
	note := "any monitor shows any workspace"
	if m.ws.Fixed {
		note = "each monitor has its own workspaces"
	}
	mode := st.Button(theme.Active, "shared", !m.ws.Fixed) + " " + st.Button(theme.Active, "fixed", m.ws.Fixed)
	out := []string{m.buttonRow("mode", mode, note, m.drow == deskMode, labelIn, w)}
	at := 0
	if !m.ws.Fixed {
		for b := range blocks(TenDesk) {
			out = append(out, indent+st.Header.Render(pad(desksText(TenDesk, b), valCol-labelIn))+st.Row.Render(keysText(TenDesk, b)))
		}
	} else {
		size := m.ws.sizeFor(s.on())
		note = "workspaces per monitor"
		if size != m.ws.Size {
			note = fmt.Sprintf("%d is back with fewer monitors", m.ws.Size)
		}
		// Значение — под подписями кнопок «shared fixed».
		val := " " + pad(strconv.Itoa(size), 3)
		if m.drow == deskSize {
			val = st.Highlight(theme.Inactive).Render(val)
		} else {
			val = st.Row.Render(val)
		}
		row := m.buttonRow("block", val, note, m.drow == deskSize, labelIn, w)
		open := m.drow == deskSize && m.menu != nil
		if open {
			row = st.Origin(row, w)
		}
		out = append(out, row)
		if open {
			at = len(out) + m.menu.sel
			out = append(out, m.menuLines(8, w)...)
		}
		share := s.share(m.ws)
		for n, i := range s.places().order() {
			cur := m.drow == deskMons+n
			name, val := fmt.Sprintf(" %d %s", i+1, s.Mons[i].Name), pad(desksText(size, share[i]), 7)+keysText(size, share[i])
			nameW := min(24, max(w-32, 12))
			if !cur {
				out = append(out, indent+st.Glyph(theme.Active)+st.Row.Render(pad(name, nameW))+st.Header.Render(val))
				continue
			}
			at = len(out)
			hl := st.Highlight(theme.Active)
			l := st.CursorOn(theme.Active) + hl.Render(" ") + st.GlyphOn(theme.Active) + hl.Render(pad(name, nameW)+val)
			l += hl.Render(strings.Repeat(" ", max(w-lipgloss.Width(l), 0)))
			if m.menu != nil {
				l = st.Origin(l, w)
			}
			out = append(out, l)
			if m.menu != nil {
				at += 1 + m.menu.sel
				out = append(out, m.menuLines(8, w)...)
			}
		}
	}
	return append(out, indent+st.Header.Render(pad("+ shift", valCol-labelIn))+st.Row.Render("take the window there")), at
}

// hints — подсказки клавиш для того, что сейчас на экране.
func (m *model) hints() []theme.KeyHint {
	h := func(kv ...string) []theme.KeyHint {
		var out []theme.KeyHint
		for i := 0; i < len(kv); i += 2 {
			out = append(out, theme.KeyHint{Key: kv[i], Do: kv[i+1]})
		}
		return out
	}
	s := m.cur()
	switch {
	case m.keep != nil:
		return h("enter", "keep", "esc", "back as it was")
	case m.menu != nil:
		return h("↑↓", "select", "enter", "choose", "esc", "cancel")
	case m.move != nil:
		return h("←↑↓→", "side", "shift+←↑↓→", "align", "enter", "apply", "esc", "cancel")
	case m.deskMenu && m.drow == deskSize:
		return h("↑↓", "select", "enter", "change", "esc", "back", "q", "quit")
	case m.deskMenu && m.drow >= deskMons:
		return h("↑↓", "select", "enter", "block", "esc", "back", "q", "quit")
	case m.deskMenu:
		return h("←→", "change", "↑↓", "select", "esc", "back", "q", "quit")
	case m.adv >= 0:
		return h("↑↓", "select", "←→", "off/on", "esc", "back")
	case !s.Conf[m.row].On:
		return h("enter", "turn on", "d", "workspaces", "q", "quit")
	}
	out := h("enter", "change")
	if s.Mons[m.row].HasBright {
		out = append(out, h("+−", "bright")...)
	}
	if s.on() > 1 {
		out = append(out, h("m", "move", "x", "off")...)
	}
	return append(out, h("f", "advanced", "d", "workspaces", "q", "quit")...)
}

// hintLine — подсказки строкой: клавиши ярче, чем пояснения (как в wifi).
func hintLine(st theme.Styles, hints []theme.KeyHint) string {
	var b strings.Builder
	for i, h := range hints {
		if i > 0 {
			b.WriteString(fg(st.Gray[0]).Render(" · "))
		}
		b.WriteString(fg(st.Gray[2]).Render(h.Key) + fg(st.Gray[1]).Render(" "+h.Do))
	}
	return b.String()
}
