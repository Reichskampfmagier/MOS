// Package board — доски Lagezentrum (.board): карточки с простым текстом, группы и
// стрелки на бесконечном поле.
//
// Место и размер — в знаках и строках обычного текста: карточка шириной 30 — это 30
// знаков. Высоты у карточки нет: она по тексту (text.go).
//
// Пакет не читает и не пишет диск: он получает JSON доски и возвращает его. Свойства
// файла между --- — забота программы, как и сама запись.
package board

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
)

// Version — версия вида файла. Файл новее программа не открывает.
const Version = 1

// Ширина карточки вместе с полями.
const (
	CardMin = 10
	CardMax = 80
	CardNew = 30
)

// Группа не бывает меньше.
const (
	GroupMinW = 8
	GroupMinH = 3
)

// Align — как стоит текст карточки; "" — у левого края.
type Align string

const (
	TextLeft   Align = "left"
	TextCenter Align = "center"
)

// Side — край карточки или группы; "" — выбирается сам.
type Side string

const (
	Auto   Side = ""
	Left   Side = "left"
	Right  Side = "right"
	Top    Side = "top"
	Bottom Side = "bottom"
)

// Shape — форма стрелки; "" — кривая.
type Shape string

const (
	Curve    Shape = "curve"
	Straight Shape = "straight"
	Elbow    Shape = "elbow"
)

// Ends — у каких концов стрелки острие; "" — у одного.
type Ends string

const (
	One  Ends = "one"
	Both Ends = "both"
	None Ends = "none"
)

// Extra — поля, которых программа не знает: сохраняются как есть.
type Extra map[string]json.RawMessage

type Card struct {
	ID    string
	X, Y  float64
	W     float64
	Text  string
	Align Align

	Extra Extra
}

type Group struct {
	ID         string
	X, Y, W, H float64
	Name       string

	Extra Extra
}

// Arrow — стрелка от From к To: это карточки или группы.
type Arrow struct {
	ID               string
	From, To         string
	FromSide, ToSide Side
	Shape            Shape
	Ends             Ends
	Text             string

	Extra Extra
}

// Board — доска. Порядок карточек — кто поверх кого: последняя — выше всех.
type Board struct {
	Cards  []Card
	Groups []Group
	Arrows []Arrow

	Extra Extra
}

// Clone — копия, которую можно менять.
func (b *Board) Clone() *Board {
	return &Board{slices.Clone(b.Cards), slices.Clone(b.Groups), slices.Clone(b.Arrows), maps.Clone(b.Extra)}
}

// ——— Файл ———

// field — поле строки: имя, куда читать и пусто ли (пустое не пишется).
type field struct {
	name  string
	at    any
	empty bool
}

func (c *Card) fields() []field {
	return []field{{"id", &c.ID, false}, {"x", &c.X, false}, {"y", &c.Y, false}, {"w", &c.W, false}, {"text", &c.Text, false}, {"align", &c.Align, c.Align == ""}}
}

func (g *Group) fields() []field {
	return []field{{"id", &g.ID, false}, {"x", &g.X, false}, {"y", &g.Y, false}, {"w", &g.W, false}, {"h", &g.H, false}, {"name", &g.Name, g.Name == ""}}
}

func (a *Arrow) fields() []field {
	return []field{{"id", &a.ID, false}, {"from", &a.From, false}, {"to", &a.To, false}, {"fromSide", &a.FromSide, a.FromSide == ""}, {"toSide", &a.ToSide, a.ToSide == ""},
		{"shape", &a.Shape, a.Shape == ""}, {"ends", &a.Ends, a.Ends == ""}, {"text", &a.Text, a.Text == ""}}
}

// read — разложить строку data по полям; незнакомые — ответом.
func read(data []byte, fields []field) (Extra, error) {
	var all Extra
	if err := json.Unmarshal(data, &all); err != nil {
		return nil, err
	}
	for _, f := range fields {
		if raw, ok := all[f.name]; ok {
			if err := json.Unmarshal(raw, f.at); err != nil {
				return nil, fmt.Errorf("%s: %w", f.name, err)
			}
			delete(all, f.name)
		}
	}
	if len(all) == 0 {
		return nil, nil
	}
	return all, nil
}

