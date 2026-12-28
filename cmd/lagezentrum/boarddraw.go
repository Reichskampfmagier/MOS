package main

import (
	"cmp"
	"image"
	"math"
	"slices"
	"sync"

	"mos/internal/board"
)

// Кадр доски — картинка теми же красками, что граф (graphink.go). Снизу вверх: группы, от
// больших к маленьким, стрелки, карточки, подписи стрелок. Что где — собирается по
// порядку, а рисуется полосами на всех ядрах.
//
// Издалека вместо мелкого текста — первая строка карточки; имена групп держатся дольше.

const (
	boardLeast = 10.0 // буквы ниже — уже не текст, а первая строка
	boardWord  = 0.75 // её высота в строках окна, если карточка выше
	boardTiny  = 7.0  // и мельче этого её нет
	groupWord  = 0.8  // имя группы не мельче, в строках окна
	cardRound  = 0.22 // скругление углов, в строках доски
	arrowHead  = 0.62 // длина острия, в строках доски
	boardUnit  = 1.0  // отступ ломаной от карточки, в строках доски
)

// boardScene — что рисовать: снимок доски, который уже не меняется.
type boardScene struct {
	data   *board.Board
	sel    map[string]bool
	hover  boardHit // у чего показать, за что браться
	target boardHit // куда попадёт стрелка, которую ведут
	pull   *board.Arrow
	free   board.Vec // её свободный конец
	back   bool      // это начало
	box    board.Rect
	typing *boardTyping
}

// boardTyping — поле, где набирают.
type boardTyping struct {
	id       string
	text     []rune
	pos      int
	from, to int // выделено
}

// scene — edit: доску можно править.
func (b *boardTab) scene(edit bool) boardScene {
	s := boardScene{data: b.now(), sel: map[string]bool{}}
	for _, id := range b.sel {
		s.sel[id] = true
	}
	p := b.press
	switch {
	case p.what == pressBox && p.moved:
		s.box = board.Around(p.at, p.pull.at)
	case p.what == pressPull && p.moved:
		if s.target = p.pull.on; s.target.id == "" {
			a := p.pull.arrow
			s.pull, s.free, s.back = &a, p.pull.at, p.pull.back
		}
	case !p.on && edit && b.field == nil:
		s.hover = b.hover
	}
	if f := b.field; f != nil {
		from, to := f.marked()
		s.typing = &boardTyping{id: f.id(), text: f.text, pos: f.pos, from: from, to: to}
		if f.made { // номер у неё тот, под каким она легла на доску
			if n := len(s.data.Cards); f.card != nil && n > 0 {
				s.typing.id = s.data.Cards[n-1].ID
			} else if n := len(s.data.Groups); f.group != nil && n > 0 {
				s.typing.id = s.data.Groups[n-1].ID
			}
		}
	}
	return s
}

// boardInk — рисунок между строками пикселей y0 и y1.
type boardInk struct {
	y0, y1 float64
	do     func(k *ink, up float64) // up — на сколько полоса ниже начала картинки
}

// boardPainter — собирает рисунки кадра.
type boardPainter struct {
	f     boardFrame
	c     graphInks
	names *graphNames
	w, h  float64
	ops   []boardInk
	glyph map[int]*[0x500]*image.Alpha // буквы по высоте: латиница и кириллица
}

var boardDraw sync.Mutex // кадр рисуется один за раз: нарисованные буквы — общие

// drawBoard — кадр f (PNG).
func drawBoard(f boardFrame, s boardScene, names *graphNames) []byte {
	boardDraw.Lock()
	defer boardDraw.Unlock()
	pal := f.look.palette()
	flat := f.look.flat(pal)
	k := &names.top
	if n := f.cols * f.cw * f.rows * f.ch; cap(k.pix) < n {
		k.pix = make([]uint8, n)
	} else {
		k.pix = k.pix[:n]
		clear(k.pix)
	}
	k.w, k.h, k.flat = f.cols*f.cw, f.rows*f.ch, &flat
	p := &boardPainter{f: f, c: f.look.inks(), names: names, glyph: map[int]*[0x500]*image.Alpha{}}
	p.w, p.h = f.size()
	p.paint(s)
	k.bands(func(_ int, part *ink, up float64) {
		for _, o := range p.ops {
			if o.y1 >= up && o.y0 <= up+float64(part.h) {
				o.do(part, up)
			}
		}
	})
	return k.png(pal)
}

