package main

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// textAt — столбец, с которого в строке s начинается what; -1 — нет.
func textAt(s, what string) int {
	s = ansi.Strip(s)
	i := strings.Index(s, what)
	if i < 0 {
		return -1
	}
	return ansi.StringWidth(s[:i])
}

// framed — окно w×20 с вкладками tabs и курсором в разделе заметки.
func framed(w int, tabs ...string) model {
	m := sized(settings{Write: true}, w, 20)
	m.scr, m.file, m.tabs = newScreen(), tabs[0], tabs
	for i := range tabs {
		m.nums = append(m.nums, i+1)
	}
	m.pos, m.part, m.section = [2]int{3, 1}, 75, "**Проводка**"
	return m
}

// Имя первой вкладки, текст, режим и действия начинаются в одном столбце; номер
// вкладки — левее; процент кончается там же, где текст.
func TestAxis(t *testing.T) {
	for _, w := range []int{213, 172, 125} {
		m := framed(w, "Щука.md", "Выезды.md")
		l := m.layout()
		rows := strings.Split(m.render(), "\n")
		top, bottom, keys := rows[0], rows[len(rows)-2], rows[len(rows)-1]
		for what, at := range map[string]int{"имя": textAt(top, "Щука"), "номер": textAt(top, "¹") + 1, "режим": textAt(bottom, "write"), "действия": textAt(keys, "ctrl+b")} {
			if at != l.textX {
				t.Errorf("ширина %d: %s в столбце %d, текст в %d", w, what, at, l.textX)
			}
		}
		if at := textAt(bottom, "75 %") + 4; at != l.textX+l.textW {
			t.Errorf("ширина %d: процент кончается в %d, текст в %d", w, at, l.textX+l.textW)
		}
		if !strings.Contains(ansi.Strip(bottom), "write ─ Проводка ─") {
			t.Errorf("нижняя линия: %q", ansi.Strip(bottom))
		}
		if at, help := textAt(keys, "alt+←→ zone"), ansi.StringWidth(strings.TrimRight(ansi.Strip(keys), " ")); at != HintMargin || help != w-HintMargin+1 {
			t.Errorf("ряд клавиш: %d %d %q", at, help, ansi.Strip(keys))
		}
	}
}

// Вкладки не влезают — ряд сдвигается влево, и ширина линии прежняя.
func TestAxisCrowded(t *testing.T) {
	m := framed(140, "Первая заметка.md", "Вторая заметка.md", "Третья заметка.md", "Четвёртая заметка.md", "Пятая заметка.md", "Шестая.md")
	m.set.HidePanel = true
	l := m.layout()
	s, spans := m.tabsLine(m.st, l.editW)
	if ansi.StringWidth(s) != l.editW || spans[len(spans)-1].i != 5 {
		t.Fatalf("%d из %d: %q", ansi.StringWidth(s), l.editW, ansi.Strip(s))
	}
	if at := textAt(s, "Первая"); at >= l.textX-l.editX {
		t.Fatalf("ряд не сдвинулся: %d", at)
	}
	for _, sp := range spans {
		if got := ansi.Strip(ansi.Cut(s, sp.x0, sp.x1)); !strings.Contains(got, tabName(m.tabs[sp.i])) {
			t.Fatalf("клик по %q попал бы в %q", m.tabs[sp.i], got)
		}
	}
}

// Тесно — ряд клавиш теряет последние действия, но не помощь; ошибка видна в любой
// ширине, ширина линий всегда ровная.
func TestFrameNarrow(t *testing.T) {
	for w := MinW; w < 220; w += 3 {
		m := framed(w, "Щука.md", "Выезды.md")
		m.err = "no space left"
		rows := strings.Split(m.render(), "\n")
		for i, r := range rows[:len(rows)-1] {
			if n := ansi.StringWidth(r); n != w {
				t.Fatalf("ширина %d, строка %d: %d знаков: %q", w, i, n, ansi.Strip(r))
			}
		}
		if keys := rows[len(rows)-1]; textAt(keys, "ctrl+h help") < 0 || ansi.StringWidth(keys) > w {
			t.Fatalf("ширина %d: %q", w, ansi.Strip(keys))
		}
		if textAt(rows[len(rows)-2], "no space left") < 0 {
			t.Fatalf("ширина %d: ошибки не видно: %q", w, ansi.Strip(rows[len(rows)-2]))
		}
	}
}
