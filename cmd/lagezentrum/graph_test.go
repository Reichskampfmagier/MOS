package main

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"mos/internal/theme"
)

// randomGraph — n файлов; ссылаются чаще на первые (как в настоящих базах).
func randomGraph(n int) ([]string, [][2]int32) {
	r := rand.New(rand.NewSource(1))
	var paths []string
	var edges [][2]int32
	for i := range n {
		paths = append(paths, fmt.Sprintf("Папка/Файл номер %d.md", i))
		if i > 0 && i%4 != 0 {
			for range 1 + r.Intn(2) {
				edges = append(edges, [2]int32{int32(float64(i) * math.Pow(r.Float64(), 3)), int32(i)})
			}
		}
	}
	return paths, edges
}

func dataOf(paths []string, edges [][2]int32) *graphData {
	return newGraphData(paths, slices.Clone(edges), make([]time.Time, len(paths)), nil)
}

// frameOf — кадр cols×rows с кругом целиком.
func frameOf(cols, rows int) graphFrame {
	st := theme.ForPage(theme.PageSoftBlack)
	f := graphFrame{cols: cols, rows: rows, cw: 10, ch: 20, at: -1, sector: -1, over: -1, day: dayOf(time.Now()), look: lookFor(&st)}
	f.view = f.whole()
	return f
}

// newGraphLive — база со ссылками n → а, б и б → в; открыт граф, он на экране.
func newGraphLive(t *testing.T) *live {
	t.Helper()
	lv := newLinks(t, "[[а]] и [[б]], снова [[а|она]], [[n]], [[нет такой]]\n", "фото.png", "Папка/один.md")
	put(t, lv.m.base, "б.md", "[[в]] [[n]]\n")
	lv.m.cw, lv.m.ch, lv.m.ready = 10, 20, true
	lv.press1("ctrl+y")
	lv.m.graph.boot = false // запуск — graphboot_test.go
	lv.calm()
	return lv
}

func (lv *live) press1(k string) {
	if k == "ctrl+y" {
		lv.update(tea.KeyPressMsg{Code: 'y', Mod: tea.ModCtrl})
		return
	}
	lv.press(k)
}

// calm — последний кадр у терминала.
func (lv *live) calm() {
	lv.t.Helper()
	ok := func(m model) bool {
		f, ok := m.wantGraph(m.layout())
		return ok && !m.graph.boot && m.graph.pending.id == 0 && m.graph.shown.same() == f
	}
	for end := time.Now().Add(7 * time.Second); !ok(lv.m) && time.Now().Before(end); {
		lv.wait(50 * time.Millisecond)
	}
	lv.pump("граф", ok)
}

// overDot — мышь над точкой файла p.
func (lv *live) overDot(p string) tea.Mouse {
	lv.t.Helper()
	g, l := lv.m.graph, lv.m.layout()
	i := slices.Index(g.paths, p)
	if i < 0 {
		lv.t.Fatal("нет точки ", p, g.paths)
	}
	at := g.shown.place(g.pos[i])
	return tea.Mouse{X: l.editX + int(at.x)/lv.m.cw, Y: 1 + int(at.y)/lv.m.ch}
}

func (lv *live) clickDot(p string, mod tea.KeyMod) {
	lv.t.Helper()
	ms := lv.overDot(p)
	lv.update(tea.MouseMotionMsg(ms))
	ms.Button, ms.Mod = tea.MouseLeft, mod
	lv.update(tea.MouseClickMsg(ms))
	lv.update(tea.MouseReleaseMsg(ms))
}

// edgesOf — связи словами.
func edgesOf(d *graphData) string {
	var out []string
	for _, e := range d.edges {
		out = append(out, d.names[e[0]]+"-"+d.names[e[1]])
	}
	slices.Sort(out)
	return strings.Join(out, " ")
}

// onGraph — вкладки такие, открыт граф, у Neovim — ничего.
func onGraph(tabs ...string) func(model) bool {
	return func(m model) bool { return slices.Equal(m.tabs, tabs) && m.graphOn() && m.file == "" }
}

