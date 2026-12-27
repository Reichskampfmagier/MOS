package main

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math"
	"slices"
	"sync"

	"golang.org/x/image/font"
	"golang.org/x/image/math/fixed"

	"mos/internal/theme"
)

// Кадр графа: кольца с числом связей, линии, точки, кольцо папок с чёрточками. Подписи —
// graphnames.go, где чьё место — graphdial.go, краски — graphink.go.

const (
	graphLine  = 20.0 // размеры ниже — в пикселях при такой высоте строки
	dotLeast   = 0.9  // радиус точки: от этого
	dotGrow    = 1.35 // и ещё столько за каждое удвоение числа связей
	dotAlone   = 2.3  // кружок файла без связей
	dotField   = 400  // круг мельче — мельче и точки
	graphCrowd = 900  // файлов больше — точки мельче, чтобы не слиться
	graphIcons = 1500 // и столько — вместо значков точки
	graphLevel = 6    // ступеней яркости
	graphDim   = 0.58 // во что тускнеют точки, когда выбран файл или папка
	graphFade  = 0.62 // и линии

	linkFaint = 0.012 // яркость линии: на большой базе
	linkClear = 0.3   // и на маленькой
	linkBase  = 2.0   // между ними — столько, делённое на корень из числа связей
	linkDir   = 3.4   // то же у линий выбранной папки
	linkSum   = 0.42  // пучок линий не ярче
	linkMany  = 1500  // а когда линий больше, — ещё бледнее, чтобы круг не залило,
	linkLeast = 0.13  // до стольких
	linkFar   = 4000  // издалека линий рисуется не больше: остальное — сплошное пятно; ближе — больше
	linkBold  = 0.9   // линии выбранного файла

	tickGap  = 4.0 // от кольца папок до чёрточек
	tickMost = 14.0
)

// ticks — чёрточки: меняли сегодня, за неделю, за месяц, за четыре, раньше. days — до
// скольких дней, long — длина.
var ticks = [...]struct {
	days int
	long float64
}{{0, tickMost}, {7, 11}, {31, 8}, {120, 6}, {math.MaxInt, 4}}

// tickInk — краска чёрточки вида n.
func (c graphInks) tickInk(n int) uint8 { return [...]uint8{c.top, c.text, c.label, c.line, c.rule}[n] }

// tickOf — какая чёрточка у файла, который меняли days дней назад.
func tickOf(days int) int {
	n := 0
	for days > ticks[n].days {
		n++
	}
	return n
}

// graphNames — нарисованное, что пригодится следующему кадру: имена (буквы рисуются
// дольше всего остального), всё, кроме выбранного, и где чьё имя.
type graphNames struct {
	mu    sync.Mutex // кадр рисуется один за раз
	pics  map[nameKey]*image.Alpha
	icons map[iconKey]*image.Alpha

	top     ink // кадр целиком
	base    ink // и он же без выбранного и без имён
	baseKey graphFrame
	basePos *vec
	flat    [256]uint8

	labels   []graphLabel // места имён, пока мышь ни на чём; от центра круга
	labelKey graphFrame
	labelPos *vec
	grid     dotGrid
	gridPos  *vec // для каких точек

	lines, dots, marks inBands
	layers             [graphCores][]uint8
}

type nameKey struct {
	text string
	px   int
	bold bool
}

type iconKey struct {
	kind   kind
	cw, ch int
}

func newGraphNames() *graphNames {
	return &graphNames{pics: map[nameKey]*image.Alpha{}, icons: map[iconKey]*image.Alpha{}}
}

const namesMax = 5000 // сколько нарисованных имён помнить

