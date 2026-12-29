package main

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/charmbracelet/x/ansi"

	"mos/internal/theme"
)

// Вид окна настроек (prefs.go) — один список, разделы в нём — подписи:
//
//	┌─ settings ──────────────────────────────────────┐
//	│ files                                           │
//	│   startup               last                    │
//	│ › undo depth            100                     │
//	│   empty trash           1.2 MB   empty?         │
//	│                                                 │
//	│ data                                            │
//	└─────────────────────────────────────────────────┘
//
// Окно — ровно по списку: раскрылись варианты — оно растёт вниз, верхний край стоит на
// месте. Приложение под ним рисуется теми же цветами, почти растворёнными в фоне
// (painted): вместе с картинками — у них цвет свой.

const (
	PrefsMinW  = 48 // шире — только ради места базы
	PrefsMaxW  = 80
	PrefsNameW = 21 // имя пункта, дальше — его значение
)

// painted — модель, которой рисуется приложение: под окном настроек — тускло.
func (m model) painted() model {
	if !m.prefs.open || m.faded {
		return m
	}
	m.faded = true
	m.st = m.st.Faded()
	if m.scr != nil {
		s := *m.scr
		s.fade = m.st.Fade
		m.scr = &s
	}
	return m
}

// prefsBox — место окна: левый верхний угол и размер; tight — между разделами нет пустых
// строк: с ними список не влез.
type prefsBox struct {
	x, y, w, h int
	tight      bool
}

func (m model) prefsPlace() prefsBox {
	most := m.height - 1
	want := ansi.StringWidth(placeName(m.base)) + PrefsNameW + 7
	b := prefsBox{w: min(max(want, PrefsMinW), PrefsMaxW, m.width)}
	shut := m // список, в котором ничего не раскрыто: по нему стоит верхний край
	shut.prefs.quiet()
	shut.prefs.list, shut.move = false, nil
	rest := len(shut.prefRows(m.st, b)) + 2
	if b.tight = rest > most; b.tight {
		rest = len(shut.prefRows(m.st, b)) + 2
	}
	b.h = min(len(m.prefRows(m.st, b))+2, most)
	b.x, b.y = (m.width-b.w)/2, max(min((most-rest)/2, most-b.h), 0)
	return b
}

// prefRow — строка списка; row — какого она пункта (-1 — ничья), opt — какого варианта
// (-1 — самого пункта).
type prefRow struct {
	s        string
	row, opt int
}

// prefsOver — окно поверх кадра frame.
func (m model) prefsOver(frame string) string {
	st, b := m.st, m.prefsPlace()
	var rows []string
	if m.help {
		for _, r := range st.HintGrid(m.prefsHints(), b.w-4) {
			rows = append(rows, " "+r)
		}
	} else {
		list := m.prefRows(st, b)
		for _, r := range list[m.prefsTop(list, b.h-2):] {
			rows = append(rows, r.s)
		}
	}
	rows = fitRows(rows, b.w-2, b.h-2)
	top, bottom := title(st, "settings", false, b.w-2), st.FrameLine(b.w-2)
	box := []string{joint(st, "┌") + top + joint(st, "┐")}
	for _, r := range rows {
		box = append(box, joint(st, "│")+r+joint(st, "│"))
	}
	box = append(box, joint(st, "└")+bottom+joint(st, "┘"))
	return strings.Join(overlay(strings.Split(frame, "\n"), box, b.x, b.y, m.width), "\n")
}

// prefsTop — с какой строки показывать список: курсор и всё, что под ним открыто, видно.
func (m model) prefsTop(list []prefRow, h int) int {
	p := &m.prefs
	first, last := -1, 0
	for i, r := range list {
		if r.row != p.row || p.list && r.opt >= 0 && r.opt != p.opt {
			continue
		}
		if first < 0 || p.list && r.opt == p.opt {
			first = i
		}
		last = i
	}
	return max(min(first, last-h+1), 0)
}

