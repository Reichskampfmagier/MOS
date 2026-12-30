package main

import (
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"mos/internal/database"
)

// views — три вида: у второго условия и сортировка, у третьего — своё место.
func viewsShelf(t *testing.T, w, h int) model {
	t.Helper()
	m := shelf(t, w, h)
	put(t, m.base, "Полка.database", strings.Replace(shelfText, `"sort":[{"field":"file.name"}]}`, `"sort":[{"field":"file.name"}]},
  {"name":"reading","fields":[{"name":"автор"}],"filter":[{"field":"автор","op":"filled"},{"field":"оценка","op":">"},{"group":"any","rules":[{"field":"оценка","op":">","value":"5"},{"field":"жанр","op":"contains","value":"роман"}]}]},
  {"name":"last","fields":[{"name":"автор"},{"name":"оценка"}],"free":{"last":true}}`, 1))
	return drive(t, m, tableChangedMsg{base: m.base})
}

func topRow(m model) string { return strings.Split(ansi.Strip(m.render()), "\n")[0] }

// Виды в верхней линии: щелчок и Ctrl+Alt+↑/↓; за краем — никуда.
func TestTableViews(t *testing.T) {
	m := viewsShelf(t, 130, 14)
	if s := topRow(m); !strings.HasSuffix(s, "─ all  reading  last ─┐") {
		t.Fatal(s)
	}
	is := func(want string) {
		t.Helper()
		if got := m.shownTable().name; got != want {
			t.Fatalf("%s, нужно %s", got, want)
		}
	}
	m = tkeys(t, m, "ctrl+alt+up")
	is("all")
	m = tkeys(t, m, "ctrl+alt+down")
	is("reading")
	m = tkeys(t, m, "ctrl+alt+down ctrl+alt+down")
	is("last")
	x := ansi.StringWidth(topRow(m)[:strings.Index(topRow(m), "reading")])
	m = drive(t, m, tea.MouseClickMsg{X: x, Y: 0, Button: tea.MouseLeft})
	is("reading")
	if m.tree.tables["Полка.database"].View != "reading" {
		t.Fatal("вид не запомнен")
	}
	// Тесно: открытый виден всегда, кадр ровный.
	for w := MinW; w < 90; w += 3 {
		m.width = w
		m = drive(t, m, nil)
		if m.layout().small {
			continue
		}
		if s := topRow(m); !strings.Contains(s, "reading") || ansi.StringWidth(s) != w {
			t.Fatalf("%d: %s", w, s)
		}
	}
}

func TestTableQuery(t *testing.T) {
	m := viewsShelf(t, 130, 14)
	query := func(want string) {
		t.Helper()
		if got := tableText(m)[0]; got != want {
			t.Fatalf("%q, нужно %q", got, want)
		}
	}
	query(" from Книги 3")
	m = tkeys(t, m, "ctrl+alt+down") // недописанного условия нет
	query(" from Книги 3 › автор filled 2 › any of (2) 1")
	tb := m.shownTable()
	for w, want := range map[int]string{37: " from Книги 3 › … › any of (2) 1", 14: " from … (2) 1"} {
		if got := ansi.Strip(tb.queryLine(m.st, w)); got != want {
			t.Fatalf("%d: %q", w, got)
		}
	}
	for w := 4; w < 60; w++ {
		if n := ansi.StringWidth(tb.queryLine(m.st, w)); n > w {
			t.Fatal(w, n)
		}
	}
	tb.db.Sources = nil
	if got := ansi.Strip(tb.queryLine(m.st, 60)); !strings.HasPrefix(got, " records 3") {
		t.Fatal(got)
	}
}

