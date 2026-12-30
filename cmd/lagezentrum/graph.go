package main

import (
	"cmp"
	"fmt"
	"maps"
	"math"
	"path"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"mos/internal/database"
	"mos/internal/theme"
)

// Глобальный граф (Ctrl+Y): каждый файл базы — точка, ссылка — линия. Это вкладка, как
// у заметки: свой номер, закрывается Ctrl+W, помнится до следующего запуска.
//
// Граф — круг: папки — секторы кольца, файлы — внутри, и чем больше у файла связей, тем
// он ближе к центру (graphdial.go).
//
//   - Клик по точке или её имени выбирает файл: его связи ярче, остальное тускнеет.
//     Клик по выбранному открывает его в этой вкладке, с Ctrl — сразу в новой; Ctrl+Z
//     возвращает в граф (links.go). Клик по папке на кольце выбирает её.
//   - Мышь над точкой — только её имя.
//   - Колесо, + и − — масштаб. Дальше, чем круг целиком, не отдалить, и там он стоит на
//     месте; ближе — его двигают мышью.
//   - Стрелки выбирают соседнюю точку, Enter открывает, Esc снимает выбор.
//
// Справа — панель с тем, что выбрано (graphside.go), слева оно показано в дереве
// (graphtree.go). Кадр — graphdraw.go, при открытии точки появляются пачками
// (graphboot.go).

// graphTab — вкладка графа в списке вкладок: у файлов базы «/» в начале не бывает.
const graphTab = "//graph"

const (
	GraphZoom  = 1.2 // во сколько раз ближе за одно деление колеса
	graphHit   = 0.7 // на сколько строк можно промахнуться мимо точки
	graphClose = 8.0 // самое близкое: во сколько раз крупнее круга целиком
	graphFiles = 40  // и ещё ближе, если файлов больше: столько на каждый раз
	// GraphDrop — через сколько после нового кадра удалять прежний: сначала на экран
	// должны лечь клетки нового.
	GraphDrop = 200 * time.Millisecond
	// GraphFrame — кадры не чаще: быстрее экран всё равно не показывает.
	GraphFrame = 16 * time.Millisecond
)

// ownTab — содержимое вкладки рисует Lagezentrum, а не Neovim: база данных, граф и доска.
func ownTab(p string) bool { return p == graphTab || isTable(p) || isSheet(p) || isBoard(p) }

// graph — граф базы. Меняет его только Update; данные не меняются, а заменяются: кадр
// рисуется в фоне.
type graph struct {
	*graphData
	gen int // какие по счёту файлы и связи; 0 — ещё не прочитаны
	rev int // сколько раз с тех пор менялись имена

	stale, busy bool // файлы изменились; связи читаются

	boot    bool      // граф только открыли: точки появляются пачками (graphboot.go)
	started time.Time // с какого времени

	view   graphView
	whole  float64 // масштаб круга целиком, от которого он отмерен
	moved  bool    // вид выбрал человек; иначе — круг целиком
	at     int     // выбранный файл; -1 — нет
	sector int     // или папка; -1 — нет
	over   int     // точка под мышью; -1 — нет
	mouse  vec     // где мышь от середины; не над графом — в середине

	press graphPress
	side  graphSide // панель справа (graphside.go)
	bent  []string  // папки дерева, раскрытые графом (graphtree.go)

	shown, pending graphFrame
	next           uint32
	drawn          time.Time    // когда начат последний кадр
	soon           bool         // следующий ждёт своей очереди
	hits           []graphLabel // имена на экране
	art            *graphNames
}

// graphData — точки и связи.
type graphData struct {
	paths   []string
	names   []string  // без окончания: тип виден по цвету и значку
	short   []string  // не длиннее GraphChar: подписи на кадре
	wide    []float64 // и сколько в них знаков
	kinds   []kind
	changed []time.Time // когда меняли
	day     []int       // то же днём (dayOf)
	edges   [][2]int32  // ссылка: из какого файла на какой
	out, in [][]int32
	notes   map[int32][]int32 // база данных и её заметки: это не связи, видны, когда она выбрана
	size    []float64         // log2(связей+1): от него — размер точки
	order   []int32           // от самых связанных
	recent  []int32           // от изменённых последними
	alone   int               // сколько без связей

	sectors []graphSector // graphdial.go
	of      []int32       // чей файл
	pos     []vec
	ang     []float64
	most    int     // больше всего связей
	rank    []int32 // какой по счёту точка появляется при запуске
}

