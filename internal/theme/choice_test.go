package theme

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestChoice(t *testing.T) {
	items := []ChoiceItem{{Key: "o", Label: "off"}, {Label: "14 days"}, {Label: "30 days"}}
	for _, c := range []struct {
		keys   string
		picked int
		done   bool
	}{
		{"enter", 1, true}, {"down enter", 2, true}, {"down down enter", 0, true}, {"up up enter", 2, true},
		{"o", 0, true}, {"esc", -1, true}, {"backspace", -1, true}, {"z", -1, false}, {"left", -1, false},
	} {
		ch := Choice{Items: items, Sel: 1}
		picked, done := -1, false
		for _, k := range strings.Fields(c.keys) {
			picked, done = ch.Press(k)
		}
		if picked != c.picked || done != c.done {
			t.Errorf("%s: %d %v", c.keys, picked, done)
		}
	}
	list := func(c Choice) string {
		var got []string
		for _, l := range New().ChoiceLines(c, 20) {
			got = append(got, ansi.Strip(l))
		}
		return strings.Join(got, "|")
	}
	if g := list(Choice{Items: items, Now: 2}); g != "    › o "+GlyphInactive+" off       |        "+GlyphInactive+" 14 days|        "+GlyphActive+" 30 days" {
		t.Errorf("%q", g)
	}
	if g := list(Choice{Items: items[1:], Now: -1}); g != "    › "+GlyphInactive+" 14 days     |      "+GlyphInactive+" 30 days" {
		t.Errorf("%q", g)
	}
}
