package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

func stampOn(m model) bool { return m.stamp != nil }

// Время блока меняют клавишами.
func TestBerichtTime(t *testing.T) {
	two := []string{"10:42 один", "11:15 два"}
	three := []string{"10:42 один", "11:15 два||ещё", "12:30 три"}
	for _, c := range []struct {
		name       string
		text, want []string
		keys       string // до ввода и в нём: поле открывает «←»
	}{
		{"часы и минуты", two, []string{"10:42 один", "12:07 два"}, "down left '12 right '07 enter"},
		{"сразу цифры, порядок прежний", two, []string{"09:42 один", "11:15 два"}, "left '9 enter"},
		{"вниз на один", two, []string{"10:42 один", "11:14 два"}, "down left right down enter"},
		{"уезжает вниз", three, []string{"11:15 два||ещё", "12:30 три", "13:42 один"}, "left '13 enter"},
		{"уезжает в середину", three, []string{"11:15 два||ещё", "11:42 один", "12:30 три"}, "left '11 enter"},
		{"уезжает вверх", three, []string{"09:30 три", "10:42 один", "11:15 два||ещё"}, "down down down down left '9 enter"},
		{"курсор едет с блоком", three, []string{"11:15 два||ещё", "12:30 три", "13:42 Яодин"}, "left '13 enter 'Я"},
		{"курсор едет вверх", three, []string{"09:30 Ятри", "10:42 один", "11:15 два||ещё"}, "ctrl+end home left '9 enter 'Я"},
		{"одинаковое — сверху остаётся", two, []string{"11:15 один", "11:15 два"}, "left '11 right '15 enter"},
		{"одинаковое — снизу остаётся", two, []string{"10:42 один", "10:42 два"}, "down left '10 right '42 enter"},
		{"esc", two, two, "left '13 esc"},
		{"вправо после минут — в текст", two, []string{"10:42 Яодин", "11:15 два"}, "left '13 right right 'Я"},
		{"не трогали", two, two, "down left enter"},
		{"одна отмена", three, three, "left '13 enter ctrl+z"},
		{"отмена и повтор", three, []string{"11:15 два||ещё", "12:30 три", "13:42 один"}, "left '13 enter ctrl+z ctrl+shift+z"},
		{"буквы полю не нужны", two, two, "left 'Яя backspace esc"},
		{"ctrl+i сохраняет", two, []string{"09:42 один", "11:15 два"}, "left '9 ctrl+i"},
		{"пустой блок", []string{"10:42 один", "11:15 "}, []string{"09:15 Я", "10:42 один"}, "down left '9 enter 'Я"},
	} {
		t.Run(c.name, func(t *testing.T) {
			lv := newBericht(t, berichtText(c.text...), 100, 20)
			lv.press(c.keys)
			lv.settle()
			if got, want := lv.buf(), berichtText(c.want...); got != want {
				t.Errorf("%s:\n%s\nнужно\n%s", c.keys, got, want)
			}
			if lv.m.err != "" || lv.m.stamp != nil {
				t.Error("ошибка или поле:", lv.m.err, lv.m.stamp)
			}
		})
	}
}

// День меняется вместе со временем; года без даты не бывает.
func TestBerichtDate(t *testing.T) {
	lv := newBericht(t, berichtText("10:42 один", "11:15 два"), 100, 20)
	lv.press("left left '27 enter")
	lv.settle()
	if got, want := lv.buf(), "###### 2026-12-26 11:15\nдва\n###### 2026-12-27 10:42\nодин"; got != want {
		t.Errorf("%s\nнужно\n%s", got, want)
	}
	lv.press("left home backspace backspace backspace backspace enter")
	lv.settle()
	if got := lv.buf(); !strings.Contains(got, "-12-27 10:42\nодин") || strings.Contains(got, "###### 0000") {
		t.Errorf("год стёрт: %s", got)
	}
}