// links — сколько у файла связей.
func (d *graphData) links(i int32) int { return len(d.out[i]) + len(d.in[i]) }

// around — кто связан с файлом, а у базы данных — и её заметки; по порядку.
func (d *graphData) around(i int32) []int32 {
	list := slices.Concat(d.out[i], d.in[i], d.notes[i])
	slices.Sort(list)
	return slices.Compact(list)
}

// linked — у файлов a и b есть общая линия: связь или база данных и её заметка.
func (d *graphData) linked(a, b int32) bool {
	return slices.Contains(d.out[a], b) || slices.Contains(d.in[a], b) || slices.Contains(d.notes[a], b)
}

// byLinks — сначала самые связанные.
func (d *graphData) byLinks(list []int32) {
	slices.SortStableFunc(list, func(a, b int32) int { return d.links(b) - d.links(a) })
}

// dayOf — день t по местному времени.
func dayOf(t time.Time) int {
	y, m, d := t.Local().Date()
	return int(time.Date(y, m, d, 0, 0, 0, 0, time.UTC).Unix() / 86400)
}

// graphView — что на экране: zoom — пикселей в единице круга, x, y — его точка в
// середине.
type graphView struct{ zoom, x, y float64 }

// graphPress — кнопку нажали над графом.
type graphPress struct {
	on, moved bool
	x, y      int // где мышь была в прошлый раз
	mod       tea.KeyMod
	at        int // на чём нажали: файл, сектор
	sector    int
}

// graphDataMsg — файлы и связи прочитаны.
type graphDataMsg struct {
	base string
	data *graphData
}

// graphSoonMsg — пора рисовать следующий кадр.
type graphSoonMsg struct{ g *graph }

func newGraph() *graph {
	return &graph{graphData: &graphData{}, at: -1, sector: -1, over: -1, stale: true, boot: true, art: newGraphNames()}
}

// clear — базу закрыли: имён не остаётся. Кадр у терминала убирает syncGraph.
func (g *graph) clear() {
	n := newGraph()
	n.gen, n.shown, n.pending, n.next = g.gen+1, g.shown, g.pending, g.next
	*g = *n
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
		var paths []string
		at := map[string]int32{}
		for _, x := range files.all {
			if _, ok := typeOf(x.path); ok {
				at[x.path] = int32(len(paths))
				paths = append(paths, x.path)
			}
		}
		var edges [][2]int32
		for p, names := range noteLinks.load(base, files.linking()) {
			a, ok := at[p]
			for _, n := range names {
				if b, known := at[files.find(n, p)]; ok && known && a != b {
					edges = append(edges, [2]int32{a, b})
				}
			}
		}
		changed := make([]time.Time, len(paths))
		inParallel(len(paths), 256, func(from, to int) {
			for i := from; i < to; i++ {
				changed[i] = noteChanged(base, paths[i])
			}
		})
		notes := map[int32][]int32{}
		for i, p := range paths {
			if !isDatabase(p) {
				continue
			}
			for _, n := range tableNotes(base, p, paths) {
				notes[int32(i)] = append(notes[int32(i)], at[n])
			}
		}
		return graphDataMsg{base, newGraphData(paths, edges, changed, notes)}
	}
}

