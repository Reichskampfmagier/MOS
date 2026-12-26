package main

import (
	"cmp"
	"fmt"
	"slices"
	"time"

	tea "charm.land/bubbletea/v2"

	"magicos/internal/theme"
)

// Панель графа — о том, что выбрано. Разделы — секторы: стоят на местах, название — в
// линии рамки, длинный список листается внутри своего.
//
//	summary — ничего: самые связанные, изменённые последними, где файлы без связей
//	note    — файл: где он, когда меняли, на что ссылается и кто на него
//	folder  — папка: сколько в ней связей, с какими папками, что в ней главное
//
// Щелчок или Enter на файле или папке выбирает их в графе.

const (
	GraphRoom = 60 // уже круг рядом с панелью не бывает: она — поверх
	graphTop  = 10 // сколько файлов в коротких списках
)

// Разделы.
const (
	partLinked  = "most linked"
	partChanged = "changed last"
	partAlone   = "without links"
	partOut     = "out"
	partIn      = "in"
	partWith    = "linked with"
)

// graphSide — панель: курсор и сколько строк ушло вверх в каждом разделе.
type graphSide struct {
	state sideState
	tops  map[string]int
}

// graphPart — раздел панели; без имени — сведения о выбранном, они сверху.
type graphPart struct {
	name  string
	count int // рядом с именем; 0 — не нужно
	rows  []sideRow
}

// graphSlot — что на строке экрана: строка панели row (номер среди всех), название
// раздела part или «+N more» под ним.
type graphSlot struct {
	part, row int // -1 — нет
	head      bool
	more      int
}

// Что выбирает строка панели (sideRow.name); номер — sideRow.item.
const (
	picksFile   = "file"
	picksFolder = "folder"
)

// graphList — разделы панели, собираются сверху вниз.
type graphList struct {
	g     *graph
	parts []graphPart
}

func (r *graphList) add(x sideRow) {
	p := &r.parts[len(r.parts)-1]
	p.rows = append(p.rows, x)
}

// part — начать раздел.
func (r *graphList) part(name string, count int) {
	r.parts = append(r.parts, graphPart{name: name, count: count})
}

// fact — строка «имя … значение».
func (r *graphList) fact(name, value string) {
	r.add(sideRow{kind: rowLevel, key: "fact:" + name, pad: 2, text: name, value: value})
}

// files — файлы list, справа — value.
func (r *graphList) files(list []int32, value func(i int32) string) {
	for _, i := range list {
		r.add(sideRow{kind: rowView, key: r.parts[len(r.parts)-1].name + ":" + r.g.paths[i], name: picksFile, item: int(i), pad: 2, text: r.g.names[i], value: value(i)})
	}
}

// folders — папки по убыванию counts: сектор → сколько.
func (r *graphList) folders(counts map[int32]int) {
	var list []int32
	for n := range counts {
		list = append(list, n)
	}
	slices.SortFunc(list, func(a, b int32) int { return cmp.Or(counts[b]-counts[a], int(a-b)) })
	for _, n := range list {
		dir := r.g.sectors[n].dir
		r.add(sideRow{kind: rowView, key: r.parts[len(r.parts)-1].name + ":" + dir, name: picksFolder, item: int(n), pad: 2, text: dirTitle(dir), value: fmt.Sprint(counts[n])})
	}
}

// dirTitle — папка от корня базы; сам корень — «/».
func dirTitle(dir string) string { return cmp.Or(dir, "/") }

// sideTitle — что показывает панель.
func (g *graph) sideTitle() string {
	switch {
	case g.at >= 0:
		return "note"
	case g.sector >= 0:
		return "folder"
	}
	return "summary"
}

// sideRows — строки панели подряд: по ним ходит курсор.
func (g *graph) sideRows() []sideRow {
	var rows []sideRow
	for _, p := range g.sideParts() {
		rows = append(rows, p.rows...)
	}
	return rows
}

