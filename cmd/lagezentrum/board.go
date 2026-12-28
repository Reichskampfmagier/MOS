package main

import (
	"cmp"
	"maps"
	"math"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"mos/internal/board"
	"mos/internal/theme"
)

// Доска (.board) — вкладка с карточками, группами и стрелками на бесконечном поле.
// Neovim её файл не открывает: у него там пустой буфер, как под таблицей. Доска бывает и
// в половине двойной вкладки, рядом с заметкой.
//
// Поле — картинка, как граф: boarddraw.go. Чтение и запись файла — boardfile.go, мышь —
// boardmouse.go, клавиши и меню — boardkeys.go, набор текста — boardfield.go.
//
// Место и масштаб доски помнит база (treeSaved): в самом файле их нет.

const (
	BoardRoom  = 40   // полю рядом с панелью осталось бы меньше — она поверх
	BoardClose = 2.0  // самое близкое: во сколько раз крупнее обычного
	BoardZoom  = 1.2  // во сколько раз ближе за одно деление колеса
	boardEdge  = 0.92 // вся доска занимает такую долю окна
)

// boardTab — доска. Общая у копий модели: меняет её только Update. Сами карточки (data)
// не меняются, а заменяются: кадр рисуется в фоне.
type boardTab struct {
	ready bool   // прочитана
	busy  bool   // читается
	again bool   // и ещё раз потом
	err   string // не прочиталась
	text  string // файл как есть
	head  string // свойства файла вместе с ---
	data  *board.Board

	view   boardView
	placed bool      // место на экране известно
	rev    int       // сколько раз менялось то, что видно
	mouse  board.Vec // где мышь на картинке; нуль — не над доской
	press  boardPress
	hover  boardHit // что под мышью
	click  boardClick
	sel    []string    // выбранное: карточки, группы, стрелки
	field  *boardField // набирают текст (boardfield.go)
	menu   *boardMenu
	ask    bool         // «delete?»
	seen   *board.Board // то, что видно: data вместе с недоделанным (now)
	rects  []board.Rect // места его карточек
	seenAt int

	edits   int // сколько было правок
	pending int // сколько ещё не на диске
	log     boardLog
	later   []tea.Cmd // то, что начали там, откуда команду не вернуть: отдаёт syncBoard
}

// boardView — что на экране: точка поля в середине окна и масштаб; 1 — обычный: знак
// карточки — как знак заметки.
type boardView struct {
	X    float64 `json:"x"`
	Y    float64 `json:"y"`
	Zoom float64 `json:"zoom"`
}

// isBoard — файл p показывается доской.
func isBoard(p string) bool {
	t, ok := typeOf(p)
	return ok && t.kind == kindBoard
}

// canPair — файлы a и b могут стоять рядом в двойной вкладке: таблица и граф — никогда, а
// доска — не с доской.
func canPair(a, b string) bool {
	alone := func(p string) bool { return p == graphTab || isTable(p) }
	return !alone(a) && !alone(b) && !(isBoard(a) && isBoard(b))
}

// board — доска, где курсор; "" — он не на доске.
func (m model) board() string {
	if i := m.curTab(); i >= 0 && isBoard(m.active(i)) {
		return m.active(i)
	}
	return ""
}

// drawn — там, где курсор, — не текст: таблица, граф или доска.
func (m model) drawn() bool { return m.table() != "" || m.graphOn() || m.board() != "" }

// doc — открытый файл с боковой панелью: заметка или доска.
func (m model) doc() string { return cmp.Or(m.board(), m.file) }

// boardArea — где доска на экране: первый столбец и размер. Первая строка — под рамкой.
type boardArea struct{ x, w, h int }

// boardSeen — доска на экране, хотя бы и без курсора; "" — её нет.
func (m model) boardSeen() (p string, a boardArea) {
	l := m.layout()
	if l.small {
		return "", a
	}
	if !l.two || m.pair().file == "" {
		return m.board(), boardArea{l.editX, l.editW, l.h}
	}
	switch {
	case isBoard(m.halfFile(0)):
		return m.halfFile(0), boardArea{l.editX, l.sep - l.editX, l.h}
	case isBoard(m.halfFile(1)):
		return m.halfFile(1), boardArea{l.sep + 1, l.editX + l.editW - l.sep - 1, l.h}
	}
	return "", a
}

