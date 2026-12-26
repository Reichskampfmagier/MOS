package main

import (
	"fmt"
	"math"
	"slices"

	"github.com/charmbracelet/x/ansi"
)

// Подписи графа: числа колец, папки снаружи кольца, имена файлов, легенда. Место каждой
// ищется среди занятых: первыми встают числа колец и папки, потом имена — от самых
// связанных. Считается от центра круга, а не от окна: круг двигают — имена не мелькают.

const (
	GraphChar = 28 // длиннее имя обрезается

	graphBig    = 0.95 // высота букв в строках: у главных имён и папок
	graphUsual  = 0.85 // у остальных
	graphSmall  = 0.75 // у чисел колец и легенды
	graphNamed  = 60   // столько файлов пробует получить имя; ближе — больше
	graphChiefs = 15   // у скольких из них буквы крупные
	graphKnown  = 3    // у кого связей не больше, тот без имени; ближе — и он
	dirNamed    = 400  // сколько файлов выбранной папки пробует получить имя

	rimSide = 26.0 // от кольца папок до их имён сбоку
	rimTop  = 34.0 // сверху и снизу
	rimLess = 6    // папке осталось бы меньше знаков — она без имени
)

// noNode — подпись, по которой не щёлкают; у файла node — он сам, у сектора n —
// sectorNode(n).
const noNode = math.MinInt32

func sectorNode(n int) int32 { return int32(-1 - n) }

// graphLabel — подпись: место в пикселях и вид.
type graphLabel struct {
	node           int32
	x0, y0, x1, y1 float64
	text, tail     string // tail — тусклее, через пробел
	px             int
	bold           bool
	c, more        uint8 // краска букв и хвоста
	plate          uint8 // подложка
	part           float64
	name           bool // имя файла: во время запуска оно ждёт его
	of             int32
}

func shortName(s string) string { return ansi.Truncate(s, GraphChar, "…") }

func textW(s string) float64 { return float64(ansi.StringWidth(s)) }

// label — нарисовать подпись l.
func (k *ink) label(l graphLabel, names *graphNames) {
	x, y := int(math.Round(l.x0)), int(math.Round(l.y0))
	if l.x1 < 0 || l.y1 < 0 || x > k.w || y > k.h {
		return
	}
	pad := int(math.Round(l.x1-l.x0-l.wide(names))) / 2
	if l.part > 0 {
		k.box(x, y, int(math.Round(l.x1)), int(math.Round(l.y1)), l.plate, l.part)
	}
	k.mask(x+pad, y, names.pic(l.text, l.px, l.bold), l.c)
	if l.tail != "" {
		k.mask(x+pad+int((textW(l.text)+1)*names.charW(l.px)), y, names.pic(l.tail, l.px, false), l.more)
	}
}

// wide — ширина букв подписи.
func (l graphLabel) wide(names *graphNames) float64 {
	n := textW(l.text)
	if l.tail != "" {
		n += 1 + textW(l.tail)
	}
	return n * names.charW(l.px)
}

// put — поставить подпись углом в x, y; pad — поля по бокам.
func (l graphLabel) put(x, y, pad float64, names *graphNames) graphLabel {
	l.x0, l.y0, l.x1, l.y1 = x, y, x+l.wide(names)+2*pad, y+float64(l.px)
	return l
}

func (f graphFrame) px(rows float64) int { return max(int(math.Round(float64(f.ch)*rows)), 6) }

// clash — подписи l и o мешают друг другу; gap — просвет между ними.
func (l graphLabel) clash(o graphLabel, gap float64) bool {
	return l.x0 < o.x1+gap && o.x0 < l.x1+gap && l.y0 < o.y1 && o.y0 < l.y1
}

