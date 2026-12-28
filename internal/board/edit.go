package board

import (
	"cmp"
	"math"
	"slices"
	"strconv"
	"strings"
)

// Правки доски. Каждая меняет саму доску: копию делает тот, кто правит (Clone). Чего на
// доске уже нет, то правка пропускает: файл мог измениться снаружи.

// NextID — номер, которого на доске ещё нет.
func (b *Board) NextID() string {
	most := 0
	for id := range b.ids() {
		if n, err := strconv.Atoi(id); err == nil {
			most = max(most, n)
		}
	}
	return strconv.Itoa(most + 1)
}

// Has — на доске есть вещь с номером id.
func (b *Board) Has(id string) bool {
	for x := range b.ids() {
		if x == id {
			return true
		}
	}
	return false
}

// free — id, а занят — новый.
func (b *Board) free(id string) string {
	if id == "" || b.Has(id) {
		return b.NextID()
	}
	return id
}

// Card, Group, Arrow — вещь с номером id; nil — её нет.
func (b *Board) Card(id string) *Card {
	for i := range b.Cards {
		if b.Cards[i].ID == id {
			return &b.Cards[i]
		}
	}
	return nil
}

func (b *Board) Group(id string) *Group {
	for i := range b.Groups {
		if b.Groups[i].ID == id {
			return &b.Groups[i]
		}
	}
	return nil
}

func (b *Board) Arrow(id string) *Arrow {
	for i := range b.Arrows {
		if b.Arrows[i].ID == id {
			return &b.Arrows[i]
		}
	}
	return nil
}

// Rect — место карточки или группы id.
func (b *Board) Rect(id string) (Rect, bool) {
	if c := b.Card(id); c != nil {
		return c.Rect(), true
	}
	if g := b.Group(id); g != nil {
		return g.Rect(), true
	}
	return Rect{}, false
}

func (c Card) Rect() Rect  { return Rect{c.X, c.Y, c.W, c.Height()} }
func (g Group) Rect() Rect { return Rect{g.X, g.Y, g.W, g.H} }

// Whole — прямоугольник вокруг всего; ok — доска не пустая.
func (b *Board) Whole() (r Rect, ok bool) {
	for i := range b.Cards {
		r, ok = r.Join(b.Cards[i].Rect()), true
	}
	for i := range b.Groups {
		r, ok = r.Join(b.Groups[i].Rect()), true
	}
	return r, ok
}

// AddCard, AddGroup, AddArrow — добавить; номер занят — он будет другой. Ответ — номер.
func (b *Board) AddCard(c Card) string {
	c.ID = b.free(c.ID)
	b.Cards = append(b.Cards, c)
	return c.ID
}

func (b *Board) AddGroup(g Group) string {
	g.ID = b.free(g.ID)
	b.Groups = append(b.Groups, g)
	return g.ID
}

func (b *Board) AddArrow(a Arrow) string {
	a.ID = b.free(a.ID)
	b.Arrows = append(b.Arrows, a)
	return a.ID
}

// Remove — убрать вещи ids; со своими карточками и группами уходят их стрелки.
func (b *Board) Remove(ids []string) {
	gone := set(ids)
	for i := range b.Arrows {
		if a := b.Arrows[i]; gone[a.From] || gone[a.To] {
			gone[a.ID] = true
		}
	}
	b.Cards = slices.DeleteFunc(b.Cards, func(c Card) bool { return gone[c.ID] })
	b.Groups = slices.DeleteFunc(b.Groups, func(g Group) bool { return gone[g.ID] })
	b.Arrows = slices.DeleteFunc(b.Arrows, func(a Arrow) bool { return gone[a.ID] })
}

func set(ids []string) map[string]bool {
	out := map[string]bool{}
	for _, id := range ids {
		out[id] = true
	}
	return out
}

// Move — сдвинуть карточки и группы ids.
func (b *Board) Move(ids []string, dx, dy float64) {
	in := set(ids)
	for i := range b.Cards {
		if c := &b.Cards[i]; in[c.ID] {
			c.X, c.Y = round(c.X+dx), round(c.Y+dy)
		}
	}
	for i := range b.Groups {
		if g := &b.Groups[i]; in[g.ID] {
			g.X, g.Y = round(g.X+dx), round(g.Y+dy)
		}
	}
}

