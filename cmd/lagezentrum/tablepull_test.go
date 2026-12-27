package main

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// headX — середина заголовка столбца поля field на экране.
func headX(t *testing.T, m model, field string) int {
	t.Helper()
	tb, l := m.shownTable(), m.layout()
	for _, s := range tb.spans(l.editW) {
		if s.col == tb.column(field) {
			return l.editX + s.x + s.w/2
		}
	}
	t.Fatalf("столбца %q не видно", field)
	return 0
}

func pullMouse(t *testing.T, m model, kind string, x int) model {
	t.Helper()
	ms := tea.Mouse{X: x, Y: tableHead - 1, Button: tea.MouseLeft}
	switch kind {
	case "press":
		return drive(t, m, tea.MouseClickMsg(ms))
	case "move":
		return drive(t, m, tea.MouseMotionMsg(ms))
	}
	return drive(t, m, tea.MouseReleaseMsg(ms))
}

func TestTablePull(t *testing.T) {
	m := withMenu(t, 160, 40)
	m = tkeys(t, row(t, m, "columns"), "enter")
	order := func(want string) {
		t.Helper()
		if got := shownFields(m); got != want {
			t.Fatalf("%s\nнужно\n%s", got, want)
		}
	}
	const was = "name автор оценка куплено прочитано статус жанр folder"
	// Щелчок ничего не пишет.
	m = pullMouse(t, m, "press", headX(t, m, "оценка"))
	m = pullMouse(t, m, "release", headX(t, m, "оценка"))
	if get(t, m.base, "Полка.database") != shelfText || m.shownTable().pull != nil {
		t.Fatal("щелчок")
	}
	// Тянут: порядок меняется сразу, и в меню тоже, на диск — когда отпустят.
	m = tkeys(t, on(t, m, "Дюна", "оценка"), "")
	m = pullMouse(t, m, "press", headX(t, m, "автор"))
	for x, to := headX(t, m, "автор"), headX(t, m, "прочитано"); x <= to; x++ {
		m = pullMouse(t, m, "move", x)
		now := shownFields(m)
		if m = pullMouse(t, m, "move", x); shownFields(m) != now {
			t.Fatal("столбцы скачут под неподвижной мышью")
		}
	}
	order("name оценка куплено прочитано автор статус жанр folder")
	if s := menuText(m); strings.Index(s, "● прочитано") > strings.Index(s, "● автор") {
		t.Fatal(s)
	}
	if tb := m.shownTable(); tb.fields[tb.col].Name != "оценка" || get(t, m.base, "Полка.database") != shelfText {
		t.Fatal("курсор ушёл или записано раньше времени")
	}
	// Файл перечитали посреди движения — столбец там же.
	put(t, m.base, "Полка.database", shelfText+"\n")
	m = drive(t, m, tableChangedMsg{base: m.base})
	order("name оценка куплено прочитано автор статус жанр folder")
	m = pullMouse(t, m, "release", headX(t, m, "автор"))
	order("name оценка куплено прочитано автор статус жанр folder")
	if f := disk(t, m).Views[0].Fields; f[3].Name != "автор" {
		t.Fatal(f)
	}
	m = tkeys(t, m, "ctrl+z")
	order(was)

	// Обратно налево, до самого края: имя — такой же столбец.
	m = pullMouse(t, m, "press", headX(t, m, "жанр"))
	m = pullMouse(t, m, "move", m.layout().editX+1)
	order("жанр name автор оценка куплено прочитано статус folder")
	m = tkeys(t, m, "esc")
	order(was)
	m = pullMouse(t, m, "release", m.layout().editX+1)
	order(was)
	m = pullMouse(t, m, "press", headX(t, m, "file.name"))
	m = pullMouse(t, m, "move", headX(t, m, "автор"))
	m = pullMouse(t, m, "release", headX(t, m, "file.name"))
	order("автор name оценка куплено прочитано статус жанр folder")
	if f := disk(t, m).Views[0].Fields; f[1].Name != "file.name" {
		t.Fatal(f)
	}
	m = tkeys(t, m, "ctrl+z")
	order(was)

	// Кнопку отпустили за окном: следующее движение — уже без неё.
	m = pullMouse(t, m, "press", headX(t, m, "автор"))
	m = pullMouse(t, m, "move", headX(t, m, "оценка"))
	m = drive(t, m, tea.MouseMotionMsg{X: 60, Y: 9})
	order("name оценка автор куплено прочитано статус жанр folder")
	if m.shownTable().pull != nil {
		t.Fatal("не отпущен")
	}
	m.set.Write = false
	if m = pullMouse(t, m, "press", headX(t, m, "автор")); m.shownTable().pull != nil {
		t.Fatal("в read")
	}
}

