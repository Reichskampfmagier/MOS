package main

import (
	"fmt"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"mos/internal/theme"
)

// WindowTitle — заголовок окна. Без имени файла: заголовки окон видны
// Sway и панелям.
const WindowTitle = "Lagezentrum"

// View — кадр.
func (m model) View() tea.View {
	if m.logoShown() { // экраны с логотипом чёрные при любой внутренней теме (logo.go)
		m.st = entrySt
	}
	v := tea.NewView(m.render())
	v.AltScreen = true                      // полноэкранная: в базе задерживаешься
	v.KeyboardEnhancements = theme.Keyboard // протокол kitty: Ctrl+H — не Backspace, клавиши на любой раскладке
	v.MouseMode = tea.MouseModeAllMotion    // и движение без кнопки: фокус идёт за мышью
	v.WindowTitle = WindowTitle
	v.ReportFocus = true // уход фокуса из окна — автосохранение (BlurMsg)
	v.Cursor = m.cursor()
	v.BackgroundColor = m.st.Bg // фон темы — во всём окне, вместе с полями терминала; при выходе — его цвет
	return v
}

// cursor — курсор терминала там, где курсор Neovim, и его вида: блок в
// normal, черта в insert. Не мигает: мигание в MOS — перерисовка, а
// не атрибут терминала. Фокус не в редакторе, поверх меню или подсказки,
// Neovim занят — курсора нет.
func (m model) cursor() *tea.Cursor {
	l := m.layout()
	s := m.scr
	if l.small || m.prefs.open || m.focus != focusEditor || m.menu || m.format.open || m.insert != nil || m.bset != nil || m.panel.win || m.help || m.stamp != nil || m.noteOn() != nil || s == nil || s.busy || (m.file == "" && !s.cmdLineOn()) {
		return nil
	}
	var c *tea.Cursor
	if cl, ok := s.cmdActive(); ok { // в командной строке — в нижней линии
		_, x := s.cmdLine(m.st, cl, l.editW)
		c = tea.NewCursor(l.editX+x, l.h+1)
	} else {
		if s.row < 0 || s.row >= l.h || s.col < l.gridX || s.col >= l.gridX+l.textW {
			return nil
		}
		row, col := m.headCell(l, s.row, s.col-l.gridX)
		c = tea.NewCursor(l.textX+min(col, l.textW-1), 1+row)
	}
	c.Blink = false
	switch s.cursorShape() {
	case "vertical":
		c.Shape = tea.CursorBar
	case "horizontal":
		c.Shape = tea.CursorUnderline
	}
	return c
}

// render — весь кадр.
func (m model) render() string {
	if m.width <= 0 || m.height <= 0 {
		return ""
	}
	st := m.st
	l := m.layout()
	if l.small {
		return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center,
			lipgloss.JoinVertical(lipgloss.Center,
				st.Row.Render("window too small"),
				st.Dim.Render(fmt.Sprintf("needs %d×%d", MinW, MinH))))
	}
	if !m.open {
		switch {
		case m.locked:
			return m.lockedView(st) // нет доступа к архиву (closed.go)
		case m.setup.shown:
			return m.setupView(st) // экран первого входа (setup.go)
		}
		return "" // база ещё не проверена: экран пуст, ничего не мелькает
	}
	if m.prefs.open {
		p := m.painted()
		return m.prefsOver(p.frame(p.st, p.layout())) + "\n" + m.hintRow(st) // prefview.go
	}
	return m.frame(st, l) + "\n" + m.hintRow(st)
}

