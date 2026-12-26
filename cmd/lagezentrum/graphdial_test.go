package main

import (
	"fmt"
	"math"
	"slices"
	"testing"
)

// filesIn — n файлов папки dir.
func filesIn(dir string, n int) (out []string) {
	for i := range n {
		out = append(out, fmt.Sprintf("%s/%03d.md", dir, i))
	}
	return out
}

// sectorNames — секторы по порядку.
func sectorNames(d *graphData) (out []string) {
	for _, s := range d.sectors {
		out = append(out, s.dir)
	}
	return out
}

// На кольце два уровня папок; что глубже — в своей папке второго уровня, слои — в папке
// заметки, файлы корня базы — отдельно, в конце.
func TestGraphSectors(t *testing.T) {
	d := dataOf([]string{"б.md", "Право/общее.md", "Право/Римское/а.md", "Право/Римское/Том/Глава/б.md", "дом/я.md", "дом/я.md.layers/слой.md", "Архив/Год/Месяц/а.md"}, nil)
	if got, want := sectorNames(d), []string{"Архив/Год", "дом", "Право", "Право/Римское", ""}; !slices.Equal(got, want) {
		t.Fatalf("%q, нужно %q", got, want)
	}
	if len(d.sectors[1].files) != 2 || len(d.sectors[3].files) != 2 {
		t.Error(d.sectors)
	}
}

// Ни одна папка не больше четверти круга, лишнее делят остальные, и круг полон. Папок
// меньше четырёх — предела нет.
func TestGraphQuarter(t *testing.T) {
	width := func(d *graphData, n int) float64 { return d.sectors[n].to - d.sectors[n].from }
	paths := slices.Concat(filesIn("Berichte", 900), filesIn("а", 10), filesIn("б", 20), filesIn("в", 30), filesIn("г/д", 700))
	d := dataOf(paths, nil)
	for n, s := range d.sectors {
		w := width(d, n)
		if w > 90+1e-9 {
			t.Error(s.dir, w)
		}
		if len(s.files) >= 700 && math.Abs(w-90) > 1e-9 {
			t.Error("большая уже четверти", s.dir, w)
		}
	}
	if last := d.sectors[len(d.sectors)-1].to; math.Abs(last-354.5) > 1e-6 {
		t.Error("круг не полон", last)
	}
	if a, b := width(d, 1), width(d, 2); math.Abs(2*a-b) > 1e-6 { // Berichte, а, б
		t.Error("не по числу файлов", a, b)
	}
	d = dataOf(slices.Concat(filesIn("а", 98), filesIn("б", 1), filesIn("в", 1)), nil)
	if w := width(d, 0); w < 300 {
		t.Error("предел у трёх папок", w)
	}
}

// Чем больше связей, тем ближе к центру; без связей — на краю. Файлы сектора — внутри
// его дуги.
func TestGraphRadius(t *testing.T) {
	paths := filesIn("а", 40)
	var edges [][2]int32
	for i := int32(1); i < 33; i++ {
		edges = append(edges, [2]int32{i, 0})
	}
	edges = append(edges, [2]int32{1, 2})
	d := dataOf(paths, edges)
	r := func(i int) float64 { return math.Hypot(d.pos[i].x, d.pos[i].y) }
	if !(r(0) < r(1) && r(1) < r(3) && r(3) < r(39)) || math.Abs(r(0)-0.204) > 1e-6 || math.Abs(r(3)-0.727) > 1e-6 || math.Abs(r(39)-0.82) > 1e-6 {
		t.Error(r(0), r(1), r(3), r(39))
	}
	for i, a := range d.ang {
		if s := d.sectors[d.of[i]]; a <= s.from || a >= s.to {
			t.Error(i, a, s.from, s.to)
		}
	}
	// Одна связь на всю базу — это не центр.
	if d := dataOf(filesIn("а", 3), [][2]int32{{0, 1}}); math.Hypot(d.pos[0].x, d.pos[0].y) < 0.7 {
		t.Error(d.pos[0])
	}
}