// Граф — вкладка: файлы — точки, ссылки — линии; клик открывает, Ctrl+Z возвращает.
func TestGraphTab(t *testing.T) {
	lv := newGraphLive(t)
	g := lv.m.graph
	if !onGraph("n.md", graphTab)(lv.m) || lv.m.file != "" {
		t.Fatal(lv.m.tabs, lv.m.tab, lv.m.file)
	}
	if got := edgesOf(g.graphData); got != "n-а n-б б-n б-в" || len(g.paths) != 5 {
		t.Fatal(got, g.paths)
	}
	if s := ansi.Strip(lv.m.render()); !strings.Contains(s, " graph ") || !strings.Contains(s, "5 files") || !strings.Contains(s, "4 links") || !strings.Contains(s, "1 without links") {
		t.Error(s)
	}
	// Мышь над точкой — только её имя; ушла — ничего.
	was := len(g.hits)
	lv.update(tea.MouseMotionMsg(lv.overDot("Папка/один.md")))
	lv.calm()
	if g.over < 0 || g.paths[g.over] != "Папка/один.md" || g.at >= 0 || len(g.hits) != was+1 {
		t.Error(g.over, g.at, len(g.hits), was)
	}
	lv.update(tea.MouseMotionMsg{X: 2, Y: 3})
	if g.over >= 0 {
		t.Error(g.over)
	}
	// Открыть здесь и вернуться.
	lv.clickDot("а.md", 0)
	lv.calm()
	if !lv.m.graphOn() || g.picked() != "а.md" {
		t.Fatal("первый щелчок — выбор", g.picked())
	}
	lv.clickDot("а.md", 0)
	lv.pump("открылась", func(m model) bool { return tabsAre("а.md", "n.md", "а.md")(m) && m.file == "а.md" })
	if g.shown.id != 0 {
		t.Error("кадр графа остался у терминала")
	}
	lv.settle()
	lv.press("ctrl+z")
	lv.pump("вернулись", func(m model) bool { return onGraph("n.md", graphTab)(m) && m.file == "" })
	lv.calm()
	if g.picked() != "а.md" {
		t.Error("выбор не вернулся", g.picked())
	}
	// В новой вкладке; Ctrl+Y переходит к открытому графу.
	lv.clickDot("в.md", tea.ModCtrl)
	lv.pump("новая", func(m model) bool { return tabsAre("в.md", "n.md", graphTab, "в.md")(m) && m.file == "в.md" })
	lv.press1("ctrl+y")
	lv.pump("граф", onGraph("n.md", graphTab, "в.md"))
	// Рядом ни с чем не встаёт.
	lv.m = lv.m.openPair("а.md")
	if !slices.Equal(lv.m.tabs, []string{"n.md", graphTab, "в.md", "а.md"}) || lv.m.pair().file != "" {
		t.Error(lv.m.tabs, lv.m.pairs)
	}
	lv.press1("ctrl+y")
	// Помнится до следующего запуска.
	lv.m.saveTree()()
	if tabs, _, _, tab := loadTabs(lv.m.base); !slices.Equal(tabs, lv.m.tabs) || tabs[tab] != graphTab {
		t.Error(tabs, tab)
	}
	lv.update(tea.KeyPressMsg{Code: 'w', Mod: tea.ModCtrl})
	lv.pump("закрыт", tabsAre("в.md", "n.md", "в.md", "а.md"))
}

// Переименование не меняет связей и выбора, новая ссылка — новая линия.
func TestGraphFollows(t *testing.T) {
	lv := newGraphLive(t)
	g := lv.m.graph
	lv.clickDot("а.md", 0)
	put(t, lv.m.base, "а.md", "")
	os.Rename(filepath.Join(lv.m.base, "а.md"), filepath.Join(lv.m.base, "яя.md"))
	lv.m = lv.m.tabsFollow([][2]string{{"а.md", "яя.md"}}, nil)
	put(t, lv.m.base, "n.md", "[[яя]] [[б]]\n")
	lv.update(filesChangedMsg{base: lv.m.base, dirs: []string{""}})
	lv.pump("переименована", func(m model) bool { return edgesOf(g.graphData) == "n-б n-яя б-n б-в" && !g.busy && !g.stale })
	if g.picked() != "яя.md" {
		t.Error(g.paths, g.picked())
	}
	put(t, lv.m.base, "в.md", "[[один]]\n")
	lv.update(filesChangedMsg{base: lv.m.base, dirs: []string{""}})
	lv.pump("новая связь", func(m model) bool { return len(g.edges) == 5 })
	// Базу закрыли — ничего из неё не осталось.
	lv.m = lv.m.baseClosed()
	if len(g.paths)+len(g.pos)+len(g.hits)+len(g.art.pics) > 0 || g.picked() != "" {
		t.Error(g)
	}
}