// labels — все подписи кадра f на картинке.
func (f graphFrame) labels(d *graphData, names *graphNames) []graphLabel {
	key := f.same()
	key.over, key.view.x, key.view.y, key.late, key.day = -1, 0, 0, 0, 0
	if key != names.labelKey || names.labelPos != &d.pos[0] {
		names.labels = f.placeAll(d, names)
		names.labelKey, names.labelPos = key, &d.pos[0]
	}
	out := slices.Clone(names.labels)
	if f.late > 0 { // у тех, кого ещё нет, нет и имён
		on := int32(len(d.rank) - f.late)
		out = slices.DeleteFunc(out, func(l graphLabel) bool {
			return l.name && d.rank[l.node] >= on || l.of >= 0 && d.sectors[l.of].last >= on
		})
	}
	if f.over >= 0 && f.over != f.at && !f.hides(d, int32(f.over)) { // под мышью — имя всегда
		c := f.look.inks()
		if l, ok := f.nameSpot(d, names, int32(f.over), graphLabel{px: f.px(graphUsual), c: c.top, plate: c.plate, part: 1}, math.Inf(1)); ok {
			out = slices.DeleteFunc(out, func(o graphLabel) bool { return o.name && (o.node == l.node || l.clash(o, 0)) })
			out = append(out, l)
		}
	}
	o := f.place(vec{})
	for i := range out {
		l := &out[i]
		l.x0, l.x1, l.y0, l.y1 = l.x0+o.x, l.x1+o.x, l.y0+o.y, l.y1+o.y
	}
	return out
}

// placeAll — места всех подписей от центра круга; кроме имени под мышью.
func (f graphFrame) placeAll(d *graphData, names *graphNames) []graphLabel {
	c, z, u := f.look.inks(), f.view.zoom, f.unit()
	g := &names.grid
	if least := 4 * float64(f.ch); names.gridPos != &d.pos[0] || g.zoom != z || g.least != least {
		g.fill(d.pos, z, least)
		names.gridPos = &d.pos[0]
	}
	g.clear()
	ring := func(r float64, text string) {
		l := graphLabel{node: noNode, of: -1, text: text, px: f.px(graphSmall), c: c.label, part: 1}
		l = l.put(-l.wide(names)/2-4*u, -r*z-float64(l.px)/2, 4*u, names)
		if g.free(l, 0) {
			g.hold(l)
		}
	}
	ring(0, "most links")
	ring(dialAlone, "no links")
	for n := 1; n <= d.most; n *= 2 {
		ring(dialRadius(n, d.most), fmt.Sprint(n))
	}
	f.rimNames(d, names)

	try := func(list []int32, look func(n int, i int32) (graphLabel, float64)) {
		for n, i := range list {
			l, most := look(n, i)
			if l, ok := f.nameSpot(d, names, i, l, most); ok {
				g.hold(l)
			}
		}
	}
	usual, big := f.px(graphUsual), f.px(graphBig)
	switch near := f.near(); {
	case f.at >= 0:
		if l, ok := f.nameSpot(d, names, int32(f.at), graphLabel{px: big, bold: true, plate: c.top, part: 1}, math.Inf(1)); ok {
			g.hold(l)
		}
		around := d.around(int32(f.at))
		d.byLinks(around)
		try(around[:min(len(around), dirNamed)], func(int, int32) (graphLabel, float64) { return graphLabel{px: usual, c: c.text, part: 0.8}, 24 })
	case f.sector >= 0:
		list := slices.Clone(d.sectors[f.sector].files)
		d.byLinks(list)
		try(list[:min(len(list), dirNamed)], func(int, int32) (graphLabel, float64) { return graphLabel{px: usual, c: c.text, part: 0.8}, 9.5 })
	default:
		most := int(math.Min(graphNamed*near*near, float64(len(d.order))))
		list := d.order[:most]
		for len(list) > 0 && float64(d.links(list[len(list)-1])) <= graphKnown/near {
			list = list[:len(list)-1]
		}
		try(list, func(n int, _ int32) (graphLabel, float64) {
			if n < graphChiefs {
				return graphLabel{px: big, c: c.text, part: 0.8}, 10.5
			}
			return graphLabel{px: usual, c: c.label, part: 0.8}, 6
		})
	}
	return g.labels
}

