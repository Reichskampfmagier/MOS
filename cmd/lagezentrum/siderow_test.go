package main

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

const duneLong = "---\nавтор: Герберт\nоценка: 9\nжанр: [роман, фантастика]\n---\n# Начало\n\nПервый *абзац* со ссылкой на [[Мы|Замятина]] и `код`. 2 * 2 = 4\n\n- пункт **важный**\n\n```\n*как есть*\n```\n"

// cardShelf — таблица с открытым экраном row; курсор — на Дюне, фокус в таблице.
func cardShelf(t *testing.T, w, h int) model {
	t.Helper()
	m := shelf(t, w, h)
	put(t, m.base, "Книги/Дюна.md", duneLong)
	put(t, m.base, "Что читать.md", "[[Дюна]]\n")
	put(t, m.base, "Папка/Ещё.md", "про [[Книги/Дюна|неё]]\n")
	m.set.HideSide, m.set.SideW = false, 44
	m = drive(t, m, tableChangedMsg{base: m.base})
	m = drive(t, m, readFiles(m.base, nil, nil, nil)())
	m.shownTable().side.row = true
	return drive(t, on(t, m, "Дюна", "автор"), nil)
}

func TestCard(t *testing.T) {
	m := cardShelf(t, 170, 40)
	if m.layout().sideW != 44 {
		t.Fatal(m.layout().sideW)
	}
	got := menuText(m)
	got = regexp.MustCompile(`\d\d-\d\d-\d{4} \d\d:\d\d`).ReplaceAllString(got, "TODAY CLOCK")
	i, j := strings.Index(got, "today "), strings.Index(got, "\n автор")
	if i < 0 || j < 0 {
		t.Fatal(got)
	}
	got = got[:i] + "NOW" + got[j:]
	want := ` Дюна
 Книги                   changed NOW
 автор        Герберт
 оценка       9
 куплено      ○
 прочитано
 статус
 жанр         роман, фантастика
 folder       Книги
 created      TODAY CLOCK
 changed      TODAY CLOCK
 text ──────────────────────────── 16 words
 Начало

 Первый абзац со ссылкой на Замятина и код.
 2 * 2 = 4

 - пункт важный

 ` + "```" + `
 *как есть*
 ` + "```" + `
 used in ──────────────────────────────── 2
 ▯  Ещё                             Папка
 ▯  Что читать`
	squash := func(s string) string { return strings.Join(strings.Fields(s), " ") }
	if squash(got) != squash(want) {
		t.Fatalf("%s\nнужно\n%s", got, want)
	}
	for i, r := range m.cardRows(m.st, m.shownTable(), m.layout()) {
		if lipgloss.Width(r) != 44 {
			t.Fatal(i, lipgloss.Width(r))
		}
	}
}

// Запись, заголовок, ничего — у экрана.
func TestCardEmpty(t *testing.T) {
	m := cardShelf(t, 170, 40)
	m = drive(t, on(t, m, "Мы", ""), nil)
	if s := menuText(m); !strings.Contains(s, "record") || strings.Contains(s, "text ─") || strings.Contains(s, "used in") || strings.Contains(s, "абзац") {
		t.Fatal(s)
	}
	m = tkeys(t, m, "esc")
	if s := menuText(m); s != "" {
		t.Fatal(s)
	}
	// Заголовок открывает настройки; назад сам экран не возвращается.
	m = tkeys(t, m, "down up")
	if tb := m.shownTable(); !tb.head || tb.side.row || !strings.Contains(menuText(m), "▾ columns") {
		t.Fatal(menuText(m))
	}
	if m.tree.tables["Полка.database"].Row {
		t.Fatal("экран не запомнен")
	}
	m = tkeys(t, m, "down")
	if m.shownTable().side.row {
		t.Fatal("вернулся сам")
	}
	m = tkeys(t, m, "up")
	m.focus = focusSide
	m = tkeys(t, m, "ctrl+alt+left")
	if tb := m.shownTable(); !tb.side.row || !tb.head || menuText(m) != "" {
		t.Fatal("на заголовке экран row пуст", menuText(m))
	}
}