func (p *boardPainter) add(y0, y1 float64, do func(k *ink, up float64)) {
	if y1 >= 0 && y0 <= p.h {
		p.ops = append(p.ops, boardInk{y0, y1, do})
	}
}

// seen — r попадает на картинку.
func (p *boardPainter) seen(r board.Rect) bool { return r.Meets(board.Rect{W: p.w, H: p.h}) }

// thin — толщина линии: в крупном масштабе — толще.
func (p *boardPainter) thin(wide float64) float64 {
	return max(wide*float64(p.f.ch)/graphLine*math.Sqrt(min(p.f.view.Zoom, 1.5)), 1)
}

func (p *boardPainter) paint(s boardScene) {
	d := s.data
	groups := slices.Clone(d.Groups)
	slices.SortStableFunc(groups, func(a, b board.Group) int { return cmp.Compare(b.W*b.H, a.W*a.H) })
	for _, g := range groups {
		p.group(s, g)
	}
	var labels []func()
	for _, a := range d.Arrows {
		if l := p.arrow(s, a); l != nil {
			labels = append(labels, l)
		}
	}
	for _, l := range labels {
		l()
	}
	if s.pull != nil {
		p.pull(s)
	}
	for _, c := range d.Cards {
		p.card(s, c)
	}
	p.marks(s)
}

// ——— Группа ———

func (p *boardPainter) group(s boardScene, g board.Group) {
	r := p.f.rect(g.Rect())
	name, px := p.f.groupName(g, p.names)
	if !p.seen(r.Join(name)) {
		return
	}
	edge, wide, c := p.c.rule, p.thin(1), p.c.label
	if s.target.id == g.ID || s.hover.id == g.ID && s.hover.part == partSize {
		edge = p.c.label
	}
	if s.sel[g.ID] {
		edge, wide, c = p.c.text, p.thin(1.6), p.c.top
	}
	p.box(r, p.c.plate, 0.3, edge, wide)
	if s.typing != nil && s.typing.id == g.ID {
		name, px = p.f.nameField(g, p.names)
		p.line(name, *s.typing, px)
	} else if px > 0 {
		p.words(name.X, name.Y, []rune(safeName(g.Name)), name.W, px, c)
	}
}

// line — поле в одну строку: название или подпись, которую правят.
func (p *boardPainter) line(r board.Rect, t boardTyping, px int) {
	cw := p.names.charW(px)
	p.add(r.Y-2, r.Y+r.H+2, func(k *ink, up float64) { k.panel(r.Grow(cw/2, 2), up, 0, p.c.plate, 1, 0, 0) })
	p.marked(t, 0, len(t.text), r.X, r.Y, cw, r.H)
	p.text(r.X, r.Y, t.text, cw, r.H, p.c.top)
	if p.f.caret {
		p.caret(r.X+float64(runesW(t.text[:t.pos]))*cw, r.Y, r.H)
	}
}

// marked — подложка выделенного в строке из знаков from…to.
func (p *boardPainter) marked(t boardTyping, from, to int, x, y, cw, ch float64) {
	a, b := max(t.from, from), min(t.to, to)
	if a >= b {
		return
	}
	x0, x1 := x+float64(runesW(t.text[from:a]))*cw, x+float64(runesW(t.text[from:b]))*cw
	p.add(y, y+ch, func(k *ink, up float64) {
		k.box(int(x0), int(y)-int(up), int(x1), int(y+ch)-int(up), p.c.dot, 0.8)
	})
}

func (p *boardPainter) caret(x, y, ch float64) {
	wide := max(int(p.thin(1.6)+0.5), 2)
	p.add(y, y+ch, func(k *ink, up float64) {
		k.box(int(x)-wide/2, int(y)-int(up), int(x)-wide/2+wide, int(y+ch)-int(up), p.c.top, 1)
	})
}

