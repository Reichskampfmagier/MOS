package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// menuBericht — журнал с меню, база открыта, фокус в тексте.
func menuBericht(t *testing.T, text string, w, h int) *live {
	t.Helper()
	lv := newBericht(t, text, w, h)
	lv.m.open, lv.m.tree = true, loadTree(lv.m.base)
	lv.update(readTree(lv.m.base, "")())
	lv.m.focus = focusEditor
	lv.settle()
	return lv
}

const head = "---\ntime: date time\nseparator: gap\n---\n"

// Настройки в файле не видны и не мешают: курсор, счёт строк, правка — как без них.
func TestBerichtProps(t *testing.T) {
	two := []string{"10:42 один", "11:15 два"}
	for _, c := range []struct{ name, keys, want string }{
		{"вверх некуда", "right up up 'Я", berichtText("10:42 Яодин", "11:15 два")},
		{"в начало", "down ctrl+home 'Я", berichtText("10:42 Яодин", "11:15 два")},
		{"backspace в начале", "backspace ctrl+backspace", berichtText(two...)},
		{"всё", "ctrl+a 'Я", berichtText("10:42 Я")},
		{"новый блок", "ctrl+enter 'Я", berichtText("10:42 один", "11:15 два", "14:05 Я")},
		{"время", "left '13 enter", berichtText("11:15 два", "13:42 один")},
		{"склейка", "down backspace", berichtText("10:42 один|два")},
	} {
		t.Run(c.name, func(t *testing.T) {
			lv := newBericht(t, head+berichtText(two...), 100, 16)
			if lv.m.pos != [2]int{1, 1} {
				t.Error("курсор в начале:", lv.m.pos)
			}
			lv.press(c.keys)
			lv.settle()
			if got := lv.buf(); got != head+c.want {
				t.Errorf("%s:\n%s\nнужно\n%s", c.keys, got, head+c.want)
			}
			if s := strings.Join(lv.frameRows(), "\n"); strings.Contains(s, "separator: ") || strings.Contains(s, "---\n") {
				t.Error("свойства видны:\n", s)
			}
		})
	}
	// Текст без времени под свойствами, и одни свойства без текста.
	lv := newBericht(t, head+"старый", 100, 16)
	lv.press("backspace left enter")
	lv.settle()
	if got := lv.buf(); !strings.HasPrefix(got, head+"###### 20") || !strings.HasSuffix(got, "\nстарый") {
		t.Errorf("%q", got)
	}
	lv = newBericht(t, strings.TrimSuffix(head, "\n"), 100, 16)
	lv.press("ctrl+enter 'Я")
	if got := lv.buf(); got != head+berichtText("14:05 Я") {
		t.Errorf("%q", got)
	}
}

// Меню меняет свойства файла; по умолчанию — ничего лишнего в нём нет, чужое цело.
func TestBerichtSideFile(t *testing.T) {
	text := berichtText("10:42 один", "11:15 два")
	for _, c := range []struct{ name, was, keys, want string }{
		{"дата и время", "", "down down enter", "---\ntime: date time\n---\n"},
		{"оба", "", "down down enter end up enter", head},
		{"обратно", head, "down enter end enter", ""},
		{"чужое остаётся", "---\ntags: a\ntime: date\n---\n", "down enter", "---\ntags: a\n---\n"},
		{"то же самое", head, "down down enter", head},
		{"отмена", "", "down down enter ctrl+z", ""},
		{"отмена и повтор", "", "down down enter ctrl+z ctrl+shift+z", "---\ntime: date time\n---\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			lv := menuBericht(t, c.was+text, 150, 24)
			lv.press("down right")
			lv.settle()
			lv.press("alt+right")
			if lv.m.focus != focusSide {
				t.Fatal("фокус не в меню")
			}
			lv.press(c.keys)
			lv.settle()
			if got := lv.buf(); got != c.want+text {
				t.Errorf("%s:\n%s\nнужно\n%s", c.keys, got, c.want+text)
			}
			if lv.m.focus != focusSide || lv.m.pos != [2]int{2, 2} || lv.m.err != "" {
				t.Error("меню закрылось или курсор ушёл:", lv.m.focus, lv.m.pos, lv.m.err)
			}
		})
	}
}

// Вид: время, дата и время, дата; линия и отступ.
func TestBerichtSideView(t *testing.T) {
	for _, c := range []struct{ head, first, sep string }{
		{"", " 10:42 ", "──────"},
		{"---\ntime: date time\n---\n", " 2026-12-26 10:42 ", "──────"},
		{"---\ntime: date\nseparator: gap\n---\n", " 2026-12-26 ", "      "},
		{"---\ntime: \"date\"\nseparator: чепуха\n---\n", " 2026-12-26 ", "──────"},
	} {
		lv := menuBericht(t, c.head+berichtText("10:42 один", "11:15 два"), 170, 20)
		l, rows := lv.m.layout(), lv.frameRows()
		left := ansi.Cut(rows[1], l.editX, l.textX)
		if !l.open || strings.TrimSpace(left) != strings.TrimSpace(c.first) || !strings.HasPrefix(ansi.Cut(rows[1], l.textX, l.textX+9), "один") {
			t.Errorf("%q: %q", c.head, rows[1])
		}
		if got := ansi.Cut(rows[2], l.textX, l.textX+6); got != c.sep {
			t.Errorf("%q: разделитель %q", c.head, got)
		}
		all := strings.Join(rows, "\n")
		if !strings.Contains(rows[0], " bericht ") || !strings.Contains(all, "● "+lv.m.berichts["ж.brht"].time) || !strings.Contains(all, "● "+lv.m.berichts["ж.brht"].sep) {
			t.Errorf("меню:\n%s", all)
		}
	}
}

