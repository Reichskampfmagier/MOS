package main

import (
	"math"
	"slices"
	"time"

	tea "charm.land/bubbletea/v2"

	"mos/internal/board"
)

// Мышь над доской. Колесо меняет масштаб к месту под мышью, поле тянут за пустое место.
//
//	карточка: середина — двигать, край — новая стрелка, угол — ширина;
//	группа:   название и пустое место — двигать со всем, что внутри, край — размер;
//	стрелка:  у выбранной концы перетаскиваются.
//
// Ctrl с протягиванием — прямоугольник выбора, Ctrl+щелчок — добавить к выбранному или
// открыть ссылку. Двойной щелчок — правка, а по пустому месту — новая карточка.
//
// Тащат — вещь прилипает к сетке; с Alt — двигается свободно.

const (
	GridX, GridY = 2, 1 // сетка, в знаках и строках доски
)

// snap — ближайшее место на сетке шагом step.
func snap(x, step float64) float64 { return math.Round(x/step) * step }

// boardPart — за что взялись.
type boardPart int

const (
	partNone   boardPart = iota
	partBody             // середина карточки или группы, линия стрелки
	partEdge             // край карточки: стрелка
	partCorner           // угол карточки: ширина
	partSize             // край группы: размер
	partName             // название группы
	partFrom             // начало выбранной стрелки
	partTo               // и её конец
)

// boardHit — что под мышью: вещь id, за что её берут; у края — какой он.
type boardHit struct {
	id     string
	part   boardPart
	side   board.Side // partEdge, partCorner
	ex, ey int        // partSize: какие края двигаются
}

type boardWhat int

const (
	pressPan boardWhat = iota
	pressMove
	pressBox   // прямоугольник выбора
	pressWidth // ширина карточки
	pressSize  // размер группы
	pressPull  // стрелка: новая или её конец
	pressText  // выделяют в поле
	pressLink  // Ctrl+щелчок по ссылке
)

// boardPress — кнопку нажали над доской.
type boardPress struct {
	on, moved bool
	what      boardWhat
	x, y      int       // где мышь была в прошлый раз
	at        board.Vec // точка доски, где нажали
	hit       boardHit
	ids       []string // что двигают; у прямоугольника — что было выбрано до него
	single    bool     // щелчок без движения выберет одно это
	link      string
	live      func(*board.Board) // чем правка кончится, если отпустить сейчас
	pull      *boardPull
}

// boardPull — стрелка, которую ведут: конец to (или from, если back) — у мыши.
type boardPull struct {
	arrow board.Arrow
	back  bool // ведут начало
	made  bool // стрелки ещё нет
	at    board.Vec
	on    boardHit // куда попадёт; id пустой — на пустое место
}

// boardClick — прошлый щелчок, чтобы узнать двойной.
type boardClick struct {
	x, y int
	at   time.Time
}

// boardPoint — мышь x, y на картинке доски, в пикселях; ok — она над доской.
func (m model) boardPoint(x, y int) (at board.Vec, ok bool) {
	p, a := m.boardSeen()
	at = board.Vec{X: (float64(x-a.x) + 0.5) * float64(m.cw), Y: (float64(y) - 0.5) * float64(m.ch)}
	b := m.boards[p]
	return at, b != nil && b.ready && b.err == "" && !m.menu && !m.help && m.cw > 0 && m.ch > 0 &&
		x >= a.x && x < a.x+a.w && y >= 1 && y <= a.h && !m.layout().inSide(x)
}

// boardUnder — доска на экране; nil — её нет.
func (m model) boardUnder() *boardTab {
	p, _ := m.boardSeen()
	return m.boards[p]
}

// boardPressed — кнопку держат над доской.
func (m model) boardPressed() bool {
	b := m.boardUnder()
	return b != nil && b.press.on
}

// drop — бросить то, что тянули: всё как было.
func (b *boardTab) drop() {
	if b.press.on || b.hover != (boardHit{}) {
		b.press, b.hover = boardPress{}, boardHit{}
		b.touch()
	}
}

// ——— Что под мышью ———

