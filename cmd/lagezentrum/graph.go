package main

import (
	"cmp"
	"image/color"
	"math"
	"path"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"magicos/internal/database"
	"magicos/internal/theme"
)

// Глобальный граф (Ctrl+Y): каждый файл базы — точка, ссылка — линия; база данных
// (.database) связана с каждой своей заметкой. Это вкладка, как у заметки: свой номер, закрывается Ctrl+W, помнится до следующего запуска.
//
//   - Клик по точке или её имени открывает файл в этой вкладке, с Ctrl — в новой;
//     Ctrl+Z возвращает в граф (links.go).
//   - Мышь над точкой: она и те, с кем она связана, — ярче, остальное тускнеет.
//   - Колесо — масштаб, перетаскивание двигает граф, а за точку — её: связанные тянутся
//     следом. Отпустили — граф сам приходит в равновесие.
//   - Стрелки выбирают соседнюю точку, Enter открывает; + и − — масштаб, 0 — весь
//     граф.
//
// Под графом — сетка со шкалами (graphgrid.go), группы файлов — секторы
// (graphsector.go), при открытии точки появляются пачками (graphboot.go).
// Граф держится на главных связях — ветвях (graphtree.go), остальные линии тусклее.
// Все точки одного размера, всё серое. Имена — у скольких хватает места, сначала у
// тех, на кого больше ссылок (graphdraw.go). Где стоит какая точка — graphsim.go.

// graphTab — вкладка графа в списке вкладок: у файлов базы «/» в начале не бывает.
const graphTab = "//graph"

const (
	GraphZoom = 1.2  // во сколько раз ближе за одно деление колеса
	graphNear = 12.0 // самое близкое: строк между связанными точками
	graphFit  = 4.0  // граф целиком: не ближе, чем столько
	graphHit  = 1.0  // на сколько строк можно промахнуться мимо точки
	// GraphDrop — через сколько после нового кадра удалять прежний: сначала на экран
	// должны лечь клетки нового.
	GraphDrop = 200 * time.Millisecond
	// GraphFrame — кадры не чаще: быстрее экран всё равно не показывает.
	GraphFrame = 16 * time.Millisecond
)

// ownTab — содержимое вкладки рисует Lagezentrum, а не Neovim: база данных и граф.
func ownTab(p string) bool { return p == graphTab || isTable(p) }

// graph — граф базы. Меняет его только Update; срезы не меняются, а заменяются:
// кадр рисуется в фоне.
type graph struct {
	graphData
	pos  []vec
	rev  int    // сколько раз сдвинулись точки
	gen  int    // какие по счёту файлы и связи
	here string // открытый файл

	stale, busy bool // файлы изменились; связи читаются
	calm        bool // точки улеглись: раскладку sim никто не считает
	sim         *graphSim
	hot         bool // точку сдвинули или отпустили: равновесие искать заново

	sectors *graphSectors // graphsector.go; считаются, когда точки улеглись

	boot    bool      // граф только открыли: точки появляются пачками (graphboot.go)
	started time.Time // с какого времени
	ready   float64   // и сколько раскладки готово

	view  graphView
	moved bool // место на экране выбрал человек: само не меняется
	at    int  // точка под мышью или выбранная стрелками; -1 — нет

	press graphPress

	shown, pending graphFrame
	next           uint32
	drawn          time.Time    // когда начат последний кадр
	soon           bool         // следующий ждёт своей очереди
	hits           []graphLabel // имена на экране
	names          *graphNames
}

// graphData — точки и связи.
type graphData struct {
	paths  []string
	names  []string
	edges  [][2]int32
	near   [][]int32 // с кем связана точка
	branch []bool    // какие связи — ветви (graphtree.go)
	group  []int32   // кто с кем держится вместе
	order  []int32   // чьи имена важнее
	rank   []int32   // какой по счёту точка появляется при запуске
}

// graphView — что на экране: zoom — пикселей в единице раскладки, x, y — её точка в
// середине.
type graphView struct{ zoom, x, y float64 }

// graphPress — кнопку нажали над графом.
type graphPress struct {
	on, moved bool
	x, y      int // где мышь была в прошлый раз
	fromX     int
	fromY     int
	mod       tea.KeyMod
	file      string // нажали на точке этого файла: тащат её
	at        vec    // и где она сейчас
}

