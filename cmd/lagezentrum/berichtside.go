package main

import (
	tea "charm.land/bubbletea/v2"

	"magicos/internal/theme"
)

// Боковое меню журнала (bericht.go): как у таблицы (side.go), но настроек две —
// в каком виде время и чем разделены блоки.
//
//	▾ time
//	    ● time
//	    ○ date time
//	    ○ date
//	▾ separator
//	    ○ gap
//	    ● line
//
// Они лежат в свойствах самого файла и меняют только вид: в тексте всегда полные
// дата и время. Меняет их Neovim (bericht.lua) — история отмены общая с текстом.
// В двойной вкладке меню нет: мало места. В read оно только показывает.

// BerichtSideW — ширина меню журнала, пока её не меняли: настроек в нём две.
const BerichtSideW = 30

// Вид времени и разделители — как пишутся в файле.
const (
	stampTime     = "time"
	stampDateTime = "date time"
	stampDate     = "date"

	sepGap  = "gap"
	sepLine = "line"
)

// Разделы; они же — имена свойств.
const (
	sideTime = "time"
	sideSep  = "separator"
)

var berichtChoices = []struct {
	name string
	list []string
}{
	{sideTime, []string{stampTime, stampDateTime, stampDate}},
	{sideSep, []string{sepGap, sepLine}},
}

// berichtFile — журнал: настройки и его меню.
type berichtFile struct {
	time, sep string
	side      sideState
}

// value — что выбрано в разделе.
func (b *berichtFile) value(section string) string {
	if section == sideTime {
		return b.time
	}
	return b.sep
}

// nvimPropsMsg — настройки журнала path, как они в тексте.
type nvimPropsMsg struct{ path, time, sep string }

// berichtProps — настройки пришли: файл открыли или их сменили.
func (m model) berichtProps(msg nvimPropsMsg) model {
	b := m.berichtOf(m.relFile(msg.path))
	b.time, b.sep = msg.time, msg.sep
	return m
}

// berichtOf — журнал p; ещё не открывали — с настройками по умолчанию и меню, как
// в прошлый раз.
func (m model) berichtOf(p string) *berichtFile {
	if b := m.berichts[p]; b != nil {
		return b
	}
	b := &berichtFile{time: stampTime, sep: sepLine, side: sideState{open: map[string]bool{}}}
	s, ok := m.tree.tables[p]
	if !ok {
		s.Open = []string{sideTime, sideSep}
	}
	for _, k := range s.Open {
		b.side.open[k] = true
	}
	m.berichts[p] = b
	return b
}

// shownBericht — журнал с меню: он один на вкладке; nil — нет.
func (m model) shownBericht() *berichtFile {
	if !m.open || m.split || !isBericht(m.file) || m.table() != "" || m.graphOn() {
		return nil
	}
	return m.berichts[m.file]
}

// syncBericht — у журнала на экране есть меню, и курсор в нём виден.
func (m model) syncBericht() {
	if isBericht(m.file) {
		m.berichtOf(m.file)
	}
	if b := m.shownBericht(); b != nil {
		b.side.fit(b.rows(), m.layout().h, false)
	}
}

// rows — строки меню.
func (b *berichtFile) rows() []sideRow {
	var rows []sideRow
	for _, c := range berichtChoices {
		open, now := b.side.open[c.name], b.value(c.name)
		r := sideRow{kind: rowSection, key: c.name, name: c.name, pad: 1, fold: true, open: open, text: c.name}
		if !open {
			r.value = now
		}
		rows = append(rows, r)
		if !open {
			continue
		}
		for _, x := range c.list {
			rows = append(rows, sideRow{kind: rowView, key: c.name + ":" + x, name: x, col: c.name, depth: 1, pad: 5, dots: true, dot: onOff(x == now), text: x})
		}
	}
	return rows
}

// berichtKey — клавиша в меню.
func (m model) berichtKey(b *berichtFile, k string) (model, tea.Cmd) {
	s, rows := &b.side, b.rows()
	i := s.index(rows)
	r := rows[i]
	if s.walk(rows, i, k, max(m.layout().h-1, 1)) {
		return m, nil
	}
	switch k {
	case "esc", "backspace":
		m.focus = focusEditor
	case "left":
		if r.fold && r.open {
			return m.berichtFold(b, r.key, false)
		}
		s.moveTo(rows, s.parent(rows, i))
	case "right":
		if r.fold && !r.open {
			return m.berichtFold(b, r.key, true)
		}
	case "enter":
		return m.berichtEnter(b, r)
	case "ctrl+z", "ctrl+shift+z":
		if m.set.Write && m.ed != nil && !m.nvimDown && !m.inConflict() {
			m.ed.input(map[string]string{"ctrl+z": "<C-z>", "ctrl+shift+z": "<C-S-Z>"}[k])
		}
	}
	return m, nil
}

