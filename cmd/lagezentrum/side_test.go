package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"mos/internal/database"
)

// withMenu — таблица shelf с меню, фокус в меню.
func withMenu(t *testing.T, w, h int) model {
	t.Helper()
	m := shelf(t, w, h)
	m.set.HideSide, m.set.SideW = false, 30
	m = tkeys(t, m, "alt+right")
	if m.focus != focusSide {
		t.Fatal("alt+right не привёл в меню")
	}
	return m
}

// menuText — меню без цветов и хвостовых пробелов.
func menuText(m model) string {
	var out []string
	for _, r := range m.sideRows(m.st, m.layout()) {
		if s := strings.TrimRight(ansi.Strip(r), " "); s != "" {
			out = append(out, s)
		}
	}
	return strings.Join(out, "\n")
}

// row — курсор меню на строку с ключом key.
func row(t *testing.T, m model, key string) model {
	t.Helper()
	tb := m.shownTable()
	for i, r := range tb.sideRows(m.set.Write) {
		if r.key == key {
			tb.side.moveTo(tb.sideRows(m.set.Write), i)
			return m
		}
	}
	t.Fatalf("нет строки %q:\n%s", key, menuText(m))
	return m
}

// disk — база в файле; она обязана совпасть с той, что на экране.
func disk(t *testing.T, m model) database.Database {
	t.Helper()
	text := get(t, m.base, "Полка.database")
	db, err := database.Parse(text)
	if err != nil {
		t.Fatal(err)
	}
	if seen, _ := m.shownTable().db.Format(); seen != text {
		t.Fatalf("на экране\n%s\nна диске\n%s", seen, text)
	}
	return db
}

func shownFields(m model) string {
	var out []string
	for _, f := range m.shownTable().fields {
		out = append(out, fieldTitle(f.Name))
	}
	return strings.Join(out, " ")
}

func TestSideView(t *testing.T) {
	m := withMenu(t, 130, 30)
	want := strings.Trim(`
›▾ views
     ● all
     + add
 ▸ filter                none
 ▾ sort
     1 name             a → z
     + add
 ▸ columns             8 / 10
 ▸ totals                none
 ▸ source               Книги`, "\n")
	if got := menuText(m); got != want {
		t.Fatalf("\n%s\nнужно\n%s", got, want)
	}
	m = tkeys(t, row(t, m, "columns"), "right down down down right")
	m = tkeys(t, row(t, m, "c:статус"), "enter right")
	m = tkeys(t, row(t, m, "sort"), "left up up up up up left")
	want = strings.Trim(`
›▸ views                  all
 ▸ filter                none
 ▸ sort                  name
 ▾ columns
   ▸ ● name
   ▸ ● автор
   ▾ ● оценка
       kind            number
       unit              none
       width             auto
   ▸ ● куплено
   ▸ ● прочитано
   ▸ ● жанр
   ▸ ● folder
   ▸ ○ changed
   ▸ ○ created
   ▾ ○ статус
       kind            choice
       width             auto
       готово
       хочу
       читаю
       + option
     + add
     free space           all
 ▸ totals                none
 ▸ source               Книги`, "\n")
	if got := menuText(m); got != want {
		t.Fatalf("\n%s\nнужно\n%s", got, want)
	}
	f := strings.Split(ansi.Strip(m.render()), "\n")
	if !strings.HasSuffix(f[0], "┐") || !strings.Contains(f[0], " table ") || strings.Count(f[4], "┤") != 1 {
		t.Fatal(strings.Join(f, "\n"))
	}
	m = tkeys(t, m, "esc")
	if m.focus != focusEditor {
		t.Fatal("esc")
	}
}