// nameField — место названия, пока его правят: не уже нескольких знаков.
func (f boardFrame) nameField(g board.Group, names *graphNames) (board.Rect, int) {
	r := f.rect(g.Rect())
	px := f.namePx()
	return board.Rect{X: r.X, Y: r.Y - float64(px)*1.15, W: float64(max(runesW([]rune(g.Name))+1, 8)) * names.charW(px), H: float64(px)}, px
}

// labelField — то же для подписи.
func (f boardFrame) labelField(a board.Arrow, path []board.Vec, names *graphNames) (board.Rect, int) {
	_, y := f.scale()
	px := int(math.Round(y * 0.9))
	m, w := board.Half(path), float64(max(runesW([]rune(a.Text))+1, 6))*names.charW(px)
	return board.Rect{X: m.X - w/2, Y: m.Y - float64(px)/2, W: w, H: float64(px)}, px
}

// namePx — высота букв в названии группы.
func (f boardFrame) namePx() int {
	return int(math.Round(max(float64(f.ch)*f.view.Zoom, groupWord*float64(f.ch))))
}

// groupName — где имя группы: над её левым углом, не шире её; px — высота букв, 0 — не
// влезает.
func (f boardFrame) groupName(g board.Group, names *graphNames) (board.Rect, int) {
	r := f.rect(g.Rect())
	px := f.namePx()
	cw := names.charW(px)
	if g.Name == "" || r.W < 3*cw {
		return r, 0
	}
	return board.Rect{X: r.X, Y: r.Y - float64(px)*1.15, W: min(textW(safeName(g.Name))*cw, r.W), H: float64(px)}, px
}

// ——— Карточка ———

func (p *boardPainter) card(s boardScene, c board.Card) {
	r := p.f.rect(c.Rect())
	if !p.seen(r) {
		return
	}
	text, edge, wide := p.c.text, p.c.dot, p.thin(1)
	if s.target.id == c.ID {
		edge = p.c.text
	}
	if s.sel[c.ID] {
		edge, wide = p.c.top, p.thin(2)
	}
	p.box(r, p.c.plate, 1, edge, wide)
	x, y := p.f.scale()
	if y < boardLeast {
		p.firstLine(r, c, text)
		return
	}
	runes := []rune(c.Text)
	links, w := cardLinks(c.Text), board.TextW(c.W)
	for i, l := range board.Wrap(runes, w) {
		left, top := r.X+float64(board.Pad+c.Align.Lead(runes, l, w))*x, r.Y+(0.5+float64(i))*y
		if top > p.h || top+y < 0 {
			continue
		}
		if s.typing != nil && s.typing.id == c.ID {
			p.marked(*s.typing, l.From, l.To, left, top, x, y)
		}
		p.text(left, top, runes[l.From:l.To], x, y, text)
		for _, k := range links {
			if a, b := max(k.from, l.From), min(k.to, l.To); a < b {
				from, to := runesW(runes[l.From:a]), runesW(runes[l.From:b])
				p.under(left+float64(from)*x, left+float64(to)*x, top+y*0.93, text)
			}
		}
	}
	if t := s.typing; t != nil && t.id == c.ID && p.f.caret {
		lines := board.Wrap(runes, w)
		row, col := spotOf(runes, lines, t.pos)
		p.caret(r.X+float64(board.Pad+min(col+c.Align.Lead(runes, lines[row], w), w))*x, r.Y+(0.5+float64(row))*y, y)
	}
}

// firstLine — первая строка карточки крупнее, чем была бы: по середине высоты.
func (p *boardPainter) firstLine(r board.Rect, card board.Card, c uint8) {
	px := int(min(boardWord*float64(p.f.ch), r.H*0.9))
	cw := p.names.charW(px)
	if float64(px) < boardTiny || r.W < 5*cw {
		return
	}
	runes := []rune(card.Text)
	from := 0
	for from < len(runes) && (runes[from] == '\n' || runes[from] == ' ') {
		from++
	}
	runes = runes[from:]
	if i := slices.Index(runes, '\n'); i >= 0 {
		runes = runes[:i]
	}
	left := cw
	if card.Align == board.TextCenter {
		left = max((r.W-float64(runesW(runes))*cw)/2, cw)
	}
	p.words(r.X+left, r.Y+(r.H-float64(px))/2, runes, r.W-2*cw, px, c)
}

