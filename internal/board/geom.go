package board

import "math"

// Геометрия: прямоугольники карточек и групп и путь стрелки между ними.

type Vec struct{ X, Y float64 }

// Rect — прямоугольник: левый верхний угол и размер.
type Rect struct{ X, Y, W, H float64 }

func (r Rect) Mid() Vec { return Vec{r.X + r.W/2, r.Y + r.H/2} }

// Has — точка внутри.
func (r Rect) Has(p Vec) bool { return p.X >= r.X && p.X < r.X+r.W && p.Y >= r.Y && p.Y < r.Y+r.H }

// Holds — o лежит внутри целиком.
func (r Rect) Holds(o Rect) bool {
	return o.X >= r.X && o.Y >= r.Y && o.X+o.W <= r.X+r.W && o.Y+o.H <= r.Y+r.H
}

// Meets — r и o пересекаются.
func (r Rect) Meets(o Rect) bool {
	return r.X < o.X+o.W && o.X < r.X+r.W && r.Y < o.Y+o.H && o.Y < r.Y+r.H
}

// Join — прямоугольник вокруг обоих; пустой r — это o.
func (r Rect) Join(o Rect) Rect {
	if r == (Rect{}) {
		return o
	}
	x, y := min(r.X, o.X), min(r.Y, o.Y)
	return Rect{x, y, max(r.X+r.W, o.X+o.W) - x, max(r.Y+r.H, o.Y+o.H) - y}
}

// Grow — шире и выше на x и y с каждой стороны.
func (r Rect) Grow(x, y float64) Rect { return Rect{r.X - x, r.Y - y, r.W + 2*x, r.H + 2*y} }

// Around — прямоугольник с противоположными углами a и b.
func Around(a, b Vec) Rect {
	return Rect{min(a.X, b.X), min(a.Y, b.Y), math.Abs(a.X - b.X), math.Abs(a.Y - b.Y)}
}

func (s Side) known() bool { return s == Left || s == Right || s == Top || s == Bottom }

// Out — куда смотрит край.
func (s Side) Out() Vec {
	switch s {
	case Left:
		return Vec{-1, 0}
	case Right:
		return Vec{1, 0}
	case Top:
		return Vec{0, -1}
	}
	return Vec{0, 1}
}

// At — середина края s.
func (r Rect) At(s Side) Vec {
	m, o := r.Mid(), s.Out()
	return Vec{m.X + o.X*r.W/2, m.Y + o.Y*r.H/2}
}

// Toward — край, который смотрит на точку p.
func (r Rect) Toward(p Vec) Side {
	m := r.Mid()
	dx, dy := p.X-m.X, p.Y-m.Y
	if math.Abs(dx)*max(r.H, 1e-9) >= math.Abs(dy)*max(r.W, 1e-9) {
		if dx < 0 {
			return Left
		}
		return Right
	}
	if dy < 0 {
		return Top
	}
	return Bottom
}

// Facing — край, который смотрит на o: тот, между которым и o больше места. Строка вдвое
// выше знака. Места нет ни с какой стороны — по серединам.
func (r Rect) Facing(o Rect) Side {
	x := max(o.X-(r.X+r.W), r.X-(o.X+o.W))
	y := 2 * max(o.Y-(r.Y+r.H), r.Y-(o.Y+o.H))
	switch {
	case x <= 0 && y <= 0:
		return r.Toward(o.Mid())
	case x >= y && o.Mid().X < r.Mid().X:
		return Left
	case x >= y:
		return Right
	case o.Mid().Y < r.Mid().Y:
		return Top
	}
	return Bottom
}

// Sides — какими краями стрелка a соединяет from и to: не выбранный — тот, что смотрит на
// другую сторону.
func (a Arrow) Sides(from, to Rect) (Side, Side) {
	f, t := a.FromSide, a.ToSide
	if !f.known() {
		f = from.Facing(to)
	}
	if !t.known() {
		if t = to.Facing(from); a.FromSide.known() {
			p := from.At(f)
			t = to.Facing(Rect{X: p.X, Y: p.Y})
		}
		if to.Has(from.Mid()) { // карточка внутри группы: край ближе всего к ней
			t = f
		}
	}
	return f, t
}