// graphDataMsg — файлы и связи прочитаны.
type graphDataMsg struct {
	base string
	data graphData
}

// graphSimMsg — точки сдвинулись.
type graphSimMsg struct {
	gen int
	sim *graphSim
	pos []vec

	sectors *graphSectors // точки улеглись: новые секторы
}

// graphSoonMsg — пора рисовать следующий кадр.
type graphSoonMsg struct{ g *graph }

func newGraph() *graph { return &graph{at: -1, stale: true, boot: true, names: newGraphNames()} }

// clear — базу закрыли: имён не остаётся. Кадр у терминала убирает syncGraph.
func (g *graph) clear() {
	*g = graph{at: -1, stale: true, boot: true, gen: g.gen + 1, names: newGraphNames(), shown: g.shown, pending: g.pending, next: g.next}
}

// run — считать раскладку s дальше.
func (g *graph) run(s *graphSim, d time.Duration) tea.Cmd {
	g.calm, g.sim = false, nil
	s.held = -1
	if i := g.dragged(); i >= 0 {
		s.held, s.at = int32(i), g.press.at
	}
	if g.hot {
		s.heat()
		g.hot = false
	}
	gen, data := g.gen, g.graphData
	return func() tea.Msg { return graphSteps(gen, data, s, d) }
}

// graphSteps — считать раскладку s графа data не дольше d.
func graphSteps(gen int, data graphData, s *graphSim, d time.Duration) graphSimMsg {
	msg := graphSimMsg{gen: gen, sim: s, pos: s.run(d)}
	if s.done() {
		msg.sectors = sectorsOf(data, msg.pos)
	}
	return msg
}

// heat — точку сдвинули или отпустили. Раскладка уже считается — узнает об этом со
// следующим шагом.
func (g *graph) heat() tea.Cmd {
	g.hot = true
	if g.sim == nil {
		return nil
	}
	return g.run(g.sim, GraphStep)
}

// dragged — какую точку тащат; -1 — никакую.
func (g *graph) dragged() int {
	if !g.press.moved || g.press.file == "" {
		return -1
	}
	return slices.Index(g.paths, g.press.file)
}

// drop — кнопку отпустили.
func (g *graph) drop() tea.Cmd {
	i := g.dragged()
	g.press = graphPress{}
	if i < 0 {
		return nil
	}
	return g.heat()
}

// graphOn — граф на экране.
func (m model) graphOn() bool {
	i := m.curTab()
	return i >= 0 && m.tabs[i] == graphTab
}

// openGraph — Ctrl+Y: граф в своей вкладке, уже открыт — переход к нему.
func (m model) openGraph() model {
	if !slices.Contains(m.tabs, graphTab) {
		m.graph.boot, m.graph.started = true, time.Time{}
	}
	m = m.openNew(graphTab)
	if m.graphOn() {
		m.focus = focusEditor
	}
	return m
}

// tableNotes — заметки базы данных p: те из files, что лежат в её папках. Те же, что
// видит таблица (readTable): без слоёв.
func tableNotes(base, p string, files []string) []string {
	text, err := readIn(base, p)
	if err != nil {
		return nil
	}
	db, err := database.Parse(text)
	if err != nil {
		return nil
	}
	var out []string
	for _, f := range files {
		if database.IsNote(path.Base(f)) && !strings.Contains(f, LayersExt+"/") && slices.ContainsFunc(db.Sources, func(s database.Source) bool {
			dir := strings.TrimPrefix(s.Folder, database.Root)
			return dir == "" || under(f, dir)
		}) {
			out = append(out, f)
		}
	}
	return out
}

