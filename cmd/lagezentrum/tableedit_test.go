package main

import (
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"mos/internal/database"
)

// shelfText — база на все виды столбцов: две записи и папка заметок.
const shelfText = `{
"version": 1,
"columns": [
  {"name":"автор","kind":"text"},
  {"name":"оценка","kind":"number"},
  {"name":"куплено","kind":"check"},
  {"name":"прочитано","kind":"date"},
  {"name":"статус","kind":"choice","options":["хочу","читаю","готово"]},
  {"name":"жанр","kind":"multi"}
],
"sources": [
  {"folder":"Книги"}
],
"views": [
  {"name":"all","fields":[{"name":"автор"},{"name":"оценка"},{"name":"куплено"},{"name":"прочитано"},{"name":"статус"},{"name":"жанр"},{"name":"file.folder"}],"sort":[{"field":"file.name"}]}
],
"records": [
  {"id":"1","name":"Аэлита","values":{"автор":"Толстой"}},
  {"id":"2","name":"Мы","values":{"жанр":"роман"}}
]
}
`

const dune = "---\nавтор: Герберт # Фрэнк\nоценка: 9\nсложное:\n  а: 1\n---\nТекст заметки\n"

// shelf — таблица из shelfText с Дюной в write, без Neovim.
func shelf(t *testing.T, w, h int) model {
	t.Helper()
	b := treeBase(t)
	put(t, b, "Полка.database", shelfText)
	put(t, b, "Книги/Дюна.md", dune)
	m := treeModel(t, b)
	m.width, m.height, m.open, m.focus, m.set.Write = w, h, true, focusEditor, true
	m.set.HideSide = true  // меню — side_test.go
	m.setup.ticking = true // без тиков мигания: каждый — ожидание
	m.tabs, m.nums = []string{"Полка.database"}, []int{1}
	m = drive(t, m, nil)
	if tb := m.shownTable(); tb.picked {
		t.Fatal("у открытой таблицы уже выбрана ячейка")
	} else if len(tb.rows) > 0 {
		tb.pick(0, 0) // без выделения — TestTableUnpick
	}
	return m
}

func put(t testing.TB, base, p, text string) {
	t.Helper()
	full := filepath.Join(base, p)
	if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func get(t testing.TB, base, p string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(base, p))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// tkeys — клавиши в таблицу через пробел: «down», «'текст_с_пробелом».
func tkeys(t *testing.T, m model, keys string) model {
	t.Helper()
	for _, k := range strings.Fields(keys) {
		switch s, ok := strings.CutPrefix(k, "'"); {
		case ok:
			for _, c := range txt(strings.ReplaceAll(s, "_", " ")) {
				m = drive(t, m, c)
			}
		case k == "tab":
			m = drive(t, m, tea.KeyPressMsg{Code: tea.KeyTab})
		case k == "shift+tab":
			m = drive(t, m, tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift})
		default:
			m = drive(t, m, keyed(k))
		}
	}
	return m
}

// on — курсор на ячейку: имя строки и столбец.
func on(t *testing.T, m model, row, col string) model {
	t.Helper()
	tb := m.shownTable()
	for i, r := range tb.rows {
		if r.Name == row {
			c := tb.column(col)
			if col == "" {
				c = 0
			}
			tb.pick(i, c)
			return m
		}
	}
	t.Fatalf("нет строки %q: %s", row, rowNames(m))
	return m
}

// val — значение ячейки на экране и в файле: они обязаны совпасть.
func val(t *testing.T, m model, row, col string) string {
	t.Helper()
	db, err := database.Parse(get(t, m.base, "Полка.database"))
	if err != nil {
		t.Fatal(err)
	}
	disk := "нет строки"
	for _, r := range db.Records {
		if r.Name == row {
			disk = r.Values[col].String()
		}
	}
	if data, err := os.ReadFile(filepath.Join(m.base, "Книги", row+".md")); err == nil {
		v, _ := database.ReadProps(string(data)).Get(col)
		disk = v.String()
	}
	seen := "нет строки"
	for _, r := range m.shownTable().rows {
		if r.Name == row {
			seen = r.Values[col].String()
		}
	}
	if seen != disk {
		t.Fatalf("%s, %s: на экране %q, на диске %q", row, col, seen, disk)
	}
	return seen
}

