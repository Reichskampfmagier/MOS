package theme

import (
	"image/color"
	"math"
)

// Icon — значок линиями одной толщины, как в SVG автора: поле Box×Box,
// толщина Stroke, ломаные Lines (кривые уже разбиты на отрезки). Замкнутая
// ломаная кончается своей первой точкой.
type Icon struct {
	Box, Stroke float64
	Lines       [][][2]float64
	Over        [][][2]float64 // рисунок поверх (ключ): вокруг него просвет
	Step        float64        // шаг вертикальных линий таблицы: в пикселях он целый, столбцы одинаковые; 0 — таблицы нет
	Straight    bool           // только прямые: линии ставятся ровно на пиксели
}

// Размер значка на двух клетках: доли их ширины и высоты строки. Пробные.
const (
	IconWidth  = 0.85
	IconHeight = 0.8
	IconGap    = 1    // просвет вокруг рисунка поверх, в толщинах линии
	IconOver   = 0.55 // насколько рисунок поверх светлее самого значка
	IconFill   = 0.25 // плотность заливки внутри контура
)

// IconMark — значок ic картинкой на две клетки w×h пикселей (PNG, 2w×h), у
// левого края. Замкнутый контур внутри залит тем же цветом, тусклее. Концы
// линий прямые, как в SVG.
func IconMark(w, h int, c color.Color, ic Icon) []byte {
	side := math.Min(2*float64(w)*IconWidth, float64(h)*IconHeight)
	s := side / ic.Box
	oy := float64(h)*MarkMid - side/2
	width := math.Max(ic.Stroke*s, 1)
	at := func(v, off float64) float64 { return off + v*s }
	if ic.Straight { // мелкий значок без этого мутный: линия размазана на два пикселя
		width = math.Round(width)
		at = func(v, off float64) float64 { return math.Round(off+v*s-width/2) + width/2 }
	}
	atX := func(v float64) float64 { return at(v, 0) }
	if ic.Straight && ic.Step > 0 {
		// Каждая линия на своём ближайшем пикселе дала бы столбцы разной
		// ширины: целым делается шаг, линии отмеряются от первой.
		sx := math.Max(math.Round(ic.Step*s), 1) / ic.Step
		x0 := ic.Lines[0][0][0]
		atX = func(v float64) float64 { return at(x0, 0) + math.Round((v-x0)*sx) }
	}
	place := func(ls [][][2]float64) [][][2]float64 {
		out := make([][][2]float64, len(ls))
		for i, l := range ls {
			for _, p := range l {
				out[i] = append(out[i], [2]float64{atX(p[0]), at(p[1], oy)})
			}
		}
		return out
	}
	lines, over := place(ic.Lines), place(ic.Over)
	on := func(ls [][][2]float64, x, y, t float64) bool {
		for _, l := range ls {
			if onLine(l, x, y, t) {
				return true
			}
		}
		return false
	}
	// Под рисунком поверх и вплотную к нему — пусто: в 16 пикселях линии под
	// ним сливались бы с ним.
	x0, y0, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, l := range over {
		for _, q := range l {
			x0, y0, x1, y1 = min(x0, q[0]), min(y0, q[1]), max(x1, q[0]), max(y1, q[1])
		}
	}
	gap := width * (0.5 + IconGap)
	cut := func(x, y float64) bool { return x > x0-gap && x < x1+gap && y > y0-gap && y < y1+gap }
	p := NewPicture(2*w, h)
	p.Fill(0, 0, float64(2*w), float64(h), c, func(x, y float64) float64 {
		if cut(x, y) {
			return 0
		}
		for _, l := range lines {
			if n := len(l); n > 2 && l[0] == l[n-1] && insideLine(l, x, y) {
				return IconFill
			}
		}
		return 0
	})
	fillShape(p, c, 0, 0, float64(2*w), float64(h), func(x, y float64) bool {
		return on(lines[:1], x, y, width/2) || on(lines, x, y, width/2) && !cut(x, y) // контур цел всегда
	})
	fillShape(p, Mix(c, color.White, IconOver), 0, 0, float64(2*w), float64(h), func(x, y float64) bool {
		return on(over, x, y, width/2)
	})
	return encode(p)
}

// insideLine — точка внутри замкнутой ломаной.
func insideLine(l [][2]float64, x, y float64) bool {
	in := false
	for i := 1; i < len(l); i++ {
		a, b := l[i-1], l[i]
		if (a[1] > y) != (b[1] > y) && x < a[0]+(y-a[1])*(b[0]-a[0])/(b[1]-a[1]) {
			in = !in
		}
	}
	return in
}

// onLine — точка на ломаной с полутолщиной t: углы заполнены, а свободные
// концы обрезаны прямо.
func onLine(l [][2]float64, x, y, t float64) bool {
	n := len(l)
	closed := n > 2 && l[0] == l[n-1]
	for i := 1; i < n; i++ {
		a, b := l[i-1], l[i]
		dx, dy := b[0]-a[0], b[1]-a[1]
		d := math.Hypot(dx, dy)
		if d == 0 {
			continue
		}
		along, off := ((x-a[0])*dx+(y-a[1])*dy)/d, math.Abs((x-a[0])*dy-(y-a[1])*dx)/d
		if off <= t && along >= 0 && along <= d {
			return true
		}
		if (i < n-1 || closed) && corner(x-b[0], y-b[1], t) {
			return true
		}
	}
	return false
}

// corner — точка в углу ломаной: квадрат толщиной в линию, у прямого угла
// он острый, как в SVG.
func corner(dx, dy, t float64) bool { return math.Abs(dx) <= t && math.Abs(dy) <= t }