// readGraph — собрать связи: ссылки уже прочитаны (linkfollow.go), перечитываются
// только изменившиеся заметки.
func readGraph(base string, files *baseFiles) tea.Cmd {
	return func() tea.Msg {
		var d graphData
		at := map[string]int32{}
		for _, x := range files.all {
			if _, ok := typeOf(x.path); ok {
				at[x.path] = int32(len(d.paths))
				d.paths = append(d.paths, x.path)
			}
		}
		seen := map[[2]int32]bool{}
		link := func(a, b int32) {
			if e := [2]int32{min(a, b), max(a, b)}; a != b && !seen[e] {
				seen[e] = true
				d.edges = append(d.edges, e)
			}
		}
		for p, names := range noteLinks.load(base, files.notes()) {
			a, ok := at[p]
			for _, n := range names {
				b, known := at[files.find(n, p)]
				if ok && known {
					link(a, b)
				}
			}
		}
		for i, p := range d.paths {
			if !isTable(p) {
				continue
			}
			for _, n := range tableNotes(base, p, d.paths) {
				link(int32(i), at[n])
			}
		}
		slices.SortFunc(d.edges, func(a, b [2]int32) int { return cmp.Or(cmp.Compare(a[0], b[0]), cmp.Compare(a[1], b[1])) })
		d.near = make([][]int32, len(d.paths))
		for _, e := range d.edges {
			d.near[e[0]] = append(d.near[e[0]], e[1])
			d.near[e[1]] = append(d.near[e[1]], e[0])
		}
		for i := range d.paths {
			d.order = append(d.order, int32(i))
		}
		// Важнее тот, вокруг кого больше связей: и своих, и у соседей — тема важнее листа.
		weight := make([]int, len(d.paths))
		for i, near := range d.near {
			for _, n := range near {
				weight[i] += len(d.near[n])
			}
		}
		slices.SortStableFunc(d.order, func(a, b int32) int { return weight[b] - weight[a] })
		d.branch, d.group = graphBranches(len(d.paths), d.edges)
		d.rank = d.queue()
		return graphDataMsg{base, d.named()}
	}
}

func (d graphData) named() graphData {
	d.names = make([]string, len(d.paths))
	for i, p := range d.paths {
		d.names[i] = tabName(p)
	}
	return d
}

// graphRead — связи прочитаны: те же — ничего, другие — разложить, начав с
// прежних мест.
func (m model) graphRead(msg graphDataMsg) (model, tea.Cmd) {
	g := m.graph
	if !m.open || msg.base != m.base {
		return m, nil
	}
	g.busy = false
	if g.gen > 0 && slices.Equal(msg.data.paths, g.paths) && slices.Equal(msg.data.edges, g.edges) {
		return m, nil
	}
	old := map[string]vec{}
	for i, p := range g.paths {
		if i < len(g.pos) {
			old[p] = g.pos[i]
		}
	}
	at := ""
	if g.at >= 0 {
		at = g.paths[g.at]
	}
	same := g.calm && g.sameLinks(msg.data)
	g.graphData, g.pos, g.sectors = msg.data, nil, nil
	g.gen++
	g.at = slices.Index(g.paths, at)
	if same { // только порядок другой (файл переименовали) — всё на своих местах
		g.pos = make([]vec, len(g.paths))
		for i, p := range g.paths {
			g.pos[i] = old[p]
		}
		g.rev++
	}
	g.calm, g.sim = false, nil
	gen, data := g.gen, g.graphData
	return m, func() tea.Msg { // на большой базе и начало — работа: в фоне
		sim := newGraphSim(data, old)
		if same {
			sim.alpha = 0
		}
		return graphSteps(gen, data, sim, GraphFirst)
	}
}

// graphMoved — точки сдвинулись; ещё не улеглись — считать дальше.
func (m model) graphMoved(msg graphSimMsg) (model, tea.Cmd) {
	g := m.graph
	if msg.gen != g.gen {
		return m, nil
	}
	g.pos = msg.pos
	if i := g.dragged(); i >= 0 {
		g.pos[i] = g.press.at // пока считали, её утащили дальше
	}
	g.rev++
	g.ready = msg.sim.progress()
	if msg.sectors != nil {
		g.sectors = msg.sectors
	}
	if msg.sim.done() && !g.hot {
		g.calm, g.sim = true, msg.sim
		return m, nil
	}
	d := GraphStep
	if !msg.sim.paced {
		d = GraphGrow
	}
	return m, g.run(msg.sim, d)
}

// sameLinks — в d те же файлы и связи, возможно в другом порядке.
func (d graphData) sameLinks(e graphData) bool {
	if len(d.paths) != len(e.paths) || len(d.edges) != len(e.edges) {
		return false
	}
	known, was := map[string]bool{}, map[[2]string]bool{}
	for _, p := range d.paths {
		known[p] = true
	}
	for _, x := range d.edges {
		a, b := d.paths[x[0]], d.paths[x[1]]
		was[[2]string{min(a, b), max(a, b)}] = true
	}
	for _, x := range e.edges {
		a, b := e.paths[x[0]], e.paths[x[1]]
		if !was[[2]string{min(a, b), max(a, b)}] {
			return false
		}
	}
	return !slices.ContainsFunc(e.paths, func(p string) bool { return !known[p] })
}