// Текст без времени: тускло видно нынешнее, Enter берёт его, Esc — нет.
func TestBerichtTimeNone(t *testing.T) {
	lv := newBericht(t, "старый\nтекст", 100, 20)
	lv.press("left")
	lv.pump("поле", stampOn)
	lv.press("esc")
	lv.settle()
	if got := lv.buf(); got != "старый\nтекст" {
		t.Fatalf("esc: %q", got)
	}
	lv.press("left enter")
	lv.settle()
	if got := lv.buf(); !strings.HasPrefix(got, "###### "+time.Now().Format("2006-01-02")) || !strings.HasSuffix(got, "\nстарый\nтекст") {
		t.Fatalf("enter: %q", got)
	}
	// Рядом уже есть блоки раньше — текст встаёт на своё место.
	lv = newBericht(t, "старый\n"+berichtText("10:42 один"), 100, 20)
	lv.press("left home '2027 enter")
	lv.settle()
	if got := lv.buf(); !strings.HasPrefix(got, berichtText("10:42 один")+"\n###### 2027-") || !strings.HasSuffix(got, "\nстарый") {
		t.Fatalf("место: %q", got)
	}
}

// Новое время — на диске, даже если сразу выйти из редактора.
func TestBerichtTimeSaved(t *testing.T) {
	lv := newBericht(t, berichtText("10:42 один", "11:15 два")+"\n", 100, 20)
	p := filepath.Join(lv.m.base, "ж.brht")
	lv.press("left '13 enter")
	lv.wait(1500 * time.Millisecond)
	if b, _ := os.ReadFile(p); string(b) != berichtText("11:15 два", "13:42 один")+"\n" {
		t.Errorf("в файле: %q", b)
	}
}

