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
	"github.com/charmbracelet/x/ansi"
)

func filesOf(t *testing.T, base string, old *baseFiles, dirs ...string) *baseFiles {
	t.Helper()
	return readFiles(base, old, dirs, nil)().(filesReadMsg).files
}

// Что значит имя в ссылке и как файл в ней назвать.
func TestBaseFiles(t *testing.T) {
	b := treeBase(t)
	for _, p := range []string{"Имя.md", "А/Имя.md", "А/Б/Имя.md", "А/Йод.md", "Книги.database", "Книги/Солярис.md", "Книги/Солярис.md.layers/Разбор.md", ".тайна.md", "А/картина.png"} {
		put(t, b, p, "")
	}
	f := filesOf(t, b, nil)
	for _, c := range []struct{ name, from, want string }{
		{"Имя", "", "Имя.md"}, {"имя", "А/Йод.md", "А/Имя.md"}, {"Имя.md", "А/Б/х.md", "А/Б/Имя.md"},
		{"А/Имя", "А/Б/х.md", "А/Имя.md"}, {"Б/Имя", "", "А/Б/Имя.md"}, {"В/Имя", "", ""},
		{"и\u0306од", "", "А/Йод.md"}, {"Книги", "", ""}, {"Книги.database", "", "Книги.database"},
		{"Разбор", "", "Книги/Солярис.md.layers/Разбор.md"}, {".тайна", "", ""}, {"картина.png", "", "А/картина.png"}, {"", "", ""},
	} {
		if got := f.find(c.name, c.from); got != c.want {
			t.Errorf("%q из %q: %q, want %q", c.name, c.from, got, c.want)
		}
	}
	for p, want := range map[string]string{"Имя.md": "Имя", "А/Б/Имя.md": "А/Б/Имя", "А/Йод.md": "Йод", "Книги.database": "Книги.database"} {
		if got := f.nameTo(p); got != want || f.find(got, "А/Б/х.md") != p && p != "Имя.md" {
			t.Errorf("%q: %q → %q", p, got, f.find(got, "А/Б/х.md"))
		}
	}
	if got := f.search("с", "", 9); !slices.Equal(got, []string{"Книги/Солярис.md", "Книги/Солярис.md.layers/Разбор.md"}) {
		t.Error(got)
	}
	if got := f.search("имя", "Имя.md", 1); !slices.Equal(got, []string{"А/Б/Имя.md"}) && !slices.Equal(got, []string{"А/Имя.md"}) {
		t.Error(got)
	}
	if got := f.search("книги", "", 9); len(got) != 3 || got[0] != "Книги.database" {
		t.Error(got)
	}
	// Перечитана одна папка: новое видно, пропавшее со вложенным — нет.
	put(t, b, "А/Новая/Глубже/Заметка.md", "")
	os.RemoveAll(filepath.Join(b, "А/Б"))
	os.Remove(filepath.Join(b, "Имя.md"))
	g := filesOf(t, b, f, "А")
	if g.find("Заметка", "") == "" || g.find("Б/Имя", "") != "" || g.find("Имя", "") != "Имя.md" || f.find("Заметка", "") != "" {
		t.Error(g.all)
	}
	if g = filesOf(t, b, g, "", "А/Б"); g.find("Имя", "") != "А/Имя.md" {
		t.Error(g.all)
	}
}

// newLinks — база с заметками а, б, в и файлами files; открыта n.md с text.
func newLinks(t *testing.T, text string, files ...string) *live {
	lv := newSplit(t, 110, 24)
	for _, f := range files {
		put(t, lv.m.base, f, "")
	}
	put(t, lv.m.base, "n.md", text)
	lv.m.ed.lua(highlightLua, hlGroups(lv.m.st))
	lv.m.ed.lua("vim.o.undoreload = 0; vim.cmd('silent! edit!')") // перечитать — не правка
	lv.update(treeReadCmd(lv))
	lv.update(readFiles(lv.m.base, nil, nil, nil)())
	lv.settle()
	return lv
}

func treeReadCmd(lv *live) tea.Msg { return readTree(lv.m.base, "")() }

