package main

import (
	"cmp"
	"fmt"
	"math"
	"path"
	"slices"

	"github.com/charmbracelet/x/ansi"
)

// Секторы — территория групп файлов (graphGroups) на карте: плоскость делится на
// клетки, у клетки один хозяин. Граница идёт по сторонам клеток, пунктиром, поэтому
// секторы не налезают друг на друга. Номера — по величине: 01 — самый большой.
//
// Карт несколько: чем дальше граф, тем крупнее клетки — издалека видна форма, а не
// изломы. Считаются они, когда точки улеглись: пока граф движется, границы стоят на
// месте.

const (
	sectorCell  = LinkLen / 2    // клетка самой подробной карты; у следующей — вдвое больше
	sectorMaps  = 5              // сколько карт
	sectorSeen  = 0.55           // клетка на экране — не мельче, в строках
	sectorFar   = 1.15 * LinkLen // дальше от точек группы её земли нет
	sectorLeast = 4              // меньше файлов — не сектор
	sectorDash  = 3              // пунктир границы, в пикселях
	sectorEdge  = 0.75           // её яркость от яркости связи
	sectorTag   = 0.45           // и яркость плашки с номером
	sectorScan  = 4              // земля сектора под мышью — в полоску: строка из стольких
	sectorLand  = 0.3            // и яркость полосок
)

// graphSectors — все секторы; не меняются, а заменяются.
type graphSectors struct {
	list []graphSector
	of   []int32 // сектор точки; -1 — нет
	maps []sectorMap
}

type graphSector struct {
	title string
	files []int32
	last  int32 // какой по счёту появляется последний её файл (graphboot.go)
	hub   int32 // самый связанный файл
}

// sectorMap — карта из клеток размером cell: земля каждого сектора.
type sectorMap struct {
	cell float64
	land []sectorLot
}

type sectorLot struct {
	at    vec        // где подпись: на границе, над самым связанным файлом
	wide  float64    // ширина земли
	edges []landEdge // граница
	rows  []landEdge // земля: ряды клеток
}

// landEdge — отрезок по сторонам клеток: стоячий или лежачий, на месте at от from до to.
type landEdge struct {
	stand        bool
	at, from, to float64
}

// sectorsOf — секторы графа, точки которого стоят в pos.
func sectorsOf(d graphData, pos []vec) *graphSectors {
	s := &graphSectors{of: make([]int32, len(pos))}
	files := map[int32][]int32{}
	for i, g := range d.group {
		s.of[i] = -1
		files[g] = append(files[g], int32(i))
	}
	for _, list := range files {
		if len(list) >= sectorLeast {
			s.list = append(s.list, graphSector{files: list, hub: -1})
		}
	}
	if len(s.list) == 0 {
		return s
	}
	slices.SortFunc(s.list, func(a, b graphSector) int {
		return cmp.Or(len(b.files)-len(a.files), int(a.files[0]-b.files[0]))
	})
	for n, x := range s.list {
		for _, i := range x.files {
			s.of[i] = int32(n)
			s.list[n].last = max(s.list[n].last, d.rank[i])
		}
	}
	for _, i := range d.order {
		if n := s.of[i]; n >= 0 && s.list[n].hub < 0 {
			s.list[n].hub = i
		}
	}
	for n := range s.list {
		s.list[n].title = d.sectorTitle(s.list[n].files, s.list[n].hub)
	}
	s.maps = make([]sectorMap, sectorMaps)
	inParallel(sectorMaps, 1, func(from, to int) {
		for i := from; i < to; i++ {
			s.maps[i] = s.chart(pos, sectorCell*math.Pow(2, float64(i)), i > 0)
		}
	})
	return s
}

// landGrid — клетки карты; считаются от начала координат: точка чуть сдвинулась —
// граница та же. По краям всегда пусто.
type landGrid struct {
	cell         float64
	x0, y0, w, h int
	owner        []int32 // -1 — ничья
}

func (g *landGrid) of(p vec) (x, y int) {
	return int(math.Floor(p.x/g.cell)) - g.x0, int(math.Floor(p.y/g.cell)) - g.y0
}

