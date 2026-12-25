package main

import (
	"image"
	"image/color"
	"math"
	"slices"
	"sync"

	"github.com/charmbracelet/x/ansi"
	"golang.org/x/image/font"
	"golang.org/x/image/math/fixed"

	"magicos/internal/theme"
)

// Кадр графа — картинка из 256 оттенков от фона до самого яркого серого: PNG выходит
// маленьким и рисуется быстро. Где пусто — прозрачно, а полутона — готовым цветом:
// прозрачные kitty смешивает по-своему, и тусклое выходит ярким.

const (
	graphDot  = 0.17 // радиус точки, в строках
	graphThin = 0.05 // толщина линии
	graphName = 0.8  // высота букв
	graphLink = 0.45 // яркость связи, которая не ветвь (graphtree.go)
	graphDim  = 0.35 // во что тускнеет остальное, когда выбрана точка
	GraphChar = 28   // длиннее имя обрезается
	graphHubs = 16   // у скольких узлов имя видно всегда
	graphHub  = 4    // и сколько для этого нужно связей
	namesMax  = 5000 // сколько нарисованных имён помнить
	graphFine = 0.25 // граф так далеко, что ветвь короче (в строках): слабых связей не видно
	graphBand = 16   // на столько полос делится картинка: их рисуют все ядра
)

// graphLabel — имя точки node на кадре: место в пикселях.
type graphLabel struct {
	node           int32
	x0, y0, x1, y1 float64
}

// graphNames — нарисованное, что пригодится следующему кадру: имена (буквы рисуются
// дольше всего остального), точки с линиями без имён и где чьё имя.
type graphNames struct {
	mu   sync.Mutex // кадр рисуется один за раз
	pics map[nameKey]*image.Alpha

	text []string // короткие имена точек и их ширина в знаках
	wide []float64
	of   *string // чьи они: начало среза имён

	top     ink // кадр целиком
	base    ink // и его точки с линиями
	baseKey graphFrame
	basePos *vec

	labels   []graphLabel // места имён, пока мышь ни на чём; от самого графа
	labelKey labelKey
	grid     dotGrid

	lines, dots inBands
}

type nameKey struct {
	text string
	px   int
}

// labelKey — от чего зависят места имён.
type labelKey struct {
	pos      *vec
	gen, rev int
	zoom     float64
	ch       int
	here     int32
	sectors  *graphSectors
}

func newGraphNames() *graphNames { return &graphNames{pics: map[nameKey]*image.Alpha{}} }

// measure — короткие имена точек d.
func (n *graphNames) measure(d graphData) {
	if len(d.names) == len(n.text) && (len(n.text) == 0 || n.of == &d.names[0]) {
		return
	}
	n.of, n.text, n.wide = &d.names[0], make([]string, len(d.names)), make([]float64, len(d.names))
	for i, s := range d.names {
		n.text[i] = shortName(s)
		n.wide[i] = float64(ansi.StringWidth(n.text[i]))
	}
	n.labelKey = labelKey{}
}

// pic — имя text буквами высотой px, шириной не больше w.
func (n *graphNames) pic(text string, px, w int) *image.Alpha {
	k := nameKey{text, px}
	if p, ok := n.pics[k]; ok {
		return p
	}
	headFont.Lock() // лицо шрифта — одно на всех (heads.go)
	defer headFont.Unlock()
	img := image.NewAlpha(image.Rect(0, 0, w, px))
	if face := theme.TermFace(false, float64(px)); face != nil {
		d := font.Drawer{Dst: img, Src: image.Opaque, Face: face, Dot: fixed.Point26_6{Y: face.Metrics().Ascent}}
		for _, r := range text {
			if !theme.TermHas(false, string(r)) { // эмодзи: в шрифте его нет
				r = '·'
			}
			d.DrawString(string(r))
		}
	}
	if len(n.pics) > namesMax {
		clear(n.pics)
	}
	n.pics[k] = img
	return img
}