// Целиком круг стоит на месте; ближе его двигают, но не за край; отдалили — он снова
// посередине.
func TestGraphMoves(t *testing.T) {
	lv := newGraphLive(t)
	g, l := lv.m.graph, lv.m.layout()
	whole := g.view
	drag := func(dx, dy int) {
		t.Helper()
		m1 := tea.Mouse{X: l.editX + l.editW/2, Y: 1 + l.h/2, Button: tea.MouseLeft}
		m2 := m1
		m2.X, m2.Y = m2.X+dx, m2.Y+dy
		lv.update(tea.MouseClickMsg(m1))
		lv.update(tea.MouseMotionMsg(m2))
		lv.update(tea.MouseReleaseMsg(m2))
		lv.calm()
		if !lv.m.graphOn() || g.picked() != "" {
			t.Fatal("перетаскивание — не щелчок", g.picked())
		}
	}
	drag(7, 2)
	if g.view != whole {
		t.Error("целиком круг не двигается", g.view, whole)
	}
	lv.press("-")
	if lv.calm(); g.view != whole {
		t.Error("дальше целого не бывает", g.view)
	}
	ms := lv.overDot("в.md")
	i := slices.Index(g.paths, "в.md")
	before := g.shown.place(g.pos[i])
	ms.Button = tea.MouseWheelUp
	for range 4 {
		lv.update(tea.MouseWheelMsg(ms))
	}
	lv.calm()
	if after := g.shown.place(g.pos[i]); g.view.zoom <= whole.zoom || math.Hypot(after.x-before.x, after.y-before.y) > 60 {
		t.Error("точка под мышью уехала", before, after)
	}
	g.view.x, g.view.y = 0, 0
	lv.update(nil)
	lv.calm()
	before = g.shown.place(g.pos[i])
	drag(3, 1)
	if after := g.shown.place(g.pos[i]); math.Abs(after.x-before.x-30) > 0.1 || math.Abs(after.y-before.y-20) > 0.1 {
		t.Error(before, after)
	}
	for range 20 {
		drag(l.editW/2-1, 0)
	}
	if mid := g.shown.place(vec{}); mid.x > float64(g.shown.cols*g.shown.cw)/2+g.view.zoom || mid.x < before.x {
		t.Error("круг увели за край", mid)
	}
	near := g.view.zoom / whole.zoom
	lv.update(tea.WindowSizeMsg{Width: lv.m.width, Height: lv.m.height + 20})
	lv.m.cw, lv.m.ch = 10, 20
	lv.update(nil)
	lv.calm()
	if whole = g.shown.whole(); math.Abs(g.view.zoom/whole.zoom-near) > 1e-6 {
		t.Error("окно другое — и масштаб другой", g.view.zoom/whole.zoom, near)
	}
	for range 9 {
		lv.press("-")
	}
	if lv.calm(); g.view != whole {
		t.Error("не вернулся в середину", g.view, whole)
	}
}

// Выбор: щелчок мимо и Esc снимают, стрелками можно обойти всё, Ctrl+Enter — в новой
// вкладке; дерево показывает выбранное и сворачивается обратно.
func TestGraphPick(t *testing.T) {
	lv := newGraphLive(t)
	g := lv.m.graph
	marked := func() string {
		if i := lv.m.graphTreeRow(); i >= 0 {
			return lv.m.tree.rows[i].path
		}
		return ""
	}
	lv.clickDot("Папка/один.md", 0)
	lv.settle()
	if !lv.m.tree.open["Папка"] || marked() != "Папка/один.md" {
		t.Error(lv.m.tree.open, marked())
	}
	lv.m.saveTree()()
	if loadTree(lv.m.base).open["Папка"] {
		t.Error("раскрытое графом записано")
	}
	lv.press("esc")
	if g.picked() != "" || lv.m.tree.open["Папка"] || marked() != "" {
		t.Error(g.picked(), lv.m.tree.open)
	}
	lv.clickDot("б.md", 0)
	lv.calm()
	l := lv.m.layout()
	lv.clickAt(l.editX+1, 1) // угол пуст
	if g.picked() != "" {
		t.Error("щелчок мимо", g.picked())
	}
	// Папка — по имени на кольце.
	lv.calm()
	n := slices.IndexFunc(g.hits, func(h graphLabel) bool { return h.node < 0 })
	if n < 0 {
		t.Fatal("нет имени папки", g.hits)
	}
	h := g.hits[n]
	lv.clickAt(l.editX+int((h.x0+h.x1)/2)/10, 1+int((h.y0+h.y1)/2)/20)
	if g.picked() != "Папка" || marked() != "Папка" || g.sector < 0 {
		t.Error(g.picked(), marked())
	}
	lv.press("esc")
	seen := map[int]bool{}
	for range 8 {
		for _, k := range []string{"left", "up", "right", "down"} {
			lv.press(k)
			seen[g.at] = true
		}
	}
	if len(seen) < 3 || seen[-1] {
		t.Error(seen)
	}
	p := g.paths[g.at]
	lv.press("ctrl+enter")
	lv.pump("открыт", func(m model) bool { return m.file == p && slices.Contains(m.tabs, graphTab) })
}