// frame — рамка с содержимым: дерево слева, через границу — редактор.
func (m model) frame(st theme.Styles, l layout) string {
	tree := m.treeRows(st, l)
	edit := m.editorRows(st, l)
	var b strings.Builder
	top, bottom := m.topLine(st, l), m.bottomLine(st, l)
	if l.two && !m.help { // линия между двумя файлами входит в рамку
		top = lineJoint(st, top, "┬", l.sep-1)
		if _, ok := m.scr.cmdActive(); !ok {
			bottom = lineJoint(st, bottom, "┴", l.sep-1)
		}
	}
	begin, edge := -1, -1 // строки, где из границы слева выходит и в границу справа упирается окно свойств
	if m.panel.win && !m.help {
		if m.scr == nil || !m.scr.cmdLineOn() {
			bottom, begin, edge = m.winJoints(st, l, bottom) // propwin.go
		}
	}
	rules := []int{} // линии над заголовком таблицы и под ним входят в рамку, а линии столбцов — в них и в нижнюю
	if t := m.drawnTable(); t != nil {
		rules = []int{tableHead - 3, tableHead - 1}
		at := t.seps(l.editW)
		for i := range at {
			at[i].x += l.editX - 1
		}
		if m.scr == nil || !m.scr.cmdLineOn() {
			if t.foot || t.lines()-t.top >= t.body(l.h) { // строки доходят до низа
				bottom = m.tableCross(st, bottom, "┴", at)
			}
		}
	}
	if s := m.drawnSheet(); s != nil {
		var at []sepAt
		if rules, at = s.sheetJoints(l.editX - 1); m.scr == nil || !m.scr.cmdLineOn() {
			bottom = m.tableCross(st, bottom, "┴", at)
		}
	}
	var side []string
	heads := []int{} // названия разделов панели графа и низа панели заметки — тоже в линиях рамки
	if l.open {      // боковое меню: рядом с таблицей или поверх её края (side.go)
		side = m.sideRows(st, l)
		name, foot := "", st.FrameLine(l.sideW)
		if t := m.shownTable(); t != nil {
			name, _ = m.sideTitle(st, t, l.sideW) // siderow.go
		} else if m.panelOn() {
			name = m.panelTitle(st, false, l.sideW) // notepanel.go
			if p := m.panelPlace(l.h); p.one {
				foot = m.panelTitle(st, true, l.sideW)
			} else {
				heads = []int{p.line}
			}
		} else {
			name = title(st, m.graph.sideTitle(), m.focus == focusSide, l.sideW)
			heads = m.graphSideHeads(l.h) // graphside.go
		}
		left := l.sideX - 1 - l.editX
		if l.tree {
			left += l.treeW + 1
		}
		cut := func(s, j, line string) string {
			return ansi.Truncate(s, left, "") + m.barJoint(st, j, m.dragSide) + line
		}
		top = cut(top, "┬", name)
		bottom = cut(bottom, "┴", foot)
		for i := range edit {
			if l.over { // иначе редактор и так ровно до панели
				edit[i] = ansi.Truncate(edit[i], l.sideX-1-l.editX, "")
			}
		}
	}
	b.WriteString(joint(st, "┌") + top + joint(st, "┐") + "\n")
	bar := func(i int, s, cross string, lit bool) string {
		if slices.Contains(rules, i) {
			return m.barJoint(st, cross, lit)
		}
		return s
	}
	first := func(i int, s string, lit bool) string { // граница слева от редактора
		if i == begin {
			return m.barJoint(st, "├", lit)
		}
		return s
	}
	for i := range l.h {
		if l.tree {
			b.WriteString(joint(st, "│"))
		} else {
			b.WriteString(first(i, bar(i, joint(st, "│"), "├", false), false))
		}
		if l.tree {
			b.WriteString(tree[i] + first(i, bar(i, m.borderBar(st), "├", m.drag), m.drag))
		}
		if l.open {
			left, right := bar(i, m.sideBar(st), "┤", m.dragSide), "│"
			if slices.Contains(heads, i) {
				left, right = m.barJoint(st, "├", m.dragSide), "┤"
			}
			if i == edge {
				left = edgeJoint(st, left)
			}
			b.WriteString(edit[i] + left + side[i] + joint(st, right) + "\n")
			continue
		}
		right := bar(i, joint(st, "│"), "┤", false)
		if i == edge {
			right = edgeJoint(st, right)
		}
		b.WriteString(edit[i] + right + "\n")
	}
	b.WriteString(joint(st, "└") + bottom + joint(st, "┘"))
	return b.String()
}

// borderBar — граница между деревом и редактором; пока её тянут — ярче.
func (m model) borderBar(st theme.Styles) string {
	if m.drag {
		return ansi.Style{}.ForegroundColor(st.Gray[2]).Styled("│")
	}
	return joint(st, "│")
}