// Файл сменили снаружи, пока меняли время: в чужой блок оно не попадает.
func TestBerichtTimeStale(t *testing.T) {
	lv := newBericht(t, berichtText("10:42 один", "11:15 два")+"\n", 100, 20)
	lv.press("down left")
	lv.pump("поле", stampOn)
	text := berichtText("08:01 ноль", "10:42 один", "11:15 два")
	if err := os.WriteFile(filepath.Join(lv.m.base, "ж.brht"), []byte(text+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	lv.pump("перечитан", screenHas("ноль"))
	lv.press("'9 enter")
	lv.pump("сказано", func(m model) bool { return strings.Contains(m.err, "time not set") })
	if got := lv.buf(); got != text {
		t.Errorf("текст: %q", got)
	}
}

func (lv *live) clickAt(x, y int) {
	lv.update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
	lv.update(tea.MouseReleaseMsg{X: x, Y: y, Button: tea.MouseLeft})
	lv.settle()
}

func TestBerichtTimeMouse(t *testing.T) {
	lv := newBericht(t, berichtText("10:42 один", "11:15 два", "12:30 три"), 240, 24)
	l := lv.m.layout()
	sx, _ := l.stampX()
	lv.press("shift+right shift+right") // выделение не мешает и пропадает
	lv.clickAt(sx+2, 3)
	lv.pump("поле второго", func(m model) bool { return m.stamp != nil && m.stamp.was == berichtDay+"11:15" })
	x, y, w, ok := lv.m.stampPlace(l)
	if !ok || y != 2 || l.editX+x+w != sx+l.look.w+1 {
		t.Fatal("поле не на месте времени:", x, y, w, ok)
	}
	if row := lv.frameRows()[3]; !strings.Contains(row, " 2026-12-26 11:15 ") || !strings.Contains(row, "два") {
		t.Errorf("поле: %q", row)
	}
	// Колесо над минутами, потом число в календаре: 27-е — сохраняется сразу.
	lv.update(tea.MouseWheelMsg{X: l.editX + x + 15, Y: y + 1, Button: tea.MouseWheelUp})
	cx, cy, ok := calPlace(l, x, y, w)
	if !ok {
		t.Fatal("нет календаря")
	}
	i := -1
	for c := range calWeeks * 7 {
		if m, d, _ := lv.m.stamp.date.number(c); m == time.December && d == 27 {
			i = c
		}
	}
	lv.clickAt(l.editX+cx+2+i%7*calCellW, 1+cy+2+i/7)
	want := berichtText("10:42 один", "12:30 три") + "\n###### 2026-12-27 11:16\nдва"
	if got := lv.buf(); got != want || lv.m.stamp != nil {
		t.Fatalf("%s\nнужно\n%s", got, want)
	}
	// Щелчок мимо сохраняет; блок уехал — курсор остаётся в нём.
	lv.clickAt(sx+2, 1)
	lv.pump("поле первого", stampOn)
	lv.press("'23")
	lv.clickAt(l.textX+30, 3) // правее календаря
	want = berichtText("12:30 три", "23:42 один") + "\n###### 2026-12-27 11:16\nдва"
	if got := lv.buf(); got != want || lv.m.stamp != nil {
		t.Fatalf("мимо:\n%s\nнужно\n%s", got, want)
	}
	lv.press("'Я")
	if got := lv.buf(); !strings.Contains(got, "Яодин") {
		t.Error("курсор не в блоке:", got)
	}
	// В read щелчок по времени ничего не открывает.
	lv.typ(ctrlI)
	lv.settle()
	lv.clickAt(sx+2, 1)
	if lv.m.stamp != nil {
		t.Error("read: поле открылось")
	}
}

// Щелчок по времени у верхнего края: начало блока уже за ним.
func TestBerichtTimeTop(t *testing.T) {
	lv := newBericht(t, berichtText("10:42 "+strings.Repeat("строка|", 40), "11:15 два"), 130, 16)
	lv.press("pagedown")
	lv.settle()
	sx, _ := lv.m.layout().stampX()
	lv.clickAt(sx, 1)
	lv.pump("поле", func(m model) bool { return m.stamp != nil && m.stamp.was == berichtDay+"10:42" })
	if _, y, _, ok := lv.m.stampPlace(lv.m.layout()); !ok || y != 0 || lv.m.pos[0] != 1 {
		t.Error("начало блока не видно:", y, lv.m.pos)
	}
}

// Двойная вкладка: поле и календарь — у своей половины, Alt+← сохраняет.
func TestBerichtTimeSplit(t *testing.T) {
	lv := newSplit(t, 160, 30)
	p := filepath.Join(lv.m.base, "ж.brht")
	if err := os.WriteFile(p, []byte(berichtText("10:42 один", "11:15 два")), 0o600); err != nil {
		t.Fatal(err)
	}
	lv.m.ed.lua(highlightLua, hlGroups(lv.m.st))
	lv.typ(ctrlI)
	lv.pick("а.md", enterKey)
	lv.m = lv.m.openPair("ж.brht")
	lv.pump("пара", pairIs("ж.brht", "ж.brht", "а.md"))
	lv.settle()
	lv.m.focus = focusEditor
	sx, from := lv.m.layout().on(1).stampX()
	lv.clickAt(sx+1, 3)
	lv.pump("поле", stampOn)
	if x, _, _, ok := lv.m.stampPlace(lv.m.layout()); !ok || x+lv.m.layout().editX < from {
		t.Error("поле заходит в чужую половину:", x, from)
	}
	lv.press("'9 alt+left")
	lv.pump("сохранено", func(m model) bool {
		return fileHasText(lv.m.base, "ж.brht", "09:15\nдва\n###### "+berichtDay+"10:42")
	})
	if lv.m.stamp != nil {
		t.Error("поле осталось")
	}
}

// Любое окно: кадр не разъезжается, поле видно целиком.
func TestBerichtTimeSizes(t *testing.T) {
	lv := newBericht(t, berichtText("10:42 один", "11:15 два"), 130, 24)
	lv.press("down left")
	lv.pump("поле", stampOn)
	for w := MinW; w < 200; w += 3 {
		for _, h := range []int{MinH, 12, 16, 40} {
			lv.m.width, lv.m.height = w, h
			l := lv.m.layout()
			for i, r := range strings.Split(lv.m.render(), "\n") {
				if i < l.h+2 && lipgloss.Width(r) != w {
					t.Fatalf("%d×%d: строка %d шириной %d", w, h, i, lipgloss.Width(r))
				}
			}
			if _, _, _, ok := lv.m.stampPlace(l); ok && l.editW >= 18 && !strings.Contains(ansi.Strip(lv.m.render()), " 2026-12-26 11:15 ") {
				t.Fatalf("%d×%d: поле не видно", w, h)
			}
		}
	}
}
