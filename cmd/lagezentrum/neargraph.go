package main

import (
	"cmp"
	"fmt"
	"math"
	"path"
	"slices"
	"strings"
	"sync"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"mos/internal/database"
	"mos/internal/theme"
)

// Локальный граф — экран боковой панели (notepanel.go): открытый файл в центре, вокруг —
// все, с кем у него есть связь, и линии между ними самими.
//
//	      взаимные
//	кто на него     на кого он
//
// Второго круга нет, физики тоже: место видно из направления связи и имени, поэтому при
// тех же файлах граф всегда один и тот же. Связи читаются вместе с числами над текстом
// (noteweb.go). Рисуется теми же красками, что глобальный (graphink.go), картинкой;
// соседей слишком много — видны самые связанные.

// NearPicID — номера кадров локального графа, 0x10000 подряд.
const NearPicID = 0x1D0000

const (
	nearNameMin = 8    // короче имена не обрезаются
	nearTop     = 55.0 // взаимным — не больше стольких градусов в каждую сторону от верха
	nearMid     = 5.0  // радиус точки открытого файла
	nearLeast   = 2.6  // и самой маленькой из соседних
	nearHit     = 1.0  // щелчок по точке — не дальше стольких высот строки
)

// nearFile — сосед.
type nearFile struct {
	path    string
	out, in bool // на него ссылаются, он ссылается
	links   int  // сколько связей у него всего
}

// nearPlace — кто где: номера показанных соседей, их места в пикселях и сколько не
// показано. Последнее место — у открытого файла.
type nearPlace struct {
	files []int
	at    []vec
	more  int
}

// places — места соседей на картинке кадра f.
func (f nearFrame) places() nearPlace {
	var p nearPlace
	if f.web == nil {
		return p
	}
	list := f.web.near
	w, h := float64(f.cols*f.cw), float64(f.rows*f.ch)
	mid := vec{w / 2, h / 2}
	rx := max(w/2-float64(f.nameChars()*f.cw)/2, w/5)
	ry := max(h/2-1.9*float64(f.ch), h/5)
	top := 0.0
	for _, g := range []struct {
		out, in bool
		most    int
	}{{true, true, max(f.cols/4, 2)}, {true, false, max(f.rows*2/3, 3)}, {false, true, max(f.rows*2/3, 3)}} {
		var ids []int
		for i, x := range list {
			if x.out == g.out && x.in == g.in {
				ids = append(ids, i)
			}
		}
		if len(ids) > g.most {
			p.more += len(ids) - g.most
			slices.SortStableFunc(ids, func(a, b int) int { return cmp.Compare(list[b].links, list[a].links) })
			ids = ids[:g.most]
			slices.Sort(ids) // list — по алфавиту
		}
		if len(ids) == 0 {
			continue
		}
		from, to := top, 180.0
		if g.out && g.in {
			top = min(20+12*float64(len(ids)), nearTop)
			from, to = -top, top
		}
		for n, i := range ids {
			a := from + (to-from)*(float64(n)+0.5)/float64(len(ids))
			if !g.out {
				a = -a // слева, сверху вниз
			}
			q := polar(a, 1)
			p.files, p.at = append(p.files, i), append(p.at, vec{mid.x + q.x*rx, mid.y + q.y*ry})
		}
	}
	p.at = append(p.at, mid)
	return p
}

// nearFrame — кадр: номер картинки, место в клетках и всё, от чего он зависит.
type nearFrame struct {
	id                 uint32
	cols, rows, cw, ch int
	path               string
	web                *noteWeb
	at                 string // выбранный сосед
	look               graphLook
}

func (f nearFrame) same() nearFrame { f.id = 0; return f }

// nameChars — самое длинное имя.
func (f nearFrame) nameChars() int { return min(max(f.cols/3, nearNameMin), GraphChar) }

// nearGraph — картинка локального графа у терминала.
type nearGraph struct {
	shown, pending nearFrame
	next           uint32
	art            *graphNames
}

// nearName — имя файла p на графе.
func nearName(p string) string {
	name := path.Base(p)
	if t, ok := typeOf(name); ok && len(name) > len(t.ext) {
		name = name[:len(name)-len(t.ext)]
	}
	return safeName(name)
}

// ——— Связи ———

