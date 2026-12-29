// Package monolith — монолит: пятигранная призма, гранью к зрителю, из
// срезов снизу вверх. Срез — часть раздела или диска, высота — по размеру;
// сверху крышка: верхняя грань и пустой срез. Общий для установщика (шаг
// layout) и disktool.
package monolith

import (
	"image/color"
	"math"

	"mos/internal/theme"
)

// Поле координат — W×H, как в макете. Срез на уровне L — его видимая
// половина: (5, L−2.27) → (12.64, L+5.95) → (37.36, L+5.95) → (45, L−2.27).
const (
	W = 50.0
	H = 130.0

	bottom = 120.0 // нижний срез начинается здесь
	top    = 17.5  // верхний кончается здесь (выше — крышка)
	gap    = 2.0
	minF   = 0.03 // маленький срез виден

	sideRise  = 8.22 // насколько боковое ребро среза выше переднего
	frontDrop = 5.95 // переднее ребро — ниже уровня L
)

// Point — точка картинки в пикселях.
type Point struct{ X, Y float64 }

// Slice — срез: где он (Stack) и как нарисован.
type Slice struct {
	Top, Bottom float64
	C           color.Color
	Alpha       float64 // заливка; 0 — только контур
	Blocks      bool    // в заливке черты через равный шаг
	Hatch       bool    // вместо заливки — косая штриховка
	Dash        bool    // контур пунктиром (свободно)
	Cross       bool    // × на передней грани (к удалению)
	Shell       bool    // внутри оболочки шифрования
}

// Stack ставит срезы долей fracs друг на друга, первый — внизу.
func Stack(fracs []float64) []Slice {
	out := make([]Slice, len(fracs))
	avail := bottom - top - gap*float64(len(fracs)-1)
	l := bottom
	for i, s := range Spans(fracs, minF) {
		h := (s[1] - s[0]) * avail
		out[i] = Slice{Top: l - h, Bottom: l}
		l -= h + gap
	}
	return out
}

// Spans — где куски по длине 0..1: по размеру, но не меньше least.
func Spans(fracs []float64, least float64) [][2]float64 {
	total := 0.0
	for _, f := range fracs {
		total += max(f, least)
	}
	var out [][2]float64
	pos := 0.0
	for _, f := range fracs {
		s := max(f, least)
		out = append(out, [2]float64{pos / total, (pos + s) / total})
		pos += s
	}
	return out
}

// Anchors — по точке на срез, посреди его правой грани: откуда вести линию
// к подписи. Монолит — в картинке w×h, как у Draw.
func Anchors(w, h int, slices []Slice) []Point {
	k := min(float64(w)/W, float64(h)/H)
	ox, oy := (float64(w)-W*k)/2, (float64(h)-H*k)/2
	var out []Point
	for _, s := range slices {
		out = append(out, Point{math.Round(ox + 41*k), math.Round(oy + ((s.Top+s.Bottom)/2+frontDrop-sideRise/2)*k)})
	}
	return out
}