func TestSideViews(t *testing.T) {
	m := withMenu(t, 130, 30)
	m = tkeys(t, row(t, m, "+views"), "enter 'хочу enter")
	if tb := m.shownTable(); tb.name != "хочу" || tb.side.cur != "v:хочу" || len(disk(t, m).Views) != 2 {
		t.Fatal(tb.name, tb.side.cur, m.err)
	}
	// Столбец спрятан только здесь; тот же вид помнится после перезапуска.
	m = tkeys(t, m, "ctrl+a 'хочу enter")
	if m.sideInput() == nil || m.err == "" {
		t.Fatal("второй вид с тем же именем")
	}
	m = tkeys(t, m, "esc")
	m = tkeys(t, row(t, m, "columns"), "enter")
	m = tkeys(t, row(t, m, "c:автор"), "enter")
	if shownFields(m) != "name оценка куплено прочитано статус жанр folder" {
		t.Fatal(shownFields(m))
	}
	saved := loadTree(m.base).tables["Полка.database"]
	if saved.View != "хочу" || strings.Join(saved.Open, " ") != "views sort columns" {
		t.Fatal(saved)
	}
	again := m
	again.tree = loadTree(m.base)
	if nt := again.newTable("Полка.database"); nt.name != "хочу" || !nt.side.open[sideColumns] {
		t.Fatal("вид не вспомнился")
	}
	m = tkeys(t, row(t, m, "v:all"), "enter")
	if !strings.HasPrefix(shownFields(m), "name автор") {
		t.Fatal(shownFields(m))
	}
	// Отмена правки другого вида показывает его.
	m = tkeys(t, m, "ctrl+z")
	if m.shownTable().name != "хочу" || !strings.HasPrefix(shownFields(m), "name автор") {
		t.Fatal(m.shownTable().name, shownFields(m), m.err)
	}
	m = tkeys(t, row(t, m, "v:хочу"), "ctrl+n ctrl+backspace 'потом enter alt+up")
	if d := disk(t, m); d.Views[1].Name != "потом" || m.shownTable().name != "потом" || m.shownTable().side.cur != "v:потом" {
		t.Fatal(d.Views, m.err)
	}
	m = tkeys(t, m, "ctrl+z ctrl+shift+z")
	if m.shownTable().name != "потом" {
		t.Fatal("имя вида после отмены и возврата:", m.shownTable().name)
	}
	m = tkeys(t, m, "x x")
	if !strings.Contains(menuText(m), "delete?") {
		t.Fatal(menuText(m))
	}
	m = tkeys(t, m, "down")
	if len(disk(t, m).Views) != 2 {
		t.Fatal("удалено без подтверждения")
	}
	m = tkeys(t, m, "x enter")
	if len(disk(t, m).Views) != 1 || m.shownTable().name != "all" {
		t.Fatal(m.err)
	}
	m = tkeys(t, row(t, m, "v:all"), "x")
	if m.err == "" || m.shownTable().side.ask {
		t.Fatal("последний вид")
	}
	m = tkeys(t, m, "ctrl+z")
	if m.shownTable().name != "потом" {
		t.Fatal("удалённый вид вернулся, но не показан:", m.shownTable().name)
	}
}

func TestSideSort(t *testing.T) {
	m := withMenu(t, 130, 30)
	m = tkeys(t, row(t, m, "s:file.name"), "enter")
	if rowNames(m) != "Мы, Дюна, Аэлита" || !strings.Contains(menuText(m), "z → a") {
		t.Fatal(rowNames(m))
	}
	m = tkeys(t, m, "ctrl+a 'оцен enter")
	if tb := m.shownTable(); tb.side.cur != "s:оценка" {
		t.Fatal(tb.side.cur, m.err)
	}
	m = tkeys(t, m, "alt+up")
	if rowNames(m) != "Дюна, Мы, Аэлита" {
		t.Fatal(rowNames(m))
	}
	if d := disk(t, m).Views[0].Sort; len(d) != 2 || d[0].Field != "оценка" || !d[1].Down {
		t.Fatal(d)
	}
	m = tkeys(t, m, "ctrl+a 'нет_такого enter")
	if m.err == "" || m.sideInput() == nil {
		t.Fatal("несуществующий столбец")
	}
	m = tkeys(t, m, "esc")
	m = tkeys(t, row(t, m, "s:file.name"), "x enter")
	if d := disk(t, m).Views[0].Sort; len(d) != 1 || d[0].Field != "оценка" {
		t.Fatal(d)
	}
}