// follow — файлы переехали: точки остаются на местах.
func (g *graph) follow(moves [][2]string) {
	if len(moves) == 0 {
		return
	}
	d := g.graphData
	d.paths = slices.Clone(d.paths)
	for i := range d.paths {
		d.paths[i] = movedPath(d.paths[i], moves)
	}
	g.graphData = d.named()
	g.press.file = movedPath(g.press.file, moves)
	g.here = movedPath(g.here, moves)
	g.rev++
}

// syncGraph — граф на экране: прочитать изменившееся, показать новый кадр. Закрыли
// вкладку или базу — картинка терминалу больше не нужна.
func (m model) syncGraph() (model, tea.Cmd) {
	g := m.graph
	if i := m.curTab(); i >= 0 && m.tabs[i] != graphTab && m.tabs[i] != "" {
		g.here = m.active(i)
	}
	if !m.open || !slices.Contains(m.tabs, graphTab) {
		old := g.shown
		g.shown, g.at, g.hits, g.press = graphFrame{}, -1, nil, graphPress{}
		g.pending = graphFrame{} // он рисуется поверх убранного: такой не нужен (graphDrawn)
		return m, dropFrame(old, 0)
	}
	if !m.graphOn() {
		return m, nil
	}
	var read tea.Cmd
	if g.stale && !g.busy && m.files != nil {
		g.stale, g.busy = false, true
		read = readGraph(m.base, m.files)
	}
	l := m.layout()
	next := time.Duration(0)
	if _, ok := m.wantGraph(l); ok && g.boot {
		next = g.bootStep()
	}
	want, ok := m.wantGraph(l)
	if !ok || g.pending.id != 0 || g.soon {
		return m, read
	}
	if want == g.shown.same() {
		if next == 0 {
			return m, read
		}
		g.soon = true
		return m, tea.Batch(read, tea.Tick(next, func(time.Time) tea.Msg { return graphSoonMsg{g} }))
	}
	if wait := GraphFrame - time.Since(g.drawn); wait > 0 {
		g.soon = true
		return m, tea.Batch(read, tea.Tick(wait, func(time.Time) tea.Msg { return graphSoonMsg{g} }))
	}
	g.drawn = time.Now()
	// Того же размера — поверх прежнего, под тем же номером (theme.ImageRedraw).
	over := g.shown.id != 0 && g.shown.cols == want.cols && g.shown.rows == want.rows && g.shown.cw == want.cw && g.shown.ch == want.ch
	if want.id = g.shown.id; !over {
		g.next = (g.next + 1) & 0xFFFF
		want.id = GraphPicID + g.next
	}
	g.pending = want
	data, pos, names := g.graphData, g.pos, g.names
	here := int32(slices.Index(g.paths, g.here))
	return m, tea.Batch(read, func() tea.Msg {
		png, hits := drawGraph(want, data, pos, here, names)
		if over {
			return tea.Raw(graphPayload{g, want, hits, theme.ImageRedraw(want.id, png)})()
		}
		return tea.Raw(graphPayload{g, want, hits, theme.ImageVirtual(want.id, want.cols, want.rows, png)})()
	})
}

// wantGraph — какой кадр нужен сейчас; ok — false: рисовать нечего или некак.
func (m model) wantGraph(l layout) (graphFrame, bool) {
	g := m.graph
	if m.cw <= 0 || m.ch <= 0 || !m.bgKnown || l.small || len(g.pos) == 0 || len(g.pos) != len(g.paths) {
		return graphFrame{}, false
	}
	f := graphFrame{cols: l.editW, rows: min(l.h, theme.PlaceholderMax), cw: m.cw, ch: m.ch, at: g.at, gen: g.gen, rev: g.rev, here: g.here, late: len(g.paths) - g.booted(), sectors: g.sectors, bg: m.st.Bg, gray: m.st.Gray}
	if !g.moved {
		g.view = f.whole(g.pos)
	}
	f.view = g.view
	return f, true
}

