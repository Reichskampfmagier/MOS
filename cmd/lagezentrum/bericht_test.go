package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

const berichtDay = "2026-12-26 "

// berichtText — журнал из блоков «10:42 текст»; «|» — новая строка.
func berichtText(blocks ...string) string {
	var out []string
	for _, b := range blocks {
		at, text, _ := strings.Cut(b, " ")
		out = append(out, "###### "+berichtDay+at, strings.ReplaceAll(text, "|", "\n"))
	}
	return strings.Join(out, "\n")
}

// newBericht — журнал в write; «сейчас» — 14:05.
func newBericht(t *testing.T, text string, w, h int) *live {
	t.Helper()
	lv := newLiveFile(t, "ж.brht", text, w, h)
	lv.m.ed.lua(highlightLua, hlGroups(lv.m.st))
	lv.luaResult("function _G.lagezentrum_now() return '" + berichtDay + "14:05' end return 1")
	lv.write()
	return lv
}

func TestBerichtKeys(t *testing.T) {
	two := []string{"10:42 один", "11:15 два"}
	for _, c := range []struct {
		name       string
		text, want []string
		keys       string
	}{
		{"новый блок — внизу", two, []string{"10:42 один", "11:15 два", "14:05 Я"}, "right ctrl+enter 'Я"},
		{"старый блок не режется", []string{"10:42 один два"}, []string{"10:42 один два", "14:05 Я"}, "ctrl+right ctrl+enter 'Я"},
		{"перед тем, что позже", []string{"10:42 один", "18:00 план"}, []string{"10:42 один", "14:05 Я", "18:00 план"}, "ctrl+enter 'Я"},
		{"из выделения", two, []string{"10:42 один", "11:15 два", "14:05 Я"}, "shift+right ctrl+enter 'Я"},
		{"второго пустого нет", []string{"10:42 один", "11:15 "}, []string{"10:42 один", "14:05 Я"}, "down ctrl+enter ctrl+enter 'Я"},
		{"пустой — на новое место", []string{"10:42 ", "11:15 два"}, []string{"11:15 два", "14:05 Я"}, "ctrl+enter 'Я"},
		{"enter — в том же блоке", two, []string{"10:42 один||Я", "11:15 два"}, "end enter enter 'Я"},
		{"backspace приклеивает", two, []string{"10:42 один|два"}, "down backspace"},
		{"и ещё раз — строку", two, []string{"10:42 одиндва"}, "down backspace backspace"},
		{"пустой уходит целиком", []string{"10:42 один", "11:15 ", "12:00 три"}, []string{"10:42 одинЯ", "12:00 три"}, "down backspace 'Я"},
		{"первый — некуда", two, two, "backspace"},
		{"первый пустой", []string{"10:42 ", "11:15 два"}, []string{"11:15 Ядва"}, "delete 'Я"},
		{"delete в конце", two, []string{"10:42 один|два"}, "end delete"},
		{"ctrl+backspace — слово", []string{"10:42 один два"}, []string{"10:42 один Я"}, "end ctrl+backspace 'Я"},
		{"ctrl+backspace приклеивает", two, []string{"10:42 один|два"}, "down ctrl+backspace"},
		{"отмена склейки", two, two, "down backspace ctrl+z"},
		{"отмена блока", two, two, "ctrl+enter ctrl+z"},
		{"вниз", two, []string{"10:42 один", "11:15 двЯа"}, "right right down 'Я"},
		{"вверх", two, []string{"10:42 одЯин", "11:15 два"}, "down right right up 'Я"},
		{"вправо через край", two, []string{"10:42 один", "11:15 Ядва"}, "end right 'Я"},
		{"влево через край", two, []string{"10:42 одинЯ", "11:15 два"}, "down left 'Я"},
		{"по словам", two, []string{"10:42 Яодин", "11:15 два"}, "down ctrl+left ctrl+left 'Я"},
		{"по словам вперёд", two, []string{"10:42 один", "11:15 Ядва"}, "ctrl+right ctrl+right 'Я"},
		{"выше некуда", two, []string{"10:42 Яодин", "11:15 два"}, "right up up left 'Я"},
		{"в начало", two, []string{"10:42 Яодин", "11:15 два"}, "down ctrl+home 'Я"},
		{"стереть через границу", two, []string{"10:42 одва"}, "right shift+down shift+left delete"},
		{"всё", two, []string{"10:42 Я"}, "ctrl+a 'Я"},
		{"форматирование мимо границ", two, []string{"10:42 **один**", "11:15 **два**"}, "ctrl+a ctrl+b"},
		{"заголовки мимо границ", two, []string{"10:42 ###### один", "11:15 ###### два"}, "ctrl+a alt+up"},
	} {
		t.Run(c.name, func(t *testing.T) {
			lv := newBericht(t, berichtText(c.text...), 100, 16)
			lv.press(c.keys)
			lv.settle()
			if got, want := lv.buf(), berichtText(c.want...); got != want {
				t.Errorf("%s:\n%s\nнужно\n%s", c.keys, got, want)
			}
		})
	}
}

