package main

import (
	"hash/fnv"
	"math"
	"slices"
	"time"
)

// Раскладка графа: точки отталкиваются, связанные притягиваются друг к другу, все
// вместе — к середине. Считается шагами с затуханием (как d3-force): сначала точки
// ходят широко, под конец едва двигаются. Отталкивание — по дереву квадратов
// (Барнс — Хат): далёкая кучка точек действует как одна, поэтому и тысячи файлов
// раскладываются за секунды.
//
// Начальное место точки — от имени файла, поэтому при тех же файлах граф всегда
// один и тот же.

// Расстояния — в своих единицах: в пиксели их переводит масштаб (graphView).
const (
	LinkLen    = 30     // между связанными точками
	graphPush  = 45     // сила отталкивания
	graphPull  = 0.07   // притяжение к середине
	graphFar   = 0.045  // то же у файлов без связей: их место — по краям
	graphTheta = 0.81   // насколько далёкой кучке быть одной точкой (квадрат)
	graphCool  = 0.0228 // затухание: около 300 шагов
	graphStop  = 0.001
	graphDamp  = 0.6
	graphWarm  = 0.3                    // связи чуть изменились или точку тащат: сдвинуть, а не раскладывать заново
	GraphFirst = 300 * time.Millisecond // сколько считать, прежде чем показать
	GraphStep  = 16 * time.Millisecond  // и между кадрами потом
	// Точку отпустили — граф сам приходит в равновесие, и это видно: столько шагов за
	// кадр. Не остывает, пока что-то движется, но не дольше graphLive шагов.
	graphPace   = 3
	graphLive   = 400
	graphQuiet  = 0.05 // за шаг: на экране уже не видно
	quadDeepest = 40
)

// vec — точка на плоскости.
type vec struct{ x, y float64 }

// graphSim — раскладка на ходу. Считает её одна команда за раз, поэтому общего ни с
// кем ничего нет.
type graphSim struct {
	pos, vel []vec
	edges    [][2]int32
	deg      []int32
	alpha    float64
	quads    []quad
	held     int32   // точку держат мышью: сама не двигается; -1 — нет
	at       vec     // где держат
	live     int     // сколько ещё шагов не остывать
	paced    bool    // считается не как можно быстрее, а чтобы движение было видно
	speed    float64 // самая быстрая точка за последний шаг
}

// newGraphSim — раскладка точек paths со связями edges. old — где файл был раньше.
func newGraphSim(paths []string, edges [][2]int32, old map[string]vec) *graphSim {
	n := len(paths)
	s := &graphSim{pos: make([]vec, n), vel: make([]vec, n), edges: edges, deg: make([]int32, n), alpha: 1, held: -1}
	for _, e := range edges {
		s.deg[e[0]]++
		s.deg[e[1]]++
	}
	linked := 0
	for _, d := range s.deg {
		linked += int(min(d, 1))
	}
	in := LinkLen * math.Sqrt(float64(linked)) / 2
	out := LinkLen * math.Sqrt(float64(n)) / 2
	fresh := make([]bool, n)
	known := 0
	for i, p := range paths {
		if at, ok := old[p]; ok {
			s.pos[i] = at
			known++
			continue
		}
		fresh[i] = true
		h := fnv.New64a()
		h.Write([]byte(p))
		x := h.Sum64()
		x ^= x >> 33 // у похожих имён похожи и суммы: перемешать
		x *= 0xff51afd7ed558ccd
		x ^= x >> 33
		a, r := float64(x&0xffffffff)/(1<<32)*2*math.Pi, float64(x>>32)/(1<<32)
		if s.deg[i] > 0 {
			r = in * math.Sqrt(r)
		} else { // без связей — кольцом вокруг
			r = math.Sqrt(in*in+r*(out*out-in*in)) + LinkLen
		}
		s.pos[i] = vec{r * math.Cos(a), r * math.Sin(a)}
	}
	if known*2 > n {
		s.alpha = graphWarm
		sum, cnt := map[int32]vec{}, map[int32]float64{} // новый — рядом с теми, с кем связан
		for _, e := range edges {
			for _, x := range [2][2]int32{e, {e[1], e[0]}} {
				if a, b := x[0], x[1]; fresh[a] && !fresh[b] {
					sum[a] = vec{sum[a].x + s.pos[b].x, sum[a].y + s.pos[b].y}
					cnt[a]++
				}
			}
		}
		for i, c := range cnt {
			p := s.pos[i]
			l := max(math.Hypot(p.x, p.y), 1)
			s.pos[i] = vec{sum[i].x/c + p.x/l*LinkLen, sum[i].y/c + p.y/l*LinkLen}
		}
	}
	return s
}

func (s *graphSim) done() bool {
	return s.alpha < graphStop || len(s.pos) < 2 || s.paced && s.speed < graphQuiet
}

// heat — равновесие нарушено: прийти к нему заново, на глазах.
func (s *graphSim) heat() {
	s.alpha, s.live, s.paced, s.speed = max(s.alpha, graphWarm), graphLive, true, math.Inf(1)
}