// Столбцов больше, чем влезает: у края таблица прокручивается за столбцом.
func TestTablePullEdge(t *testing.T) {
	m := shelf(t, 60, 20)
	l := m.layout()
	if len(m.shownTable().spans(l.editW)) > len(m.shownTable().fields) {
		t.Fatal("всё влезло: проверять нечего")
	}
	m = pullMouse(t, m, "press", headX(t, m, "автор"))
	for range 12 {
		m = pullMouse(t, m, "move", l.editX+l.editW-1)
		if s := ansi.Strip(m.render()); !strings.Contains(s, "автор") {
			t.Fatal("столбец ушёл за край\n" + s)
		}
	}
	if got := shownFields(m); got != "name оценка куплено прочитано статус жанр folder автор" {
		t.Fatal(got)
	}
	for range 12 {
		m = pullMouse(t, m, "move", l.editX+1)
	}
	if got := shownFields(m); got != "автор name оценка куплено прочитано статус жанр folder" || m.shownTable().first != 0 {
		t.Fatal(got, m.shownTable().first)
	}
	for x := l.editX + 1; !strings.HasPrefix(shownFields(m), "name автор") && x < l.editX+l.editW; x++ {
		m = pullMouse(t, m, "move", x)
	}
	m = pullMouse(t, m, "release", l.editX+1)
	if get(t, m.base, "Полка.database") != shelfText {
		t.Fatal("вернули на место, а записалось")
	}
}

// pullMenu — меню со столбцами и мышь над ним.
type pullMenu struct {
	t *testing.T
	m model
	x int
}

func (p *pullMenu) y(field string) int {
	p.t.Helper()
	for i, r := range p.m.shownTable().sideRows(true) {
		if r.key == "c:"+field {
			return i - p.m.shownTable().side.top + 1
		}
	}
	p.t.Fatal("нет строки", field)
	return 0
}

func (p *pullMenu) mouse(kind string, y int) {
	p.t.Helper()
	ms := tea.Mouse{X: p.x, Y: y, Button: tea.MouseLeft}
	switch kind {
	case "press":
		p.m = drive(p.t, p.m, tea.MouseClickMsg(ms))
	case "move":
		p.m = drive(p.t, p.m, tea.MouseMotionMsg(ms))
	default:
		p.m = drive(p.t, p.m, tea.MouseReleaseMsg(ms))
	}
}

func (p *pullMenu) order(want string) {
	p.t.Helper()
	if got := shownFields(p.m); got != want {
		p.t.Fatalf("%s\nнужно\n%s", got, want)
	}
}

// line — какой столбец стоит под линией; "" — линии нет.
func (p *pullMenu) line(want string) {
	p.t.Helper()
	tb := p.m.shownTable()
	got := ""
	if _, gap, ok := p.m.sidePlace(tb); ok {
		got = tb.sideRows(true)[gap].text
	}
	if got != want {
		p.t.Fatalf("линия над %q, нужно %q", got, want)
	}
}

