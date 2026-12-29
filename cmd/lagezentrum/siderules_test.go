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

	"mos/internal/database"
)

// section — строки раздела меню name, без отступа меню.
func section(m model, name string) string {
	var out []string
	in := false
	for _, r := range strings.Split(menuText(m), "\n") {
		if t := strings.TrimLeft(r, " ›▸▾"); len(r) > 1 && r[len(r)-len(strings.TrimLeft(r, " ›")):] != "" && strings.ContainsAny(string([]rune(r)[1]), "▸▾") {
			if in = strings.HasPrefix(t, name); in {
				continue
			}
		}
		if in {
			out = append(out, string([]rune(r)[1:]))
		}
	}
	return strings.Join(out, "\n")
}

func filterKey(at ...int) string { return ruleAt{"", at}.key() }

func TestFilter(t *testing.T) {
	m := withMenu(t, 130, 40)
	m = tkeys(t, row(t, m, "filter"), "ctrl+a 'оцен enter")
	if !strings.Contains(menuText(m), "\n     оценка\n›      ○ is\n       ○ not") { // у нового условия выбранного ещё нет
		t.Fatal(menuText(m))
	}
	m = tkeys(t, m, "down down enter 'x enter")
	if m.err == "" || m.sideInput() == nil {
		t.Fatal("не число")
	}
	m = tkeys(t, m, "backspace '7 enter")
	if m.shownTable().side.cur != filterKey(0) || rowNames(m) != "Дюна" || section(m, "filter") != "    оценка > 7\n    + add" {
		t.Fatalf("%q %s\n%s", m.shownTable().side.cur, rowNames(m), section(m, "filter"))
	}
	if f := disk(t, m).Views[0].Filter; len(f) != 1 || f[0].Field != "оценка" || f[0].Op != database.More || f[0].Value != "7" {
		t.Fatal(f)
	}
	// Правка: по частям, прежнее уже выбрано.
	m = tkeys(t, m, "enter enter enter ctrl+backspace '1 enter")
	if f := disk(t, m).Views[0].Filter; f[0].Value != "1" || f[0].Op != database.More || f[0].Field != "оценка" {
		t.Fatal(f)
	}
	// Другое поле: прежнее значение не подходит — поле пустое.
	m = tkeys(t, m, "enter ctrl+backspace 'прочит enter")
	if ops := m.shownTable().side.input.list; slices.ContainsFunc(ops, func(it sideItem) bool { return it.name == "contains" }) {
		t.Fatal("contains у даты")
	}
	m = tkeys(t, m, "esc")
	if f := disk(t, m).Views[0].Filter; f[0].Field != "оценка" || m.shownTable().side.cur != filterKey(0) {
		t.Fatal("Esc изменил условие", f)
	}
	m = tkeys(t, m, "enter ctrl+backspace 'прочит enter enter")
	m = tkeys(t, m, "ctrl+backspace '24-12-1990 enter")
	if f := disk(t, m).Views[0].Filter; f[0].Value != "1990-12-24" || !strings.Contains(section(m, "filter"), "24-12-1990") {
		t.Fatal(f, section(m, "filter"))
	}
	// empty — без значения; галочка — из двух.
	m = tkeys(t, m, "enter enter down down down down enter")
	if f := disk(t, m).Views[0].Filter; f[0].Op != database.Empty || f[0].Value != "" || rowNames(m) != "Аэлита, Дюна, Мы" {
		t.Fatal(f, rowNames(m))
	}
	m = tkeys(t, m, "enter ctrl+backspace 'купл enter down enter")
	if f := disk(t, m).Views[0].Filter; f[0].Field != "куплено" || f[0].Value != "true" || section(m, "filter") != "    куплено is ●\n    + add" {
		t.Fatal(f, section(m, "filter"))
	}
	m = tkeys(t, m, "x")
	if !strings.Contains(menuText(m), "delete?") {
		t.Fatal(menuText(m))
	}
	m = tkeys(t, m, "enter")
	if len(disk(t, m).Views[0].Filter) != 0 || rowNames(m) != "Аэлита, Дюна, Мы" {
		t.Fatal(rowNames(m))
	}
	for range len(m.shownTable().log.undo) {
		m = tkeys(t, m, "ctrl+z")
	}
	if get(t, m.base, "Полка.database") != shelfText || m.err != "" {
		t.Fatal(m.err)
	}
}