func runesW(r []rune) int {
	n := 0
	for _, x := range r {
		n += board.RuneW(x)
	}
	return n
}

// ——— Стрелка ———

// arrowPath — путь стрелки a на картинке; ok — false: соединять нечего.
func (f boardFrame) arrowPath(d *board.Board, a board.Arrow) (path []board.Vec, ok bool) {
	from, ok1 := d.Rect(a.From)
	to, ok2 := d.Rect(a.To)
	if !ok1 || !ok2 {
		return nil, false
	}
	return f.route(a, f.rect(from), f.rect(to)), true
}

func (f boardFrame) route(a board.Arrow, from, to board.Rect) []board.Vec {
	s, e := a.Sides(from, to)
	_, y := f.scale()
	return board.Route(a.Shape, from.At(s), s, to.At(e), e, boardUnit*y)
}

// around — прямоугольник вокруг пути.
func around(path []board.Vec) board.Rect {
	box := board.Rect{X: path[0].X, Y: path[0].Y, W: 1e-6, H: 1e-6}
	for _, q := range path {
		box = box.Join(board.Rect{X: q.X, Y: q.Y, W: 1e-6, H: 1e-6})
	}
	return box
}

// pull — стрелка, которую ведут: один её конец у мыши.
func (p *boardPainter) pull(s boardScene) {
	id := s.pull.From
	if s.back {
		id = s.pull.To
	}
	r, ok := s.data.Rect(id)
	if !ok {
		return
	}
	a, at := *s.pull, p.f.place(s.free)
	from, to := p.f.rect(r), board.Rect{X: at.X, Y: at.Y}
	if a.ToSide = board.Auto; s.back {
		a.ToSide, a.FromSide = s.pull.ToSide, board.Auto
		from, to = to, from
	}
	p.path(p.f.route(a, from, to), a.Ends, p.c.text, p.thin(1.6))
}

// marks — за что браться: у карточки под мышью — точки посреди краёв и уголки, у
// выбранной стрелки — концы; куда попадёт стрелка; прямоугольник выбора.
func (p *boardPainter) marks(s boardScene) {
	ch := float64(p.f.ch)
	dot := func(at board.Vec, r float64, c uint8) {
		p.add(at.Y-r-2, at.Y+r+2, func(k *ink, up float64) {
			k.round(vec{at.X, at.Y - up}, r+1.5, func(x, y int, far float64) {
				k.blend(x, y, 0, min(r+2-far, 1))
				k.blend(x, y, c, min(r+0.5-far, 1))
			})
		})
	}
	sides := []board.Side{board.Left, board.Right, board.Top, board.Bottom}
	if h := s.hover; h.part != partNone {
		if c := s.data.Card(h.id); c != nil {
			r := p.f.rect(c.Rect())
			if r.W >= 8*float64(p.f.cw) && r.H >= 1.2*ch {
				for _, side := range sides {
					if on := h.part == partEdge && h.side == side; on || h.part != partCorner {
						dot(r.At(side), ch*(0.12+0.06*float64(btoi(on))), []uint8{p.c.label, p.c.top}[btoi(on)])
					}
				}
				if h.part == partCorner { // край, который потянется
					at := r.At(h.side)
					p.add(r.Y, r.Y+r.H, func(k *ink, up float64) {
						k.line(vec{at.X, r.Y - up}, vec{at.X, r.Y + r.H - up}, p.c.top, p.thin(4), 0)
					})
				}
			}
		} else if a := s.data.Arrow(h.id); a != nil && !s.sel[a.ID] {
			if path, ok := p.f.arrowPath(s.data, *a); ok {
				p.path(path, a.Ends, p.c.top, p.thin(1.6))
			}
		}
	}
	if t := s.target; t.id != "" {
		if r, ok := s.data.Rect(t.id); ok && t.side != board.Auto {
			dot(p.f.rect(r).At(t.side), ch*0.18, p.c.top)
		}
	}
	for _, a := range s.data.Arrows {
		if s.sel[a.ID] {
			if path, ok := p.f.arrowPath(s.data, a); ok {
				dot(path[0], ch*0.15, p.c.top)
				dot(path[len(path)-1], ch*0.15, p.c.top)
			}
		}
	}
	if s.box != (board.Rect{}) {
		p.box(p.f.rect(s.box), p.c.line, 0.25, p.c.label, 1)
	}
}

