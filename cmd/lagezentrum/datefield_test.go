package main

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"magicos/internal/database"
)

// dates — поле даты со значением s; сегодня — 24.02.2026.
func dates(s string) *dateField {
	return newDateField(database.Value{s}, time.Date(2026, 2, 24, 23, 59, 0, 0, time.FixedZone("", 5*3600)))
}

// feed — клавиши поля без таблицы: цифры, стрелки, «<» — Backspace.
func feed(f *dateField, keys string) *dateField {
	for _, k := range keys {
		switch k {
		case '→':
			f.move(1)
		case '←':
			f.move(-1)
		case '↑':
			f.step(1)
		case '↓':
			f.step(-1)
		case '<':
			f.erase()
		case 'c':
			f.clear()
		case 'd':
			f.now()
		case 't':
			f.toggleTime()
		default:
			f.digit(int(k - '0'))
		}
	}
	return f
}

func TestDateField(t *testing.T) {
	for _, c := range []struct{ was, keys, want string }{
		{"", "", "-"},    // не трогали — не пишется
		{"", "→→←", "-"}, // и просто походили
		{"", "d", "2026-02-24"},
		{"", "24→12→1990", "1990-12-24"},
		{"", "31→12", "2026-12-31"}, // сейчас февраль, но число ввели раньше месяца
		{"", "31", "2026-02-28"},
		{"", "31→02→2028", "2028-02-28"}, // месяц введён при 2026-м — число уже 28
		{"", "7", "2026-02-07"},
		{"", "→99", "2026-12-24"},
		{"", "0→0", "2026-01-01"},
		{"1990-12-24", "", "-"},
		{"1990-12-24", "24", "-"}, // то же самое
		{"1990-12-24", "5", "1990-12-05"},
		{"1990-12-24", "123", "1990-12-23"},
		{"1990-12-31", "↑", "1990-12-01"},
		{"1990-12-01", "↓", "1990-12-31"},
		{"1990-12-24", "→↑", "1990-01-24"},
		{"1990-01-31", "→↑", "1990-02-28"},
		{"1990-12-24", "→→↑↑", "1992-12-24"},
		{"2024-02-29", "→→↑", "2025-02-28"},
		{"9999-01-01", "→→↑", "-"},
		{"1990-12-24", "<", "1990-12-02"},
		{"1990-12-24", "<5", "1990-12-25"},
		{"1990-12-24", "→→<<<<", "--12-24"},
		{"1990-12-24", "→→<<1", "0191-12-24"},
		{"--12-24", "", "-"},
		{"--12-24", "→→1990", "1990-12-24"},
		{"--12-24", "→→↑", "2026-12-24"},
		{"--02-29", "↑", "--02-01"},
		{"1990-12-24", "c", ""},
		{"1990-12-24", "c5", "2026-02-05"},
		{"", "c", "-"},
		{"давно", "c", ""}, // не дата: стереть можно
		{"давно", "", "-"},
		{"1990-12-24 18:30", "", "-"},
		{"1990-12-24T18:30", "", "-"},
		{"1990-12-24 18:30", "→→→19→45", "1990-12-24 19:45"},
		{"1990-12-24 18:30", "→→→99→99", "1990-12-24 23:59"},
		{"1990-12-24 23:59", "→→→↑→↑", "1990-12-24 00:00"},
		{"1990-12-24 18:30", "t", "1990-12-24"},
		{"1990-12-24", "t7→5", "1990-12-24 07:05"},
		{"--12-24", "t8", "2026-12-24 08:00"},
		{"1990-12-24 18:30", "→→<<<<", "--12-24"}, // без года нет и времени
	} {
		v, ok := feed(dates(c.was), c.keys).value()
		got := v.String()
		if !ok {
			got = "-"
		}
		if got != c.want {
			t.Errorf("%q %q: %q, нужно %q", c.was, c.keys, got, c.want)
		}
		if ok && !database.Date.Fits(v) {
			t.Errorf("%q %q: %q — не дата", c.was, c.keys, got)
		}
	}
}

// dateRows — поле и календарь на экране, без цветов.
func dateRows(m model) []string {
	var out []string
	for _, r := range m.tableRows(m.st, m.layout()) {
		out = append(out, ansi.Strip(r))
	}
	return out
}

// find — где на экране стоит s: знак окна и строка.
func find(t *testing.T, m model, s string) (x, y int) {
	t.Helper()
	rows := dateRows(m)
	for i, r := range rows {
		if at := strings.Index(r, s); at >= 0 {
			return m.layout().editX + lipgloss.Width(r[:at]), i + 1
		}
	}
	t.Fatalf("нет %q:\n%s", s, strings.Join(rows, "\n"))
	return 0, 0
}