// berichtEnter — раздел раскрыть, пункт выбрать; меню остаётся.
func (m model) berichtEnter(b *berichtFile, r sideRow) (model, tea.Cmd) {
	if r.fold {
		return m.berichtFold(b, r.key, !r.open)
	}
	if !m.set.Write || r.dot == theme.Active || m.ed == nil || m.nvimDown || m.inConflict() {
		return m, nil
	}
	m.err = ""
	if !m.ed.lua("lagezentrum_prop(...)", r.col, r.name) {
		m.err = "nvim: " + errLost.Error()
	}
	return m, nil
}

// berichtFold — раскрыть раздел или свернуть; запоминается, как у таблиц.
func (m model) berichtFold(b *berichtFile, key string, open bool) (model, tea.Cmd) {
	b.side.open[key] = open
	if m.tree.tables == nil {
		return m, nil
	}
	var s savedTable
	for _, c := range berichtChoices {
		if b.side.open[c.name] {
			s.Open = append(s.Open, c.name)
		}
	}
	m.tree.tables[m.file] = s
	return m, m.saveTree()
}

func (m model) berichtHints(b *berichtFile) []theme.KeyHint {
	h := []theme.KeyHint{{Key: "↑↓", Do: "move"}, {Key: "←→", Do: "fold"}}
	rows := b.rows()
	switch r := rows[b.side.index(rows)]; {
	case r.fold:
		h = append(h, theme.KeyHint{Key: "enter", Do: "fold"})
	case m.set.Write:
		h = append(h, theme.KeyHint{Key: "enter", Do: "pick"})
	}
	if m.set.Write {
		h = append(h, theme.KeyHint{Key: "ctrl+z", Do: "undo"}, theme.KeyHint{Key: "ctrl+shift+z", Do: "redo"})
	}
	return append(h, theme.KeyHint{Key: "esc", Do: "text"})
}

// ——— Мышь ———

// berichtRowAt — строка меню под мышью.
func (m model) berichtRowAt(b *berichtFile, x, y int) (rows []sideRow, i int, ok bool) {
	l := m.layout()
	rows, i = b.rows(), b.side.top+y-1
	return rows, i, l.open && x >= l.sideX && x < l.sideX+l.sideW && y >= 1 && y <= l.h && i < len(rows)
}

func (m model) berichtClick(b *berichtFile, ms tea.Mouse) (model, tea.Cmd) {
	rows, i, ok := m.berichtRowAt(b, ms.X, ms.Y)
	if !ok {
		return m, nil
	}
	b.side.moveTo(rows, i)
	return m.berichtEnter(b, rows[i])
}

// berichtHover — мышь над меню: курсор на строке под ней.
func (m model) berichtHover(b *berichtFile, x, y int) {
	if m.focus != focusSide || y == m.mouseY {
		return
	}
	if rows, i, ok := m.berichtRowAt(b, x, y); ok {
		b.side.moveTo(rows, i)
	}
}

// ——— Вид времени ———

// stampLook — время у колонки текста: ширина и вид; w 0 — в ней не журнал.
type stampLook struct {
	w      int
	format string
}

// lookOf — каким время хочет быть у файла p.
func (m model) lookOf(p string) stampLook {
	if !isBericht(p) {
		return stampLook{}
	}
	format := stampTime
	if b := m.berichts[p]; b != nil {
		format = b.time
	}
	return stampLook{map[string]int{stampTime: 5, stampDateTime: 16, stampDate: 10}[format], format}
}

// sepOf — чем разделены блоки в колонке k.
func (m model) sepOf(k int) string {
	p := m.file
	if m.split {
		p = m.halfFile(k)
	}
	if b := m.berichts[p]; b != nil {
		return b.sep
	}
	return sepLine
}

// narrow — в тесноте: у даты со временем — только время, у даты — без года.
func (s stampLook) narrow() stampLook {
	s.w = min(s.w, StampW)
	return s
}

// fit — s там, где тексту и времени вместе достаётся room знаков.
func (s stampLook) fit(room int) stampLook {
	if room-s.tight() < StampWideMin {
		return s.narrow()
	}
	return s
}

// lead — место слева от текста с обычными зазорами, tight — в тесноте.
func (s stampLook) lead() int  { return 1 + s.w + StampGap }
func (s stampLook) tight() int { return s.w + 2 }

// text — время stamp («2026-12-26 10:42» или noStamp) шириной s.w.
func (s stampLook) text(stamp string) string {
	if len(stamp) == 16 {
		switch {
		case s.format == stampDate && s.w < 10:
			return stamp[5:10]
		case s.format == stampDate:
			return stamp[:10]
		case s.w < 16:
			return stamp[11:]
		}
		return stamp
	}
	return pad("", s.w-len(stamp)) + stamp
}