func TestTableEditCells(t *testing.T) {
	m := shelf(t, 130, 14)
	if got := rowNames(m); got != "Аэлита, Дюна, Мы" {
		t.Fatal(got)
	}
	want := func(row, col, v, err string) {
		t.Helper()
		if got := val(t, m, row, col); got != v || m.err != err {
			t.Fatalf("%s, %s: %q, нужно %q; ошибка %q, нужна %q", row, col, got, v, m.err, err)
		}
	}
	for _, row := range []string{"Аэлита", "Дюна"} { // запись и заметка — одинаково
		m = tkeys(t, on(t, m, row, "автор"), "enter ctrl+backspace 'Лев_Толстой enter")
		want(row, "автор", "Лев Толстой", "")
		m = tkeys(t, m, "enter '! esc")
		want(row, "автор", "Лев Толстой", "")
		m = tkeys(t, on(t, m, row, "оценка"), "'5,5 enter") // буква на значении заменяет старое
		want(row, "оценка", "5.5", "")
		m = tkeys(t, m, "'много enter")
		if m.editing() == nil || m.err != "not a number" {
			t.Fatal("поле закрылось или ошибки нет:", m.err)
		}
		m = tkeys(t, m, "backspace")
		if m.err != "" {
			t.Fatal("ошибка осталась, хотя уже правят")
		}
		m = tkeys(t, m, "ctrl+backspace enter") // пустое — значения нет
		want(row, "оценка", "", "")
		m = tkeys(t, on(t, m, row, "куплено"), "enter")
		want(row, "куплено", "true", "")
		m = tkeys(t, m, "enter")
		want(row, "куплено", "false", "")
		m = tkeys(t, on(t, m, row, "прочитано"), "'24.12. backspace backspace backspace backspace enter") // год стёрт
		want(row, "прочитано", "--12-24", "")
		m = tkeys(t, m, "enter end '1990 enter")
		want(row, "прочитано", "1990-12-24", "")
	}
	// В заметке не тронуто остальное, и комментарий на месте.
	text := get(t, m.base, "Книги/Дюна.md")
	for _, s := range []string{"автор: Лев Толстой # Фрэнк\n", "сложное:\n  а: 1\n", "---\nТекст заметки\n"} {
		if !strings.Contains(text, s) {
			t.Fatalf("нет %q в\n%s", s, text)
		}
	}
	// Папка файла не правится.
	m = tkeys(t, on(t, m, "Дюна", "file.folder"), "enter 'z")
	if m.editing() != nil {
		t.Fatal("папка правится")
	}
	// Ничего не изменилось — нечего и писать.
	n := len(m.shownTable().log.undo)
	m = tkeys(t, on(t, m, "Дюна", "автор"), "enter enter")
	if len(m.shownTable().log.undo) != n {
		t.Fatal("пустая правка попала в историю")
	}
}

// Непонятое свойство не трогается.
func TestTableEditLocked(t *testing.T) {
	m := shelf(t, 130, 14)
	put(t, m.base, "Книги/Дюна.md", "---\nавтор:\n  имя: Фрэнк\n---\n")
	m = drive(t, m, tableChangedMsg{base: m.base})
	for _, k := range []string{"enter", "'я"} {
		m.err = ""
		m = tkeys(t, on(t, m, "Дюна", "автор"), k)
		if m.editing() != nil || m.err != errInTheNote.Error() {
			t.Fatal(k, m.err)
		}
	}
}

func TestTableTab(t *testing.T) {
	m := shelf(t, 130, 14)
	m = tkeys(t, m, "ctrl+a 'Дом tab 'Маркс tab '10 tab")
	if tb := m.shownTable(); tb.field != nil || tb.fields[tb.col].Name != "куплено" {
		t.Fatal("tab не остановился на галочке")
	}
	if val(t, m, "Дом", "автор") != "Маркс" || val(t, m, "Дом", "оценка") != "10" {
		t.Fatal("tab не сохранил")
	}
	m = tkeys(t, on(t, m, "Дом", "жанр"), "enter 'роман tab") // последний: сведения о файле пропущены
	if val(t, m, "Дом", "жанр") != "роман" || m.editing() != nil {
		t.Fatal("последний столбец")
	}
	m = tkeys(t, on(t, m, "Дом", "оценка"), "enter 'x shift+tab")
	if m.editing() == nil || m.shownTable().field.name != "оценка" {
		t.Fatal("tab ушёл с неподходящим значением")
	}
	m = tkeys(t, m, "esc enter shift+tab")
	if f := m.shownTable().field; f == nil || f.name != "автор" || string(f.text) != "Маркс" {
		t.Fatal("shift+tab")
	}
}

func TestTableNewRow(t *testing.T) {
	m := shelf(t, 130, 11)
	m = tkeys(t, m, "ctrl+a")
	if s := strings.Join(tableText(m), "\n"); !strings.Contains(s, "▏") {
		t.Fatalf("поля не видно:\n%s", s)
	}
	if rows := tableText(m); strings.Count(rows[tableHead+3], "│") == 0 {
		t.Fatalf("линии столбцов обрываются на новой записи:\n%s", strings.Join(rows, "\n"))
	}
	m = tkeys(t, m, "enter")
	if rowNames(m) != "Аэлита, Дюна, Мы" || m.shownTable().row != 0 {
		t.Fatal("пустое имя создало запись или сдвинуло курсор")
	}
	// Фильтр «статус — читаю» заполняется сам, а строка, что не подходит, видна.
	text := strings.Replace(shelfText, `"sort":`, `"filter":[{"field":"статус","op":"is","value":"читаю"},{"field":"оценка","op":">","value":"5"}],"sort":`, 1)
	put(t, m.base, "Полка.database", text)
	m = drive(t, m, tableChangedMsg{base: m.base})
	if len(m.shownTable().rows) != 0 {
		t.Fatal(rowNames(m))
	}
	m = tkeys(t, m, "ctrl+a 'Дом enter")
	if rowNames(m) != "Дом" || val(t, m, "Дом", "статус") != "читаю" {
		t.Fatal(rowNames(m))
	}
	m = drive(t, m, tableChangedMsg{base: m.base})
	if rowNames(m) != "Дом" {
		t.Fatal("новая запись пропала после перечитывания")
	}
	m = tkeys(t, m, "ctrl+z")
	if rowNames(m) != "" || get(t, m.base, "Полка.database") != text {
		t.Fatal("отмена новой записи")
	}
	m = tkeys(t, m, "ctrl+shift+z")
	if rowNames(m) != "Дом" {
		t.Fatal("возврат новой записи:", rowNames(m), m.err)
	}
}

