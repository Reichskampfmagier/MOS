package theme

import (
	"image/color"
	"strings"

	"charm.land/lipgloss/v2"
)

// Choice — выбор из нескольких вариантов, стандарт MOS, как в настройках
// herald: в строке видно только текущее значение, Enter или F раскрывает
// под ней список, ↑↓ двигают, Enter выбирает, буква варианта выбирает
// сразу, Esc закрывает без изменений.
type Choice struct {
	Items []ChoiceItem
	Sel   int

	Marks bool // глиф у каждого варианта: ● зелёный — стоит сейчас (Now), ○ — нет
	Now   int  // -1 — никакой
}

// ChoiceItem — вариант; Key — его буква: либо у всех вариантов, либо ни у
// кого — одинокая «o» у off читается как глиф ○; Color — свой цвет
// подписи (вариант сам — цвет), nil — обычный.
type ChoiceItem struct {
	Key, Label string
	Color      color.Color
}

// ChoiceHints — подсказки, пока список открыт.
var ChoiceHints = []KeyHint{{Key: "↑↓", Do: "move"}, {Key: "enter", Do: "choose"}, {Key: "esc", Do: "cancel"}}

// Press — клавиша k (Key) в открытом списке. done — список закрыть; picked
// — номер выбранного, -1 — ничего не менять.
func (c *Choice) Press(k string) (picked int, done bool) {
	n := len(c.Items)
	switch k {
	case "esc", "backspace":
		return -1, true
	case "enter":
		return c.Sel, true
	case "up":
		c.Sel = (c.Sel + n - 1) % n
		return -1, false
	case "down":
		c.Sel = (c.Sel + 1) % n
		return -1, false
	}
	for i, it := range c.Items {
		if it.Key != "" && it.Key == k {
			return i, true
		}
	}
	return -1, false
}

// ChoiceLines — раскрытый список, по строке на вариант: выбранный —
// инверсией.
func (s Styles) ChoiceLines(c Choice) []string {
	wide := 0
	keys := false
	for _, it := range c.Items {
		wide = max(wide, lipgloss.Width(it.Label))
		keys = keys || it.Key != ""
	}
	var out []string
	for i, it := range c.Items {
		key, label := lipgloss.NewStyle().Foreground(s.Gray[1]), lipgloss.NewStyle().Foreground(s.Gray[2])
		if it.Color != nil {
			label = lipgloss.NewStyle().Foreground(it.Color)
		}
		if i == c.Sel {
			key = lipgloss.NewStyle().Foreground(s.Bg).Background(s.Gray[3])
			label = key
		}
		k := " "
		if keys {
			k += it.Key + strings.Repeat(" ", 2-lipgloss.Width(it.Key))
		}
		if c.Marks {
			state := Inactive
			if i == c.Now {
				state = Active
			}
			k = key.Render(k) + key.Foreground(s.Color(state)).Render(Glyph(state)) + key.Render(" ")
		} else {
			k = key.Render(k)
		}
		out = append(out, k+label.Render(it.Label+strings.Repeat(" ", wide-lipgloss.Width(it.Label)+1)))
	}
	return out
}