// shownBoard — доска под курсором; nil — её нет.
func (m model) shownBoard() *boardTab { return m.boards[m.board()] }

// touch — видно стало другое: нужен новый кадр.
func (b *boardTab) touch() { b.rev++ }

// now — доска, какой она видна: вместе с тем, что сейчас тянут и набирают.
func (b *boardTab) now() *board.Board {
	if b.seen != nil && b.seenAt == b.rev {
		return b.seen
	}
	d := b.data
	if b.press.live != nil || b.field != nil {
		d = d.Clone()
		if b.press.live != nil {
			b.press.live(d)
		}
		if b.field != nil {
			b.field.put(d)
		}
	}
	b.seen, b.seenAt, b.rects = d, b.rev, make([]board.Rect, len(d.Cards))
	for i := range d.Cards {
		b.rects[i] = d.Cards[i].Rect()
	}
	return d
}

// pick — выбрать ids.
func (b *boardTab) pick(ids ...string) {
	if !slices.Equal(b.sel, ids) {
		b.sel = ids
		b.touch()
	}
	b.ask = false
	b.checkMenu()
}

// prune — из выбранного убрать то, чего на доске больше нет.
func (b *boardTab) prune() {
	b.pick(slices.DeleteFunc(slices.Clone(b.sel), func(id string) bool { return !b.data.Has(id) })...)
}

// ——— Место и масштаб ———

// scale — сколько пикселей в знаке и в строке доски.
func (f boardFrame) scale() (x, y float64) {
	return float64(f.cw) * f.view.Zoom, float64(f.ch) * f.view.Zoom
}

func (f boardFrame) size() (w, h float64) { return float64(f.cols * f.cw), float64(f.rows * f.ch) }

// place — где точка доски p на картинке.
func (f boardFrame) place(p board.Vec) board.Vec {
	x, y := f.scale()
	w, h := f.size()
	return board.Vec{X: (p.X-f.view.X)*x + w/2, Y: (p.Y-f.view.Y)*y + h/2}
}

func (f boardFrame) rect(r board.Rect) board.Rect {
	x, y := f.scale()
	p := f.place(board.Vec{X: r.X, Y: r.Y})
	return board.Rect{X: p.X, Y: p.Y, W: r.W * x, H: r.H * y}
}

// from — точка доски под точкой картинки p.
func (f boardFrame) from(p board.Vec) board.Vec {
	x, y := f.scale()
	w, h := f.size()
	return board.Vec{X: (p.X-w/2)/x + f.view.X, Y: (p.Y-h/2)/y + f.view.Y}
}

// whole — вид на всю доску: не крупнее обычного.
func (f boardFrame) whole(d *board.Board) boardView {
	r, ok := d.Whole()
	if !ok {
		return boardView{Zoom: 1}
	}
	w, h := f.size()
	z := min(w/float64(f.cw)/r.W, h/float64(f.ch)/r.H) * boardEdge
	return boardView{X: r.Mid().X, Y: r.Mid().Y, Zoom: min(z, 1)}
}

// pan — сдвинуть поле на пиксели dx, dy: доска не уходит с экрана совсем.
func (b *boardTab) pan(f boardFrame, dx, dy float64) {
	x, y := f.scale()
	b.view.X -= dx / x
	b.view.Y -= dy / y
	b.within(f)
}

func (b *boardTab) within(f boardFrame) {
	r, ok := b.now().Whole()
	if !ok {
		return
	}
	x, y := f.scale()
	w, h := f.size()
	r = r.Grow(w/x*0.45, h/y*0.45)
	b.view.X, b.view.Y = min(max(b.view.X, r.X), r.X+r.W), min(max(b.view.Y, r.Y), r.Y+r.H)
}

// zoom — ближе в by раз; точка картинки at не двигается. Дальше некуда — доска встаёт
// целиком посередине: так находят то, что ушло с экрана.
func (b *boardTab) zoom(f boardFrame, by float64, at board.Vec) {
	if far := f.whole(b.data); by < 1 && b.view.Zoom*by <= far.Zoom {
		b.view = far
		return
	}
	b.zoomTo(f, min(b.view.Zoom*by, max(BoardClose, b.view.Zoom)), at)
	b.within(f)
}