// run — считать не дольше d; ответ — где точки теперь.
func (s *graphSim) run(d time.Duration) []vec {
	end := time.Now().Add(d)
	for i := 0; !s.done() && time.Now().Before(end); i++ {
		if s.paced && i == graphPace {
			time.Sleep(time.Until(end))
			break
		}
		s.step()
	}
	return slices.Clone(s.pos)
}

func (s *graphSim) step() {
	if s.live > 0 {
		s.live--
	} else {
		s.alpha -= s.alpha * graphCool
	}
	for _, e := range s.edges {
		a, b := e[0], e[1]
		dx := s.pos[b].x + s.vel[b].x - s.pos[a].x - s.vel[a].x
		dy := s.pos[b].y + s.vel[b].y - s.pos[a].y - s.vel[a].y
		l := max(math.Hypot(dx, dy), 1e-6)
		da, db := float64(s.deg[a]), float64(s.deg[b])
		k := (l - LinkLen) / l * s.alpha / min(da, db)
		w := da / (da + db)
		s.vel[b].x -= dx * k * w
		s.vel[b].y -= dy * k * w
		s.vel[a].x += dx * k * (1 - w)
		s.vel[a].y += dy * k * (1 - w)
	}
	s.build()
	s.speed = 0
	for i := range s.pos {
		s.push(int32(i))
		pull := graphPull
		if s.deg[i] == 0 {
			pull = graphFar
		}
		s.vel[i].x -= s.pos[i].x * pull * s.alpha
		s.vel[i].y -= s.pos[i].y * pull * s.alpha
	}
	for i := range s.pos {
		s.vel[i].x *= graphDamp
		s.vel[i].y *= graphDamp
		if int32(i) == s.held {
			s.pos[i], s.vel[i] = s.at, vec{}
			continue
		}
		s.pos[i].x += s.vel[i].x
		s.pos[i].y += s.vel[i].y
		s.speed = max(s.speed, math.Hypot(s.vel[i].x, s.vel[i].y))
	}
}

// quad — квадрат со стороной size: сколько в нём точек, их сумма (потом середина) и
// четверти; body — единственная точка в нём, -1 — их больше.
type quad struct {
	x, y, mass, size float64
	kids             [4]int32
	body             int32
}

func (s *graphSim) build() {
	lo, hi := vec{math.Inf(1), math.Inf(1)}, vec{math.Inf(-1), math.Inf(-1)}
	for _, p := range s.pos {
		lo, hi = vec{min(lo.x, p.x), min(lo.y, p.y)}, vec{max(hi.x, p.x), max(hi.y, p.y)}
	}
	size := max(hi.x-lo.x, hi.y-lo.y, 1)
	s.quads = append(s.quads[:0], quad{size: size, body: -1})
	for i, p := range s.pos {
		at, mid, half := int32(0), vec{lo.x + size/2, lo.y + size/2}, size/2
		for deep := 0; ; deep++ {
			q := &s.quads[at]
			if q.mass == 0 {
				q.x, q.y, q.mass, q.body = p.x, p.y, 1, int32(i)
				break
			}
			if deep == quadDeepest { // почти в одном месте
				q.x, q.y, q.mass, q.body = q.x+p.x, q.y+p.y, q.mass+1, -1
				break
			}
			quarter := func(p vec) (int, vec) {
				k, m := 0, vec{mid.x - half/2, mid.y - half/2}
				if p.x >= mid.x {
					k, m.x = 1, mid.x+half/2
				}
				if p.y >= mid.y {
					k, m.y = k+2, mid.y+half/2
				}
				return k, m
			}
			if b := q.body; b >= 0 { // прежняя точка — в свою четверть
				k, _ := quarter(s.pos[b])
				q.body, q.kids[k] = -1, int32(len(s.quads))
				s.quads = append(s.quads, quad{x: s.pos[b].x, y: s.pos[b].y, mass: 1, size: half, body: b})
				q = &s.quads[at]
			}
			q.x, q.y, q.mass = q.x+p.x, q.y+p.y, q.mass+1
			k, m := quarter(p)
			if q.kids[k] == 0 {
				q.kids[k] = int32(len(s.quads))
				s.quads = append(s.quads, quad{size: half, body: -1})
			}
			at, mid, half = s.quads[at].kids[k], m, half/2
		}
	}
	for i := range s.quads {
		q := &s.quads[i]
		q.x, q.y = q.x/q.mass, q.y/q.mass
	}
}

// push — отталкивание точки i от остальных.
func (s *graphSim) push(i int32) {
	var stack [4 * quadDeepest]int32
	p, v := s.pos[i], s.vel[i]
	for n := 1; n > 0; {
		n--
		q := &s.quads[stack[n]]
		dx, dy := q.x-p.x, q.y-p.y
		l := dx*dx + dy*dy
		if q.kids != [4]int32{} && q.size*q.size >= l*graphTheta {
			for _, k := range q.kids {
				if k != 0 {
					stack[n] = k
					n++
				}
			}
			continue
		}
		if q.body == i || l == 0 {
			continue
		}
		if l < 1 {
			l = math.Sqrt(l)
		}
		k := graphPush * q.mass * s.alpha / l
		v.x -= dx * k
		v.y -= dy * k
	}
	s.vel[i] = v
}
