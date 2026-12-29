package wifi

import (
	"image/color"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/godbus/dbus/v5"

	"mos/internal/theme"
)

// Адаптеров может быть несколько: встроенный и USB. Окно показывает один —
// при открытии самый полезный (pickDevice) — и держится за него, пока не
// выберут другой: D открывает меню, цифра выбирает сразу, Enter —
// выбранный. Один адаптер — ни меню, ни подсказки.

// devRow — адаптер в меню.
type devRow struct {
	path  dbus.ObjectPath
	name  string // wlan0
	model string
	s     status
	shown bool // его сейчас и показывает wifi
}

// maxDevs — сколько адаптеров в меню: у каждого своя цифра.
const maxDevs = 9

// devMenu — меню выбора адаптера.
type devMenu struct{ sel int }

// devRows — адаптеры и состояние каждого.
func devRows(snap snapshot) []devRow {
	var rows []devRow
	show := snap.Show
	for _, d := range snap.Devices[:min(len(snap.Devices), maxDevs)] {
		snap.Show = d.Path
		rows = append(rows, devRow{d.Path, d.Name, snap.Adapters[d.Adapter].Model, derive(snap, nil), d.Path == show})
	}
	return rows
}

// severalDevs — есть из чего выбирать.
func (m model) severalDevs() bool { return m.busErr == nil && len(m.snap.Devices) > 1 }

// openDevs — D: меню адаптеров, курсор — на показанном.
func (m model) openDevs() model {
	if !m.severalDevs() {
		return m
	}
	m.devs = &devMenu{}
	for i, r := range devRows(m.snap) {
		if r.path == m.snap.Show {
			m.devs.sel = i
		}
	}
	return m
}

// devKey — клавиша в меню адаптеров (CLAUDE.md, меню).
func (m model) devKey(k string) (tea.Model, tea.Cmd) {
	rows := devRows(m.snap)
	n := len(rows)
	switch k {
	case "esc", "d":
		m.devs = nil
	case "up", "k":
		m.devs.sel = (m.devs.sel + n - 1) % n
	case "down", "j":
		m.devs.sel = (m.devs.sel + 1) % n
	case "enter":
		return m.showDev(rows[min(m.devs.sel, n-1)].path)
	default:
		if i, err := strconv.Atoi(k); err == nil && i >= 1 && i <= n {
			return m.showDev(rows[i-1].path)
		}
	}
	return m, nil
}

// showDev — показывать адаптер path.
func (m model) showDev(path dbus.ObjectPath) (tea.Model, tea.Cmd) {
	m.devs = nil
	if path == m.snap.Show {
		return m, nil
	}
	m.snap.Show = path
	m.actErr, m.hasDiag = "", false // ошибка и показания — про прежний
	m.cursor, m.offset, m.sel = -1, 0, ""
	poll := m.pollDiag()
	return m, tea.Batch(poll, m.rescan())
}

// deviceLines — меню адаптеров шириной w:
//
//	› 1  wlan0  × off            current · Intel Wi-Fi 6 AX200
//	  2  wlan1  ● home-5g        RTL8812AU
func deviceLines(st theme.Styles, rows []devRow, cur, w int) []string {
	nameW := 0
	for _, r := range rows {
		nameW = max(nameW, nameWidth(r.name))
	}
	out := []string{line(st, []seg{{t: "  adapter", c: st.Gray[1]}}, w, false, nil)}
	for i, r := range rows {
		mark, name := " ", st.Gray[2]
		var bg color.Color
		if i == cur {
			mark, name, bg = theme.GlyphCursor, st.Gray[3], st.Tint[theme.Inactive]
		}
		state := r.s.word()
		if r.s.kind == kConnected {
			state = r.s.network
		}
		model := r.model
		if r.shown {
			model = strings.TrimSuffix("current · "+model, " · ")
		}
		out = append(out, line(st, []seg{
			{t: mark + " ", c: st.Gray[3]}, {t: strconv.Itoa(i+1) + "  ", c: st.Gray[2]}, {t: nameCell(r.name, nameW) + "  ", c: name},
			{t: r.s.glyph() + " ", c: st.Color(r.s.state())}, {t: nameCell(state, nameMax) + "  ", c: st.Gray[1]},
			{t: model, c: st.Gray[0]},
		}, w, false, bg))
	}
	return out
}