func TestSideColumns(t *testing.T) {
	m := withMenu(t, 130, 34)
	put(t, m.base, "Книги/Арк.md", "---\nгод: 1990\n---\n")
	m = drive(t, m, tableChangedMsg{base: m.base})
	m = tkeys(t, row(t, m, "columns"), "enter")
	// Новый: свойство, что у заметок уже есть, — вид угадан.
	m = tkeys(t, m, "ctrl+a 'го enter")
	if m.sideInput() == nil || !itemPicked(m, "text") {
		t.Fatal(menuText(m))
	}
	m = tkeys(t, m, "esc ctrl+a 'г down enter")
	if !itemPicked(m, "number") {
		t.Fatalf("вид не угадан:\n%s", menuText(m))
	}
	m = tkeys(t, m, "enter")
	if m.shownTable().side.cur != "c:год" || shownFields(m) != "name автор оценка куплено прочитано статус жанр folder год" || val(t, m, "Арк", "год") != "1990" {
		t.Fatal(shownFields(m), m.err)
	}
	m = tkeys(t, m, "ctrl+a 'автор enter")
	if m.err == "" {
		t.Fatal("столбец дважды")
	}
	m = tkeys(t, m, "esc alt+up alt+up")
	if shownFields(m) != "name автор оценка куплено прочитано статус год жанр folder" {
		t.Fatal(shownFields(m))
	}
	// Вид, ширина, варианты.
	m = tkeys(t, m, "right")
	m = tkeys(t, row(t, m, "k:год"), "enter up up up down down down down enter")
	m = tkeys(t, row(t, m, "w:год"), "enter '1 enter")
	if m.err == "" {
		t.Fatal("ширина 1 принята")
	}
	m = tkeys(t, m, "backspace '12 enter")
	if tb := m.shownTable(); tb.widths[tb.column("год")] != 12 {
		t.Fatal(tb.widths)
	}
	m = tkeys(t, m, "enter ctrl+backspace enter")
	if tb := m.shownTable(); tb.widths[tb.column("год")] == 12 {
		t.Fatal("auto")
	}
	m = tkeys(t, row(t, m, "c:статус"), "right")
	m = tkeys(t, row(t, m, "o:статус\x00хочу"), "ctrl+a 'бросил enter")
	m = tkeys(t, row(t, m, "o:статус\x00бросил"), "alt+down") // порядок — по алфавиту
	m = tkeys(t, row(t, m, "o:статус\x00хочу"), "x enter")
	for _, c := range disk(t, m).Columns {
		if c.Name == "статус" && strings.Join(c.Options, " ") != "читаю готово бросил" {
			t.Fatal(c.Options)
		}
	}
	// Имя и сведения о файле не меняются, имя и не прячется.
	n := len(m.shownTable().log.undo)
	for _, k := range []string{"c:file.name", "c:file.folder"} {
		m = tkeys(t, row(t, m, k), "ctrl+n x")
		if m.sideInput() != nil || m.shownTable().side.ask {
			t.Fatal(k)
		}
	}
	m = tkeys(t, row(t, m, "c:file.name"), "enter alt+up")
	if len(m.shownTable().log.undo) != n {
		t.Fatal("имя спряталось или ушло за край")
	}
	// Всё назад — тот же файл.
	for range n {
		m = tkeys(t, m, "ctrl+z")
	}
	if get(t, m.base, "Полка.database") != shelfText {
		t.Fatal(get(t, m.base, "Полка.database"))
	}
}

