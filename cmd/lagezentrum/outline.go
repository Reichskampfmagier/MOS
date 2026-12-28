package main

import (
	"cmp"
	"slices"
	"sort"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"mos/internal/theme"
)

// Оглавление — экран боковой панели (notepanel.go): заголовки заметки, с отступом по
// уровню. Раздел, где курсор, — на подложке и всегда виден; Enter или щелчок — к нему.
//
// У журнала строка — блок: время и заголовок, с которого он начинается, а нет его —
// первая строка текста. Остальные заголовки блока — под ним.
//
// Заголовки собирает Neovim вместе со счётом слов (title.lua): в другом потоке и после
// паузы в наборе.

// outlineItem — строка оглавления.
type outlineItem struct {
	row   int    // строка файла, с 0
	level int    // 1…6; 0 — блок журнала
	text  string // заголовок
	stamp string // время блока
}

// Виды строк от Neovim, кроме уровней заголовков.
const (
	outlineBlock = 0
	outlineHead  = 8 // заголовок, с которого начинается блок
	outlineText  = 9 // или первая строка его текста
)

// outlineCache — готовые строки для времени в виде look: заголовков бывают тысячи, а
// нужны строки каждому кадру.
type outlineCache struct {
	look stampLook
	rows []sideRow
}

// nvimOutlineMsg — оглавление файла path: «строка вид текст» по строкам.
type nvimOutlineMsg struct{ path, text string }

// parseOutline — оглавление из сообщения Neovim.
func parseOutline(text string) []outlineItem {
	out := []outlineItem{}
	for l := range strings.Lines(text) {
		f := strings.SplitN(strings.TrimSuffix(l, "\n"), " ", 3)
		if len(f) < 3 {
			continue
		}
		row, _ := strconv.Atoi(f[0])
		kind, _ := strconv.Atoi(f[1])
		switch kind {
		case outlineBlock:
			out = append(out, outlineItem{row: row, stamp: f[2]})
		case outlineHead, outlineText:
			if len(out) > 0 {
				out[len(out)-1].text = plainText(safeName(f[2]))
			}
		default:
			out = append(out, outlineItem{row: row, level: kind, text: plainText(safeName(f[2]))})
		}
	}
	return out
}

func (m model) outlineCame(msg nvimOutlineMsg) model {
	f := m.factsOf(m.relFile(msg.path))
	f.outline, f.rows = parseOutline(msg.text), outlineCache{}
	return m
}

// outlineRows — строки экрана; номер строки файла — в item.
func (m model) outlineRows() []sideRow {
	f, look := m.factsOf(m.file), m.lookOf(m.file)
	if len(f.outline) > 0 && (f.rows.rows == nil || f.rows.look != look) {
		f.rows = outlineCache{look, outlineRows(f.outline, look)}
	}
	return f.rows.rows
}

func outlineRows(list []outlineItem, look stampLook) []sideRow {
	top := slices.MinFunc(list, func(a, b outlineItem) int { return cmp.Compare(max(a.level, 1), max(b.level, 1)) }).level
	rows := make([]sideRow, len(list))
	blocks := false
	for i, x := range list {
		blocks = blocks || x.level == 0
		r := sideRow{kind: rowView, key: strconv.Itoa(i), item: i, pad: 2 + 2*(x.level-max(top, 1)), text: x.text}
		if x.level == 0 {
			r.pad, r.value = 2, look.text(x.stamp)
		} else if blocks {
			r.pad += 2 + look.w
		}
		rows[i] = r
	}
	return rows
}

// outlineNow — в каком разделе курсор текста; -1 — до первого.
func (m model) outlineNow() int {
	list := m.factsOf(m.file).outline
	return sort.Search(len(list), func(i int) bool { return list[i].row > m.row }) - 1
}

// syncOutline — экран высотой h: курсор виден; пока он не в панели — стоит на разделе, где
// курсор текста.
func (m model) syncOutline(h int) {
	s, rows := &m.panel.outline, m.outlineRows()
	if name, _, _ := m.panelNow(); len(rows) > 0 && (m.focus != focusSide || name != screenOutline) {
		s.moveTo(rows, max(m.outlineNow(), 0))
	}
	s.fit(rows, h, false)
}

// outlineGo — курсор — к заголовку или блоку строки r.
func (m model) outlineGo(r sideRow) (model, tea.Cmd) {
	x := m.factsOf(m.file).outline[r.item]
	if m.ed == nil || m.nvimDown {
		return m, nil
	}
	m.err = ""
	m.ed.lua("lagezentrum_jump(...)", x.row, x.stamp)
	m.focus = focusEditor
	return m, nil
}

func (m model) outlineKey(k string, h int) (model, tea.Cmd) {
	s, rows := &m.panel.outline, m.outlineRows()
	if len(rows) == 0 {
		return m, nil
	}
	if i := s.index(rows); !s.walk(rows, i, k, max(h-1, 1)) && k == "enter" {
		return m.outlineGo(rows[i])
	}
	return m, nil
}

// outlineView — экран: h строк по w знаков.
func (m model) outlineView(st theme.Styles, w, h int) []string {
	rows, s := m.outlineRows(), &m.panel.outline
	if m.factsOf(m.file).outline == nil {
		return nil // ещё не сосчитано
	}
	if len(rows) == 0 {
		return []string{" " + st.Dim.Render("no headings")}
	}
	cur, now := -1, m.outlineNow()
	if name, _, _ := m.panelNow(); m.focus == focusSide && name == screenOutline {
		cur = s.index(rows)
	}
	var out []string
	for i := s.top; i < len(rows) && len(out) < h; i++ {
		out = append(out, m.outlineLine(st, rows[i], w, i == cur, i == now))
	}
	return out
}

// outlineLine — строка: у блока журнала время (value) — тусклее; now — раздел с курсором.
func (m model) outlineLine(st theme.Styles, r sideRow, w int, cursor, now bool) string {
	s, dim, mark := st.List.File, st.Dim, " "
	switch {
	case cursor:
		s, mark = m.cursorStyle(st), theme.GlyphCursor
		dim = s
	case now:
		s = lipgloss.NewStyle().Foreground(st.Title).Background(st.Tint[theme.Inactive])
		dim = s.Foreground(st.Dim.GetForeground())
	}
	b := s.Render(mark + strings.Repeat(" ", r.pad-1))
	used := r.pad
	if r.value != "" {
		b += dim.Render(r.value) + s.Render("  ")
		used += ansi.StringWidth(r.value) + 2
	}
	name := ansi.Truncate(r.text, max(w-used-1, 0), "…")
	return pad(b+s.Render(name+strings.Repeat(" ", max(w-used-ansi.StringWidth(name), 0))), w)
}