func TestTableNames(t *testing.T) {
	m := shelf(t, 130, 14)
	b := m.base
	put(t, b, "Книги/Дюна.md.layers/слой.md", "слой\n")
	m.tabs, m.nums = append(m.tabs, "Книги/Дюна.md"), []int{1, 2}

	m = tkeys(t, on(t, m, "Мы", "автор"), "ctrl+n ctrl+backspace 'Они enter")
	if rowNames(m) != "Аэлита, Дюна, Они" || m.shownTable().rows[m.shownTable().row].Name != "Они" {
		t.Fatal(rowNames(m))
	}
	put(t, b, "Книги/Занято.md", "")
	m = drive(t, m, tableChangedMsg{base: b})
	m = tkeys(t, on(t, m, "Дюна", ""), "ctrl+n ctrl+backspace 'Занято enter")
	if m.editing() == nil || m.err != errExists.Error() {
		t.Fatal("занятое имя:", m.err)
	}
	m = tkeys(t, m, "ctrl+backspace 'Арракис enter")
	if rowNames(m) != "Арракис, Аэлита, Занято, Они" || m.shownTable().row != 0 || m.tabs[1] != "Книги/Арракис.md" {
		t.Fatal(rowNames(m), m.shownTable().row, m.tabs, m.err)
	}
	if get(t, b, "Книги/Арракис.md") != dune || get(t, b, "Книги/Арракис.md.layers/слой.md") != "слой\n" {
		t.Fatal("заметка или слой")
	}
	m = tkeys(t, on(t, m, "Арракис", "оценка"), "'7 enter")

	// Удаление: вопрос, повтор клавиши ничего не меняет, другая — снимает.
	m = tkeys(t, m, "x x")
	if s := strings.Join(tableText(m), "\n"); !strings.Contains(s, "delete file?") {
		t.Fatal(s)
	}
	m = tkeys(t, m, "down")
	if m.editing() != nil {
		t.Fatal("x начал набор")
	}
	if m.shownTable().ask != "" || m.shownTable().row != 0 {
		t.Fatal("вопрос не снят или курсор ушёл")
	}
	m = tkeys(t, m, "x enter")
	if rowNames(m) != "Аэлита, Занято, Они" || len(m.tabs) != 1 {
		t.Fatal(rowNames(m), m.tabs, m.err)
	}
	m = tkeys(t, on(t, m, "Они", ""), "x enter")
	if rowNames(m) != "Аэлита, Занято" {
		t.Fatal(rowNames(m))
	}
	// Всё назад, по одному: запись, файл из корзины, оценка, имя файла, имя.
	for _, want := range []string{"Аэлита, Занято, Они", "Арракис, Аэлита, Занято, Они", "Арракис, Аэлита, Занято, Они", "Аэлита, Дюна, Занято, Они", "Аэлита, Дюна, Занято, Мы"} {
		if m = tkeys(t, m, "ctrl+z"); rowNames(m) != want || m.err != "" {
			t.Fatalf("%s, нужно %s; %s", rowNames(m), want, m.err)
		}
	}
	if get(t, b, "Книги/Дюна.md") != dune || get(t, b, "Книги/Дюна.md.layers/слой.md") != "слой\n" || get(t, b, "Полка.database") != shelfText {
		t.Fatal("после отмены не то, что было")
	}
	if m = tkeys(t, m, "ctrl+z"); m.err != errNothingToUndo.Error() {
		t.Fatal(m.err)
	}
	if n := journalLen(b); n != 0 {
		t.Fatal("в журнале дерева осталось", n)
	}
	for range 5 {
		if m = tkeys(t, m, "ctrl+shift+z"); m.err != "" {
			t.Fatal(m.err)
		}
	}
	if rowNames(m) != "Аэлита, Занято" || journalLen(b) != 2 {
		t.Fatal(rowNames(m), journalLen(b))
	}
	m = tkeys(t, m, "ctrl+z ctrl+z")
	if rowNames(m) != "Арракис, Аэлита, Занято, Они" || val(t, m, "Арракис", "оценка") != "7" {
		t.Fatal(rowNames(m), m.err)
	}
}