// Экран переключают подписью и клавишей; какой открыт, запоминается; выделение
// снимает только нажатое в настройках.
func TestCardScreens(t *testing.T) {
	m := cardShelf(t, 170, 40)
	m.shownTable().side.row = false
	m = tkeys(t, m, "alt+right ctrl+alt+left")
	if !m.shownTable().side.row || !m.shownTable().picked || !m.tree.tables["Полка.database"].Row {
		t.Fatal("ctrl+alt+left")
	}
	if m.newTable("Полка.database").side.row != true {
		t.Fatal("не запомнен")
	}
	m = tkeys(t, m, "ctrl+alt+left down up")
	if !m.shownTable().side.row || !m.shownTable().picked {
		t.Fatal("выделение снято")
	}
	m = tkeys(t, m, "ctrl+alt+right")
	if m.shownTable().side.row || !m.shownTable().picked {
		t.Fatal("ctrl+alt+right")
	}
	top := topRow(m)
	if !strings.HasSuffix(strings.TrimRight(top, "─┐"), "┬─ row  table ") {
		t.Fatal(top)
	}
	at := func(s string) int { return ansi.StringWidth(top[:strings.LastIndex(top, s)]) }
	m = drive(t, m, tea.MouseClickMsg{X: at("row"), Y: 0, Button: tea.MouseLeft})
	if !m.shownTable().side.row {
		t.Fatal("щелчок row")
	}
	m = drive(t, m, tea.MouseClickMsg{X: at("table"), Y: 0, Button: tea.MouseLeft})
	if m.shownTable().side.row || !m.shownTable().picked {
		t.Fatal("щелчок table")
	}
	if m = tkeys(t, m, "down"); m.shownTable().picked {
		t.Fatal("в настройках нажали — выделения нет")
	}
	// Сочетание в тексте переключает вкладки, а не экран.
	m.focus = focusEditor
	if m = tkeys(t, m, "ctrl+alt+left"); m.shownTable().side.row {
		t.Fatal("из таблицы")
	}
}

// Свойства правятся на экране, и спрятанные; Tab — к соседнему; отмена общая.
func TestCardEdit(t *testing.T) {
	m := cardShelf(t, 170, 40)
	m = tkeys(t, m, "alt+right")
	if m.shownTable().card.cur != "p:автор" {
		t.Fatal(m.shownTable().card.cur)
	}
	m = tkeys(t, m, "enter")
	if f := m.shownTable().field; f == nil || !f.side || !strings.Contains(menuText(m), "Герберт") || strings.Contains(strings.Join(tableText(m), "\n"), "Герберт▏") {
		t.Fatal(menuText(m))
	}
	m = tkeys(t, m, "ctrl+backspace 'Фрэнк tab ctrl+backspace '7 enter")
	if s := get(t, m.base, "Книги/Дюна.md"); !strings.Contains(s, "автор: Фрэнк\nоценка: 7") || m.focus != focusSide || m.shownTable().fieldName(m.shownTable().col) != "автор" {
		t.Fatal(s, m.err)
	}
	m = tkeys(t, m, "ctrl+z ctrl+z")
	if s := get(t, m.base, "Книги/Дюна.md"); s != duneLong {
		t.Fatal(s)
	}
	// Неподходящее держит поле.
	m = tkeys(t, m, "enter")
	m = tkeys(t, m, "esc down enter ctrl+backspace 'abc enter")
	if m.editing() == nil || m.err == "" {
		t.Fatal("буквы в числе")
	}
	m = tkeys(t, m, "esc")
	// Спрятанный столбец, список и щелчки.
	tb := m.shownTable()
	db := tb.db.Clone()
	for i := range db.Views[0].Fields {
		db.Views[0].Fields[i].Hidden = db.Views[0].Fields[i].Name == "статус"
	}
	text, _ := db.Format()
	put(t, m.base, "Полка.database", text)
	m = drive(t, m, tableChangedMsg{base: m.base})
	tb = m.shownTable()
	if tb.column("статус") >= 0 {
		t.Fatal("не спрятан")
	}
	l, y := m.layout(), 0
	for i, x := range tb.card.lines {
		if x.name == "статус" {
			y = i + 1 - tb.card.top
		}
	}
	click := tea.MouseClickMsg{X: l.sideX + 15, Y: y, Button: tea.MouseLeft}
	m = drive(t, drive(t, m, click), click)
	if f := m.editing(); f == nil || !strings.Contains(menuText(m), "читаю") {
		t.Fatal(menuText(m))
	}
	pick := click
	pick.Y += 4 // рамка списка, «готово», «хочу», «читаю»
	m = drive(t, m, pick)
	if s := get(t, m.base, "Книги/Дюна.md"); !strings.Contains(s, "статус: читаю") {
		t.Fatal(s, menuText(m))
	}
	// Дата: календарь — в панели.
	m = tkeys(t, m, "'x")
	m.shownTable().card.cur = "p:прочитано"
	m = tkeys(t, m, "enter")
	if s := menuText(m); !strings.Contains(s, "Mo  Tu") {
		t.Fatal(s)
	}
	m = tkeys(t, m, "enter")
	if s := get(t, m.base, "Книги/Дюна.md"); !strings.Contains(s, "прочитано: "+time.Now().Format("2006-01-02")) {
		t.Fatal(s)
	}
	was := get(t, m.base, "Книги/Дюна.md")
	m.set.Write = false
	if m = tkeys(t, m, "enter ctrl+z"); m.editing() != nil || get(t, m.base, "Книги/Дюна.md") != was {
		t.Fatal("read")
	}
}