// Набрано быстрее, чем Neovim успевает ответить: буквы всё равно не в границе.
func TestBerichtFast(t *testing.T) {
	lv := newBericht(t, berichtText("10:42 один", "11:15 два"), 100, 16)
	for range 5 {
		lv.typ(keyed("down"), tea.KeyPressMsg{Code: 'я', Text: "я"}, keyed("up"), tea.KeyPressMsg{Code: 'ж', Text: "ж"})
	}
	lv.settle()
	if got := lv.buf(); strings.Count(got, "###### "+berichtDay) != 2 || strings.Count(got, "я") != 5 {
		t.Errorf("границы испорчены:\n%s", got)
	}
}

// В новом файле сразу есть блок, но сам файл не тронут, и Ctrl+Z его не стирает.
func TestBerichtNew(t *testing.T) {
	lv := newLiveFile(t, "ж.brht", "", 100, 16)
	lv.m.ed.lua(highlightLua, hlGroups(lv.m.st))
	lv.write()
	if got := lv.buf(); !strings.HasPrefix(got, "###### "+time.Now().Format("2006-01-02")) || !strings.HasSuffix(got, "\n") {
		t.Fatalf("нет первого блока: %q", got)
	}
	p := filepath.Join(lv.m.base, "ж.brht")
	lv.press("ctrl+z")
	lv.wait(1300 * time.Millisecond)
	if b, _ := os.ReadFile(p); len(b) != 0 {
		t.Errorf("пустой файл записан: %q", b)
	}
	lv.press("'Я")
	lv.wait(1500 * time.Millisecond)
	if b, _ := os.ReadFile(p); !strings.HasSuffix(string(b), "\nЯ\n") || !strings.HasPrefix(string(b), "###### ") {
		t.Errorf("записано %q", b)
	}
}

// frameRows — строки кадра без цвета.
func (lv *live) frameRows() []string { return strings.Split(ansi.Strip(lv.m.render()), "\n") }

func TestBerichtView(t *testing.T) {
	lv := newBericht(t, berichtText("10:42 один|ещё", "11:15 два"), 130, 16)
	lv.settle()
	l := lv.m.layout()
	cut := func(r int) string { return ansi.Cut(lv.frameRows()[r], l.textX-PagePad-StampGap-StampW, l.textX+6) }
	for r, want := range map[int]string{1: "10:42      один  ", 2: "           ещё   ", 3: "           ──────", 4: "11:15      два   "} {
		if got := cut(r); got != want {
			t.Errorf("строка %d: %q, нужно %q", r, got, want)
		}
	}
	if strings.Contains(strings.Join(lv.frameRows(), "\n"), "######") {
		t.Error("видна граница")
	}
	if !strings.Contains(lv.frameRows()[l.h+1], " 1:1 ") {
		t.Error("номер строки считает границы:", lv.frameRows()[l.h+1])
	}
	mine := func() (out []int) {
		for r, b := range lv.m.scr.blocks(lv.m.layout(), true) {
			if b.mine {
				out = append(out, r)
			}
		}
		return
	}
	if x := mine(); len(x) != 1 || x[0] != 0 {
		t.Error("блок с курсором:", x)
	}
	lv.press("down down")
	lv.settle()
	if x := mine(); len(x) != 1 || x[0] != 3 {
		t.Error("блок с курсором ниже:", x)
	}
	// Начало блока ушло за край — время остаётся.
	lv = newBericht(t, berichtText("10:42 "+strings.Repeat("строка|", 40), "11:15 два"), 130, 16)
	lv.press("pagedown")
	lv.settle()
	if got := cut(1); !strings.HasPrefix(got, "10:42") {
		t.Errorf("время ушло вместе с началом блока: %q", got)
	}
	// Время не поставлено.
	lv = newBericht(t, "старый текст\n"+berichtText("10:42 один"), 130, 16)
	if got := cut(1); !strings.HasPrefix(got, "--:--") {
		t.Errorf("текст без времени: %q", got)
	}
}

// Время видно при любой ширине, а сетка не шире места под неё.
func TestBerichtWidths(t *testing.T) {
	for w := MinW; w < 220; w++ {
		l := newLayout(w, 30, true, 30)
		s := l.stamped()
		if s.textX-s.editX < stampLeadTight || s.textX+s.textW > s.editX+s.editW || s.textW < 1 || s.gridW != s.textW {
			t.Fatalf("ширина %d: %+v", w, s)
		}
		if got := ansi.StringWidth(stampSide(sized(settings{}, 80, 24).st, s.textX-s.editX, blockLine{stamp: "10:42"})); got != s.textX-s.editX {
			t.Fatalf("ширина %d: слева %d из %d", w, got, s.textX-s.editX)
		}
		if l.editW < 40 {
			continue
		}
		for _, on := range [][2]bool{{true, false}, {false, true}, {true, true}} {
			h := l.halves(0, on)
			a, b := h.panes[0], h.panes[1]
			if a.w != b.w || a.x+a.w > h.sep || b.x <= h.sep || b.x+b.w > h.editX+h.editW ||
				on[0] && a.x-h.editX < stampLeadTight || on[1] && b.x-h.sep-1 < stampLeadTight {
				t.Fatalf("ширина %d, %v: %+v sep %d", w, on, h.panes, h.sep)
			}
		}
	}
}

