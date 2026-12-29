package main

import (
	"fmt"
	"image/color"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"mos/internal/disktool"
	"mos/internal/theme"
)

// Окно — строчное, без рамки, как screenspy. Слева текст, справа миниатюры
// (pics.go):
//
//	  disktool
//	  /home      27 GB free of 52 GB
//	  /          41 GB free of 52 GB
//	─ ¹summary ─ ²auto-clean ─ ³manual-clean ───────────────
//	  /home
//	× yay builds                                     1.6 GB
//	○ trash                                          120 MB
//	  ────────────────────────────────────────────────────
//	  /
//	× old packages                                   2.1 GB
//	  ────────────────────────────────────────────────────
//	  clear · 3.7 GB                             x to unlock
//	  ↑↓ select · space mark · x unlock clear · ←→ tabs · q quit
const (
	textW   = 58 // ширина текста
	labelIn = 2  // отступ подписей
	headH   = 4  // заголовок, место на двух разделах, вкладки
	minBody = 15 // высота сводки: окно не прыгает, пока место считается
	sizeW   = 9  // «999.9 GB» справа
)

func fg(c color.Color, s string) string { return lipgloss.NewStyle().Foreground(c).Render(s) }

// line — строка тела окна; item — номер строки под курсором, -1 — не строка.
type line struct {
	text string
	item int
}

func (m model) textWidth() int {
	if m.width > 0 {
		return min(m.width, textW)
	}
	return textW
}

// bodyHeight — высота тела: по самой высокой вкладке, но чтобы окно
// помещалось в терминал.
func (m model) bodyHeight() int {
	n := minBody
	for t := range nTabs {
		n = max(n, len(m.body(t, m.textWidth())))
	}
	if m.height > 0 {
		n = min(n, max(m.height-headH-3, 1)) // ошибка или пароль, подсказки
	}
	return n
}

func (m model) picHeight() int { return headH + m.bodyHeight() }

func (m model) render() string {
	m.st = m.st.Pulse(m.now)
	st, w := m.st, m.textWidth()
	out := []string{strings.Repeat(" ", labelIn) + fg(st.Gray[3], "disktool")}
	out = append(out, m.spaceLines()...)
	tabs := make([]theme.Tab, nTabs)
	for t := range nTabs {
		tabs[t] = theme.Tab{Key: theme.Superscript(int(t) + 1), Name: tabNames[t]}
	}
	if m.cleaning() {
		tabs[tabManual].State = theme.Progress
	}
	out = append(out, st.Tabs(tabs, int(m.tab), w))

	h := m.bodyHeight()
	hints := m.hints()
	bar, fits := theme.HintBar(hints, max(w, m.width)-labelIn) // под картинками тоже есть место
	if m.help && !fits {
		for _, r := range st.HintGrid(hints, w-labelIn) {
			out = append(out, strings.Repeat(" ", labelIn)+r)
		}
	} else {
		out = append(out, m.window(m.body(m.tab, w), h)...)
	}
	for len(out) < headH+h {
		out = append(out, "")
	}
	out = m.withPics(out[:headH+h], w)

	switch {
	case m.auth != nil:
		out = append(out, m.authLine(w))
	case m.err != "" || m.bad != "":
		text := m.err
		if text == "" {
			text = m.bad
		}
		out = append(out, m.errorLines(text)...)
	}
	if fits {
		bar = theme.HintLine(hints)
	}
	out = append(out, strings.Repeat(" ", labelIn)+fg(st.Gray[1], bar))
	for i, r := range out {
		if m.width > 0 {
			out[i] = ansi.Truncate(r, m.width, "…")
		}
	}
	return strings.Join(out, "\n") + theme.GapIn(m.height, len(out))
}

// window — часть строк тела высотой h, в которой виден курсор.
func (m model) window(body []line, h int) []string {
	at := 0
	for i, l := range body {
		if l.item == m.cursor {
			at = i
		}
	}
	from := max(min(at-h/2, len(body)-h), 0)
	var out []string
	for _, l := range body[from:min(from+h, len(body))] {
		out = append(out, l.text)
	}
	return out
}

// withPics приписывает справа миниатюры.
func (m model) withPics(rows []string, w int) []string {
	p := m.plan(m.picHeight())
	if !p.ok {
		return rows
	}
	for i, ps := range m.pieces() {
		gap := picGap
		lines := m.picLines(i, ps, p)
		for r := range rows {
			if r < len(lines) {
				rows[r] = pad(rows[r], w) + strings.Repeat(" ", gap) + lines[r]
			}
		}
		if len(lines) > 0 {
			w += gap + lipgloss.Width(lines[0])
		}
	}
	return rows
}