// barJoint — стык границы между панелями с линией рамки; lit — границу тянут, и
// он такой же яркий, как она.
func (m model) barJoint(st theme.Styles, j string, lit bool) string {
	if lit {
		return m.tableJoint(st, j, true)
	}
	return joint(st, j)
}

// topLine — нутро верхней линии: над деревом — его подпись (у дерева с
// фокусом — тёмным по светлому, как в map), над редактором — вкладки.
func (m model) topLine(st theme.Styles, l layout) string {
	tabs, _ := m.tabsLine(st, l.editW) // tabs.go
	if !l.tree {
		return tabs
	}
	return m.treeTitle(st, l.treeW) + m.barJoint(st, "┬", m.drag) + tabs
}

// bottomLine — нутро нижней линии: под деревом — выделенное, под текстом — режим и
// раздел, где курсор, у правого края текста — сколько пройдено; ещё правее не
// бывает ничего, кроме сообщения Neovim или ошибки, которым не хватило места. Открыта
// командная строка — она на всю ширину под редактором (cmdview.go).
func (m model) bottomLine(st theme.Styles, l layout) string {
	var tree string
	if l.tree {
		tree = items(st, nil, m.treeCounts(st), l.treeW) + m.barJoint(st, "┴", m.drag)
	}
	if m.scr != nil {
		if c, ok := m.scr.cmdActive(); ok {
			line, _ := m.scr.cmdLine(st, c, l.editW)
			return tree + line
		}
	}
	left, right := m.statusItems(st)
	from, to := m.axis(l)-1, l.editW-1
	if m.onText() {
		p := l
		if l.two {
			p = l.on(1)
		}
		to = min(p.textX+p.textW-l.editX+1, to)
	}
	return tree + itemsAt(st, left, right, l.editW, from, to)
}

// onText — на экране текст, а не таблица, граф или доска.
func (m model) onText() bool { return m.file != "" && !m.drawn() && m.scr != nil }

// SectionMax — длиннее раздел в нижней линии обрезается.
const SectionMax = 40

// statusItems — подписи нижней линии: слева — режим и раздел, справа — сообщение
// (если влезает в строку), ошибка, сколько пройдено.
func (m model) statusItems(st theme.Styles) (left, right []string) {
	switch {
	case m.table() != "":
		left = m.tableItems(st)
	case m.sheet() != "":
		left = m.sheetItems(st)
	case m.graphOn():
		left = m.graphItems(st)
	case m.board() != "":
		left = m.boardItems(st)
	default:
		mode := "—"
		if m.scr != nil {
			mode = m.modeLabel()
		}
		left = []string{" " + lipgloss.NewStyle().Foreground(st.Bright).Render(mode) + " "}
		if m.archived() {
			left = append(left, " "+st.Row.Render("archive")+" ")
		}
		if m.onText() && m.section != "" {
			left = append(left, " "+st.Row.Render(ansi.Truncate(plainText(safeName(m.section)), SectionMax, "…"))+" ")
		}
	}
	if msg, ok := m.msgInLine(st, left); ok {
		return left, []string{msg}
	}
	if m.onText() && m.pos[0] > 0 && m.part >= 0 {
		right = []string{" " + st.Row.Render(fmt.Sprintf("%d %%", m.part)) + " "}
	}
	if m.inConflict() {
		right = append([]string{" " + st.Chip(theme.Paused, "changed on disk") + " "}, right...)
	}
	if m.err != "" {
		right = append([]string{" " + st.Error.Render(theme.GlyphError+" "+m.err) + " "}, right...)
	}
	return left, right
}

// msgInLine — сообщение Neovim для нижней линии, если оно одно, в одну
// строку и влезает справа от подписей left; иначе оно — окошком.
func (m model) msgInLine(st theme.Styles, left []string) (string, bool) {
	if m.scr == nil {
		return "", false
	}
	msg, ok := m.scr.msgItem(st)
	if !ok {
		return "", false
	}
	used := 1 + len(left) - 1 // линия слева и «─» между подписями
	for _, s := range left {
		used += lipgloss.Width(s)
	}
	return msg, used+1+lipgloss.Width(msg)+1 <= m.layout().editW
}

// modeWord — режим Neovim (mode_change) коротким словом.
// word — режим Neovim словом (modeWord), select — по слову Neovim
// (nvimSelectMsg).
func (s *screen) word() string {
	if w := modeWord(s.mode); w != "visual" || !s.selecting {
		return w
	}
	return "select"
}