// ↑↓ — по свойствам, дальше листается текст, за ним — файлы из used in.
func TestCardScroll(t *testing.T) {
	m := cardShelf(t, 170, 12)
	var long strings.Builder
	for i := range 40 {
		fmt.Fprintf(&long, "строка %d\n\n", i)
	}
	put(t, m.base, "Книги/Дюна.md", "---\nавтор: Герберт\n---\n"+long.String())
	m = drive(t, m, tableChangedMsg{base: m.base})
	m = tkeys(t, m, "alt+right")
	c, h := &m.shownTable().card, m.layout().h
	n := 0
	for ; c.cur != "u:Что читать.md" && n < 200; n++ {
		m = tkeys(t, m, "down")
	}
	if n < 40 || n > len(c.lines) {
		t.Fatal("шагов вниз", n, len(c.lines))
	}
	if _, ok := c.seen(h); !ok || c.top != len(c.lines)-h {
		t.Fatal(c.top, len(c.lines), h)
	}
	for range len(c.lines) {
		m = tkeys(t, m, "up")
	}
	if c.top != 0 || c.cur != "p:автор" {
		t.Fatal(c.top, c.cur)
	}
	m = tkeys(t, m, "end")
	if c.cur != "u:Что читать.md" {
		t.Fatal(c.cur)
	}
	m = tkeys(t, m, "home")
	if c.top != 0 || c.cur != "p:автор" {
		t.Fatal(c.top, c.cur)
	}
	// Уехавший за край не правится.
	m = tkeys(t, m, "pagedown pagedown enter")
	if m.editing() != nil {
		t.Fatal("правится невидимое", c.top, c.cur, h)
	}
	l := m.layout()
	m = drive(t, m, tea.MouseWheelMsg{X: l.sideX + 5, Y: 5, Button: tea.MouseWheelUp})
	if top := 2*(h-1) - 3; c.top != top {
		t.Fatal(c.top, top)
	}
	// Другая строка — экран сначала.
	m.focus = focusEditor
	m = tkeys(t, m, "down")
	if c.top != 0 {
		t.Fatal(c.top)
	}
}

// Любой размер: кадр ровный.
func TestCardSizes(t *testing.T) {
	m := cardShelf(t, 170, 40)
	for w := MinW; w < 180; w += 13 {
		for _, h := range []int{MinH, 11, 30} {
			for _, f := range []focus{focusEditor, focusSide} {
				m.width, m.height, m.focus = w, h, f
				m = drive(t, m, nil)
				for i, r := range strings.Split(m.render(), "\n")[:h-1] {
					if lipgloss.Width(r) != w {
						t.Fatalf("%d×%d: строка %d шириной %d", w, h, i, lipgloss.Width(r))
					}
				}
			}
		}
	}
}

func TestBodyLines(t *testing.T) {
	for in, want := range map[string]string{
		"a **b** *c* ~~d~~ ==e== `f`": "a b c d e f",
		"2 * 3 * 4":                   "2 * 3 * 4",
		"* пункт *один*":              "* пункт один",
		"snake_case __x__":            "snake_case __x__",
		"***оба***":                   "оба",
		"## Глава ##":                 "Глава",
		"[[a/b#c]] и [[d|e]]":         "a/b#c и e",
	} {
		if got := bodyLines(in, 80); len(got) != 1 || got[0].text != want {
			t.Errorf("%q: %+v, нужно %q", in, got, want)
		}
	}
	if len(bodyLines("\n \n", 10)) != 0 {
		t.Error("пусто")
	}
}