// Двойная вкладка: журнал рядом с заметкой, время — у своей половины.
func TestBerichtSplit(t *testing.T) {
	lv := newSplit(t, 160, 30)
	if err := os.WriteFile(filepath.Join(lv.m.base, "ж.brht"), []byte(berichtText("10:42 один", "11:15 два")), 0o600); err != nil {
		t.Fatal(err)
	}
	lv.m.ed.lua(highlightLua, hlGroups(lv.m.st))
	lv.typ(ctrlI)
	lv.pick("а.md", enterKey)
	lv.m = lv.m.openPair("ж.brht")
	lv.pump("пара", pairIs("ж.brht", "ж.brht", "а.md"))
	lv.settle()
	l := lv.m.layout()
	if lv.m.scr.blocks(l.on(0), false) != nil || len(lv.m.scr.blocks(l.on(1), true)) != l.h {
		t.Fatal("журнал не в своей половине")
	}
	if got := ansi.Cut(lv.frameRows()[3], l.sep+1, l.sep+50); !strings.Contains(got, "11:15") || !strings.Contains(got, "два") {
		t.Errorf("половина с журналом: %q", got)
	}
}

// Мышь, read и колесо: курсор на границу не встаёт, время не отстаёт от текста.
func TestBerichtMouse(t *testing.T) {
	long := strings.Repeat("слово ", 60)
	lv := newLiveFile(t, "ж.brht", berichtText("10:42 "+long, "11:15 "+long+"||"+long, "12:00 "+strings.Repeat("|", 30)), 120, 14)
	lv.m.ed.lua(highlightLua, hlGroups(lv.m.st))
	lv.pump("текст", screenHas("слово"))
	lv.settle()
	on := func() bool { return lv.luaResult("return lagezentrum_block_at(0, vim.fn.line('.') - 1)") == true }
	l := lv.m.layout()
	seps := 0
	for i := range 12 {
		lines := lv.m.scr.blocks(l, true)
		for r, b := range lines {
			if b.sep {
				seps++
				lv.update(tea.MouseClickMsg{X: l.textX + 3, Y: r + 1, Button: tea.MouseLeft})
				lv.update(tea.MouseReleaseMsg{X: l.textX + 3, Y: r + 1, Button: tea.MouseLeft})
				lv.settle()
				if on() {
					t.Fatalf("щелчок %d: курсор на границе", i)
				}
				break
			}
		}
		if lines[0].stamp == "" && !lines[0].sep {
			t.Fatalf("шаг %d: у верхней строки нет времени", i)
		}
		lv.update(tea.MouseWheelMsg{X: l.textX + 5, Y: 5, Button: tea.MouseWheelDown})
		lv.settle()
	}
	if seps < 3 {
		t.Error("границы не попались:", seps)
	}
	for range 40 {
		lv.press("up")
		if on() {
			t.Fatal("read: курсор на границе")
		}
	}
	lv.settle()
	if lv.m.pos[0] != 1 {
		t.Error("наверх не дошёл:", lv.m.pos)
	}
}

// Журнал создали и сразу нажали Ctrl+Z — файла снова нет: первый блок не в счёт.
func TestBerichtUnborn(t *testing.T) {
	lv := newSplit(t, 100, 20)
	lv.write()
	lv.typ(keyed("alt+left"))
	lv.settle()
	p := filepath.Join(lv.m.base, "ж.brht")
	lv.typ(keyed("ctrl+a"))
	lv.typ(txt("b")...)
	lv.settle()
	lv.typ(txt("ж")...)
	lv.typ(enterKey)
	lv.pump("создан", func(m model) bool { return m.file == "ж.brht" && m.focus == focusEditor })
	lv.settle()
	if got := lv.buf(); !strings.HasPrefix(got, "###### ") {
		t.Fatalf("нет первого блока: %q", got)
	}
	lv.typ(keyed("ctrl+z"))
	lv.pump("отменён", func(m model) bool { return m.tabAt("ж.brht") < 0 && !has(t, p) })
}

// Файл изменили снаружи — блоки и время на экране новые.
func TestBerichtOutside(t *testing.T) {
	lv := newBericht(t, berichtText("10:42 один", "11:15 два"), 130, 16)
	time.Sleep(20 * time.Millisecond)
	text := berichtText("08:01 ноль", "10:42 один", "11:15 два") + "\n"
	if err := os.WriteFile(filepath.Join(lv.m.base, "ж.brht"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	lv.pump("перечитан", screenHas("ноль"))
	lv.settle()
	rows := strings.Join(lv.frameRows(), "\n")
	if !strings.Contains(rows, "08:01") || strings.Contains(rows, "######") {
		t.Error(rows)
	}
	if lv.luaResult("return lagezentrum_block_at(0, vim.fn.line('.') - 1)") == true {
		t.Error("курсор на границе")
	}
}