// hit — что под точкой картинки p; edit — доску можно править.
func (b *boardTab) hit(f boardFrame, p board.Vec, edit bool, names *graphNames) boardHit {
	d := b.now()
	cw, ch := float64(f.cw), float64(f.ch)
	if edit {
		for _, id := range b.sel { // концы выбранной стрелки — поверх всего
			a := d.Arrow(id)
			if a == nil {
				continue
			}
			if path, ok := f.arrowPath(d, *a); ok {
				for i, q := range []board.Vec{path[len(path)-1], path[0]} {
					if math.Abs(q.X-p.X) <= cw*0.9 && math.Abs(q.Y-p.Y) <= ch*0.6 {
						return boardHit{id: id, part: []boardPart{partTo, partFrom}[i]}
					}
				}
			}
		}
	}
	for i := len(d.Cards) - 1; i >= 0; i-- {
		if r := f.rect(b.rects[i]); r.Has(p) {
			return cardPart(d.Cards[i].ID, r, p, edit, cw, ch)
		}
	}
	if edit {
		for i := len(d.Cards) - 1; i >= 0; i-- {
			if r := f.rect(b.rects[i]); r.Grow(1.2*cw, 0.6*ch).Has(p) {
				if h := cardPart(d.Cards[i].ID, r, p, edit, cw, ch); h.part != partBody {
					return h
				}
			}
		}
	}
	best, id := 0.45*ch, ""
	for _, a := range d.Arrows {
		path, ok := f.arrowPath(d, a)
		if !ok {
			continue
		}
		if r, px := f.arrowLabel(a, path, names); px > 0 && r.Has(p) {
			return boardHit{id: a.ID, part: partBody}
		}
		if far := board.Far(path, p); far <= best {
			best, id = far, a.ID
		}
	}
	if id != "" {
		return boardHit{id: id, part: partBody}
	}
	var in boardHit
	small := math.Inf(1)
	for _, g := range d.Groups {
		if r, px := f.groupName(g, names); px > 0 && r.Has(p) {
			return boardHit{id: g.ID, part: partName}
		}
		r := f.rect(g.Rect())
		if size := r.W * r.H; size < small && r.Grow(0.6*cw, 0.6*ch).Has(p) {
			h := groupPart(g.ID, r, p, edit, cw, ch)
			if h.part == partBody && !r.Has(p) {
				continue
			}
			in, small = h, size
		}
	}
	return in
}

// cardPart — за что взялись у карточки на месте r.
func cardPart(id string, r board.Rect, p board.Vec, edit bool, cw, ch float64) boardHit {
	h := boardHit{id: id, part: partBody}
	if !edit || r.W < 8*cw || r.H < 1.2*ch {
		return h
	}
	left, right := p.X-r.X, r.X+r.W-p.X
	up, down := p.Y-r.Y, r.Y+r.H-p.Y
	if (up < 0.25*ch || down < 0.25*ch) && min(left, right) < 2*cw { // угол
		h.part, h.side = partCorner, board.Right
		if left < right {
			h.side = board.Left
		}
		return h
	}
	switch {
	case left < cw:
		h.part, h.side = partEdge, board.Left
	case right < cw:
		h.part, h.side = partEdge, board.Right
	case up < 0.25*ch:
		h.part, h.side = partEdge, board.Top
	case down < 0.25*ch:
		h.part, h.side = partEdge, board.Bottom
	}
	return h
}

// groupPart — за что взялись у группы на месте r.
func groupPart(id string, r board.Rect, p board.Vec, edit bool, cw, ch float64) boardHit {
	h := boardHit{id: id, part: partBody}
	if !edit || r.W < 4*cw || r.H < 1.5*ch {
		return h
	}
	at := func(from, long, x, near float64) int {
		return btoi(math.Abs(x-from-long) <= near) - btoi(math.Abs(x-from) <= near)
	}
	h.ex, h.ey = at(r.X, r.W, p.X, 0.7*cw), at(r.Y, r.H, p.Y, 0.55*ch)
	if h.ex != 0 || h.ey != 0 {
		h.part = partSize
	}
	return h
}

