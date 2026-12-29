// Package diskpic — картинка диска из тонких линий: корпус по типу диска
// (nvme, ssd, hdd) и внутри куски по размеру. Общая для установщика и
// disktool.
package diskpic

import (
	"image/color"
	"math"

	"mos/internal/theme"
)

// Kind — какой это диск: от этого зависит корпус.
type Kind int

const (
	SSD  Kind = iota // SATA SSD (и прочие без вращения)
	NVMe             // NVMe
	HDD              // жёсткий диск
)

func (k Kind) String() string { return [...]string{"ssd", "nvme", "hdd"}[k] }

// Поле координат — W×H, как в макете; nvme занимает середину шириной 50.
const (
	W = 100.0
	H = 130.0
)

// Width — ширина самого корпуса в единицах поля.
func (k Kind) Width() float64 {
	if k == NVMe {
		return 50
	}
	return W
}

// Point — точка картинки в пикселях.
type Point struct{ X, Y float64 }

// Cell — кусок на картинке: доля диска, цвет, как рисовать.
type Cell struct {
	Frac  float64
	C     color.Color
	Fill  bool // залить (раздел)
	Dash  bool // контур пунктиром (свободно)
	Cross bool // × внутри (к удалению)
	Cur   bool // под курсором
}

// Spans — где куски по длине 0..1: по размеру, но не меньше minF.
func Spans(cells []Cell, minF float64) [][2]float64 {
	sizes := make([]float64, len(cells))
	total := 0.0
	for i, c := range cells {
		sizes[i] = max(c.Frac, minF)
		total += sizes[i]
	}
	var out [][2]float64
	pos := 0.0
	for _, s := range sizes {
		out = append(out, [2]float64{pos / total, (pos + s) / total})
		pos += s
	}
	return out
}

// Draw рисует диск вида kind в картинку w×h пикселей линиями толщиной t
// пикселей.
func Draw(st theme.Styles, w, h int, t float64, kind Kind, cells []Cell) *theme.Picture {
	p := theme.NewPicture(w, h)
	DrawOn(p, st, w, h, t, kind, cells)
	return p
}