func TestDateCell(t *testing.T) {
	m := shelf(t, 150, 30)
	c := fakeClip(t)
	press := func(s string, dx int) {
		t.Helper()
		x, y := find(t, m, s)
		m = drive(t, m, tea.MouseClickMsg{X: x + dx, Y: y, Button: tea.MouseLeft})
	}
	wheel := func(s string, dx int, b tea.MouseButton) {
		t.Helper()
		x, y := find(t, m, s)
		m = drive(t, m, tea.MouseWheelMsg{X: x + dx, Y: y, Button: b})
	}
	want := func(date string) {
		t.Helper()
		if got := val(t, m, "Мы", "прочитано"); got != date || m.err != "" {
			t.Fatalf("%q, нужно %q (%s)", got, date, m.err)
		}
	}
	// Цифра на ячейке начинает ввод с числа; «.» — к следующему блоку.
	m = tkeys(t, on(t, m, "Мы", "прочитано"), "'24.12.1990")
	if x, y := find(t, m, "December 1990"); x == 0 || y == 0 || m.shownTable().field == nil {
		t.Fatal("нет календаря")
	}
	m = tkeys(t, m, "enter")
	want("1990-12-24")
	// Esc ничего не меняет, буквы — тоже.
	m = tkeys(t, m, "enter up 'ёж_z esc")
	want("1990-12-24")
	// Щелчок по числу — сохранить; число соседнего месяца — тоже.
	m = tkeys(t, m, "enter")
	press(" 26  27  28  29  30 ", 1) // последняя неделя ноября с 1 и 2 декабря
	want("1990-11-26")
	// Колесо и стрелки листают месяцы; дата при этом прежняя.
	m = tkeys(t, m, "enter")
	wheel("Mo  Tu", 5, tea.MouseWheelDown)
	wheel("Mo  Tu", 5, tea.MouseWheelDown)
	find(t, m, "January 1991")
	wheel("Mo  Tu", 5, tea.MouseWheelUp)
	find(t, m, "December 1990")
	press("‹ ›", 0)
	find(t, m, "November 1990")
	press("‹ ›", 2)
	press("‹ ›", 2)
	find(t, m, "January 1991")
	find(t, m, "26.11.1990")
	press("Mo  Tu", 3) // мимо чисел — ничего
	if m.shownTable().field == nil {
		t.Fatal("поле закрылось")
	}
	press(" 14  15  16 ", 5)
	want("1991-01-15")
	// Щелчок по блоку выбирает его, колесо над ним — меняет.
	m = tkeys(t, m, "enter")
	press("15.01.1991", 4)
	m = tkeys(t, m, "'3")
	wheel("15.03.1991", 8, tea.MouseWheelUp)
	find(t, m, "15.03.1992")
	// Ушли щелчком мимо — сохранено.
	press("Аэлита", 0)
	want("1992-03-15")
	// Буфер: дата целиком; не дата — ошибка, поле открыто.
	m = tkeys(t, on(t, m, "Мы", "прочитано"), "enter ctrl+c")
	if c.get() != "15.03.1992" {
		t.Fatal(c.get())
	}
	c.set("5.6.2001 18:30\n")
	m = tkeys(t, m, "ctrl+v enter")
	want("2001-06-05 18:30")
	c.set("ерунда")
	m = tkeys(t, m, "enter ctrl+v")
	if m.err == "" || m.shownTable().field == nil {
		t.Fatal("вставилась не дата")
	}
	m = tkeys(t, m, "ctrl+backspace enter")
	want("")
	// Пустая: Tab и щелчок мимо ничего не пишут, Enter — сегодняшнюю.
	m = tkeys(t, m, "enter tab esc")
	want("")
	m = tkeys(t, on(t, m, "Мы", "прочитано"), "enter")
	press("Аэлита", 0)
	want("")
	m = tkeys(t, on(t, m, "Мы", "прочитано"), "enter enter")
	want(time.Now().Format("2006-01-02"))
	// Год неизвестен — просто числа месяца, 29 февраля есть.
	m = tkeys(t, m, "enter ctrl+backspace '1.2. backspace backspace backspace backspace")
	press(" 29 ", 1)
	want("--02-29")
	for range len(m.shownTable().log.undo) {
		m = tkeys(t, m, "ctrl+z")
	}
	want("")
}

// Календарь целиком на экране и под мышью то число, которое нарисовано, — в
// любом окне и у любой ячейки; ширина строк не плывёт.
func TestDatePlace(t *testing.T) {
	seen := map[string]int{}
	for _, w := range []int{70, 90, 130, 200} {
		for _, h := range []int{9, 12, 14, 18, 24, 40} {
			m := shelf(t, w, h)
			for i := range 12 {
				put(t, m.base, "Книги/Том "+string(rune('а'+i))+".md", "---\nпрочитано: 1990-12-24\n---\n")
			}
			m = drive(t, m, tableChangedMsg{base: m.base})
			for _, key := range []string{"shift+up", "ctrl+down", "shift+down"} {
				m = tkeys(t, m, "esc down "+key)
				tb := m.shownTable()
				if !tb.picked {
					continue // окно мало для таблицы
				}
				tb.moveTo(tb.row, tb.column("прочитано"))
				m = tkeys(t, m, "enter")
				l := m.layout()
				rows := dateRows(m)
				for _, r := range rows {
					if lipgloss.Width(r) != l.editW {
						t.Fatalf("%d×%d: ширина %d, нужно %d", w, h, lipgloss.Width(r), l.editW)
					}
				}
				x, y, ok := tb.datePlace(l)
				if !ok {
					seen["нет"]++
					m = tkeys(t, m, "esc")
					continue
				}
				seen["есть"]++
				fx, fy, fw := tb.cellPlace(l)
				if x < 0 || y < 0 || x+calW > l.editW || y+calH > l.h || fy >= y && fy < y+calH && fx < x+calW && fx+fw > x {
					t.Fatalf("%d×%d %s: календарь %d:%d, поле %d:%d", w, h, key, x, y, fx, fy)
				}
				for i := range calWeeks * 7 {
					cx, cy := x+1+i%7*calCellW+1, y+2+i/7
					cell, _, in := tb.calSpot(l, cx, cy)
					_, day, ok := tb.field.date.number(i)
					drawn := strings.TrimSpace(ansi.Cut(rows[cy], cx, cx+2))
					if cell != i || !in || !ok || drawn != time.Date(2000, 1, day, 0, 0, 0, 0, time.UTC).Format("2") {
						t.Fatalf("%d×%d: клетка %d → %d, число %d, нарисовано %q", w, h, i, cell, day, drawn)
					}
				}
				m = tkeys(t, m, "esc")
			}
		}
	}
	if seen["есть"] < 20 {
		t.Fatal(seen)
	}
}