func (b *boardTab) zoomTo(f boardFrame, z float64, at board.Vec) {
	p := f.from(at)
	b.view.Zoom = z
	f.view = b.view
	q := f.from(at)
	b.view.X += p.X - q.X
	b.view.Y += p.Y - q.Y
}

// ——— Кадр ———

// BoardPicID — номера кадров доски, 0x10000 подряд.
const BoardPicID = 0x1E0000

// boardFrame — кадр доски у терминала: номер, место в клетках и всё, от чего он зависит.
type boardFrame struct {
	id                 uint32
	cols, rows, cw, ch int
	view               boardView
	b                  *boardTab
	rev                int
	caret              bool // каретка набора сейчас горит
	look               graphLook
}

func (f boardFrame) same() boardFrame { f.id = 0; return f }

// boardPic — картинка доски у терминала; доска на экране всегда одна.
type boardPic struct {
	shown, pending boardFrame
	next           uint32
	drawn          time.Time // когда начат последний кадр
	soon           bool      // следующий ждёт своей очереди
	art            *graphNames
	shape          board.Shape // вид последней изменённой стрелки: такой будет новая
	ends           board.Ends
	part           *board.Board // скопированное
	copied         string       // и его текст в буфере обмена
}

// boardSoonMsg — пора рисовать следующий кадр.
type boardSoonMsg struct{}

// boardFrameNow — какой кадр доски нужен сейчас; ok — false: рисовать нечего или некак.
func (m model) boardFrameNow() (boardFrame, bool) {
	p, a := m.boardSeen()
	b := m.boards[p]
	if b == nil || !b.ready || b.err != "" || !m.ready || m.cw <= 0 || m.ch <= 0 {
		return boardFrame{}, false
	}
	st := m.painted().st // под окном настроек доска тускнеет вместе со всем
	f := boardFrame{cols: min(a.w, theme.PlaceholderMax), rows: min(a.h, theme.PlaceholderMax), cw: m.cw, ch: m.ch, b: b, rev: b.rev, look: lookFor(&st)}
	if !b.placed {
		b.placed = true
		if v, ok := m.tree.boards[p]; ok && v.Zoom > 0 {
			b.view = boardView{v.X, v.Y, min(v.Zoom, BoardClose)}
		} else {
			b.view = f.whole(b.data)
		}
	}
	f.view = b.view
	f.caret = b.field != nil && theme.BlinkOn(m.now, b.field.picked)
	return f, true
}

// syncBoard — доска на экране: прочитать её, показать новый кадр. Доски закрытых вкладок
// забываются.
func (m model) syncBoard() (model, tea.Cmd) {
	g, cmds := m.boardPic, []tea.Cmd(nil)
	if !m.open {
		old := g.shown
		g.shown, g.pending = boardFrame{}, boardFrame{}
		return m, dropPic(old.id)
	}
	maps.DeleteFunc(m.boards, func(p string, _ *boardTab) bool { return m.tabAt(p) < 0 })
	if m.board() != "" {
		m.file, m.pos = "", [2]int{} // у Neovim под доской пустой буфер
	}
	p, _ := m.boardSeen()
	for q, b := range m.boards { // ушли с доски — набранное сохраняется
		if b.field != nil && (q != p || q != m.board()) {
			cmds = append(cmds, m.boardFinish(b))
		}
		if q != p {
			b.drop()
		}
		cmds, b.later = append(cmds, b.later...), nil
	}
	if p == "" {
		m.boardOn = ""
		if len(m.boards) > 0 { // вернутся — кадр ещё пригодится
			return m, tea.Batch(cmds...)
		}
		old := g.shown
		g.shown, g.pending = boardFrame{}, boardFrame{}
		return m, dropPic(old.id)
	}
	if m.boards == nil {
		m.boards = map[string]*boardTab{}
	}
	if m.boards[p] == nil {
		m.boards[p] = &boardTab{data: &board.Board{}}
	}
	b := m.boards[p]
	read := tea.Batch(cmds...)
	if m.boardOn != p { // пока её не было видно, файл мог измениться
		m.boardOn = p
		read = tea.Batch(append(cmds, m.readBoard(p))...)
	}
	want, ok := m.boardFrameNow()
	if ok && m.tree.boards != nil {
		m.tree.boards[p] = b.view
	}
	if !ok || g.pending.id != 0 || g.soon || want == g.shown.same() {
		return m, read
	}
	if wait := GraphFrame - time.Since(g.drawn); wait > 0 {
		g.soon = true
		return m, tea.Batch(read, tea.Tick(wait, func(time.Time) tea.Msg { return boardSoonMsg{} }))
	}
	g.drawn = time.Now()
	over := g.shown.id != 0 && g.shown.cols == want.cols && g.shown.rows == want.rows && g.shown.cw == want.cw && g.shown.ch == want.ch
	if want.id = g.shown.id; !over {
		g.next = (g.next + 1) & 0xFFFF
		want.id = BoardPicID + g.next
	}
	g.pending = want
	scene, names := b.scene(m.write()), g.art
	return m, tea.Batch(read, func() tea.Msg {
		png := drawBoard(want, scene, names)
		if over { // того же размера — поверх прежнего
			return tea.Raw(boardPayload{g, want, theme.ImageRedraw(want.id, png)})()
		}
		return tea.Raw(boardPayload{g, want, theme.ImageVirtual(want.id, want.cols, want.rows, png)})()
	})
}