func TestTablePick(t *testing.T) {
	m := shelf(t, 130, 20)
	for _, row := range []string{"Аэлита", "Дюна"} {
		m = tkeys(t, on(t, m, row, "статус"), "enter down down enter")
		if val(t, m, row, "статус") != "читаю" || m.editing() != nil {
			t.Fatal(row, val(t, m, row, "статус"))
		}
		m = tkeys(t, m, "enter enter") // открылся на нынешнем
		if val(t, m, row, "статус") != "читаю" {
			t.Fatal("список открылся не на нынешнем")
		}
		m = tkeys(t, m, "'гот enter")
		if val(t, m, row, "статус") != "готово" {
			t.Fatal("набранное не сузило список")
		}
		m = tkeys(t, m, "enter up up up enter") // none — последняя
		m = tkeys(t, m, "enter up enter")
		if v := val(t, m, row, "статус"); v != "" && v != "готово" {
			t.Fatal(v)
		}
		m = tkeys(t, m, "'бросил enter")
		if val(t, m, row, "статус") != "бросил" || !strings.Contains(get(t, m.base, "Полка.database"), `"готово","бросил"]`) {
			t.Fatal("новый вариант", m.err)
		}
		// Одна отмена — и значение, и вариант.
		m = tkeys(t, m, "ctrl+z")
		if val(t, m, row, "статус") == "бросил" || strings.Contains(get(t, m.base, "Полка.database"), "бросил") {
			t.Fatal("отмена нового варианта")
		}

		m = tkeys(t, on(t, m, row, "жанр"), "enter 'роман enter 'утопия enter")
		if val(t, m, row, "жанр") != "роман, утопия" || m.editing() == nil {
			t.Fatal(val(t, m, row, "жанр"), m.err)
		}
		m = tkeys(t, m, "'роман enter esc") // снять
		if val(t, m, row, "жанр") != "утопия" || m.editing() != nil {
			t.Fatal(val(t, m, row, "жанр"))
		}
		m = tkeys(t, m, "ctrl+z ctrl+z ctrl+z")
	}
	if get(t, m.base, "Книги/Дюна.md") == dune {
		t.Fatal("статус не должен был отмениться")
	}
	m = tkeys(t, on(t, m, "Аэлита", "статус"), "enter 'хочу")
	if n := len(m.shownTable().field.items(m.shownTable().valueOf(m.shownTable().field))); n != 1 {
		t.Fatal("лишний вариант: ", n)
	}
}

func TestTableClipboard(t *testing.T) {
	c := fakeClip(t)
	m := shelf(t, 130, 14)
	m = tkeys(t, on(t, m, "Дюна", "автор"), "ctrl+c")
	if c.get() != "Герберт" {
		t.Fatal(c.get())
	}
	m = tkeys(t, on(t, m, "Мы", "автор"), "ctrl+v")
	if val(t, m, "Мы", "автор") != "Герберт" {
		t.Fatal(val(t, m, "Мы", "автор"))
	}
	m = tkeys(t, on(t, m, "Мы", "оценка"), "ctrl+v")
	if m.err != "not a number" || val(t, m, "Мы", "оценка") != "" {
		t.Fatal(m.err)
	}
	c.set("24.12.1990\n")
	m = tkeys(t, on(t, m, "Мы", "прочитано"), "ctrl+v ctrl+c")
	if val(t, m, "Мы", "прочитано") != "1990-12-24" || c.get() != "24-12-1990" {
		t.Fatal(val(t, m, "Мы", "прочитано"), c.get())
	}
	c.set("роман, поэма\nдрама")
	m = tkeys(t, on(t, m, "Дюна", "жанр"), "ctrl+v")
	if val(t, m, "Дюна", "жанр") != "роман, поэма, драма" {
		t.Fatal(val(t, m, "Дюна", "жанр"))
	}
	// В поле — у каретки; вставка самого терминала — так же.
	m = tkeys(t, on(t, m, "Мы", "автор"), "enter home")
	c.set("Фр.\n")
	m = tkeys(t, m, "ctrl+v")
	m = drive(t, m, tea.PasteMsg{Content: " "})
	m = drive(t, m, tea.PasteMsg{Content: "Х."})
	m = tkeys(t, m, "enter")
	if val(t, m, "Мы", "автор") != "Фр.Х.Герберт" {
		t.Fatal(val(t, m, "Мы", "автор"))
	}
	m = tkeys(t, on(t, m, "Мы", ""), "ctrl+v") // имя вставкой не меняется
	if rowNames(m) != "Аэлита, Дюна, Мы" {
		t.Fatal(rowNames(m))
	}
}

// В read таблица только показывает.
func TestTableReadOnly(t *testing.T) {
	c := fakeClip(t)
	c.set("чужое")
	m := shelf(t, 130, 14)
	m.set.Write = false
	m = tkeys(t, on(t, m, "Дюна", "автор"), "enter 'x ctrl+a ctrl+n alt+x enter ctrl+v ctrl+z tab")
	x := m.layout().editX
	m = drive(t, m, tea.MouseClickMsg{X: x + m.shownTable().spans(100)[0].w, Y: 3, Button: tea.MouseLeft})
	m = drive(t, m, tea.PasteMsg{Content: "x"})
	if m.editing() != nil || m.shownTable().ask != "" || m.shownTable().drag != 0 || get(t, m.base, "Полка.database") != shelfText || get(t, m.base, "Книги/Дюна.md") != dune {
		t.Fatal("в read таблица изменилась")
	}
	m = tkeys(t, on(t, m, "Дюна", "автор"), "ctrl+c")
	if c.get() != "Герберт" {
		t.Fatal(c.get())
	}
}