// Имя нарисовано поверх точек: щелчок в него — это его файл, что бы под ним ни было.
func TestGraphNameClick(t *testing.T) {
	lv := newGraphLive(t)
	lv.clickDot("б.md", 0)
	lv.calm()
	g, l := lv.m.graph, lv.m.layout()
	names := 0
	for y := 1; y <= l.h; y++ {
		for x := l.editX; x < l.editX+l.editW; x++ {
			px, py := (float64(x-l.editX)+0.5)*10, (float64(y-1)+0.5)*20
			want := -1
			for _, h := range g.hits {
				if h.node >= 0 && px >= h.x0 && px < h.x1 && py >= h.y0 && py < h.y1 {
					want = int(h.node)
				}
			}
			if want < 0 {
				continue
			}
			names++
			if at, _, _ := lv.m.graphUnder(x, y); at != want {
				t.Error(x, y, at, want)
			}
		}
	}
	if names == 0 {
		t.Error("имён нет")
	}
}

// «+» приближает к месту под мышью, а мышь не над графом — к середине.
func TestGraphZoomKeys(t *testing.T) {
	lv := newGraphLive(t)
	g := lv.m.graph
	ms := lv.overDot("в.md")
	i := slices.Index(g.paths, "в.md")
	lv.update(tea.MouseMotionMsg(ms))
	lv.typ(txt("++++")...)
	lv.calm()
	if now := lv.overDot("в.md"); max(now.X-ms.X, ms.X-now.X, now.Y-ms.Y, ms.Y-now.Y) > 2 {
		t.Error("место под мышью уехало", ms, now, g.shown.place(g.pos[i]))
	}
	lv.typ(txt("---------")...)
	lv.update(tea.MouseMotionMsg{X: 2, Y: 3})
	lv.typ(txt("+")...)
	if g.view.x != 0 || g.view.y != 0 {
		t.Error(g.view)
	}
}

// Папка, раскрытая человеком внутри раскрытой графом, остаётся на виду; дрогнувшая рука —
// щелчок.
func TestGraphTreeKeep(t *testing.T) {
	lv := newGraphLive(t)
	put(t, lv.m.base, "Папка/Том/глава.md", "")
	lv.clickDot("Папка/один.md", 0)
	lv.settle()
	lv.m, _ = lv.m.fold("Папка/Том", true)
	lv.press("esc")
	if !lv.m.tree.open["Папка"] || !lv.m.tree.open["Папка/Том"] {
		t.Error(lv.m.tree.open)
	}
	ms := lv.overDot("в.md")
	ms.Button = tea.MouseLeft
	lv.update(tea.MouseClickMsg(ms))
	ms.X++
	lv.update(tea.MouseMotionMsg(ms))
	lv.update(tea.MouseReleaseMsg(ms))
	if lv.m.graph.picked() != "в.md" {
		t.Error("рука дрогнула", lv.m.graph.picked())
	}
}