// Списки, которые растут, — по алфавиту, включённые сверху; показанные столбцы —
// как в таблице.
func TestSideOrder(t *testing.T) {
	keys := func(m model, pre string) string {
		var out []string
		for _, r := range m.shownTable().sideRows(true) {
			if s, ok := strings.CutPrefix(r.key, pre); ok {
				out = append(out, s)
			}
		}
		return strings.Join(out, ", ")
	}
	is := func(got, want string) {
		t.Helper()
		if got != want {
			t.Fatalf("%s\nнужно\n%s", got, want)
		}
	}
	m := withMenu(t, 130, 60)
	for _, v := range []string{"том10", "Архив", "том2"} {
		m = tkeys(t, row(t, m, "+views"), "enter '"+v+" enter")
	}
	is(keys(m, "v:"), "том2, all, Архив, том10")
	m = tkeys(t, row(t, m, "v:Архив"), "enter")
	is(keys(m, "v:"), "Архив, all, том2, том10")
	is(m.shownTable().side.cur, "v:Архив")

	// Спрятанный уходит вниз, показанный снова — на своё место в таблице.
	m = tkeys(t, row(t, m, "columns"), "enter")
	is(keys(m, "c:"), "file.name, автор, оценка, куплено, прочитано, статус, жанр, file.folder, file.changed, file.created")
	m = tkeys(t, row(t, m, "c:оценка"), "enter")
	m = tkeys(t, row(t, m, "c:жанр"), "enter")
	is(keys(m, "c:"), "file.name, автор, куплено, прочитано, статус, file.folder, file.changed, file.created, жанр, оценка")
	is(m.shownTable().side.cur, "c:жанр")
	n := len(m.shownTable().log.undo)
	m = tkeys(t, m, "alt+up") // стоит по алфавиту
	if len(m.shownTable().log.undo) != n {
		t.Fatal("спрятанный столбец подвинулся")
	}
	m = tkeys(t, row(t, m, "c:куплено"), "alt+up") // мимо спрятанной «оценки» — за один раз
	is(shownFields(m), "name куплено автор прочитано статус folder")
	m = tkeys(t, row(t, m, "c:оценка"), "enter")
	is(shownFields(m), "name куплено автор оценка прочитано статус folder")

	for _, f := range []string{"Книги/Б", "Архив/Статьи"} {
		if err := os.MkdirAll(filepath.Join(m.base, f), 0o700); err != nil {
			t.Fatal(err)
		}
		m = tkeys(t, row(t, m, "source"), "ctrl+a '"+f+" enter")
	}
	is(keys(m, "src:"), "Архив/Статьи, Книги, Книги/Б")
	if d := disk(t, m); d.Sources[0].Folder != "Книги" {
		t.Fatal("порядок в файле сменился", d.Sources)
	}
}

// Показанный впервые встаёт последним, показанный снова — на прежнее место.
func TestSideColumnPlace(t *testing.T) {
	m := withMenu(t, 130, 60)
	m = tkeys(t, row(t, m, "columns"), "enter")
	for _, c := range []string{"c:file.changed", "c:file.created", "c:автор", "c:file.changed"} {
		m = tkeys(t, row(t, m, c), "enter")
	}
	if got := shownFields(m); got != "name оценка куплено прочитано статус жанр folder created" {
		t.Fatal(got)
	}
	m = tkeys(t, row(t, m, "+columns"), "enter 'год enter enter")
	m = tkeys(t, row(t, m, "c:file.changed"), "enter alt+up")
	m = tkeys(t, row(t, m, "c:автор"), "enter")
	m = tkeys(t, row(t, m, "c:file.changed"), "enter enter")
	if got := shownFields(m); got != "name автор оценка куплено прочитано статус жанр changed folder created год" {
		t.Fatal(got)
	}
}

