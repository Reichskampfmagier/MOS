package main

import (
	"math"
	"slices"
	"time"
)

// Раскладка графа. Сначала — веером по ветвям (graphtree.go): они не пересекаются.
// Потом точки отталкиваются, связанные притягиваются, все вместе — к середине, и форма
// выравнивается. Считается шагами с затуханием (как d3-force): под конец точки едва
// двигаются. Отталкивание — по дереву квадратов (Барнс — Хат): далёкая кучка точек
// действует как одна, поэтому и тысячи файлов раскладываются за секунды.
//
// Случайного здесь ничего нет: при тех же файлах граф всегда один и тот же.

// Расстояния — в своих единицах: в пиксели их переводит масштаб (graphView).
const (
	LinkLen     = 30          // между связанными точками
	graphPush   = 45          // сила отталкивания
	graphPull   = 0.07        // притяжение к середине
	graphFar    = 0.045       // то же у файлов без связей: их место — по краям
	graphTheta  = 0.81        // насколько далёкой кучке быть одной точкой (квадрат)
	graphCool   = 0.0228      // затухание: около 300 шагов
	graphApart  = 3 * LinkLen // между группами
	graphWeak   = 0.05        // во сколько раз слабее тянет связь, которая не ветвь
	graphHeavy  = 0.3         // на столько сильнее отталкивает файл за каждую ветвь
	graphStart  = 0.5         // первые места уже хороши: не разбрасывать
	graphStop   = 0.001
	graphDamp   = 0.6
	graphWarm   = 0.3                    // связи чуть изменились или точку тащат: сдвинуть, а не раскладывать заново
	GraphFirst  = 300 * time.Millisecond // сколько считать, прежде чем показать
	GraphStep   = 16 * time.Millisecond  // и между кадрами потом
	quadDeepest = 40
)

// Точку тащат или отпустили — граф приходит в равновесие на глазах, поэтому спокойно:
// силы слабее, шагов за кадр немного, и быстрее graphFast ничто не летит. Каждую точку
// слегка тянет туда, где она улеглась: далёкие почти не шевелятся, а форма
// возвращается та же. Считается, пока что-то движется, но не дольше graphLive шагов.
const (
	graphPace  = 2
	graphCalm  = 0.1
	graphFast  = 3    // за шаг
	graphHome  = 0.1  // как тянет на своё место
	graphQuiet = 0.02 // за шаг: на экране уже не видно
	graphStill = 10   // столько тихих шагов подряд — улеглось
	graphLive  = 800
)

// vec — точка на плоскости.
type vec struct{ x, y float64 }

// graphSim — раскладка на ходу. Считает её одна команда за раз, поэтому общего ни с
// кем ничего нет.
type graphSim struct {
	pos, vel []vec
	edges    [][2]int32
	springs  []spring
	mass     []float64 // насколько сильно точка отталкивает
	deg      []int32
	alpha    float64
	quads    []quad
	home     []vec   // где точки улеглись: туда они и возвращаются
	held     int32   // точку держат мышью: сама не двигается; -1 — нет
	at       vec     // где держат
	live     int     // сколько ещё шагов не остывать
	paced    bool    // считается не как можно быстрее, а чтобы движение было видно
	speed    float64 // самая быстрая точка за последний шаг
	still    int     // сколько шагов подряд ничего не движется
}

// spring — связь как пружина: длина и сила. Ветвь держит длину в обе стороны,
// остальные только не дают разойтись слишком далеко.
type spring struct {
	long, pull, part float64 // part — какую долю сдвига берёт на себя второй конец
	branch           bool
}