// Панель: сводка, файл, папка; Enter и щелчок выбирают в графе.
func TestGraphSide(t *testing.T) {
	lv := newGraphLive(t)
	lv.update(tea.WindowSizeMsg{Width: 170, Height: 40})
	lv.m.cw, lv.m.ch = 10, 20
	lv.update(nil)
	lv.calm()
	g := lv.m.graph
	side := func() string {
		l := lv.m.layout()
		if !l.open || l.over {
			t.Fatal("панели нет", l)
		}
		var out []string
		for _, r := range lv.frameRows()[:l.h+1] {
			out = append(out, ansi.Cut(r, l.sideX, l.sideX+l.sideW))
		}
		return strings.Join(out, "\n")
	}
	has := func(what string, want ...string) {
		t.Helper()
		s := side()
		for _, w := range want {
			if !strings.Contains(s, w) {
				t.Errorf("%s: нет %q\n%s", what, w, s)
			}
		}
	}
	has("сводка", " summary ", "most linked", "changed last", "without links", "Папка", "today")
	lv.press("alt+right")
	if lv.m.focus != focusSide {
		t.Fatal("фокус", lv.m.focus)
	}
	lv.press("enter") // самый связанный
	if g.picked() != "n.md" {
		t.Fatal(g.picked())
	}
	has("файл", " note ", "folder", "links", "changed", "out", "in")
	l := lv.m.layout()
	for y, r := range lv.frameRows() {
		if s := ansi.Cut(r, l.sideX, l.sideX+l.sideW); strings.Contains(s, " б ") {
			lv.clickAt(l.sideX+4, y)
			break
		}
	}
	if g.picked() != "б.md" {
		t.Error("щелчок по связи", g.picked())
	}
	lv.press("esc")
	if lv.m.focus != focusEditor || g.picked() != "б.md" {
		t.Error("Esc в панели — в граф", lv.m.focus, g.picked())
	}
	lv.m, _ = lv.m.graphPick(-1, slices.IndexFunc(g.sectors, func(s graphSector) bool { return s.dir == "Папка" }))
	has("папка", " folder ", "files", "links inside", "links outside", "without links", "один")
	lv.press("alt+v")
	lv.press("right esc")
	if lv.m.layout().side {
		t.Error("панель не спряталась")
	}
}

// Разделы панели стоят на местах, их названия — в линиях рамки; длинный список листается
// внутри своего, остальные не двигаются.
func TestGraphSideSectors(t *testing.T) {
	lv := newGraphLive(t)
	for i := range 40 {
		put(t, lv.m.base, fmt.Sprintf("Папка %02d/один %02d.md", i, i), "")
	}
	lv.update(tea.WindowSizeMsg{Width: 170, Height: 40})
	lv.m.cw, lv.m.ch = 10, 20
	lv.update(filesChangedMsg{base: lv.m.base, dirs: []string{""}})
	lv.pump("новые файлы", func(m model) bool { return m.graph.alone > 40 })
	lv.calm()
	l := lv.m.layout()
	heads := func() (out []string) {
		for y, r := range lv.frameRows()[:l.h+1] {
			if s := ansi.Cut(r, l.sideX-1, l.sideX+l.sideW+1); y > 0 && strings.HasPrefix(s, "├─ ") {
				if !strings.HasSuffix(s, "─┤") {
					t.Error("линия не дошла до рамки", s)
				}
				out = append(out, fmt.Sprint(y, " ", strings.Trim(s, "├─┤ ")))
			}
		}
		return out
	}
	was := heads()
	if len(was) != 3 || !strings.HasSuffix(was[0], partLinked) || !strings.HasSuffix(was[1], partChanged) || !strings.Contains(was[2], partAlone) {
		t.Fatal(was)
	}
	side := func() string { return strings.Join(lv.frameRows(), "\n") }
	if !strings.Contains(side(), " more") {
		t.Error("не видно, что список длиннее", side())
	}
	lv.press("alt+right")
	lv.press("end")
	if s := side(); !strings.Contains(ansi.Cut(lv.frameRows()[l.h-1], l.sideX, l.sideX+l.sideW), "Папка") {
		t.Error("конец списка не виден", s)
	}
	if now := heads(); !slices.Equal(was, now) {
		t.Error("разделы сдвинулись", was, now)
	}
	lv.press("home")
	before := side()
	lv.update(tea.MouseWheelMsg{X: l.sideX + 3, Y: l.h - 3, Button: tea.MouseWheelUp})
	if now := heads(); !slices.Equal(was, now) || side() == before {
		t.Error("колесо листает раздел под мышью", was, now)
	}
	for h := 1; h < 60; h++ { // в любом окне — ровно столько строк, сколько есть
		if n := len(lv.m.graph.sideSlots(lv.m.graph.sideParts(), h)); n != h {
			t.Error(h, n)
		}
	}
}