// chart — карта с клетками cell. rough — крупная: клетка у той группы, чьих точек
// вокруг больше, а не у ближайшей, и без мелких осколков.
func (s *graphSectors) chart(pos []vec, cell float64, rough bool) sectorMap {
	far := max(sectorFar, 0.8*cell)
	lo, hi := pos[s.list[0].hub], pos[s.list[0].hub]
	for i, p := range pos {
		if s.of[i] >= 0 {
			lo, hi = vec{min(lo.x, p.x), min(lo.y, p.y)}, vec{max(hi.x, p.x), max(hi.y, p.y)}
		}
	}
	g := &landGrid{cell: cell, x0: int(math.Floor((lo.x-far)/cell)) - 1, y0: int(math.Floor((lo.y-far)/cell)) - 1}
	g.w, g.h = int(math.Ceil((hi.x+far)/cell))-g.x0+2, int(math.Ceil((hi.y+far)/cell))-g.y0+2
	g.owner = make([]int32, g.w*g.h)
	best, mine := make([]float64, g.w*g.h), make([]float64, g.w*g.h)
	for i := range g.owner {
		g.owner[i] = -1
	}
	reach := int(math.Ceil(far / cell))
	for n, x := range s.list { // чем точки ближе и чем их больше, тем сильнее их группа
		var touched []int
		for _, i := range x.files {
			p := pos[i]
			cx, cy := g.of(p)
			for y := max(cy-reach, 1); y <= min(cy+reach, g.h-2); y++ {
				for x := max(cx-reach, 1); x <= min(cx+reach, g.w-2); x++ {
					dx, dy := (float64(x+g.x0)+0.5)*cell-p.x, (float64(y+g.y0)+0.5)*cell-p.y
					near := 1 - (dx*dx+dy*dy)/(far*far)
					if near <= 0 {
						continue
					}
					c := y*g.w + x
					if mine[c] == 0 {
						touched = append(touched, c)
					}
					if rough {
						mine[c] += near
					} else {
						mine[c] = max(mine[c], near)
					}
				}
			}
		}
		for _, c := range touched {
			if mine[c] > best[c] {
				best[c], g.owner[c] = mine[c], int32(n)
			}
			mine[c] = 0
		}
	}
	if rough {
		g.smooth()
	}
	m := sectorMap{cell: cell, land: make([]sectorLot, len(s.list))}
	g.borders(m.land)
	for n := range m.land {
		p := pos[s.list[n].hub]
		cx, cy := g.of(p)
		for cy > 0 && g.owner[cy*g.w+cx] == int32(n) {
			cy--
		}
		m.land[n].at = vec{p.x, float64(cy+1+g.y0) * cell}
	}
	return m
}

// smooth — клетка, вокруг которой почти все чужие, достаётся им.
func (g *landGrid) smooth() {
	was := slices.Clone(g.owner)
	for y := 1; y < g.h-1; y++ {
		for x := 1; x < g.w-1; x++ {
			c := y*g.w + x
			var who [8]int32
			for i, o := range [8]int{-g.w - 1, -g.w, -g.w + 1, -1, 1, g.w - 1, g.w, g.w + 1} {
				who[i] = was[c+o]
			}
			for _, a := range who[:4] { // большинство хоть раз да попадётся в половине
				n := 0
				for _, b := range who {
					if a == b {
						n++
					}
				}
				if n >= 5 {
					g.owner[c] = a
					break
				}
			}
		}
	}
}

// borders — границы и ряды клеток каждого хозяина.
func (g *landGrid) borders(land []sectorLot) {
	last := make([]landEdge, len(land)) // отрезки подряд — один отрезок
	flush := func(n int32) {
		if last[n].to > last[n].from {
			land[n].edges = append(land[n].edges, last[n])
		}
		last[n] = landEdge{}
	}
	add := func(n int32, stand bool, at, from int) {
		if n < 0 {
			return
		}
		a, b, c := float64(at)*g.cell, float64(from)*g.cell, float64(from+1)*g.cell
		if l := &last[n]; l.to > l.from && l.stand == stand && l.at == a && l.to == b {
			l.to = c
			return
		}
		flush(n)
		last[n] = landEdge{stand, a, b, c}
	}
	for y := 1; y < g.h; y++ {
		for x := range g.w {
			if a, b := g.owner[(y-1)*g.w+x], g.owner[y*g.w+x]; a != b {
				add(a, false, y+g.y0, x+g.x0)
				add(b, false, y+g.y0, x+g.x0)
			}
		}
	}
	for x := 1; x < g.w; x++ {
		for y := range g.h {
			if a, b := g.owner[y*g.w+x-1], g.owner[y*g.w+x]; a != b {
				add(a, true, x+g.x0, y+g.y0)
				add(b, true, x+g.x0, y+g.y0)
			}
		}
	}
	left, right := make([]float64, len(land)), make([]float64, len(land))
	for i := range land {
		flush(int32(i))
		left[i], right[i] = math.Inf(1), math.Inf(-1)
	}
	for y := range g.h {
		for x := 0; x < g.w; x++ {
			n := g.owner[y*g.w+x]
			if n < 0 {
				continue
			}
			from := x
			for x+1 < g.w && g.owner[y*g.w+x+1] == n {
				x++
			}
			a, b := float64(from+g.x0)*g.cell, float64(x+1+g.x0)*g.cell
			land[n].rows = append(land[n].rows, landEdge{false, float64(y+g.y0) * g.cell, a, b})
			left[n], right[n] = min(left[n], a), max(right[n], b)
		}
	}
	for i := range land {
		land[i].wide = max(right[i]-left[i], 0)
	}
}