// GraphPicID — номера кадров графа, 0x10000 подряд.
const GraphPicID = 0x1C0000

// graphFrame — кадр графа у терминала: номер, место в клетках и всё, от чего он
// зависит.
type graphFrame struct {
	id                 uint32
	cols, rows, cw, ch int
	view               graphView
	at, gen, rev       int
	late               int // сколько точек ещё не появилось (graphboot.go)
	sectors            *graphSectors
	here               string
	bg                 color.Color
	gray               [4]color.Color
}

// same — кадр без номера: с чем сравнивать нужный.
func (f graphFrame) same() graphFrame { f.id = 0; return f }

// whole — весь граф pos на экране.
func (f graphFrame) whole(pos []vec) graphView {
	lo, hi := pos[0], pos[0]
	for _, p := range pos {
		lo, hi = vec{min(lo.x, p.x), min(lo.y, p.y)}, vec{max(hi.x, p.x), max(hi.y, p.y)}
	}
	w, h := float64(f.cols*f.cw-8*f.ch), float64(f.rows*f.ch-4*f.ch) // поля: имя крайней точки
	z := min(max(w, 1)/max(hi.x-lo.x, 1), max(h, 1)/max(hi.y-lo.y, 1), graphFit*float64(f.ch)/LinkLen)
	return graphView{z, (lo.x + hi.x) / 2, (lo.y + hi.y) / 2}
}

// place — где точка p на картинке.
func (f graphFrame) place(p vec) vec {
	return vec{(p.x-f.view.x)*f.view.zoom + float64(f.cols*f.cw)/2, (p.y-f.view.y)*f.view.zoom + float64(f.rows*f.ch)/2}
}

// graphPayload — кадр для терминала (tea.Raw): вернулся в Update — уже там.
type graphPayload struct {
	g    *graph
	f    graphFrame
	hits []graphLabel
	seq  string
}

func (p graphPayload) String() string { return p.seq }

// graphDrawn — кадр у терминала: показать его, прежний убрать.
func (m model) graphDrawn(msg tea.RawMsg) tea.Cmd {
	p, ok := msg.Msg.(graphPayload)
	g := m.graph
	switch {
	case !ok || p.g != g:
		return nil
	case p.f != g.pending: // пока рисовался, граф закрыли
		return dropFrame(p.f, 0)
	}
	old := g.shown
	g.shown, g.hits, g.pending = p.f, p.hits, graphFrame{}
	if old.id == p.f.id {
		return nil
	}
	return dropFrame(old, GraphDrop) // закрытую базу или вкладку догонит syncGraph
}

func dropFrame(f graphFrame, after time.Duration) tea.Cmd {
	if f.id == 0 {
		return nil
	}
	drop := func() tea.Msg { return tea.Raw(theme.DeleteImage(f.id))() }
	if after == 0 {
		return drop
	}
	return tea.Tick(after, func(time.Time) tea.Msg { return drop() })
}

// forget — картинки больше не нужны терминалу (выход).
func (g *graph) forget() string {
	s := ""
	for _, f := range []graphFrame{g.shown, g.pending} {
		if f.id != 0 {
			s += theme.DeleteImage(f.id)
		}
	}
	return s
}

// graphRows — граф вместо текста: клетки картинки, а пока её нет — слово.
func (m model) graphRows(st theme.Styles, l layout) []string {
	g, f := m.graph, m.graph.shown
	word := ""
	switch {
	case m.bgKnown && (m.cw <= 0 || m.ch <= 0):
		word = "no graphics in this terminal"
	case g.gen > 0 && len(g.paths) == 0:
		word = "no files"
	case f.id != 0:
		rows := make([]string, l.h)
		n := min(f.cols, l.editW)
		for i := range rows {
			if i < f.rows {
				rows[i] = theme.PlaceholderRow(f.id, i, n) + strings.Repeat(" ", l.editW-n)
			} else {
				rows[i] = strings.Repeat(" ", l.editW)
			}
		}
		return rows
	}
	body := lipgloss.Place(l.editW, l.h, lipgloss.Center, lipgloss.Center, st.Header.Render(word))
	return fitRows(strings.Split(body, "\n"), l.editW, l.h)
}

