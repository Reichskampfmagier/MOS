package main

import (
	"errors"
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"mos/internal/theme"
)

// Окно passbase — рамка во всё окно, как у clip:
//
//	┌─ / ▏search ────────────────────────┐
//	│› ● github              until 15:42 │  строка в кармане
//	│  ○ bank                            │
//	└─ 24 items ── ↑↓ move · … ──────────┘
//
// Базы нет — вместо списка посередине сказано, почему: архив закрыт —
// оранжевым, как в lagezentrum. Строка кармана остаётся под этим.

// HelpKey — подсказка внизу, когда все подсказки строкой не влезли.
const HelpKey = "alt+h help"

// listHeight — сколько строк списка помещается в окне.
func (m model) listHeight() int { return m.height - 2 }

func (m model) View() tea.View {
	st := m.sty
	w, h := max(m.width, 20), max(m.height, 3)
	iw := w - 2
	hints := m.hints()
	bar := theme.HintLine(hints)
	fits := lipgloss.Width(bar) <= iw-lipgloss.Width(m.countLabel())-6
	var rows []string
	switch {
	case m.help && !fits:
		for _, l := range st.HintGrid(hints, iw-2) {
			rows = append(rows, " "+l)
		}
	case m.lost != nil:
		rows = m.lostRows(st, iw, h-2)
	default:
		rows = m.listRows(st, iw, h-2)
	}
	if !fits {
		bar = HelpKey
	}
	for len(rows) < h-2 {
		rows = append(rows, "")
	}
	v := tea.NewView(st.Panel(w, m.searchLine(st, iw), rows[:h-2], m.bottomLine(st, iw, bar)))
	v.AltScreen = true
	v.ReportFocus = true                    // показ окна (win+p) — событие фокуса
	v.KeyboardEnhancements = theme.Keyboard // клавиши на любой раскладке
	return v
}

func (m model) hints() (out []theme.KeyHint) {
	if m.ask {
		return []theme.KeyHint{{Key: "enter", Do: "confirm"}, {Key: "esc", Do: "cancel"}}
	}
	if m.lost == nil {
		out = append(out, theme.KeyHint{Key: "↑↓", Do: "move"}, theme.KeyHint{Key: "enter", Do: "to pocket"})
	}
	if m.held.ID != "" {
		out = append(out, theme.KeyHint{Key: "alt+x", Do: "clear pocket"})
	}
	return append(out, theme.KeyHint{Key: "esc", Do: "hide"})
}

// searchLine — нутро верхней линии рамки шириной w: поле поиска.
func (m model) searchLine(st theme.Styles, w int) string {
	caret := lipgloss.NewStyle().Foreground(st.Blink(m.now, m.picked)).Render(theme.GlyphCaret)
	field := " " + st.Header.Render("/ ") + st.Selected.Render(theme.Safe(string(m.query))) + caret
	if len(m.query) == 0 {
		field += st.Dim.Render("search")
	}
	field = ansi.Truncate(field+" ", w-2, "…")
	return st.FrameLine(1) + field + st.FrameLine(w-1-lipgloss.Width(field))
}

// lostRows — базы нет: почему — посередине, под этим строка кармана.
func (m model) lostRows(st theme.Styles, w, h int) []string {
	msg := st.Error.Render(theme.GlyphError + " " + theme.Safe(m.lost.Error()))
	switch {
	case errors.Is(m.lost, errLocked):
		msg = lipgloss.NewStyle().Foreground(st.Paused).Render(m.lost.Error())
	case errors.Is(m.lost, errNoBase) || errors.Is(m.lost, errNoPass):
		msg = st.Dim.Render(m.lost.Error())
	}
	out := make([]string, max((h-3)/2, 0))
	out = append(out, lipgloss.PlaceHorizontal(w, lipgloss.Center, ansi.Truncate(msg, w, "…")), "")
	for i := range m.rows {
		out = append(out, m.line(st, i, w))
	}
	return out
}

func (m model) listRows(st theme.Styles, w, h int) []string {
	if len(m.rows) == 0 {
		switch {
		case len(m.query) > 0:
			return []string{st.Dim.Render("  nothing found")}
		case m.opened: // ещё читается
			return nil
		}
		return []string{st.Dim.Render("  passbase is empty")}
	}
	var out []string
	for i := m.top; i < len(m.rows) && len(out) < h; i++ {
		out = append(out, m.line(st, i, w))
	}
	return out
}

// line — строка i шириной w: глиф, имя, у той, что в кармане, справа — до
// скольких она там.
func (m model) line(st theme.Styles, i, w int) string {
	r := m.rows[i]
	state, label := theme.Inactive, ""
	if r.ID == m.held.ID {
		state, label = theme.Active, "until "+m.held.Until.Format("15:04")
		if m.ask {
			label = ""
		}
	}
	chip := ""
	if m.ask && r.ID == m.held.ID {
		chip = " " + st.Chip(theme.Inactive, "clear?")
	}
	name := ansi.Truncate(theme.Safe(r.Name), max(w-6-lipgloss.Width(label)-lipgloss.Width(chip), 1), "…")
	pad := strings.Repeat(" ", max(w-5-lipgloss.Width(name)-lipgloss.Width(label)-lipgloss.Width(chip), 1))
	if i != m.sel {
		return "  " + st.Glyph(state) + " " + st.Row.Render(name) + chip + pad + st.Dim.Render(label)
	}
	inv := lipgloss.NewStyle().Foreground(st.Bg).Background(st.Inverse)
	glyph := inv
	if state != theme.Inactive {
		glyph = glyph.Foreground(st.Color(state))
	}
	return inv.Render(theme.GlyphCursor+" ") + glyph.Render(theme.Glyph(state)) + inv.Render(" "+name) + chip + inv.Render(pad+label+" ")
}

func (m model) countLabel() string {
	if len(m.query) > 0 {
		return fmt.Sprintf(" %d found ", len(m.rows))
	}
	return fmt.Sprintf(" %d items ", len(m.all))
}

// bottomLine — нутро нижней линии рамки шириной w: слева — сколько строк, по
// центру — подсказки (bar) или ошибка.
func (m model) bottomLine(st theme.Styles, w int, bar string) string {
	left := st.FrameLine(1) + st.Hint.Render(m.countLabel())
	label := " " + st.Hint.Render(bar) + " "
	if m.err != "" {
		text := theme.Safe(strings.Join(strings.Fields(m.err), " "))
		label = " " + st.Error.Render(theme.GlyphError+" failed · "+text) + " "
	}
	return left + st.FrameLabel(w-lipgloss.Width(left), label)
}