// nearOf — соседи файла p: links — на кого ссылается каждый файл базы, out — он сам.
func nearOf(p string, out map[string]bool, links map[string][]string) (near []nearFile, edges [][2]int) {
	all := map[string]*nearFile{}
	get := func(q string) *nearFile {
		if all[q] == nil {
			all[q] = &nearFile{path: q}
		}
		return all[q]
	}
	for q := range out {
		get(q).out = true
	}
	for q, to := range links {
		if q != p && slices.Contains(to, p) {
			get(q).in = true
		}
	}
	for q, to := range links { // связи считаются у всех: по ним видно, кто важнее
		if x := all[q]; x != nil {
			x.links += len(to)
		}
		for _, t := range to {
			if x := all[t]; x != nil {
				x.links++
			}
		}
	}
	for _, x := range all {
		near = append(near, *x)
	}
	slices.SortFunc(near, func(a, b nearFile) int {
		return cmp.Or(database.CompareText(nearName(a.path), nearName(b.path)), cmp.Compare(a.path, b.path))
	})
	at := map[string]int{}
	for i, x := range near {
		at[x.path] = i
	}
	for i, x := range near {
		for _, t := range links[x.path] {
			if j, ok := at[t]; ok && i != j && !(j < i && slices.Contains(links[t], x.path)) { // взаимные — одной линией
				edges = append(edges, [2]int{i, j})
			}
		}
	}
	return near, edges
}

// ——— Кадр ———

// wantNear — какой кадр нужен; ok — false: графа на экране нет или рисовать нечего.
func (m model) wantNear() (nearFrame, bool) {
	l := m.layout()
	if !m.panelOn() || !l.open || l.small || !m.ready || m.cw <= 0 || m.ch <= 0 {
		return nearFrame{}, false
	}
	_, h, ok := m.screenPlace(screenGraph)
	web := m.factsOf(m.doc()).links
	if !ok || web == nil {
		return nearFrame{}, false
	}
	st := m.painted().st // под окном настроек граф тускнеет вместе со всем
	f := nearFrame{cols: min(l.sideW, theme.PlaceholderMax), rows: min(h, theme.PlaceholderMax), cw: m.cw, ch: m.ch, path: m.doc(), web: web, look: lookFor(&st)}
	if len(web.near) == 0 || f.places().more > 0 {
		f.rows-- // под графом — слово
	}
	if name, _, _ := m.panelNow(); m.focus == focusSide && name == screenGraph {
		f.at = m.panel.near
	}
	return f, true
}

// syncNear — граф на экране: показать новый кадр, если он нужен.
func (m model) syncNear() tea.Cmd {
	g := m.nearPic
	if !m.open {
		old := g.shown
		g.shown, g.pending = nearFrame{}, nearFrame{}
		return dropPic(old.id)
	}
	want, ok := m.wantNear()
	if !ok || g.pending.id != 0 || want == g.shown.same() {
		return nil
	}
	over := g.shown.id != 0 && g.shown.cols == want.cols && g.shown.rows == want.rows && g.shown.cw == want.cw && g.shown.ch == want.ch
	if want.id = g.shown.id; !over {
		g.next = (g.next + 1) & 0xFFFF
		want.id = NearPicID + g.next
	}
	g.pending = want
	names := g.art
	return func() tea.Msg {
		png := drawNear(want, names)
		if over { // того же размера — поверх прежнего
			return tea.Raw(nearPayload{g, want, theme.ImageRedraw(want.id, png)})()
		}
		return tea.Raw(nearPayload{g, want, theme.ImageVirtual(want.id, want.cols, want.rows, png)})()
	}
}

// nearPayload — кадр для терминала (tea.Raw): вернулся в Update — уже там.
type nearPayload struct {
	g   *nearGraph
	f   nearFrame
	seq string
}

func (p nearPayload) String() string { return p.seq }

// nearDrawn — кадр у терминала: показать его, прежний убрать.
func (m model) nearDrawn(msg tea.RawMsg) tea.Cmd {
	p, ok := msg.Msg.(nearPayload)
	g := m.nearPic
	switch {
	case !ok || p.g != g:
		return nil
	case p.f != g.pending: // пока рисовался, базу закрыли
		return dropPic(p.f.id)
	}
	old := g.shown
	if g.shown, g.pending = p.f, (nearFrame{}); old.id == p.f.id {
		return nil
	}
	return dropFrame(graphFrame{id: old.id}, GraphDrop)
}

func dropPic(id uint32) tea.Cmd { return dropFrame(graphFrame{id: id}, 0) }

// forget — картинки больше не нужны терминалу (выход).
func (g *nearGraph) forget() string {
	s := ""
	for _, f := range []nearFrame{g.shown, g.pending} {
		if f.id != 0 {
			s += theme.DeleteImage(f.id)
		}
	}
	return s
}

var nearDraw sync.Mutex // кадр рисуется один за раз: нарисованные имена — общие