// write — строка из полей и незнакомых полей extra.
func write(fields []field, extra Extra) (string, error) {
	var parts []string
	put := func(name string, v any) error {
		s, err := encode(v)
		if err != nil {
			return err
		}
		n, _ := encode(name)
		parts = append(parts, n+":"+s)
		return nil
	}
	for _, f := range fields {
		if x, ok := f.at.(*float64); ok {
			parts = append(parts, `"`+f.name+`":`+number(*x))
		} else if !f.empty {
			if err := put(f.name, f.at); err != nil {
				return "", err
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(extra)) {
		if err := put(name, extra[name]); err != nil {
			return "", err
		}
	}
	return "{" + strings.Join(parts, ",") + "}", nil
}

func encode(v any) (string, error) {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	err := e.Encode(v)
	return strings.TrimSuffix(b.String(), "\n"), err
}

// number — число не длиннее двух знаков после точки.
func number(x float64) string {
	return strconv.FormatFloat(round(x)+0, 'f', -1, 64) // +0 — без «-0»
}

func round(x float64) float64 { return math.Round(x*100) / 100 }

// Parse — разобрать JSON доски; пусто — пустая доска.
func Parse(text string) (*Board, error) {
	b := &Board{}
	if strings.TrimSpace(text) == "" {
		return b, nil
	}
	var version int
	var cards, groups, arrows []json.RawMessage
	d := json.NewDecoder(strings.NewReader(text))
	var all json.RawMessage
	if err := d.Decode(&all); err != nil {
		return nil, fmt.Errorf("not a board: %w", err)
	}
	if _, err := d.Token(); err != io.EOF {
		return nil, errors.New("not a board: text after the end")
	}
	var err error
	if b.Extra, err = read(all, []field{{"version", &version, false}, {"cards", &cards, false}, {"groups", &groups, false}, {"arrows", &arrows, false}}); err != nil {
		return nil, fmt.Errorf("not a board: %w", err)
	}
	if version != Version {
		return nil, fmt.Errorf("board version %d, supported %d", version, Version)
	}
	for _, raw := range cards {
		c := Card{W: CardNew}
		if c.Extra, err = read(raw, c.fields()); err != nil {
			return nil, fmt.Errorf("card %q: %w", c.ID, err)
		}
		c.W = min(max(c.W, CardMin), CardMax)
		b.Cards = append(b.Cards, c)
	}
	for _, raw := range groups {
		var g Group
		if g.Extra, err = read(raw, g.fields()); err != nil {
			return nil, fmt.Errorf("group %q: %w", g.ID, err)
		}
		g.W, g.H = max(g.W, GroupMinW), max(g.H, GroupMinH)
		b.Groups = append(b.Groups, g)
	}
	for _, raw := range arrows {
		var a Arrow
		if a.Extra, err = read(raw, a.fields()); err != nil {
			return nil, fmt.Errorf("arrow %q: %w", a.ID, err)
		}
		b.Arrows = append(b.Arrows, a)
	}
	return b, b.check()
}

// check — номера не пустые и не повторяются.
func (b *Board) check() error {
	seen := map[string]bool{}
	for id := range b.ids() {
		if id == "" || seen[id] {
			return fmt.Errorf("not a board: id %q is empty or used twice", id)
		}
		seen[id] = true
	}
	return nil
}

func (b *Board) ids() func(yield func(string) bool) {
	return func(yield func(string) bool) {
		for i := range b.Cards {
			if !yield(b.Cards[i].ID) {
				return
			}
		}
		for i := range b.Groups {
			if !yield(b.Groups[i].ID) {
				return
			}
		}
		for i := range b.Arrows {
			if !yield(b.Arrows[i].ID) {
				return
			}
		}
	}
}

// Format — JSON доски: каждая карточка, группа и стрелка — своей строкой.
func (b *Board) Format() (string, error) {
	if err := b.check(); err != nil {
		return "", err
	}
	var out strings.Builder
	fmt.Fprintf(&out, "{\n\"version\": %d,\n", Version)
	var err error
	list := func(name, end string, n int, line func(i int) (string, error)) {
		out.WriteString(`"` + name + `": [`)
		for i := range n {
			s, e := line(i)
			err = errors.Join(err, e)
			out.WriteString("\n  " + s)
			if i < n-1 {
				out.WriteString(",")
			}
		}
		if n > 0 {
			out.WriteString("\n")
		}
		out.WriteString("]" + end)
	}
	list("cards", ",\n", len(b.Cards), func(i int) (string, error) { return write(b.Cards[i].fields(), b.Cards[i].Extra) })
	list("groups", ",\n", len(b.Groups), func(i int) (string, error) { return write(b.Groups[i].fields(), b.Groups[i].Extra) })
	list("arrows", "", len(b.Arrows), func(i int) (string, error) { return write(b.Arrows[i].fields(), b.Arrows[i].Extra) })
	for _, name := range slices.Sorted(maps.Keys(b.Extra)) {
		n, e1 := encode(name)
		s, e2 := encode(b.Extra[name])
		err = errors.Join(err, e1, e2)
		out.WriteString(",\n" + n + ": " + s)
	}
	out.WriteString("\n}\n")
	return out.String(), err
}