// charW — ширина знака при высоте букв px.
func (n *graphNames) charW(px int) float64 {
	headFont.Lock()
	defer headFont.Unlock()
	if face := theme.TermFace(false, float64(px)); face != nil {
		if a, ok := face.GlyphAdvance('0'); ok {
			return float64(a) / 64
		}
	}
	return float64(px) / 2
}

// ink — картинка: сколько краски в каждом пикселе.
type ink struct {
	pix  []uint8
	w, h int
}

// blend — закрасить пиксель краской c на долю part.
func (k *ink) blend(x, y int, c uint8, part float64) {
	if x < 0 || y < 0 || x >= k.w || y >= k.h || part <= 0 {
		return
	}
	p := &k.pix[y*k.w+x]
	*p = uint8(float64(*p) + (float64(c)-float64(*p))*min(part, 1) + 0.5)
}

// line — линия толщиной wide. Где линии сходятся, ярче не становится.
func (k *ink) line(a, b vec, c uint8, wide float64) {
	a, b, ok := k.clip(a, b, wide+1)
	if !ok {
		return
	}
	dx, dy := math.Abs(b.x-a.x), math.Abs(b.y-a.y)
	steep := dy > dx
	if steep {
		a, b, dx, dy = vec{a.y, a.x}, vec{b.y, b.x}, dy, dx
	}
	if a.x > b.x {
		a, b = b, a
	}
	if dx < 1e-9 {
		return
	}
	// Целыми числами (дробь — 16 знаков): линий тысячи.
	const one = 1 << 16
	slope := (b.y - a.y) / dx
	half := int(wide / 2 * math.Sqrt(1+slope*slope) * one)
	long, across, step, side := k.w, k.h, 1, k.w
	if steep {
		long, across, step, side = k.h, k.w, k.w, 1
	}
	from, to := max(int(math.Floor(a.x)), 0), min(int(math.Floor(b.x)), long-1)
	mid, by := int((a.y+slope*(float64(from)+0.5-a.x))*one), int(slope*one)
	least, most := int(min(a.y, b.y)*one), int(max(a.y, b.y)*one)
	for x := from; x <= to; x, mid = x+1, mid+by {
		m := min(max(mid, least), most)
		lo, hi := m-half, m+half
		for y := max(lo>>16, 0); y < across && y<<16 < hi; y++ {
			part := min(hi, (y+1)<<16) - max(lo, y<<16)
			if p, v := &k.pix[x*step+y*side], uint8(int(c)*min(part, one)>>16); v > *p {
				*p = v
			}
		}
	}
}

// clip — часть отрезка на картинке с полем edge.
func (k *ink) clip(a, b vec, edge float64) (vec, vec, bool) {
	t0, t1, d := 0.0, 1.0, vec{b.x - a.x, b.y - a.y}
	for _, e := range [4][2]float64{{-d.x, a.x + edge}, {d.x, float64(k.w) + edge - a.x}, {-d.y, a.y + edge}, {d.y, float64(k.h) + edge - a.y}} {
		p, q := e[0], e[1]
		switch {
		case p == 0 && q < 0:
			return a, b, false
		case p < 0:
			t0 = max(t0, q/p)
		case p > 0:
			t1 = min(t1, q/p)
		}
	}
	return vec{a.x + d.x*t0, a.y + d.y*t0}, vec{a.x + d.x*t1, a.y + d.y*t1}, t0 < t1
}

func (k *ink) dot(at vec, r float64, c uint8) {
	for y := int(at.y - r - 1); y <= int(at.y+r+1); y++ {
		for x := int(at.x - r - 1); x <= int(at.x+r+1); x++ {
			dx, dy := float64(x)+0.5-at.x, float64(y)+0.5-at.y
			k.blend(x, y, c, r+0.5-math.Sqrt(dx*dx+dy*dy))
		}
	}
}