// nameSpot — где рядом с точкой i встанет её имя видом l: там, где оно закрывает
// меньше точек, но не хуже most. Бесконечность — поставить в любом случае.
func (f graphFrame) nameSpot(d *graphData, names *graphNames, i int32, l graphLabel, most float64) (graphLabel, bool) {
	charW := names.charW(l.px)
	g, dots, z := &names.grid, f.dots(d, names), f.view.zoom
	l.node, l.name, l.of, l.text = i, true, -1, d.short[i]
	x, y := d.pos[i].x*z, d.pos[i].y*z
	r := dots.radius(i)
	if s := dots.of(i, false); s.icon != nil {
		r = float64(s.icon.Rect.Dx()) / 2
	}
	r += 3 * dots.unit
	pad := 3 * dots.unit
	w, h := d.wide[i]*charW+2*pad, float64(l.px)
	force := math.IsInf(most, 1)
	left, right := float64(btoi(x < 0)), float64(btoi(x >= 0)) // имя — прочь от центра
	best, at := math.Inf(1), graphLabel{}
	for n, q := range [2]float64{r, r + 6*dots.unit} {
		far := 1.2 * float64(n)
		for _, s := range [...]struct{ dx, dy, cost float64 }{
			{q, -h / 2, left}, {-q - w, -h / 2, right},
			{q * 0.8, -h/2 - q*0.55, 1.6}, {q * 0.8, -h/2 + q*0.55, 1.6},
			{-w - q*0.8, -h/2 - q*0.55, 1.6}, {-w - q*0.8, -h/2 + q*0.55, 1.6},
			{-w / 2, -q - h + 2, 2.4}, {-w / 2, q - 2, 2.4},
			{q / 2, -h - q/2, 2.8}, {q / 2, q / 2, 2.8}, {-w - q/2, -h - q/2, 2.8}, {-w - q/2, q / 2, 2.8},
		} {
			p := l
			p.x0, p.y0, p.x1, p.y1 = x+s.dx, y+s.dy, x+s.dx+w, y+s.dy+h
			cost := s.cost + far
			if free := g.free(p, 0); !force && (!free || max(math.Hypot(p.x0, p.y0), math.Hypot(p.x1, p.y0), math.Hypot(p.x0, p.y1), math.Hypot(p.x1, p.y1)) > dialRim*z-6*dots.unit) {
				continue
			} else if !free {
				cost += 40
			}
			if cost >= best || cost > most {
				continue
			}
			if cost += g.covers(p, i, d, dots, min(best, most)-cost); cost < best {
				best, at = cost, p
			}
		}
	}
	return at, best <= most && at.x1 > at.x0
}