// spaceLines — сколько свободно. Места мало — цвет и знак порога.
func (m model) spaceLines() []string {
	st := m.st
	row := func(v disktool.Volume) string {
		if !m.known {
			return fg(st.Gray[1], pad("  "+v.Name, 13)+"…")
		}
		c, mark := st.Gray[3], "  "
		switch v.Level() {
		case disktool.Low:
			c, mark = st.Notice, theme.GlyphError+" " // синий — первое предупреждение
		case disktool.Critical:
			c, mark = st.Color(theme.Error), theme.GlyphError+" "
		}
		return fg(c, mark) + fg(st.Gray[1], pad(v.Name, 11)) + fg(c, disktool.Human(v.Free)+" free") +
			fg(st.Gray[1], " of "+disktool.Human(v.Size))
	}
	if m.known && m.vols.shared {
		return []string{row(m.vols.root), ""}
	}
	home, root := m.vols.home, m.vols.root
	home.Name, root.Name = "/home", "/"
	return []string{row(home), row(root)}
}

func (m model) body(t tab, w int) []line {
	switch t {
	case tabSummary:
		return m.summaryBody(w)
	case tabAuto:
		return m.autoBody(w)
	}
	return m.manualBody(w)
}

func (m model) title(name string) line {
	return line{strings.Repeat(" ", labelIn) + fg(m.st.Gray[1], name), -1}
}

func (m model) rule(w int) line {
	return line{strings.Repeat(" ", labelIn) + m.st.FrameLine(max(w-labelIn, 0)), -1}
}

func (m model) counting() line {
	return line{strings.Repeat(" ", labelIn) + fg(m.st.Gray[1], "counting…"), -1}
}

func (m model) summaryBody(w int) []line {
	if !m.counted {
		return []line{m.counting()}
	}
	st := m.st
	rows := func(u disktool.Usage) (out []line) {
		for _, r := range u.Rows {
			name, c := theme.Safe(r.Name), st.Gray[3]
			if r.Temp {
				c = st.Color(theme.Paused)
			}
			nameW := w - labelIn - sizeW
			out = append(out, line{fg(c, strings.Repeat(" ", labelIn)+pad(disktool.Short(name, nameW), nameW)) +
				fg(st.Gray[2], fmt.Sprintf("%*s", sizeW, disktool.Human(r.Size))), -1})
		}
		return out
	}
	out := append([]line{m.title("/home")}, rows(m.usageHome)...)
	return append(append(append(out, m.rule(w)), m.title("/")), rows(m.usageRoot)...)
}

func (m model) autoBody(w int) []line {
	out := []line{m.title("/home")}
	for i, r := range autoRows {
		if r.root && !autoRows[i-1].root {
			out = append(out, m.rule(w), m.title("/"))
		}
		l := m.autoLine(r, i, w)
		open := m.choice != nil && m.tab == tabAuto && i == m.cursor
		if open {
			l = m.st.Origin(l, w)
		}
		out = append(out, line{l, i})
		if open {
			for _, l := range m.st.ChoiceLines(*m.choice, w) {
				out = append(out, line{l, -1})
			}
		}
	}
	return append(out, m.rule(w), line{strings.Repeat(" ", labelIn) + fg(m.st.Gray[1], "checked once a day"), -1})
}

// on — подложка и цвет строки под курсором.
func (m model) on(i int) (bg lipgloss.Style, cur string) {
	if i == m.cursor {
		return lipgloss.NewStyle().Background(m.st.Tint[theme.Inactive]), theme.GlyphCursor + " "
	}
	return lipgloss.NewStyle(), "  "
}

// autoLine — строка настройки: глиф, имя, справа — текущее значение. Диск не
// даёт ей работать — тусклая, с пометкой, что нужно.
func (m model) autoLine(r autoRow, i, w int) string {
	st := m.st
	bg, cur := lipgloss.NewStyle(), "  "
	if m.tab == tabAuto {
		bg, cur = m.on(i)
	}
	v := r.get(m.autoHome, m.autoRoot)
	state, value := theme.Active, r.label(v)
	if v == 0 {
		state = theme.Inactive
	}
	if m.saving && i == m.cursor {
		value = "saving…"
	}
	name, nameC := r.name, st.Gray[3]
	if r.kind == disktool.AutoCaches && m.noReads {
		name, nameC, state = name+" · needs atime", st.Gray[1], theme.Inactive
	}
	return bg.Foreground(st.Gray[3]).Render(cur) + bg.Foreground(st.Color(state)).Render(theme.Glyph(state)+" ") +
		bg.Foreground(nameC).Render(pad(name, max(w-4-lipgloss.Width(value), 0))) + bg.Foreground(st.Color(state)).Render(value)
}