// Уход из ячейки сохраняет набранное; неподходящее не пускает.
func TestTableLeaveCell(t *testing.T) {
	m := shelf(t, 130, 14)
	m = tkeys(t, on(t, m, "Мы", "автор"), "'Замятин alt+left")
	if val(t, m, "Мы", "автор") != "Замятин" || m.focus != focusTree || m.editing() != nil {
		t.Fatal("alt+left", m.focus)
	}
	m.focus = focusEditor
	m = tkeys(t, on(t, m, "Мы", "оценка"), "'z alt+left")
	if m.focus != focusEditor || m.editing() == nil || m.err == "" {
		t.Fatal("ушёл с неподходящим")
	}
	// Мышь над деревом фокус не уводит; щелчок в другую ячейку сохраняет.
	m = tkeys(t, m, "ctrl+backspace '7")
	m = drive(t, m, tea.MouseMotionMsg{X: 3, Y: 3})
	if m.focus != focusEditor {
		t.Fatal("мышь увела фокус")
	}
	x := m.layout().editX
	m = drive(t, m, tea.MouseClickMsg{X: x + 2, Y: 1 + tableHead, Button: tea.MouseLeft})
	if val(t, m, "Мы", "оценка") != "7" || m.shownTable().row != 0 || m.shownTable().col != 0 {
		t.Fatal("щелчок")
	}
	// Щелчок по строке списка выбирает её.
	m = tkeys(t, on(t, m, "Мы", "статус"), "enter")
	_, bx, by, _ := m.pickBox(m.st, m.shownTable(), m.layout())
	m = drive(t, m, tea.MouseClickMsg{X: x + bx + 3, Y: 1 + by + 3, Button: tea.MouseLeft})
	if val(t, m, "Мы", "статус") != "читаю" {
		t.Fatal(val(t, m, "Мы", "статус"))
	}
	// Двойной клик по значению — править.
	tb := m.shownTable()
	tb.moveTo(0, 0)
	at := tea.MouseClickMsg{X: x + tb.spans(97)[1].x + 2, Y: 1 + tableHead + 1, Button: tea.MouseLeft}
	m = drive(t, drive(t, m, at), at)
	if m.editing() == nil || tb.field.name != "автор" {
		t.Fatal("двойной клик")
	}
	// Строку убрали снаружи, пока её правят.
	os.Remove(filepath.Join(m.base, "Книги/Дюна.md"))
	m = drive(t, m, tableChangedMsg{base: m.base})
	if m.editing() != nil {
		t.Fatal("поле без строки")
	}
}

func TestTableWidth(t *testing.T) {
	m := shelf(t, 130, 14)
	x := m.layout().editX
	pull := func(col, d int) {
		s := m.shownTable().spans(m.layout().editW)[col]
		edge := x + s.x + s.w
		m = drive(t, m, tea.MouseClickMsg{X: edge, Y: 4, Button: tea.MouseLeft})
		if m.shownTable().drag != col+1 {
			t.Fatalf("граница %d не взялась", col)
		}
		m = drive(t, m, tea.MouseMotionMsg{X: edge + d, Y: 4, Button: tea.MouseLeft})
		m = drive(t, m, tea.MouseReleaseMsg{X: edge + d, Y: 4, Button: tea.MouseLeft})
	}
	wide := func() []int { return m.shownTable().wide(m.layout().editW) }
	first := wide()
	pull(1, 0)
	if get(t, m.base, "Полка.database") != shelfText {
		t.Fatal("щелчок по границе что-то записал")
	}
	for col, d := range []int{4, 5} { // остальные делят, что осталось
		at := wide()
		if pull(col, d); wide()[col] != at[col]+d {
			t.Fatal(at, wide())
		}
	}
	if pull(2, -50); wide()[2] != ColMin {
		t.Fatal(wide())
	}
	if s := get(t, m.base, "Полка.database"); !strings.Contains(s, `"nameWidth":`) || !strings.Contains(s, fmt.Sprintf(`{"name":"автор","width":%d}`, wide()[1])) {
		t.Fatal(s)
	}
	m = tkeys(t, m, "ctrl+z ctrl+z ctrl+z")
	if get(t, m.base, "Полка.database") != shelfText || fmt.Sprint(wide()) != fmt.Sprint(first) {
		t.Fatal("отмена ширины")
	}
}

// Файл изменили снаружи: правка ложится на свежее, а отмена чужого не трогает.
func TestTableOutside(t *testing.T) {
	m := shelf(t, 130, 14)
	b := m.base
	other := strings.Replace(shelfText, "Толстой", "А. Толстой", 1)
	put(t, b, "Полка.database", other) // таблица об этом ещё не знает
	m = tkeys(t, on(t, m, "Мы", "автор"), "'Замятин enter")
	if val(t, m, "Мы", "автор") != "Замятин" || val(t, m, "Аэлита", "автор") != "А. Толстой" {
		t.Fatal("чужая правка затёрта")
	}
	put(t, b, "Полка.database", get(t, b, "Полка.database")+"\n")
	now := get(t, b, "Полка.database")
	m = tkeys(t, m, "ctrl+z")
	if !strings.Contains(m.err, errChanged.Error()) || get(t, b, "Полка.database") != now {
		t.Fatal("отмена поверх чужого:", m.err)
	}
	// У заметки дописали текст — свойство всё равно отменяется; изменили само
	// свойство — нет.
	m = tkeys(t, on(t, m, "Дюна", "оценка"), "'3 enter")
	put(t, b, "Книги/Дюна.md", get(t, b, "Книги/Дюна.md")+"ещё\n")
	m = tkeys(t, m, "ctrl+z")
	if got := get(t, b, "Книги/Дюна.md"); got != dune+"ещё\n" {
		t.Fatal(got, m.err)
	}
	m = tkeys(t, m, "ctrl+shift+z")
	if val(t, m, "Дюна", "оценка") != "3" {
		t.Fatal(m.err)
	}
	put(t, b, "Книги/Дюна.md", strings.Replace(get(t, b, "Книги/Дюна.md"), "оценка: 3", "оценка: 4", 1))
	m = tkeys(t, m, "ctrl+z")
	if !strings.Contains(m.err, errChanged.Error()) || val(t, m, "Дюна", "оценка") != "4" {
		t.Fatal(m.err)
	}
	// Записать не вышло — на экране то, что на диске.
	os.Remove(filepath.Join(b, "Книги/Дюна.md"))
	m = tkeys(t, on(t, m, "Дюна", "оценка"), "'5 enter")
	if m.err == "" || rowNames(m) != "Аэлита, Мы" {
		t.Fatal(m.err, rowNames(m))
	}
	// Базу закрыли — ничего не создаётся.
	os.Rename(filepath.Join(b, MarkerDir), filepath.Join(b, "прочь"))
	if err := writeIn(b, "Полка.database", "x"); err != errBaseShut {
		t.Fatal(err)
	}
	os.Rename(filepath.Join(b, "прочь"), filepath.Join(b, MarkerDir))
	out := filepath.Join(t.TempDir(), "чужой.md")
	os.WriteFile(out, []byte("чужое"), 0o600)
	os.Symlink(out, filepath.Join(b, "ссылка.md"))
	if err := writeIn(b, "ссылка.md", "x"); err == nil {
		t.Fatal("запись по ссылке из базы")
	}
	left, _ := filepath.Glob(filepath.Join(b, ".lagezentrum-*"))
	if len(left) != 0 {
		t.Fatal("остались временные файлы", left)
	}
}