// arrow — стрелка; ответ — нарисовать её подпись.
func (p *boardPainter) arrow(s boardScene, a board.Arrow) (label func()) {
	path, ok := p.f.arrowPath(s.data, a)
	if !ok {
		return nil
	}
	c, wide, text := p.c.label, p.thin(1.3), p.c.text
	if s.sel[a.ID] {
		c, wide, text = p.c.top, p.thin(1.8), p.c.top
	}
	p.path(path, a.Ends, c, wide)
	if t := s.typing; t != nil && t.id == a.ID {
		return func() {
			r, px := p.f.labelField(a, path, p.names)
			p.line(r, *t, px)
		}
	}
	if a.Text == "" {
		return nil
	}
	return func() { p.label(a, path, text) }
}

// path — линия с остриями.
func (p *boardPainter) path(path []board.Vec, ends board.Ends, c uint8, wide float64) {
	box := around(path)
	_, y := p.f.scale()
	long := min(max(arrowHead*y, 5), arrowHead*float64(p.f.ch)*1.5)
	if box = box.Grow(long, long); !p.seen(box) {
		return
	}
	line := slices.Clone(path)
	if ends != board.None {
		var tip [2]board.Vec
		line, tip = shorten(line, long)
		p.head(tip[0], tip[1], long, c)
	}
	if ends == board.Both {
		slices.Reverse(line)
		var tip [2]board.Vec
		line, tip = shorten(line, long)
		p.head(tip[0], tip[1], long, c)
	}
	p.add(box.Y, box.Y+box.H, func(k *ink, up float64) {
		for i := 1; i < len(line); i++ {
			a, b := vec{line[i-1].X, line[i-1].Y - up}, vec{line[i].X, line[i].Y - up}
			k.line(a, b, c, wide, 0)
			if i > 1 {
				k.round(a, wide/2, func(x, y int, far float64) { k.over(x, y, c, wide/2+0.5-far) })
			}
		}
	})
}

// shorten — путь без последних long пикселей: там острие; tip — его вершина и основание.
func shorten(path []board.Vec, long float64) ([]board.Vec, [2]board.Vec) {
	tip, left := path[len(path)-1], long*0.9
	for i := len(path) - 1; i > 0; i-- {
		a, b := path[i-1], path[i]
		d := math.Hypot(b.X-a.X, b.Y-a.Y)
		if d >= left {
			q := board.Vec{X: b.X + (a.X-b.X)*left/d, Y: b.Y + (a.Y-b.Y)*left/d}
			return append(path[:i:i], q), [2]board.Vec{tip, q}
		}
		left -= d
	}
	return path[:1], [2]board.Vec{tip, path[0]}
}

// head — остриё с вершиной tip; from — откуда оно смотрит.
func (p *boardPainter) head(tip, from board.Vec, long float64, c uint8) {
	d := math.Hypot(tip.X-from.X, tip.Y-from.Y)
	if d == 0 {
		return
	}
	u := board.Vec{X: (tip.X - from.X) / d, Y: (tip.Y - from.Y) / d}
	back := board.Vec{X: tip.X - u.X*long, Y: tip.Y - u.Y*long}
	half := long * 0.45
	corners := [3]board.Vec{tip, {X: back.X - u.Y*half, Y: back.Y + u.X*half}, {X: back.X + u.Y*half, Y: back.Y - u.X*half}}
	p.add(tip.Y-long-1, tip.Y+long+1, func(k *ink, up float64) {
		k.wedge(corners, up, c)
	})
}

