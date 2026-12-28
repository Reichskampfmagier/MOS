package board

import (
	"slices"
	"strings"
	"testing"
)

const sample = `{
"version": 1,
"cards": [
  {"id":"1","x":0,"y":0,"w":30,"text":"Осенью держится у бровок, см. [[Снасти]]"},
  {"id":"2","x":40,"y":0.5,"w":30,"text":"Где <ямы>?","align":"center","color":"red","tone":"bright"}
],
"groups": [
  {"id":"3","x":-2,"y":-2,"w":80,"h":12,"name":"Щука"}
],
"arrows": [
  {"id":"4","from":"1","to":"2","fromSide":"right","shape":"curve","ends":"one","text":"поэтому"}
],
"theme": {"a": [1,2]}
}
`

// Прочитали и записали — тот же файл, и незнакомые поля на месте.
func TestRoundTrip(t *testing.T) {
	b, err := Parse(sample)
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Cards) != 2 || b.Cards[1].Y != 0.5 || b.Cards[1].Extra["tone"] == nil || b.Groups[0].Name != "Щука" || b.Arrows[0].FromSide != Right || b.Arrows[0].ToSide != Auto {
		t.Fatalf("%+v", b)
	}
	got, err := b.Format()
	if err != nil || got != strings.Replace(sample, `{"a": [1,2]}`, `{"a":[1,2]}`, 1) {
		t.Errorf("%v\n%s", err, got)
	}
}

func TestParse(t *testing.T) {
	for _, s := range []string{"", " \n"} {
		b, err := Parse(s)
		if err != nil || len(b.Cards) != 0 {
			t.Errorf("пустой файл: %v %+v", err, b)
		}
	}
	for s, want := range map[string]string{
		"текст":                             "not a board",
		`{"cards":[]}`:                      "board version 0",
		`{"version":2}`:                     "board version 2",
		`{"version":1} хвост`:               "after the end",
		`{"version":1,"cards":[{"id":""}]}`: "empty or used twice",
		`{"version":1,"cards":[{"id":"1"},{"id":"1"}]}`: "used twice",
		`{"version":1,"cards":[{"id":"1","x":"а"}]}`:    `card "1"`,
	} {
		if _, err := Parse(s); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, нужно %q", s, err, want)
		}
	}
	b, err := Parse(`{"version":1,"cards":[{"id":"1","w":500},{"id":"2","w":1},{"id":"3"}]}`)
	if err != nil || b.Cards[0].W != CardMax || b.Cards[1].W != CardMin || b.Cards[2].W != CardNew {
		t.Errorf("ширина: %v %+v", err, b)
	}
}

func lines(s string, w int) string {
	text := []rune(s)
	var out []string
	for _, l := range Wrap(text, w) {
		out = append(out, string(text[l.From:l.To]))
	}
	return strings.Join(out, "|")
}

func TestWrap(t *testing.T) {
	for _, c := range []struct {
		s    string
		w    int
		want string
	}{
		{"", 5, ""},
		{"раз два три", 7, "раз два |три"},
		{"раз два три", 8, "раз два |три"},
		{"длинноеслово да", 6, "длинно|еслово |да"},
		{"раз\n\nдва\n", 9, "раз||два|"},
		{"漢字漢字", 5, "漢字|漢字"},
	} {
		if got := lines(c.s, c.w); got != c.want {
			t.Errorf("%q в %d: %q, нужно %q", c.s, c.w, got, c.want)
		}
	}
	if h := (Card{W: 12, Text: "раз два три четыре"}).Height(); h != 3 {
		t.Error("высота", h)
	}
}

func three() *Board {
	return &Board{
		Cards:  []Card{{ID: "1", X: 0, Y: 0, W: 10, Text: "а"}, {ID: "2", X: 14, Y: 4, W: 10, Text: "б"}, {ID: "3", X: 50, Y: 1, W: 20, Text: "в"}},
		Groups: []Group{{ID: "4", X: -2, Y: -2, W: 40, H: 12}, {ID: "5", X: 12, Y: 3, W: 14, H: 5}},
		Arrows: []Arrow{{ID: "6", From: "1", To: "2"}, {ID: "7", From: "3", To: "4"}},
	}
}

func ids(b *Board) string {
	var out []string
	for id := range b.ids() {
		out = append(out, id)
	}
	return strings.Join(out, " ")
}

// Удалили — стрелки ушли с карточкой, карточки без группы остались.
func TestRemove(t *testing.T) {
	b := three()
	b.Remove([]string{"1"})
	if got := ids(b); got != "2 3 4 5 7" {
		t.Error(got)
	}
	b.Remove([]string{"4"})
	if got := ids(b); got != "2 3 5" {
		t.Error(got)
	}
}

func TestGroupHolds(t *testing.T) {
	b := three()
	if got := b.With([]string{"4"}); !slices.Equal(got, []string{"4", "1", "2", "5"}) {
		t.Error(got)
	}
	b.Move(b.With([]string{"5"}), 1, 0.5)
	if b.Card("2").X != 15 || b.Card("2").Y != 4.5 || b.Card("1").X != 0 || b.Group("5").X != 13 {
		t.Errorf("%+v", b)
	}
	b.Raise([]string{"1"})
	if got := ids(b); got != "2 3 1 4 5 6 7" {
		t.Error(got)
	}
}