// clickOn — щёлкнуть по word на экране (клавиша mod).
func (lv *live) clickOn(word string, mod tea.KeyMod) {
	lv.t.Helper()
	lv.settle()
	l := lv.m.layout()
	for y, line := range strings.Split(ansi.Strip(lv.m.render()), "\n") {
		line = ansi.Cut(line, l.editX, l.editX+l.editW)
		if i := strings.Index(line, word); i >= 0 && y > 0 && y <= l.h {
			ms := tea.Mouse{X: l.editX + ansi.StringWidth(line[:i]), Y: y, Button: tea.MouseLeft, Mod: mod}
			lv.m.link.last = time.Time{} // не двойной щелчок
			lv.update(tea.MouseClickMsg(ms))
			lv.update(tea.MouseReleaseMsg(ms))
			return
		}
	}
	lv.t.Fatalf("нет %q на экране:\n%s", word, ansi.Strip(lv.m.render()))
}

// linked — подчёркнуто ли word и тусклое ли.
func (lv *live) linked(word string) string {
	s := lv.m.scr
	for r, line := range strings.Split(s.text(), "\n") {
		if i := strings.Index(line, word); i >= 0 {
			a := s.attrs[s.cells[r][ansi.StringWidth(line[:i])].hl]
			return fmt.Sprint(a.underline, fmt.Sprintf("#%06x", a.fg) == hex(lv.m.st.Gray[1]))
		}
	}
	return "нет"
}

func TestLinksLook(t *testing.T) {
	lv := newLinks(t, "первая\nв тексте [[а]] и [[Нет такой]] и [[Папка/в|подпись]] [[Папка/в]]\n`[[код]]` **[[б]]** [[а#Раздел]]\n", "Папка/в.md")
	const read = "в тексте а и Нет такой и подпись в"
	lv.shows(1, read)
	lv.shows(2, "[[код]] б а#Раздел")
	lv.pump("тусклая", func(model) bool { return lv.linked("Нет") == "true true" })
	for w, want := range map[string]string{"а и": "true false", "Нет": "true true", "подпись": "true false", "код": "false false", "б ": "true false"} {
		if got := lv.linked(w); got != want {
			t.Errorf("%q: %s, want %s", w, got, want)
		}
	}
	// Файл появился — ссылка на него уже не тусклая.
	put(t, lv.m.base, "Нет такой.md", "")
	lv.update(filesChangedMsg{base: lv.m.base, dirs: []string{""}})
	lv.pump("нашлась", func(model) bool { return lv.linked("Нет") == "true false" })
	// write: под курсором — как записана, и не подчёркнута.
	lv.write()
	lv.press("down home ctrl+right ctrl+right right right right")
	lv.shows(1, "в тексте [[а]] и Нет такой и подпись в")
	if got := lv.linked("а]]"); got != "false false" {
		t.Error(got)
	}
	// Слово внутри ссылки — вся ссылка.
	lv.press("ctrl+b")
	if got := lv.buf(); !strings.Contains(got, "тексте **[[а]]** и") {
		t.Error(got)
	}
}

