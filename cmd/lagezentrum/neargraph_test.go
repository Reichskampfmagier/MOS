package main

import (
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"mos/internal/theme"
)

// nearOn — кадр cols×rows файла p со связями links.
func nearOn(cols, rows int, p string, links map[string][]string) nearFrame {
	out := map[string]bool{}
	for _, q := range links[p] {
		out[q] = true
	}
	st := theme.ForPage(theme.PageSoftBlack)
	near, edges := nearOf(p, out, links)
	return nearFrame{cols: cols, rows: rows, cw: 10, ch: 20, path: p, web: &noteWeb{near: near, edges: edges}, look: lookFor(&st)}
}

var nearLinks = map[string][]string{
	"n.md": {"а.md", "б.md", "в.database"},
	"а.md": {"n.md", "б.md"},
	"б.md": {"г.md"},
	"г.md": {"n.md", "б.md"},
	"д.md": {"г.md"}, // второй круг
}

// Соседи — только прямые, с направлением; линии между ними — по одной.
func TestNearOf(t *testing.T) {
	f := nearOn(44, 18, "n.md", nearLinks)
	want := []nearFile{{"а.md", true, true, 3}, {"б.md", true, false, 4}, {"в.database", true, false, 1}, {"г.md", false, true, 4}}
	if !slices.Equal(f.web.near, want) {
		t.Fatalf("%+v", f.web.near)
	}
	if !slices.Equal(f.web.edges, [][2]int{{0, 1}, {1, 3}}) {
		t.Fatalf("%v", f.web.edges)
	}
}

// Взаимные — сверху, на кого он — справа, кто на него — слева, сам — в центре; при тех же
// файлах всё на тех же местах.
func TestNearPlaces(t *testing.T) {
	f := nearOn(44, 18, "n.md", nearLinks)
	p := f.places()
	mid := p.at[len(p.at)-1]
	if mid != (vec{220, 180}) || len(p.files) != 4 || p.more != 0 {
		t.Fatalf("%+v", p)
	}
	for n, i := range p.files {
		x, at := f.web.near[i], p.at[n]
		if x.out && x.in && (at.y >= mid.y-50 || at.x != mid.x) || x.out && !x.in && at.x <= mid.x+20 || x.in && !x.out && at.x >= mid.x-20 {
			t.Errorf("%s: %v", x.path, at)
		}
	}
	for range 5 {
		if q := nearOn(44, 18, "n.md", maps.Clone(nearLinks)).places(); !slices.Equal(q.at, p.at) || !slices.Equal(q.files, p.files) {
			t.Fatalf("другие места: %+v", q)
		}
	}
}

// Соседей слишком много — видны самые связанные; в любом размере все точки и имена — на
// картинке.
func TestNearMany(t *testing.T) {
	links := map[string][]string{}
	for i := range 60 {
		q := fmt.Sprintf("файл номер %02d.md", i)
		links["n.md"] = append(links["n.md"], q)
		for j := range i % 7 {
			links[q] = append(links[q], fmt.Sprintf("чужой %d.md", j))
		}
	}
	f := nearOn(44, 18, "n.md", links)
	p := f.places()
	if p.more != 60-len(p.files) || p.more == 0 {
		t.Fatalf("%d показано, ещё %d", len(p.files), p.more)
	}
	for _, i := range p.files {
		if f.web.near[i].links < 5 {
			t.Errorf("%+v", f.web.near[i])
		}
	}
	names := newGraphNames()
	for cols := 12; cols < 120; cols += 9 {
		for rows := 4; rows < 60; rows += 7 {
			f := nearOn(cols, rows, "n.md", links)
			f.at = "файл номер 06.md"
			p := f.places()
			for _, q := range p.at {
				if q.x < 0 || q.y < 0 || q.x > float64(cols*10) || q.y > float64(rows*20) {
					t.Fatalf("%d×%d: %v", cols, rows, q)
				}
			}
			if len(drawNear(f, names)) == 0 {
				t.Fatal("кадра нет")
			}
		}
	}
}

// NEAR=файл — посмотреть кадр.
func TestNearLook(t *testing.T) {
	to := os.Getenv("NEAR")
	if to == "" {
		t.Skip()
	}
	links := map[string][]string{"Щука осенью.md": {"Снасти.md", "Озеро Белое.md", "Полка.database", "Приманки на щуку.md"},
		"Озеро Белое.md": {"Щука осенью.md", "Погода.md"}, "Дневник.brht": {"Щука осенью.md", "Озеро Белое.md"}, "Рыбалка.md": {"Щука осенью.md", "Снасти.md", "Озеро Белое.md"}, "Окунь.md": {"Щука осенью.md"}, "Снасти.md": {"Приманки на щуку.md"}}
	f := nearOn(44, 20, "Щука осенью.md", links)
	f.at = "Снасти.md"
	os.WriteFile(to, drawNear(f, newGraphNames()), 0o600)
}

