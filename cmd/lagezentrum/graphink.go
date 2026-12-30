package main

import (
	"encoding/binary"
	"image"
	"image/color"
	"math"
	"runtime"
	"sync"
	"sync/atomic"

	"mos/internal/theme"
)

// Краски графа. Кадр — картинка из 256 цветов: PNG выходит маленьким и рисуется быстро.
// Первые — серые, от фона до самого яркого; дальше — цвета типов файлов, как у значков в
// дереве, каждый — от фона до полного. Где пусто — прозрачно, а полутона — готовым
// цветом: прозрачные kitty смешивает по-своему, и тусклое выходит ярким.

const (
	inkTop     = 159 // самый яркий серый
	inkFaint   = 9   // линии не ярче рисуются проще
	inkTypes   = 6   // цветных типов файлов
	inkShades  = 16  // оттенков у каждого
	graphBand  = 16  // на столько полос делится картинка: их рисуют все ядра
	graphCores = 8   // больше ядер не занимать
)

// graphLook — цвета кадра, все — из темы.
type graphLook struct {
	bg, top, text, label, dot, line, rule, plate color.Color
	types                                        [inkTypes]color.Color
}

func lookFor(st *theme.Styles) graphLook {
	l := graphLook{bg: st.Bg, top: st.Title, text: st.Gray[3], label: st.Gray[2], dot: st.Gray[0], line: st.Line, rule: st.Rule, plate: st.OpenBg}
	for _, t := range fileTypes {
		if h := typeHue(t.kind); h >= 0 {
			l.types[h] = iconColor(st, t)
		}
	}
	return l
}

// typeHue — какой по счёту цвет у типа k; заметка — серая: -1.
func typeHue(k kind) int {
	switch k {
	case kindText:
		return 0
	case kindSuper:
		return 1
	case kindBoard:
		return 2
	case kindData:
		return 3
	case kindPass:
		return 4
	case kindSheet:
		return 5
	}
	return -1
}

// hasIcon — на графе у типа k значок, а не точка. У журнала — точка: их сотни.
func hasIcon(k kind) bool { return typeHue(k) >= 0 && k != kindText }

// palette — цвета картинки.
func (l graphLook) palette() (pal [256]color.RGBA) {
	put := func(i int, c color.Color, part float64) {
		pal[i] = color.RGBAModel.Convert(theme.Mix(l.bg, c, part)).(color.RGBA)
	}
	for i := range inkTop + 1 {
		put(i, l.top, float64(i)/inkTop)
	}
	for t, c := range l.types {
		for s := range inkShades {
			put(inkTop+1+t*inkShades+s, c, float64(s+1)/inkShades)
		}
	}
	return pal
}

func lumOf(c color.Color) float64 { return float64(color.Gray16Model.Convert(c).(color.Gray16).Y) }

// of — краска серого цвета c.
func (l graphLook) of(c color.Color) uint8 {
	d := lumOf(l.top) - lumOf(l.bg)
	if d == 0 {
		return inkTop
	}
	return uint8(min(max((lumOf(c)-lumOf(l.bg))/d, 0), 1)*inkTop + 0.5)
}

// flat — каким серым считать краску, когда на неё ложится серая.
func (l graphLook) flat(pal [256]color.RGBA) (out [256]uint8) {
	for i := range out {
		if out[i] = uint8(i); i > inkTop {
			out[i] = l.of(pal[i])
		}
	}
	return out
}

// graphInks — краски кадра.
type graphInks struct{ top, text, label, dot, line, rule, plate uint8 }

func (l graphLook) inks() graphInks {
	return graphInks{l.of(l.top), l.of(l.text), l.of(l.label), l.of(l.dot), l.of(l.line), l.of(l.rule), l.of(l.plate)}
}

// ink — картинка: какая краска в каждом пикселе.
type ink struct {
	pix  []uint8
	w, h int
	flat *[256]uint8
}

// blend — закрасить пиксель серым c на долю part.
func (k *ink) blend(x, y int, c uint8, part float64) {
	if x < 0 || y < 0 || x >= k.w || y >= k.h || part <= 0 {
		return
	}
	p := &k.pix[y*k.w+x]
	was := float64(k.flat[*p])
	*p = uint8(was + (float64(c)-was)*min(part, 1) + 0.5)
}

// tint — закрасить пиксель цветом типа hue на долю part: под ним всегда фон.
func (k *ink) tint(x, y, hue int, part float64) {
	if n := int(min(part, 1)*inkShades + 0.5); n > 0 && x >= 0 && y >= 0 && x < k.w && y < k.h {
		k.pix[y*k.w+x] = uint8(inkTop + hue*inkShades + n)
	}
}

