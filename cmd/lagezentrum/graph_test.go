package main

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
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
	d.branch, d.group = graphBranches(len(paths), edges)
	d.rank = d.queue()
	return d.named()
}

// Скорость раскладки и кадра на больших базах; GRAPH_PNG=папка — сохранить снимки.
func TestGraphSpeed(t *testing.T) {
	st := theme.New()
	for _, n := range []int{12, 150, 1000, 5000} {
		paths, edges := randomGraph(n)
		s := newGraphSim(dataOf(paths, edges), nil)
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

// calm — точки улеглись, последний кадр у терминала.
func (lv *live) calm() {
	lv.t.Helper()
	ok := func(m model) bool {
		f, ok := m.wantGraph(m.layout())
		return ok && !m.graph.boot && m.graph.calm && m.graph.pending.id == 0 && m.graph.shown.same() == f
	}
	for end := time.Now().Add(7 * time.Second); !ok(lv.m) && time.Now().Before(end); { // граф движется не спеша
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
	s := newGraphSim(dataOf(paths, edges), nil)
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
	rest := slices.Clone(g.pos)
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
	for j, p := range g.pos {
		if d := math.Hypot(p.x-rest[j].x, p.y-rest[j].y); d > LinkLen/2 {
			t.Error("не вернулась", g.paths[j], d)
		}
	}
	if math.Abs(long()-wasLong) > wasLong/5 || g.pos[i] == held || g.view != view {
		t.Error("не уравновесился", long(), wasLong, g.pos[i], held)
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

// Две темы с подтемами, мостик между ними и лишние связи.
func topicGraph() ([]string, [][2]int32) {
	var paths []string
	var edges [][2]int32
	add := func(from int32) int32 {
		x := int32(len(paths))
		paths = append(paths, fmt.Sprintf("%d.md", x))
		if from >= 0 {
			edges = append(edges, [2]int32{from, x})
		}
		return x
	}
	for range 2 {
		top := add(-1)
		for range 3 {
			sub := add(top)
			for range 4 {
				add(sub)
			}
			edges = append(edges, [2]int32{sub + 1, sub + 2}) // листья знают друг друга
		}
	}
	return paths, append(edges, [2]int32{0, 16}, [2]int32{3, 20}, [2]int32{8, 25})
}

// Ветви: всё связанное остаётся связанным, лишних нет, и они — от темы к подтемам, а
// не случайные связи между листьями; те же связи — те же ветви.
func TestGraphBranches(t *testing.T) {
	paths, edges := topicGraph()
	branch, group := graphBranches(len(paths), edges)
	n := 0
	for i, e := range edges {
		n += btoi(branch[i])
		leaf := func(x int32) bool { return x%16 != 0 && (x%16)%5 != 1 }
		if leaf(e[0]) && leaf(e[1]) && branch[i] {
			t.Error("ветвь между листьями", e)
		}
	}
	if n != len(paths)-1 || !branch[slices.Index(edges, [2]int32{0, 16})] {
		t.Error("ветвей", n, "из", len(paths)-1)
	}
	if group[1] != group[4] || group[1] == group[6] || group[20] != group[17] {
		t.Error(group)
	}
	for range 5 {
		if b, g := graphBranches(len(paths), edges); !slices.Equal(b, branch) || !slices.Equal(g, group) {
			t.Fatal("каждый раз по-разному")
		}
	}
	if b, g := graphBranches(3, nil); len(b) != 0 || len(g) != 3 {
		t.Error(b, g)
	}
}

// Ветви не пересекаются, пути не спутаны: ни сразу, ни когда граф улёгся.
func TestGraphUntangled(t *testing.T) {
	paths, edges := topicGraph()
	d := dataOf(paths, edges)
	s := newGraphSim(d, nil)
	side := func(a, b, c vec) bool { return (b.x-a.x)*(c.y-a.y) > (b.y-a.y)*(c.x-a.x) }
	check := func(when string) {
		for i, e := range edges {
			for j, f := range edges[:i] {
				if !d.branch[i] || !d.branch[j] || e[0] == f[0] || e[0] == f[1] || e[1] == f[0] || e[1] == f[1] {
					continue
				}
				a, b, x, y := s.pos[e[0]], s.pos[e[1]], s.pos[f[0]], s.pos[f[1]]
				if side(a, b, x) != side(a, b, y) && side(x, y, a) != side(x, y, b) {
					t.Error(when, "пересекаются", e, f)
				}
			}
		}
	}
	check("сразу")
	for !s.done() {
		s.step()
	}
	check("улёгся")
}

// На глазах ничто не летит быстрее graphFast, а тронутый граф не срывается с места.
func TestGraphCalmMoves(t *testing.T) {
	d := dataOf(randomGraph(150))
	s := newGraphSim(d, nil)
	for !s.done() {
		s.step()
	}
	rest := slices.Clone(s.pos)
	s.heat()
	for !s.done() {
		s.step()
	}
	for i, p := range s.pos {
		if m := math.Hypot(p.x-rest[i].x, p.y-rest[i].y); m > LinkLen/4 {
			t.Error("сорвалась с места", d.paths[i], m)
		}
	}
	s.held, s.at = 0, vec{-2000, 0}
	s.heat()
	for !s.done() {
		if s.step(); s.speed > graphFast+1e-9 {
			t.Fatal("слишком быстро", s.speed)
		}
	}
	if m := math.Hypot(s.pos[1].x-rest[1].x, s.pos[1].y-rest[1].y); m < LinkLen {
		t.Error("связанная не потянулась", m)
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

// Кадр по остаткам прошлых — тот же, что с чистого листа.
func TestGraphReuse(t *testing.T) {
	st := theme.New()
	paths, edges := randomGraph(300)
	d := dataOf(paths, edges)
	s := newGraphSim(d, nil)
	f := graphFrame{cols: 100, rows: 30, cw: 10, ch: 20, at: -1, bg: st.Bg, gray: st.Gray}
	f.view = f.whole(s.pos)
	f.sectors = sectorsOf(d, s.pos)
	names := newGraphNames()
	check := func(what string, pos []vec, here int32) {
		t.Helper()
		a, la := drawGraph(f, d, pos, here, names)
		b, lb := drawGraph(f, d, pos, here, newGraphNames())
		if !bytes.Equal(a, b) || !slices.Equal(la, lb) {
			t.Error(what)
		}
	}
	check("начало", s.pos, -1)
	f.at = 1
	check("под мышью", s.pos, -1)
	f.at = 7
	check("другая", s.pos, 3)
	f.at = -1
	check("открытый файл", s.pos, 3)
	f.late = 100
	check("не все появились", s.pos, 3)
	f.late = 0
	f.view.x += 40
	check("окно сдвинули", s.pos, 3)
	f.view.zoom *= 2
	check("ближе", s.pos, 3)
	f.cols = 80
	check("уже", s.pos, 3)
	pos := slices.Clone(s.pos)
	pos[1].x += 50
	check("точка сдвинулась", pos, 3)
	f.gray[2] = f.gray[1]
	check("другие цвета", pos, 3)
	d.names = slices.Clone(d.names)
	d.names[0], f.rev = "Новое", f.rev+1
	check("переименовали", pos, 3)
}

// Большая база: за точкой идёт только её окрестность, остальные стоят, а отпустили —
// все вернулись.
func TestGraphAround(t *testing.T) {
	paths, edges := randomGraph(3000)
	s := newGraphSim(dataOf(paths, edges), nil)
	for !s.done() {
		s.step()
	}
	was := slices.Clone(s.pos)
	off := func(i int) float64 { return math.Hypot(s.pos[i].x-was[i].x, s.pos[i].y-was[i].y) }
	for _, core := range []int32{1, 2999} {
		s.held, s.at = core, vec{was[core].x + 400, was[core].y}
		before := slices.Clone(s.pos)
		s.heat()
		for !s.done() {
			s.step()
		}
		moved := 0
		for i := range was {
			if s.in[i] && off(i) > 1 {
				moved++
			}
			if !s.in[i] && s.pos[i] != before[i] {
				t.Fatal(i, off(i))
			}
		}
		if s.pos[core] != s.at || moved < 2 || len(s.moving) > len(was)/2 {
			t.Error(core, moved, len(s.moving))
		}
		s.held = -1
		s.heat()
		for !s.done() {
			s.step()
		}
		for i := range was {
			if off(i) > LinkLen/2 {
				t.Error(core, i, off(i))
			}
		}
	}
}

// Пока вид двигают, картинка у терминала одна и та же: номер прежний, кадры не чаще
// GraphFrame. Другой размер — другая картинка; граф закрыли посреди кадра — опоздавший
// не показывается.
func TestGraphOnePicture(t *testing.T) {
	lv := newGraphLive(t)
	g := lv.m.graph
	id, next := g.shown.id, g.next
	start, frames, last := time.Now(), 0, g.shown
	for i := range 40 {
		g.moved = true
		g.view.x += float64(i%3) - 1.5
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
	g.view.x += 5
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
