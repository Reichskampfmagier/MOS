package theme

import (
	"image/color"
	"math"
	"testing"
)

// contrast — контраст двух цветов по WCAG.
func contrast(a, b color.Color) float64 {
	lum := func(c color.Color) float64 {
		r, g, b, _ := c.RGBA()
		part := func(x uint32) float64 {
			v := float64(x) / 0xFFFF
			if v <= 0.03928 {
				return v / 12.92
			}
			return math.Pow((v+0.055)/1.055, 2.4)
		}
		return 0.2126*part(r) + 0.7152*part(g) + 0.0722*part(b)
	}
	x, y := lum(a)+0.05, lum(b)+0.05
	return max(x, y) / min(x, y)
}

// Внутренние темы: текст читается одинаково хорошо, подписи и состояния видны,
// выделение — инверсия.
func TestPageThemes(t *testing.T) {
	for _, name := range PageThemes {
		s := ForPage(name)
		if c := contrast(s.Gray[3], s.Bg); c < 11.5 || c > 14.5 {
			t.Errorf("%s: контраст текста %.1f", name, c)
		}
		if contrast(s.Title, s.Bg) <= contrast(s.Gray[3], s.Bg) {
			t.Errorf("%s: заголовок не ярче текста", name)
		}
		for i := 1; i < 4; i++ {
			if contrast(s.Gray[i], s.Bg) <= contrast(s.Gray[i-1], s.Bg) {
				t.Errorf("%s: серый %d не ярче прежнего", name, i)
			}
		}
		for st := Active; st < nStates; st++ {
			if c := contrast(s.Color(st), s.Bg); c < 3.9 {
				t.Errorf("%s: состояние %d — контраст %.1f", name, st, c)
			}
		}
		if c := contrast(s.SelFg, s.SelBg); c < 10.5 || s.SelBg != s.Inverse {
			t.Errorf("%s: выделение — контраст %.1f", name, c)
		}
		f := s.Faded()
		if f.Bg != s.Bg && contrast(f.Bg, s.Bg) > 1.01 {
			t.Errorf("%s: затемнение сменило фон", name)
		}
		if a, b := contrast(f.Gray[3], f.Bg), contrast(s.Gray[3], s.Bg); a > b/2 {
			t.Errorf("%s: затемнение почти не видно: %.1f из %.1f", name, a, b)
		}
	}
	if ForPage("такой нет").Bg != ForPage(PageSoftBlack).Bg {
		t.Error("неизвестная тема — не первая")
	}
}
