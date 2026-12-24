package main

import (
	"bytes"
	"fmt"
	"image"
	"image/draw"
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
	"magicos/internal/theme"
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

func dataOf(paths []string, edges [][2]int32) graphData {
	d := graphData{paths: paths, edges: edges, near: make([][]int32, len(paths))}
	for _, e := range edges {
		d.near[e[0]] = append(d.near[e[0]], e[1])
		d.near[e[1]] = append(d.near[e[1]], e[0])
	}
	for i := range paths {
		d.order = append(d.order, int32(i))
	}
	return d.named()
}

// Скорость раскладки и кадра на больших базах; GRAPH_PNG=папка — сохранить снимки.
func TestGraphSpeed(t *testing.T) {
	st := theme.New()
	for _, n := range []int{12, 150, 1000, 5000} {
		paths, edges := randomGraph(n)
		s := newGraphSim(paths, edges, nil)
		start := time.Now()
		steps := 0
		for !s.done() {
			s.step()
			steps++
		}
		sim := time.Since(start)
		d := dataOf(paths, edges)
		f := graphFrame{cols: 130, rows: 34, cw: 12, ch: 24, at: -1, bg: st.Bg, gray: st.Gray}
		f.view = f.whole(s.pos)
		names := newGraphNames()
		drawGraph(f, d, s.pos, 3, names)
		start = time.Now()
		pic, labels := drawGraph(f, d, s.pos, 3, names)
		t.Logf("%d файлов: раскладка %v (%d шагов), кадр %v, %d КБ, имён %d", n, sim, steps, time.Since(start), len(pic)/1024, len(labels))
		for _, p := range s.pos {
			if math.IsNaN(p.x+p.y) || math.Abs(p.x)+math.Abs(p.y) > 1e5 {
				t.Fatal(p)
			}
		}
		if _, err := png.Decode(bytes.NewReader(pic)); err != nil {
			t.Fatal(err)
		}
		if dir := os.Getenv("GRAPH_PNG"); dir != "" {
			save := func(name string, pic []byte) {
				img, _ := png.Decode(bytes.NewReader(pic))
				out := image.NewRGBA(img.Bounds())
				draw.Draw(out, out.Rect, image.Black, image.Point{}, draw.Src)
				draw.Draw(out, out.Rect, img, image.Point{}, draw.Over)
				var b bytes.Buffer
				png.Encode(&b, out)
				os.WriteFile(filepath.Join(dir, name), b.Bytes(), 0o600)
			}
			save(fmt.Sprintf("graph%d.png", n), pic)
			f.at = 1
			pic, _ = drawGraph(f, d, s.pos, 3, names)
			save(fmt.Sprintf("graph%d-at.png", n), pic)
		}
	}
}

// newGraphLive — база со ссылками n → а, б и б → в; открыт граф, он на экране.
func newGraphLive(t *testing.T) *live {
	t.Helper()
	lv := newLinks(t, "[[а]] и [[б]], снова [[а|она]], [[n]], [[нет такой]]\n", "фото.png", "Папка/один.md")
	put(t, lv.m.base, "б.md", "[[в]] [[n]]\n")
	lv.m.cw, lv.m.ch, lv.m.bgKnown = 10, 20, true
	lv.press1("ctrl+y")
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

// calm — точки улеглись, последний кадр у терминала.
func (lv *live) calm() {
	lv.t.Helper()
	lv.pump("граф", func(m model) bool {
		f, ok := m.wantGraph(m.layout())
		return ok && m.graph.calm && m.graph.pending.id == 0 && m.graph.shown.same() == f
	})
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
func edgesOf(d graphData) string {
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
	if got := edgesOf(g.graphData); got != "n-а n-б б-в" || len(g.paths) != 5 {
		t.Fatal(got, g.paths)
	}
	if s := ansi.Strip(lv.m.render()); !strings.Contains(s, " graph ") || !strings.Contains(s, "5 files") || !strings.Contains(s, "3 links") {
		t.Error(s)
	}
	// Мышь над точкой: файл — в нижней линии; ушла — снова весь граф.
	lv.update(tea.MouseMotionMsg(lv.overDot("Папка/один.md")))
	if g.at < 0 || g.paths[g.at] != "Папка/один.md" || !strings.Contains(ansi.Strip(lv.m.render()), "Папка/один.md") {
		t.Error(g.at)
	}
	lv.update(tea.MouseMotionMsg{X: 2, Y: 3})
	if g.at >= 0 {
		t.Error(g.at)
	}
	// Открыть здесь и вернуться.
	lv.clickDot("а.md", 0)
	lv.pump("открылась", func(m model) bool { return tabsAre("а.md", "n.md", "а.md")(m) && m.file == "а.md" })
	if g.shown.id != 0 {
		t.Error("кадр графа остался у терминала")
	}
	lv.settle()
	lv.press("ctrl+z")
	lv.pump("вернулись", func(m model) bool { return onGraph("n.md", graphTab)(m) && m.file == "" })
	lv.calm()
	if g.here != "а.md" {
		t.Error(g.here)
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

// Переименование не сдвигает точек, новая ссылка — новая линия.
func TestGraphFollows(t *testing.T) {
	lv := newGraphLive(t)
	g := lv.m.graph
	was := g.pos[slices.Index(g.paths, "а.md")]
	put(t, lv.m.base, "а.md", "")
	os.Rename(filepath.Join(lv.m.base, "а.md"), filepath.Join(lv.m.base, "яя.md"))
	lv.m = lv.m.tabsFollow([][2]string{{"а.md", "яя.md"}}, nil)
	put(t, lv.m.base, "n.md", "[[яя]] [[б]]\n")
	lv.update(filesChangedMsg{base: lv.m.base, dirs: []string{""}})
	lv.pump("переименована", func(m model) bool { return edgesOf(g.graphData) == "n-б n-яя б-в" && !g.busy && !g.stale })
	if i := slices.Index(g.paths, "яя.md"); i < 0 || g.pos[i] != was {
		t.Error(g.paths, was)
	}
	put(t, lv.m.base, "в.md", "[[один]]\n")
	lv.update(filesChangedMsg{base: lv.m.base, dirs: []string{""}})
	lv.pump("новая связь", func(m model) bool { return len(g.edges) == 4 && g.calm })
	// Базу закрыли — ничего из неё не осталось.
	lv.m = lv.m.baseClosed()
	if len(g.paths)+len(g.pos)+len(g.hits)+len(g.names.pics) > 0 || g.here != "" {
		t.Error(g)
	}
}

// Масштаб, перетаскивание и клавиши.
func TestGraphMoves(t *testing.T) {
	lv := newGraphLive(t)
	g := lv.m.graph
	whole := g.view
	ms := lv.overDot("в.md")
	i := slices.Index(g.paths, "в.md")
	before := g.shown.place(g.pos[i])
	ms.Button = tea.MouseWheelUp
	lv.update(tea.MouseWheelMsg(ms))
	lv.calm()
	if after := g.shown.place(g.pos[i]); g.view.zoom <= whole.zoom || math.Hypot(after.x-before.x, after.y-before.y) > 5 {
		t.Error("точка под мышью уехала", before, after)
	}
	// Тащат: граф за мышью, файл не открывается.
	l := lv.m.layout()
	before = g.shown.place(g.pos[i])
	m1 := tea.Mouse{X: l.editX + 10, Y: 5, Button: tea.MouseLeft}
	m2 := m1
	m2.X, m2.Y = m2.X+7, m2.Y+2
	lv.update(tea.MouseClickMsg(m1))
	lv.update(tea.MouseMotionMsg(m2))
	lv.update(tea.MouseReleaseMsg(m2))
	lv.calm()
	if after := g.shown.place(g.pos[i]); math.Abs(after.x-before.x-70) > 0.1 || math.Abs(after.y-before.y-40) > 0.1 || !lv.m.graphOn() {
		t.Error(before, after)
	}
	lv.typ(txt("0")...)
	lv.calm()
	if g.view != whole {
		t.Error(g.view, whole)
	}
	lv.typ(txt("+")...)
	if g.view.zoom <= whole.zoom {
		t.Error(g.view)
	}
	lv.typ(txt("-")...)
	if math.Abs(g.view.zoom-whole.zoom) > 1e-6 {
		t.Error(g.view)
	}
	lv.calm()
	// Стрелками можно обойти всё.
	seen := map[int]bool{}
	for range 6 {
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

// Терминал не умеет картинок — слово, а не пустое место.
func TestGraphNoPics(t *testing.T) {
	lv := newLinks(t, "x\n")
	lv.m.cw, lv.m.ch, lv.m.bgKnown = 0, 0, true
	lv.press1("ctrl+y")
	if s := ansi.Strip(lv.m.render()); !strings.Contains(s, "no graphics") {
		t.Error(s)
	}
}

// Все точки одного размера, сколько бы ссылок ни было и где бы ни была мышь.
func TestGraphDots(t *testing.T) {
	st := theme.New()
	paths, edges := randomGraph(12)
	s := newGraphSim(paths, edges, nil)
	s.run(time.Second)
	d := dataOf(paths, nil) // без линий и имён — одни точки
	d.near = dataOf(paths, edges).near
	d.names = make([]string, len(paths))
	f := graphFrame{cols: 100, rows: 30, cw: 12, ch: 24, at: 0, bg: st.Bg, gray: st.Gray}
	f.view = f.whole(s.pos)
	d.near[0] = nil
	pic, _ := drawGraph(f, d, s.pos, -1, newGraphNames())
	img, _ := png.Decode(bytes.NewReader(pic))
	size := func(p vec, full uint32) (n float64) {
		q := f.place(p)
		for y := int(q.y) - 8; y < int(q.y)+9; y++ {
			for x := int(q.x) - 8; x < int(q.x)+9; x++ {
				a, _, _, _ := img.At(x, y).RGBA()
				n += float64(a) / float64(full)
			}
		}
		return n
	}
	peak := func(p vec) uint32 {
		q := f.place(p)
		a, _, _, _ := img.At(int(q.x), int(q.y)).RGBA()
		return a
	}
	one, two := size(s.pos[0], peak(s.pos[0])), size(s.pos[5], peak(s.pos[5]))
	if math.Abs(one-two) > one/10 || peak(s.pos[0]) <= peak(s.pos[5]) {
		t.Error(one, two, peak(s.pos[0]), peak(s.pos[5]))
	}
}

// База данных связана со всеми заметками своих папок: со вложенными, но без слоёв.
func TestGraphDatabase(t *testing.T) {
	b := treeBase(t)
	for p, text := range map[string]string{
		"Книги/Дюна.md": "", "Книги/Том/Мы.md": "[[Библиотека.database]]", "Книги/Дюна.md.layers/Слой.md": "", "Книги/Список.database": "{", "Книги2/Чужая.md": "",
		"Библиотека.database": `{"version": 1, "columns": [], "sources": [{"folder": "Книги"}, {"folder": "Книги/Том"}], "views": [{"name": "all"}], "records": []}`,
	} {
		put(t, b, p, text)
	}
	d := readGraph(b, filesOf(t, b, nil))().(graphDataMsg).data
	if got := edgesOf(d); got != "Библиотека.database-Дюна Библиотека.database-Мы" {
		t.Error(got)
	}
	all := tableNotes(b, "Библиотека.database", d.paths)
	put(t, b, "Библиотека.database", `{"version": 1, "columns": [], "sources": [{"folder": "/"}], "views": [{"name": "all"}], "records": []}`)
	if whole := tableNotes(b, "Библиотека.database", d.paths); len(all) != 2 || len(whole) <= len(all) || slices.Contains(whole, "Книги/Дюна.md.layers/Слой.md") {
		t.Error(all, whole)
	}
}

// Точку тащат: она за мышью, связанные — следом; отпустили — граф на глазах
// приходит в равновесие: связи той же длины, что были, и всё снова посередине.
func TestGraphDrag(t *testing.T) {
	lv := newGraphLive(t)
	g := lv.m.graph
	i, near := slices.Index(g.paths, "в.md"), slices.Index(g.paths, "б.md")
	long := func() float64 { return math.Hypot(g.pos[i].x-g.pos[near].x, g.pos[i].y-g.pos[near].y) }
	m1 := lv.overDot("в.md")
	m1.Button = tea.MouseLeft
	m2 := m1
	m2.X, m2.Y = lv.m.layout().editX+2, 2
	was, wasNear, wasLong, view := g.shown.place(g.pos[i]), g.pos[near], long(), g.view
	lv.update(tea.MouseClickMsg(m1))
	lv.update(tea.MouseMotionMsg(m2))
	want := vec{was.x + float64((m2.X-m1.X)*lv.m.cw), was.y + float64((m2.Y-m1.Y)*lv.m.ch)}
	lv.calm()
	if p := g.shown.place(g.pos[i]); g.view != view || math.Hypot(p.x-want.x, p.y-want.y) > 0.01 {
		t.Errorf("тащат: %v, want %v", p, want)
	}
	if d := math.Hypot(g.pos[near].x-wasNear.x, g.pos[near].y-wasNear.y); d < 1 {
		t.Error("связанная не потянулась", d)
	}
	held, rev := g.pos[i], g.rev
	lv.update(tea.MouseReleaseMsg(m2))
	lv.calm()
	if g.rev-rev < 5 {
		t.Error("движения не видно: кадров", g.rev-rev)
	}
	mid := vec{}
	for _, p := range g.pos {
		mid.x, mid.y = mid.x+p.x/float64(len(g.pos)), mid.y+p.y/float64(len(g.pos))
	}
	if math.Abs(long()-wasLong) > wasLong/5 || math.Hypot(mid.x, mid.y) > LinkLen || g.pos[i] == held || g.view != view {
		t.Error("не уравновесился", long(), wasLong, mid, g.pos[i], held)
	}
	if !lv.m.graphOn() {
		t.Error("файл открылся")
	}
	// Отпустили за окном — то же самое.
	lv.update(tea.MouseClickMsg(func() tea.Mouse { m := lv.overDot("в.md"); m.Button = tea.MouseLeft; return m }()))
	lv.update(tea.MouseMotionMsg(m2))
	m2.Button = tea.MouseNone
	lv.update(tea.MouseMotionMsg(m2))
	lv.calm()
	if g.press.on || math.Abs(long()-wasLong) > wasLong/5 {
		t.Error("за окном", long(), wasLong)
	}
}
