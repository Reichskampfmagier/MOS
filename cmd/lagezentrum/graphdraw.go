package main

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math"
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
)

// graphLabel — имя точки node на кадре: место в пикселях.
type graphLabel struct {
	node           int32
	x0, y0, x1, y1 float64
}

// graphNames — нарисованные имена: буквы рисуются дольше, чем всё остальное.
type graphNames struct {
	mu   sync.Mutex
	pics map[nameKey]*image.Alpha
}

type nameKey struct {
	text string
	px   int
}

func newGraphNames() *graphNames { return &graphNames{pics: map[nameKey]*image.Alpha{}} }

// pic — имя text буквами высотой px, шириной не больше w.
func (n *graphNames) pic(text string, px, w int) *image.Alpha {
	n.mu.Lock()
	defer n.mu.Unlock()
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
	slope := (b.y - a.y) / dx
	half := wide / 2 * math.Sqrt(1+slope*slope)
	for x := int(math.Floor(a.x)); x <= int(math.Floor(b.x)); x++ {
		mid := a.y + slope*(min(max(float64(x)+0.5, a.x), b.x)-a.x)
		lo, hi := mid-half, mid+half
		for y := int(math.Floor(lo)); y <= int(math.Floor(hi)); y++ {
			part := min(hi, float64(y+1)) - max(lo, float64(y))
			px, py := x, y
			if steep {
				px, py = y, x
			}
			if px < 0 || py < 0 || px >= k.w || py >= k.h {
				continue
			}
			if p, v := &k.pix[py*k.w+px], uint8(float64(c)*min(part, 1)); v > *p {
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
			k.blend(x, y, c, r+0.5-math.Hypot(float64(x)+0.5-at.x, float64(y)+0.5-at.y))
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

// drawGraph — кадр f (PNG) и где на нём имена. here — открытый файл: он всегда ярче и
// с именем.
func drawGraph(f graphFrame, d graphData, pos []vec, here int32, names *graphNames) ([]byte, []graphLabel) {
	k := &ink{w: f.cols * f.cw, h: f.rows * f.ch}
	k.pix = make([]uint8, k.w*k.h)
	ch := float64(f.ch)
	var gray [4]uint8
	for i, c := range f.gray {
		gray[i] = inkOf(c, f.gray[3], f.bg)
	}
	dim := func(c uint8) uint8 { return uint8(float64(c) * graphDim) }
	edge, dot, word := gray[1], gray[2], gray[2]
	if f.at >= 0 {
		edge, dot, word = dim(edge), dim(dot), dim(word)
	}
	at := make([]vec, len(pos))
	for i, p := range pos {
		at[i] = f.place(p)
	}
	// Точки — одного размера; граф далеко — все мельче, чтобы не слиться.
	r := ch * graphDot * min(max(f.view.zoom*LinkLen/ch, 0.35), 1)
	wide := max(ch*graphThin, 1) * min(max(f.view.zoom*LinkLen/ch, 0.5), 1)
	for i, e := range d.edges { // ветви — ярче остальных связей
		c := edge
		if !d.branch[i] {
			c = uint8(float64(c) * graphLink)
		}
		k.line(at[e[0]], at[e[1]], c, wide)
	}
	lit := map[int32]bool{}
	if f.at >= 0 {
		lit[int32(f.at)] = true
		for _, n := range d.near[f.at] {
			lit[n] = true
			k.line(at[f.at], at[n], gray[2], wide)
		}
	}
	for i, p := range at {
		c := dot
		if lit[int32(i)] || int32(i) == here && f.at < 0 {
			c = gray[3]
		}
		k.dot(p, r, c)
	}
	labels := f.labels(d, pos, here, r, names)
	for _, on := range []bool{false, true} { // яркие — поверх
		for _, l := range labels {
			if l.x1 < 0 || l.y1 < 0 || l.x0 > float64(k.w) || l.y0 > float64(k.h) || lit[l.node] != on {
				continue
			}
			c := word
			if on || l.node == here && f.at < 0 {
				c = gray[3]
			}
			k.name(l, names.pic(shortName(d.names[l.node]), f.nameH(), int(l.x1-l.x0)), c)
		}
	}
	pal := make(color.Palette, 256)
	for i := range pal {
		pal[i] = theme.Mix(f.bg, f.gray[3], float64(i)/255)
	}
	pal[0] = color.NRGBA{}
	var b bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestSpeed}
	enc.Encode(&b, &image.Paletted{Pix: k.pix, Stride: k.w, Rect: image.Rect(0, 0, k.w, k.h), Palette: pal})
	return b.Bytes(), labels
}

func (f graphFrame) nameH() int { return max(int(math.Round(float64(f.ch)*graphName)), 6) }

func shortName(s string) string { return ansi.Truncate(s, GraphChar, "…") }

// labels — чьи имена видны: по порядку важности, пока не мешают другим именам и
// точкам. Считается от самого графа, а не от окна: двигают его — имена не мелькают.
func (f graphFrame) labels(d graphData, pos []vec, here int32, r float64, names *graphNames) []graphLabel {
	px := f.nameH()
	h, cw := float64(px), names.charW(px)
	z := f.view.zoom
	type cell struct{ x, y int }
	side := 4 * h
	key := func(x, y float64) cell { return cell{int(math.Floor(x / side)), int(math.Floor(y / side))} }
	dots, taken := map[cell][]int32{}, map[cell][]graphLabel{}
	for i, p := range pos {
		c := key(p.x*z, p.y*z)
		dots[c] = append(dots[c], int32(i))
	}
	var out []graphLabel
	free := func(l graphLabel, must bool) (lo, hi cell, ok bool) {
		lo, hi = key(l.x0-r, l.y0-r), key(l.x1+r, l.y1+r)
		for cx := lo.x; cx <= hi.x; cx++ {
			for cy := lo.y; cy <= hi.y; cy++ {
				for _, o := range taken[cell{cx, cy}] {
					if l.x0 < o.x1+cw && o.x0 < l.x1+cw && l.y0 < o.y1 && o.y0 < l.y1 {
						return lo, hi, false
					}
				}
				if must {
					continue
				}
				for _, o := range dots[cell{cx, cy}] {
					if q := pos[o]; o != l.node && q.x*z > l.x0-r && q.x*z < l.x1+r && q.y*z > l.y0-r && q.y*z < l.y1+r {
						return lo, hi, false
					}
				}
			}
		}
		return lo, hi, true
	}
	tried := map[int32]bool{}
	put := func(n int32, must bool) {
		if tried[n] {
			return
		}
		tried[n] = true
		w := float64(ansi.StringWidth(shortName(d.names[n]))) * cw
		x, y, gap := pos[n].x*z, pos[n].y*z, r+h*0.15
		for _, y := range [2]float64{y + gap, y - gap - h} { // под точкой, нет места — над ней
			l := graphLabel{n, x - w/2, y, x + w/2, y + h}
			if lo, hi, ok := free(l, must); ok {
				for cx := lo.x; cx <= hi.x; cx++ {
					for cy := lo.y; cy <= hi.y; cy++ {
						taken[cell{cx, cy}] = append(taken[cell{cx, cy}], l)
					}
				}
				out = append(out, l)
				return
			}
		}
	}
	if f.at >= 0 {
		put(int32(f.at), true)
		for _, n := range d.near[f.at] {
			put(n, true)
		}
	}
	if here >= 0 {
		put(here, true)
	}
	for i, n := range d.order { // самые связанные узлы — и поверх чужих точек: они и есть карта базы
		put(n, i < graphHubs && len(d.near[n]) >= graphHub)
	}
	o := f.place(vec{})
	for i := range out {
		l := &out[i]
		l.x0, l.x1, l.y0, l.y1 = l.x0+o.x, l.x1+o.x, l.y0+o.y, l.y1+o.y
	}
	return out
}