// name — имя краской c; линии под ним почти гаснут.
func (k *ink) name(l graphLabel, pic *image.Alpha, c uint8) {
	x0, y0 := int(l.x0), int(l.y0)
	for y := range pic.Rect.Dy() {
		for x := -2; x < pic.Rect.Dx()+2; x++ {
			k.blend(x0+x, y0+y, 0, 0.8)
			if x >= 0 && x < pic.Rect.Dx() {
				k.blend(x0+x, y0+y, c, float64(pic.Pix[y*pic.Stride+x])/255)
			}
		}
	}
}

// inkOf — сколько краски bright на фоне bg даёт серый c.
func inkOf(c, bright, bg color.Color) uint8 {
	lum := func(c color.Color) float64 { return float64(color.Gray16Model.Convert(c).(color.Gray16).Y) }
	d := lum(bright) - lum(bg)
	if d == 0 {
		return 255
	}
	return uint8(min(max((lum(c)-lum(bg))/d, 0), 1) * 255)
}

// band — полоса картинки от строки from до to.
func (k *ink) band(from, to int) *ink {
	return &ink{pix: k.pix[from*k.w : to*k.w], w: k.w, h: to - from}
}

// bands — нарисовать картинку полосами, на всех ядрах; up — на сколько полоса ниже
// начала картинки.
func (k *ink) bands(do func(n int, part *ink, up float64)) {
	inParallel(graphBand, 1, func(from, to int) {
		for i := from; i < to; i++ {
			y := k.h * i / graphBand
			do(i, k.band(y, k.h*(i+1)/graphBand), float64(y))
		}
	})
}

// graphInks — краски кадра: линия, точка и имя, самое яркое; r и wide — размер точки и
// толщина линии.
type graphInks struct {
	edge, dot, full uint8
	r, wide         float64
}

func (f graphFrame) inks() graphInks {
	of := func(i int) uint8 { return inkOf(f.gray[i], f.gray[3], f.bg) }
	ch := float64(f.ch)
	near := f.view.zoom * LinkLen / ch // граф далеко — точки мельче, чтобы не слиться
	return graphInks{of(1), of(2), of(3), ch * graphDot * min(max(near, 0.35), 1), max(ch*graphThin, 1) * min(max(near, 0.5), 1)}
}

// drawBase — точки и линии без имён, как будто мышь ни на чём.
func (f graphFrame) drawBase(k *ink, d graphData, at []vec, names *graphNames) {
	c := f.inks()
	stand, lie := f.grid(c.edge) // graphgrid.go
	land := f.shownSectors()
	border := uint8(float64(c.edge) * sectorEdge)
	// Слабые связи издалека сливаются в пятно: чем дальше, тем они тусклее, потом их нет.
	weak := uint8(float64(c.edge) * graphLink * min(max(f.view.zoom*LinkLen/float64(f.ch)/graphFine-1, 0), 1))
	// Что в какой полосе — один раз, а не каждой полосе перебирать всё.
	lines, dots := &names.lines, &names.dots
	lines.clear()
	dots.clear()
	for i, e := range d.edges {
		if weak == 0 && !d.branch[i] || f.hides(d, e[0]) || f.hides(d, e[1]) {
			continue
		}
		a, b := at[e[0]], at[e[1]]
		if max(a.x, b.x) > -c.wide-1 && min(a.x, b.x) < float64(k.w)+c.wide+1 {
			lines.put(int32(i), min(a.y, b.y)-c.wide-1, max(a.y, b.y)+c.wide+1, k.h)
		}
	}
	for i, p := range at {
		if p.x > -c.r-2 && p.x < float64(k.w)+c.r+2 && !f.hides(d, int32(i)) {
			dots.put(int32(i), p.y-c.r-2, p.y+c.r+2, k.h)
		}
	}
	k.bands(func(n int, k *ink, up float64) {
		k.drawGrid(stand, lie, int(up))
		for _, x := range land {
			f.drawBorder(k, x, border, int(up))
		}
		for _, i := range lines[n] {
			a, b, v := at[d.edges[i][0]], at[d.edges[i][1]], c.edge
			if !d.branch[i] { // ветви — ярче
				v = weak
			}
			k.line(vec{a.x, a.y - up}, vec{b.x, b.y - up}, v, c.wide)
		}
		for _, i := range dots[n] {
			k.dot(vec{at[i].x, at[i].y - up}, c.r, c.dot)
		}
	})
}