// graphItems — подписи нижней линии: выбранный файл или сколько всего.
func (m model) graphItems(st theme.Styles) []string {
	g := m.graph
	item := func(s string) string { return " " + st.Row.Render(s) + " " }
	if g.at >= 0 {
		out := []string{item(safeName(g.paths[g.at])), item(countOf(len(g.near[g.at]), "link"))}
		if s := g.sectors; s != nil && s.of[g.at] >= 0 {
			out = append(out, item("sector "+sectorNo(s.of[g.at])))
		}
		return out
	}
	if n := g.booted(); n < len(g.paths) {
		links := 0
		for _, e := range g.edges {
			if max(g.rank[e[0]], g.rank[e[1]]) < int32(n) {
				links++
			}
		}
		return []string{item("graph"), item(countOf(n, "file")), item(countOf(links, "link"))}
	}
	return []string{item("graph"), item(countOf(len(g.paths), "file")), item(countOf(len(g.edges), "link"))}
}

func graphHints() []theme.KeyHint {
	return []theme.KeyHint{{Key: "←↑↓→", Do: "select"}, {Key: "enter", Do: "open"}, {Key: "ctrl+enter", Do: "new tab"},
		{Key: "+/−", Do: "zoom"}, {Key: "0", Do: "fit"}}
}

// graphKey — клавиша над графом; ok — она была для него.
func (m model) graphKey(k string) (model, tea.Cmd, bool) {
	g := m.graph
	if m.help {
		return m, nil, false
	}
	g.boot = false
	switch k {
	case "up", "down", "left", "right":
		m.graphStep(map[string]vec{"up": {0, -1}, "down": {0, 1}, "left": {-1, 0}, "right": {1, 0}}[k])
	case "enter", "ctrl+enter":
		if g.at >= 0 {
			m, cmd := m.graphOpen(g.at, k == "ctrl+enter")
			return m, cmd, true
		}
	case "+", "=", "shift+=":
		m.graphZoom(GraphZoom, vec{})
	case "-":
		m.graphZoom(1/GraphZoom, vec{})
	case "0":
		g.moved = false
	case "esc", "backspace":
		g.at = -1
	default:
		return m, nil, false
	}
	return m, nil, true
}

// graphFrameNow — кадр, каким граф сейчас виден; ok — есть что видеть.
func (m model) graphFrameNow() (graphFrame, bool) {
	l := m.layout()
	return m.wantGraph(l)
}

// graphStep — выбрать ближайшую точку в сторону d; ничего не выбрано — ту, что
// ближе к середине.
func (m model) graphStep(d vec) {
	g := m.graph
	f, ok := m.graphFrameNow()
	if !ok {
		return
	}
	from := vec{g.view.x, g.view.y}
	if g.at >= 0 {
		from = g.pos[g.at]
	}
	best, score := -1, math.Inf(1)
	for i, p := range g.pos {
		dx, dy := p.x-from.x, p.y-from.y
		along, off := dx*d.x+dy*d.y, math.Abs(dx*d.y)+math.Abs(dy*d.x)
		s := along + 2*off
		if g.at < 0 {
			s = math.Hypot(dx, dy)
		} else if i == g.at || along <= 0 || off > 2*along {
			continue
		}
		if s < score {
			best, score = i, s
		}
	}
	if best < 0 {
		return
	}
	g.at = best
	if p, edge := f.place(g.pos[best]), float64(2*f.ch); p.x < edge || p.y < edge || p.x > float64(f.cols*f.cw)-edge || p.y > float64(f.rows*f.ch)-edge {
		g.view.x, g.view.y, g.moved = g.pos[best].x, g.pos[best].y, true
	}
}

// graphZoom — ближе в by раз; точка at (в пикселях от середины) остаётся на месте.
func (m model) graphZoom(by float64, at vec) {
	g := m.graph
	f, ok := m.graphFrameNow()
	if !ok {
		return
	}
	far := min(f.whole(g.pos).zoom/2, g.view.zoom)
	z := min(max(g.view.zoom*by, far), max(graphNear*float64(f.ch)/LinkLen, g.view.zoom))
	g.view = graphView{z, g.view.x + at.x/g.view.zoom - at.x/z, g.view.y + at.y/g.view.zoom - at.y/z}
	g.moved = true
}

// graphOpen — открыть файл точки i.
func (m model) graphOpen(i int, new bool) (model, tea.Cmd) {
	m.err = ""
	if m.ed == nil || m.nvimDown {
		return m, nil
	}
	return m.goTo(visit{from: graphTab, to: m.graph.paths[i]}, "", new) // links.go
}