// rimNames — имена папок снаружи кольца; первыми — папки корня и большие, остальным —
// где осталось место.
func (f graphFrame) rimNames(d *graphData, names *graphNames) {
	type rim struct {
		l     graphLabel
		deg   float64
		files int
	}
	c := f.look.inks()
	var list []rim
	for n := 0; n < len(d.sectors); {
		from, files := n, 0
		root := d.sectors[n].root
		for ; n < len(d.sectors) && d.sectors[n].root == root; n++ {
			files += len(d.sectors[n].files)
		}
		if root == "" {
			continue // файлы корня базы: папки нет — нет и имени
		}
		l := graphLabel{node: noNode, of: int32(from), text: shortName(safeName(root)), px: f.px(graphBig), bold: true, c: c.text, more: c.label, tail: fmt.Sprint(files)}
		if n-from == 1 && d.sectors[from].dir == root {
			l.node = sectorNode(from)
			if f.sector == from {
				l.c = c.top
			}
			list = append(list, rim{l, (d.sectors[from].from + d.sectors[from].to) / 2, files + len(d.paths)})
			continue
		}
		list = append(list, rim{l, d.sectors[from].from + 0.5, files + len(d.paths)})
		for i := from; i < n; i++ {
			s := d.sectors[i]
			if s.dir == root {
				continue
			}
			l := graphLabel{node: sectorNode(i), of: int32(i), text: shortName(s.name()), px: f.px(graphUsual), c: c.label, more: c.label, tail: fmt.Sprint(len(s.files))}
			if f.sector == i {
				l.c = c.top
			}
			list = append(list, rim{l, (s.from + s.to) / 2, len(s.files)})
		}
	}
	slices.SortStableFunc(list, func(a, b rim) int { return b.files - a.files })
	z, u := f.view.zoom, f.unit()
	w, h := float64(f.cols*f.cw)/2, float64(f.rows*f.ch)/2
	if f.near() > 1 { // ближе — окно им не граница
		w, h = math.Inf(1), math.Inf(1)
	}
	for _, r := range list {
		l, cw := r.l, names.charW(r.l.px)
		side, out := polar(r.deg, 1).x, rimSide
		if math.Abs(side) <= 0.3 {
			out = rimTop
		}
		p := polar(r.deg, dialRim*z+out*u)
		room := 2 * w
		if math.Abs(side) > 0.3 {
			room = w - math.Abs(p.x)
		}
		if chars := (room - 4*u) / cw; chars < textW(l.text)+1+textW(l.tail) {
			fit := int(chars - 1 - textW(l.tail))
			if fit < rimLess {
				continue
			}
			l.text = ansi.Truncate(l.text, fit, "…")
		}
		x := p.x
		switch {
		case side < -0.3:
			x -= l.wide(names)
		case side <= 0.3:
			x -= l.wide(names) / 2
		}
		step := float64(l.px) / 2
		for _, s := range [...]float64{0, 1, -1, 2, -2, 3, -3, 4, -4} { // тесно — чуть выше или ниже
			l = l.put(x, p.y-step+s*step, 0, names)
			close := math.Hypot(min(max(0, l.x0), l.x1), min(max(0, l.y0), l.y1)) < dialRim*z+(tickGap+tickMost)*u
			if !close && l.y0 >= -h && l.y1 <= h && names.grid.free(l, 1.5*cw) {
				names.grid.hold(l)
				break
			}
		}
	}
}

// drawLegend — что значат чёрточки и кружок: внизу слева, если круг целиком и там пусто.
func (f graphFrame) drawLegend(k *ink, labels []graphLabel, names *graphNames) {
	if f.near() > 1 {
		return
	}
	c, u, px := f.look.inks(), f.unit(), f.px(graphSmall)
	words := []string{"changed today", "this week", "this month", "no links"}
	row := float64(px) * 1.25
	box := graphLabel{x0: 0, y0: float64(k.h) - row*float64(len(words)) - 6*u, y1: float64(k.h)}
	box.x1 = 38*u + textW(words[0])*names.charW(px)
	mid := f.place(vec{})
	if math.Hypot(box.x1-mid.x, box.y0-mid.y) < dialRim*f.view.zoom+(tickGap+tickMost+4)*u || box.x1 > mid.x ||
		slices.ContainsFunc(labels, func(l graphLabel) bool { return box.clash(l, 8*u) }) {
		return
	}
	for i, s := range words {
		y := box.y0 + row*(float64(i)+0.5)
		if i < len(words)-1 {
			long := ticks[i].long * u / 2
			k.line(vec{24 * u, y - long}, vec{24 * u, y + long}, c.tickInk(i), 2*u, 0)
		} else {
			k.dot(vec{24 * u, y}, graphDot{r: 2.6 * u, c: c.label, hue: -1, empty: true})
		}
		k.mask(int(38*u), int(y-float64(px)/2), names.pic(s, px, false), c.label)
	}
}

// dotGrid — точки и занятые подписями места по клеткам: соседей не искать перебором.
type dotGrid struct {
	side   float64
	x, y   float64 // угол первой клетки
	w, h   int
	zoom   float64
	least  float64
	from   []int32 // точки клетки i — dots[from[i]:from[i+1]]
	dots   []int32
	last   []int32    // последняя подпись клетки в links; 0 — нет
	links  [][2]int32 // подпись и предыдущая запись той же клетки
	labels []graphLabel
}