// sectorMap — какая карта годится этому масштабу.
func (f graphFrame) sectorMap() sectorMap {
	for _, m := range f.sectors.maps {
		if m.cell*f.view.zoom >= sectorSeen*float64(f.ch) {
			return m
		}
	}
	return f.sectors.maps[len(f.sectors.maps)-1]
}

// sectorTitle — как зовут группу: по папке, где лежит больше половины её файлов, а
// такой нет — по самому связанному файлу hub.
func (d graphData) sectorTitle(files []int32, hub int32) string {
	count := map[string]int{}
	for _, i := range files {
		dir := path.Dir(d.paths[i])
		if count[dir]++; count[dir]*2 > len(files) && dir != "." {
			return safeName(path.Base(dir))
		}
	}
	return d.names[hub]
}

// sectorNo — номер сектора n.
func sectorNo(n int32) string { return fmt.Sprintf("%02d", n+1) }

// spans — отрезки list на картинке: do получает место в пикселях, zero — от чего
// считать пунктир, чтобы он ехал вместе с видом.
func (f graphFrame) spans(list []landEdge, do func(stand bool, at, from, to, zero int)) {
	o := f.place(vec{})
	for _, e := range list {
		along, across := o.x, o.y
		if e.stand {
			along, across = o.y, o.x
		}
		do(e.stand, int(across+e.at*f.view.zoom), int(along+e.from*f.view.zoom), int(along+e.to*f.view.zoom), int(along))
	}
}

// drawBorder — граница сектора краской c; up — на сколько полоса ниже начала картинки.
func (f graphFrame) drawBorder(k *ink, x sectorLot, c uint8, up int) {
	f.spans(x.edges, func(stand bool, at, from, to, zero int) {
		if stand {
			k.rule(true, at, from-up, to-up, c, sectorDash, zero-up)
		} else {
			k.rule(false, at-up, from, to, c, sectorDash, zero)
		}
	})
}

// drawLand — земля сектора в полоску.
func (f graphFrame) drawLand(k *ink, x sectorLot, cell float64, c uint8) {
	o, z := f.place(vec{}), f.view.zoom
	for _, r := range x.rows {
		for y := max(int(o.y+r.at*z), 0); y < min(int(o.y+(r.at+cell)*z), k.h); y++ {
			if (y-int(o.y))%sectorScan == 0 { // полоски едут вместе с видом
				k.rule(false, y, int(o.x+r.from*z), int(o.x+r.to*z), c, 0, 0)
			}
		}
	}
}

// tag — подпись сектора n: номер на плашке и имя; w — сколько в ней знаков.
func (s *graphSectors) tag(n int32) (no, title string, w float64) {
	no, title = sectorNo(n), shortName(s.list[n].title)
	return no, title, float64(len(no)+2) + 1 + float64(ansi.StringWidth(title))
}

// drawTag — подпись сектора на месте l.
func (k *ink) drawTag(l graphLabel, no, title string, px int, cw float64, plate, digit, word uint8, names *graphNames) {
	x, y, w := int(l.x0), int(l.y0), int(float64(len(no)+2)*cw)
	for j := y; j < y+px; j++ {
		for i := x; i < x+w; i++ {
			if i >= 0 && j >= 0 && i < k.w && j < k.h {
				k.pix[j*k.w+i] = plate
			}
		}
	}
	pic := names.pic(no, px, int(math.Ceil(float64(len(no))*cw)))
	for j := range pic.Rect.Dy() {
		for i := range pic.Rect.Dx() {
			k.blend(x+int(cw)+i, y+j, digit, float64(pic.Pix[j*pic.Stride+i])/255)
		}
	}
	if title == "" {
		return
	}
	l.x0 += float64(len(no)+3) * cw
	k.name(l, names.pic(title, px, int(math.Ceil(float64(ansi.StringWidth(title))*cw))), word)
}