// graphUnder — мышь над графом: ok, и точка под ней (-1 — нет). Имя — тоже точка.
func (m model) graphUnder(x, y int) (at int, ok bool) {
	l := m.layout()
	if f, in := m.panelAt(x, y); !in || f != focusEditor || !m.graphOn() || m.menu || m.help || y < 1 || y > l.h {
		return -1, false
	}
	g := m.graph
	f := g.shown
	if f.id == 0 || f.gen != g.gen || len(g.pos) != len(g.paths) {
		return -1, true
	}
	p := vec{(float64(x-l.editX) + 0.5) * float64(f.cw), (float64(y-1) + 0.5) * float64(f.ch)}
	at, best := -1, graphHit*float64(f.ch)
	for i, q := range g.pos {
		q = f.place(q)
		if d := math.Hypot(q.x-p.x, q.y-p.y); d < best && !f.hides(g.graphData, int32(i)) {
			at, best = i, d
		}
	}
	if at < 0 {
		for _, h := range g.hits {
			if h.node >= 0 && p.x >= h.x0 && p.x < h.x1 && p.y >= h.y0 && p.y < h.y1 {
				return int(h.node), true
			}
		}
	}
	return at, true
}

// graphDown — кнопку нажали.
func (m model) graphDown(ms tea.Mouse) bool {
	at, ok := m.graphUnder(ms.X, ms.Y)
	if ok {
		m.graph.boot = false
		m.graph.at = at
		m.graph.press = graphPress{on: true, x: ms.X, y: ms.Y, fromX: ms.X, fromY: ms.Y, mod: ms.Mod}
		if at >= 0 {
			m.graph.press.file = m.graph.paths[at]
		}
	}
	return ok
}

// graphMotion — мышь двинулась: с кнопкой — граф или точка за ней, без — точка под мышью.
func (m model) graphMotion(ms tea.Mouse) tea.Cmd {
	g := m.graph
	p := &g.press
	if !p.on {
		if m.graphOn() {
			g.at, _ = m.graphUnder(ms.X, ms.Y)
		}
		return nil
	}
	if ms.Button != tea.MouseLeft { // отпустили за окном
		return g.drop()
	}
	if ms.X == p.x && ms.Y == p.y {
		return nil
	}
	_, ok := m.graphFrameNow()
	by := vec{float64((ms.X-p.x)*m.cw) / g.view.zoom, float64((ms.Y-p.y)*m.ch) / g.view.zoom}
	p.moved, p.x, p.y = true, ms.X, ms.Y
	if !ok {
		return nil
	}
	g.moved = true // пока тащат, масштаб сам не меняется
	i := slices.Index(g.paths, p.file)
	if i < 0 {
		g.view.x, g.view.y = g.view.x-by.x, g.view.y-by.y
		return nil
	}
	g.pos = slices.Clone(g.pos)
	g.pos[i] = vec{g.pos[i].x + by.x, g.pos[i].y + by.y}
	g.rev++
	p.at = g.pos[i]
	return g.heat()
}

// graphUp — кнопку отпустили: граф не двигали — открыть точку.
func (m model) graphUp() (model, tea.Cmd) {
	g := m.graph
	p := g.press
	settle := g.drop()
	if p.moved || !m.graphOn() {
		return m, settle
	}
	if at, ok := m.graphUnder(p.fromX, p.fromY); ok && at >= 0 {
		return m.graphOpen(at, p.mod.Contains(tea.ModCtrl))
	}
	return m, nil
}

// graphWheel — колесо над графом: место под мышью не двигается.
func (m model) graphWheel(ms tea.Mouse) bool {
	_, ok := m.graphUnder(ms.X, ms.Y)
	by := map[tea.MouseButton]float64{tea.MouseWheelUp: GraphZoom, tea.MouseWheelDown: 1 / GraphZoom}[ms.Button]
	if ok && by > 0 {
		m.graph.boot = false
		l := m.layout()
		m.graphZoom(by, vec{(float64(ms.X-l.editX) + 0.5 - float64(l.editW)/2) * float64(m.cw), (float64(ms.Y) - 0.5 - float64(l.h)/2) * float64(m.ch)})
	}
	return ok
}