// Route — путь стрелки формы shape ломаной: из точки a, наружу от края from, в точку b,
// снаружи к краю to. unit — отступ от карточки, прежде чем повернуть.
func Route(shape Shape, a Vec, from Side, b Vec, to Side, unit float64) []Vec {
	switch shape {
	case Straight:
		return []Vec{a, b}
	case Elbow:
		return elbow(a, from.Out(), b, to.Out(), unit)
	}
	d := math.Hypot(b.X-a.X, b.Y-a.Y)
	bend := min(max(d/2, unit), 12*unit)
	o, i := from.Out(), to.Out()
	c, e := Vec{a.X + o.X*bend, a.Y + o.Y*bend}, Vec{b.X + i.X*bend, b.Y + i.Y*bend}
	const n = 24
	out := make([]Vec, 0, n+1)
	for k := range n + 1 {
		t := float64(k) / n
		q := 1 - t
		out = append(out, Vec{q*q*q*a.X + 3*q*q*t*c.X + 3*q*t*t*e.X + t*t*t*b.X, q*q*q*a.Y + 3*q*q*t*c.Y + 3*q*t*t*e.Y + t*t*t*b.Y})
	}
	return out
}

// elbow — ломаная под прямым углом: от каждого края — короткий прямой кусок, между ними —
// самый прямой путь, который ни разу не поворачивает обратно.
func elbow(a, da, b, db Vec, unit float64) []Vec {
	p, q := Vec{a.X + da.X*unit, a.Y + da.Y*unit}, Vec{b.X + db.X*unit, b.Y + db.Y*unit}
	mx, my := (p.X+q.X)/2, (p.Y+q.Y)/2
	best, cost := []Vec(nil), math.Inf(1)
	for _, mid := range [][]Vec{
		{{mx, p.Y}, {mx, q.Y}}, {{p.X, my}, {q.X, my}}, // при равной длине — поворот посередине
		{{q.X, p.Y}}, {{p.X, q.Y}},
	} {
		path := append(append([]Vec{a, p}, mid...), q, b)
		path = straighten(path)
		c := 0.0
		for i := 1; i < len(path); i++ {
			c += math.Abs(path[i].X-path[i-1].X) + math.Abs(path[i].Y-path[i-1].Y)
			if i > 1 {
				c += unit
				if back(path[i-2], path[i-1], path[i]) {
					c += 1e6 * unit
				}
			}
		}
		if c < cost {
			best, cost = path, c
		}
	}
	return best
}

// back — в точке b путь поворачивает назад.
func back(a, b, c Vec) bool {
	x, y, u, v := b.X-a.X, b.Y-a.Y, c.X-b.X, c.Y-b.Y
	return x*u+y*v < 0
}

// straighten — без повторов и точек посреди прямой.
func straighten(path []Vec) []Vec {
	out := path[:1:1]
	for i := 1; i < len(path); i++ {
		p, last := path[i], out[len(out)-1]
		if math.Abs(p.X-last.X)+math.Abs(p.Y-last.Y) < 1e-6 {
			continue
		}
		if n := len(out); n > 1 {
			o := out[n-2]
			cross := (last.X-o.X)*(p.Y-last.Y) - (last.Y-o.Y)*(p.X-last.X)
			if math.Abs(cross) < 1e-6 && !back(o, last, p) {
				out[n-1] = p
				continue
			}
		}
		out = append(out, p)
	}
	return out
}

// Half — середина пути по длине.
func Half(path []Vec) Vec {
	long := 0.0
	for i := 1; i < len(path); i++ {
		long += math.Hypot(path[i].X-path[i-1].X, path[i].Y-path[i-1].Y)
	}
	left := long / 2
	for i := 1; i < len(path); i++ {
		a, b := path[i-1], path[i]
		d := math.Hypot(b.X-a.X, b.Y-a.Y)
		if d >= left && d > 0 {
			return Vec{a.X + (b.X-a.X)*left/d, a.Y + (b.Y-a.Y)*left/d}
		}
		left -= d
	}
	return path[len(path)-1]
}

// Far — расстояние от точки p до пути.
func Far(path []Vec, p Vec) float64 {
	best := math.Inf(1)
	for i := 1; i < len(path); i++ {
		a, b := path[i-1], path[i]
		dx, dy := b.X-a.X, b.Y-a.Y
		t := 0.0
		if d := dx*dx + dy*dy; d > 0 {
			t = min(max(((p.X-a.X)*dx+(p.Y-a.Y)*dy)/d, 0), 1)
		}
		best = min(best, math.Hypot(a.X+dx*t-p.X, a.Y+dy*t-p.Y))
	}
	return best
}