// Свободное место: всем поровну, последнему или одному; выбранная руками ширина
// не меняется.
func TestTableFree(t *testing.T) {
	m := shelf(t, 160, 20)
	tb, w := m.shownTable(), m.layout().editW
	full := func() bool {
		s := tb.spans(w)
		return s[len(s)-1].x+s[len(s)-1].w == w
	}
	set := func(f database.Free, widths ...int) []int {
		t.Helper()
		db := tb.db.Clone()
		if err := db.SetFree(0, f); err != nil {
			t.Fatal(err)
		}
		for i, x := range widths {
			db.SetWidth(0, tb.fieldName(i), x)
		}
		tb.db = db
		tb.build()
		return tb.wide(w)
	}
	own := slices.Clone(tb.widths)
	all := set(database.Free{})
	for i := range all {
		if d := all[i] - own[i] - (all[1] - own[1]); d < -1 || d > 1 {
			t.Fatal("не поровну", own, all)
		}
	}
	if !full() {
		t.Fatal("место осталось")
	}
	last := set(database.Free{Last: true})
	if n := len(own) - 1; !slices.Equal(last[:n], own[:n]) || !full() {
		t.Fatal(own, last)
	}
	one := set(database.Free{Field: "оценка"}, 0, 0, 12)
	if one[2] <= 12 || one[1] != own[1] || !full() {
		t.Fatal(own, one)
	}
	if hand := set(database.Free{}, 0, 0, 12); hand[2] != 12 || !full() {
		t.Fatal(hand)
	}
	if hand := set(database.Free{}, 10, 10, 10, 10, 10, 10, 10, 10); slices.Max(hand) != 10 || full() {
		t.Fatal("все заданы руками — справа пусто", hand)
	}
}

// Кому место — в меню, внизу columns.
func TestSideFree(t *testing.T) {
	m := withMenu(t, 160, 40)
	m = tkeys(t, row(t, m, "columns"), "right")
	m = tkeys(t, row(t, m, "free"), "enter down enter")
	if f := disk(t, m).Views[0].Free; !f.Last || !strings.Contains(menuText(m), "free space          last") {
		t.Fatal(f, menuText(m))
	}
	m = tkeys(t, row(t, m, "free"), "enter down down enter") // за last — имя и столбцы
	if f := disk(t, m).Views[0].Free; f.Field != "автор" {
		t.Fatal(f)
	}
	m = tkeys(t, m, "ctrl+z ctrl+z")
	if get(t, m.base, "Полка.database") != shelfText {
		t.Fatal("отмена")
	}
}

// Курсор на заголовке: стрелкой с первой строки; столбец в меню раскрыт, пока он там.
func TestTableHead(t *testing.T) {
	m := shelf(t, 160, 30)
	m.set.HideSide = false
	head := func(col string) {
		t.Helper()
		tb := m.shownTable()
		if !tb.head || !tb.picked || tb.key != "" || tb.fieldName(tb.col) != col || !tb.side.open["c:"+col] || !tb.side.open[sideColumns] {
			t.Fatalf("%v %v %q %s %v", tb.head, tb.picked, tb.key, tb.fieldName(tb.col), tb.side.open)
		}
	}
	open := func() (out []string) {
		for k, v := range m.shownTable().side.open {
			if v && strings.HasPrefix(k, "c:") {
				out = append(out, k[2:])
			}
		}
		slices.Sort(out)
		return out
	}
	m = tkeys(t, on(t, m, "Аэлита", "автор"), "up")
	head("автор")
	m = tkeys(t, m, "right")
	head("оценка")
	if got := open(); !slices.Equal(got, []string{"оценка"}) || !strings.Contains(menuText(m), "▾ ● оценка") {
		t.Fatal(got)
	}
	before := get(t, m.base, "Полка.database")
	m = tkeys(t, m, "enter x enter ctrl+n ctrl+enter 'я up shift+up") // над строкой ничего не сделать
	if head("оценка"); get(t, m.base, "Полка.database") != before || m.shownTable().ask != "" || m.editing() != nil {
		t.Fatal("клавиша на заголовке что-то изменила")
	}
	m = tkeys(t, m, "down")
	if tb := m.shownTable(); tb.head || tb.row != 0 || tb.col != 2 || len(open()) != 0 {
		t.Fatal(tb.head, tb.row, tb.col, open())
	}
	m = tkeys(t, m, "down down shift+up") // на заголовок не заходят
	if m.shownTable().head {
		t.Fatal("shift+up")
	}
	m = tkeys(t, m, "pageup")
	if m.shownTable().head {
		t.Fatal("pgup")
	}
	// Раскрытое человеком остаётся раскрытым.
	m.shownTable().side.open["c:оценка"] = true
	m = tkeys(t, m, "up esc")
	if tb := m.shownTable(); tb.head || tb.picked || !slices.Equal(open(), []string{"оценка"}) {
		t.Fatal(tb.head, tb.picked, open())
	}
	// Щелчок по заголовку; потом нажали в меню — выделения нет, а столбец раскрыт.
	m = pullMouse(t, pullMouse(t, m, "press", headX(t, m, "статус")), "release", headX(t, m, "статус"))
	head("статус")
	m.focus = focusSide
	m = tkeys(t, m, "down")
	if tb := m.shownTable(); tb.picked || tb.head || !tb.side.open["c:статус"] || tb.side.cur != "k:статус" {
		t.Fatal(tb.picked, tb.head, tb.side.cur)
	}
	// Спрятанную панель заголовок не показывает, а новая запись с него начинается.
	m.set.HideSide, m.focus = true, focusEditor
	m = tkeys(t, on(t, m, "Аэлита", "автор"), "up")
	if m.layout().open {
		t.Fatal("панель показалась")
	}
	if m = tkeys(t, m, "ctrl+a 'Я enter"); m.shownTable().head || rowNames(m) != "Аэлита, Дюна, Мы, Я" {
		t.Fatal(rowNames(m))
	}
}

