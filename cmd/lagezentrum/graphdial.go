package main

import (
	"cmp"
	"math"
	"path"
	"slices"
	"strings"

	"magicos/internal/database"
)

// Круг графа: где чьё место. Каждая папка — сектор внешнего кольца, файлы в нём — по
// алфавиту через равный угол; чем больше у файла связей, тем он ближе к центру, а без
// связей — на краю. Считать здесь нечего: место файла видно из папки и числа связей,
// поэтому при тех же файлах граф всегда один и тот же.
//
// Уровней на кольце два: папки корня и вложенные в них; всё, что глубже, — в своей папке
// второго уровня. Единица длины — половина высоты поля.

const (
	dialRim   = 0.873 // кольцо папок
	dialAlone = 0.82  // файлы без связей
	dialOne   = 0.727 // с одной связью
	dialMost  = 0.204 // у кого связей больше всех
	dialLeast = 16    // «больше всех» — хотя бы столько: в маленькой базе в центре пусто

	dialSeam   = 11.0 // разрыв вверху, в градусах: там подписи колец
	dialGap    = 3.0  // между папками корня
	dialSub    = 1.1  // между вложенными
	dialGaps   = 72.0 // все промежутки вместе — не больше: папок бывают сотни
	dialShare  = 90.0 // одной папке — не больше четверти круга
	dialShared = 4    // но только когда папок хотя бы столько
)

// vec — точка на плоскости.
type vec struct{ x, y float64 }

// graphSector — папка на кольце.
type graphSector struct {
	dir      string // от корня базы; "" — файлы самого корня
	root     string // папка корня, где она лежит, или она сама
	files    []int32
	from, to float64 // углы в градусах, от верха по часовой стрелке
	last     int32   // каким по счёту появляется последний её файл (graphboot.go)
}

// name — имя сектора: папка без пути.
func (s graphSector) name() string { return safeName(path.Base(s.dir)) }

// sectorDir — в чьём секторе файл p. Слои — там же, где их заметка.
func sectorDir(p string) string {
	var in []string
	for _, d := range strings.Split(parentOf(p), "/") {
		if d == "" || strings.HasSuffix(d, LayersExt) || len(in) == 2 {
			break
		}
		in = append(in, d)
	}
	return strings.Join(in, "/")
}

// arrange — разложить файлы по кругу: секторы, углы и места.
func (d *graphData) arrange() {
	byDir := map[string]int{}
	d.sectors, d.of = nil, make([]int32, len(d.paths))
	for i, p := range d.paths {
		dir := sectorDir(p)
		n, ok := byDir[dir]
		if !ok {
			n = len(d.sectors)
			byDir[dir] = n
			root, _, _ := strings.Cut(dir, "/")
			d.sectors = append(d.sectors, graphSector{dir: dir, root: root})
		}
		d.sectors[n].files = append(d.sectors[n].files, int32(i))
	}
	// Файлы корня базы — последними: имени у их сектора нет.
	slices.SortFunc(d.sectors, func(a, b graphSector) int {
		return cmp.Or(btoi(a.dir == "")-btoi(b.dir == ""), database.CompareText(a.root, b.root), cmp.Compare(a.root, b.root),
			btoi(a.dir != a.root)-btoi(b.dir != b.root), database.CompareText(a.dir, b.dir), cmp.Compare(a.dir, b.dir))
	})
	roots := 0
	for n, s := range d.sectors {
		roots += btoi(n == 0 || s.root != d.sectors[n-1].root)
		slices.SortFunc(s.files, func(a, b int32) int {
			return cmp.Or(database.CompareText(d.names[a], d.names[b]), cmp.Compare(d.paths[a], d.paths[b]))
		})
		for _, i := range s.files {
			d.of[i] = int32(n)
		}
	}
	gaps := dialGap*float64(roots-1) + dialSub*float64(len(d.sectors)-roots)
	tight := min(dialGaps/max(gaps, 1), 1)
	wide := dialWidths(d.sectors, 360-dialSeam-gaps*tight)

	most := 1
	for i := range d.paths {
		most = max(most, d.links(int32(i)))
	}
	d.most, d.pos, d.ang = most, make([]vec, len(d.paths)), make([]float64, len(d.paths))
	at := dialSeam / 2
	for n := range d.sectors {
		s := &d.sectors[n]
		if n > 0 {
			gap := dialSub
			if s.root != d.sectors[n-1].root {
				gap = dialGap
			}
			at += gap * tight
		}
		s.from, s.to = at, at+wide[n]
		for k, i := range s.files {
			d.ang[i] = s.from + wide[n]*(float64(k)+0.5)/float64(len(s.files))
			d.pos[i] = polar(d.ang[i], dialRadius(d.links(i), most))
		}
		at = s.to
	}
}

// dialWidths — сколько градусов из free каждому сектору: по числу файлов, но не больше
// dialShare; лишнее делят остальные.
func dialWidths(list []graphSector, free float64) []float64 {
	out, full := make([]float64, len(list)), make([]bool, len(list))
	for {
		files, rest, again := 0, free, false
		for n, s := range list {
			if full[n] {
				rest -= dialShare
			} else {
				files += len(s.files)
			}
		}
		for n, s := range list {
			if full[n] {
				continue
			}
			out[n] = rest * float64(len(s.files)) / float64(files)
			if len(list) >= dialShared && out[n] > dialShare {
				out[n], full[n], again = dialShare, true, true
			}
		}
		if !again {
			return out
		}
	}
}

// dialRadius — как далеко от центра файл, у которого links связей, а больше всех — most.
func dialRadius(links, most int) float64 {
	if links == 0 {
		return dialAlone
	}
	return dialOne - (dialOne-dialMost)*math.Log2(float64(links))/math.Log2(float64(max(most, dialLeast)))
}

// polar — место под углом deg на расстоянии r от центра.
func polar(deg, r float64) vec {
	s, c := math.Sincos(deg * math.Pi / 180)
	return vec{r * s, -r * c}
}