// Столбец переименовывают и удаляют — вместе со свойством в заметках или нет.
func TestSideNotes(t *testing.T) {
	m := withMenu(t, 130, 30)
	b := m.base
	put(t, b, "Книги/Б.md", "---\nавтор:\n  имя: А\n---\n")
	put(t, b, "Книги/В.md", "---\nавтор: Г\nписатель: Д\n---\n")
	put(t, b, "Другое/Чужая.md", "---\nавтор: Е\n---\n")
	m = drive(t, m, tableChangedMsg{base: b})
	m = tkeys(t, row(t, m, "columns"), "enter")
	m = tkeys(t, row(t, m, "c:автор"), "ctrl+n ctrl+backspace 'писатель enter")
	if !strings.Contains(menuText(m), "rename in 3 notes?") {
		t.Fatal(menuText(m))
	}
	m = tkeys(t, m, "enter") // второй Enter подряд — ещё не ответ
	if m.sideInput() == nil {
		t.Fatal("двойной Enter подтвердил")
	}
	m = tkeys(t, m, "'н") // y в русской раскладке
	if m.err != "2 of 3 notes" || m.shownTable().side.cur != "c:писатель" {
		t.Fatal(m.err, m.shownTable().side.cur)
	}
	if d := get(t, b, "Книги/Дюна.md"); d != strings.Replace(dune, "автор:", "писатель:", 1) {
		t.Fatal(d)
	}
	if get(t, b, "Книги/Б.md") != "---\nписатель:\n  имя: А\n---\n" || get(t, b, "Книги/В.md") != "---\nавтор: Г\nписатель: Д\n---\n" || !strings.Contains(get(t, b, "Другое/Чужая.md"), "автор") {
		t.Fatal("заметки")
	}
	if val(t, m, "Дюна", "писатель") != "Герберт" || val(t, m, "Аэлита", "писатель") != "Толстой" {
		t.Fatal("значения")
	}
	// Одна отмена на всё; дописанная с тех пор заметка — тоже.
	put(t, b, "Книги/Дюна.md", get(t, b, "Книги/Дюна.md")+"ещё\n")
	m = tkeys(t, m, "ctrl+z")
	if get(t, b, "Книги/Дюна.md") != dune+"ещё\n" || get(t, b, "Книги/Б.md") != "---\nавтор:\n  имя: А\n---\n" || get(t, b, "Полка.database") != shelfText || m.err != "" {
		t.Fatal(get(t, b, "Книги/Дюна.md"), m.err)
	}
	m = tkeys(t, m, "ctrl+shift+z ctrl+z")
	if get(t, b, "Книги/Дюна.md") != dune+"ещё\n" || m.err != "" {
		t.Fatal("возврат и снова отмена:", m.err)
	}
	// Только здесь: свойства у заметок прежние.
	m = tkeys(t, row(t, m, "c:автор"), "ctrl+n ctrl+backspace 'кто enter 'o")
	if !strings.Contains(get(t, b, "Книги/Дюна.md"), "автор: Герберт") || val(t, m, "Дюна", "кто") != "" || val(t, m, "Аэлита", "кто") != "Толстой" {
		t.Fatal("only here", m.err)
	}
	m = tkeys(t, m, "ctrl+z")
	// Удаление: непонятое свойство не удаляется.
	m = tkeys(t, row(t, m, "c:автор"), "x")
	if !strings.Contains(menuText(m), "delete in 3 notes?") {
		t.Fatal(menuText(m))
	}
	m = tkeys(t, m, "enter")
	if m.err != "2 of 3 notes" || strings.Contains(get(t, b, "Книги/Дюна.md"), "автор") || m.shownTable().column("автор") >= 0 {
		t.Fatal(m.err, get(t, b, "Книги/Дюна.md"))
	}
	m = tkeys(t, m, "ctrl+z")
	if get(t, b, "Книги/Дюна.md") != dune+"ещё\n" || get(t, b, "Полка.database") != shelfText || m.err != "" {
		t.Fatal(get(t, b, "Книги/Дюна.md"), m.err)
	}
	// Базу изменили снаружи — отмена не трогает и заметки.
	m = tkeys(t, row(t, m, "c:автор"), "x enter")
	now := get(t, b, "Книги/Дюна.md")
	put(t, b, "Полка.database", get(t, b, "Полка.database")+"\n")
	m = tkeys(t, m, "ctrl+z")
	if !strings.Contains(m.err, errChanged.Error()) || get(t, b, "Книги/Дюна.md") != now {
		t.Fatal(m.err)
	}
	// Свойства ни у кого нет — вопрос простой.
	m = tkeys(t, row(t, m, "c:жанр"), "x")
	if !m.shownTable().side.ask {
		t.Fatal(menuText(m))
	}
	m = tkeys(t, m, "enter")
	if m.shownTable().column("жанр") >= 0 {
		t.Fatal("не удалён")
	}
}

