package main

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// Alt+←/→ на заголовке двигает столбец, и имя тоже; у края — ничего, в соседнюю
// зону не уходит; отмена — Ctrl+Z.
func TestTableMoveColumn(t *testing.T) {
	m := shelf(t, 160, 20)
	is := func(want string) {
		t.Helper()
		if got := shownFields(m); got != want {
			t.Fatalf("%s\nнужно\n%s", got, want)
		}
	}
	const was = "name автор оценка куплено прочитано статус жанр folder"
	m = tkeys(t, on(t, m, "Аэлита", ""), "up alt+left")
	if is(was); m.focus != focusEditor || get(t, m.base, "Полка.database") != shelfText {
		t.Fatal("у края что-то случилось")
	}
	m = tkeys(t, m, "alt+right alt+right")
	is("автор оценка name куплено прочитано статус жанр folder")
	if tb := m.shownTable(); !tb.head || !tb.onName() || disk(t, m).Views[0].Fields[2].Name != "file.name" {
		t.Fatal("курсор ушёл или не записано")
	}
	m = tkeys(t, m, "down")
	if tb := m.shownTable(); tb.copied() != "Аэлита" {
		t.Fatal(tb.copied())
	}
	// Новая запись — по-прежнему с имени, Tab идёт дальше вправо и назад.
	m = tkeys(t, m, "ctrl+a 'Дом shift+tab '8 enter")
	if val(t, m, "Дом", "оценка") != "8" {
		t.Fatal(rowNames(m))
	}
	m = tkeys(t, m, "ctrl+z ctrl+z ctrl+z ctrl+z")
	is(was)
	if get(t, m.base, "Полка.database") != shelfText {
		t.Fatal("отмена")
	}
	m.set.Write = false // в read — в соседнюю зону, как раньше
	m = tkeys(t, on(t, m, "Аэлита", ""), "up alt+left")
	if is(was); m.focus != focusTree {
		t.Fatal("read")
	}
}

// Имя уезжает вбок вместе со всеми.
func TestTableNameScrolls(t *testing.T) {
	m := shelf(t, 70, 14)
	m = tkeys(t, m, "down end")
	if s := tableText(m)[2]; strings.Contains(s, "name") || !strings.HasPrefix(s, "‹") || !strings.Contains(s, "folder") {
		t.Fatal(s)
	}
	if m = tkeys(t, m, "home"); !strings.Contains(tableText(m)[2], "name") {
		t.Fatal(tableText(m)[2])
	}
}

func TestTableRun(t *testing.T) {
	m := shelf(t, 160, 20)
	field := func(want string) {
		t.Helper()
		got := ""
		if f := m.shownTable().field; f != nil {
			got = f.name
		}
		if got != want {
			t.Fatalf("правится %q, нужно %q", got, want)
		}
	}
	// Справа налево: правят всё равно слева. Галочка пропущена.
	m = tkeys(t, on(t, m, "Мы", "прочитано"), "shift+left shift+left shift+left enter")
	field("автор")
	m = tkeys(t, m, "'Замятин enter")
	field("оценка")
	m = tkeys(t, m, "'z enter") // не число: остаётся
	field("оценка")
	m = tkeys(t, m, "ctrl+backspace '9 enter")
	field("прочитано")
	m = tkeys(t, m, "'05 enter")
	field("")
	tb := m.shownTable()
	if val(t, m, "Мы", "автор") != "Замятин" || val(t, m, "Мы", "оценка") != "9" || val(t, m, "Мы", "прочитано") == "" || tb.run != nil || tb.fieldName(tb.col) != "прочитано" {
		t.Fatal(tb.run, tb.col)
	}
	// Esc посередине: нынешняя брошена, прежние сохранены, выделения нет.
	m = tkeys(t, on(t, m, "Мы", "автор"), "shift+right enter ctrl+backspace 'Евгений enter ctrl+backspace '1 esc")
	field("")
	if val(t, m, "Мы", "автор") != "Евгений" || val(t, m, "Мы", "оценка") != "9" || m.shownTable().run != nil {
		t.Fatal("esc")
	}
	// Другая клавиша только снимает выделение.
	m = tkeys(t, on(t, m, "Мы", "автор"), "shift+right x")
	if tb := m.shownTable(); tb.run != nil || tb.ask != "" || !tb.picked {
		t.Fatal("x")
	}
	// Имя — как остальные; у multi Enter ставит, Tab ведёт дальше.
	m = tkeys(t, on(t, m, "Мы", ""), "shift+right enter ctrl+backspace 'Мы! enter")
	field("автор")
	m = tkeys(t, m, "esc")
	if rowNames(m) != "Аэлита, Дюна, Мы!" {
		t.Fatal(rowNames(m))
	}
	m = tkeys(t, on(t, m, "Аэлита", "статус"), "shift+right enter down enter")
	field("жанр")
	m = tkeys(t, m, "enter")
	field("жанр")
	m = tkeys(t, m, "tab")
	field("")
	if val(t, m, "Аэлита", "статус") != "хочу" || val(t, m, "Аэлита", "жанр") != "роман" {
		t.Fatal(val(t, m, "Аэлита", "статус"), val(t, m, "Аэлита", "жанр"))
	}
}

// Мышью: нажали и потянули по строке.
func TestTableRunMouse(t *testing.T) {
	m := shelf(t, 160, 20)
	y := 1 + tableHead
	at := func(field string) tea.Mouse { return tea.Mouse{X: headX(t, m, field), Y: y, Button: tea.MouseLeft} }
	m = drive(t, m, tea.MouseClickMsg(at("автор")))
	m = drive(t, m, tea.MouseMotionMsg(at("куплено")))
	to := at("оценка")
	to.Y += 2 // с чужой строки — та же
	m = drive(t, m, tea.MouseMotionMsg(to))
	m = drive(t, m, tea.MouseReleaseMsg(to))
	if r := m.shownTable().run; r == nil || strings.Join(r.fields, " ") != "автор оценка" || m.shownTable().row != 0 {
		t.Fatal(r)
	}
	if s := ansi.Strip(m.render()); !strings.Contains(s, "enter edit all") {
		t.Fatal(s)
	}
	m = tkeys(t, m, "enter")
	if f := m.shownTable().field; f == nil || f.name != "автор" {
		t.Fatal("enter")
	}
	m = tkeys(t, m, "esc")
	m = drive(t, m, tea.MouseClickMsg(at("статус")))
	m = drive(t, m, tea.MouseReleaseMsg(at("статус")))
	m = drive(t, m, tea.MouseMotionMsg(at("автор")))
	if m.shownTable().run != nil {
		t.Fatal("кнопка отпущена, а выделяется")
	}
}