const gridMost = 256 // клеток в ряду

// clear — подписей ещё нет.
func (g *dotGrid) clear() {
	clear(g.last)
	g.links, g.labels = append(g.links[:0], [2]int32{}), nil
}

// fill — разложить точки pos по клеткам не меньше least.
func (g *dotGrid) fill(pos []vec, z, least float64) {
	g.zoom, g.least, g.side = z, least, max(least, 2*z/gridMost)
	g.x, g.y = -z, -z
	g.w = int(2*z/g.side) + 1
	g.h = g.w
	g.from, g.last = make([]int32, g.w*g.h+1), make([]int32, g.w*g.h)
	at := make([]int32, len(pos))
	for i, p := range pos {
		x, y := g.cell(p.x*z, p.y*z)
		at[i] = int32(y*g.w + x)
		g.from[at[i]+1]++
	}
	for i := range g.last {
		g.from[i+1] += g.from[i]
	}
	g.dots = make([]int32, len(pos))
	put := slices.Clone(g.from)
	for i, c := range at {
		g.dots[put[c]] = int32(i)
		put[c]++
	}
}

func (g *dotGrid) cell(x, y float64) (int, int) {
	return min(max(int((x-g.x)/g.side), 0), g.w-1), min(max(int((y-g.y)/g.side), 0), g.h-1)
}

// cells — все клетки, которых касается прямоугольник; do вернул false — хватит.
func (g *dotGrid) cells(x0, y0, x1, y1 float64, do func(c int) bool) bool {
	ax, ay := g.cell(x0, y0)
	bx, by := g.cell(x1, y1)
	for y := ay; y <= by; y++ {
		for x := ax; x <= bx; x++ {
			if !do(y*g.w + x) {
				return false
			}
		}
	}
	return true
}

// free — место подписи l не занято; gap — просвет до соседних.
func (g *dotGrid) free(l graphLabel, gap float64) bool {
	return g.cells(l.x0-gap, l.y0, l.x1+gap, l.y1, func(c int) bool {
		for i := g.last[c]; i > 0; i = g.links[i][1] {
			if l.clash(g.labels[g.links[i][0]], gap) {
				return false
			}
		}
		return true
	})
}

// hold — место занято подписью l.
func (g *dotGrid) hold(l graphLabel) {
	g.cells(l.x0, l.y0, l.x1, l.y1, func(c int) bool {
		g.links = append(g.links, [2]int32{int32(len(g.labels)), g.last[c]})
		g.last[c] = int32(len(g.links) - 1)
		return true
	})
	g.labels = append(g.labels, l)
}

// covers — насколько плохо, что подпись l закроет чужие точки; больше limit — дальше не
// считается.
func (g *dotGrid) covers(l graphLabel, me int32, d *graphData, dots graphDots, limit float64) (cost float64) {
	const most = 9.0 // точка или значок не больше
	r := most * dots.unit
	g.cells(l.x0-r, l.y0-r, l.x1+r, l.y1+r, func(c int) bool {
		for _, o := range g.dots[g.from[c]:g.from[c+1]] {
			if o == me || d.links(o) == 0 {
				continue
			}
			x, y, r := d.pos[o].x*g.zoom, d.pos[o].y*g.zoom, dots.radius(o)
			icon := dots.icons && hasIcon(d.kinds[o])
			if icon {
				r = most * dots.unit
			}
			if x+r <= l.x0 || x-r >= l.x1 || y+r <= l.y0+2 || y-r >= l.y1-2 {
				continue
			}
			switch f := dots.f; {
			case icon:
				cost += 30
			case f.at >= 0 && int32(f.at) != o && !d.linked(int32(f.at), o), f.sector >= 0 && d.of[o] != int32(f.sector):
				cost += 1.5
			default:
				cost += 7
			}
			if cost > limit {
				return false
			}
		}
		return cost <= limit
	})
	return cost
}