// linkAt — ссылка в карточке под точкой картинки p; "" — её там нет.
func (b *boardTab) linkAt(f boardFrame, p board.Vec) string {
	d := b.now()
	cw, ch := f.scale()
	if ch < boardLeast {
		return ""
	}
	for i := len(d.Cards) - 1; i >= 0; i-- {
		r := f.rect(b.rects[i])
		if !r.Has(p) {
			continue
		}
		text := []rune(d.Cards[i].Text)
		lines := board.Wrap(text, board.TextW(d.Cards[i].W))
		row, col := int(math.Floor((p.Y-r.Y)/ch-0.5)), (p.X-r.X)/cw-board.Pad
		if row < 0 || row >= len(lines) || col < 0 || col >= float64(runesW(text[lines[row].From:lines[row].To])) {
			return ""
		}
		at := posAt(text, append(lines[:row:row], board.Line{From: lines[row].From, To: lines[row].To}), row, int(col))
		for _, l := range cardLinks(d.Cards[i].Text) {
			if at >= l.from && at < l.to {
				return l.target
			}
		}
		return ""
	}
	return ""
}

// ——— Нажали ———

// boardClick — щелчок, пока на доске что-то открыто: поле, меню, вопрос. done — дальше он
// ничего не значит.
func (m model) boardClick(b *boardTab, ms tea.Mouse) (_ model, _ tea.Cmd, done bool) {
	switch {
	case b.field != nil:
		f, ok := m.boardFrameNow()
		at, over := m.boardPoint(ms.X, ms.Y)
		if ok && over {
			if pos, in := b.fieldAt(f, m.boardPic.art, at); in {
				x := b.field
				x.pos, x.goal, x.run = pos, -1, ""
				if ms.Mod&tea.ModShift == 0 {
					x.from = pos
				}
				b.press = boardPress{on: true, what: pressText, x: ms.X, y: ms.Y}
				return m, m.boardTyped(b), true
			}
		}
		view := b.view
		cmd := m.boardFinish(b)
		return m, cmd, over && view != b.view // вид вернулся: под мышью уже другое
	case b.menu != nil:
		b.menu = nil // щелчок мимо меню только закрывает его
		return m, nil, true
	case b.ask:
		b.ask = false
		return m, nil, true
	}
	return m, nil, false
}

// boardDown — левую кнопку нажали.
func (m model) boardDown(ms tea.Mouse) (_ model, _ tea.Cmd, ok bool) {
	at, ok := m.boardPoint(ms.X, ms.Y)
	f, drawn := m.boardFrameNow()
	if !ok || !drawn {
		return m, nil, false
	}
	m.err = ""
	if m.board() == "" { // курсор — в другой половине двойной вкладки
		m = m.toHalf(!m.rightHalf())
	}
	b, edit, ctrl := m.boardUnder(), m.write(), ms.Mod&tea.ModCtrl != 0
	p := boardPress{on: true, x: ms.X, y: ms.Y, at: f.from(at), hit: b.hit(f, at, edit, m.boardPic.art)}
	last := b.click
	b.click = boardClick{ms.X, ms.Y, time.Now()}
	double := edit && !ctrl && last.x == ms.X && last.y == ms.Y && time.Since(last.at) < DoubleClick
	h := p.hit
	if ctrl {
		p.link = b.linkAt(f, at)
	}
	d := b.data
	card, group, arrow := d.Card(h.id), d.Group(h.id), d.Arrow(h.id)
	switch {
	case double:
		b.click = boardClick{}
		var x *boardField
		switch {
		case card != nil:
			c := *card
			x = &boardField{card: &c}
		case arrow != nil:
			a := *arrow
			x = &boardField{arrow: &a}
		case h.part == partName:
			g := *group
			x = &boardField{group: &g}
		default:
			c := b.newCard(p.at)
			x = &boardField{card: &c, made: true}
		}
		return m, m.boardOpen(b, x), true
	case p.link != "":
		p.what = pressLink
	case !edit: // только смотреть
	case ctrl:
		p.what, p.ids = pressBox, slices.Clone(b.sel)
	case h.part == partEdge:
		p.what = pressPull
		p.pull = &boardPull{made: true, at: p.at, arrow: board.Arrow{ID: d.NextID(), From: h.id, FromSide: h.side, Shape: m.newShape(b), Ends: m.newEnds(b)}}
	case h.part == partTo || h.part == partFrom:
		p.what = pressPull
		p.pull = &boardPull{back: h.part == partFrom, at: p.at, arrow: *arrow}
	case h.part == partCorner:
		p.what = pressWidth
		b.pick(h.id)
	case h.part == partSize:
		p.what = pressSize
		b.pick(h.id)
	case arrow != nil:
		b.pick(h.id) // стрелка сама не двигается: тянут поле
	case h.id != "":
		p.what = pressMove
		if p.single = slices.Contains(b.sel, h.id); !p.single {
			b.pick(h.id)
		}
		p.ids = d.With(b.boxes())
	}
	b.press = p
	b.touch()
	return m, nil, true
}