// inBands — что попадает в каждую полосу картинки.
type inBands [graphBand][]int32

func (b *inBands) clear() {
	for i := range b {
		b[i] = b[i][:0]
	}
}

// put — i занимает строки от lo до hi картинки высотой h.
func (b *inBands) put(i int32, lo, hi float64, h int) {
	if hi < 0 || lo > float64(h) {
		return
	}
	from, to := int(max(lo, 0)*graphBand/float64(h)), int((hi+1)*graphBand/float64(h))
	for n := from; n <= min(to, graphBand-1); n++ {
		b[n] = append(b[n], i)
	}
}

// hides — точка i ещё не появилась (graphboot.go).
func (f graphFrame) hides(d graphData, i int32) bool {
	return f.late > 0 && int(d.rank[i]) >= len(d.rank)-f.late
}

// shownSectors — секторы, все файлы которых уже появились: большие появляются первыми.
func (f graphFrame) shownSectors() []sectorLot {
	if f.sectors == nil || len(f.sectors.list) == 0 {
		return nil
	}
	n := 0
	for n < len(f.sectors.list) && int(f.sectors.list[n].last) < len(f.sectors.of)-f.late {
		n++
	}
	return f.sectorMap().land[:n]
}

// drawGraph — кадр f (PNG) и где на нём имена. here — открытый файл: он всегда ярче и
// с именем.
func drawGraph(f graphFrame, d graphData, pos []vec, here int32, names *graphNames) ([]byte, []graphLabel) {
	names.mu.Lock()
	defer names.mu.Unlock()
	names.measure(d)
	at := make([]vec, len(pos))
	for i, p := range pos {
		at[i] = f.place(p)
	}
	// Под мышью меняется немногое: точки и линии остаются от прошлого кадра.
	key := f.same()
	key.at, key.here = -1, ""
	b := &names.base
	if key != names.baseKey || names.basePos != &pos[0] {
		b.w, b.h = f.cols*f.cw, f.rows*f.ch
		if len(b.pix) != b.w*b.h {
			b.pix = make([]uint8, b.w*b.h)
		}
		clear(b.pix)
		f.drawBase(b, d, at, names)
		names.baseKey, names.basePos = key, &pos[0]
	}
	c := f.inks()
	k := &names.top
	if k.w, k.h = b.w, b.h; len(k.pix) != len(b.pix) {
		k.pix = make([]uint8, len(b.pix))
	}
	word, plate := c.dot, uint8(float64(c.edge)*sectorTag)
	stand, lie := f.grid(c.edge)
	mine := int32(-1) // сектор под мышью
	lit := map[int32]bool{}
	if f.at >= 0 {
		var dim [256]uint8
		for i := range dim {
			dim[i] = uint8(float64(i) * graphDim)
		}
		word, plate = dim[word], dim[plate]
		for i, v := range b.pix {
			k.pix[i] = dim[v]
		}
		k.drawGrid(stand, lie, 0) // а сетка — нет: иначе она мигала бы под мышью
		if s := f.sectors; s != nil && s.of[f.at] >= 0 && int(s.list[s.of[f.at]].last) < len(s.of)-f.late {
			mine = s.of[f.at]
			m := f.sectorMap()
			f.drawLand(k, m.land[mine], m.cell, uint8(float64(c.edge)*sectorLand))
			f.drawBorder(k, m.land[mine], c.dot, 0)
		}
		lit[int32(f.at)] = true
		for _, n := range d.near[f.at] {
			lit[n] = true
			k.line(at[f.at], at[n], c.dot, c.wide)
		}
		k.dot(at[f.at], c.r, c.full)
		for _, n := range d.near[f.at] {
			k.dot(at[n], c.r, c.full)
		}
	} else {
		copy(k.pix, b.pix)
		if here >= 0 && !f.hides(d, here) {
			k.dot(at[here], c.r, c.full)
		}
	}
	labels := f.labels(d, pos, here, c.r, names)
	for _, on := range []bool{false, true} { // яркие — поверх
		for _, l := range labels {
			if l.x1 < 0 || l.y1 < 0 || l.x0 > float64(k.w) || l.y0 > float64(k.h) || lit[l.node] != on {
				continue
			}
			if l.node < 0 { // сектор
				n, cw := -1-l.node, names.charW(f.nameH())
				no, title, w := f.sectors.tag(n)
				if l.x1-l.x0 < (w-0.5)*cw {
					title = ""
				}
				p, digit, v := plate, word, word
				if n == mine { // его плашка — светлая
					p, digit, v = c.dot, 0, c.full
				}
				k.drawTag(l, no, title, f.nameH(), cw, p, digit, v, names)
				continue
			}
			v := word
			if on || l.node == here && f.at < 0 {
				v = c.full
			}
			k.name(l, names.pic(names.text[l.node], f.nameH(), int(math.Ceil(names.wide[l.node]*names.charW(f.nameH())))), v)
		}
	}
	f.drawScales(k, stand, lie, c, names)
	var pal [256]color.RGBA
	for i := range pal {
		pal[i] = color.RGBAModel.Convert(theme.Mix(f.bg, f.gray[3], float64(i)/255)).(color.RGBA)
	}
	return k.png(pal), labels
}