func TestSideRead(t *testing.T) {
	m := withMenu(t, 130, 26)
	m = tkeys(t, row(t, m, "+views"), "enter 'два enter")
	m.set.Write = false
	was := get(t, m.base, "Полка.database")
	m = tkeys(t, row(t, m, "columns"), "enter")
	m = tkeys(t, row(t, m, "c:автор"), "enter ctrl+a ctrl+n x enter alt+down ctrl+z")
	m = tkeys(t, row(t, m, "s:file.name"), "enter")
	if get(t, m.base, "Полка.database") != was || m.sideInput() != nil || strings.Contains(menuText(m), "+ ") {
		t.Fatal("в read что-то изменилось")
	}
	m = tkeys(t, row(t, m, "v:all"), "enter")
	if m.shownTable().name != "all" {
		t.Fatal("вид в read не переключился")
	}
}

func TestSideFocus(t *testing.T) {
	m := withMenu(t, 130, 26)
	m = tkeys(t, m, "alt+right alt+left")
	if m.focus != focusEditor {
		t.Fatal(m.focus)
	}
	m = tkeys(t, m, "alt+left alt+right alt+right alt+v right")
	if m.focus != focusEditor || m.layout().side || !m.set.HideSide {
		t.Fatal("меню не спряталось")
	}
	// Тесно — поверх таблицы, пока в нём фокус.
	m = shelf(t, 90, 20)
	m.set.HideSide = false
	l := m.layout()
	if !l.over || l.open || l.editW != 90-2-31 {
		t.Fatal(l)
	}
	m = tkeys(t, m, "alt+right")
	if !m.layout().open || !strings.Contains(ansi.Strip(m.render()), "columns") || m.layout().editW != l.editW {
		t.Fatal("меню не открылось поверх")
	}
	if m = tkeys(t, m, "esc"); strings.Contains(ansi.Strip(m.render()), "columns") {
		t.Fatal("меню осталось")
	}
}

