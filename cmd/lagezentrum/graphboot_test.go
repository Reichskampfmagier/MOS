package main

import (
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"magicos/internal/theme"
)

// Группы появляются целиком, одна за другой, большие — первыми.
func TestGraphQueue(t *testing.T) {
	d := dataOf(topicGraph())
	at := make([]int32, len(d.rank))
	for i, n := range d.rank {
		at[n] = int32(i)
	}
	size := map[int32]int{}
	for _, g := range d.group {
		size[g]++
	}
	seen, last := map[int32]bool{}, int32(-1)
	for _, i := range at {
		g := d.group[i]
		if g != last && (seen[g] || last >= 0 && size[g] > size[last]) {
			t.Fatal(at, d.group)
		}
		seen[g], last = true, g
	}
}

// Граф открыли — файлы появляются пачками, счёт растёт, в конце видно всё; снова на ту
// же вкладку — без запуска, закрыли и открыли — с ним. Клавиша показывает всё сразу.
func TestGraphBoot(t *testing.T) {
	lv := newLinks(t, "[[а]] и [[б]]\n", "в.md", "г.md", "д.md")
	lv.m.cw, lv.m.ch, lv.m.bgKnown = 10, 20, true
	lv.press1("ctrl+y")
	g := lv.m.graph
	n, steps := -1, 0
	for end := time.Now().Add(5 * time.Second); g.boot && time.Now().Before(end); lv.wait(5 * time.Millisecond) {
		if g.shown.id == 0 {
			continue
		}
		on := len(g.paths) - g.shown.late
		if on < n {
			t.Fatal("точка пропала", on, n)
		}
		if on > n {
			n, steps = on, steps+1
		}
		if len(g.hits) > on {
			t.Fatal("имён больше, чем точек", len(g.hits), on)
		}
	}
	lv.calm()
	if steps < 4 || g.shown.late != 0 || g.booted() != len(g.paths) {
		t.Error("пачек", steps, g.shown.late)
	}
	if s := ansi.Strip(lv.m.render()); !strings.Contains(s, countOf(len(g.paths), "file")) {
		t.Error(s)
	}
	if lv.press1("ctrl+y"); g.boot {
		t.Error("запуск повторился")
	}
	lv.press("ctrl+w")
	if lv.press1("ctrl+y"); !g.boot {
		t.Error("нет запуска")
	}
	lv.wait(100 * time.Millisecond)
	lv.press("0")
	if lv.wait(50 * time.Millisecond); g.boot || g.shown.late != 0 {
		t.Error("клавиша не пропустила запуск", g.shown.late)
	}
}

// Раскладка не готова — точек не больше, чем она успела.
func TestGraphBootWaits(t *testing.T) {
	g := newGraph()
	g.graphData = dataOf(randomGraph(100))
	g.started, g.ready = time.Now().Add(-time.Hour), 0.4
	if n := g.booted(); n != 40 || g.bootStep() == 0 {
		t.Error(n, g.boot)
	}
	g.ready = 1
	if n := g.booted(); n != 100 || g.bootStep() != 0 || g.boot {
		t.Error(n, g.boot)
	}
	s, last := newGraphSim(g.graphData, nil), 0.0
	for !s.done() {
		s.step()
		if p := s.progress(); p < last {
			t.Fatal("назад", last, p)
		} else {
			last = p
		}
	}
	if last != 1 {
		t.Error(last)
	}
}

// Секторы: у каждой группы одна подпись и своя земля, чужой клетки нет ни у кого, и
// каждая точка на подробной карте — на земле своего сектора или у самой границы.
func TestGraphSectors(t *testing.T) {
	d := dataOf(topicGraph())
	s := newGraphSim(d, nil)
	for !s.done() {
		s.step()
	}
	x := sectorsOf(d, s.pos)
	if len(x.list) < 2 || len(x.maps) != sectorMaps {
		t.Fatal(len(x.list))
	}
	for i := 1; i < len(x.list); i++ {
		if len(x.list[i].files) > len(x.list[i-1].files) {
			t.Error("порядок")
		}
	}
	for _, m := range x.maps {
		used := map[vec]int{}
		for n, lot := range m.land {
			for _, r := range lot.rows {
				for a := r.from; a < r.to; a += m.cell {
					if o, ok := used[vec{a, r.at}]; ok {
						t.Fatal("клетка общая", n, o)
					}
					used[vec{a, r.at}] = n
				}
			}
		}
		if m.cell != sectorCell {
			continue
		}
		for i, p := range s.pos {
			cell := vec{math.Floor(p.x/m.cell) * m.cell, math.Floor(p.y/m.cell) * m.cell}
			near := false
			for _, o := range []vec{{}, {m.cell, 0}, {-m.cell, 0}, {0, m.cell}, {0, -m.cell}} {
				n, ok := used[vec{cell.x + o.x, cell.y + o.y}]
				near = near || ok && int32(n) == x.of[i]
			}
			if x.of[i] >= 0 && !near {
				t.Error("точка не дома", i, x.of[i])
			}
		}
	}
	if x := sectorsOf(dataOf([]string{"а.md", "б.md"}, nil), []vec{{}, {9, 9}}); len(x.list) != 0 || x.of[1] != -1 {
		t.Error("сектор из ничего")
	}
	d.paths = slices.Clone(d.paths)
	for i := range d.paths {
		d.paths[i] = "Дом/Сад/" + d.paths[i]
	}
	if s := d.sectorTitle([]int32{0, 1, 2}, 1); s != "Сад" {
		t.Error(s)
	}
}

// Сетка видна при любом масштабе, а числа шкал — круглые: в каждом следующем масштабе
// остаются линии предыдущего.
func TestGraphGrid(t *testing.T) {
	st := theme.New()
	for zoom := 0.002; zoom < 60; zoom *= 1.2 {
		f := graphFrame{cols: 100, rows: 30, cw: 10, ch: 20, view: graphView{zoom, 1234, -99}, bg: st.Bg, gray: st.Gray}
		stand, lie := f.grid(100)
		if len(stand) < 4 || len(stand) > 27 || len(lie) < 2 || len(lie) > 17 {
			if zoom < 14 { // ближе не бывает
				t.Error(zoom, len(stand), len(lie))
			}
		}
		for _, l := range stand {
			if at := (float64(l.unit)*gridUnit-1234)*zoom + 500; math.Abs(at-float64(l.at)) > 1 {
				t.Fatal(l, at)
			}
		}
	}
	if gridText(-0x40) != "-040" || gridText(0x1C0) != "01C0" {
		t.Error(gridText(-0x40))
	}
}