// Поле, список и вопрос в окне любого размера: кадр ровный, поле видно.
func TestTableFieldSizes(t *testing.T) {
	for w := MinW; w < 150; w += 9 {
		for _, h := range []int{MinH, 9, 14} {
			for _, keys := range []string{"ctrl+a 'очень_длинное_имя_новой_записи,_длиннее_столбца", "ctrl+n", "x",
				"right 'текст_длиннее_этой_узкой_ячейки_и_даже_окна,_в_котором_она_стоит", "right right right right right enter", "right right right right right right 'нов", "end left left down down enter"} {
				m := tkeys(t, shelf(t, w, h), keys)
				rows := strings.Split(m.render(), "\n")
				for i, r := range rows[:h-1] {
					if lipgloss.Width(r) != w {
						t.Fatalf("%d×%d, %s: строка %d шириной %d", w, h, keys, i, lipgloss.Width(r))
					}
				}
				s := ansi.Strip(strings.Join(rows, "\n"))
				if m.editing() != nil && !strings.Contains(s, "▏") || strings.HasPrefix(keys, "x") && !strings.Contains(s, "delete") {
					t.Fatalf("%d×%d, %s: не видно\n%s", w, h, keys, s)
				}
			}
		}
	}
}

// Отпечаток правки: туда, обратно и снова — байт в байт.
func TestTextEdit(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	word := func() string {
		s := ""
		for range r.IntN(12) {
			s += string([]rune("аб\nв")[r.IntN(4)])
		}
		return s
	}
	for range 5000 {
		a, b := word(), word()
		e := diff("x", a, b)
		got, err := e.apply(a)
		back, err2 := e.back().apply(b)
		if err != nil || err2 != nil || got != b || back != a {
			t.Fatalf("%q → %q: %q %q", a, b, got, back)
		}
		if _, err := e.apply(a + "!"); err != errChanged {
			t.Fatal("чужой текст принят")
		}
	}
}