func TestSideMouse(t *testing.T) {
	m := withMenu(t, 130, 26)
	m.focus = focusEditor
	y := func(key string) int {
		t.Helper()
		m = row(t, m, key)
		return 1 + m.shownTable().side.at - m.shownTable().side.top
	}
	click := func(x, y int) {
		m = drive(t, m, tea.MouseClickMsg{X: m.layout().sideX + x, Y: y, Button: tea.MouseLeft})
		m = drive(t, m, tea.MouseReleaseMsg{X: m.layout().sideX + x, Y: y, Button: tea.MouseLeft})
	}
	click(5, y("columns"))
	if m.focus != focusSide || !m.shownTable().side.open[sideColumns] {
		t.Fatal("раздел")
	}
	click(4, y("c:статус"))
	if !m.shownTable().side.open["c:статус"] || m.shownTable().column("статус") < 0 {
		t.Fatal("треугольник")
	}
	click(12, y("c:статус"))
	if m.shownTable().column("статус") >= 0 {
		t.Fatal("столбец не спрятан")
	}
	click(12, y("k:статус"))
	click(12, y("k:статус")+1) // первый вид — text
	if m.shownTable().db.KindOf("статус") != database.Text || m.sideInput() != nil {
		t.Fatal("вид из списка")
	}
	m = drive(t, m, tea.MouseMotionMsg{X: m.layout().sideX + 5, Y: y("v:all") + 2})
	if m.shownTable().side.cur != "filter" {
		t.Fatal("курсор не идёт за мышью:", m.shownTable().side.cur)
	}
	// Поле открыто, щёлкнули по таблице — оно закрылось.
	m = tkeys(t, row(t, m, "+views"), "enter 'x")
	m = drive(t, m, tea.MouseMotionMsg{X: m.layout().editX + 5, Y: 4})
	if m.focus != focusSide {
		t.Fatal("мышь увела фокус")
	}
	m = drive(t, m, tea.MouseClickMsg{X: m.layout().editX + 5, Y: 4, Button: tea.MouseLeft})
	if m.focus != focusEditor || m.shownTable().side.input != nil || len(disk(t, m).Views) != 1 {
		t.Fatal("щелчок мимо")
	}
	// Граница.
	edge := m.layout().sideX - 1
	m = drive(t, m, tea.MouseClickMsg{X: edge, Y: 5, Button: tea.MouseLeft})
	m = drive(t, m, tea.MouseMotionMsg{X: edge - 7, Y: 5, Button: tea.MouseLeft})
	m = drive(t, m, tea.MouseReleaseMsg{X: edge - 7, Y: 5, Button: tea.MouseLeft})
	if m.set.SideW != 37 || m.layout().sideW != 37 || m.dragSide {
		t.Fatal(m.set.SideW, m.layout().sideW)
	}
	m = drive(t, m, tea.MouseWheelMsg{X: m.layout().sideX + 3, Y: 5, Button: tea.MouseWheelDown})
}

func TestSidePaste(t *testing.T) {
	c := fakeClip(t)
	c.set("из буфера\n")
	m := withMenu(t, 130, 26)
	m = tkeys(t, row(t, m, "+views"), "enter ctrl+v")
	m = drive(t, m, tea.PasteMsg{Content: "!"})
	m = tkeys(t, m, "enter")
	if m.shownTable().name != "из буфера!" {
		t.Fatal(m.shownTable().name)
	}
}

// Любой размер: кадр ровный, строка курсора и поле видны.
func TestSideSizes(t *testing.T) {
	for w := MinW; w < 160; w += 9 {
		for _, h := range []int{MinH, 14, 40} {
			m := withMenu(t, w, h)
			for _, keys := range []string{"shift+down", "enter shift+down", "enter 'длинное_имя_столбца,_длиннее_самого_меню_раза_в_два", "enter", "down down", "esc up", "right", "down enter", "esc down enter '12", "esc up up ctrl+n", "esc x", "x", "esc shift+up", "esc"} {
				m = tkeys(t, m, keys)
				for i, r := range strings.Split(m.render(), "\n")[:h-1] {
					if lipgloss.Width(r) != w {
						t.Fatalf("%d×%d, %s: строка %d шириной %d\n%s", w, h, keys, i, lipgloss.Width(r), ansi.Strip(m.render()))
					}
				}
				if s := m.shownTable().side; m.focus == focusSide && s.input == nil && (s.at < s.top || s.at >= s.top+m.layout().h) {
					t.Fatalf("%d×%d, %s: курсора не видно", w, h, keys)
				}
				if in := m.sideInput(); in != nil && in.side.input.typing && !strings.Contains(menuText(m), "▏") {
					t.Fatalf("%d×%d, %s: поля не видно\n%s", w, h, keys, menuText(m))
				}
			}
		}
	}
}

