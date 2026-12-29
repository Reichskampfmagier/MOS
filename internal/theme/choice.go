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

// ChoiceIndent — отступ вариантов от края строки, с колонкой курсора.
const ChoiceIndent = 6

// ChoiceLines — варианты строками шириной w: под курсором — › и тихий фон
// от края до края. Строку над списком рисует Origin.
func (s Styles) ChoiceLines(c Choice, w int) []string {
	keys := false
	for _, it := range c.Items {
		keys = keys || it.Key != ""
	}
	fg := func(c color.Color) lipgloss.Style { return lipgloss.NewStyle().Foreground(c) }
	var out []string
	for i, it := range c.Items {
		key, label, lead := fg(s.Gray[1]), fg(s.Gray[2]), strings.Repeat(" ", ChoiceIndent)
		if i == c.Sel {
			key, label = fg(s.Gray[3]), s.Selected
			lead = strings.Repeat(" ", ChoiceIndent-2) + s.Cursor.Render(GlyphCursor) + " "
		}
		if it.Color != nil {
			label = fg(it.Color)
		}
		row := lead
		if keys {
			row += key.Render(it.Key + strings.Repeat(" ", 2-lipgloss.Width(it.Key)))
		}
		if c.Marks {
			state := Inactive
			if i == c.Now {
				state = Active
			}
			row += s.Glyph(state) + " "
		}
		row += label.Render(it.Label)
		if i == c.Sel {
			row = s.RowOn(Inactive, row, w)
		}
		out = append(out, row)
	}
	return out
}
