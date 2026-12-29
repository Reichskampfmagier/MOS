package main

import (
	"slices"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"mos/internal/theme"
)

// Колонки раздела: имя, размер, ФС, метка, точка монтирования (или почему
// смонтировать нельзя).
func cells(r row) [5]string {
	d := r.dev
	mp := r.note
	if ms := d.mounts(); len(ms) > 0 {
		mp = ms[0]
		if len(ms) > 1 {
			mp += " +" + strconv.Itoa(len(ms)-1)
		}
	}
	name := strings.Repeat("  ", max(r.depth-1, 0)) + d.Name // разделы — без отступа, вложенные (LUKS) — с отступом
	c := [5]string{name, humanSize(d.Size), str(d.FSType), str(d.Label), mp}
	for i := range c {
		c[i] = theme.Safe(c[i])
	}
	return c
}

// layout — что показать под списком и сколько строк остаётся ему самому. В
// низком терминале строка с вопросом важнее итога, итог важнее подсказок.
func (m model) layout() (list int, showStatus, showHint bool) {
	text, _ := m.statusLine()
	if m.height <= 0 {
		return max(len(m.rows), 1), text != "", true
	}
	free := m.height - 1 // одна строка списка — всегда
	if showStatus = text != "" && free > 0; showStatus {
		free--
	}
	if showHint = free > 0; showHint {
		free--
	}
	return 1 + free, showStatus, showHint
}

// scroll — видимое окно списка вслед за курсором.
func (m *model) scroll() {
	n, _, _ := m.layout()
	m.top = min(max(m.top, m.cursor-n+1), max(m.cursor, 0), max(len(m.rows)-n, 0))
}

// statusLine — строка под списком: что идёт, чем кончилось, что не так.
func (m model) statusLine() (string, theme.State) {
	if m.leaving {
		return "closing when done…", theme.Progress
	}
	r, ok := m.selected()
	if ok {
		if j := m.job(r); j != nil {
			return j.verb(), theme.Progress
		}
	}
	for _, j := range m.jobs {
		// Запертое устройство из списка уже исчезло, а диск ещё извлекается.
		if !slices.ContainsFunc(m.rows, func(r row) bool { return m.job(r) == j }) {
			return j.verb(), theme.Progress
		}
	}
	if m.status.text != "" {
		return m.status.text, m.status.state
	}
	return m.listErr, theme.Error
}

// hints — подсказки клавиш для того, что сейчас на экране.
func (m model) hints() []theme.KeyHint {
	switch {
	case m.leaving:
		return []theme.KeyHint{{Key: "esc", Do: "stay"}, {Key: "ctrl+c", Do: "close now"}}
	case m.confirm.act != actNone:
		return []theme.KeyHint{{Key: "enter", Do: "confirm"}, {Key: "esc", Do: "cancel"}}
	}
	hints := []theme.KeyHint{{Key: "↑↓", Do: "move"}}
	if r, ok := m.selected(); ok {
		if m.can(r, actToggle) {
			do := "mount"
			if r.dev.mounted() {
				do = "unmount"
			}
			hints = append(hints, theme.KeyHint{Key: "f", Do: do})
		}
		if m.can(r, actEject) {
			hints = append(hints, theme.KeyHint{Key: "x", Do: "eject"})
		}
	}
	return append(hints, theme.KeyHint{Key: "q", Do: "quit"})
}

func (m model) View() tea.View {
	text := "" // пустой кадр — меню стирается
	if !m.quit {
		text = m.render()
	}
	v := tea.NewView(text)
	v.KeyboardEnhancements = theme.Keyboard // клавиши на любой раскладке
	v.ReportFocus = true                    // итог — уведомлением, если окно не в фокусе
	return v
}

func (m model) render() string {
	st := m.st.Pulse(m.now)
	w := m.width
	if w <= 0 {
		w = 80
	}
	var out []string
	add := func(s string) { out = append(out, ansi.Truncate(s, w, "…")) }

	n, showStatus, showHint := m.layout()
	hints := m.hints()
	bar, fits := theme.HintBar(hints, w-2)
	if !fits && (m.leaving || m.confirm.act != actNone) {
		// h сняла бы вопрос — вместо «h help» строка, сколько влезет.
		bar, fits = theme.HintLine(hints), true
	}

	switch {
	case m.help && !fits:
		for i, r := range st.HintGrid(hints, w-2) {
			if i < n {
				add("  " + r)
			}
		}
	case len(m.rows) == 0:
		add("  " + st.Dim.Render("nothing to mount"))
	default:
		m.listRows(st, w, n, add)
	}
	if showStatus {
		text, state := m.statusLine()
		s := st.Dim
		switch state {
		case theme.Busy, theme.Error, theme.Progress:
			s = lipgloss.NewStyle().Foreground(st.Color(state))
		}
		add("  " + s.Render(theme.Safe(text)))
	}
	if showHint {
		add("  " + st.Hint.Render(bar))
	}
	return strings.Join(out, "\n") + theme.GapIn(m.height, len(out)) // окно чуть выше низа терминала
}

// listRows — строки списка, n штук начиная с верхней видимой. Фон под
// курсором — от края до края (theme.RowW).
func (m model) listRows(st theme.Styles, w, n int, add func(string)) {
	// Ширина колонок — по самой широкой ячейке.
	var colW [5]int
	for _, r := range m.rows {
		for i, c := range cells(r) {
			colW[i] = max(colW[i], lipgloss.Width(c))
		}
	}
	for i := m.top; i < min(m.top+n, len(m.rows)); i++ {
		r := m.rows[i]
		state := m.state(r)
		var cols []string
		for j, c := range cells(r) {
			pad := strings.Repeat(" ", colW[j]-lipgloss.Width(c))
			if j == 1 { // размер — по правому краю
				c, pad = pad, c
			}
			cols = append(cols, c+pad)
		}
		text := strings.Join(cols, "  ")
		if i != m.cursor {
			add("  " + st.Glyph(state) + " " + st.Row.Render(strings.TrimRight(text, " ")))
			continue
		}

		chip, question := "", m.confirm.path == r.dev.Path
		if question {
			// mount? — зелёный (станет активным), unmount? и eject? —
			// оранжевые (запустят процесс). Берём m.st: вопрос не мигает.
			q, c := "mount?", theme.Active
			switch {
			case m.confirm.act == actEject:
				q, c = "eject?", theme.Progress
			case m.confirm.mounted():
				q, c = "unmount?", theme.Progress
			}
			chip = " " + m.st.Chip(c, q)
			// Вопрос виден всегда: место под него отнимается у строки.
			room := w - 5 - lipgloss.Width(chip) // курсор, глиф и поля
			if room < 1 {
				add(st.RowOn(state, st.Cursor.Render(theme.GlyphCursor)+strings.TrimPrefix(chip, " "), min(w, theme.RowW)))
				continue
			}
			text = ansi.Truncate(text, room, "…")
		} else if users := m.users[r.dev.Path]; len(users) > 0 && state == theme.Busy {
			chip = " " + m.st.Chip(theme.Busy, "busy · "+theme.Safe(strings.Join(users, ", ")))
		}
		hl := st.Highlight(state)
		add(st.RowOn(state, st.Cursor.Render(theme.GlyphCursor)+hl.Render(" ")+st.GlyphOn(state)+hl.Render(" "+text+" ")+chip, min(w, theme.RowW)))
	}
}