// newGraphData — всё, что следует из файлов и ссылок.
func newGraphData(paths []string, edges [][2]int32, changed []time.Time, notes map[int32][]int32) *graphData {
	slices.SortFunc(edges, func(a, b [2]int32) int { return cmp.Or(cmp.Compare(a[0], b[0]), cmp.Compare(a[1], b[1])) })
	n := len(paths)
	d := &graphData{paths: paths, edges: slices.Compact(edges), changed: changed, notes: notes,
		out: make([][]int32, n), in: make([][]int32, n), kinds: make([]kind, n), day: make([]int, n), size: make([]float64, n)}
	d.name()
	for _, e := range d.edges {
		d.out[e[0]] = append(d.out[e[0]], e[1])
		d.in[e[1]] = append(d.in[e[1]], e[0])
	}
	for i, p := range paths {
		if t, ok := typeOf(p); ok {
			d.kinds[i] = t.kind
		}
		d.day[i] = dayOf(changed[i])
		d.size[i] = math.Log2(float64(d.links(int32(i)) + 1))
		d.alone += btoi(d.links(int32(i)) == 0)
		d.order = append(d.order, int32(i))
	}
	d.recent = slices.Clone(d.order)
	d.byLinks(d.order)
	slices.SortStableFunc(d.recent, func(a, b int32) int { return changed[b].Compare(changed[a]) })
	d.arrange()
	d.rank = d.queue()
	return d
}

func (d *graphData) name() {
	d.names, d.short, d.wide = make([]string, len(d.paths)), make([]string, len(d.paths)), make([]float64, len(d.paths))
	for i, p := range d.paths {
		name := path.Base(p)
		if t, ok := typeOf(name); ok && len(name) > len(t.ext) {
			name = name[:len(name)-len(t.ext)]
		}
		d.names[i] = safeName(name)
		d.short[i] = shortName(d.names[i])
		d.wide[i] = textW(d.short[i])
	}
}

// same — в d то же, что в e.
func (d *graphData) same(e *graphData) bool {
	return slices.Equal(d.paths, e.paths) && slices.Equal(d.edges, e.edges) && slices.EqualFunc(d.changed, e.changed, time.Time.Equal) &&
		maps.EqualFunc(d.notes, e.notes, slices.Equal[[]int32])
}

// graphRead — связи прочитаны: те же — ничего. Выбранное остаётся выбранным, если оно
// ещё есть.
func (m model) graphRead(msg graphDataMsg) (model, tea.Cmd) {
	g := m.graph
	if !m.open || msg.base != m.base {
		return m, nil
	}
	g.busy = false
	if g.gen > 0 && g.same(msg.data) {
		return m, nil
	}
	at, sector := -1, -1
	if g.at >= 0 {
		at = slices.Index(msg.data.paths, g.paths[g.at])
	}
	if g.sector >= 0 {
		sector = slices.IndexFunc(msg.data.sectors, func(s graphSector) bool { return s.dir == g.sectors[g.sector].dir })
	}
	lost := g.at >= 0 && at < 0 || g.sector >= 0 && sector < 0
	g.graphData, g.at, g.sector, g.over = msg.data, at, sector, -1
	g.press = graphPress{}
	g.gen++
	if lost {
		return m.graphPick(-1, -1)
	}
	return m, nil
}

// follow — файлы переехали: точки остаются на местах, пока связи не перечитаны.
func (g *graph) follow(moves [][2]string) {
	if len(moves) == 0 {
		return
	}
	d := *g.graphData
	d.paths, d.sectors = slices.Clone(d.paths), slices.Clone(d.sectors)
	for i := range d.paths {
		d.paths[i] = movedPath(d.paths[i], moves)
	}
	for i := range d.sectors {
		s := &d.sectors[i]
		s.dir, s.root = movedPath(s.dir, moves), movedPath(s.root, moves)
	}
	for i := range g.bent {
		g.bent[i] = movedPath(g.bent[i], moves)
	}
	d.name()
	g.graphData = &d
	g.rev++
}