// Draw рисует монолит в левом верхнем углу w×h картинки p линиями толщиной
// t.
func Draw(p *theme.Picture, st theme.Styles, w, h int, t float64, slices []Slice) {
	k := min(float64(w)/W, float64(h)/H)
	ox, oy := math.Round((float64(w)-W*k)/2), math.Round((float64(h)-H*k)/2)
	half := math.Mod(t, 2) / 2 // нечётная линия — по середине пикселя
	x := func(u float64) float64 { return ox + math.Round(u*k) + half }
	y := func(v float64) float64 { return oy + math.Round(v*k) + half }
	green := st.Active
	cov := func(v float64) float64 { return min(max(v+0.5, 0), 1) }

	x5, x12, x37, x45 := x(5), x(12.64), x(37.36), x(45)
	// front и side — переднее и боковое ребро среза на уровне L.
	front := func(l float64) float64 { return y(l + frontDrop) }
	side := func(l float64) float64 { return front(l) - sideRise*k }
	// edge — верх среза на уровне l в столбце px.
	edge := func(l, px float64) float64 {
		f, s := front(l), side(l)
		switch {
		case px <= x12:
			return s + (px-x5)/(x12-x5)*(f-s)
		case px >= x37:
			return s + (x45-px)/(x45-x37)*(f-s)
		}
		return f
	}
	// rim — видимое ребро среза на уровне l.
	rim := func(l float64) [][2]float64 {
		return [][2]float64{{x5, side(l)}, {x12, front(l)}, {x37, front(l)}, {x45, side(l)}}
	}
	poly := func(pts [][2]float64, c color.Color) {
		for i := 1; i < len(pts); i++ {
			p.Line(pts[i-1][0], pts[i-1][1], pts[i][0], pts[i][1], t, t/2, c)
		}
	}
	on, off := max(2, math.Round(1.6*k)), max(2, math.Round(1.8*k))
	dashed := func(pts [][2]float64, c color.Color) {
		pos := 0.0 // где в узоре пунктира
		for i := 1; i < len(pts); i++ {
			ax, ay, bx, by := pts[i-1][0], pts[i-1][1], pts[i][0], pts[i][1]
			l := math.Hypot(bx-ax, by-ay)
			for d := 0.0; d < l; {
				ph := math.Mod(pos, on+off)
				step := min(l-d, on+off-ph)
				if ph < on {
					step = min(l-d, on-ph)
					a, b := d/l, (d+step)/l
					p.Line(ax+(bx-ax)*a, ay+(by-ay)*a, ax+(bx-ax)*b, ay+(by-ay)*b, t, 0, c)
				}
				d += step
				pos += step
			}
		}
	}
	// outline — контур среза lt..lb: два ребра и четыре вертикали.
	outline := func(lt, lb float64, c color.Color, dash bool) {
		draw := poly
		if dash {
			draw = dashed
		}
		draw(rim(lt), c)
		draw(rim(lb), c)
		for _, px := range []float64{x5, x12, x37, x45} {
			draw([][2]float64{{px, edge(lt, px)}, {px, edge(lb, px)}}, c)
		}
	}
	inside := func(lt, lb, px, py float64) float64 {
		return min(px-x5, x45-px, py-edge(lt, px), edge(lb, px)-py)
	}

	// Крышка: верхняя грань и пустой срез под ней.
	const capL = 11.5
	poly([][2]float64{{x5, side(capL)}, {x(25), side(capL) - 5.09*k}, {x45, side(capL)}}, green)
	outline(capL, capL+4, green, false)

	shell := -1.0 // верх зашифрованного
	for _, s := range slices {
		x0, y0, x1, y1 := x5-1, edge(s.Top, x5)-1, x45+1, front(s.Bottom)+1
		switch {
		case s.Hatch:
			// Штриховка 45°: линии x+y = const через 2.6 поперёк.
			step := 2.6 * math.Sqrt2
			p.Fill(x0, y0, x1, y1, s.C, func(px, py float64) float64 {
				sum := ((px-ox)+(py-oy))/k - 23.73
				d := math.Abs(sum-math.Round(sum/step)*step) * k / math.Sqrt2
				return s.Alpha * theme.Edge(d, t/2) * cov(inside(s.Top, s.Bottom, px, py))
			})
		case s.Alpha > 0:
			// Заливка; с блоками — черты цвета фона через 5.
			p.Fill(x0, y0, x1, y1, s.C, func(px, py float64) float64 {
				u := (px - ox) / k
				if n := math.Round(u/5) * 5; s.Blocks && n > 5 && n < 45 && math.Abs(px-x(n)) < max(t, 1)/2+0.01 {
					return 0
				}
				return s.Alpha * cov(inside(s.Top, s.Bottom, px, py))
			})
		}
		outline(s.Top, s.Bottom, s.C, s.Dash)
		if s.Cross { // × посреди передней грани
			cx, cy := (x12+x37)/2, (front(s.Top)+front(s.Bottom))/2
			if r := min(front(s.Bottom)-front(s.Top), x37-x12)/2 - 2*t; r >= 1 {
				p.Line(cx-r, cy-r, cx+r, cy+r, t, 0, s.C)
				p.Line(cx-r, cy+r, cx+r, cy-r, t, 0, s.C)
			}
		}
		if s.Shell && (shell < 0 || s.Top < shell) {
			shell = s.Top
		}
	}

	// Оболочка шифрования: на 2.3 наружу вокруг зашифрованных срезов.
	if shell >= 0 {
		lt, lb := shell, bottom
		pt := func(u, v float64) [2]float64 { return [2]float64{x(u), y(v)} }
		poly([][2]float64{
			pt(2.7, lt-8.13), pt(13.64, lt+3.65), pt(36.36, lt+3.65), pt(47.3, lt-8.13),
			pt(47.3, lb-1.37), pt(38.36, lb+8.25), pt(11.64, lb+8.25), pt(2.7, lb-1.37), pt(2.7, lt-8.13),
		}, green)
	}
}