// Терминал не умеет картинок — слово, а не пустое место.
func TestGraphNoPics(t *testing.T) {
	lv := newLinks(t, "x\n")
	lv.m.cw, lv.m.ch, lv.m.ready = 0, 0, true
	lv.press1("ctrl+y")
	if s := ansi.Strip(lv.m.render()); !strings.Contains(s, "no graphics") {
		t.Error(s)
	}
}

// Чем больше связей, тем точка больше и ярче; без связей — пустой кружок.
func TestGraphDots(t *testing.T) {
	paths := filesIn("а", 30)
	var edges [][2]int32
	for i := int32(1); i < 20; i++ {
		edges = append(edges, [2]int32{i, 0})
	}
	d := dataOf(paths, edges)
	f := frameOf(100, 30)
	g := f.dots(d, newGraphNames())
	big, one, none := g.of(0, false), g.of(1, false), g.of(25, false)
	if big.r < 2*one.r || big.c <= one.c || big.empty || one.empty || !none.empty {
		t.Error(big, one, none)
	}
	if dim := g.of(0, true); dim.c >= big.c || dim.r != big.r {
		t.Error(dim, big)
	}
}

// Заметки базы данных — не связи: ни в счёте, ни для места; но у базы они известны — со
// вложенными папками и без слоёв.
func TestGraphDatabase(t *testing.T) {
	b := treeBase(t)
	for p, text := range map[string]string{
		"Книги/Дюна.md": "", "Книги/Том/Мы.md": "[[Библиотека.database]]", "Книги/Дюна.md.layers/Слой.md": "", "Книги/Список.database": "{", "Книги2/Чужая.md": "",
		"Библиотека.database": `{"version": 1, "columns": [], "sources": [{"folder": "Книги"}, {"folder": "Книги/Том"}], "views": [{"name": "all"}], "records": []}`,
	} {
		put(t, b, p, text)
	}
	d := readGraph(b, filesOf(t, b, nil))().(graphDataMsg).data
	if got := edgesOf(d); got != "Мы-Библиотека" {
		t.Error(got)
	}
	me := int32(slices.Index(d.paths, "Библиотека.database"))
	if d.links(me) != 1 || len(d.around(me)) != 2 || !d.linked(me, int32(slices.Index(d.paths, "Книги/Дюна.md"))) {
		t.Error(d.links(me), d.around(me))
	}
	all := tableNotes(b, "Библиотека.database", d.paths)
	put(t, b, "Библиотека.database", `{"version": 1, "columns": [], "sources": [{"folder": "/"}], "views": [{"name": "all"}], "records": []}`)
	if whole := tableNotes(b, "Библиотека.database", d.paths); len(all) != 2 || len(whole) <= len(all) || slices.Contains(whole, "Книги/Дюна.md.layers/Слой.md") {
		t.Error(all, whole)
	}
}

// Свой PNG читается обычным и точка в точку равен нарисованному.
func TestGraphPNG(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	for _, size := range [][2]int{{1, 1}, {7, 3}, {100, 33}, {640, 480}} {
		k := &ink{w: size[0], h: size[1], pix: make([]uint8, size[0]*size[1])}
		for i := range k.pix {
			if r.Intn(3) == 0 {
				k.pix[i] = uint8(r.Intn(256))
			}
		}
		var pal [256]color.RGBA
		for i := range pal {
			pal[i] = color.RGBA{uint8(i), uint8(255 - i), 7, 255}
		}
		img, err := png.Decode(bytes.NewReader(k.png(pal)))
		if err != nil {
			t.Fatal(size, err)
		}
		p := img.(*image.Paletted)
		_, _, _, clear := p.Palette[0].RGBA()
		if !bytes.Equal(p.Pix, k.pix) || p.Palette[9] != color.Color(pal[9]) || clear != 0 {
			t.Error(size)
		}
	}
}

// Сложение по восемь пикселей — то же, что по одному.
func TestGraphAdd(t *testing.T) {
	r := rand.New(rand.NewSource(2))
	for _, most := range []int{1, 14, 73, 127} {
		a, b := make([]uint8, 1003), make([]uint8, 1003)
		for i := range a {
			a[i], b[i] = uint8(r.Intn(most+1)), uint8(r.Intn(most+1))
		}
		got := slices.Clone(a)
		addUpTo(got, b, uint8(most))
		for i := range got {
			if want := min(int(a[i])+int(b[i]), most); int(got[i]) != want {
				t.Fatal(most, a[i], b[i], got[i], want)
			}
		}
	}
}

