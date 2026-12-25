package main

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

// gridRow — строка сетки: знаки и их вид, без номеров оформления.
func gridRow(s *screen, r int) string {
	var b strings.Builder
	for _, c := range s.cells[r] {
		a, ok := s.attrs[c.hl]
		if !ok {
			a = plainAttr()
		}
		if c.text == " " && !a.underline { // у пробела видны только фон и черта
			a = hlAttr{fg: noColor, bg: a.bg, sp: noColor}
		}
		if a.fg == s.fg {
			a.fg = noColor
		}
		a.sp = noColor
		fmt.Fprintf(&b, "%s%v", c.text, a)
	}
	return b.String()
}

// Колесо листает по строкам экрана: шаг — три строки, каким бы длинным ни был
// абзац, а начало разрезанного верхним краем — настоящие знаки с их видом.
func TestNvimSmoothScroll(t *testing.T) {
	long := strings.Repeat("слово **жирное** и `код` дальше 日本 [[ссылка]] ==важно== ", 12)
	text := "# Заголовок\n\n" + long + "\n\n- " + long + "\n\n> " + long + "\n\n" + strings.Repeat("**ж** *к* ", 60) +
		"\n\n" + strings.Repeat("конец\n\n", 12)
	lv := newLive(t, text, 60, 14)
	lv.pump("текст", screenHas("слово"))
	lv.settle()
	wheel := func(b tea.MouseButton) {
		l := lv.m.layout()
		lv.update(tea.MouseWheelMsg{X: l.textX + 5, Y: 5, Button: b})
		lv.settle()
	}
	rows := func() (out []string) {
		for r := range lv.m.scr.h {
			out = append(out, gridRow(lv.m.scr, r))
		}
		return out
	}
	was := rows()
	seen := map[int]string{}
	cut := 0
	for i := range 20 {
		wheel(tea.MouseWheelDown)
		now := rows()
		if lv.m.scr.cells[0][0].hl < 0 {
			cut++
		}
		for r := range len(now) - 4 { // в самой нижней строке бывает «@@@»: абзац не кончился
			if now[r] != was[r+3] {
				t.Fatalf("строка %d не та:\n%s\n%s\n%s", r, now[r], was[r+3], lv.m.scr.text())
			}
		}
		for r := range len(now) - 1 {
			if _, ok := seen[3*i+r]; !ok {
				seen[3*i+r] = was[r]
			}
		}
		was = now
	}
	if cut < 8 {
		t.Error("абзацы не разрезались:", cut)
	}
	for i := 19; i >= 0; i-- {
		wheel(tea.MouseWheelUp)
		for r, s := range rows()[:lv.m.scr.h-1] {
			if s != seen[3*i+r] {
				t.Fatalf("вверх, шаг %d, строка %d не та:\n%s\n%s\n%s", i, r, s, seen[3*i+r], lv.m.scr.text())
			}
		}
	}
}

// Пока в тексте есть выделение, мышь над деревом фокус не уводит: Ctrl+C —
// по-прежнему о тексте. А Ctrl+V над деревом, где ничего не вырезано, — в текст.
func TestNvimClipOverTree(t *testing.T) {
	clip := fakeClip(t)
	lv := newLive(t, "один два\n", 100, 12)
	lv.pump("текст", screenHas("один"))
	lv.m.open, lv.m.tree = true, loadTree(lv.m.base)
	lv.update(readTree(lv.m.base, "")())
	lv.write()
	lv.settle()
	over := func(x, y int) { lv.update(tea.MouseMotionMsg{X: x, Y: y}) }
	lv.press("shift+right shift+right")
	lv.pump("выделение", func(m model) bool { return m.scr.word() == "select" })
	over(lv.m.layout().textX, 1)
	for y := 1; y < 4; y++ {
		over(3, y)
	}
	if lv.m.focus != focusEditor {
		t.Fatal("мышь увела фокус от выделения")
	}
	lv.press("ctrl+c")
	lv.pump("скопировано", func(model) bool { return clip.get() == "од" })
	lv.press("end")
	lv.pump("выделение снято", func(m model) bool { return m.scr.word() == "insert" })
	over(3, 5)
	if lv.m.focus != focusTree {
		t.Fatal("без выделения фокус за мышью не пошёл")
	}
	lv.press("ctrl+v")
	for end := time.Now().Add(2 * time.Second); lv.buf() != "один дваод" && time.Now().Before(end); {
		lv.wait(20 * time.Millisecond)
	}
	if got := lv.buf(); got != "один дваод" || lv.m.focus != focusEditor {
		t.Errorf("%q, фокус %v", got, lv.m.focus)
	}
}