func modeWord(mode string) string {
	switch {
	case mode == "":
		return "—"
	case strings.Contains(mode, "select"):
		return "select"
	case strings.HasPrefix(mode, "insert"):
		return "insert"
	case strings.HasPrefix(mode, "replace"):
		return "replace"
	case strings.HasPrefix(mode, "visual"):
		return "visual"
	case strings.HasPrefix(mode, "cmdline"):
		return "command"
	case mode == "terminal":
		return "terminal"
	}
	return "normal" // normal, operator и служебные (more, showmatch…)
}

// editorRows — редактор: l.h строк по l.editW знаков — экран Neovim
// колонкой посередине (layout.go).
// Поверх — меню Alt+V или подсказки сеткой. Файла нет — серое «no file».
func (m model) editorRows(st theme.Styles, l layout) []string {
	var rows []string
	if m.help {
		rows = append([]string{""}, st.HintGrid(m.hints(), l.editW-2)...)
		for i := range rows {
			rows[i] = " " + rows[i]
		}
		rows = fitRows(rows, l.editW, l.h)
	} else if m.table() != "" {
		rows = m.tableRows(st, l) // tableview.go
	} else if m.sheet() != "" {
		rows = m.sheetRows(st, l) // sheettab.go
	} else if m.graphOn() {
		rows = m.graphRows(st, l) // graph.go
	} else if p, a := m.boardSeen(); p != "" && !l.two {
		rows = m.boardRows(st, p, a) // board.go
	} else if m.scr != nil && (m.file != "" || l.two) {
		rows = make([]string, l.h)
		x := l.editX
		for k := range 1 + btoi(l.two) { // у двойной вкладки две колонки
			p := l.on(k)
			before, n := "", p.textX-x
			if k == 1 {
				before, n = spaces(l.sep-x)+joint(st, "│"), p.textX-l.sep-1
			}
			if name, a := m.boardSeen(); l.two && name != "" && name == m.paneFile(k) { // эта половина — доска
				for i, r := range m.boardRows(st, name, a) {
					rows[i] += before + r
				}
				x = a.x + a.w
				continue
			}
			text := m.scr.part(p).rows(p.textW, l.h)
			m.drawHeads(p, text)                    // крупные заголовки (heads.go)
			m.drawTitle(st, p, m.paneFile(k), text) // название и факты (title.go)
			m.drawNotes(st, p, text)                // таблицы (notetableview.go)
			blocks := m.scr.blocks(p, !l.two || p.textX == l.textX)
			drawBlocks(st, p, text, blocks, m.sepOf(k) == sepLine) // журнал (bericht.go)
			left := before + spaces(n)
			for i := range rows {
				if blocks != nil {
					left = before + stampSide(st, n, p.look, blocks[i])
				}
				rows[i] += left + text[i]
			}
			x = p.textX + p.textW
		}
		right := spaces(l.editX + l.editW - x)
		for i := range rows {
			rows[i] += right
		}
	} else {
		body := lipgloss.Place(l.editW, l.h, lipgloss.Center, lipgloss.Center, st.Header.Render("no file"))
		rows = fitRows(strings.Split(body, "\n"), l.editW, l.h)
	}
	if !m.help {
		left, _ := m.statusItems(st)
		_, inLine := m.msgInLine(st, left)
		rows = m.cmdOverlays(st, l, rows, inLine)
	}
	if l.two && !m.help {
		for k, p := range l.panes { // у двойной вкладки — над своей половиной
			if m.conflicts[m.halfFile(k)] {
				rows = overlay(rows, m.conflictBox(st), p.x-l.editX, 0, l.editW)
			}
		}
	} else if m.inConflict() && !m.help {
		rows = overlay(rows, m.conflictBox(st), 1, 0, l.editW) // conflict.go
	}
	if !m.help {
		rows = m.stampOverlay(st, l, rows) // berichttime.go
	}
	if m.format.open && !m.help {
		rows = m.formatOverlay(st, l, rows) // format.go
	}
	if !m.help {
		rows = m.boardOverlay(st, l, rows) // boardkeys.go
	}
	if m.insert != nil && !m.help {
		rows = m.insertOverlay(st, l, rows) // insert.go
	}
	if m.bset != nil && !m.help {
		box, x, y, _ := m.setBox(st, l)
		rows = overlay(rows, box, x, y, l.editW) // fileset.go
	}
	if m.panel.win && !m.help {
		rows = m.winOverlay(st, l, rows) // propwin.go
	}
	if m.menu {
		rows = overlay(rows, m.menuBox(st), 1, 0, l.editW)
	}
	return rows
}