func TestLinkOpenBack(t *testing.T) {
	lv := newLinks(t, "первая\nвот [[а]] и [[б]]\n")
	put(t, lv.m.base, "а.md", "дальше [[в]]\n")
	lv.write()
	lv.press("right right")
	lv.clickOn("а и", 0)
	lv.pump("а вместо n", tabsAre("а.md", "а.md"))
	lv.clickOn("в", 0)
	lv.pump("в вместо а", tabsAre("в.md", "в.md"))
	lv.settle()
	lv.typ(keyed("ctrl+z"))
	lv.pump("назад в а", tabsAre("а.md", "а.md"))
	lv.settle()
	// Правили — сначала отменяется текст.
	lv.press("home 'я")
	if got := lv.buf(); !strings.HasPrefix(got, "яд") && !strings.Contains(got, "я") {
		t.Fatal(got)
	}
	lv.typ(keyed("ctrl+z"))
	if got := lv.buf(); got != "дальше [[в]]" || lv.m.file != "а.md" {
		t.Fatal(got, lv.m.file)
	}
	lv.typ(keyed("ctrl+z"))
	lv.pump("назад в n", tabsAre("n.md", "n.md"))
	lv.pump("курсор где был", func(m model) bool { return m.pos == [2]int{1, 3} })
	lv.settle()
	lv.typ(keyed("ctrl+z")) // дальше некуда
	lv.settle()
	if lv.m.file != "n.md" || lv.buf() != "первая\nвот [[а]] и [[б]]" || len(lv.m.trails) != 0 {
		t.Fatal(lv.m.file, lv.buf(), lv.m.trails)
	}
	// С Ctrl — в новой вкладке, возврат закрывает её.
	lv.clickOn("б", tea.ModCtrl)
	lv.pump("новая вкладка", tabsAre("б.md", "n.md", "б.md"))
	lv.settle()
	lv.typ(keyed("ctrl+z"))
	lv.pump("закрыта", tabsAre("n.md", "n.md"))
	// Файл уже открыт — переход к нему, возврат ничего не закрывает.
	lv.update(keyed("ctrl+2"))
	lv.m = lv.m.openFile("б.md")
	lv.pump("вторая", tabsAre("б.md", "n.md", "б.md"))
	lv.update(keyed("ctrl+1"))
	lv.pump("первая", tabsAre("n.md", "n.md", "б.md"))
	lv.clickOn("б", 0)
	lv.pump("к открытой", tabsAre("б.md", "n.md", "б.md"))
	lv.settle()
	lv.typ(keyed("ctrl+z"))
	lv.pump("обратно", tabsAre("n.md", "n.md", "б.md"))
	// Выбрали файл в дереве — возвращаться некуда.
	lv.clickOn("а и", 0)
	lv.pump("а", tabsAre("а.md", "а.md", "б.md"))
	lv.m = lv.m.openFile("в.md")
	lv.pump("в", tabsAre("в.md", "в.md", "б.md"))
	lv.m = lv.m.openFile("а.md")
	lv.pump("а", tabsAre("а.md", "а.md", "б.md"))
	lv.settle()
	lv.typ(keyed("ctrl+z"))
	lv.settle()
	if lv.m.file != "а.md" {
		t.Fatal(lv.m.file)
	}
}

// read: клик, Enter, заголовок; несуществующая не создаётся.
func TestLinkRead(t *testing.T) {
	lv := newLinks(t, "[[а#Второй раздел]] [[Новая]]\n")
	put(t, lv.m.base, "а.md", strings.Repeat("строка\n\n", 40)+"## Второй раздел\nконец\n")
	lv.typ(enterKey)
	lv.pump("на заголовке", func(m model) bool { return m.file == "а.md" && m.pos[0] == 81 })
	lv.settle()
	lv.typ(keyed("ctrl+z"))
	lv.pump("назад", tabsAre("n.md", "n.md"))
	lv.clickOn("Новая", 0)
	lv.pump("не создана", func(m model) bool { return m.err == "no such note" })
	if has(t, filepath.Join(lv.m.base, "Новая.md")) {
		t.Fatal("создана")
	}
	// Потянули от ссылки — выделение, а не переход.
	l := lv.m.layout()
	ms := tea.Mouse{X: l.textX + 1, Y: 1, Button: tea.MouseLeft}
	lv.update(tea.MouseClickMsg(ms))
	for range 3 {
		ms.X += 2
		lv.wait(15 * time.Millisecond)
		lv.update(tea.MouseMotionMsg(ms))
	}
	lv.wait(15 * time.Millisecond)
	lv.update(tea.MouseReleaseMsg(ms))
	lv.pump("выделение", func(m model) bool { return m.scr.word() == "visual" && m.file == "n.md" })
}

// write: файла по ссылке нет — создаётся; Ctrl+Z убирает его и возвращает.
func TestLinkMakes(t *testing.T) {
	lv := newLinks(t, "[[Новая]] [[Папка/Там]] [[Нет/Там]] [[Т.database]]\nконец\n", "Папка/х.md")
	b := lv.m.base
	lv.write()
	lv.press("ctrl+end")
	lv.clickOn("Новая", 0)
	lv.pump("создана", tabsAre("Новая.md", "Новая.md"))
	lv.settle()
	lv.typ(keyed("ctrl+z"))
	lv.pump("убрана", func(m model) bool { return tabsAre("n.md", "n.md")(m) && !has(t, filepath.Join(b, "Новая.md")) })
	if lv.m.err != "" {
		t.Fatal(lv.m.err)
	}
	lv.clickOn("Там", tea.ModCtrl)
	lv.pump("в папке", tabsAre("Папка/Там.md", "n.md", "Папка/Там.md"))
	lv.settle()
	lv.press("'о")
	lv.pump("набрано", func(model) bool { return lv.buf() == "о" })
	lv.typ(keyed("ctrl+z"))
	lv.pump("стёрто", func(model) bool { return lv.buf() == "" })
	lv.typ(keyed("ctrl+z")) // в файле набирали — он остаётся
	lv.pump("назад", tabsAre("n.md", "n.md"))
	lv.settle()
	if !has(t, filepath.Join(b, "Папка/Там.md")) {
		t.Fatal("файл пропал")
	}
	lv.press("ctrl+end")
	lv.settle()
	lv.clickOn("Т.database", 0)
	lv.pump("таблица", func(m model) bool { return m.table() == "Т.database" })
	lv.settle()
	lv.typ(keyed("ctrl+z"))
	lv.pump("убрана", func(m model) bool { return tabsAre("n.md", "n.md")(m) && !has(t, filepath.Join(b, "Т.database")) })
}

