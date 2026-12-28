package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// insertClock — часы вставки стоят; set переводит их.
func insertClock(t *testing.T) (set func(string)) {
	t.Helper()
	was := insertNow
	t.Cleanup(func() { insertNow = was })
	set = func(s string) {
		at, err := time.ParseInLocation("2006-01-02 15:04", s, time.Local)
		if err != nil {
			t.Fatal(err)
		}
		insertNow = func() time.Time { return at }
	}
	set("2026-12-26 10:42")
	return set
}

// Меню, поле, вставка: место курсора, выделение, отмена.
func TestInsert(t *testing.T) {
	insertClock(t)
	for _, c := range []struct{ name, text, keys, want string }{
		{"дата", "один два", "end ctrl+p enter enter 'Я", "один два2026-12-26Я"},
		{"посреди слова", "один", "right ctrl+p d enter 'Я", "о2026-12-26Ядин"},
		{"время", "один", "ctrl+p t enter 'Я", "10:42Яодин"},
		{"вместе", "", "ctrl+p n enter 'Я", "2026-12-26 10:42Я"},
		{"стрелками и f", "", "ctrl+p down f enter", "10:42"},
		{"снизу вверх", "", "ctrl+p up up enter enter", "2026-12-26 10:42"},
		{"русская раскладка", "", "ctrl+p 'в enter", "2026-12-26"},
		{"число", "", "ctrl+p d up enter", "2026-12-27"},
		{"начинается с числа", "", "ctrl+p d '05 enter", "2026-12-05"},
		{"месяц и год", "", "ctrl+p d left '2 left '2027 enter", "2027-02-26"},
		{"числа больше месяца не бывает", "", "ctrl+p d '31 left '2 enter", "2026-02-28"},
		{"вправо дальше некуда", "", "ctrl+p d right right '7 enter", "2026-12-07"},
		{"часы и минуты", "", "ctrl+p t '9 right '05 enter", "09:05"},
		{"влево от часов некуда", "", "ctrl+p t left left '7 enter", "07:42"},
		{"вместе: от числа к часам", "", "ctrl+p n right '23 enter", "2026-12-26 23:42"},
		{"d — снова нынешнее", "", "ctrl+p n '5 right '9 d enter", "2026-12-26 10:42"},
		{"esc — в меню, выбранное забыто", "", "ctrl+p d '5 esc d enter", "2026-12-26"},
		{"esc дважды", "один", "ctrl+p d esc esc 'Я", "Яодин"},
		{"ctrl+p закрывает меню", "один", "ctrl+p ctrl+p 'Я", "Яодин"},
		{"ctrl+p закрывает поле", "один", "ctrl+p d ctrl+p 'Я", "Яодин"},
		{"чужие буквы не набираются", "один", "ctrl+p 'яй d 'я esc esc", "один"},
		{"вместо выделенного", "один два", "ctrl+shift+right ctrl+p d enter 'Я", "2026-12-26Я два"},
		{"выделение цело, если передумали", "один два", "ctrl+shift+right ctrl+p esc 'Я", "Я два"},
		{"одна отмена", "", "'раз ctrl+p d enter ctrl+z", "раз"},
		{"отмена замены", "один два", "ctrl+shift+right ctrl+p d enter ctrl+z", "один два"},
		{"отмена не задевает набранное после", "", "ctrl+p t enter '_раз ctrl+z ctrl+z", "10:42"},
	} {
		t.Run(c.name, func(t *testing.T) {
			lv := newLive(t, c.text+"\n", 100, 24)
			lv.pump("текст", func(m model) bool { return m.scr != nil && m.scr.mode == "normal" && m.pos[0] > 0 })
			lv.write()
			lv.press(c.keys)
			if got := lv.buf(); got != c.want {
				t.Errorf("%s: %q, нужно %q", c.keys, got, c.want)
			}
			if lv.m.err != "" || lv.m.insert != nil {
				t.Errorf("ошибка %q, меню %v", lv.m.err, lv.m.insert)
			}
		})
	}
}