// syncGraph — граф на экране: прочитать изменившееся, показать новый кадр. Закрыли
// вкладку или базу — картинка терминалу больше не нужна.
func (m model) syncGraph() (model, tea.Cmd) {
	g := m.graph
	if !m.open || !slices.Contains(m.tabs, graphTab) {
		old := g.shown
		g.shown, g.over, g.hits, g.press = graphFrame{}, -1, nil, graphPress{}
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
	data, names := g.graphData, g.art
	return m, tea.Batch(read, func() tea.Msg {
		png, hits := drawGraph(want, data, names)
		if over {
			return tea.Raw(graphPayload{g, want, hits, theme.ImageRedraw(want.id, png)})()
		}
		return tea.Raw(graphPayload{g, want, hits, theme.ImageVirtual(want.id, want.cols, want.rows, png)})()
	})
}

// wantGraph — какой кадр нужен сейчас; ok — false: рисовать нечего или некак.
func (m model) wantGraph(l layout) (graphFrame, bool) {
	g := m.graph
	if m.cw <= 0 || m.ch <= 0 || !m.ready || l.small || len(g.paths) == 0 {
		return graphFrame{}, false
	}
	st := m.painted().st // под окном настроек граф тускнеет вместе со всем
	f := graphFrame{cols: l.editW, rows: min(l.h, theme.PlaceholderMax), cw: m.cw, ch: m.ch, at: g.at, sector: g.sector, over: g.over,
		gen: g.gen, rev: g.rev, late: len(g.paths) - g.booted(), day: dayOf(time.Now()), look: lookFor(&st)}
	whole := f.whole()
	if !g.moved {
		g.view = whole
	} else if g.whole > 0 {
		g.view.zoom *= whole.zoom / g.whole // окно другое, а видно то же
	}
	g.whole = whole.zoom
	f.view = g.view
	f.view = f.within()
	g.view, g.moved = f.view, f.view != whole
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
	at, sector, over   int
	gen, rev           int
	late               int // сколько точек ещё не появилось (graphboot.go)
	day                int // какой сегодня день: от него — чёрточки
	look               graphLook
}

// same — кадр без номера: с чем сравнивать нужный.
func (f graphFrame) same() graphFrame { f.id = 0; return f }

// whole — круг целиком, с чёрточками.
func (f graphFrame) whole() graphView {
	w, h, edge := float64(f.cols*f.cw)/2, float64(f.rows*f.ch)/2, (tickGap+tickMost+2)*f.unit()
	return graphView{zoom: max(min(h, (h-edge)/dialRim, (w-edge)/dialRim), 1)}
}

// within — вид в пределах: не дальше круга целиком и не мимо него. Чем он ближе, тем
// дальше его можно сдвинуть, но середина окна — всегда внутри; целиком — стоит на месте.
func (f graphFrame) within() graphView {
	v, far := f.view, f.whole().zoom
	if v.zoom = max(v.zoom, far); v.zoom < far*1.001 {
		v.zoom = far
	}
	free := func(size int) float64 { return min(float64(size)/2*(1/far-1/v.zoom), dialRim) }
	x, y := free(f.cols*f.cw), free(f.rows*f.ch)
	return graphView{v.zoom, min(max(v.x, -x), x), min(max(v.y, -y), y)}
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
	case m.ready && (m.cw <= 0 || m.ch <= 0):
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

// graphItems — подписи нижней линии: сколько всего, а во время запуска — сколько уже
// появилось.
func (m model) graphItems(st theme.Styles) []string {
	g := m.graph
	item := func(s string) string { return " " + st.Row.Render(s) + " " }
	n, links, alone := g.booted(), len(g.edges), g.alone
	if n < len(g.paths) {
		links, alone = 0, 0
		for _, e := range g.edges {
			links += btoi(max(g.rank[e[0]], g.rank[e[1]]) < int32(n))
		}
		for i := range g.paths {
			alone += btoi(g.links(int32(i)) == 0 && g.rank[i] < int32(n))
		}
	}
	return []string{item("graph"), item(countOf(n, "file")), item(countOf(links, "link")), item(fmt.Sprint(alone, " without links"))}
}

func (m model) graphHints() []theme.KeyHint {
	h := []theme.KeyHint{{Key: "←↑↓→", Do: "select"}}
	if m.graph.at >= 0 {
		h = append(h, theme.KeyHint{Key: "enter", Do: "open"}, theme.KeyHint{Key: "ctrl+enter", Do: "new tab"})
	}
	h = append(h, theme.KeyHint{Key: "+/−", Do: "zoom"})
	if m.graph.at >= 0 || m.graph.sector >= 0 {
		h = append(h, theme.KeyHint{Key: "esc", Do: "show all"})
	}
	return h
}

// graphPick — выбрать файл at или папку sector; -1 — ничего. Дерево показывает то же.
func (m model) graphPick(at, sector int) (model, tea.Cmd) {
	g := m.graph
	if at != g.at || sector != g.sector {
		g.side = graphSide{}
	}
	g.at, g.sector = at, sector
	return m.graphReveal() // graphtree.go
}

// graphKey — клавиша над графом; ok — она была для него.
func (m model) graphKey(k string) (model, tea.Cmd, bool) {
	g := m.graph
	if m.help {
		return m, nil, false
	}
	g.boot = false
	var cmd tea.Cmd
	switch k {
	case "up", "down", "left", "right":
		m, cmd = m.graphStep(map[string]vec{"up": {0, -1}, "down": {0, 1}, "left": {-1, 0}, "right": {1, 0}}[k])
	case "enter", "ctrl+enter":
		if g.at >= 0 {
			m, cmd = m.graphOpen(g.at, k == "ctrl+enter")
		}
	case "+", "=", "shift+=":
		m.graphZoom(GraphZoom, g.mouse)
	case "-":
		m.graphZoom(1/GraphZoom, g.mouse)
	case "esc", "backspace":
		m, cmd = m.graphPick(-1, -1)
	default:
		return m, nil, false
	}
	return m, cmd, true
}

// graphFrameNow — кадр, каким граф сейчас виден; ok — есть что видеть.
func (m model) graphFrameNow() (graphFrame, bool) { return m.wantGraph(m.layout()) }

// graphStep — выбрать ближайшую точку в сторону d; ничего не выбрано — самую
// связанную, хоть бы и в выбранной папке.
func (m model) graphStep(d vec) (model, tea.Cmd) {
	g := m.graph
	if _, ok := m.graphFrameNow(); !ok {
		return m, nil
	}
	if g.at < 0 {
		for _, i := range g.order {
			if g.sector < 0 || g.of[i] == int32(g.sector) {
				return m.graphShow(int(i))
			}
		}
		return m, nil
	}
	best, score, from := -1, math.Inf(1), g.pos[g.at]
	for i, p := range g.pos {
		dx, dy := p.x-from.x, p.y-from.y
		along, off := dx*d.x+dy*d.y, math.Abs(dx*d.y)+math.Abs(dy*d.x)
		if i == g.at || along <= 0 || off > 2*along {
			continue
		}
		if s := along + 2*off; s < score {
			best, score = i, s
		}
	}
	if best < 0 {
		return m, nil
	}
	return m.graphShow(best)
}

// graphShow — выбрать файл i так, чтобы его было видно.
func (m model) graphShow(i int) (model, tea.Cmd) {
	g := m.graph
	if f, ok := m.graphFrameNow(); ok {
		w, h := float64(f.cols*f.cw), float64(f.rows*f.ch)
		if p, edge := f.place(g.pos[i]), float64(2*f.ch); p.x < edge || p.y < edge || p.x > w-edge || p.y > h-edge {
			g.view.x, g.view.y = g.pos[i].x, g.pos[i].y // лишнее поправит wantGraph
		}
	}
	return m.graphPick(i, -1)
}

// graphZoom — ближе в by раз; место at (в пикселях от середины) не двигается.
func (m model) graphZoom(by float64, at vec) {
	g := m.graph
	f, ok := m.graphFrameNow()
	if !ok {
		return
	}
	far := f.whole().zoom
	z := min(max(g.view.zoom*by, far), max(far*max(graphClose, float64(len(g.paths))/graphFiles), g.view.zoom))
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

// graphUnder — мышь над графом: ok, и файл (-1 — нет) или папка под ней. Имя — тоже
// файл.
func (m model) graphUnder(x, y int) (at, sector int, ok bool) {
	l := m.layout()
	if f, in := m.panelAt(x, y); !in || f != focusEditor || !m.graphOn() || m.menu || m.help || y < 1 || y > l.h {
		return -1, -1, false
	}
	g := m.graph
	f := g.shown
	if f.id == 0 || f.gen != g.gen {
		return -1, -1, true
	}
	p := vec{(float64(x-l.editX) + 0.5) * float64(f.cw), (float64(y-1) + 0.5) * float64(f.ch)}
	for _, h := range slices.Backward(g.hits) { // имена — поверх точек, последние — поверх всех
		if p.x >= h.x0 && p.x < h.x1 && p.y >= h.y0 && p.y < h.y1 {
			if h.node >= 0 {
				return int(h.node), -1, true
			}
			return -1, int(-1 - h.node), true
		}
	}
	dots := f.dots(g.graphData, g.art)
	at, best := -1, graphHit*float64(f.ch)
	for i, q := range g.pos {
		if q = f.place(q); math.Abs(q.x-p.x) > float64(2*f.ch) || math.Abs(q.y-p.y) > float64(2*f.ch) || f.hides(g.graphData, int32(i)) {
			continue
		}
		if d := math.Hypot(q.x-p.x, q.y-p.y) - dots.radius(int32(i)); d < best {
			at, best = i, d
		}
	}
	return at, -1, true
}

// graphPoint — где на графе клетка мыши x, y: в пикселях от середины.
func (m model) graphPoint(x, y int) vec {
	l := m.layout()
	return vec{(float64(x-l.editX) + 0.5 - float64(l.editW)/2) * float64(m.cw), (float64(y) - 0.5 - float64(l.h)/2) * float64(m.ch)}
}

// graphDown — кнопку нажали.
func (m model) graphDown(ms tea.Mouse) bool {
	at, sector, ok := m.graphUnder(ms.X, ms.Y)
	if ok {
		m.graph.boot = false
		m.graph.press = graphPress{on: true, x: ms.X, y: ms.Y, mod: ms.Mod, at: at, sector: sector}
	}
	return ok
}

// graphMotion — мышь двинулась: с кнопкой — круг за ней, без — имя точки под мышью.
func (m model) graphMotion(ms tea.Mouse) {
	g := m.graph
	p := &g.press
	if !p.on {
		if m.graphOn() {
			at, _, ok := m.graphUnder(ms.X, ms.Y)
			g.over, g.mouse = at, vec{}
			if ok {
				g.mouse = m.graphPoint(ms.X, ms.Y)
			}
		}
		return
	}
	if ms.Button != tea.MouseLeft { // отпустили за окном
		g.press = graphPress{}
		return
	}
	if dx, dy := ms.X-p.x, ms.Y-p.y; dx == 0 && dy == 0 || !g.moved && max(dx, -dx, dy, -dy) < 2 {
		return // целиком круг не двигается: дрогнувшая рука — всё ещё щелчок
	}
	if _, ok := m.graphFrameNow(); ok {
		g.view.x -= float64((ms.X-p.x)*m.cw) / g.view.zoom
		g.view.y -= float64((ms.Y-p.y)*m.ch) / g.view.zoom
	}
	p.moved, p.x, p.y, g.over = true, ms.X, ms.Y, -1
}

// graphUp — кнопку отпустили: круг не двигали — это щелчок.
func (m model) graphUp() (model, tea.Cmd) {
	g := m.graph
	p := g.press
	g.press = graphPress{}
	switch {
	case p.moved || !m.graphOn():
		return m, nil
	case p.at >= 0 && (p.at == g.at || p.mod.Contains(tea.ModCtrl)):
		return m.graphOpen(p.at, p.mod.Contains(tea.ModCtrl))
	}
	return m.graphPick(p.at, p.sector)
}

// graphWheel — колесо над графом: место под мышью не двигается.
func (m model) graphWheel(ms tea.Mouse) bool {
	_, _, ok := m.graphUnder(ms.X, ms.Y)
	by := map[tea.MouseButton]float64{tea.MouseWheelUp: GraphZoom, tea.MouseWheelDown: 1 / GraphZoom}[ms.Button]
	if ok && by > 0 {
		m.graph.boot = false
		m.graphZoom(by, m.graphPoint(ms.X, ms.Y))
	}
	return ok
}