// sideParts — разделы панели; пустых нет.
func (g *graph) sideParts() []graphPart {
	if len(g.paths) == 0 {
		return nil
	}
	r, now := &graphList{g: g}, time.Now()
	links := func(i int32) string { return fmt.Sprint(g.links(i)) }
	alone := func(i int32) bool { return g.links(i) == 0 }
	linked := func(list []int32) []int32 { // у кого связи есть: они в начале
		n, _ := slices.BinarySearchFunc(list, 0, func(i int32, _ int) int { return btoi(alone(i))*2 - 1 })
		return list[:min(n, graphTop)]
	}
	none := func(int32) string { return "" }
	switch {
	case g.at >= 0:
		i := int32(g.at)
		r.part("", 0)
		r.add(sideRow{kind: rowView, key: "name", name: picksFile, item: g.at, pad: 2, text: g.names[i]})
		r.add(sideRow{kind: rowLevel, key: "folder", name: picksFolder, item: int(g.of[i]), pad: 2, text: "folder", value: dirTitle(parentOf(g.paths[i]))})
		r.fact("links", links(i))
		r.fact("changed", factTime(g.changed[i], now))
		for _, p := range []struct {
			name string
			list []int32
		}{{partOut, g.out[i]}, {partIn, g.in[i]}} {
			list := slices.Clone(p.list)
			g.byLinks(list)
			r.part(p.name, len(list))
			r.files(list, links)
		}
	case g.sector >= 0:
		s := g.sectors[g.sector]
		inside, outside, with := 0, 0, map[int32]int{}
		for _, e := range g.edges {
			a, b := g.of[e[0]], g.of[e[1]]
			switch me := int32(g.sector); {
			case a == me && b == me:
				inside++
			case a == me:
				outside++
				with[b]++
			case b == me:
				outside++
				with[a]++
			}
		}
		r.part("", 0)
		r.add(sideRow{kind: rowView, key: "name", name: picksFolder, item: g.sector, pad: 2, text: dirTitle(s.dir)})
		r.fact("files", fmt.Sprint(len(s.files)))
		r.fact("links inside", fmt.Sprint(inside))
		r.fact("links outside", fmt.Sprint(outside))
		list := slices.Clone(s.files)
		g.byLinks(list)
		top := linked(list)
		lone := slices.DeleteFunc(slices.Clone(s.files), func(i int32) bool { return !alone(i) })
		r.part(partWith, 0)
		r.folders(with)
		r.part(partLinked, 0)
		r.files(top, links)
		r.part(partAlone, len(lone))
		r.files(lone, none)
	default:
		top, last, lone := linked(g.order), g.recent[:min(len(g.recent), graphTop)], map[int32]int{}
		for i, n := range g.of {
			if alone(int32(i)) {
				lone[n]++
			}
		}
		r.part(partLinked, 0)
		r.files(top, links)
		r.part(partChanged, 0)
		r.files(last, func(i int32) string { return factTime(g.changed[i], now) })
		r.part(partAlone, g.alone)
		r.folders(lone)
	}
	return slices.DeleteFunc(r.parts, func(p graphPart) bool { return len(p.rows) == 0 })
}

// sideSizes — сколько строк у каждого раздела, если всего их h, и есть ли место пустым
// строкам. Короткий получает всё, что просит, длинные делят остаток поровну.
func sideSizes(parts []graphPart, h int) (sizes []int, airy bool) {
	room, list := h, []int{} // list — разделы от короткого к длинному
	for i, p := range parts {
		room -= btoi(p.name != "")
		list = append(list, i)
	}
	if gaps := len(parts) + 1; room-gaps >= 3*len(parts) {
		room, airy = room-gaps, true
	}
	sizes = make([]int, len(parts))
	slices.SortStableFunc(list, func(a, b int) int {
		return cmp.Or(btoi(parts[b].name == "")-btoi(parts[a].name == ""), len(parts[a].rows)-len(parts[b].rows))
	})
	for k, i := range list {
		share := room / (len(list) - k)
		if parts[i].name == "" { // сведения видны целиком
			share = room
		}
		sizes[i] = max(min(len(parts[i].rows), share), 0)
		room -= sizes[i]
	}
	return sizes, airy
}

// sideTop — с какой строки виден раздел p, если на экране их size.
func (g *graph) sideTop(p graphPart, size int) int {
	return max(min(g.side.tops[p.name], len(p.rows)-size), 0)
}

// sideSlots — панель по строкам экрана, их h.
func (g *graph) sideSlots(parts []graphPart, h int) []graphSlot {
	sizes, airy := sideSizes(parts, h)
	none := graphSlot{part: -1, row: -1}
	var out []graphSlot
	if airy {
		out = append(out, none)
	}
	first := 0 // номер первой строки раздела среди всех
	for i, p := range parts {
		if p.name != "" {
			out = append(out, graphSlot{part: i, row: -1, head: true})
		}
		top := g.sideTop(p, sizes[i])
		for k := range sizes[i] {
			out = append(out, graphSlot{part: i, row: first + top + k})
		}
		if airy {
			out = append(out, graphSlot{part: i, row: -1, more: len(p.rows) - top - sizes[i]})
		}
		first += len(p.rows)
	}
	for len(out) < h {
		out = append(out, none)
	}
	return out[:h]
}

// graphSideRows — панель: l.h строк по l.sideW знаков.
func (m model) graphSideRows(st theme.Styles, l layout) []string {
	g := m.graph
	parts, rows := g.sideParts(), g.sideRows()
	cur := -1 // без фокуса курсора нет
	if m.focus == focusSide {
		cur = g.side.state.index(rows)
	}
	var out []string
	for _, s := range g.sideSlots(parts, l.h) {
		line := ""
		switch {
		case s.head:
			p := parts[s.part]
			line = st.FrameLine(1) + " " + st.Row.Render(p.name) + " "
			if p.count > 0 {
				line += st.Dim.Render(fmt.Sprint(p.count)) + " "
			}
			line = fillLine(st, line, l.sideW)
		case s.row >= 0:
			line = m.sideLine(st, &g.side.state, rows[s.row], l.sideW, s.row == cur)
		case s.more > 0:
			line = "  " + st.Dim.Render(fmt.Sprintf("+%d more", s.more))
		}
		out = append(out, line)
	}
	return fitRows(out, l.sideW, l.h)
}