// Настоящий Neovim: заметка открыта и не сохранена, её свойство меняют в таблице.
func TestTableEditNvim(t *testing.T) {
	lv := newSplit(t, 130, 20)
	b := lv.m.base
	put(t, b, "Полка.database", shelfText)
	put(t, b, "Книги/Дюна.md", dune)
	lv.update(readTree(b, "", "Книги")())
	lv.write()
	lv.pick("Полка.database", enterKey)
	idle := func(m model) bool { t := m.shownTable(); return t != nil && t.ready && t.pending == 0 && !m.load.busy }
	lv.pump("таблица", idle)
	on(t, lv.m, "Дюна", "")
	lv.typ(ctrlEnter)
	lv.pump("заметка", tabsAre("Книги/Дюна.md", "Полка.database", "Книги/Дюна.md"))
	lv.settle()
	lv.press("ctrl+a right 'ещё_строка")
	if !strings.HasSuffix(lv.buf(), "ещё строка") {
		t.Fatal(lv.buf())
	}
	lv.typ(ctrlDigit('1'))
	lv.pump("таблица", idle)
	on(t, lv.m, "Дюна", "оценка")
	lv.typ(append(txt("5"), enterKey)...)
	lv.typ(keyed("right"), enterKey) // следом, не дожидаясь
	lv.pump("записано", func(m model) bool { return idle(m) && fileHasText(b, "Книги/Дюна.md", "куплено: true") })
	text := get(t, b, "Книги/Дюна.md")
	if !strings.Contains(text, "оценка: 5\n") || !strings.Contains(text, "ещё строка") {
		t.Fatal(text)
	}
	lv.typ(ctrlDigit('2'))
	lv.pump("заметка", func(m model) bool { return m.file == "Книги/Дюна.md" })
	lv.settle()
	if got := lv.buf(); got != strings.TrimSuffix(text, "\n") || lv.m.inConflict() {
		t.Fatalf("в редакторе не то, что на диске (%v):\n%s\n—\n%s", lv.m.inConflict(), got, text)
	}
	lv.wait(1200 * time.Millisecond) // проверка файлов раз в секунду
	if lv.m.inConflict() {
		t.Fatal("правка таблицы стала конфликтом")
	}
	lv.press("'!")
	if !strings.HasSuffix(lv.buf(), "ещё строка!") {
		t.Fatalf("курсор в заметке сбился:\n%s", lv.buf())
	}
	lv.typ(ctrlDigit('1'))
	lv.pump("таблица", idle)

	// Имя: буфер и вкладка — следом; отмены — тоже через Neovim.
	on(t, lv.m, "Дюна", "")
	lv.typ(keyed("ctrl+n"), keyed("ctrl+backspace"))
	lv.typ(append(txt("Арракис"), enterKey)...)
	lv.pump("имя", func(m model) bool { return idle(m) && m.tabs[1] == "Книги/Арракис.md" })
	lv.typ(keyed("ctrl+z"), keyed("ctrl+z"), keyed("ctrl+z"))
	lv.pump("отмены", func(m model) bool {
		return idle(m) && m.tabs[1] == "Книги/Дюна.md" && fileHasText(b, "Книги/Дюна.md", "оценка: 9")
	})
	if text = get(t, b, "Книги/Дюна.md"); strings.Contains(text, "куплено") || !strings.Contains(text, "ещё строка") || !strings.Contains(text, "!") {
		t.Fatal(text)
	}
	lv.typ(ctrlDigit('2'))
	lv.pump("заметка", func(m model) bool { return m.file == "Книги/Дюна.md" })
	if got := lv.buf(); got != strings.TrimSuffix(text, "\n") {
		t.Fatal(got)
	}

	// Конфликт у заметки — таблица её не трогает.
	lv.press("'?")
	put(t, b, "Книги/Дюна.md", "---\nоценка: 1\n---\nчужое\n")
	lv.pump("конфликт", func(m model) bool { return m.inConflict() })
	lv.typ(ctrlDigit('1'))
	lv.pump("таблица", idle)
	on(t, lv.m, "Дюна", "оценка")
	lv.typ(append(txt("8"), enterKey)...)
	lv.pump("отказ", func(m model) bool { return idle(m) && strings.Contains(m.err, errUnsaved.Error()) })
	if !fileHasText(b, "Книги/Дюна.md", "оценка: 1\n") {
		t.Fatal("записано поверх конфликта")
	}
	lv.pump("как на диске", func(m model) bool { return idle(m) && rowValue(m, "Дюна", "оценка") == "1" })

	// Выход сразу после правки: запись дожидается.
	on(t, lv.m, "Мы", "автор")
	lv.typ(append(txt("Замятин"), keyed("ctrl+q"))...)
	lv.m.jobs.wait(QuitWait)
	if !fileHasText(b, "Полка.database", "Замятин") {
		t.Fatal("правка потерялась при выходе")
	}
}

// Заметка с переводами строк Windows, открытая в Neovim.
func TestTableEditCRLF(t *testing.T) {
	lv := newSplit(t, 130, 20)
	b := lv.m.base
	put(t, b, "Полка.database", shelfText)
	put(t, b, "Книги/Дюна.md", "---\r\nоценка: 9\r\n---\r\nтекст\r\n")
	lv.write()
	lv.update(readTree(b, "", "Книги")())
	lv.pick("Полка.database", enterKey)
	idle := func(m model) bool { t := m.shownTable(); return t != nil && t.ready && t.pending == 0 && !m.load.busy }
	lv.pump("таблица", idle)
	on(t, lv.m, "Дюна", "")
	lv.typ(ctrlEnter)
	lv.pump("заметка", tabsAre("Книги/Дюна.md", "Полка.database", "Книги/Дюна.md"))
	lv.settle()
	lv.typ(ctrlDigit('1'))
	lv.pump("таблица", idle)
	on(t, lv.m, "Дюна", "автор")
	lv.typ(append(txt("Лем"), enterKey)...)
	want := "---\r\nоценка: 9\r\nавтор: Лем\r\n---\r\nтекст\r\n"
	lv.pump("записано", func(m model) bool { return idle(m) && fileHasText(b, "Книги/Дюна.md", "Лем") })
	lv.typ(ctrlDigit('2'))
	lv.pump("заметка", func(m model) bool { return m.file == "Книги/Дюна.md" })
	if got := lv.buf(); get(t, b, "Книги/Дюна.md") != want || got != strings.TrimSuffix(strings.ReplaceAll(want, "\r", ""), "\n") || lv.m.inConflict() {
		t.Fatalf("%q\n%q", get(t, b, "Книги/Дюна.md"), got)
	}
}

func fileHasText(base, p, s string) bool {
	data, _ := os.ReadFile(filepath.Join(base, p))
	return strings.Contains(string(data), s)
}

func rowValue(m model, row, col string) string {
	for _, r := range m.shownTable().rows {
		if r.Name == row {
			return r.Values[col].String()
		}
	}
	return ""
}

// X удаляет и в русской раскладке; заглавная — уже набор.
func TestTableX(t *testing.T) {
	m := shelf(t, 130, 26)
	m = on(t, m, "Мы", "автор")
	m = drive(t, m, tea.KeyPressMsg{Code: 'ч', Text: "ч", BaseCode: 'x'})
	if m.shownTable().ask != "delete?" || m.editing() != nil {
		t.Fatal(m.shownTable().ask)
	}
	m = tkeys(t, m, "esc")
	m = drive(t, m, tea.KeyPressMsg{Code: 'ч', Text: "Ч", ShiftedCode: 'Ч', BaseCode: 'x', Mod: tea.ModShift})
	if m.shownTable().ask != "" || m.editing() == nil {
		t.Fatal("заглавная не начала набор")
	}
}