// prefRows — весь список в окне b и всё, что в нём открыто.
func (m model) prefRows(st theme.Styles, b prefsBox) (out []prefRow) {
	w, row := b.w-2, 0
	for i, s := range prefSections {
		if i > 0 && !b.tight {
			out = append(out, prefRow{spaces(w), -1, -1})
		}
		out = append(out, prefRow{pad(" "+st.Header.Render(s.name), w), -1, -1})
		if s.name == "data" {
			out = append(out, m.prefBase(st, w)...)
		}
		for _, it := range s.items {
			out = append(out, m.prefOpen(st, it, row, w)...)
			row++
		}
	}
	return out
}

// prefBase — где база, сколько в ней файлов и сколько она занимает.
func (m model) prefBase(st theme.Styles, w int) (out []prefRow) {
	files, size, place := "…", "…", placeName(m.base)
	if over := ansi.StringWidth(place) - max(w-PrefsNameW-5, 1); over > 0 { // важнее конец пути
		place = ansi.TruncateLeft(place, over+1, "…")
	}
	if i := m.prefs.info; i.known {
		files, size = fmt.Sprint(i.files), sizeWord(i.size)
	}
	for _, x := range [][2]string{{"location", place}, {"files", files}, {"size", size}} {
		out = append(out, prefRow{pad("   "+st.Header.Render(pad(x[0], PrefsNameW))+" "+st.Row.Render(x[1]), w), -1, -1})
	}
	return out
}

// prefOpen — пункт it (i — его номер) и всё, что под ним открыто.
func (m model) prefOpen(st theme.Styles, it pref, i, w int) (out []prefRow) {
	p := &m.prefs
	add := func(s string, row, opt int) { out = append(out, prefRow{pad(s, w), row, opt}) }
	fg := func(s lipgloss.Style, text string) string { return s.Render(text) }
	cur := i == p.row
	add(m.prefItem(st, it, cur && !p.list, cur, w), i, -1)
	if !cur {
		return out
	}
	indent := strings.Repeat(" ", 5)
	if p.list {
		if it.act == actMove {
			for k, pl := range m.places() {
				note := ""
				if pl.shut {
					note = NoAccess
				}
				add(m.prefChoice(st, pl.name, note, theme.Inactive, false, k == p.opt && p.path == nil, pl.shut, w), i, k)
			}
		}
		for k, o := range it.opts {
			state := theme.Inactive
			if o.is(m.set) {
				state = theme.Active
			}
			add(m.prefChoice(st, o.name, "", state, true, k == p.opt, false, w), i, k)
		}
	}
	if f := p.word; f != nil {
		add(indent+fg(st.Row, "type "+DeleteWord+": ")+m.prefInput(st, f, w-len(indent)-len(DeleteWord)-8), i, -1)
	}
	if f := p.path; f != nil {
		add(indent+m.prefInput(st, f, w-len(indent)-2), i, -1)
	}
	if p.ask != "" && p.list { // вопрос о варианте — под списком
		add(indent+st.Chip(theme.Alert, p.ask), i, -1)
	}
	if p.leaves {
		add(indent+fg(lipgloss.NewStyle().Foreground(st.Paused), theme.GlyphError+" data will not be encrypted"), i, -1)
	}
	if m.move != nil {
		add(indent+fg(lipgloss.NewStyle().Foreground(st.Pulse(m.now).Progress), theme.Glyph(theme.Progress)+" "+m.move.label()), i, -1)
	}
	if p.note != "" {
		add(indent+fg(st.Row, p.note), i, -1)
	}
	if p.err != "" {
		for k, s := range strings.Split(lipgloss.Wrap(p.err, max(w-len(indent)-3, 1), ""), "\n") {
			mark := theme.GlyphError
			if k > 0 {
				mark = " "
			}
			add(indent+st.Error.Render(mark+" "+s), i, -1)
		}
	}
	return out
}

