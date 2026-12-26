package main

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
)

// Секторы появляются один за другим по кругу, в секторе — сначала самые связанные.
func TestGraphQueue(t *testing.T) {
	d := dataOf(slices.Concat(filesIn("а", 3), filesIn("б", 4)), [][2]int32{{5, 6}, {5, 4}, {2, 0}, {2, 1}})
	if !slices.Equal(d.rank, []int32{1, 2, 0, 6, 4, 3, 5}) || d.sectors[0].last != 2 || d.sectors[1].last != 6 {
		t.Error(d.rank, d.sectors)
	}
}

// Граф открыли — файлы появляются пачками, счёт растёт, в конце видно всё; снова на ту
// же вкладку — без запуска, закрыли и открыли — с ним. Клавиша показывает всё сразу.
func TestGraphBoot(t *testing.T) {
	lv := newLinks(t, "[[а]] и [[б]]\n", "в.md", "г.md", "д.md")
	lv.m.cw, lv.m.ch, lv.m.ready = 10, 20, true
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
		if n := len(slices.DeleteFunc(slices.Clone(g.hits), func(h graphLabel) bool { return h.node < 0 })); n > on {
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
	lv.typ(txt("+")...)
	lv.pump("клавиша пропускает запуск", func(model) bool { return !g.boot && g.shown.id != 0 && g.shown.late == 0 })

}