func TestFilterGroups(t *testing.T) {
	m := withMenu(t, 130, 40)
	m = tkeys(t, row(t, m, "filter"), "ctrl+a 'any enter")
	if in := m.shownTable().side.input; in == nil || in.at != "+"+filterKey(0) {
		t.Fatal("в новой группе не спросили условие")
	}
	m = tkeys(t, m, "'авт enter enter 'лем enter")
	m = tkeys(t, m, "ctrl+a 'авт enter enter down enter")
	if d := disk(t, m).Views[0].Filter; len(d) != 1 || len(d[0].Rules) != 2 || d[0].Rules[0].Value != "лем" || d[0].Rules[1].Value == "" {
		t.Fatal(d)
	}
	v := disk(t, m).Views[0].Filter[0].Rules[1].Value
	if want := "  ▾ any of\n      автор is лем\n      автор is " + v + "\n    + add"; section(m, "filter") != want {
		t.Fatalf("%s\nнужно\n%s", section(m, "filter"), want)
	}
	// Недописанное не действует и ничего не прячет.
	m = tkeys(t, row(t, m, "+"+filterKey()), "enter 'жанр enter enter enter")
	if d := disk(t, m).Views[0].Filter; len(d) != 2 {
		t.Fatal(d)
	}
	m = tkeys(t, m, "alt+up alt+up")
	if d := disk(t, m).Views[0].Filter; len(d) != 1 || len(d[0].Rules) != 3 || d[0].Rules[1].Field != "жанр" || m.shownTable().side.cur != filterKey(0, 1) {
		t.Fatal(d, m.shownTable().side.cur)
	}
	m = tkeys(t, m, "alt+up alt+up alt+up")
	if d := disk(t, m).Views[0].Filter; len(d) != 2 || d[0].Field != "жанр" || m.shownTable().side.cur != filterKey(0) {
		t.Fatal(d)
	}
	// Вид группы.
	m = tkeys(t, row(t, m, filterKey(1)), "enter down enter")
	if d := disk(t, m).Views[0].Filter; d[1].Group != database.None || len(d[1].Rules) != 2 {
		t.Fatal(d)
	}
	m = tkeys(t, m, "left")
	if strings.Contains(section(m, "filter"), "лем") {
		t.Fatal("группа не свернулась")
	}
	m = tkeys(t, m, "right down left")
	if m.shownTable().side.cur != filterKey(1) {
		t.Fatal("← из условия — к его группе:", m.shownTable().side.cur)
	}
	m = tkeys(t, m, "x enter")
	if d := disk(t, m).Views[0].Filter; len(d) != 1 {
		t.Fatal(d)
	}
	m = tkeys(t, m, "ctrl+z")
	if d := disk(t, m).Views[0].Filter; len(d) != 2 || len(d[1].Rules) != 2 {
		t.Fatal(d)
	}
	m.set.Write = false
	was := get(t, m.base, "Полка.database")
	m = tkeys(t, row(t, m, filterKey(1)), "enter alt+up x enter ctrl+a")
	if get(t, m.base, "Полка.database") != was || m.sideInput() != nil {
		t.Fatal("read")
	}
}

// Фильтр сменили — созданная раньше строка больше не исключение.
func TestFilterKeep(t *testing.T) {
	m := withMenu(t, 130, 40)
	m = tkeys(t, row(t, m, "filter"), "ctrl+a 'оцен enter down down enter '7 enter alt+left")
	m = tkeys(t, m, "ctrl+a 'Дом enter")
	if rowNames(m) != "Дом, Дюна" {
		t.Fatal(rowNames(m))
	}
	m = tkeys(t, m, "esc alt+right")
	m = tkeys(t, row(t, m, filterKey(0)), "enter enter enter ctrl+backspace '6 enter")
	if rowNames(m) != "Дюна" {
		t.Fatal(rowNames(m))
	}
}

