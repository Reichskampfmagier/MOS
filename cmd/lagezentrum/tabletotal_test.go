package main

import (
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"magicos/internal/database"
)

// Итог выбирают в меню; он — внизу окна под своим столбцом и считается по видимым
// строкам.
func TestTableTotals(t *testing.T) {
	m := withMenu(t, 170, 40)
	low := func() string { rows := tableText(m); return rows[len(rows)-1] }
	if low() != "" {
		t.Fatal(low())
	}
	m = tkeys(t, row(t, m, "totals"), "right")
	m = tkeys(t, row(t, m, "t:оценка"), "enter down down down enter")
	m = tkeys(t, row(t, m, "t:"+database.FileName), "enter down enter")
	m = tkeys(t, row(t, m, "t:прочитано"), "enter down down enter")
	if v := disk(t, m).Views[0].Totals; v["оценка"] != database.Average || v[database.FileName] != database.Count || v["прочитано"] != database.Earliest {
		t.Fatal(v)
	}
	if s := low(); !strings.HasPrefix(s, " count  3 ") || !strings.Contains(s, " average  9 │") || !strings.Contains(s, "│ earliest ") {
		t.Fatalf("%q", s)
	}
	if s := menuText(m); !strings.Contains(s, "оценка           average") || !strings.Contains(s, "автор               none") {
		t.Fatal(s)
	}
	f := strings.Split(ansi.Strip(m.render()), "\n")
	if n := strings.Count(f[len(f)-2], "┴"); n < 5 || strings.Count(f[20], "│") < 6 { // линии столбцов — до самого низа
		t.Fatal(n, f[20])
	}
	m = tkeys(t, m, "esc")
	m = tkeys(t, on(t, m, "Мы", "оценка"), "'4 enter")
	if s := low(); !strings.Contains(s, " average  6.5 │") {
		t.Fatal(s)
	}
	m = tkeys(t, m, "ctrl+z")
	// Столбцу сменили вид — итога, что ему не подходит, нет; отмена его вернёт.
	m = tkeys(t, m, "alt+right")
	m = tkeys(t, row(t, m, "columns"), "right")
	m = tkeys(t, row(t, m, "c:оценка"), "right")
	m = tkeys(t, row(t, m, "k:оценка"), "enter up enter")
	if v := disk(t, m).Views[0].Totals; len(v) != 2 {
		t.Fatal(v)
	}
	m = tkeys(t, m, "ctrl+z")
	if v := disk(t, m).Views[0].Totals; len(v) != 3 {
		t.Fatal(v)
	}
	// Ctrl+A на итогах — ничего; низкое и узкое окно — ровное, курсор виден.
	if m = tkeys(t, row(t, m, "totals"), "ctrl+a"); m.sideInput() != nil {
		t.Fatal("добавляет")
	}
	m = tkeys(t, m, "esc")
	for w := MinW; w < 170; w += 9 {
		for _, h := range []int{MinH, 9, 14} {
			m.width, m.height = w, h
			m = tkeys(t, on(t, m, "Мы", ""), "")
			m = drive(t, m, nil)
			for i, r := range strings.Split(m.render(), "\n")[:h-1] {
				if lipgloss.Width(r) != w {
					t.Fatalf("%d×%d: строка %d шириной %d", w, h, i, lipgloss.Width(r))
				}
			}
			if s := strings.Join(tableText(m), "\n"); !strings.Contains(s, "Мы") {
				t.Fatalf("%d×%d: строки курсора не видно\n%s", w, h, s)
			}
		}
	}
}

// Единица числа — в заголовке, в ячейках её нет; стёрли — нет и в файле.
func TestTableUnit(t *testing.T) {
	m := withMenu(t, 170, 40)
	m = tkeys(t, row(t, m, "columns"), "right")
	m = tkeys(t, row(t, m, "c:оценка"), "right")
	m = tkeys(t, row(t, m, "u:оценка"), "enter 'kg enter")
	rows := tableText(m)
	if disk(t, m).UnitOf("оценка") != "kg" || !strings.Contains(rows[tableHead-2], "оценка kg │") || strings.Count(strings.Join(rows, "\n"), "kg") != 1 {
		t.Fatal(strings.Join(rows, "\n"))
	}
	if s := m.tableRows(m.st, m.layout())[tableHead-2]; !strings.Contains(s, m.st.Header.Foreground(m.st.Dim.GetForeground()).Render("kg")) {
		t.Fatalf("единица не тусклая: %q", s)
	}
	m = tkeys(t, m, "enter ctrl+backspace enter")
	if get(t, m.base, "Полка.database") != shelfText {
		t.Fatal("единица осталась")
	}
	for _, r := range m.shownTable().sideRows(true) {
		if r.key == "u:автор" {
			t.Fatal("единица у текста")
		}
	}
}