// В боковом меню столбец тянут за его строку, как файл в дереве: место
// показывает линия, переезжает он, когда отпустили.
func TestSidePull(t *testing.T) {
	m := withMenu(t, 160, 40)
	p := &pullMenu{t, tkeys(t, row(t, m, "columns"), "enter"), m.layout().sideX + 12}
	const was = "name автор оценка куплено прочитано статус жанр folder"
	p.mouse("press", p.y("автор"))
	p.line("")
	p.mouse("move", p.y("прочитано"))
	p.line("статус") // вниз — под строкой
	p.order(was)
	// Без картинок — подчёркнута строка над границей.
	for i, r := range p.m.sideRows(p.m.st, p.m.layout()) {
		if strings.HasPrefix(r, "\x1b[4m") != (i+1 == p.y("прочитано")) {
			t.Fatalf("строка %d: %q", i, r)
		}
	}
	p.mouse("release", p.y("прочитано"))
	p.order("name оценка куплено прочитано автор статус жанр folder")
	if disk(t, p.m).Views[0].Fields[3].Name != "автор" || p.m.shownTable().side.cur != "c:автор" {
		t.Fatal("не записано или курсор ушёл")
	}
	p.mouse("press", p.y("статус"))
	p.mouse("move", p.y("куплено"))
	p.line("куплено") // вверх — над ней
	p.mouse("move", p.y("статус"))
	p.line("") // на своём месте
	p.mouse("release", p.y("статус"))
	p.order("name оценка куплено прочитано автор статус жанр folder") // и это не щелчок
	p.m = tkeys(t, p.m, "ctrl+z")
	p.order(was)

	// Ниже показанных — последний, выше — первый, мимо меню — никуда.
	p.mouse("press", p.y("оценка"))
	p.mouse("move", 38)
	p.line("changed")
	p.mouse("move", 1)
	p.line("name")
	x := p.x
	p.x = 60
	p.mouse("move", 5)
	p.line("")
	p.mouse("release", 5)
	p.order(was)
	p.x = x
	p.mouse("press", p.y("оценка"))
	p.mouse("move", 38)
	p.m = tkeys(t, p.m, "esc")
	p.line("")
	p.mouse("release", 38)
	p.order(was)

	// Раскрытый — вместе со своими строками.
	p.m = tkeys(t, row(t, p.m, "c:статус"), "right")
	p.mouse("press", p.y("автор"))
	p.mouse("move", p.y("статус")+1)
	p.line("жанр")
	p.mouse("release", p.y("статус")+1)
	p.order("name оценка куплено прочитано статус автор жанр folder")
	p.m = tkeys(t, p.m, "ctrl+z")

	// Щелчок — спрятать, у спрятанного — показать.
	p.mouse("press", p.y("жанр"))
	p.order(was)
	p.mouse("release", p.y("жанр"))
	p.order("name автор оценка куплено прочитано статус folder")
	p.mouse("press", p.y("жанр"))
	p.mouse("release", p.y("жанр"))
	p.order(was)
}

// Меню ниже окна: у края оно прокручивается.
func TestSidePullEdge(t *testing.T) {
	m := withMenu(t, 160, 14)
	p := &pullMenu{t, tkeys(t, row(t, m, "columns"), "enter"), m.layout().sideX + 12}
	p.m = tkeys(t, row(t, p.m, "c:автор"), "")
	h := p.m.layout().h
	p.mouse("press", p.y("автор"))
	for range 14 {
		p.mouse("move", h)
	}
	p.line("changed")
	p.mouse("release", h)
	p.order("name оценка куплено прочитано статус жанр folder автор")
	if !strings.Contains(menuText(p.m), "● автор") {
		t.Fatal(menuText(p.m))
	}
	p.mouse("press", p.y("автор"))
	for range 30 {
		p.mouse("move", 1)
	}
	if p.m.shownTable().side.top != 0 {
		t.Fatal(p.m.shownTable().side.top)
	}
	p.mouse("release", 1)
	p.order("автор name оценка куплено прочитано статус жанр folder")
}

// Линию тянут — ярче она вся, вместе со стыками с рамкой и линией под заголовком.
func TestTableLitJoints(t *testing.T) {
	m := shelf(t, 160, 20)
	lit := func(row, x int) bool {
		s := ansi.Cut(strings.Split(m.render(), "\n")[row], x, x+1)
		return strings.Contains(s, tableSep(m.st, true).Render(ansi.Strip(s)))
	}
	s := m.shownTable().spans(m.layout().editW)[1]
	x := m.layout().editX + s.x + s.w
	for _, y := range []int{2, 3} {
		if lit(y, x) {
			t.Fatal("яркая без причины", y)
		}
	}
	m = drive(t, m, tea.MouseClickMsg{X: x, Y: 3, Button: tea.MouseLeft})
	for _, y := range []int{2, 3} {
		if !lit(y, x) {
			t.Fatalf("строка %d не яркая: %q", y, ansi.Cut(strings.Split(m.render(), "\n")[y], x-1, x+2))
		}
	}
	m = drive(t, m, tea.MouseReleaseMsg{X: x, Y: 3, Button: tea.MouseLeft})
	b := m.layout().border() // и граница дерева
	m = drive(t, m, tea.MouseClickMsg{X: b, Y: 9, Button: tea.MouseLeft})
	for _, y := range []int{0, 9, len(strings.Split(m.render(), "\n")) - 2} {
		if !lit(y, b) {
			t.Fatalf("граница, строка %d: %q", y, ansi.Cut(strings.Split(m.render(), "\n")[y], b, b+1))
		}
	}
}