// pic — слово text буквами высотой px.
func (n *graphNames) pic(text string, px int, bold bool) *image.Alpha {
	k := nameKey{text, px, bold}
	if p, ok := n.pics[k]; ok {
		return p
	}
	w := int(math.Ceil(textW(text) * n.charW(px)))
	headFont.Lock() // лицо шрифта — одно на всех (heads.go)
	defer headFont.Unlock()
	img := image.NewAlpha(image.Rect(0, 0, w, px))
	if face := theme.TermFace(bold, float64(px)); face != nil {
		d := font.Drawer{Dst: img, Src: image.Opaque, Face: face, Dot: fixed.Point26_6{Y: face.Metrics().Ascent}}
		for _, r := range text {
			if !theme.TermHas(bold, string(r)) { // эмодзи: в шрифте его нет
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

// icon — значок типа k, как в дереве, без полей вокруг.
func (n *graphNames) icon(k kind, cw, ch int) *image.Alpha {
	key := iconKey{k, cw, ch}
	if p, ok := n.icons[key]; ok {
		return p
	}
	var out *image.Alpha
	for _, t := range fileTypes {
		if t.kind != k {
			continue
		}
		img, err := png.Decode(bytes.NewReader(theme.IconMark(cw, ch, color.Opaque, icons[t.mark])))
		if err != nil {
			break
		}
		b, box := img.Bounds(), image.Rectangle{}
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				if _, _, _, a := img.At(x, y).RGBA(); a > 0 {
					box = box.Union(image.Rect(x, y, x+1, y+1))
				}
			}
		}
		out = image.NewAlpha(image.Rect(0, 0, box.Dx(), box.Dy()))
		for y := range box.Dy() {
			for x := range box.Dx() {
				_, _, _, a := img.At(box.Min.X+x, box.Min.Y+y).RGBA()
				out.Pix[y*out.Stride+x] = uint8(a >> 8)
			}
		}
	}
	n.icons[key] = out
	return out
}

// unit — пиксель размеров выше на экране с этими строками.
func (f graphFrame) unit() float64 { return float64(f.ch) / graphLine }

// near — во сколько раз круг ближе, чем целиком.
func (f graphFrame) near() float64 { return f.view.zoom / f.whole().zoom }

// graphDots — вид точек кадра.
type graphDots struct {
	d     *graphData
	names *graphNames
	inks  graphInks
	f     graphFrame
	unit  float64
	small float64 // насколько мельче точки большой базы; ближе — обычные
	icons bool
}

func (f graphFrame) dots(d *graphData, names *graphNames) graphDots {
	n := float64(max(len(d.paths), 1))
	small := min(math.Sqrt(graphCrowd/n)*f.near(), f.view.zoom/(dotField*f.unit()), 1)
	return graphDots{d, names, f.look.inks(), f, f.unit(), small, len(d.paths) < graphIcons}
}

// warm — нарисовать значки заранее: дальше их берут сразу из нескольких горутин.
func (g graphDots) warm() {
	for _, t := range fileTypes {
		if g.icons && hasIcon(t.kind) {
			g.names.icon(t.kind, g.f.cw, g.f.ch)
		}
	}
}

// radius — радиус точки i.
func (g graphDots) radius(i int32) float64 {
	l := g.d.size[i]
	if l == 0 {
		return dotAlone * max(g.small, 0.45) * g.unit
	}
	return (dotLeast + dotGrow*l) * (g.small + (1-g.small)*min(max((l-3)/4, 0), 1)) * g.unit
}

// of — вид точки i; dim — она не из выбранных.
func (g graphDots) of(i int32, dim bool) graphDot {
	s := graphDot{r: g.radius(i), hue: typeHue(g.d.kinds[i]), shade: 1}
	n := g.d.links(i)
	c := float64(g.inks.label)
	if s.empty = n == 0; !s.empty {
		level := min(math.Floor(math.Log2(float64(n))*1.6), graphLevel) / graphLevel
		c = float64(g.inks.dot) + (float64(g.inks.text)-float64(g.inks.dot))*level
		if g.icons && hasIcon(g.d.kinds[i]) {
			s.icon = g.names.icon(g.d.kinds[i], g.f.cw, g.f.ch)
		}
	}
	if dim {
		c, s.shade = c*graphDim, graphDim
	}
	s.c = uint8(c)
	return s
}

// linkInk — краска линии из count и сколько её у пучка.
func linkInk(base float64, count int, near, fade float64) (c, most uint8) {
	a := min(max(base/math.Sqrt(float64(max(count, 1)))*near, linkFaint), linkClear) * fade
	sum := max(linkSum*min(math.Sqrt(linkMany/float64(max(count, 1)))*near, 1), linkLeast)
	return uint8(max(a*inkTop, 1)), uint8(sum * fade * inkTop)
}

// hides — точка i ещё не появилась (graphboot.go).
func (f graphFrame) hides(d *graphData, i int32) bool {
	return f.late > 0 && int(d.rank[i]) >= len(d.rank)-f.late
}

// picked — выбран файл или папка.
func (f graphFrame) picked() bool { return f.at >= 0 || f.sector >= 0 }

// strokes — линии pairs и точки list поверх картинки k.
func (g graphDots) strokes(k *ink, at []vec, pairs [][2]int32, list []int32, c, most uint8, wide float64, dim bool) {
	f, d, names := g.f, g.d, g.names
	lines, dots := &names.lines, &names.dots
	lines.clear()
	dots.clear()
	hides := func(e [2]int32) bool { return f.late > 0 && (f.hides(d, e[0]) || f.hides(d, e[1])) }
	if most > 0 {
		k.haze(&names.layers, pairs, at, hides, c, most, wide)
		pairs = nil
	}
	for i, e := range pairs {
		if hides(e) {
			continue
		}
		a, b := at[e[0]], at[e[1]]
		if max(a.x, b.x) > -wide-1 && min(a.x, b.x) < float64(k.w)+wide+1 {
			lines.put(int32(i), min(a.y, b.y)-wide-1, max(a.y, b.y)+wide+1, k.h)
		}
	}
	edge := 1.3 * g.small * g.unit
	looks := make([]graphDot, len(list))
	for n, i := range list {
		p := at[i]
		if r := 12*g.unit + 10; p.x < -r || p.x > float64(k.w)+r || p.y < -r || p.y > float64(k.h)+r || f.hides(d, i) {
			continue
		}
		looks[n] = g.of(i, dim)
		r := looks[n].r + edge + 2
		if s := looks[n].icon; s != nil {
			r = float64(s.Rect.Dx()) + edge
		}
		dots.put(int32(n), p.y-r, p.y+r, k.h)
	}
	k.bands(func(n int, k *ink, up float64) {
		for _, i := range lines[n] {
			a, b := at[pairs[i][0]], at[pairs[i][1]]
			k.line(vec{a.x, a.y - up}, vec{b.x, b.y - up}, c, wide, most)
		}
		for _, i := range dots[n] {
			if s := looks[i]; !s.empty {
				k.halo(vec{at[list[i]].x, at[list[i]].y - up}, s, edge)
			}
		}
		for _, i := range dots[n] {
			k.dot(vec{at[list[i]].x, at[list[i]].y - up}, looks[i])
		}
	})
}

// some — связи, но не больше n: через равные промежутки, у каждого файла поровну.
func (d *graphData) some(n int) [][2]int32 {
	if n >= len(d.edges) {
		return d.edges
	}
	out := make([][2]int32, n)
	for i := range out {
		out[i] = d.edges[i*len(d.edges)/n]
	}
	return out
}

// drawBase — всё, кроме выбранного и подписей.
func (f graphFrame) drawBase(k *ink, d *graphData, at []vec, names *graphNames) {
	g := f.dots(d, names)
	c, u, z, mid := g.inks, g.unit, f.view.zoom, f.place(vec{})
	thin := max(u, 1)
	k.bands(func(_ int, k *ink, up float64) {
		mid := vec{mid.x, mid.y - up}
		k.arc(mid, dialAlone*z, 0, 360, c.rule, thin)
		for n := 1; n <= d.most; n *= 2 {
			k.arc(mid, dialRadius(n, d.most)*z, 0, 360, c.rule, thin)
		}
		for n, s := range d.sectors { // границы папок корня
			if n > 0 && s.root != d.sectors[n-1].root {
				t := (d.sectors[n-1].to + s.from) / 2
				a, b := polar(t, dialMost*z), polar(t, dialRim*z)
				k.line(vec{mid.x + a.x, mid.y + a.y}, vec{mid.x + b.x, mid.y + b.y}, c.rule, thin, 0)
			}
		}
	})
	fade := 1.0
	if f.picked() {
		fade = graphFade
	}
	pairs := d.some(int(linkFar * f.near()))
	faint, most := linkInk(linkBase, len(pairs), f.near(), fade)
	g.strokes(k, at, pairs, d.order, faint, most, thin, f.picked())

	marks := &names.marks
	marks.clear()
	days := make([]uint8, len(at))
	for i, a := range d.ang {
		if f.hides(d, int32(i)) {
			continue
		}
		days[i] = uint8(tickOf(f.day - d.day[i]))
		y := mid.y + polar(a, dialRim*z).y
		marks.put(int32(i), y-(tickGap+tickMost+2)*u, y+(tickGap+tickMost+2)*u, k.h)
	}
	wide := min(max(2200/float64(max(len(at), 1))*f.near(), 0.5), 2) * u
	k.bands(func(n int, k *ink, up float64) {
		mid := vec{mid.x, mid.y - up}
		for _, s := range d.sectors {
			if int(s.last) < len(d.rank)-f.late {
				k.arc(mid, dialRim*z, s.from, s.to, c.line, 2*u)
			}
		}
		for _, i := range marks[n] {
			t := int(days[i])
			a, b := polar(d.ang[i], dialRim*z+tickGap*u), polar(d.ang[i], dialRim*z+(tickGap+ticks[t].long)*u)
			k.line(vec{mid.x + a.x, mid.y + a.y}, vec{mid.x + b.x, mid.y + b.y}, c.tickInk(t), wide, 0)
		}
	})
}

// drawPicked — выбранное: его линии, точки и место на кольце.
func (f graphFrame) drawPicked(k *ink, d *graphData, at []vec, names *graphNames) {
	g := f.dots(d, names)
	c, u, z, mid := g.inks, g.unit, f.view.zoom, f.place(vec{})
	if f.sector >= 0 {
		s := d.sectors[f.sector]
		var pairs [][2]int32
		for _, e := range d.edges {
			if d.of[e[0]] == int32(f.sector) || d.of[e[1]] == int32(f.sector) {
				pairs = append(pairs, e)
			}
		}
		faint, most := linkInk(linkDir, len(pairs), f.near(), 1)
		g.strokes(k, at, pairs, s.files, faint, most, max(u, 1), false)
		k.arc(mid, dialRim*z, s.from, s.to, c.top, 2*u)
		return
	}
	i := int32(f.at)
	near := d.around(i)
	var pairs [][2]int32
	for _, n := range near {
		pairs = append(pairs, [2]int32{i, n})
	}
	g.strokes(k, at, pairs, append(near, i), uint8(float64(c.text)*linkBold), 0, 1.2*max(u, 1), false)
	a, b := polar(d.ang[i], dialRim*z-8*u), polar(d.ang[i], dialRim*z+22*u)
	k.line(vec{mid.x + a.x, mid.y + a.y}, vec{mid.x + b.x, mid.y + b.y}, c.top, 3*u, 0)
}

// drawGraph — кадр f (PNG) и где на нём имена.
func drawGraph(f graphFrame, d *graphData, names *graphNames) ([]byte, []graphLabel) {
	names.mu.Lock()
	defer names.mu.Unlock()
	at := make([]vec, len(d.pos))
	for i, p := range d.pos {
		at[i] = f.place(p)
	}
	pal := f.look.palette()
	f.dots(d, names).warm()
	// Места имён ищутся, пока рисуется остальное.
	var labels []graphLabel
	var wg sync.WaitGroup
	wg.Go(func() { labels = f.labels(d, names) })
	// Выбирают — меняется немногое: остальное — от прошлого кадра.
	b, k := &names.base, &names.top
	key := f.same()
	key.over, key.at, key.sector = -1, btoi(f.picked())-1, -1
	if key != names.baseKey || names.basePos != &d.pos[0] {
		names.flat = f.look.flat(pal)
		b.w, b.h, b.flat = f.cols*f.cw, f.rows*f.ch, &names.flat
		if len(b.pix) != b.w*b.h {
			b.pix = make([]uint8, b.w*b.h)
		}
		clear(b.pix)
		f.drawBase(b, d, at, names)
		names.baseKey, names.basePos = key, &d.pos[0]
	}
	if k.w, k.h, k.flat = b.w, b.h, b.flat; len(k.pix) != len(b.pix) {
		k.pix = make([]uint8, len(b.pix))
	}
	copy(k.pix, b.pix)
	if f.picked() {
		f.drawPicked(k, d, at, names)
	}
	wg.Wait()
	for _, l := range labels {
		k.label(l, names)
	}
	f.drawLegend(k, labels, names)
	return k.png(pal), slices.DeleteFunc(labels, func(l graphLabel) bool { return l.node == noNode })
}