// newNear — база, где n → а, б и б → n, в → n; графика есть, панель открыта.
func newNear(t *testing.T) *live {
	t.Helper()
	withTitle = true
	defer func() { withTitle = false }()
	lv := newLinks(t, "[[а]] и [[б]]\n", "а.md")
	put(t, lv.m.base, "б.md", "[[n]]\n")
	put(t, lv.m.base, "в.md", "[[n]] [[а]]\n")
	lv.m.cw, lv.m.ch, lv.m.ready = 10, 20, true
	lv.update(tea.WindowSizeMsg{Width: 190, Height: 40})
	lv.m.cw, lv.m.ch = 10, 20
	lv.update(treeReadCmd(lv))
	lv.update(readFiles(lv.m.base, nil, nil, nil)())
	lv.pump("связи", func(m model) bool { w := m.factsOf("n.md").links; return w != nil && len(w.near) == 3 })
	lv.pump("кадр", func(m model) bool { return m.nearPic.shown.path == "n.md" && m.nearPic.pending.id == 0 })
	return lv
}

func TestNearLive(t *testing.T) {
	lv := newNear(t)
	lv.press("alt+right")
	if lv.m.panel.near != "а.md" || lv.m.panel.low {
		t.Fatalf("выбран %q", lv.m.panel.near)
	}
	lv.press("up")
	if lv.m.panel.near != "б.md" { // взаимная — сверху
		t.Fatalf("вверх: %q", lv.m.panel.near)
	}
	lv.press("left")
	if lv.m.panel.near != "в.md" {
		t.Fatalf("влево: %q", lv.m.panel.near)
	}
	lv.pump("выбранный на картинке", func(m model) bool { return m.nearPic.shown.at == "в.md" })
	lv.press("enter")
	lv.pump("в", func(m model) bool { return m.file == "в.md" && m.focus == focusEditor })
	if len(lv.m.tabs) != 1 {
		t.Fatalf("вкладки: %v", lv.m.tabs)
	}
	lv.pump("граф в", func(m model) bool { return m.nearPic.shown.path == "в.md" })
	lv.press("ctrl+z")
	lv.pump("обратно", func(m model) bool { return m.file == "n.md" })
	lv.pump("граф n", func(m model) bool { return m.nearPic.shown.path == "n.md" })

	// Мышь: щелчок с Ctrl — в новой вкладке, мимо — ничего.
	f, p := lv.m.nearSpots()
	l := lv.m.layout()
	spot := func(name string) (int, int) {
		for n, i := range p.files {
			if f.web.near[i].path == name {
				return l.sideX + int(p.at[n].x)/10, 1 + int(p.at[n].y)/20
			}
		}
		t.Fatal(name)
		return 0, 0
	}
	x, y := spot("б.md")
	lv.update(tea.MouseMotionMsg{X: x, Y: y})
	if lv.m.focus != focusSide || lv.m.panel.near != "б.md" {
		t.Fatalf("под мышью: %q", lv.m.panel.near)
	}
	lv.update(tea.MouseClickMsg{X: l.sideX + 1, Y: 1, Button: tea.MouseLeft})
	if lv.m.file != "n.md" {
		t.Fatal("щелчок мимо")
	}
	lv.update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft, Mod: tea.ModCtrl})
	lv.pump("новая вкладка", func(m model) bool { return m.file == "б.md" && len(m.tabs) == 2 })
}

// Связей нет — слово под одной точкой; нет картинок — другое.
func TestNearEmpty(t *testing.T) {
	lv := newNear(t)
	put(t, lv.m.base, "один.md", "сам\n")
	lv.update(treeReadCmd(lv))
	lv.update(readFiles(lv.m.base, nil, nil, nil)())
	lv.m = lv.m.openFile("один.md")
	lv.pump("no links", func(m model) bool { return strings.Contains(ansi.Strip(m.render()), "no links") })
	lv.press("alt+right up enter ctrl+enter")
	if lv.m.file != "один.md" || len(lv.m.tabs) != 1 {
		t.Fatalf("открылось %v", lv.m.tabs)
	}
	lv.m.cw = 0
	if !strings.Contains(ansi.Strip(lv.m.render()), "no graphics in this terminal") {
		t.Fatal("без картинок — ни слова")
	}
}