// graphSideHeads — на каких строках экрана названия разделов: их линии входят в рамку.
func (m model) graphSideHeads(h int) []int {
	var at []int
	for y, s := range m.graph.sideSlots(m.graph.sideParts(), h) {
		if s.head {
			at = append(at, y)
		}
	}
	return at
}

// syncGraphSide — курсор панели виден в своём разделе.
func (m model) syncGraphSide() {
	g, l := m.graph, m.layout()
	if !m.graphOn() || !l.open {
		return
	}
	parts, rows := g.sideParts(), g.sideRows()
	g.side.state.moveTo(rows, g.side.state.index(rows))
	sizes, _ := sideSizes(parts, l.h)
	at := g.side.state.at
	for i, p := range parts {
		if at >= 0 && at < len(p.rows) {
			top := g.sideTop(p, sizes[i])
			g.scrollPart(p.name, max(min(top, at), at-sizes[i]+1))
		}
		at -= len(p.rows)
	}
}

func (g *graph) scrollPart(name string, top int) {
	if g.side.tops == nil {
		g.side.tops = map[string]int{}
	}
	g.side.tops[name] = top
}

// graphSideKey — клавиша в панели.
func (m model) graphSideKey(k string) (model, tea.Cmd) {
	if k == "esc" || k == "backspace" {
		m.focus = focusEditor
		return m, nil
	}
	s, rows := &m.graph.side.state, m.graph.sideRows()
	if len(rows) == 0 {
		return m, nil
	}
	i := s.index(rows)
	r := rows[i]
	if s.walk(rows, i, k, max(m.layout().h-1, 1)) {
		return m, nil
	}
	if k == "enter" {
		return m.graphSideEnter(r)
	}
	return m, nil
}

// graphSideEnter — файл или папку — выбрать в графе.
func (m model) graphSideEnter(r sideRow) (model, tea.Cmd) {
	m.graph.boot = false
	switch {
	case r.name == picksFile:
		return m.graphShow(r.item)
	case r.name == picksFolder:
		return m.graphPick(-1, r.item)
	}
	return m, nil
}

func (m model) graphSideHints() []theme.KeyHint {
	rows := m.graph.sideRows()
	h := []theme.KeyHint{{Key: "↑↓", Do: "move"}}
	if len(rows) > 0 && rows[m.graph.side.state.index(rows)].name != "" {
		h = append(h, theme.KeyHint{Key: "enter", Do: "select"})
	}
	return append(h, theme.KeyHint{Key: "esc", Do: "graph"})
}

// ——— Мышь ———

// graphSlotAt — что в панели под мышью.
func (m model) graphSlotAt(x, y int) (graphSlot, bool) {
	l := m.layout()
	if !m.graphOn() || !l.open || m.menu || m.help || x < l.sideX || x >= l.sideX+l.sideW || y < 1 || y > l.h {
		return graphSlot{}, false
	}
	return m.graph.sideSlots(m.graph.sideParts(), l.h)[y-1], true
}

func (m model) graphSideClick(ms tea.Mouse) (model, tea.Cmd) {
	s, ok := m.graphSlotAt(ms.X, ms.Y)
	if !ok || s.row < 0 {
		return m, nil
	}
	rows := m.graph.sideRows()
	m.graph.side.state.moveTo(rows, s.row)
	return m.graphSideEnter(rows[s.row])
}

// graphSideHover — мышь над панелью: курсор на строке под ней.
func (m model) graphSideHover(x, y int) {
	if m.focus != focusSide || y == m.mouseY {
		return
	}
	if s, ok := m.graphSlotAt(x, y); ok && s.row >= 0 {
		m.graph.side.state.moveTo(m.graph.sideRows(), s.row)
	}
}

// graphSideWheel — колесо листает раздел под мышью; курсор, если он там, остаётся в
// видимом.
func (m model) graphSideWheel(ms tea.Mouse) {
	s, ok := m.graphSlotAt(ms.X, ms.Y)
	if !ok || s.part < 0 {
		return
	}
	g, parts := m.graph, m.graph.sideParts()
	sizes, _ := sideSizes(parts, m.layout().h)
	p, size := parts[s.part], sizes[s.part]
	g.scrollPart(p.name, g.sideTop(p, size)+3-6*btoi(ms.Button == tea.MouseWheelUp))
	top := g.sideTop(p, size)
	g.scrollPart(p.name, top)
	first := 0
	for _, q := range parts[:s.part] {
		first += len(q.rows)
	}
	rows := g.sideRows()
	if at := g.side.state.index(rows) - first; at >= 0 && at < len(p.rows) && size > 0 {
		g.side.state.moveTo(rows, first+max(min(at, top+size-1), top))
	}
}
