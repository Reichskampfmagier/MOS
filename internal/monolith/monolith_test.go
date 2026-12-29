package monolith

import (
	"testing"

	"mos/internal/theme"
)

// Срезы стоят снизу вверх, маленький виден, точка для подписи — на самом
// срезе.
func TestStack(t *testing.T) {
	s := Stack([]float64{0.7, 0.001, 0.299})
	if s[0].Bottom != 120 || s[2].Top != 17.5 {
		t.Errorf("stack is %v..%v", s[2].Top, s[0].Bottom)
	}
	if h := s[1].Bottom - s[1].Top; h < 2 {
		t.Errorf("tiny slice is %.2f high", h)
	}
	st := theme.New()
	for i := range s {
		s[i].C, s[i].Alpha = st.Active, 1
	}
	p := theme.NewPicture(200, 520)
	Draw(p, st, 200, 520, 1, s)
	at := Anchors(200, 520, s)
	for i, a := range at {
		if _, _, _, alpha := p.Image().At(int(a.X), int(a.Y)).RGBA(); alpha == 0 {
			t.Errorf("anchor %d is outside its slice", i)
		}
		if i > 0 && a.Y >= at[i-1].Y {
			t.Errorf("anchor %d is not above the previous one", i)
		}
	}
}