// line — линия толщиной wide. Сходятся линии — ярче не становится, а у бледных (most
// больше нуля) краска складывается, но не больше чем до most.
func (k *ink) line(a, b vec, c uint8, wide float64, most uint8) {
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
	if most > 0 && c <= inkFaint { // такая бледная — без сглаживания: их десятки тысяч, и лесенки не видно
		pix := k.pix
		for x := from; x <= to; x, mid = x+1, mid+by {
			if y := mid >> 16; uint(y) < uint(across) {
				p := &pix[x*step+y*side]
				*p = max(*p, min(*p+c, most))
			}
		}
		return
	}
	least, last := int(min(a.y, b.y)*one), int(max(a.y, b.y)*one)
	for x := from; x <= to; x, mid = x+1, mid+by {
		m := min(max(mid, least), last)
		lo, hi := m-half, m+half
		for y := max(lo>>16, 0); y < across && y<<16 < hi; y++ {
			part := min(min(hi, (y+1)<<16)-max(lo, y<<16), one)
			p, v := &k.pix[x*step+y*side], uint8((int(c)*part+one/2)>>16)
			switch {
			case most == 0:
				if v > *p {
					*p = v
				}
			case *p < most:
				*p = min(*p+v, most)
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

// arc — дуга радиусом r вокруг mid от угла from до to (в градусах, от верха по часовой
// стрелке), отрезками: на глаз она круглая.
func (k *ink) arc(mid vec, r, from, to float64, c uint8, wide float64) {
	n := int(math.Ceil((to - from) * math.Pi / 180 / math.Sqrt(0.8/max(r, 1))))
	at := func(i int) vec {
		p := polar(from+(to-from)*float64(i)/float64(n), r)
		return vec{mid.x + p.x, mid.y + p.y}
	}
	for i, a := 0, at(0); i < n; i++ {
		b := at(i + 1)
		if max(a.y, b.y) > -wide && min(a.y, b.y) < float64(k.h)+wide {
			k.line(a, b, c, wide, 0)
		}
		a = b
	}
}

// round — do для каждого пикселя вокруг at не дальше r; far — расстояние до at.
func (k *ink) round(at vec, r float64, do func(x, y int, far float64)) {
	for y := max(int(at.y-r-1), 0); y <= min(int(at.y+r+1), k.h-1); y++ {
		for x := max(int(at.x-r-1), 0); x <= min(int(at.x+r+1), k.w-1); x++ {
			dx, dy := float64(x)+0.5-at.x, float64(y)+0.5-at.y
			do(x, y, math.Sqrt(dx*dx+dy*dy))
		}
	}
}

// graphDot — вид точки: радиус, краска, цвет типа (-1 — серая) и какая его доля.
type graphDot struct {
	r     float64
	c     uint8
	hue   int
	shade float64
	empty bool         // без связей: пустой кружок
	icon  *image.Alpha // значок вместо точки
}

// paint — пиксель точки на долю part.
func (k *ink) paint(x, y int, s graphDot, part float64) {
	if s.hue >= 0 {
		k.tint(x, y, s.hue, part*s.shade)
	} else {
		k.blend(x, y, s.c, part)
	}
}

// halo — просвет вокруг точки: линии до неё не доходят.
func (k *ink) halo(at vec, s graphDot, wide float64) {
	r := s.r + wide
	if s.icon != nil {
		r = float64(s.icon.Rect.Dx())*0.55 + wide
	}
	k.round(at, r, func(x, y int, far float64) { k.blend(x, y, 0, min(r+0.5-far, 0.85)) })
}

func (k *ink) dot(at vec, s graphDot) {
	switch {
	case s.icon != nil:
		b := s.icon.Rect
		x0, y0 := int(math.Round(at.x-float64(b.Dx())/2)), int(math.Round(at.y-float64(b.Dy())/2))
		for y := range b.Dy() {
			for x := range b.Dx() {
				if a := s.icon.Pix[y*s.icon.Stride+x]; a > 0 {
					k.paint(x0+x, y0+y, s, float64(a)/255)
				}
			}
		}
	case s.empty:
		k.round(at, s.r+0.5, func(x, y int, far float64) {
			if far < s.r {
				k.blend(x, y, 0, 1)
			}
			k.paint(x, y, s, 1-math.Abs(far-s.r))
		})
	default:
		k.round(at, s.r, func(x, y int, far float64) { k.paint(x, y, s, s.r+0.5-far) })
	}
}

// box — прямоугольник краской c на долю part.
func (k *ink) box(x0, y0, x1, y1 int, c uint8, part float64) {
	for y := max(y0, 0); y < min(y1, k.h); y++ {
		for x := max(x0, 0); x < min(x1, k.w); x++ {
			k.blend(x, y, c, part)
		}
	}
}

// mask — рисунок pic краской c, левый верхний угол — x0, y0.
func (k *ink) mask(x0, y0 int, pic *image.Alpha, c uint8) {
	for y := range pic.Rect.Dy() {
		for x := range pic.Rect.Dx() {
			if a := pic.Pix[y*pic.Stride+x]; a > 0 {
				k.blend(x0+x, y0+y, c, float64(a)/255)
			}
		}
	}
}

// band — полоса картинки от строки from до to.
func (k *ink) band(from, to int) *ink {
	return &ink{pix: k.pix[from*k.w : to*k.w], w: k.w, h: to - from, flat: k.flat}
}

// bands — нарисовать картинку полосами, на всех ядрах; up — на сколько полоса ниже
// начала картинки.
func (k *ink) bands(do func(n int, part *ink, up float64)) {
	var next atomic.Int32 // в середине круга работы больше, чем по краям: полосы берут по одной
	inParallel(graphBand, 1, func(int, int) {
		for i := int(next.Add(1)) - 1; i < graphBand; i = int(next.Add(1)) - 1 {
			y := k.h * i / graphBand
			do(i, k.band(y, k.h*(i+1)/graphBand), float64(y))
		}
	})
}

// haze — бледные линии pairs, пучок — не ярче most. У каждого ядра свои линии и своя
// картинка, потом они складываются: по полосам каждую линию начинали бы заново в каждой.
func (k *ink) haze(layers *[graphCores][]uint8, pairs [][2]int32, at []vec, skip func(e [2]int32) bool, c, most uint8, wide float64) {
	const portion = 128
	var next, used atomic.Int32
	inParallel(len(pairs), portion, func(int, int) {
		n := used.Add(1) - 1
		if len(layers[n]) != len(k.pix) {
			layers[n] = make([]uint8, len(k.pix))
		} else {
			clear(layers[n])
		}
		own := &ink{pix: layers[n], w: k.w, h: k.h}
		for i := int(next.Add(portion)) - portion; i < len(pairs); i = int(next.Add(portion)) - portion {
			for _, e := range pairs[i:min(i+portion, len(pairs))] {
				if !skip(e) {
					own.line(at[e[0]], at[e[1]], c, wide, most)
				}
			}
		}
	})
	full := layers[:used.Load()] // most меньше половины от 255: суммы не переполнятся
	inParallel(len(k.pix), 1<<16, func(from, to int) {
		sum := full[0][from:to]
		for _, l := range full[1:] {
			addUpTo(sum, l[from:to], most)
		}
		out := k.pix[from:to]
		for i, v := range sum {
			out[i] = max(out[i], v)
		}
	})
}

// addUpTo — прибавить к sum числа add, но не больше чем до most; числа — не больше most, а
// он меньше 128. По восемь за раз: в кадре их миллионы.
func addUpTo(sum, add []uint8, most uint8) {
	const ones = 0x0101010101010101
	n := len(sum) &^ 7
	for i := 0; i < n; i += 8 {
		b := binary.LittleEndian.Uint64(add[i:])
		if b == 0 {
			continue
		}
		s := b + binary.LittleEndian.Uint64(sum[i:])
		over := ((s | (s&(ones*127) + ones*uint64(127-most))) >> 7 & ones) * 255 // где больше most
		binary.LittleEndian.PutUint64(sum[i:], s&^over|ones*uint64(most)&over)
	}
	for i := n; i < len(sum); i++ {
		sum[i] = min(sum[i]+add[i], most)
	}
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
	from, to := int(max(lo, 0)*graphBand/float64(h)), int((min(hi, float64(h))+1)*graphBand/float64(h))
	for n := from; n <= min(to, graphBand-1); n++ {
		b[n] = append(b[n], i)
	}
}

// inParallel — do над частями 0…n, по одной на ядро; меньше least на часть не делится.
func inParallel(n, least int, do func(from, to int)) {
	parts := min(runtime.GOMAXPROCS(0), graphCores, n/least)
	if parts < 2 {
		do(0, n)
		return
	}
	var wg sync.WaitGroup
	for i := range parts {
		wg.Go(func() { do(n*i/parts, n*(i+1)/parts) })
	}
	wg.Wait()
}