// drawNear — кадр f (PNG).
func drawNear(f nearFrame, names *graphNames) []byte {
	nearDraw.Lock()
	defer nearDraw.Unlock()
	pal := f.look.palette()
	flat := f.look.flat(pal)
	k := &ink{pix: make([]uint8, f.cols*f.cw*f.rows*f.ch), w: f.cols * f.cw, h: f.rows * f.ch, flat: &flat}
	c, u, p := f.look.inks(), float64(f.ch)/graphLine, f.places()
	mid := len(p.at) - 1
	spot := map[int]int{} // сосед → его место
	sel := -1
	for n, i := range p.files {
		spot[i] = n
		if f.web.near[i].path == f.at {
			sel = n
		}
	}
	thin := max(u, 1)
	for _, e := range f.web.edges {
		a, okA := spot[e[0]]
		b, okB := spot[e[1]]
		if okA && okB {
			tone := c.line
			if a == sel || b == sel {
				tone = c.label
			}
			k.line(p.at[a], p.at[b], tone, thin, 0)
		}
	}
	for n := range p.files {
		if n != sel {
			k.line(p.at[mid], p.at[n], uint8(float64(c.text)*0.5), thin, 0)
		}
	}
	if sel >= 0 {
		k.line(p.at[mid], p.at[sel], c.text, 1.6*thin, 0)
	}
	dots := make([]graphDot, len(p.at))
	for n := range p.at {
		file, links := f.path, 0
		if n != mid {
			x := f.web.near[p.files[n]]
			file, links = x.path, x.links
		}
		t, _ := typeOf(file)
		s := graphDot{hue: typeHue(t.kind), shade: 1, c: c.text, r: max(dotLeast+dotGrow*math.Log2(float64(links+1)), nearLeast) * u}
		if n == mid {
			s.c, s.r = c.top, nearMid*u
		}
		if hasIcon(t.kind) {
			s.icon = names.icon(t.kind, f.cw, f.ch)
		}
		dots[n] = s
		k.halo(p.at[n], s, 1.6*u)
	}
	for n, s := range dots {
		k.dot(p.at[n], s)
	}
	for _, l := range f.names(p, dots, sel, names) {
		k.label(l, names)
	}
	return k.png(pal)
}

// names — подписи: выбранного и открытого — всегда, остальных — пока влезают, от самых
// связанных. Имя — над точкой верхней половины и под точкой нижней.
func (f nearFrame) names(p nearPlace, dots []graphDot, sel int, names *graphNames) []graphLabel {
	c, w, h := f.look.inks(), float64(f.cols*f.cw), float64(f.rows*f.ch)
	mid, px := len(p.at)-1, max(int(math.Round(float64(f.ch)*graphUsual)), 6)
	order := make([]int, 0, len(p.at))
	for n := range p.files {
		if n != sel {
			order = append(order, n)
		}
	}
	slices.SortStableFunc(order, func(a, b int) int {
		return cmp.Compare(f.web.near[p.files[b]].links, f.web.near[p.files[a]].links)
	})
	order = append([]int{mid}, order...)
	if sel >= 0 {
		order = append([]int{sel}, order...)
	}
	var out []graphLabel
	for _, n := range order {
		file, chars := f.path, f.nameChars()
		if n != mid {
			file = f.web.near[p.files[n]].path
		}
		l := graphLabel{node: int32(n), of: -1, px: px, c: c.text, plate: 0, part: 0.8}
		switch n {
		case sel:
			l.c, l.plate, l.part, l.bold, chars = 0, c.top, 1, true, f.cols-2
		case mid:
			l.c, l.bold = c.top, true
		}
		l.text = ansi.Truncate(nearName(file), chars, "…")
		at, r := p.at[n], dots[n].r
		if s := dots[n].icon; s != nil {
			r = float64(s.Rect.Dy()) / 2
		}
		r += 2 * float64(f.ch) / graphLine
		pad := 3 * float64(f.ch) / graphLine
		x := min(max(at.x-l.wide(names)/2-pad, 0), max(w-l.wide(names)-2*pad, 0))
		up, down := at.y-r-float64(px), at.y+r
		tries := []float64{down, up}
		if at.y < h/2-1 {
			tries = []float64{up, down}
		}
		for _, y := range tries {
			t := l.put(x, y, pad, names)
			free := y >= 0 && t.y1 <= h && !slices.ContainsFunc(out, func(o graphLabel) bool { return t.clash(o, 0) })
			for i, q := range p.at { // чужие точки под именем не прячутся
				free = free && (i == n || q.x < t.x0 || q.x > t.x1 || q.y < t.y0-2 || q.y > t.y1+2)
			}
			if free || n == sel && y == tries[1] {
				out = append(out, t)
				break
			}
		}
	}
	return out
}