// Где видна только дата, ввод начинается с числа.
func TestBerichtSideDate(t *testing.T) {
	lv := menuBericht(t, "---\ntime: date\n---\n"+berichtText("10:42 один"), 170, 20)
	lv.press("left '24 enter")
	lv.settle()
	if got := lv.buf(); !strings.Contains(got, "###### 2026-12-24 10:42") {
		t.Error(got)
	}
}

// Мышь: щелчок по пункту выбирает, по разделу — сворачивает; свёрнутое помнится.
func TestBerichtSideMouse(t *testing.T) {
	lv := menuBericht(t, berichtText("10:42 один", "11:15 два"), 150, 20)
	at := func(text string) (x, y int) {
		l := lv.m.layout()
		for y, r := range lv.frameRows() {
			if s := ansi.Cut(r, l.sideX, l.sideX+l.sideW); y > 0 && strings.Contains(s, text) {
				return l.sideX + 6, y
			}
		}
		t.Fatal("нет строки", text)
		return
	}
	x, y := at("○ date time")
	lv.update(tea.MouseMotionMsg{X: x, Y: y})
	if lv.m.focus != focusSide {
		t.Fatal("фокус не пошёл за мышью")
	}
	lv.clickAt(x, y)
	lv.pump("выбрано", func(m model) bool { return m.berichts["ж.brht"].time == stampDateTime })
	x, y = at("separator")
	lv.clickAt(x, y)
	if s := strings.Join(lv.frameRows(), "\n"); strings.Contains(s, "○ gap") || !strings.Contains(s, "separator") {
		t.Error("раздел не свернулся:\n", s)
	}
	lv.m.berichts = map[string]*berichtFile{} // как при новом запуске
	if b := lv.m.berichtOf("ж.brht"); b.side.open[sideSep] || !b.side.open[sideTime] {
		t.Error("не запомнилось:", b.side.open)
	}
}

// read: меню только показывает. Двойная вкладка: меню нет, вид — из файла.
func TestBerichtSideRead(t *testing.T) {
	text := berichtText("10:42 один", "11:15 два")
	lv := menuBericht(t, text, 150, 20)
	lv.typ(ctrlI)
	lv.settle()
	lv.press("alt+right down down enter ctrl+z")
	lv.settle()
	if got := lv.buf(); got != text || lv.m.focus != focusSide {
		t.Error("read изменил файл:", got)
	}
	lv.press("esc")
	if lv.m.focus != focusEditor {
		t.Error("esc не вернул в текст")
	}

	lv = newSplit(t, 170, 30)
	if err := os.WriteFile(filepath.Join(lv.m.base, "ж.brht"), []byte(head+text), 0o600); err != nil {
		t.Fatal(err)
	}
	lv.m.ed.lua(highlightLua, hlGroups(lv.m.st))
	lv.pick("а.md", enterKey)
	lv.m = lv.m.openPair("ж.brht")
	lv.pump("пара", pairIs("ж.brht", "ж.brht", "а.md"))
	lv.settle()
	l := lv.m.layout()
	if l.side {
		t.Error("меню в двойной вкладке")
	}
	rows := lv.frameRows()
	if got := ansi.Cut(rows[1], l.sep+1, l.sep+60); !strings.Contains(got, "2026-12-26 10:42") || !strings.Contains(got, "один") {
		t.Errorf("половина: %q", got)
	}
	if got := ansi.Cut(rows[2], l.sep+1, l.sep+60); strings.Contains(got, "─") {
		t.Errorf("отступ: %q", got)
	}
}

// Любое окно и любой вид времени: кадр ровный, время видно, меню открывается.
func TestBerichtSideSizes(t *testing.T) {
	lv := menuBericht(t, berichtText("10:42 один", "11:15 два"), 150, 20)
	for w := MinW; w < 200; w += 3 {
		for _, format := range []string{stampTime, stampDateTime, stampDate} {
			for _, f := range []focus{focusEditor, focusSide} {
				lv.m.width, lv.m.height, lv.m.focus = w, 14, f
				lv.m.berichts["ж.brht"].time = format
				l := lv.m.layout()
				if x, from := l.stampX(); l.textW < 1 || x+l.look.w >= l.textX || x < from || l.textX+l.textW > l.editX+l.editW {
					t.Fatalf("ширина %d, %s: %+v", w, format, l)
				}
				rows := strings.Split(lv.m.render(), "\n")
				for i, r := range rows[:l.h+2] {
					if lipgloss.Width(r) != w {
						t.Fatalf("ширина %d, %s: строка %d — %d", w, format, i, lipgloss.Width(r))
					}
				}
				if f == focusSide && !strings.Contains(ansi.Strip(strings.Join(rows, "\n")), "separator") {
					t.Fatalf("ширина %d: меню не видно", w)
				}
			}
		}
	}
}