func TestAlign(t *testing.T) {
	at := func(how Edge) string {
		b := three()
		b.Align([]string{"1", "2", "3"}, how)
		var out []string
		for _, c := range b.Cards {
			out = append(out, number(c.X)+","+number(c.Y))
		}
		return strings.Join(out, " ")
	}
	for how, want := range map[Edge]string{
		AlignLeft: "0,0 0,4 0,1", AlignRight: "60,0 60,4 50,1", AlignCenter: "30,0 30,4 25,1",
		AlignTop: "0,0 14,0 50,0", AlignBottom: "0,4 14,4 50,4", AlignMiddle: "0,2 14,2 50,2",
		SpreadX: "0,0 25,4 50,1", SpreadY: "0,0 14,4 50,2",
	} {
		if got := at(how); got != want {
			t.Errorf("%d: %s, нужно %s", how, got, want)
		}
	}
	b := three() // группа двигается со своими карточками
	b.Align([]string{"5", "3"}, AlignTop)
	if b.Group("5").Y != 1 || b.Card("2").Y != 2 {
		t.Errorf("%+v", b)
	}
}

// Скопировали карточки с группой — вставились со стрелками между ними, под новыми номерами.
func TestPick(t *testing.T) {
	b := three()
	p := b.Pick([]string{"4"})
	if got := ids(p); got != "1 2 4 5 6" {
		t.Fatal(got)
	}
	if got := p.Text(); got != "а\n\nб" {
		t.Errorf("%q", got)
	}
	now := b.Put(b.Renumber(p), 100, 0)
	if len(now) != 4 || len(b.Cards) != 5 || b.check() != nil {
		t.Fatal(now, ids(b))
	}
	a := b.Arrows[len(b.Arrows)-1]
	if b.Card(a.From) == nil || b.Card(a.From).X != 100 || b.Card(a.To).Text != "б" {
		t.Errorf("%+v", a)
	}
}

func TestRoute(t *testing.T) {
	a, b := Rect{0, 0, 10, 4}, Rect{30, 10, 10, 4}
	if f, to := (Arrow{}).Sides(a, b); f != Right || to != Left && to != Top {
		t.Error(f, to)
	}
	wide := Rect{0, 0, 34, 6}
	for _, c := range []struct {
		to   Rect
		f, t Side
	}{{Rect{50, -4, 28, 3}, Right, Left}, {Rect{-60, 5, 28, 3}, Left, Right}, {Rect{10, 9, 28, 3}, Bottom, Top}, {Rect{36, -20, 28, 3}, Top, Bottom}} {
		if f, to := (Arrow{}).Sides(wide, c.to); f != c.f || to != c.t {
			t.Errorf("к %+v: %s → %s", c.to, f, to)
		}
	}
	if f, to := (Arrow{FromSide: Bottom, ToSide: Bottom}).Sides(a, b); f != Bottom || to != Bottom {
		t.Error(f, to)
	}
	for _, from := range []Side{Left, Right, Top, Bottom} {
		for _, to := range []Side{Left, Right, Top, Bottom} {
			p, q := a.At(from), b.At(to)
			for _, shape := range []Shape{Curve, Straight, Elbow} {
				path := Route(shape, p, from, q, to, 2)
				if path[0] != p || path[len(path)-1] != q {
					t.Fatal(shape, from, to, path)
				}
				if shape != Elbow {
					continue
				}
				for i := 1; i < len(path); i++ {
					if d := (Vec{path[i].X - path[i-1].X, path[i].Y - path[i-1].Y}); d.X != 0 && d.Y != 0 {
						t.Errorf("%s-%s: наискосок %v", from, to, path)
					}
				}
				o := from.Out()
				if d := (Vec{path[1].X - p.X, path[1].Y - p.Y}); d.X*o.X+d.Y*o.Y <= 0 {
					t.Errorf("%s-%s: выходит не наружу %v", from, to, path)
				}
				o = to.Out()
				if d := (Vec{path[len(path)-2].X - q.X, path[len(path)-2].Y - q.Y}); d.X*o.X+d.Y*o.Y <= 0 {
					t.Errorf("%s-%s: входит не снаружи %v", from, to, path)
				}
			}
		}
	}
	if m := Half([]Vec{{0, 0}, {10, 0}, {10, 10}}); m != (Vec{10, 0}) {
		t.Error(m)
	}
	if d := Far([]Vec{{0, 0}, {10, 0}}, Vec{5, 3}); d != 3 {
		t.Error(d)
	}
}

// Карточка лежит сразу в двух группах — двигается один раз.
func TestAlignShared(t *testing.T) {
	b := &Board{
		Cards:  []Card{{ID: "1", X: 12, Y: 2, W: 10, Text: "а"}},
		Groups: []Group{{ID: "2", X: 0, Y: 0, W: 30, H: 10}, {ID: "3", X: 10, Y: 0, W: 30, H: 10}},
	}
	b.Align([]string{"2", "3"}, AlignCenter)
	if b.Groups[0].X != 5 || b.Groups[1].X != 5 || b.Cards[0].X != 17 {
		t.Fatalf("%+v %+v", b.Groups, b.Cards)
	}
}