func TestLinkOffer(t *testing.T) {
	lv := newLinks(t, "\n", "Папка/Солярис.md", "Папка/Солнце.md", "Другая/Солнце.md")
	lv.write()
	lv.press("'см._ '[ '[")
	lv.pump("список", func(m model) bool { return m.scr.pum != nil && len(m.scr.pum.items) >= 6 })
	lv.press("'со 'л")
	lv.pump("три", func(m model) bool { return m.scr.pum != nil && len(m.scr.pum.items) == 3 })
	if it := lv.m.scr.pum.items[2]; it.word != "Солярис" || it.menu != "Папка" {
		t.Fatal(lv.m.scr.pum.items)
	}
	lv.typ(keyed("down"))
	lv.settle()
	lv.typ(enterKey)
	lv.settle()
	if got := lv.buf(); got != "см. [[Папка/Солнце]]" && got != "см. [[Другая/Солнце]]" {
		t.Fatal(got)
	}
	lv.press("'_дальше")
	if got := lv.buf(); !strings.HasSuffix(got, "Солнце]] дальше") || lv.m.scr.pum != nil {
		t.Fatal(got)
	}
	// Набрали залпом и ждут: список виден без новой клавиши.
	lv.press("'_")
	lv.typ(txt("[[солн")...)
	lv.pump("список сразу", func(m model) bool { return m.scr.pum != nil && len(m.scr.pum.items) == 2 })
	lv.typ(enterKey)
	lv.settle()
	// Подходит один файл — список всё равно виден, и после следующей буквы тоже.
	lv.press("'_")
	lv.typ(txt("[[соля")...)
	one := func(m model) bool { return m.scr.pum != nil && len(m.scr.pum.items) == 1 }
	lv.pump("один", one)
	lv.settle()
	lv.press("'р")
	lv.settle()
	if !one(lv.m) || !frameHas("Солярис")(lv.m) {
		t.Fatal("список из одного файла пропал")
	}
	lv.typ(enterKey)
	lv.settle()
	if got := lv.buf(); !strings.HasSuffix(got, " [[Солярис]]") {
		t.Fatal(got)
	}
	// Esc закрывает список до следующей ссылки; Enter тогда — новая строка.
	lv.press("'_[[со")
	lv.pump("список", func(m model) bool { return m.scr.pum != nil })
	lv.typ(keyed("esc"))
	lv.pump("закрыт", func(m model) bool { return m.scr.pum == nil })
	lv.press("'л")
	lv.settle()
	if lv.m.scr.pum != nil {
		t.Fatal("список снова открыт")
	}
	lv.typ(enterKey)
	if got := lv.buf(); !strings.HasSuffix(got, "[[сол\n") {
		t.Fatalf("%q", got)
	}
	// Меню форматирования: выделенное — в ссылку, без выделения — [[.
	lv.press("'слово shift+home ctrl+shift+b 'l")
	if got := lv.buf(); !strings.HasSuffix(got, "\n[[слово]]") || lv.m.format.open {
		t.Fatalf("%q", got)
	}
	lv.press("'_ ctrl+shift+b 'l")
	lv.pump("список", func(m model) bool { return m.scr.pum != nil })
}

// Файл переехал — вернуться можно; пропал — некуда.
func TestLinkTrailFollows(t *testing.T) {
	m := model{trails: map[int][]visit{1: {{step: 1, from: "А/а.md", to: "б.md"}, {step: 2, from: "б.md", to: "в.md"}}}}
	m.trailsFollow([][2]string{{"А", "Б"}}, []string{"б.md"})
	if vs := m.trails[1]; len(vs) != 1 || vs[0].from != "Б/а.md" {
		t.Fatal(m.trails)
	}
}
