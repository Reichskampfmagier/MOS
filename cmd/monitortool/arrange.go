package main

import (
	"maps"
	"math"
	"slices"
)

// Расположение мониторов. Они всегда стоят вплотную: без щелей и наложений,
// иначе курсор не прошёл бы с одного на другой.

type rect struct {
	X int `json:"x"`
	Y int `json:"y"`
	W int `json:"w"`
	H int `json:"h"`
}

func (r rect) right() int  { return r.X + r.W }
func (r rect) bottom() int { return r.Y + r.H }

// places — места мониторов по их номеру в наборе.
type places map[int]rect

// side — с какой стороны соседа.
type side int

const (
	left side = iota
	right
	up
	down
)

func (s side) horizontal() bool { return s == left || s == right }

// Выравнивание вдоль соседа: доля от верха (левого края) до низа (правого).
const (
	alignStart  = 0.0
	alignCenter = 0.5
	alignEnd    = 1.0
)

func overlap(a, b rect) bool {
	return a.X < b.right() && b.X < a.right() && a.Y < b.bottom() && b.Y < a.bottom()
}

// sideOf — с какой стороны a вплотную стоит b; false — не касаются.
func sideOf(a, b rect) (side, bool) {
	inY := a.Y < b.bottom() && b.Y < a.bottom()
	inX := a.X < b.right() && b.X < a.right()
	switch {
	case inY && b.X == a.right():
		return right, true
	case inY && b.right() == a.X:
		return left, true
	case inX && b.Y == a.bottom():
		return down, true
	case inX && b.bottom() == a.Y:
		return up, true
	}
	return 0, false
}

// beside — место w×h с этой стороны a. shift — сдвиг вдоль a от её начала.
func beside(a rect, s side, w, h, shift int) rect {
	r := rect{a.X + shift, a.Y + shift, w, h}
	switch s {
	case left:
		r.X = a.X - w
	case right:
		r.X = a.right()
	case up:
		r.Y = a.Y - h
	case down:
		r.Y = a.bottom()
	}
	return r
}

func alignShift(a rect, s side, w, h int, align float64) int {
	if s.horizontal() {
		return int(math.Round(align * float64(a.H-h)))
	}
	return int(math.Round(align * float64(a.W-w)))
}

// keepShift — сдвиг b вдоль a после смены размеров: ровные края и центры
// остаются ровными, иначе сохраняется доля.
func keepShift(a, b rect, s side, na rect, w, h int) int {
	at, al, bl, nal, nbl := b.Y-a.Y, a.H, b.H, na.H, h
	if !s.horizontal() {
		at, al, bl, nal, nbl = b.X-a.X, a.W, b.W, na.W, w
	}
	switch {
	case at == 0 || al == nal && bl == nbl:
		return at
	case at == al-bl:
		return nal - nbl
	case max(2*at-(al-bl), (al-bl)-2*at) <= 1:
		return (nal - nbl) / 2
	}
	f := float64(at+bl) / float64(al+bl)
	n := int(math.Round(f*float64(nal+nbl))) - nbl
	return min(max(n, 1-nbl), nal-1) // касаться хотя бы пикселем
}

func (p places) ids() []int { return slices.Sorted(maps.Keys(p)) }

// order — слева направо, потом сверху вниз.
func (p places) order() []int {
	ids := p.ids()
	slices.SortStableFunc(ids, func(a, b int) int {
		if p[a].X != p[b].X {
			return p[a].X - p[b].X
		}
		return p[a].Y - p[b].Y
	})
	return ids
}

// normal — те же места, левый верхний угол — в нуле.
func (p places) normal() places {
	b := p.bounds()
	out := places{}
	for i, r := range p {
		r.X, r.Y = r.X-b.X, r.Y-b.Y
		out[i] = r
	}
	return out
}