// title — подпись панели в линии рамки шириной w; у панели с фокусом —
// тёмным по светлому, как текущая вкладка.
func title(st theme.Styles, name string, focused bool, w int) string {
	cur := -1
	if focused {
		cur = 0
	}
	return fillLine(st, st.FrameLine(1)+st.TabRow([]theme.Tab{{Name: name}}, cur), w)
}

// joint — знак рамки цветом рамки: стык ┬ ┴ или вертикальная линия.
func joint(st theme.Styles, r string) string {
	return ansi.Style{}.ForegroundColor(st.Line).Styled(r)
}

// lineJoint — стык r в столбце at линии рамки s; там подпись — линия под
// неё просто уходит.
func lineJoint(st theme.Styles, s, r string, at int) string {
	if ansi.Strip(ansi.Cut(s, at, at+1)) != "─" {
		return s
	}
	return ansi.Cut(s, 0, at) + joint(st, r) + ansi.TruncateLeft(s, at+1, "")
}

// fillLine — s, добитая линией рамки до ширины w (длинная — обрезается).
func fillLine(st theme.Styles, s string, w int) string {
	if lipgloss.Width(s) > w {
		return ansi.Truncate(s, w, "")
	}
	return s + st.FrameLine(w-lipgloss.Width(s))
}

// pad — s, добитая пробелами до ширины w (длинная — обрезается).
func pad(s string, w int) string {
	s = ansi.Truncate(s, w, "")
	return s + strings.Repeat(" ", max(w-lipgloss.Width(s), 0))
}

// fitRows — ровно h строк ширины w.
func fitRows(rows []string, w, h int) []string {
	out := make([]string, h)
	for i := range out {
		if i < len(rows) {
			out[i] = pad(rows[i], w)
		} else {
			out[i] = strings.Repeat(" ", w)
		}
	}
	return out
}

// overlay кладёт box поверх rows ширины w: левый верхний угол — в знаке x
// строки y. Что не влезло — обрезается.
func overlay(rows, box []string, x, y, w int) []string {
	out := append([]string(nil), rows...)
	for i, b := range box {
		r := y + i
		if r < 0 || r >= len(out) {
			continue
		}
		base := out[r]
		bw := min(lipgloss.Width(b), max(w-x, 0))
		out[r] = ansi.Truncate(base, x, "") + ansi.Truncate(b, bw, "") + ansi.TruncateLeft(base, x+bw, "")
	}
	return out
}

// items — линия рамки шириной w: left — слева, right — справа, через «─».
func items(st theme.Styles, left, right []string, w int) string {
	return itemsAt(st, left, right, w, 1, w-1)
}

// itemsAt — то же, но подписи — в столбцах [from, to). Между ними не влезают —
// расходятся до краёв линии; и так тесно — убираются последние из left, кроме первой,
// потом последние из right.
func itemsAt(st theme.Styles, left, right []string, w, from, to int) string {
	join := func(it []string) string {
		var b string
		for i, s := range it {
			if i > 0 {
				b += st.FrameLine(1)
			}
			b += s
		}
		return b
	}
	for {
		l, r := join(left), join(right)
		lw, rw := lipgloss.Width(l), lipgloss.Width(r)
		need := lw + rw + btoi(rw > 0)
		if from+need > to {
			to = w - 1
		}
		if from+need > to {
			from = max(min(from, to-need), 1)
		}
		if from+need <= to || len(right) == 0 && len(left) <= 1 {
			return fillLine(st, st.FrameLine(from)+l+st.FrameLine(max(to-from-lw-rw, 0))+r+st.FrameLine(max(w-to, 0)), w)
		}
		if len(left) > 1 {
			left = left[:len(left)-1]
		} else {
			right = right[:len(right)-1]
		}
	}
}