func TestSource(t *testing.T) {
	m := withMenu(t, 130, 40)
	b := m.base
	put(t, b, "Архив/Статьи/Лес.md", "---\nтип: книга\n---\n")
	put(t, b, "Архив/Статьи/Лом.md", "---\nтип: статья\n---\n")
	os.MkdirAll(filepath.Join(b, "Архив/Лес.md.layers"), 0o700)
	os.MkdirAll(filepath.Join(b, "Архив/.скрытая"), 0o700)
	m = tkeys(t, row(t, m, "source"), "enter")
	if section(m, "source") != "  ▸ Книги\n    + add\n    ────────────────────────\n    new files            ask\n    file type            ask" {
		t.Fatalf("%q", section(m, "source"))
	}
	// Линию курсор перешагивает, а щелчок по ней ничего не делает.
	m = tkeys(t, row(t, m, "+source"), "down")
	if cur := m.shownTable().side.cur; cur != "new" {
		t.Fatal("вниз через линию:", cur)
	}
	line := slices.IndexFunc(m.shownTable().sideRows(true), func(r sideRow) bool { return r.kind == rowLine })
	m, _ = m.sideClick(tea.Mouse{X: m.layout().sideX + 8, Y: line - m.shownTable().side.top + 1})
	if s := m.shownTable().side; s.cur != "new" || s.input != nil {
		t.Fatal("щелчок по линии:", s.cur)
	}
	m = tkeys(t, m, "up")
	if cur := m.shownTable().side.cur; cur != "+source" {
		t.Fatal("вверх через линию:", cur)
	}
	m = tkeys(t, m, "ctrl+a")
	var names []string
	for _, it := range m.shownTable().side.input.list {
		names = append(names, it.name)
	}
	if s := strings.Join(names, " "); !strings.HasPrefix(s, "/ ") || !strings.Contains(s, "Архив/Статьи") || strings.Contains(s, "layers") || strings.Contains(s, "скрытая") || slices.Contains(names, "Книги") || slices.Contains(names, "ссылка") {
		t.Fatal(s)
	}
	m = tkeys(t, m, "'нетпапки enter")
	if m.err == "" {
		t.Fatal("несуществующая папка")
	}
	m = tkeys(t, m, "ctrl+backspace 'стат enter")
	if m.shownTable().side.cur != sourceKey("Архив/Статьи") || rowNames(m) != "Аэлита, Дюна, Лес, Лом, Мы" {
		t.Fatal(m.shownTable().side.cur, rowNames(m), m.err)
	}
	// Условие источника — по свойству без столбца; заметка без него ушла.
	m = tkeys(t, m, "right down enter 'тип enter enter 'книга enter")
	if rowNames(m) != "Аэлита, Дюна, Лес, Мы" || disk(t, m).Sources[1].Rules[0].Field != "тип" {
		t.Fatal(rowNames(m), m.err)
	}
	// Свойство предлагается и тогда, когда условие уже никого не пускает.
	m = tkeys(t, m, "enter enter enter ctrl+backspace 'нет enter")
	m = tkeys(t, m, "enter ctrl+backspace 'ти")
	if in := m.shownTable().side.input; len(in.items()) == 0 || in.items()[0].name != "тип" {
		t.Fatal("тип не предложен")
	}
	m = tkeys(t, m, "esc")
	m = tkeys(t, row(t, m, sourceKey("Архив/Статьи")), "left")
	if !strings.Contains(section(m, "source"), "1 rule") {
		t.Fatal(section(m, "source"))
	}
	// new files; источник сменил папку, потом удалён.
	m = tkeys(t, row(t, m, "new"), "enter down enter")
	if disk(t, m).NewFiles != "Архив/Статьи" {
		t.Fatal(disk(t, m).NewFiles)
	}
	m = tkeys(t, row(t, m, sourceKey("Архив/Статьи")), "alt+up ctrl+n ctrl+backspace 'архив enter")
	if d := disk(t, m); d.Sources[1].Folder != "Архив" || d.NewFiles != "Архив" || len(d.Sources[1].Rules) != 1 || m.shownTable().side.cur != sourceKey("Архив") {
		t.Fatal(d.Sources, d.NewFiles, m.err)
	}
	m = tkeys(t, m, "x enter")
	if d := disk(t, m); len(d.Sources) != 1 || d.NewFiles != "" || rowNames(m) != "Аэлита, Дюна, Мы" {
		t.Fatal(d.Sources, rowNames(m))
	}
	for range len(m.shownTable().log.undo) {
		m = tkeys(t, m, "ctrl+z")
	}
	if get(t, b, "Полка.database") != shelfText || m.err != "" {
		t.Fatal(m.err)
	}
	os.RemoveAll(filepath.Join(b, "Книги"))
	m = drive(t, m, tableChangedMsg{base: b})
	if !strings.Contains(section(m, "source"), "not found") {
		t.Fatal(section(m, "source"))
	}
}