// Где вставки нет: read, дерево, другой режим закрывает её без вставки.
func TestInsertNowhere(t *testing.T) {
	insertClock(t)
	lv := newLive(t, "один\nдва\n", 100, 24)
	lv.pump("текст", func(m model) bool {
		return m.scr != nil && m.scr.mode == "normal" && m.pos[0] > 0 && screenHas("два")(m)
	})
	lv.settle()
	lv.press("down ctrl+p")
	lv.pump("курсор ниже", func(m model) bool { return m.pos[0] == 2 })
	if lv.m.insert != nil {
		t.Fatalf("read: меню %v, курсор %v", lv.m.insert, lv.m.pos)
	}
	lv.write()
	for _, k := range []string{"ctrl+i", "alt+s", "alt+v"} {
		lv.press("ctrl+p d")
		if lv.m.insert == nil {
			t.Fatalf("перед %s поля нет", k)
		}
		lv.press(k)
		if lv.m.insert != nil {
			t.Errorf("%s не закрыл вставку", k)
		}
		lv.press(map[string]string{"ctrl+i": "ctrl+i"}[k] + " esc")
	}
	if got := lv.buf(); got != "один\nдва" {
		t.Errorf("текст %q", got)
	}
}

// Помощь закрывает меню собой: клавиши до него не доходят.
func TestInsertHelp(t *testing.T) {
	insertClock(t)
	lv := newLive(t, "один\n", 100, 24)
	lv.pump("текст", screenHas("один"))
	lv.write()
	lv.press("ctrl+p d ctrl+h '5 enter")
	if lv.buf() != "один" || !lv.m.help || lv.m.insert == nil {
		t.Fatal("клавиши под помощью дошли до поля")
	}
	lv.press("esc enter")
	if got := lv.buf(); got != "2026-12-26один" {
		t.Errorf("текст %q", got)
	}
}

// Значение, которое не трогали, идёт за часами; тронутое — стоит.
func TestInsertFollows(t *testing.T) {
	set := insertClock(t)
	for _, c := range []struct{ keys, want string }{
		{"ctrl+p n", "2026-12-27 00:01"}, {"ctrl+p n right", "2026-12-27 00:01"}, {"ctrl+p n right '9", "2026-12-26 09:59"}, {"ctrl+p d", "2026-12-27"}, {"ctrl+p d left right", "2026-12-27"},
	} {
		set("2026-12-26 23:59")
		lv := newLive(t, "\n", 100, 24)
		lv.pump("текст", func(m model) bool { return m.scr != nil && m.scr.mode == "normal" })
		lv.write()
		lv.press(c.keys)
		set("2026-12-27 00:01")
		lv.press("enter")
		if got := lv.buf(); got != c.want {
			t.Errorf("%s: %q, нужно %q", c.keys, got, c.want)
		}
	}
}

