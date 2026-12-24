package theme

import (
	"strings"
	"testing"
)

// Окно стоит там, где начато, пока кадр влезает; длинный кадр поднимает
// его, короткий потом не опускает.
func TestInlineFrame(t *testing.T) {
	f := NewInlineFrame(30, 40)
	f.Drawn(5)
	if r, ok := f.Row(31); !ok || r != 1 {
		t.Fatalf("Row(31) = %d %v", r, ok)
	}
	f.Drawn(20) // 30+20 > 40 — окно поднялось на 20-ю строку
	if r, _ := f.Row(20); r != 0 {
		t.Fatalf("after scroll Row(20) = %d", r)
	}
	f.Drawn(5)
	if r, _ := f.Row(20); r != 0 {
		t.Fatal("short frame moved the window down")
	}
	if _, ok := f.Row(10); ok {
		t.Fatal("row above window")
	}
	f.Drawn(100) // выше терминала — видны последние 40 строк
	if r, _ := f.Row(0); r != 60 {
		t.Fatalf("oversized frame: Row(0) = %d, want 60", r)
	}
	f.Drawn(5)
	if r, _ := f.Row(0); r != 0 {
		t.Fatal("short frame after an oversized one is not at the top")
	}
	var nf *InlineFrame
	if _, ok := nf.Row(0); ok {
		t.Fatal("nil frame knows rows")
	}
}

// Отступ под окном: полный, пока есть место; в низком терминале — сколько
// осталось; места нет — его нет. Кадр никогда не выше терминала.
func TestGapIn(t *testing.T) {
	for _, tc := range []struct{ screenH, lines, want int }{
		{40, 10, 10 + BottomGap + 1}, {0, 10, 10 + BottomGap + 1}, {24, 20, 24}, {24, 23, 24}, {24, 24, 24}, {5, 9, 9},
	} {
		frame := strings.Repeat("x\n", tc.lines-1) + "x" + GapIn(tc.screenH, tc.lines)
		if got := FrameLines(frame); got != tc.want {
			t.Errorf("terminal %d, window %d: frame %d lines, want %d", tc.screenH, tc.lines, got, tc.want)
		}
	}
	if a, b := "x\n"+Gap(), "x"+GapIn(0, 1); a != b {
		t.Errorf("GapIn differs from Gap: %q %q", a, b)
	}
}