// newShape, newEnds — вид новой стрелки: как у последней изменённой, а в этот раз ни одной
// не меняли — как у последней на доске.
func (m model) newShape(b *boardTab) board.Shape {
	if s := m.boardPic.shape; s != "" {
		return s
	}
	if n := len(b.data.Arrows); n > 0 {
		return shapeOf(&b.data.Arrows[n-1])
	}
	return board.Curve
}

func (m model) newEnds(b *boardTab) board.Ends {
	if e := m.boardPic.ends; e != "" {
		return e
	}
	if n := len(b.data.Arrows); n > 0 {
		return endsOf(&b.data.Arrows[n-1])
	}
	return board.One
}

// ——— Двигают ———

// boardMotion — мышь двинулась.
func (m model) boardMotion(ms tea.Mouse) (model, tea.Cmd) {
	b := m.boardUnder()
	if b == nil {
		return m, nil
	}
	at, over := m.boardPoint(ms.X, ms.Y)
	if b.mouse = at; !over {
		b.mouse = board.Vec{}
	}
	f, drawn := m.boardFrameNow()
	p := &b.press
	if !p.on {
		h := boardHit{}
		if over && drawn && m.write() && b.field == nil && b.menu == nil {
			h = b.hit(f, at, true, m.boardPic.art)
		}
		if h != b.hover {
			b.hover = h
			b.touch()
		}
		return m, nil
	}
	if ms.Button != tea.MouseLeft { // отпустили за окном
		return m.boardUp(ms)
	}
	if ms.X == p.x && ms.Y == p.y || !drawn {
		return m, nil
	}
	dx, dy := ms.X-p.x, ms.Y-p.y
	p.moved, p.x, p.y = true, ms.X, ms.Y
	free := ms.Mod&tea.ModAlt != 0
	to := f.from(at)
	switch p.what {
	case pressPan, pressLink:
		p.link = ""
		b.pan(f, float64(dx*m.cw), float64(dy*m.ch))
	case pressText:
		if pos, _ := b.fieldAt(f, m.boardPic.art, at); b.field != nil {
			b.field.pos = pos
			return m, m.boardTyped(b)
		}
	case pressMove:
		b.dragTo(to, free)
	case pressBox:
		b.boxTo(f, to)
	case pressWidth:
		b.widthTo(to)
	case pressSize:
		b.sizeTo(to, free)
	case pressPull:
		b.pullTo(f, at, m.boardPic.art)
	}
	return m, nil
}

// dragTo — выбранное едет за мышью; к сетке прилипает то, за что взялись.
func (b *boardTab) dragTo(to board.Vec, free bool) {
	p := &b.press
	dx, dy := to.X-p.at.X, to.Y-p.at.Y
	if r, ok := b.data.Rect(p.hit.id); ok && !free {
		dx, dy = snap(r.X+dx, GridX)-r.X, snap(r.Y+dy, GridY)-r.Y
	}
	ids := p.ids
	p.live = func(d *board.Board) {
		d.Move(ids, dx, dy)
		d.Raise(ids)
	}
	b.touch()
}

// boxTo — прямоугольник выбора до точки to: карточки, которых он касается, группы, что в
// нём целиком, и стрелки, чья середина в нём.
func (b *boardTab) boxTo(f boardFrame, to board.Vec) {
	p := &b.press
	p.pull = &boardPull{at: to}
	r := board.Around(p.at, to)
	d := b.now()
	sel := slices.Clone(p.ids)
	add := func(id string) {
		if !slices.Contains(sel, id) {
			sel = append(sel, id)
		}
	}
	for i, c := range d.Cards {
		if r.Meets(b.rects[i]) {
			add(c.ID)
		}
	}
	for _, g := range d.Groups {
		if r.Holds(g.Rect()) {
			add(g.ID)
		}
	}
	px := f.rect(r)
	for _, a := range d.Arrows {
		if path, ok := f.arrowPath(d, a); ok && px.Has(board.Half(path)) {
			add(a.ID)
		}
	}
	b.pick(sel...)
	b.touch()
}