// boardPayload — кадр для терминала (tea.Raw): вернулся в Update — уже там.
type boardPayload struct {
	g   *boardPic
	f   boardFrame
	seq string
}

func (p boardPayload) String() string { return p.seq }

// boardDrawn — кадр у терминала: показать его, прежний убрать.
func (m model) boardDrawn(msg tea.RawMsg) tea.Cmd {
	p, ok := msg.Msg.(boardPayload)
	g := m.boardPic
	switch {
	case !ok || p.g != g:
		return nil
	case p.f != g.pending: // пока рисовался, доску закрыли
		return dropPic(p.f.id)
	}
	old := g.shown
	if g.shown, g.pending = p.f, (boardFrame{}); old.id == p.f.id {
		return nil
	}
	return dropFrame(graphFrame{id: old.id}, GraphDrop)
}

// forget — картинки больше не нужны терминалу (выход).
func (g *boardPic) forget() string {
	s := ""
	for _, f := range []boardFrame{g.shown, g.pending} {
		if f.id != 0 {
			s += theme.DeleteImage(f.id)
		}
	}
	return s
}

// boardRows — доска p: a.h строк по a.w знаков.
func (m model) boardRows(st theme.Styles, p string, a boardArea) []string {
	b, g := m.boards[p], m.boardPic.shown
	word := ""
	switch {
	case b != nil && b.err != "":
		word = b.err
	case m.ready && (m.cw <= 0 || m.ch <= 0):
		word = "no graphics in this terminal"
	case b != nil && b.ready && g.id != 0 && g.b == b:
		rows := make([]string, a.h)
		n := min(g.cols, a.w)
		for i := range rows {
			if i < g.rows {
				rows[i] = theme.PlaceholderRow(g.id, i, n)
			}
			rows[i] += spaces(a.w - n*btoi(i < g.rows))
		}
		return rows
	}
	style := st.Header
	if b != nil && b.err != "" {
		style = st.Error
	}
	body := lipgloss.Place(a.w, a.h, lipgloss.Center, lipgloss.Center, style.Render(word))
	return fitRows(strings.Split(body, "\n"), a.w, a.h)
}

// savedBoards — место и масштаб досок для TreeFile.
func (t *treeState) savedBoards() map[string]boardView {
	out := map[string]boardView{}
	for p, v := range t.boards {
		r := func(x float64) float64 { return math.Round(x*1000) / 1000 }
		out[p] = boardView{r(v.X), r(v.Y), r(v.Zoom)}
	}
	return out
}

// boardsFollow — файлы переехали: доски — за ними.
func (m model) boardsFollow(moves [][2]string) {
	for _, p := range slices.Collect(maps.Keys(m.boards)) {
		if to := movedPath(p, moves); to != p {
			m.boards[to] = m.boards[p]
			delete(m.boards, p)
		}
	}
	for _, p := range slices.Collect(maps.Keys(m.tree.boards)) {
		if to := movedPath(p, moves); to != p {
			m.tree.boards[to] = m.tree.boards[p]
			delete(m.tree.boards, p)
		}
	}
}
