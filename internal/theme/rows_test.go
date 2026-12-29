package theme

import (
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// Тихий фон — от края до края: ни одной клетки без фона, а свои фоны
// (кнопка) остаются.
func TestRowOn(t *testing.T) {
	st := New()
	row := st.Cursor.Render(GlyphCursor) + " name  " + st.Button(Active, "on", true) + st.Dim.Render(" note")
	got := st.RowOn(Inactive, row, 30)
	if lipgloss.Width(got) != 30 || !strings.HasPrefix(ansi.Strip(got), ansi.Strip(row)) {
		t.Fatalf("%q", got)
	}
	if !strings.Contains(got, st.Button(Active, "on", true)) {
		t.Error("the button lost its background")
	}
	on, _, _ := strings.Cut(lipgloss.NewStyle().Background(st.Tint[Inactive]).Render("x"), "x")
	if n := strings.Count(got, "\x1b[m") - 1; !strings.HasPrefix(got, on) || strings.Count(got, "\x1b[m"+on) != n {
		t.Errorf("the background is broken: %q", got)
	}
}

// Строка, из которой раскрыт список: инверсия до края, без курсора.
func TestOrigin(t *testing.T) {
	st := New()
	got := st.Origin(st.RowOn(Inactive, st.Cursor.Render(GlyphCursor)+" auto-clean", 14), 20)
	if want := lipgloss.NewStyle().Foreground(st.Bg).Background(st.Inverse).Render("  auto-clean        "); got != want {
		t.Errorf("%q, want %q", got, want)
	}
}