func TestFilterFolder(t *testing.T) {
	m := withMenu(t, 130, 40)
	put(t, m.base, "Книги/Старые/Лес.md", "x")
	m = drive(t, m, tableChangedMsg{base: m.base})
	m = tkeys(t, row(t, m, "filter"), "ctrl+a 'folder enter enter 'стар enter")
	if rowNames(m) != "Лес" || disk(t, m).Views[0].Filter[0].Value != "Книги/Старые" {
		t.Fatal(rowNames(m), m.err)
	}
}

// Папку переименовали в дереве — базы идут следом, и открытые, и нет.
func TestFollowDatabases(t *testing.T) {
	m := withMenu(t, 130, 40)
	b := m.base
	m = tkeys(t, row(t, m, "source"), "enter")
	put(t, b, "Папка/Другая.database", `{"version":1,"sources":[{"folder":"Книги/Старые"}],"newFiles":"Книги/Старые","views":[{"name":"all","filter":[{"group":"any","rules":[{"field":"file.folder","op":"in","value":"Книги"}]}]}]}`)
	put(t, b, "Папка/Чужая.database", `{"version":9,"about":"Книги"}`)
	put(t, b, "Папка/Не та.database", `{"version":9}`)
	put(t, b, "Папка/Прочая.database", `{"version": 1, "sources":[{"folder":"я"}]}`)
	put(t, b, "Книги/Старые/Лес.md", "x")
	other := func() database.Database {
		db, err := database.Parse(get(t, b, "Папка/Другая.database"))
		if err != nil {
			t.Fatal(err)
		}
		return db
	}
	m = drive(t, m, readTree(b, "", "Папка")())
	m = tkeys(t, m, "alt+left alt+left")
	m.tree.cur = "Книги"
	m = tkeys(t, m, "ctrl+n ctrl+backspace 'Полки enter")
	if m.err != "1 database not updated" {
		t.Fatal(m.err)
	}
	if d := other(); d.Sources[0].Folder != "Полки/Старые" || d.NewFiles != "Полки/Старые" || d.Views[0].Filter[0].Rules[0].Value != "Полки" {
		t.Fatal(d)
	}
	if get(t, b, "Папка/Прочая.database") != `{"version": 1, "sources":[{"folder":"я"}]}` {
		t.Fatal("посторонняя база переписана")
	}
	if d := disk(t, m); d.Sources[0].Folder != "Полки" || rowNames(m) != "Аэлита, Дюна, Лес, Мы" || m.shownTable().gone["Полки"] {
		t.Fatal(d.Sources, rowNames(m))
	}
	m = tkeys(t, m, "ctrl+z")
	if d := disk(t, m); d.Sources[0].Folder != "Книги" || other().Sources[0].Folder != "Книги/Старые" || rowNames(m) != "Аэлита, Дюна, Лес, Мы" {
		t.Fatal("отмена:", d.Sources, rowNames(m))
	}
	m = tkeys(t, m, "ctrl+shift+z")
	if disk(t, m).Sources[0].Folder != "Полки" {
		t.Fatal("возврат")
	}
	// Перенесли файл — базы ни при чём.
	was := get(t, b, "Папка/Другая.database")
	if err := followDatabases(b, [][2]string{{"Полки/Дюна.md", "Папка/внутри.md"}}); err != nil || get(t, b, "Папка/Другая.database") != was {
		t.Fatal(err)
	}
}