// widthTo — край карточки тянут до точки to: другой её край на месте.
func (b *boardTab) widthTo(to board.Vec) {
	p := &b.press
	id, left, x := p.hit.id, p.hit.side == board.Left, to.X-p.at.X
	p.live = func(d *board.Board) {
		c := d.Card(id)
		if c == nil {
			return
		}
		w := c.W + x
		if left {
			w = c.W - x
		}
		w = min(max(math.Round(w), board.CardMin), board.CardMax)
		if left {
			c.X += c.W - w
		}
		c.W = w
	}
	b.touch()
}

// sizeTo — края группы тянут до точки to.
func (b *boardTab) sizeTo(to board.Vec, free bool) {
	p := &b.press
	h, dx, dy := p.hit, to.X-p.at.X, to.Y-p.at.Y
	p.live = func(d *board.Board) {
		g := d.Group(h.id)
		if g == nil {
			return
		}
		side := func(at, long *float64, e int, by, least, grid float64) {
			from, to := *at, *at+*long
			move := func(x float64) float64 {
				if x += by; !free {
					x = snap(x, grid)
				}
				return x
			}
			if e < 0 {
				from = min(move(from), to-least)
			} else if e > 0 {
				to = max(move(to), from+least)
			}
			*at, *long = from, to-from
		}
		side(&g.X, &g.W, h.ex, dx, board.GroupMinW, GridX)
		side(&g.Y, &g.H, h.ey, dy, board.GroupMinH, GridY)
	}
	b.touch()
}

// pullTo — конец стрелки у точки картинки at.
func (b *boardTab) pullTo(f boardFrame, at board.Vec, names *graphNames) {
	p := b.press.pull
	p.at = f.from(at)
	p.on = b.target(f, at, names, p)
	a := p.arrow
	if p.on.id == "" {
		b.press.live = func(d *board.Board) { d.Remove([]string{a.ID}) } // рисуется отдельно (pullPath)
		b.touch()
		return
	}
	b.press.live = func(d *board.Board) { p.join(d, p.on) }
	b.touch()
}

// joined — стрелка, конец которой попал в on.
func (p *boardPull) joined(on boardHit) board.Arrow {
	a := p.arrow
	if p.back {
		a.From, a.FromSide = on.id, on.side
	} else {
		a.To, a.ToSide = on.id, on.side
	}
	return a
}

// join — поставить конец стрелки на доске d.
func (p *boardPull) join(d *board.Board, on boardHit) {
	a := p.joined(on)
	if was := d.Arrow(a.ID); was != nil && !p.made {
		if p.back {
			was.From, was.FromSide = a.From, a.FromSide
		} else {
			was.To, was.ToSide = a.To, a.ToSide
		}
	} else if p.made && d.Has(a.From) && d.Has(a.To) {
		d.AddArrow(a)
	}
}

// target — куда попадёт конец стрелки у точки at: карточка или группа, и какой её край;
// середина — сторона выбирается сама.
func (b *boardTab) target(f boardFrame, at board.Vec, names *graphNames, p *boardPull) boardHit {
	d := b.data
	cw, ch := float64(f.cw), float64(f.ch)
	other := p.arrow.From
	if p.back {
		other = p.arrow.To
	}
	for _, near := range []float64{0, 1} {
		for i := len(d.Cards) - 1; i >= 0; i-- {
			if r := f.rect(d.Cards[i].Rect()); r.Grow(near*1.2*cw, near*0.6*ch).Has(at) && d.Cards[i].ID != other {
				return boardHit{id: d.Cards[i].ID, part: partEdge, side: sideAt(r, at, cw, ch)}
			}
		}
	}
	for _, g := range d.Groups {
		if g.ID == other {
			continue
		}
		if r, px := f.groupName(g, names); px > 0 && r.Has(at) {
			return boardHit{id: g.ID, part: partEdge, side: board.Top}
		}
		r := f.rect(g.Rect())
		if h := groupPart(g.ID, r, at, true, cw, ch); h.part == partSize && r.Grow(cw, ch).Has(at) {
			return boardHit{id: g.ID, part: partEdge, side: sideAt(r, at, cw, ch)}
		}
	}
	return boardHit{}
}

