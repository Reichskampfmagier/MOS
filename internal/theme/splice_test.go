package theme

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestSplice(t *testing.T) {
	const red, blue, off = "\x1b[31m", "\x1b[34m", "\x1b[m"
	for _, c := range []struct {
		s    string
		list []Patch
		want string
	}{
		{"abcdef", []Patch{{X: 2, W: 2, Text: "XY"}}, "abXYef"},
		{red + "abcd" + off, []Patch{{X: 1, W: 1, Text: "X"}}, red + "a" + off + "X" + red + "cd" + off},
		{red + "ab" + off + blue + "cd" + off, []Patch{{X: 1, W: 2, Text: "XY"}}, red + "a" + off + "XY" + blue + "d" + off},
		{"──a─", []Patch{{X: 1, W: 1, Text: "┬", Over: "─"}, {X: 2, W: 1, Text: "┬", Over: "─"}, {X: 3, W: 1, Text: "┬", Over: "─"}}, "─┬a┬"},
		{"a世界b", []Patch{{X: 2, W: 2, Text: "XY"}}, "a XY b"},
		{"abc", []Patch{{X: 1, W: 9, Text: "XY"}}, "aXY"},
		{"abc", []Patch{{X: 5, W: 1, Text: "X"}}, "abc"},
	} {
		if got := Splice(c.s, c.list...); got != c.want {
			t.Errorf("%q: %q, а не %q", c.s, got, c.want)
		}
	}
}

// Замен сколько угодно — строка растёт на них же, а не вдвое с каждой.
func TestSpliceStaysSmall(t *testing.T) {
	s := "\x1b[31m" + strings.Repeat("─", 1000) + "\x1b[m"
	var list []Patch
	for x := range 500 {
		list = append(list, Patch{X: 2 * x, W: 1, Text: "┬", Over: "─"})
	}
	if got := Splice(s, list...); len(got) > 20_000 || ansi.StringWidth(got) != 1000 {
		t.Error(len(got), ansi.StringWidth(got))
	}
}