func (f graphFrame) nameH() int { return max(int(math.Round(float64(f.ch)*graphName)), 6) }

func shortName(s string) string { return ansi.Truncate(s, GraphChar, "…") }

// dotGrid — точки и занятые именами места по клеткам: соседей не искать перебором.
type dotGrid struct {
	side  float64
	x, y  float64 // угол первой клетки
	w, h  int
	from  []int32 // точки клетки i — dots[from[i]:from[i+1]]
	dots  []int32
	last  []int32    // последнее имя клетки в links; 0 — нет
	links [][2]int32 // имя и предыдущая запись той же клетки
}

const gridMost = 256 // клеток в ряду

// fill — разложить точки pos по клеткам не меньше least.
func (g *dotGrid) fill(pos []vec, z, least float64) {
	lo, hi := pos[0], pos[0]
	for _, p := range pos {
		lo, hi = vec{min(lo.x, p.x), min(lo.y, p.y)}, vec{max(hi.x, p.x), max(hi.y, p.y)}
	}
	g.side = max(least, max(hi.x-lo.x, hi.y-lo.y)*z/gridMost)
	g.x, g.y = lo.x*z, lo.y*z
	g.w, g.h = int((hi.x-lo.x)*z/g.side)+1, int((hi.y-lo.y)*z/g.side)+1
	g.from, g.last = make([]int32, g.w*g.h+1), make([]int32, g.w*g.h)
	g.links = append(g.links[:0], [2]int32{})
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

// clash — имена l и o мешают друг другу; cw — просвет между ними.
func (l graphLabel) clash(o graphLabel, cw float64) bool {
	return l.x0 < o.x1+cw && o.x0 < l.x1+cw && l.y0 < o.y1 && o.y0 < l.y1
}

// labels — чьи имена видны: по порядку важности, пока не мешают другим именам и
// точкам. Считается от самого графа, а не от окна: двигают его — имена не мелькают.
// Точка под мышью и её соседи — с именами всегда; остальные уступают им место.
func (f graphFrame) labels(d graphData, pos []vec, here int32, r float64, names *graphNames) []graphLabel {
	h, cw, z := float64(f.nameH()), names.charW(f.nameH()), f.view.zoom
	spot := func(n int32) [2]graphLabel { // под точкой, нет места — над ней
		w := names.wide[n] * cw
		x, y, gap := pos[n].x*z, pos[n].y*z, r+h*0.15
		return [2]graphLabel{{n, x - w/2, y + gap, x + w/2, y + gap + h}, {n, x - w/2, y - gap - h, x + w/2, y - gap}}
	}
	if key := (labelKey{&pos[0], f.gen, f.rev, z, f.ch, here, f.sectors}); key != names.labelKey {
		g := &names.grid
		g.fill(pos, z, 4*h)
		names.labels = nil
		free := func(l graphLabel, must bool) bool {
			return g.cells(l.x0-r, l.y0-r, l.x1+r, l.y1+r, func(c int) bool {
				for i := g.last[c]; i > 0; i = g.links[i][1] {
					if l.clash(names.labels[g.links[i][0]], cw) {
						return false
					}
				}
				for _, o := range g.dots[g.from[c]:g.from[c+1]] {
					if q := pos[o]; !must && o != l.node && q.x*z > l.x0-r && q.x*z < l.x1+r && q.y*z > l.y0-r && q.y*z < l.y1+r {
						return false
					}
				}
				return true
			})
		}
		hold := func(l graphLabel) {
			g.cells(l.x0-r, l.y0-r, l.x1+r, l.y1+r, func(c int) bool {
				g.links = append(g.links, [2]int32{int32(len(names.labels)), g.last[c]})
				g.last[c] = int32(len(g.links) - 1)
				return true
			})
			names.labels = append(names.labels, l)
		}
		put := func(n int32, must bool) {
			for _, l := range spot(n) {
				if free(l, must) {
					hold(l)
					return
				}
			}
		}
		if here >= 0 {
			put(here, true)
		}
		if s := f.sectors; s != nil && len(s.list) > 0 { // подписи секторов — на границе, как у рамки; тесно — один номер
			for n, x := range f.sectorMap().land {
				no, _, w := s.tag(int32(n))
				for _, w := range [2]float64{w * cw, float64(len(no)+2) * cw} {
					l := graphLabel{int32(-1 - n), x.at.x*z - w/2, x.at.y*z - h/2, x.at.x*z + w/2, x.at.y*z + h/2}
					if x.wide*z > 1.2*w && free(l, true) {
						hold(l)
						break
					}
				}
			}
		}
		for i, n := range d.order { // самые связанные узлы — и поверх чужих точек: они и есть карта базы
			if n != here {
				put(n, i < graphHubs && len(d.near[n]) >= graphHub)
			}
		}
		names.labelKey = key
	}
	var out []graphLabel
	if f.at >= 0 {
		for _, n := range append([]int32{int32(f.at)}, d.near[f.at]...) {
			for _, l := range spot(n) {
				if !slices.ContainsFunc(out, func(o graphLabel) bool { return o.node == n || l.clash(o, cw) }) {
					out = append(out, l)
					break
				}
			}
		}
	}
	for forced, i := out, 0; i < len(names.labels); i++ {
		l := names.labels[i]
		if !slices.ContainsFunc(forced, func(o graphLabel) bool { return o.node == l.node || l.clash(o, cw) }) {
			out = append(out, l)
		}
	}
	if f.late > 0 { // у тех, кого ещё нет, нет и имён
		last := int32(len(f.shownSectors()))
		out = slices.DeleteFunc(out, func(l graphLabel) bool {
			return l.node < 0 && -1-l.node >= last || l.node >= 0 && f.hides(d, l.node)
		})
	}
	o := f.place(vec{})
	for i := range out {
		l := &out[i]
		l.x0, l.x1, l.y0, l.y1 = l.x0+o.x, l.x1+o.x, l.y0+o.y, l.y1+o.y
	}
	return out
}