// Столбец у многих заметок: окно не замирает, отмена — одна.
func TestSideBig(t *testing.T) {
	m := withMenu(t, 130, 30)
	b := m.base
	const n = 1000
	for i := range n {
		os.WriteFile(filepath.Join(b, "Книги", fmt.Sprint(i, ".md")), []byte("---\nавтор: А\n---\n"), 0o600)
	}
	m = drive(t, m, tableChangedMsg{base: b})
	m = tkeys(t, row(t, m, "columns"), "enter")
	m = tkeys(t, row(t, m, "c:автор"), "ctrl+n ctrl+backspace 'кто enter")
	start := time.Now()
	mm, cmd := m.Update(txt("y")[0])
	if d := time.Since(start); d > 300*time.Millisecond {
		t.Error("экран ждал", d)
	}
	m = mm.(model)
	m.jobs.wait(QuitWait)
	t.Log("записано за", time.Since(start))
	m = drive(t, m, firstMsg(cmd))
	if m.err != "" || !strings.Contains(get(t, b, "Книги/999.md"), "кто: А") {
		t.Fatal(m.err)
	}
	m = tkeys(t, m, "ctrl+z")
	if m.err != "" || !strings.Contains(get(t, b, "Книги/999.md"), "автор: А") {
		t.Fatal(m.err)
	}
}

// Заметка открыта в Neovim и не сохранена, а её свойство переименовывают.
func TestSideNvim(t *testing.T) {
	lv := newSplit(t, 150, 30)
	b := lv.m.base
	put(t, b, "Полка.database", shelfText)
	put(t, b, "Книги/Дюна.md", dune)
	lv.write()
	lv.update(readTree(b, "", "Книги")())
	lv.pick("Полка.database", enterKey)
	idle := func(m model) bool { t := m.shownTable(); return t != nil && t.ready && t.pending == 0 && !m.load.busy }
	lv.pump("таблица", idle)
	on(t, lv.m, "Дюна", "")
	lv.typ(ctrlEnter)
	lv.pump("заметка", tabsAre("Книги/Дюна.md", "Полка.database", "Книги/Дюна.md"))
	lv.settle()
	asked := lv.m.asked
	lv.press("ctrl+a right 'ещё")
	lv.typ(ctrlDigit('1'))
	lv.pump("таблица", idle)
	if lv.m.asked != asked {
		t.Error("меню таблицы изменило размер окна Neovim")
	}
	lv.typ(keyed("alt+right"))
	row(t, lv.m, "columns")
	lv.typ(enterKey)
	row(t, lv.m, "c:автор")
	lv.typ(keyed("ctrl+n"), keyed("ctrl+backspace"))
	lv.typ(append(txt("кто"), enterKey)...)
	lv.typ(txt("y")...)
	lv.pump("записано", func(m model) bool {
		return idle(m) && fileHasText(b, "Книги/Дюна.md", "кто: Герберт")
	})
	if !fileHasText(b, "Книги/Дюна.md", "ещё") {
		t.Fatal("набранное не сохранилось")
	}
	lv.typ(ctrlDigit('2'))
	lv.pump("заметка", func(m model) bool { return m.file == "Книги/Дюна.md" })
	if got := lv.buf(); got != strings.TrimSuffix(get(t, b, "Книги/Дюна.md"), "\n") || lv.m.inConflict() {
		t.Fatal(got)
	}
	lv.typ(keyed("ctrl+w"))
	lv.pump("таблица", idle)
	lv.typ(keyed("alt+right"), keyed("ctrl+w"))
	lv.pump("закрыта", func(m model) bool { return m.table() == "" })
	if lv.m.focus != focusEditor || lv.m.layout().side {
		t.Fatal("таблицы нет, а меню есть")
	}
}

// itemPicked — в открытом списке выбран пункт name.
func itemPicked(m model, name string) bool {
	in := m.shownTable().side.input
	return in != nil && in.sel >= 0 && in.items()[in.sel].name == name
}