// label — подпись стрелки посередине, на подложке.
func (p *boardPainter) label(a board.Arrow, path []board.Vec, c uint8) {
	r, px := p.f.arrowLabel(a, path, p.names)
	if px == 0 || !p.seen(r) {
		return
	}
	p.add(r.Y, r.Y+r.H, func(k *ink, up float64) { k.panel(r, up, 0, 0, 1, 0, 0) })
	cw := p.names.charW(px)
	p.words(r.X+cw/2, r.Y+(r.H-float64(px))/2, []rune(safeName(a.Text)), r.W-cw, px, c)
}

// arrowLabel — место подписи; px — 0: слишком мелко.
func (f boardFrame) arrowLabel(a board.Arrow, path []board.Vec, names *graphNames) (board.Rect, int) {
	_, y := f.scale()
	px := int(math.Round(y * 0.9))
	if a.Text == "" || float64(px) < boardTiny {
		return board.Rect{}, 0
	}
	cw := names.charW(px)
	m, w := board.Half(path), (textW(safeName(a.Text))+1)*cw
	return board.Rect{X: m.X - w/2, Y: m.Y - float64(px)*0.55, W: w, H: float64(px) * 1.1}, px
}

// ——— Буквы ———

// letter — буква r высотой px.
func (p *boardPainter) letter(r rune, px int) *image.Alpha {
	if r < 0 || r >= 0x500 {
		return p.names.pic(safeName(string(r)), px, false)
	}
	set := p.glyph[px]
	if set == nil {
		set = &[0x500]*image.Alpha{}
		p.glyph[px] = set
	}
	if set[r] == nil {
		set[r] = p.names.pic(safeName(string(r)), px, false)
	}
	return set[r]
}

type spot struct {
	x   int
	pic *image.Alpha
}

// text — знаки runes с угла x0, y0; знак — cw на ch пикселей.
func (p *boardPainter) text(x0, y0 float64, runes []rune, cw, ch float64, c uint8) {
	px := int(math.Round(ch))
	var list []spot
	n := 0
	for _, r := range runes {
		if x := x0 + float64(n)*cw; r != ' ' && r != '\t' && x > -2*cw && x < p.w {
			list = append(list, spot{int(math.Round(x)), p.letter(r, px)})
		}
		n += board.RuneW(r)
	}
	if len(list) == 0 {
		return
	}
	y := int(math.Round(y0))
	p.add(y0-1, y0+ch+1, func(k *ink, up float64) {
		for _, s := range list {
			k.stamp(s.x, y-int(up), s.pic, c)
		}
	})
}

// words — одна строка не шире w; не влезла — с многоточием.
func (p *boardPainter) words(x, y float64, runes []rune, w float64, px int, c uint8) {
	cw := p.names.charW(px)
	if room := int(w/cw + 0.5); runesW(runes) > room {
		n := 0
		for i, r := range runes {
			if n += board.RuneW(r); n > room-1 {
				runes = append(slices.Clone(runes[:i]), '…')
				break
			}
		}
	}
	p.text(x, y, runes, cw, float64(px), c)
}

// under — черта под ссылкой.
func (p *boardPainter) under(x0, x1, y float64, c uint8) {
	wide := p.thin(1)
	p.add(y-wide, y+wide, func(k *ink, up float64) {
		k.box(int(x0), int(math.Round(y))-int(up), int(x1), int(math.Round(y+wide))-int(up), c, 0.8)
	})
}

// box — прямоугольник со скруглёнными углами.
func (p *boardPainter) box(r board.Rect, fill uint8, part float64, edge uint8, wide float64) {
	_, y := p.f.scale()
	round := min(cardRound*y, r.H/3)
	p.add(r.Y-wide, r.Y+r.H+wide, func(k *ink, up float64) { k.panel(r, up, round, fill, part, edge, wide) })
}

// ——— Краски ———