// Файл сменили снаружи — вставка закрывается, текст цел.
func TestInsertGone(t *testing.T) {
	insertClock(t)
	lv := newLive(t, "один\nдва\n", 100, 24)
	lv.pump("текст", screenHas("два"))
	lv.write()
	lv.press("ctrl+p d")
	if err := os.WriteFile(filepath.Join(lv.m.base, "n.md"), []byte("ноль\nодин\nдва\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	lv.pump("закрылась", func(m model) bool { return m.insert == nil && strings.Contains(m.err, "not inserted") })
	if got := lv.buf(); got != "ноль\nодин\nдва" {
		t.Errorf("текст %q", got)
	}
}

// Enter успел раньше, чем стало известно, что текст сменился: об этом сказано. Enter
// держат — сам он не вставляет.
func TestInsertLate(t *testing.T) {
	insertClock(t)
	lv := newLive(t, "один\n", 100, 24)
	lv.pump("текст", screenHas("один"))
	lv.write()
	lv.press("ctrl+p enter")
	held := keyed("enter")
	held.IsRepeat = true
	lv.typ(held)
	if lv.buf() != "один" || lv.m.insert == nil {
		t.Fatal("удержание Enter вставило")
	}
	lv.luaResult("lagezentrum_insert_close() return 1")
	lv.press("enter")
	lv.pump("сказано", func(m model) bool { return strings.Contains(m.err, "not inserted") })
	if got := lv.buf(); got != "один" {
		t.Errorf("текст %q", got)
	}
}

func TestInsertBericht(t *testing.T) {
	insertClock(t)
	lv := newBericht(t, berichtText("10:42 один", "11:15 два"), 100, 24)
	lv.press("down end ctrl+p t enter ctrl+p d enter")
	if got, want := lv.buf(), berichtText("10:42 один", "11:15 два10:422026-12-26"); got != want {
		t.Errorf("%s\nнужно\n%s", got, want)
	}
}

// Мышь: пункт открывает поле, число выбирает, мимо — закрывает; вставляет только Enter.
func TestInsertMouse(t *testing.T) {
	insertClock(t)
	lv := newLive(t, "один\n", 100, 24)
	lv.pump("текст", screenHas("один"))
	lv.write()
	click := func(what string) {
		t.Helper()
		for y, r := range strings.Split(ansi.Strip(lv.m.render()), "\n") {
			if i := strings.Index(r, what); i >= 0 {
				lv.clickAt(lipgloss.Width(r[:i]), y)
				return
			}
		}
		t.Fatalf("нет %q:\n%s", what, ansi.Strip(lv.m.render()))
	}
	lv.press("ctrl+p")
	click("d date")
	if lv.m.insert == nil || lv.m.insert.date == nil {
		t.Fatal("поле не открылось")
	}
	click("15 ")
	click("‹")
	if got := lv.buf(); got != "один" || lv.m.insert == nil {
		t.Fatalf("щелчок вставил: %q", got)
	}
	lv.press("enter")
	if got := lv.buf(); got != "2026-12-15один" {
		t.Errorf("текст %q", got)
	}
	lv.press("ctrl+p t")
	lv.clickAt(lv.m.layout().textX+30, 15)
	if lv.m.insert != nil || lv.buf() != "2026-12-15один" {
		t.Error("щелчок мимо не закрыл или вставил")
	}
}

// Любое место и размер: строку с курсором меню и поле не закрывают, кадр цел.
func TestInsertPlace(t *testing.T) {
	insertClock(t)
	for _, size := range [][2]int{{160, 40}, {80, 24}, {60, 16}, {44, 15}} { // ниже меню с четырьмя пунктами рядом со строкой уже не встаёт
		for _, down := range []int{0, 5, 30} {
			lv := newLive(t, strings.Repeat("строка\n", 31), size[0], size[1])
			lv.pump("текст", screenHas("строка"))
			lv.write()
			lv.press(strings.Repeat("down ", down) + "end")
			lv.settle()
			for _, keys := range []string{"ctrl+p", "d", "esc t", "esc n"} {
				lv.press(keys)
				rows := strings.Split(ansi.Strip(lv.m.render()), "\n")
				if len(rows) != size[1] {
					t.Errorf("%v: строк %d", size, len(rows))
				}
				for _, r := range rows {
					if w := ansi.StringWidth(r); w > size[0] {
						t.Errorf("%v %s: ширина %d", size, keys, w)
					}
				}
				if !strings.Contains(rows[1+lv.m.scr.row], "строка") {
					t.Errorf("%v, строка %d, %s: курсор закрыт\n%s", size, down, keys, strings.Join(rows, "\n"))
				}
				if all := strings.Join(rows, "\n"); !strings.Contains(all, "10:42") && !strings.Contains(all, "2026-12-26") {
					t.Errorf("%v, строка %d, %s: значения не видно\n%s", size, down, keys, all)
				}
			}
		}
	}
}
