package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

const booksText = `{"version":1,
"columns":[{"name":"автор","kind":"text"},{"name":"оценка","kind":"number"},{"name":"куплено","kind":"check"},{"name":"прочитано","kind":"date"},{"name":"жанр","kind":"multi"}],
"sources":[{"folder":"Книги"}],
"views":[{"name":"reading","fields":[{"name":"автор"},{"name":"оценка"},{"name":"куплено"},{"name":"прочитано"},{"name":"жанр"},{"name":"file.folder"}],"sort":[{"field":"оценка","down":true},{"field":"file.name"}]}],
"records":[{"id":"1","name":"Солярис","values":{"автор":"Лем","оценка":"8","прочитано":"--12-24"}},{"id":"2","name":"Без всего"}]}
`

// writeBooks — в базе b: Книги.database и заметки, на которые она смотрит.
func writeBooks(t testing.TB, b string) {
	t.Helper()
	for p, text := range map[string]string{
		"Книги.database":              booksText,
		"Книги/Дюна.md":               "---\nавтор: Герберт\nоценка: 9.5\nкуплено: true\nпрочитано: 1990-12-24\nжанр: [роман, фантастика]\n---\nтекст\n",
		"Книги/СССР/Пикник.md":        "---\nавтор:\n  имя: А\nоценка: много\n---\n",
		"Книги/Дюна.md.layers/сло.md": "---\nоценка: 1\n---\n",
		"Книги/.скрытая.md":           "",
		"Книги/рисунок.png":           "",
		"Другое.md":                   "",
	} {
		full := filepath.Join(b, p)
		if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// tableModel — окно w×h с Книги.database на экране, без Neovim.
func tableModel(t *testing.T, w, h int) model {
	t.Helper()
	b := treeBase(t)
	writeBooks(t, b)
	m := treeModel(t, b)
	m.width, m.height, m.open, m.focus, m.set.HideSide = w, h, true, focusEditor, true // меню — side_test.go
	m.tabs, m.nums = []string{"Книги.database"}, []int{1}
	return drive(t, m, nil)
}

// tableText — таблица без цветов и хвостовых пробелов.
func tableText(m model) []string {
	var out []string
	for _, r := range m.editorRows(m.st, m.layout()) {
		out = append(out, strings.TrimRight(ansi.Strip(r), " "))
	}
	return out
}

func rowNames(m model) string {
	var out []string
	for _, r := range m.shownTable().rows {
		out = append(out, r.Name)
	}
	return strings.Join(out, ", ")
}

func TestTableView(t *testing.T) {
	m := tableModel(t, 130, 14)
	got := strings.TrimRight(strings.Join(tableText(m), "\n"), "\n")
	want := strings.TrimPrefix(`
 from Книги 4
───────────────┬──────────┬────────────┬──────────┬─────────────┬───────────────────┬────────────
 name       ⇑⇓ │ автор    │  оценка ⇑⇓ │ куплено  │ прочитано   │ жанр              │ folder
───────────────┼──────────┼────────────┼──────────┼─────────────┼───────────────────┼────────────
 ▯  Дюна       │ Герберт  │        9.5 │ ●        │ 24-12-1990  │ роман, фантастика │ Книги
 ▫  Солярис    │ Лем      │          8 │ ○        │ 24-12       │                   │
 ▯  Пикник     │ …        │      много │ ○        │             │                   │ Книги/СССР
 ▫  Без всего  │          │            │ ○        │             │                   │`, "\n")
	if got != want {
		t.Fatalf("\n%s\nнужно\n%s", got, want)
	}
	frame := strings.Split(ansi.Strip(m.render()), "\n")
	for _, i := range []int{2, 4} {
		if !strings.Contains(frame[i], "├───") || !strings.HasSuffix(frame[i], "┤") {
			t.Errorf("линия не входит в рамку: %q", frame[i])
		}
	}
	if !strings.HasSuffix(frame[0], "── reading ─┐") {
		t.Errorf("вида нет в верхней линии: %q", frame[0])
	}
	if low := frame[len(frame)-2]; !strings.Contains(low, " Книги.database ─ read ─ reading ─ 4 / 4 ") {
		t.Errorf("нижняя линия: %q", low)
	}
}

// Строки до самого низа — линии столбцов входят и в нижнюю линию рамки.
func TestTableBottom(t *testing.T) {
	for h, want := range map[int]bool{10: true, 14: false} {
		f := strings.Split(ansi.Strip(tableModel(t, 130, h).render()), "\n")
		if got := strings.Count(f[len(f)-2], "┴") > 1; got != want { // один стык — у дерева
			t.Errorf("высота %d: %q", h, f[len(f)-2])
		}
	}
}

// Любой размер окна: кадр ровный, курсор виден, где бы он ни был.
func TestTableSizes(t *testing.T) {
	for w := MinW; w < 150; w += 7 {
		for _, h := range []int{MinH, 9, 14} {
			m := tableModel(t, w, h)
			for _, k := range []tea.KeyPressMsg{{Code: tea.KeyEnd}, {Code: tea.KeyDown}, {Code: tea.KeyLeft}, {Code: tea.KeyPgDown}, {Code: tea.KeyLeft}, {Code: tea.KeyHome}, {Code: tea.KeyRight}, {Code: tea.KeyRight}, {Code: tea.KeyPgUp}} {
				m = drive(t, m, k)
				tb, l := m.shownTable(), m.layout()
				for i, r := range strings.Split(m.render(), "\n")[:h-1] {
					if lipgloss.Width(r) != w {
						t.Fatalf("%d×%d после %s: строка %d шириной %d", w, h, k, i, lipgloss.Width(r))
					}
				}
				if !slices.ContainsFunc(tb.spans(l.editW), func(s tableSpan) bool { return s.col == tb.col }) {
					t.Fatalf("%d×%d после %s: столбца %d не видно, left %d", w, h, k, tb.col, tb.first)
				}
				if tb.row < tb.top || tb.row >= tb.top+tb.body(l.h) && !tb.head {
					t.Fatalf("%d×%d после %s: строки %d не видно, top %d, высота %d", w, h, k, tb.row, tb.top, l.h)
				}
			}
		}
	}
}

func TestTableKeys(t *testing.T) {
	m := tableModel(t, 130, 14)
	at := func(row, col int) {
		t.Helper()
		if tb := m.shownTable(); tb.row != row || tb.col != col {
			t.Fatalf("курсор %d:%d, нужно %d:%d", tb.row, tb.col, row, col)
		}
	}
	press := func(ks ...tea.KeyPressMsg) {
		for _, k := range ks {
			m = drive(t, m, k)
		}
	}
	press(tea.KeyPressMsg{Code: tea.KeyDown}) // первая стрелка — на первую ячейку
	at(0, 0)
	press(tea.KeyPressMsg{Code: tea.KeyDown}, tea.KeyPressMsg{Code: tea.KeyRight})
	at(1, 1)
	press(tea.KeyPressMsg{Code: tea.KeyDown, Mod: tea.ModShift}, tea.KeyPressMsg{Code: tea.KeyEnd}, tea.KeyPressMsg{Code: tea.KeyRight})
	at(3, 6)
	press(tea.KeyPressMsg{Code: tea.KeyUp, Mod: tea.ModCtrl}, tea.KeyPressMsg{Code: tea.KeyHome}, tea.KeyPressMsg{Code: tea.KeyLeft})
	at(0, 0)
	// Ctrl+←→ — на 5 столбцов, и по заголовкам тоже.
	ctrl := func(c rune) tea.KeyPressMsg { return tea.KeyPressMsg{Code: c, Mod: tea.ModCtrl} }
	press(ctrl(tea.KeyRight))
	at(0, 5)
	press(ctrl(tea.KeyRight))
	at(0, 6)
	press(ctrl(tea.KeyLeft), tea.KeyPressMsg{Code: tea.KeyUp})
	at(0, 1)
	press(ctrl(tea.KeyRight))
	if at(0, 6); !m.shownTable().head {
		t.Fatal("ушли с заголовка")
	}
	press(tea.KeyPressMsg{Code: tea.KeyDown}, tea.KeyPressMsg{Code: tea.KeyHome})
	at(0, 0)
	// Клавиши дерева и буквы в таблице дерево не трогают.
	for _, k := range []tea.KeyPressMsg{{Code: 'a', Mod: tea.ModCtrl}, {Code: 'x', Mod: tea.ModAlt}, {Code: 's', Mod: tea.ModCtrl}, {Code: 'z', Mod: tea.ModCtrl}, {Code: 'ф', Text: "ф"}} {
		press(k)
	}
	if m.focus != focusEditor || m.tree.create || m.tree.menu || m.tree.confirm != "" {
		t.Fatal("клавиша ушла в дерево")
	}
	press(tea.KeyPressMsg{Code: tea.KeyLeft, Mod: tea.ModAlt})
	if m.focus != focusTree {
		t.Fatal("alt+left не увёл в дерево")
	}
	press(tea.KeyPressMsg{Code: tea.KeyRight, Mod: tea.ModAlt})
	for c := 1; c <= 6; c++ { // → ← — по столбцам, один за другим
		press(tea.KeyPressMsg{Code: tea.KeyRight})
		at(0, c)
	}
	for c := 5; c >= 0; c-- {
		press(tea.KeyPressMsg{Code: tea.KeyLeft})
		at(0, c)
	}
	// Мышь: клик по ячейке, колесо.
	x := m.layout().editX
	m = drive(t, m, tea.MouseClickMsg{X: x + 18, Y: 1 + tableHead + 2, Button: tea.MouseLeft})
	at(2, 1)
	if m.focus != focusEditor {
		t.Fatal("клик не перевёл фокус")
	}
	was := m.shownTable().db.Views[0].Sort
	m = drive(t, m, tea.MouseClickMsg{X: x + 18, Y: 1, Button: tea.MouseLeft}) // строка запроса — ничего
	at(2, 1)
	if m.shownTable().head {
		t.Fatal("строка запроса выбралась")
	}
	m = drive(t, m, tea.MouseClickMsg{X: x + 18, Y: tableHead - 1, Button: tea.MouseLeft}) // заголовок — выбран
	if at(0, 1); !m.shownTable().head || !slices.Equal(m.shownTable().db.Views[0].Sort, was) {
		t.Fatal("щелчок по заголовку")
	}
}

// Изменения на диске: строки новые, курсор на своей строке; файл испортили —
// ошибка вместо таблицы, исправили — снова таблица.
func TestTableReread(t *testing.T) {
	m := tableModel(t, 130, 14)
	m = drive(t, m, tea.KeyPressMsg{Code: tea.KeyDown})
	m = drive(t, m, tea.KeyPressMsg{Code: tea.KeyDown})
	write := func(p, s string) {
		if err := os.WriteFile(filepath.Join(m.base, p), []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
		m = drive(t, m, tableChangedMsg{base: m.base})
	}
	write("Книги/СССР/Новая.md", "---\nоценка: 10\n---\n")
	if got := rowNames(m); got != "Новая, Дюна, Солярис, Пикник, Без всего" || m.shownTable().row != 2 {
		t.Fatal(got, m.shownTable().row)
	}
	write("Книги/Дюна.md", "---\nоценка: 1\n---\nдлиннее прежнего, чтобы размер был другой, и время тоже\n")
	if got := rowNames(m); got != "Новая, Солярис, Дюна, Пикник, Без всего" {
		t.Fatal(got)
	}
	os.Remove(filepath.Join(m.base, "Книги/СССР/Новая.md"))
	write("Книги.database", "заметка")
	if s := strings.Join(tableText(m), "\n"); !strings.Contains(s, "! not a database") {
		t.Fatal(s)
	}
	write("Книги.database", booksText)
	if got := rowNames(m); got != "Солярис, Дюна, Пикник, Без всего" || m.shownTable().row != 0 {
		t.Fatal(got, m.shownTable().row)
	}
	write("Книги.database", "")
	if s := strings.Join(tableText(m), "\n"); !strings.Contains(s, " empty") {
		t.Fatal(s)
	}
	os.Remove(filepath.Join(m.base, "Книги.database"))
	m = drive(t, m, tableChangedMsg{base: m.base})
	if m.shownTable().err == "" {
		t.Fatal("файла нет, а ошибки не видно")
	}
}

// Настоящий Neovim: база — таблицей, а её текст в Neovim не попадает.
func TestTableTabs(t *testing.T) {
	lv := newSplit(t, 120, 20)
	writeBooks(t, lv.m.base)
	lv.update(readTree(lv.m.base, "", "Книги")())
	const db = "Книги.database"
	shown := func(m model) bool { t := m.shownTable(); return t != nil && t.ready && m.file == "" }

	lv.pick(db, enterKey) // вместо n.md в этой же вкладке
	lv.pump("таблица", shown)
	lv.wants("под таблицей пусто", "*")
	if lv.m.focus != focusEditor || !tabsIs(lv.m, db) {
		t.Fatal(lv.m.focus, lv.m.tabs)
	}
	lv.typ(ctrlEnter, tea.KeyPressMsg{Code: tea.KeyDown}, ctrlEnter) // выбрать первую — Дюну; она — в новой вкладке
	lv.pump("заметка", tabsAre("Книги/Дюна.md", db, "Книги/Дюна.md"))
	lv.wants("заметка", "*Дюна.md")
	lv.typ(ctrlDigit('1'))
	lv.pump("снова таблица", shown)
	lv.wants("снова пусто", "*")
	lv.typ(txt("хdd")...) // буквы — никуда
	lv.typ(ctrlEnter)     // уже открыта — переход
	lv.pump("переход", tabsAre("Книги/Дюна.md", db, "Книги/Дюна.md"))

	// Рядом с таблицей ничего не встаёт, и она — ни с чем.
	lv.pick(db, ctrlEnter)
	lv.pump("таблица, а не пара", func(m model) bool { return shown(m) && len(m.pairs) == 0 && len(m.tabs) == 2 })
	lv.pick("а.md", ctrlEnter)
	lv.pump("новая вкладка", tabsAre("а.md", db, "Книги/Дюна.md", "а.md"))
	lv.pick("б.md", ctrlEnter)
	lv.pump("пара", pairIs("б.md", "б.md", db, "Книги/Дюна.md", "а.md"))
	lv.typ(ctrlDigit('1'))
	lv.typ(tea.KeyPressMsg{Code: 'w', Mod: tea.ModCtrl}) // закрыть таблицу: соседняя заметка на экране
	lv.pump("закрыта", tabsAre("Книги/Дюна.md", "Книги/Дюна.md", "а.md"))
	lv.wants("соседняя", "*Дюна.md")
	if len(lv.m.tables) != 0 || lv.m.tableWatch != nil {
		t.Fatal("закрытая база не забыта")
	}

	// :e открывает базу таблицей; в двойной вкладке — отдельной.
	lv.typ(ctrlDigit('3'))
	lv.pump("пара", pairIs("б.md", "б.md", "Книги/Дюна.md", "а.md"))
	lv.typ(txt(":e " + filepath.Join(lv.m.base, db))...)
	lv.typ(enterKey)
	lv.pump(":e", func(m model) bool { return shown(m) && len(m.tabs) == 3 && len(m.pairs) == 1 })
	lv.wants(":e пусто", "*")
	if n := lv.luaResult(`local n = 0 for _, b in ipairs(vim.api.nvim_list_bufs()) do if vim.api.nvim_buf_get_name(b):match('database$') then n = n + 1 end end return n`); toInt(n) != 0 {
		t.Fatal("текст базы остался в Neovim")
	}

	// Изменение снаружи видно само.
	os.WriteFile(filepath.Join(lv.m.base, "Книги/СССР/Новая.md"), []byte("---\nоценка: 10\n---\n"), 0o600)
	lv.pump("новая строка", func(m model) bool { return strings.HasPrefix(rowNames(m), "Новая") })

	// Базу переименовали — вкладка и курсор те же; сменили окончание — текст.
	down := tea.KeyPressMsg{Code: tea.KeyDown}
	lv.typ(down, down, down) // первая — на первую строку
	lv.update(lv.m.renameTest(db, "Полка.database")())
	lv.pump("переименована", func(m model) bool { return shown(m) && m.table() == "Полка.database" && m.shownTable().row == 2 })
	lv.update(lv.m.renameTest("Полка.database", "Полка.md")())
	lv.pump("стала текстом", func(m model) bool { return m.table() == "" && m.file == "Полка.md" && screenHas("version")(m) })
	lv.update(lv.m.renameTest("Полка.md", "Полка.database")())
	lv.pump("снова таблица", shown)
	lv.wants("текст убран", "*")

	// Neovim упал — таблица на месте.
	lv.m.ed.lua("vim.cmd('cquit!')")
	lv.pump("перезапуск", func(m model) bool { return len(m.restarts) == 1 })
	lv.settle()
	if !shown(lv.m) {
		t.Fatal("таблица пропала")
	}
}

func tabsIs(m model, tabs ...string) bool { return slices.Equal(m.tabs, tabs) }

// renameTest — переименование, как из поля имени.
func (m model) renameTest(from, to string) tea.Cmd {
	return m.runOp(func(base string) (treeOpMsg, []step, [][2]string, []string) {
		steps, moves, err := moveWithLayers(base, from, to)
		return treeOpMsg{err: err}, steps, moves, nil
	})
}

// Вкладки прошлого запуска: база — таблицей, в пару не попадает.
func TestTableRestore(t *testing.T) {
	b := treeBase(t)
	writeBooks(t, b)
	os.WriteFile(filepath.Join(b, TreeFile), []byte(`{"tabs":[{"file":"а.md","num":1,"pair":"Книги.database"},{"file":"Книги.database","num":2}],"tab":1}`), 0o600)
	tabs, _, pairs, tab := loadTabs(b)
	if len(pairs) != 0 || !slices.Contains(tabs, "Книги.database") || tab >= len(tabs) {
		t.Fatal(tabs, pairs, tab)
	}
}

// Большая папка: первое чтение — в фоне, повторное почти даром, а интерфейс не
// замирает.
func TestTableBig(t *testing.T) {
	b := t.TempDir()
	os.MkdirAll(filepath.Join(b, "Книги"), 0o700)
	os.WriteFile(filepath.Join(b, "Книги.database"), []byte(booksText), 0o600)
	for i := range 10000 {
		os.WriteFile(filepath.Join(b, fmt.Sprintf("Книги/книга %05d.md", i)), []byte(fmt.Sprintf("---\nавтор: Автор %d\nоценка: %d\nжанр: [роман, фантастика]\n---\nтекст\n", i%100, i%10)), 0o600)
	}
	m := treeModel(t, b)
	m.width, m.height, m.open, m.focus = 130, 40, true, focusEditor
	m.tabs, m.nums = []string{"Книги.database"}, []int{1}
	took := func(what string, lim time.Duration, f func()) {
		start := time.Now()
		f()
		d := time.Since(start)
		t.Logf("%-32s %v", what, d)
		if d > lim {
			t.Errorf("%s: %v — дольше %v", what, d, lim)
		}
	}
	read := readTable(b, "Книги.database", m.noteCache, nil)
	var msg tea.Msg
	took("первое чтение (в фоне)", 5*time.Second, func() { msg = read() })
	took("повторное (в фоне)", time.Second, func() { read() })
	mm, _ := m.Update(nil)
	took("в таблицу", 500*time.Millisecond, func() { mm, _ = mm.(model).Update(msg) })
	took("то же ещё раз", 50*time.Millisecond, func() { mm, _ = mm.(model).Update(msg) })
	took("клавиша", BigLimit, func() { mm, _ = mm.(model).Update(tea.KeyPressMsg{Code: tea.KeyPgDown}) })
	took("кадр", 50*time.Millisecond, func() { mm.(model).render() })
	big := mm.(model)
	big.set.Write = true
	big.shownTable().moveTo(5000, 2)
	var cmd tea.Cmd
	mm, _ = big.Update(txt("7")[0])
	took("правка заметки", 300*time.Millisecond, func() { mm, cmd = mm.(model).Update(enterKey) })
	took("запись и чтение (в фоне)", 2*time.Second, func() { mm = drive(t, mm.(model), firstMsg(cmd)) })
	if big.shownTable().pending != 0 {
		t.Error("правка не записана")
	}
	mm, _ = mm.(model).Update(keyed("ctrl+a"))
	mm, _ = mm.(model).Update(txt("я")[0])
	took("новая запись", 300*time.Millisecond, func() { mm, _ = mm.(model).Update(enterKey) })
	mm.(model).jobs.wait(time.Second)
}

// Стрелки сортировки: картинкой, когда она уже у терминала; картинки у
// направлений разные.
func TestSortPairPicture(t *testing.T) {
	m := tableModel(t, 130, 14)
	if s := ansi.Strip(m.render()); !strings.Contains(s, "⇑⇓") {
		t.Fatal(s)
	}
	m.cw, m.ch, m.ready = 10, 24, true
	m.sortPics.Delivered(m.syncSortPics()().(tea.RawMsg))
	s := m.render()
	if strings.ContainsAny(ansi.Strip(s), "⇑⇓┼") {
		t.Fatal("стрелки и стыки не картинкой")
	}
	for i, r := range strings.Split(s, "\n")[:13] {
		if lipgloss.Width(r) != 130 {
			t.Errorf("строка %d шириной %d", i, lipgloss.Width(r))
		}
	}
}

// firstMsg — ответ команды; в пачке — первой её части.
func firstMsg(cmd tea.Cmd) tea.Msg {
	msg := cmd()
	if b, ok := msg.(tea.BatchMsg); ok {
		return firstMsg(b[0])
	}
	return msg
}

// Линия под строкой — подчёркивание: строк на экране столько же; у нижней строки
// окна её нет, там рамка.
func TestTableLines(t *testing.T) {
	for _, h := range []int{30, tableHead + 5} { // во втором окне нижняя строка — у рамки
		m := shelf(t, 130, h)
		l := m.layout()
		tb, rows := m.shownTable(), m.tableRows(m.st, l)
		if len(tb.rows) < 2 {
			t.Fatal(len(tb.rows))
		}
		for i, r := range rows {
			lined := strings.Contains(r, "\x1b[4;") || strings.Contains(r, "\x1b[4m") || strings.Contains(r, ";4;")
			if want := i >= tableHead && i < tableHead+len(tb.rows) && i < l.h-1; lined != want {
				t.Errorf("окно %d, строка %d из %d: линия %v\n%q", h, i, l.h, lined, r)
			}
		}
	}
}