// Кадр по остаткам прошлых — тот же, что с чистого листа.
func TestGraphReuse(t *testing.T) {
	d := dataOf(randomGraph(300))
	f, names := frameOf(100, 30), newGraphNames()
	check := func(what string) {
		t.Helper()
		a, la := drawGraph(f, d, names)
		b, lb := drawGraph(f, d, newGraphNames())
		if !bytes.Equal(a, b) || !slices.Equal(la, lb) {
			t.Error(what)
		}
	}
	check("начало")
	f.over = 1
	check("под мышью")
	f.at = 7
	check("выбрана")
	f.at = 9
	check("другая")
	f.at, f.over, f.sector = -1, -1, 0
	check("папка")
	f.sector = -1
	check("ничего")
	f.late = 100
	check("не все появились")
	f.late = 0
	f.view.zoom *= 2
	check("ближе")
	f.view.x += 0.2
	check("окно сдвинули")
	f.cols = 80
	check("уже")
	f.day++
	check("завтра")
	f.look.line = f.look.top
	check("другие цвета")
	x := *d
	x.paths = slices.Clone(d.paths)
	x.paths[0] = "Папка/Новое.md"
	x.name()
	f.rev, d = f.rev+1, &x
	check("переименовали")
}

// Имена не накрывают друг друга и числа колец, в любом окне и при любом масштабе; папки
// подписаны, у маленьких в тесноте имён нет, а круг есть всегда.
func TestGraphNames(t *testing.T) {
	var paths []string
	for i := range 40 {
		paths = append(paths, filesIn(fmt.Sprintf("Папка %d/Вложенная %d", i%6, i), 1+i%9*4)...)
	}
	_, edges := randomGraph(len(paths))
	d := dataOf(paths, edges)
	rim := map[int]int{}
	for _, size := range [][2]int{{200, 50}, {100, 30}, {60, 16}, {24, 8}} {
		for _, near := range []float64{1, 1.7, 5} {
			f := frameOf(size[0], size[1])
			f.view.zoom *= near
			names := newGraphNames()
			pic, _ := drawGraph(f, d, names)
			if len(pic) < 200 {
				t.Error("пустой кадр", size)
			}
			list := names.labels
			for i, a := range list {
				for _, b := range list[:i] {
					if a.clash(b, 0) {
						t.Errorf("%v ×%v: %q на %q", size, near, a.text, b.text)
					}
				}
				if near == 1 && a.of >= 0 {
					rim[size[0]]++
				}
			}
		}
	}
	if !(rim[200] > rim[60] && rim[200] > 20 && rim[24] < 6) {
		t.Error(rim)
	}
}

// Пока вид двигают, картинка у терминала одна и та же: номер прежний, кадры не чаще
// GraphFrame. Другой размер — другая картинка; граф закрыли посреди кадра — опоздавший
// не показывается.
func TestGraphOnePicture(t *testing.T) {
	lv := newGraphLive(t)
	g := lv.m.graph
	lv.typ(txt("+++")...)
	lv.calm()
	id, next := g.shown.id, g.next
	start, frames, last := time.Now(), 0, g.shown
	for i := range 40 {
		g.moved = true
		g.view.x += float64(i%3-1) * 0.01
		lv.update(nil)
		lv.wait(4 * time.Millisecond)
		if g.shown != last {
			frames, last = frames+1, g.shown
		}
		if g.shown.id != id {
			t.Fatal(g.shown.id, id)
		}
	}
	lv.calm()
	if most := int(time.Since(start)/GraphFrame) + 2; g.next != next || frames < 2 || frames > most {
		t.Error(g.next, next, frames, most)
	}
	lv.update(tea.WindowSizeMsg{Width: lv.m.width - 10, Height: lv.m.height})
	lv.m.cw, lv.m.ch = 10, 20
	lv.update(nil)
	lv.calm()
	if g.shown.id == id {
		t.Error("другой размер под тем же номером")
	}
	g.view.x += 0.05
	g.drawn = time.Time{}
	lv.update(nil)
	late := g.pending
	if late.id == 0 {
		t.Fatal("кадр не начат")
	}
	lv.press("ctrl+w")
	if g.pending.id != 0 || g.shown.id != 0 {
		t.Error(g.pending, g.shown)
	}
	lv.m.graphDrawn(tea.RawMsg{Msg: graphPayload{g: g, f: late}})
	if g.shown.id != 0 {
		t.Error("опоздавший кадр показан")
	}
}