// sideAt — у какого края прямоугольника r точка p; в середине — ни у какого.
func sideAt(r board.Rect, p board.Vec, cw, ch float64) board.Side {
	x, y := min(0.25*r.W, 3*cw), min(0.25*r.H, 0.75*ch)
	best, side := 1.0, board.Auto
	for _, e := range []struct {
		far  float64
		side board.Side
	}{{(p.X - r.X) / x, board.Left}, {(r.X + r.W - p.X) / x, board.Right}, {(p.Y - r.Y) / y, board.Top}, {(r.Y + r.H - p.Y) / y, board.Bottom}} {
		if e.far < best {
			best, side = e.far, e.side
		}
	}
	return side
}

// ——— Отпустили ———

// boardUp — кнопку отпустили.
func (m model) boardUp(ms tea.Mouse) (model, tea.Cmd) {
	b := m.boardUnder()
	p := b.press
	b.press = boardPress{}
	b.touch()
	switch p.what {
	case pressPan:
		if !p.moved && p.hit.id == "" {
			b.pick()
		}
	case pressLink:
		if p.link != "" && m.files != nil {
			at := m.boardPath(b)
			return m.followFrom(at, at, p.link, true) // links.go
		}
	case pressMove:
		if !p.moved && p.single {
			b.pick(p.hit.id)
		}
	case pressBox:
		if p.moved {
			break
		}
		if id := p.hit.id; id == "" {
			b.pick()
		} else if i := slices.Index(b.sel, id); i >= 0 {
			b.pick(slices.Delete(slices.Clone(b.sel), i, i+1)...)
		} else {
			b.pick(append(slices.Clone(b.sel), id)...)
		}
	case pressPull:
		return m.pulled(b, p)
	}
	if p.live == nil || !changes(b.data, p.live) {
		return m, nil
	}
	return m, m.boardEdit(b, p.live)
}

// changes — правка что-то меняет.
func changes(d *board.Board, change func(*board.Board)) bool {
	c := d.Clone()
	change(c)
	a, _ := d.Format()
	b, err := c.Format()
	return err != nil || a != b
}

// pulled — конец стрелки отпустили. На пустом месте — там новая карточка, уже соединённая.
func (m model) pulled(b *boardTab, p boardPress) (model, tea.Cmd) {
	pull := p.pull
	if !p.moved {
		if pull.made { // просто щелчок по краю карточки
			b.pick(p.hit.id)
		}
		return m, nil
	}
	if pull.on.id != "" {
		if !changes(b.data, p.live) {
			return m, nil
		}
		cmd := m.boardEdit(b, p.live)
		b.pick(pull.arrow.ID)
		return m, cmd
	}
	r, ok := b.data.Rect(pull.arrow.From)
	if !pull.made || !ok || r.Grow(3, 1).Has(pull.at) { // конец готовой стрелки бросили мимо или никуда не увели
		return m, nil
	}
	c := board.Card{ID: b.data.NextID(), W: board.CardNew, X: pull.at.X, Y: pull.at.Y - 1}
	switch pull.arrow.FromSide { // под мышью — край, которым она соединена
	case board.Left:
		c.X -= c.W
	case board.Top:
		c.X, c.Y = c.X-c.W/2, c.Y-1
	case board.Bottom:
		c.X, c.Y = c.X-c.W/2, c.Y+1
	}
	c.X, c.Y = snap(c.X, GridX), snap(c.Y, GridY)
	a := pull.arrow
	a.ID = "" // номер — после карточки
	return m, m.boardOpen(b, &boardField{card: &c, made: true, link: &a})
}

// boardWheel — колесо: место под мышью не двигается.
func (m model) boardWheel(ms tea.Mouse) bool {
	at, ok := m.boardPoint(ms.X, ms.Y)
	if !ok {
		return false
	}
	by := map[tea.MouseButton]float64{tea.MouseWheelUp: BoardZoom, tea.MouseWheelDown: 1 / BoardZoom}[ms.Button]
	if f, ok := m.boardFrameNow(); ok && by > 0 {
		m.boardUnder().zoom(f, by, at)
	}
	return true
}