// ——— Клавиши и мышь ———

// nearSpots — места соседей на экране графа, в пикселях от его угла.
func (m model) nearSpots() (nearFrame, nearPlace) {
	f, ok := m.wantNear()
	if !ok {
		return f, nearPlace{}
	}
	return f, f.places()
}

// syncNearAt — выбранный сосед есть на графе; нет — самый связанный.
func (m model) syncNearAt() {
	f, p := m.nearSpots()
	if len(p.files) == 0 {
		m.panel.near = ""
		return
	}
	best := p.files[0]
	for _, i := range p.files {
		if x := f.web.near[i]; x.path == m.panel.near {
			return
		} else if x.links > f.web.near[best].links {
			best = i
		}
	}
	m.panel.near = f.web.near[best].path
}

func (m model) nearGraphKey(k string) (model, tea.Cmd) {
	switch k {
	case "enter", "ctrl+enter":
		return m.nearOpen(m.panel.near, k == "ctrl+enter")
	case "ctrl+z":
		if m.ed != nil {
			m.ed.input("<C-z>")
		}
		return m, nil
	}
	to, ok := map[string]vec{"up": {0, -1}, "down": {0, 1}, "left": {-1, 0}, "right": {1, 0}}[k]
	f, p := m.nearSpots()
	now := slices.IndexFunc(p.files, func(i int) bool { return f.web.near[i].path == m.panel.near })
	if !ok || now < 0 {
		return m, nil
	}
	best, next := math.Inf(1), -1
	for n := range p.files {
		d := vec{p.at[n].x - p.at[now].x, p.at[n].y - p.at[now].y}
		along, across := d.x*to.x+d.y*to.y, math.Abs(d.x*to.y+d.y*to.x)
		if far := along + 2*across; along > 1 && far < best {
			best, next = far, n
		}
	}
	if next >= 0 {
		m.panel.near = f.web.near[p.files[next]].path
	}
	return m, nil
}

// nearOpen — открыть соседа: здесь или в новой вкладке; Ctrl+Z вернёт, как по ссылке.
func (m model) nearOpen(p string, new bool) (model, tea.Cmd) {
	if p == "" || m.ed == nil || m.nvimDown {
		return m, nil
	}
	m.err = ""
	if _, ok := typeOf(p); !ok {
		m.err = safeName(path.Base(p)) + ": can't open"
		return m, nil
	}
	return m.goTo(visit{from: m.doc(), to: p}, "", new) // links.go
}

// nearUnder — сосед под мышью; "" — его там нет. y — от верха экрана графа.
func (m model) nearUnder(x, y int) string {
	f, p := m.nearSpots()
	at := vec{(float64(x-m.layout().sideX) + 0.5) * float64(f.cw), (float64(y) + 0.5) * float64(f.ch)}
	best, found := nearHit*float64(f.ch), ""
	for n, i := range p.files {
		// Имя — над точкой или под ней: клетки там — тоже её.
		if dy := math.Abs(p.at[n].y - at.y); dy <= 1.6*float64(f.ch) {
			if far := math.Hypot(p.at[n].x-at.x, dy); far < best {
				best, found = far, f.web.near[i].path
			}
		}
	}
	return found
}

// ——— Вид ———

// nearRows — экран: h строк по w знаков.
func (m model) nearRows(st theme.Styles, w, h int) []string {
	word := func(s string) string { return lipgloss.PlaceHorizontal(w, lipgloss.Center, st.Dim.Render(s)) }
	if m.ready && (m.cw <= 0 || m.ch <= 0) {
		return append(make([]string, h/2), word("no graphics in this terminal"))
	}
	f, p := m.nearSpots()
	g := m.nearPic.shown
	rows := make([]string, h)
	if g.id != 0 {
		for i := range min(g.rows, h) {
			rows[i] = theme.PlaceholderRow(g.id, i, min(g.cols, w)) + strings.Repeat(" ", max(w-g.cols, 0))
		}
	}
	switch {
	case f.web == nil:
	case len(f.web.near) == 0:
		rows[h-1] = word("no links")
	case p.more > 0:
		rows[h-1] = word(fmt.Sprintf("+%d more", p.more))
	}
	return rows
}

func nearHints() []theme.KeyHint {
	return []theme.KeyHint{{Key: "↑↓←→", Do: "move"}, {Key: "enter", Do: "open"}, {Key: "ctrl+enter", Do: "new tab"}}
}