// newGraphSim — раскладка точек d. old — где файл был раньше.
func newGraphSim(d graphData, old map[string]vec) *graphSim {
	n := len(d.paths)
	s := &graphSim{vel: make([]vec, n), edges: d.edges, springs: make([]spring, len(d.edges)), deg: make([]int32, n), alpha: 1, held: -1}
	twigs := make([]int32, n) // ветвей у файла
	for i, e := range d.edges {
		s.deg[e[0]]++
		s.deg[e[1]]++
		if d.branch[i] {
			twigs[e[0]]++
			twigs[e[1]]++
		}
	}
	for i, e := range d.edges {
		x := spring{long: LinkLen, branch: d.branch[i]}
		a, b := float64(s.deg[e[0]]), float64(s.deg[e[1]])
		if x.branch {
			a, b = float64(twigs[e[0]]), float64(twigs[e[1]])
		}
		x.pull, x.part = 1/min(a, b), a/(a+b)
		if d.group[e[0]] != d.group[e[1]] && min(twigs[e[0]], twigs[e[1]]) > 1 { // лист — всегда у своей ветви
			x.long = graphApart
		}
		if !x.branch {
			x.pull *= graphWeak
		}
		s.springs[i] = x
	}
	s.mass = make([]float64, n)
	for i := range s.mass {
		s.mass[i] = 1 + graphHeavy*float64(twigs[i])
	}
	s.pos = spread(n, d.edges, d.branch, func(e int) float64 { return s.springs[e].long })
	s.alpha, s.live, s.speed = graphStart, min(max(300_000/max(n, 1), 150), 1500), math.Inf(1)
	known := 0
	fresh := make([]bool, n)
	for i, p := range d.paths {
		if at, ok := old[p]; ok {
			s.pos[i] = at
			known++
		} else {
			fresh[i] = true
		}
	}
	if known*2 > n {
		s.alpha = graphWarm
		sum, cnt := map[int32]vec{}, map[int32]float64{} // новый — рядом с теми, с кем связан
		for _, e := range d.edges {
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
	return s.alpha < graphStop || len(s.pos) < 2 || s.paced && s.still > graphStill
}

// heat — равновесие нарушено: прийти к нему заново, на глазах.
func (s *graphSim) heat() {
	if s.home == nil {
		s.home = slices.Clone(s.pos)
	}
	s.alpha, s.live, s.paced, s.speed = graphCalm, graphLive, true, math.Inf(1)
	s.still = 0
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
	if s.live > 0 && s.speed > graphQuiet {
		s.live--
	} else {
		s.alpha -= s.alpha * graphCool
	}
	for i, e := range s.edges {
		a, b, x := e[0], e[1], &s.springs[i]
		dx := s.pos[b].x + s.vel[b].x - s.pos[a].x - s.vel[a].x
		dy := s.pos[b].y + s.vel[b].y - s.pos[a].y - s.vel[a].y
		l := max(math.Hypot(dx, dy), 1e-6)
		if l < x.long && !x.branch {
			continue
		}
		k := (l - x.long) / l * s.alpha * x.pull
		s.vel[b].x -= dx * k * x.part
		s.vel[b].y -= dy * k * x.part
		s.vel[a].x += dx * k * (1 - x.part)
		s.vel[a].y += dy * k * (1 - x.part)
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
		if s.home != nil {
			s.vel[i].x += (s.home[i].x - s.pos[i].x) * graphHome * s.alpha
			s.vel[i].y += (s.home[i].y - s.pos[i].y) * graphHome * s.alpha
		}
	}
	for i := range s.pos {
		s.vel[i].x *= graphDamp
		s.vel[i].y *= graphDamp
		if int32(i) == s.held {
			s.pos[i], s.vel[i] = s.at, vec{}
			continue
		}
		if v := math.Hypot(s.vel[i].x, s.vel[i].y); s.paced && v > graphFast {
			s.vel[i] = vec{s.vel[i].x / v * graphFast, s.vel[i].y / v * graphFast}
		}
		s.pos[i].x += s.vel[i].x
		s.pos[i].y += s.vel[i].y
		s.speed = max(s.speed, math.Hypot(s.vel[i].x, s.vel[i].y))
	}
	s.still++
	if s.speed > graphQuiet {
		s.still = 0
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
		m1 := s.mass[i]
		at, mid, half := int32(0), vec{lo.x + size/2, lo.y + size/2}, size/2
		for deep := 0; ; deep++ {
			q := &s.quads[at]
			if q.mass == 0 {
				q.x, q.y, q.mass, q.body = p.x*m1, p.y*m1, m1, int32(i)
				break
			}
			if deep == quadDeepest { // почти в одном месте
				q.x, q.y, q.mass, q.body = q.x+p.x*m1, q.y+p.y*m1, q.mass+m1, -1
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
				s.quads = append(s.quads, quad{x: s.pos[b].x * s.mass[b], y: s.pos[b].y * s.mass[b], mass: s.mass[b], size: half, body: b})
				q = &s.quads[at]
			}
			q.x, q.y, q.mass = q.x+p.x*m1, q.y+p.y*m1, q.mass+m1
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