// prefItem — строка пункта: имя, значение, вопрос. cur — под курсором, near — на нём курсор,
// но он в списке вариантов.
func (m model) prefItem(st theme.Styles, it pref, cur, near bool, w int) string {
	value := ""
	switch {
	case it.act == actTrash && m.prefs.info.known && m.prefs.info.trashed == 0:
		value = "empty"
	case it.act == actTrash && m.prefs.info.known:
		value = sizeWord(m.prefs.info.trash)
	}
	for _, o := range it.opts {
		if o.is(m.set) {
			value = o.name
		}
	}
	name, val, mark := st.Row, st.Cursor, " "
	switch {
	case cur:
		hl := st.Highlight(theme.Inactive)
		name, val, mark = hl, hl, theme.GlyphCursor
	case near:
		name = st.Selected
	}
	nameW := min(PrefsNameW, max(w-12, lipgloss.Width(it.name)))
	line := name.Render(" "+mark+" "+pad(it.name, nameW)+" ") + val.Render(value)
	if near && m.prefs.ask != "" && !m.prefs.list {
		line += name.Render("  ") + st.Chip(theme.Alert, m.prefs.ask)
		if over := lipgloss.Width(line) - w; over > 0 { // вопрос важнее значения
			line = name.Render(" "+mark+" "+it.name+"  ") + st.Chip(theme.Alert, m.prefs.ask)
		}
	}
	if near && m.prefs.list { // раскрыт список этого пункта
		return st.Origin(line, w)
	}
	return line + name.Render(spaces(w-lipgloss.Width(line)))
}

// prefChoice — вариант: глиф, выбран ли он (mark), имя и пояснение.
func (m model) prefChoice(st theme.Styles, name, note string, state theme.State, mark, cur, dim bool, w int) string {
	text, bg, arrow := st.Row, lipgloss.NewStyle(), " "
	if state == theme.Active {
		text = st.Cursor
	}
	if dim {
		text = st.Dim
	}
	if cur {
		bg = lipgloss.NewStyle().Background(st.Tint[theme.Inactive])
		arrow = theme.GlyphCursor
		if text = st.Highlight(theme.Inactive); dim {
			text = text.Foreground(st.Gray[1])
		}
	}
	line := bg.Foreground(st.Gray[3]).Render("   " + arrow + " ")
	if mark {
		line += bg.Foreground(st.Color(state)).Render(theme.Glyph(state) + " ")
	}
	line += text.Render(name)
	if note != "" {
		line += bg.Foreground(st.Gray[1]).Render("  " + note)
	}
	return line + bg.Render(spaces(w-lipgloss.Width(line)))
}

// prefInput — поле ввода; длинное — его конец: набирают в конце.
func (m model) prefInput(st theme.Styles, f *prefField, w int) string {
	text := f.text
	if w = max(w, 2); len(text) > w-1 {
		text = append([]rune("…"), text[len(text)-w+2:]...)
	}
	return st.Cursor.Render(string(text)) + lipgloss.NewStyle().Foreground(st.Blink(m.now, f.picked)).Render(theme.GlyphCaret)
}

// prefsMouse — мышь при открытом окне: щелчок ставит курсор на пункт или вариант.
// Варианты он выбирает и раскрывает, а действия — только с клавиатуры.
func (m model) prefsMouse(msg tea.Msg) (model, tea.Cmd) {
	p := &m.prefs
	if m.move != nil || p.word != nil || p.path != nil || m.help {
		return m, nil
	}
	if w, ok := msg.(tea.MouseWheelMsg); ok && p.ask == "" {
		p.quiet()
		switch w.Button {
		case tea.MouseWheelUp:
			p.step(-1, m.places())
		case tea.MouseWheelDown:
			p.step(1, m.places())
		}
		return m, nil
	}
	c, ok := msg.(tea.MouseClickMsg)
	if !ok || c.Button != tea.MouseLeft {
		return m, nil
	}
	b := m.prefsPlace()
	x, y := c.X-b.x-1, c.Y-b.y-1
	if x < 0 || y < 0 || x >= b.w-2 || y >= b.h-2 {
		p.quiet()
		return m, nil
	}
	list := m.prefRows(m.st, b)
	if y += m.prefsTop(list, b.h-2); y >= len(list) || list[y].row < 0 {
		return m, nil
	}
	r := list[y]
	p.quiet()
	if r.opt >= 0 {
		p.opt = r.opt
		return m.prefDo(false)
	}
	shut := p.list && p.row == r.row // щелчок по раскрытому пункту закрывает его
	p.row, p.list = r.row, false
	if p.item().opts != nil && !shut {
		return m.prefDo(false)
	}
	return m, nil
}