func (p places) bounds() rect {
	var b rect
	first := true
	for _, r := range p {
		if first {
			b, first = r, false
			continue
		}
		x, y := min(b.X, r.X), min(b.Y, r.Y)
		b = rect{x, y, max(b.right(), r.right()) - x, max(b.bottom(), r.bottom()) - y}
	}
	return b
}

// joined — все, до кого можно дойти от start по касаниям.
func (p places) joined(start int) map[int]bool {
	seen := map[int]bool{start: true}
	queue := []int{start}
	for len(queue) > 0 {
		a := queue[0]
		queue = queue[1:]
		for _, b := range p.ids() {
			if _, ok := sideOf(p[a], p[b]); ok && !seen[b] {
				seen[b] = true
				queue = append(queue, b)
			}
		}
	}
	return seen
}

// valid — никто не наложен, и все вплотную.
func (p places) valid() bool {
	ids := p.ids()
	for i, a := range ids {
		for _, b := range ids[i+1:] {
			if overlap(p[a], p[b]) {
				return false
			}
		}
	}
	return len(ids) == 0 || len(p.joined(ids[0])) == len(ids)
}

// row — запасное расположение: в ряд, в том же порядке слева направо.
func (p places) row() places {
	out, x := places{}, 0
	for _, i := range p.order() {
		r := p[i]
		out[i] = rect{x, 0, r.W, r.H}
		x += r.W
	}
	return out
}

// without — места без монитора id, щель после него закрыта.
func (p places) without(id int) places {
	out := maps.Clone(p)
	delete(out, id)
	for range len(out) {
		if len(out) == 0 || out.valid() {
			break
		}
		out = out.pull()
	}
	if !out.valid() {
		out = out.row()
	}
	return out.normal()
}

// pull придвигает ближайший отставший кусок к остальным.
func (p places) pull() places {
	near := p.joined(p.order()[0])
	gap := func(a, b rect) (dx, dy int) {
		return max(b.X-a.right(), a.X-b.right(), 0), max(b.Y-a.bottom(), a.Y-b.bottom(), 0)
	}
	bestA, bestB, best := -1, -1, math.MaxInt
	for _, a := range p.ids() {
		for _, b := range p.ids() {
			if near[a] && !near[b] {
				if dx, dy := gap(p[a], p[b]); dx+dy < best {
					bestA, bestB, best = a, b, dx+dy
				}
			}
		}
	}
	if bestB < 0 {
		return p
	}
	a, b := p[bestA], p[bestB]
	dx, dy := gap(a, b)
	if b.X < a.X {
		dx = -dx
	}
	if b.Y < a.Y {
		dy = -dy
	}
	if inX := a.X < b.right()-dx && b.X-dx < a.right(); !inX || dx != 0 && dy != 0 {
		dy = b.Y - a.Y // стояли наискосок — ставим рядом, верх к верху
	}
	out := maps.Clone(p)
	for i := range p.joined(bestB) {
		r := p[i]
		r.X, r.Y = r.X-dx, r.Y-dy
		out[i] = r
	}
	return out
}

// resize — те же соседи при новых размерах. Кого нет в sizes — выключен,
// кто только появился — справа от остальных.
func (p places) resize(sizes map[int][2]int) places {
	old := maps.Clone(p)
	for _, i := range p.ids() {
		if _, ok := sizes[i]; !ok {
			old = old.without(i)
		}
	}
	out := places{}
	if len(old) > 0 {
		start := old.order()[0]
		out[start] = rect{0, 0, sizes[start][0], sizes[start][1]}
		queue := []int{start}
		for len(queue) > 0 {
			a := queue[0]
			queue = queue[1:]
			for _, b := range old.ids() {
				s, ok := sideOf(old[a], old[b])
				if _, done := out[b]; !ok || done {
					continue
				}
				w, h := sizes[b][0], sizes[b][1]
				out[b] = beside(out[a], s, w, h, keepShift(old[a], old[b], s, out[a], w, h))
				queue = append(queue, b)
			}
		}
		if !out.valid() {
			out = out.row()
		}
	}
	for _, i := range slices.Sorted(maps.Keys(sizes)) {
		if _, done := out[i]; done {
			continue
		}
		r := rect{0, 0, sizes[i][0], sizes[i][1]}
		if len(out) > 0 {
			last := slices.MaxFunc(out.ids(), func(a, b int) int { return out[a].right() - out[b].right() })
			r = beside(out[last], right, r.W, r.H, 0)
		}
		out[i] = r
	}
	return out.normal()
}

