package logo

import (
	"testing"

	"github.com/charmbracelet/x/ansi"

	"mos/internal/theme"
)

// Логотип знаками — под размер экрана: клетками или словом.
func TestLogoChars(t *testing.T) {
	st := theme.New()
	for _, c := range []struct{ w, h, rows int }{{200, 60, Rows}, {20, 60, 1}, {200, 3, 1}} {
		l := Chars(st, c.w, c.h)
		if len(l) != c.rows {
			t.Errorf("%dx%d: %d rows, want %d", c.w, c.h, len(l), c.rows)
		}
		for _, r := range l {
			if w := ansi.StringWidth(r); w > c.w {
				t.Errorf("%dx%d: row %d wide", c.w, c.h, w)
			}
		}
	}
}

// Логотип картинкой: влезает в отведённое место; высоко — серафим со
// словом и глазом, низко — только слово, совсем низко — без картинки.
func TestLogoImage(t *testing.T) {
	st := theme.New()
	for _, c := range []struct {
		w, h int
		want string
	}{{196, 40, "full"}, {76, 15, "full"}, {76, 8, "word"}, {200, 3, "word"}, {200, 2, ""}, {15, 40, "full"}, {5, 40, ""}} {
		v, cols, rows, ok := pick(10, 20, c.w, c.h)
		if ok != (c.want != "") || v.name != c.want {
			t.Errorf("%dx%d: %q, want %q", c.w, c.h, v.name, c.want)
			continue
		}
		if cols > c.w || rows > c.h {
			t.Errorf("%dx%d: picture %dx%d does not fit", c.w, c.h, cols, rows)
		}
		if !ok {
			continue
		}
		img := newPainter(st, v, cols*10, rows*20).draw()
		ink, eye := 0, 0
		for i := 0; i < len(img.Pix); i += 4 {
			if img.Pix[i+3] == 255 {
				if img.Pix[i] == img.Pix[i+1] {
					ink++
				} else {
					eye++
				}
			}
		}
		if ink < 1000 || (eye > 0) != (v.name == "full") {
			t.Errorf("%dx%d: %d ink pixels, %d eye pixels", c.w, c.h, ink, eye)
		}
	}
}

// Полосы чёткие: в слове ряд пикселей — либо весь прорезь, либо полоса.
func TestLogoStripes(t *testing.T) {
	st := theme.New()
	p := newPainter(st, word, 67*4, 20*4)
	for y := range p.h {
		if got, want := p.ink.AlphaAt(20, y).A > 0, y%12 < 8; got != want && (y < 24 || y >= 60) {
			t.Errorf("row %d: ink %v, want %v", y, got, want)
		}
	}
}

func TestParsePath(t *testing.T) {
	for _, d := range []string{"m0 0L1 1Z", "M0 0Q1 1 2 2Z", "M0Z"} {
		if _, err := parsePath(d); err == nil {
			t.Errorf("%q accepted", d)
		}
	}
}