func (m model) manualBody(w int) []line {
	if !m.listed {
		return []line{m.counting()}
	}
	var out []line
	i := 0
	block := func(name string, items []disktool.Item) {
		out = append(out, m.title(name))
		if len(items) == 0 {
			out = append(out, line{strings.Repeat(" ", labelIn) + fg(m.st.Gray[1], "nothing to clean"), -1})
		}
		for _, it := range items {
			out = append(out, line{m.itemLine(it, i, w), i})
			i++
			if len(it.Names) > 0 {
				names := theme.Safe(strings.Join(it.Names, " "))
				rows := strings.Split(ansi.Wordwrap(names, w-2*labelIn, ""), "\n")
				for _, r := range rows {
					out = append(out, line{strings.Repeat(" ", 2*labelIn) + fg(m.st.Gray[1], r), -1})
				}
			}
		}
		out = append(out, m.rule(w))
	}
	block("/home", m.itemsHome)
	block("/", m.itemsRoot)
	return append(out, line{m.clearLine(i, w), i})
}

func (m model) itemLine(it disktool.Item, i, w int) string {
	st := m.st
	bg, cur := lipgloss.NewStyle(), "  "
	if m.tab == tabManual {
		bg, cur = m.on(i)
	}
	mark, c, name := theme.GlyphInactive, st.Gray[1], st.Gray[2]
	size := disktool.Human(it.Size)
	switch {
	case it.Busy:
		mark, c, size = theme.GlyphBusy, st.Color(theme.Busy), "in use"
	case m.marked[it.Key()]:
		mark, c, name = theme.GlyphOff, m.lit(pcChosen), st.Gray[3]
	}
	nameW := w - 4 - sizeW
	return bg.Foreground(st.Gray[3]).Render(cur) + bg.Foreground(c).Render(mark+" ") +
		bg.Foreground(name).Render(pad(theme.Safe(it.Name), nameW)) + bg.Foreground(st.Gray[2]).Render(fmt.Sprintf("%*s", sizeW, size))
}

// clearLine — выполнение: заперто, открыто, идёт, сделано.
func (m model) clearLine(i, w int) string {
	st := m.st
	bg, cur := lipgloss.NewStyle(), "  "
	if m.tab == tabManual {
		bg, cur = m.on(i)
	}
	its, size := m.chosen()
	left, right := "clear · "+disktool.Human(size), "x to unlock"
	c, rc := st.Gray[1], st.Gray[1]
	switch {
	case m.cleaning():
		c = st.Color(theme.Progress)
		what := m.steps[0][0].Name
		if m.steps[0][0].Root() {
			what = "system"
		}
		left, right = theme.GlyphProgress+" clearing "+theme.Safe(what), fmt.Sprintf("%d left", len(m.steps))
	case m.unlocked:
		c, rc = st.Color(theme.Off), st.Gray[3]
		left, right = theme.GlyphOff+" clear? · "+disktool.Human(size), "enter"
	case m.cleaned:
		c, left, right = st.Active, theme.GlyphDone+" freed "+disktool.Human(m.freed), ""
	case len(its) == 0:
		left, right = "clear", "nothing is selected"
	}
	leftW := max(w-labelIn-lipgloss.Width(right), 0)
	return bg.Foreground(st.Gray[3]).Render(cur) + bg.Foreground(c).Render(pad(left, leftW)) + bg.Foreground(rc).Render(right)
}

func (m model) authLine(w int) string {
	a, st := m.auth, m.st
	l := strings.Repeat(" ", labelIn) + fg(st.Gray[1], "password for "+theme.Safe(a.req.User)+"  ") +
		fg(st.Gray[3], strings.Repeat("•", len(a.text))) + fg(st.Blink(m.now, a.picked), theme.GlyphCaret)
	switch {
	case a.checking:
		l += fg(st.Gray[1], "  checking…")
	case a.err != "":
		l += fg(st.Color(theme.Error), "  "+theme.GlyphError+" "+theme.Safe(a.err))
	}
	return l
}

// errorLines — ошибка строками, не больше двух.
func (m model) errorLines(text string) []string {
	w := m.textWidth() - 2*labelIn
	if w <= 0 {
		return nil
	}
	rows := strings.Split(ansi.Wrap(theme.Safe(strings.Join(strings.Fields(text), " ")), w, "/"), "\n")
	if len(rows) > 2 {
		rows = []string{rows[0], ansi.Truncate(rows[1]+" "+rows[2], w-1, "") + "…"}
	}
	for i, r := range rows {
		mark := "  "
		if i == 0 {
			mark = theme.GlyphError + " "
		}
		rows[i] = strings.Repeat(" ", labelIn) + fg(m.st.Color(theme.Error), mark+r)
	}
	return rows
}