// insert ставит id с этой стороны ref; кто мешает — отодвигается дальше.
// false — так поставить нельзя.
func (p places) insert(id, ref int, s side, w, h int, align float64) (places, bool) {
	out := maps.Clone(p)
	a := p[ref]
	r := beside(a, s, w, h, alignShift(a, s, w, h, align))
	busy := false
	for _, o := range p {
		busy = busy || overlap(o, r)
	}
	if busy {
		for i, o := range p {
			switch {
			case s == right && o.X >= a.right():
				o.X += w
			case s == left && o.right() <= a.X:
				o.X -= w
			case s == down && o.Y >= a.bottom():
				o.Y += h
			case s == up && o.bottom() <= a.Y:
				o.Y -= h
			}
			out[i] = o
		}
	}
	out[id] = r
	return out.normal(), out.valid()
}

// moving — перестановка: монитор id стоит у соседа ref.
type moving struct {
	id    int
	rest  places // остальные, без него
	ref   int
	side  side
	align float64
	now   places // как стоят сейчас, вместе с ним
}

// startMove — начать перестановку монитора id; false — двигать не из чего.
func startMove(p places, id int) (moving, bool) {
	r, ok := p[id]
	if !ok || len(p) < 2 {
		return moving{}, false
	}
	m := moving{id: id, rest: p.without(id), now: p}
	for _, a := range p.ids() {
		s, ok := sideOf(p[a], r)
		if a == id || !ok {
			continue
		}
		m.ref, m.side = a, s
		m.align = alignCenter
		at, room := r.Y-p[a].Y, p[a].H-r.H
		if !s.horizontal() {
			at, room = r.X-p[a].X, p[a].W-r.W
		}
		switch at {
		case 0:
			m.align = alignStart
		case room:
			m.align = alignEnd
		}
		return m, true
	}
	return moving{}, false
}

func (m moving) put(ref int, s side, align float64) (moving, bool) {
	r := m.now[m.id]
	next, ok := m.rest.insert(m.id, ref, s, r.W, r.H, align)
	if !ok {
		return m, false
	}
	m.ref, m.side, m.align, m.now = ref, s, align, next
	return m, true
}

// step переносит монитор на сторону d своего соседа, а если он уже там —
// за следующего в ту же сторону.
func (m moving) step(d side) moving {
	far := func(i int) int {
		r := m.rest[i]
		return [...]int{left: -r.X, right: r.right(), up: -r.Y, down: r.bottom()}[d]
	}
	var next []int
	for _, i := range m.rest.ids() {
		if far(i) > far(m.ref) || far(i) == far(m.ref) && i > m.ref {
			next = append(next, i)
		}
	}
	slices.SortStableFunc(next, func(a, b int) int { return far(a) - far(b) })
	if m.side != d {
		next = append([]int{m.ref}, next...)
	}
	for _, ref := range next {
		if n, ok := m.put(ref, d, alignStart); ok {
			return n
		}
	}
	return m
}

// slide выравнивает вдоль соседа: край — центр — другой край.
func (m moving) slide(d side) moving {
	if d.horizontal() == m.side.horizontal() {
		return m
	}
	step := alignCenter
	if d == left || d == up {
		step = -step
	}
	for a := m.align + step; a >= alignStart && a <= alignEnd; a += step {
		if n, ok := m.put(m.ref, m.side, a); ok {
			return n
		}
	}
	return m
}