// Raise — карточки ids — поверх остальных, между собой — как были.
func (b *Board) Raise(ids []string) {
	in := set(ids)
	slices.SortStableFunc(b.Cards, func(x, y Card) int { return b2i(in[x.ID]) - b2i(in[y.ID]) })
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// With — ids и всё, что лежит в их группах целиком.
func (b *Board) With(ids []string) []string {
	out := slices.Clone(ids)
	in := set(ids)
	for _, id := range ids {
		g := b.Group(id)
		if g == nil {
			continue
		}
		r := g.Rect()
		for i := range b.Cards {
			if c := b.Cards[i]; !in[c.ID] && r.Holds(c.Rect()) {
				in[c.ID], out = true, append(out, c.ID)
			}
		}
		for i := range b.Groups {
			if o := b.Groups[i]; !in[o.ID] && r.Holds(o.Rect()) {
				in[o.ID], out = true, append(out, o.ID)
			}
		}
	}
	return out
}

// Edge — как выровнять (Align).
type Edge int

const (
	AlignLeft Edge = iota
	AlignCenter
	AlignRight
	AlignTop
	AlignMiddle
	AlignBottom
	SpreadX // равные промежутки
	SpreadY
)

// Align — выровнять карточки и группы ids между собой; группа — вместе с тем, что в ней.
func (b *Board) Align(ids []string, how Edge) {
	type item struct {
		id string
		r  Rect
	}
	var list []item
	inner := map[string]bool{} // лежит в другой выбранной группе: двигается с ней
	for _, id := range ids {
		for _, x := range b.With([]string{id})[1:] {
			inner[x] = true
		}
	}
	var all Rect
	for _, id := range ids {
		if r, ok := b.Rect(id); ok && !inner[id] {
			list = append(list, item{id, r})
			all = all.Join(r)
		}
	}
	if len(list) < 2 {
		return
	}
	m := all.Mid()
	moves := make([]Vec, len(list))
	switch how {
	case SpreadX, SpreadY:
		at := func(r Rect) (float64, float64) { return r.X, r.W }
		if how == SpreadY {
			at = func(r Rect) (float64, float64) { return r.Y, r.H }
		}
		slices.SortStableFunc(list, func(x, y item) int {
			a, aw := at(x.r)
			c, cw := at(y.r)
			return cmp.Compare(a+aw/2, c+cw/2)
		})
		from, _ := at(list[0].r)
		end, room := math.Inf(-1), 0.0
		for _, x := range list {
			p, w := at(x.r)
			from, end, room = min(from, p), max(end, p+w), room-w
		}
		gap := (end - from + room) / float64(len(list)-1)
		next := from
		for i, x := range list {
			p, w := at(x.r)
			if moves[i] = (Vec{next - p, 0}); how == SpreadY {
				moves[i] = Vec{0, next - p}
			}
			next += w + gap
		}
	default:
		for i, x := range list {
			switch how {
			case AlignLeft:
				moves[i].X = all.X - x.r.X
			case AlignCenter:
				moves[i].X = m.X - x.r.Mid().X
			case AlignRight:
				moves[i].X = all.X + all.W - x.r.X - x.r.W
			case AlignTop:
				moves[i].Y = all.Y - x.r.Y
			case AlignMiddle:
				moves[i].Y = m.Y - x.r.Mid().Y
			case AlignBottom:
				moves[i].Y = all.Y + all.H - x.r.Y - x.r.H
			}
		}
	}
	with := make([][]string, len(list)) // до того, как что-то сдвинулось
	for i, x := range list {
		with[i] = b.With([]string{x.id})
	}
	done := map[string]bool{} // лежит в двух группах сразу — двигается с первой
	for i := range list {
		b.Move(slices.DeleteFunc(with[i], func(id string) bool { return done[id] }), moves[i].X, moves[i].Y)
		for _, id := range with[i] {
			done[id] = true
		}
	}
}

// Pick — часть доски: вещи ids, всё из их групп и стрелки между ними.
func (b *Board) Pick(ids []string) *Board {
	in := set(b.With(ids))
	out := &Board{}
	for _, c := range b.Cards {
		if in[c.ID] {
			out.Cards = append(out.Cards, c)
		}
	}
	for _, g := range b.Groups {
		if in[g.ID] {
			out.Groups = append(out.Groups, g)
		}
	}
	for _, a := range b.Arrows {
		if in[a.From] && in[a.To] {
			out.Arrows = append(out.Arrows, a)
		}
	}
	return out
}

// Text — тексты карточек сверху вниз, абзацами.
func (b *Board) Text() string {
	cards := slices.Clone(b.Cards)
	slices.SortStableFunc(cards, func(x, y Card) int { return cmp.Or(cmp.Compare(x.Y, y.Y), cmp.Compare(x.X, y.X)) })
	var out []string
	for _, c := range cards {
		if s := strings.Trim(c.Text, "\n"); strings.TrimSpace(s) != "" {
			out = append(out, s)
		}
	}
	return strings.Join(out, "\n\n")
}

// Renumber — часть p с номерами, которых на доске b нет.
func (b *Board) Renumber(p *Board) *Board {
	p = p.Clone()
	n, _ := strconv.Atoi(b.NextID())
	to := map[string]string{}
	next := func(id string) string {
		to[id] = strconv.Itoa(n)
		n++
		return to[id]
	}
	for i := range p.Cards {
		p.Cards[i].ID = next(p.Cards[i].ID)
	}
	for i := range p.Groups {
		p.Groups[i].ID = next(p.Groups[i].ID)
	}
	for i := range p.Arrows {
		a := &p.Arrows[i]
		a.ID, a.From, a.To = next(a.ID), to[a.From], to[a.To]
	}
	return p
}

// Put — положить часть p, сдвинув её на dx, dy; номера в ней уже свои (Renumber). Ответ —
// номера карточек и групп.
func (b *Board) Put(p *Board, dx, dy float64) []string {
	to := map[string]string{}
	var ids []string
	for _, g := range p.Groups {
		g.X, g.Y = round(g.X+dx), round(g.Y+dy)
		id := g.ID
		to[id] = b.AddGroup(g)
		ids = append(ids, to[id])
	}
	for _, c := range p.Cards {
		c.X, c.Y = round(c.X+dx), round(c.Y+dy)
		id := c.ID
		to[id] = b.AddCard(c)
		ids = append(ids, to[id])
	}
	for _, a := range p.Arrows {
		a.From, a.To = to[a.From], to[a.To]
		b.AddArrow(a)
	}
	return ids
}

// Relink — тексты карточек — такие, какими их вернёт change. true —
// что-то изменилось.
func (b *Board) Relink(change func(string) string) bool {
	changed := false
	each := func(s *string) {
		if to := change(*s); to != *s {
			*s, changed = to, true
		}
	}
	for i := range b.Cards {
		each(&b.Cards[i].Text)
	}
	return changed
}