// DrawOn — то же в левом верхнем углу w×h картинки побольше. Возвращает по
// точке на кусок: откуда вести линию к его подписи справа.
func DrawOn(p *theme.Picture, st theme.Styles, w, h int, t float64, kind Kind, cells []Cell) []Point {
	var at []Point
	k := min(float64(w)/kind.Width(), float64(h)/H)
	ox, oy := math.Round((float64(w)-kind.Width()*k)/2), math.Round((float64(h)-H*k)/2)
	x := func(v float64) float64 { return ox + math.Round(v*k) }
	y := func(v float64) float64 { return oy + math.Round(v*k) }
	green := st.Active
	box := func(x0, y0, x1, y1 float64, c color.Color) {
		FillRect(p, x0, y0, x1, y0+t, c)
		FillRect(p, x0, y1-t, x1, y1, c)
		FillRect(p, x0, y0, x0+t, y1, c)
		FillRect(p, x1-t, y0, x1, y1, c)
	}
	ring := func(cx, cy, r float64, c color.Color) { p.Ring(cx, cy, r-t/2, t, c) }
	disc := func(cx, cy, r float64, c color.Color) {
		p.Fill(cx-r-1, cy-r-1, cx+r+1, cy+r+1, c, func(px, py float64) float64 {
			return min(max(r-math.Hypot(px-cx, py-cy)+0.5, 0), 1)
		})
	}
	cov := func(v float64) float64 { return min(max(v+0.5, 0), 1) }
	gap := max(1, math.Round(k*1.6))   // между кусками
	inset := max(1, math.Round(k*0.9)) // от контура куска до заливки
	dashOn, dashOff := max(2, math.Round(1.6*k)), max(2, math.Round(2.2*k))

	// piece — кусок: dist(px, py) — сколько пикселей от точки до края
	// куска внутрь (меньше нуля — снаружи), along — место точки вдоль
	// ближнего края (для пунктира), hole — тёмные черты блоков в заливке.
	piece := func(c Cell, x0, y0, x1, y1 float64,
		dist func(px, py float64) float64, along func(px, py float64) float64, hole func(px, py float64) bool) {
		p.Fill(x0-1, y0-1, x1+1, y1+1, c.C, func(px, py float64) float64 {
			v := dist(px, py)
			a := cov(v) * cov(t-v)
			if a > 0 && c.Dash && math.Mod(along(px, py), dashOn+dashOff) >= dashOn {
				return 0
			}
			return a
		})
		alpha := 0.0
		switch {
		case c.Cur && c.Fill:
			alpha = 0.9
		case c.Cur:
			alpha = 0.3
		case c.Fill:
			alpha = 0.5
		}
		if alpha == 0 {
			return
		}
		fill := theme.Mix(st.Bg, c.C, alpha)
		p.Fill(x0-1, y0-1, x1+1, y1+1, fill, func(px, py float64) float64 {
			if hole != nil && hole(px, py) {
				return 0
			}
			return cov(dist(px, py) - t - inset)
		})
	}

	// bars — куски полосами сверху вниз в x0..x1, y0..y1 (пиксели), не
	// тоньше 3 единиц поля; у залитых — блоки через каждые 5 единиц.
	bars := func(x0, y0, x1, y1 float64) {
		minF := 3 * k / (y1 - y0)
		step := 5 * k
		for i, s := range Spans(cells, minF) {
			a := math.Round(y0 + s[0]*(y1-y0))
			b := math.Round(y0+s[1]*(y1-y0)) - gap
			if i == len(cells)-1 {
				b += gap
			}
			b = max(b, a+2*t+1)
			c := cells[i]
			at = append(at, Point{x1, (a + b) / 2})
			dist := func(px, py float64) float64 { return min(px-x0, x1-px, py-a, b-py) }
			along := func(px, py float64) float64 {
				if min(px-x0, x1-px) < min(py-a, b-py) {
					return py - a
				}
				return px - x0
			}
			hole := func(px, py float64) bool {
				return math.Mod(px-x0, step) < t
			}
			piece(c, x0, a, x1, b, dist, along, hole)
			if c.Cross {
				in := t + inset
				p.Line(x0+in, a+in, x1-in, b-in, t, 0, c.C)
				p.Line(x0+in, b-in, x1-in, a+in, t, 0, c.C)
			}
		}
	}

	switch kind {
	case NVMe:
		// Плата M.2: полукруглый вырез под винт сверху, контакты снизу с
		// ключом.
		x0, x1, top, bot := x(3), x(47), y(5), y(126)
		FillRect(p, x0, top, x(19.5), top+t, green)
		FillRect(p, x(30.5), top, x1, top+t, green)
		cx, r := x(25), math.Round(5.5*k)
		p.Fill(cx-r-t, top, cx+r+t, top+r+t, green, func(px, py float64) float64 {
			return theme.Edge(math.Abs(math.Hypot(px-cx, py-top)-(r-t/2)), t/2)
		})
		FillRect(p, x0, top, x0+t, bot, green)
		FillRect(p, x1-t, top, x1, y(126), green)
		FillRect(p, x0, bot-t, x(30.5), bot, green) // низ до ключа
		FillRect(p, x(34.5), bot-t, x1, bot, green) // низ после ключа
		FillRect(p, x(30.5), y(119), x(30.5)+t, bot, green)
		FillRect(p, x(34.5)-t, y(119), x(34.5), bot, green)
		FillRect(p, x(30.5), y(119), x(34.5), y(119)+t, green)
		FillRect(p, x0, y(117), x1, y(117)+t, theme.Mix(st.Bg, green, 0.6))
		cw := max(t, math.Round(1.6*k))
		for _, v := range []float64{6.5, 9.6, 12.7, 15.8, 18.9, 22, 25.1, 28.2, 37.5, 40.6, 43.7} {
			FillRect(p, x(v)-cw/2, y(120.5), x(v)+cw/2, y(124), green)
		}
		box(x(8), y(14), x(42), y(113), green)
		bars(x(11.5), y(17.5), x(38.5), y(109.5))
	case HDD:
		box(x(3), y(3), x(97), y(127), green)
		for _, s := range [][2]float64{{8.5, 8.5}, {91.5, 8.5}, {8.5, 121.5}, {91.5, 121.5}} {
			ring(x(s[0]), y(s[1]), max(2*t, math.Round(1.5*k)), green)
		}
		cx, cy := x(48), y(48)
		ring(cx, cy, math.Round(40*k), green)
		// Сектора: куски поперёк дорожек, от верха по часовой стрелке, не
		// уже 7°.
		ro, ri := math.Round(36.4*k), math.Round(13.8*k)
		for i, s := range Spans(cells, 7.0/360) {
			a0, a1 := s[0]*2*math.Pi, s[1]*2*math.Pi
			c := cells[i]
			mid, rm := (a0+a1)/2, (ro+ri)/2
			at = append(at, Point{cx + rm*math.Sin(mid), cy - rm*math.Cos(mid)})
			angle := func(px, py float64) float64 {
				return math.Mod(math.Atan2(px-cx, -(py-cy))+2*math.Pi, 2*math.Pi) // 0 — вверх
			}
			dist := func(px, py float64) float64 {
				d, ang := math.Hypot(px-cx, py-cy), angle(px, py)
				if ang < a0 || ang > a1 {
					return -1
				}
				side := min(ang-a0, a1-ang) * d
				if len(cells) > 1 {
					side -= gap / 2
				}
				return min(ro-d, d-ri, side)
			}
			along := func(px, py float64) float64 {
				d, ang := math.Hypot(px-cx, py-cy), angle(px, py)
				if min(ro-d, d-ri) < min(ang-a0, a1-ang)*d {
					return ang * d
				}
				return d
			}
			piece(c, cx-ro, cy-ro, cx+ro, cy+ro, dist, along, nil)
			if c.Cross {
				pt := func(r, a float64) (float64, float64) { return cx + r*math.Sin(a), cy - r*math.Cos(a) }
				in := t + inset
				da0, da1 := a0+(gap/2+in)/ro, a1-(gap/2+in)/ro
				if len(cells) == 1 {
					da0, da1 = a0+math.Pi/8, a1-math.Pi/8
				}
				ax, ay := pt(ri+in, da0)
				bx, by := pt(ro-in, da1)
				p.Line(ax, ay, bx, by, t, 0, c.C)
				ax, ay = pt(ri+in, da1)
				bx, by = pt(ro-in, da0)
				p.Line(ax, ay, bx, by, t, 0, c.C)
			}
		}
		ring(cx, cy, math.Round(9.4*k), green)
		disc(cx, cy, max(t, 2.6*k), green)
		// Головка в покое: рычаг от оси справа внизу, наконечник у края.
		pts := [][2]float64{{87.53, 101.77}, {92.54, 53.92}, {89.58, 53.42}, {78.47, 100.23}}
		for i, a := range pts {
			b := pts[(i+1)%len(pts)]
			p.Line(x(a[0]), y(a[1]), x(b[0]), y(b[1]), t, t/2, green)
		}
		FillRect(p, x(88.4), y(49.1), x(94.1), y(55.6), green)
		px, py := x(83), y(101)
		disc(px, py, math.Round(6.2*k), st.Bg)
		ring(px, py, math.Round(6.2*k), green)
		disc(px, py, max(t, 2.2*k), green)
	default:
		// 2,5" SSD: коробка, внутри рамка с полосами, снизу два разъёма
		// SATA с контактами.
		box(x(3), y(3), x(97), y(115), green)
		box(x(11), y(11), x(89), y(107), green)
		for _, c := range []struct {
			x0, x1 float64
			pins   int
		}{{12, 34, 7}, {40, 88, 15}} {
			box(x(c.x0), y(115)-t, x(c.x1), y(123), green)
			step := (c.x1 - c.x0) / float64(c.pins+1)
			for i := 1; i <= c.pins; i++ {
				v := x(c.x0 + float64(i)*step)
				FillRect(p, v, y(118), v+t, y(120), green)
			}
		}
		bars(x(15), y(15), x(85), y(103))
	}
	return at
}

// FillRect — залитый прямоугольник с гладкими краями.
func FillRect(p *theme.Picture, x0, y0, x1, y1 float64, c color.Color) {
	cov := func(v, a, b float64) float64 { return min(max(min(v-a, b-v)+0.5, 0), 1) }
	p.Fill(x0-1, y0-1, x1+1, y1+1, c, func(px, py float64) float64 { return cov(px, x0, x1) * cov(py, y0, y1) })
}