// Таблица и дерево меняют один файл сразу — ни одна правка не теряется.
func TestFollowRace(t *testing.T) {
	m := withMenu(t, 130, 40)
	b := m.base
	h := &tableLog{}
	done := make(chan error, 1)
	const n = 40
	go func() {
		var bad error
		for i := range n {
			o := tableOp{change: func(db *database.Database) error { return db.InsertRecord(fmt.Sprint("r", i), "x", 0) }}
			if r := o.run(b, "Полка.database", h, nil, true); r.err != nil {
				bad = r.err
			}
		}
		done <- bad
	}()
	from, to := "Книги", "Полки"
	for range n {
		if err := os.Rename(filepath.Join(b, from), filepath.Join(b, to)); err != nil {
			t.Fatal(err)
		}
		if err := followDatabases(b, [][2]string{{from, to}}); err != nil {
			t.Fatal(err)
		}
		from, to = to, from
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	db, err := database.Parse(get(t, b, "Полка.database"))
	if err != nil || len(db.Records) != 2+n || db.Sources[0].Folder != from {
		t.Fatal(err, len(db.Records), db.Sources)
	}
}

// Любой размер: кадр ровный, поле и выбранный пункт видны.
func TestRulesSizes(t *testing.T) {
	for w := MinW; w < 160; w += 13 {
		for _, h := range []int{MinH, 14, 40} {
			m := withMenu(t, w, h)
			m = tkeys(t, m, "home down enter")
			for _, keys := range []string{"ctrl+a", "'any enter", "'any enter", "'all enter", "'none enter", "'автор enter", "enter", "'очень_длинное_значение_условия,_длиннее_меню enter", "up enter", "esc x", "esc shift+down enter", "down enter", "enter", "right enter", "esc shift+down enter", "esc shift+up"} {
				m = tkeys(t, m, keys)
				for i, r := range strings.Split(m.render(), "\n")[:h-1] {
					if lipgloss.Width(r) != w {
						t.Fatalf("%d×%d, %s: строка %d шириной %d\n%s", w, h, keys, i, lipgloss.Width(r), ansi.Strip(m.render()))
					}
				}
				if in := m.sideInput(); in != nil && in.side.input.typing && !strings.Contains(menuText(m), "▏") {
					t.Fatalf("%d×%d, %s: поля не видно\n%s", w, h, keys, menuText(m))
				}
			}
		}
	}
}

// Большая база знаний: переименование папки не ждёт долго.
func TestFollowBig(t *testing.T) {
	m := withMenu(t, 130, 40)
	for i := range 100 {
		d := filepath.Join(m.base, "Книги", fmt.Sprint(i))
		os.MkdirAll(d, 0o700)
		for j := range 50 {
			os.WriteFile(filepath.Join(d, fmt.Sprint(j, ".md")), nil, 0o600)
		}
	}
	os.Rename(filepath.Join(m.base, "Книги"), filepath.Join(m.base, "Полки"))
	start := time.Now()
	if err := followDatabases(m.base, [][2]string{{"Книги", "Полки"}}); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > 500*time.Millisecond {
		t.Error("долго:", d)
	}
}

// То же с настоящим Neovim: папку с открытой заметкой переименовали, база в
// соседней вкладке — следом.
func TestFollowNvim(t *testing.T) {
	lv := newSplit(t, 150, 30)
	b := lv.m.base
	put(t, b, "Полка.database", shelfText)
	put(t, b, "Книги/Дюна.md", dune)
	lv.write()
	lv.update(readTree(b, "", "Книги")())
	lv.pick("Полка.database", enterKey)
	idle := func(m model) bool { t := m.shownTable(); return t != nil && t.ready && t.pending == 0 && !m.load.busy }
	lv.pump("таблица", idle)
	lv.typ(keyed("alt+left"))
	lv.m.tree.cur = "Книги"
	lv.typ(keyed("ctrl+n"), keyed("ctrl+backspace"))
	lv.typ(append(txt("Полки"), enterKey)...)
	lv.pump("папка", func(m model) bool {
		return idle(m) && fileHasText(b, "Полка.database", `"folder":"Полки"`) && m.shownTable().rowAt("Полки/Дюна.md") >= 0
	})
	lv.typ(keyed("ctrl+z"))
	lv.pump("отмена", func(m model) bool {
		return idle(m) && fileHasText(b, "Полка.database", `"folder":"Книги"`) && m.shownTable().rowAt("Книги/Дюна.md") >= 0
	})
}