// Esc снимает выделение. Появляется оно от стрелки — на первой ячейке — или от
// клика; пока его нет, действовать не над чем.
func TestTableUnpick(t *testing.T) {
	m := shelf(t, 130, 20)
	none := func(when string) {
		t.Helper()
		if tb := m.shownTable(); tb.picked || tb.key != "" || tb.ask != "" || tb.field != nil {
			t.Fatalf("%s: %v %q %q %v", when, tb.picked, tb.key, tb.ask, tb.field)
		}
	}
	at := func(when string, row, col int) {
		t.Helper()
		if tb := m.shownTable(); !tb.picked || tb.row != row || tb.col != col {
			t.Fatalf("%s: %v %d:%d", when, tb.picked, tb.row, tb.col)
		}
	}
	lit := func() bool { // видна ли подсветка: таблица с фокусом и без него
		a := m.tableRows(m.st, m.layout())
		b := m
		b.focus = focusTree
		return !slices.Equal(a, b.tableRows(m.st, m.layout()))
	}
	m = tkeys(t, m, "down right")
	if !lit() {
		t.Fatal("выделения не видно")
	}
	m = tkeys(t, m, "x esc") // сначала — вопрос, потом выделение
	at("esc снял только вопрос", 1, 1)
	m = tkeys(t, m, "enter esc")
	at("esc закрыл только поле", 1, 1)
	m = tkeys(t, m, "esc")
	none("esc")
	if lit() {
		t.Fatal("выделение осталось на экране")
	}
	before := get(t, m.base, "Полка.database")
	m = tkeys(t, m, "enter x enter ctrl+n ctrl+c ctrl+v 'я esc backspace")
	none("клавиши без выделения")
	if m.focus != focusEditor || m.tree.create || m.tree.confirm != "" || get(t, m.base, "Полка.database") != before {
		t.Fatal("клавиша без выделения что-то сделала")
	}
	for _, k := range []string{"up", "down", "left", "right"} {
		m = tkeys(t, m, k)
		at(k, 0, 0)
		m = tkeys(t, m, "backspace")
		none("backspace")
	}
	// Клик выбирает ту ячейку, по которой щёлкнули; сразу после Esc он не второй.
	click := tea.MouseClickMsg{X: m.layout().editX + 2, Y: 1 + tableHead + 1, Button: tea.MouseLeft}
	m = drive(t, m, click)
	at("клик", 1, 0)
	m = tkeys(t, m, "esc")
	m = drive(t, m, click)
	at("клик после esc", 1, 0)
	if m.table() == "" || m.shownTable().field != nil {
		t.Fatal("клик после esc сработал как двойной")
	}
	// Новая запись: передумали — снова ничего; отмена удаления показывает строку.
	m = tkeys(t, m, "esc ctrl+a 'нет esc")
	none("новая запись, esc")
	m = tkeys(t, m, "ctrl+a 'Новая enter")
	if tb := m.shownTable(); !tb.picked || tb.rows[tb.row].Name != "Новая" {
		t.Fatal("новая запись не выбрана")
	}
	m = tkeys(t, m, "x enter esc")
	none("удалили и сняли")
	m = tkeys(t, m, "ctrl+z")
	if tb := m.shownTable(); !tb.picked || tb.rows[tb.row].Name != "Новая" {
		t.Fatal("отмена не показала строку")
	}
	// Правка ещё пишется или файл перечитан — выделение само не появляется.
	m = tkeys(t, m, "esc")
	put(t, m.base, "Книги/Ещё.md", "---\nоценка: 1\n---\n")
	m = drive(t, m, tableChangedMsg{base: m.base})
	none("перечитали")
}

// Без выделения таблица остаётся прокрученной, и колесо её листает.
func TestTableUnpickScroll(t *testing.T) {
	m := shelf(t, 70, 14)
	for i := range 20 {
		put(t, m.base, fmt.Sprintf("Книги/Том %02d.md", i), "")
	}
	m = drive(t, m, tableChangedMsg{base: m.base})
	tb := m.shownTable()
	if l := m.layout(); l.small || len(tb.rows) < 20 {
		t.Fatal(l.small, len(tb.rows))
	}
	m = tkeys(t, m, "shift+down end")
	top, left := tb.top, tb.first
	if top == 0 || left == 0 {
		t.Fatal(top, left)
	}
	m = tkeys(t, m, "esc")
	if tb.top != top || tb.first != left {
		t.Fatalf("esc прокрутил таблицу: %d:%d, было %d:%d", tb.top, tb.first, top, left)
	}
	x := m.layout().editX + 2
	wheel := func(b tea.MouseButton) { m = drive(t, m, tea.MouseWheelMsg{X: x, Y: 1 + tableHead, Button: b}) }
	for range 9 {
		wheel(tea.MouseWheelUp)
		wheel(tea.MouseWheelLeft)
	}
	if tb.top != 0 || tb.first != 0 || tb.picked {
		t.Fatal(tb.top, tb.first, tb.picked)
	}
	wheel(tea.MouseWheelDown)
	wheel(tea.MouseWheelRight)
	if tb.top != 3 || tb.first != 1 || tb.picked {
		t.Fatal(tb.top, tb.first, tb.picked)
	}
}