// Enter на имени — переименовать, двойной щелчок — так же; в read — ничего.
func TestTableEnterName(t *testing.T) {
	m := shelf(t, 130, 20)
	x := m.layout().editX + 6
	for _, open := range []func(){
		func() { m = tkeys(t, on(t, m, "Мы", ""), "enter") },
		func() {
			click := tea.MouseClickMsg{X: x, Y: 1 + tableHead + 2, Button: tea.MouseLeft}
			m = drive(t, drive(t, m, click), click)
		},
	} {
		open()
		if f := m.shownTable().field; f == nil || f.name != database.FileName || string(f.text) != "Мы" || !m.shownTable().picked {
			t.Fatal("имя не правится")
		}
		m = tkeys(t, m, "esc")
	}
	m.set.Write = false
	if m = tkeys(t, m, "enter"); m.editing() != nil {
		t.Fatal("read")
	}
}

// «+ add» под строками: щелчок — новая запись; в read его нет.
func TestTablePlus(t *testing.T) {
	m := shelf(t, 130, 20)
	at := 1 + tableHead + len(m.shownTable().rows)
	x := m.layout().editX + 3
	if s := tableText(m)[at-1]; !strings.HasPrefix(s, " + add") {
		t.Fatal(s)
	}
	click := tea.MouseClickMsg{X: x, Y: at, Button: tea.MouseLeft}
	m = drive(t, m, click)
	if m = tkeys(t, m, "'Новая enter"); rowNames(m) != "Аэлита, Дюна, Мы, Новая" {
		t.Fatal(rowNames(m))
	}
	m.set.Write = false
	m = drive(t, m, nil)
	click.Y++
	if m = drive(t, m, click); m.editing() != nil || strings.Contains(strings.Join(tableText(m), "\n"), "+ add") {
		t.Fatal("в read")
	}
	// Курсор на последней строке — «+ add» под ней виден и в низком окне.
	for i := range 20 {
		put(t, m.base, "Книги/Т"+string(rune('а'+i))+".md", "")
	}
	m.set.Write = true
	m = tkeys(t, drive(t, m, tableChangedMsg{base: m.base}), "down shift+down")
	if s := strings.Join(tableText(m), "\n"); !strings.Contains(s, "+ add") {
		t.Fatal(s)
	}
}

// Ячейка под курсором — чёрным по белому.
func TestTableCursorCell(t *testing.T) {
	m := on(t, shelf(t, 130, 20), "Аэлита", "автор")
	m = drive(t, m, nil)
	s := m.tableRows(m.st, m.layout())[tableHead]
	if !strings.Contains(s, m.st.List.Cursor.Underline(true).UnderlineColor(m.st.Shade(m.st.Line)).Render(m.shownTable().place("Толстой", m.shownTable().spans(m.layout().editW)[1]))) {
		t.Fatalf("%q", s)
	}
}