// panel — прямоугольник r со скруглением round: заливка на долю part и линия по краю.
func (k *ink) panel(r board.Rect, up, round float64, fill uint8, part float64, edge uint8, wide float64) {
	cx, cy := r.X+r.W/2, r.Y+r.H/2-up
	hw, hh := r.W/2-round, r.H/2-round
	safe := round + wide + 1 // дальше от края — одна заливка
	x0, x1 := max(int(r.X-1), 0), min(int(r.X+r.W+2), k.w)
	in0, in1 := max(int(math.Ceil(r.X+safe)), x0), min(int(r.X+r.W-safe), x1)
	for y := max(int(r.Y-up-1), 0); y < min(int(r.Y+r.H-up+2), k.h); y++ {
		dy := math.Abs(float64(y)+0.5-cy) - hh
		plain := dy+round < -wide-1 && in0 < in1
		for x := x0; x < x1; x++ {
			if plain && x == in0 {
				k.fill(in0, in1, y, fill, part)
				if x = in1; x >= x1 {
					break
				}
			}
			dx := math.Abs(float64(x)+0.5-cx) - hw
			d := math.Hypot(max(dx, 0), max(dy, 0)) + min(max(dx, dy), 0) - round // расстояние до края, внутри — меньше нуля
			if d >= 0.5 {
				continue
			}
			k.blend(x, y, fill, min(0.5-d, 1)*part)
			if wide > 0 {
				k.blend(x, y, edge, min(min(0.5-d, 1), max(0.5+d+wide, 0)))
			}
		}
	}
}

// fill — строка пикселей.
func (k *ink) fill(x0, x1, y int, c uint8, part float64) {
	row := k.pix[y*k.w+x0 : y*k.w+x1]
	if part >= 1 {
		for i := range row {
			row[i] = c
		}
		return
	}
	n := int(part*256 + 0.5)
	for i, p := range row {
		was := int(k.flat[p])
		row[i] = uint8(was + (int(c)-was)*n>>8)
	}
}

// over — пиксель краской c, если он тусклее: как у линий.
func (k *ink) over(x, y int, c uint8, part float64) {
	if x < 0 || y < 0 || x >= k.w || y >= k.h || part <= 0 {
		return
	}
	p := &k.pix[y*k.w+x]
	*p = max(*p, uint8(float64(c)*min(part, 1)+0.5))
}

// wedge — треугольник.
func (k *ink) wedge(q [3]board.Vec, up float64, c uint8) {
	lo, hi := min(q[0].X, q[1].X, q[2].X), max(q[0].X, q[1].X, q[2].X)
	top, low := min(q[0].Y, q[1].Y, q[2].Y)-up, max(q[0].Y, q[1].Y, q[2].Y)-up
	turn := (q[1].X-q[0].X)*(q[2].Y-q[0].Y) - (q[1].Y-q[0].Y)*(q[2].X-q[0].X)
	for y := max(int(top-1), 0); y < min(int(low+2), k.h); y++ {
		for x := max(int(lo-1), 0); x < min(int(hi+2), k.w); x++ {
			px, py, far := float64(x)+0.5, float64(y)+0.5+up, math.Inf(-1)
			for i := range q {
				a, b := q[i], q[(i+1)%3]
				d := ((px-a.X)*(b.Y-a.Y) - (py-a.Y)*(b.X-a.X)) / max(math.Hypot(b.X-a.X, b.Y-a.Y), 1e-9)
				if turn < 0 {
					d = -d
				}
				far = max(far, d)
			}
			k.over(x, y, c, 0.5-far)
		}
	}
}

// stamp — буква pic краской c: то же, что mask, но целыми числами — букв бывают десятки
// тысяч.
func (k *ink) stamp(x0, y0 int, pic *image.Alpha, c uint8) {
	w, h := pic.Rect.Dx(), pic.Rect.Dy()
	from, to := max(-x0, 0), min(w, k.w-x0)
	if from >= to {
		return
	}
	for y := max(-y0, 0); y < min(h, k.h-y0); y++ {
		row := k.pix[(y0+y)*k.w+x0+from : (y0+y)*k.w+x0+to]
		for i, a := range pic.Pix[y*pic.Stride+from : y*pic.Stride+to] {
			if a == 0 {
				continue
			}
			was := int(k.flat[row[i]])
			row[i] = uint8(was + (int(c)-was)*int(a)/255)
		}
	}
}