// Файл из used in открывает только Ctrl+Enter или щелчок с Ctrl — в новой вкладке;
// крупное имя — картинкой, как у заметки.
func TestCardNvim(t *testing.T) {
	lv := newSplit(t, 170, 40)
	b := lv.m.base
	put(t, b, "Полка.database", shelfText)
	put(t, b, "Книги/Дюна.md", duneLong)
	put(t, b, "Что читать.md", "[[Дюна]]\n")
	lv.write()
	lv.update(readTree(b, "", "Книги")())
	lv.update(readFiles(b, nil, nil, nil)())
	lv.pick("Полка.database", enterKey)
	lv.pump("таблица", func(m model) bool { t := m.shownTable(); return t != nil && t.ready && t.pending == 0 && !m.load.busy })
	lv.m.shownTable().side.row = true
	on(t, lv.m, "Дюна", "автор")
	lv.update(nil) // курсор сдвинут мимо клавиш: файл строки читается со следующим сообщением
	lv.pump("файл строки", func(m model) bool {
		return m.shownTable().card.read != nil && len(m.backs.in["Книги/Дюна.md"]) == 1
	})
	lv.press("alt+right end enter")
	lv.settle()
	if len(lv.m.tabs) != 1 {
		t.Fatal("Enter открыл файл", lv.m.tabs)
	}
	lv.press("ctrl+enter")
	lv.pump("файл из used in", tabsAre("Что читать.md", "Полка.database", "Что читать.md"))
	if lv.m.focus != focusEditor {
		t.Fatal(lv.m.focus)
	}
}

// Tab сохранил значение, и строка ушла из вида: чужую на её месте не править.
func TestTabRowGone(t *testing.T) {
	for _, side := range []bool{false, true} {
		m := cardShelf(t, 170, 40)
		text := strings.Replace(shelfText, `"sort":[{"field":"file.name"}]`, `"sort":[{"field":"file.name"}],"filter":[{"field":"автор","op":"contains","value":"т"}]`, 1)
		put(t, m.base, "Полка.database", text)
		m = drive(t, m, tableChangedMsg{base: m.base})
		m = drive(t, on(t, m, "Аэлита", "автор"), nil)
		was := get(t, m.base, "Книги/Дюна.md")
		if side {
			m = tkeys(t, m, "alt+right")
			m.shownTable().card.cur = "p:автор"
		}
		m = tkeys(t, m, "enter ctrl+backspace")
		for _, k := range txt("Лем") {
			m = drive(t, m, k)
		}
		m = tkeys(t, m, "tab")
		if tb := m.shownTable(); tb.field != nil || len(tb.rows) != 1 {
			t.Fatal(side, tb.field, len(tb.rows))
		}
		if get(t, m.base, "Книги/Дюна.md") != was || !strings.Contains(get(t, m.base, "Полка.database"), "Лем") {
			t.Fatal(side, "записано не туда")
		}
	}
}

// Столбец тянут — итог идёт с ним; последний столбец сужается за край заголовка.
func TestLastEdge(t *testing.T) {
	m := cardShelf(t, 170, 40)
	tb := m.shownTable()
	must := func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	}
	must(tb.db.SetTotal(0, "автор", "count"))
	tb.build()
	want := tb.totals[1]
	tb.shift(1, 3)
	if tb.totals[3] != want || tb.totals[1] == want {
		t.Fatal(tb.totals)
	}
	tb.build()
	l := m.layout()
	x := l.editX + l.editW - 1
	col, w, ok := m.tableEdge(x, tableHead-1)
	if !ok || col != len(tb.fields)-1 {
		t.Fatal(col, w, ok)
	}
	if _, _, ok := m.tableEdge(x, tableHead+1); ok {
		t.Fatal("в строках это ячейка")
	}
	m = drive(t, m, tea.MouseClickMsg{X: x, Y: tableHead - 1, Button: tea.MouseLeft})
	m = drive(t, m, tea.MouseMotionMsg{X: x - 1, Y: tableHead - 1, Button: tea.MouseLeft})
	m = drive(t, m, tea.MouseReleaseMsg{X: x - 1, Y: tableHead - 1, Button: tea.MouseLeft})
	if f := m.shownTable().db.Fields(0); f[col].Width != w-2 {
		t.Fatal(f, w)
	}
}
