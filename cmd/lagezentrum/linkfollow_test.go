package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// Что в тексте ссылка: не код и не свойства.
func TestWikiLinks(t *testing.T) {
	for text, want := range map[string]string{
		"[[а]] и [[ б | подпись ]], [[в#раздел]], [[#сюда]], [[]], [[Папка/г]]": "а,б,в,Папка/г",
		"| [[а\\|x]] | `[[б]]` |\n| ` | [[в]] |\n":                              "а,в",
		"`[[а]]` ``[[б]] ` `` [[в]]":                                            "в",
		"`не закрыт [[а]]\n\n[[б]] `":                                           "а,б",
		"\\`[[а]]`":                                                             "а",
		"`код\n[[а]]` [[б]]":                                                    "б",
		"```\n[[а]]\n``\n````\n[[б]]":                                           "б",
		"~~~ md\n[[а]]\n```\n~~~\n[[б]]":                                        "б",
		"- ```\n  [[а]]\n  ```\n- [[б]]":                                        "б",
		"> ```\n> [[а]]\n[[б]]":                                                 "б",
		"- ` раз [[а]]\n- два ` [[б]]":                                          "а,б",
		"---\nтема: \"[[а]]\"\n---\n[[б]]":                                      "б",
		"---\n[[а]]\n":                                                          "а",
		"# [[а]]\r\n[[б":                                                        "а",
		"```[[а]]``` [[б]]":                                                     "б",
		"**[[а]]** ==[[б]]==":                                                   "а,б",
	} {
		var got []string
		for _, l := range wikiLinks(text) {
			got = append(got, l.name)
			if text[l.from:l.to] != l.name {
				t.Errorf("%q: место %q, имя %q", text, text[l.from:l.to], l.name)
			}
		}
		if strings.Join(got, ",") != want {
			t.Errorf("%q: %q, want %q", text, got, want)
		}
	}
}

// moved — перенести в базе b и исправить ссылки.
func moved(t *testing.T, b, from, to string) error {
	t.Helper()
	r := doOp(b, nil, func(base string) (treeOpMsg, []step, [][2]string, []string) {
		steps, moves, err := moveWithLayers(base, from, to)
		if err != nil {
			t.Fatal(err)
		}
		return treeOpMsg{}, steps, moves, nil
	})
	return r.err
}

func TestFollowLinks(t *testing.T) {
	b := treeBase(t)
	for p, text := range map[string]string{
		"Книги/Солярис.md":                 "сам: [[Солярис]], [[Дюна]]\n",
		"Книги/Солярис.md.layers/Мысли.md": "[[Солярис]]\n",
		"Книги/Дюна.md":                    "",
		"Архив/Мы.md":                      "",
		"n.md":                             "[[Солярис]] [[солярис|Лем]] [[Книги/Солярис#Сюжет]] [[Солярис.md]] `[[Солярис]]` [[Мысли]] [[Нет]]\n",
		"чужая.md":                         "[[Дюна]] [[Мы]]\n",
	} {
		put(t, b, p, text)
	}
	other, _ := os.Stat(filepath.Join(b, "чужая.md"))
	is := func(p, want string) {
		t.Helper()
		if got := get(t, b, p); got != want+"\n" {
			t.Errorf("%s:\n%s\nwant\n%s", p, got, want)
		}
	}
	ok := func(err error) {
		t.Helper()
		if err != nil {
			t.Error(err)
		}
	}
	// Новое имя.
	ok(moved(t, b, "Книги/Солярис.md", "Книги/Океан.md"))
	is("n.md", "[[Океан]] [[Океан|Лем]] [[Книги/Океан#Сюжет]] [[Океан.md]] `[[Солярис]]` [[Мысли]] [[Нет]]")
	is("Книги/Океан.md", "сам: [[Океан]], [[Дюна]]")
	is("Книги/Океан.md.layers/Мысли.md", "[[Океан]]")
	// Другая папка: одного имени хватает по-прежнему, с папкой — меняется.
	ok(moved(t, b, "Книги/Океан.md", "Архив/Океан.md"))
	is("n.md", "[[Океан]] [[Океан|Лем]] [[Архив/Океан#Сюжет]] [[Океан.md]] `[[Солярис]]` [[Мысли]] [[Нет]]")
	ok(moved(t, b, "Архив", "Склад"))
	is("n.md", "[[Океан]] [[Океан|Лем]] [[Склад/Океан#Сюжет]] [[Океан.md]] `[[Солярис]]` [[Мысли]] [[Нет]]")
	// Регистр: ссылка работала бы и так, но видно было бы прежнее имя.
	ok(moved(t, b, "Склад/Океан.md", "Склад/ОКЕАН.md"))
	is("Склад/ОКЕАН.md", "сам: [[ОКЕАН]], [[Дюна]]")
	if st, _ := os.Stat(filepath.Join(b, "чужая.md")); !os.SameFile(st, other) {
		t.Error("посторонняя заметка переписана")
	}
	// Отмена возвращает и имена в ссылках.
	for range 4 {
		r := doOp(b, nil, func(base string) (treeOpMsg, []step, [][2]string, []string) {
			done, err := journalUndo(base)
			r, moves, gone := undone(done)
			r.err = err
			return r, nil, moves, gone
		})
		ok(r.err)
	}
	is("n.md", "[[Солярис]] [[Солярис|Лем]] [[Книги/Солярис#Сюжет]] [[Солярис.md]] `[[Солярис]]` [[Мысли]] [[Нет]]")
	is("Книги/Солярис.md", "сам: [[Солярис]], [[Дюна]]")
}

// Имя стало не единственным: ссылки по-прежнему ведут каждая к своему файлу.
func TestFollowLinksSame(t *testing.T) {
	b := treeBase(t)
	put(t, b, "А/Имя.md", "")
	put(t, b, "Б/Другое.md", "")
	put(t, b, "n.md", "[[Имя]] [[Другое]]\n")
	put(t, b, "Б/х.md", "[[Имя]] [[Другое]]\n")
	if err := moved(t, b, "Б/Другое.md", "Б/Имя.md"); err != nil {
		t.Fatal(err)
	}
	if n, x := get(t, b, "n.md"), get(t, b, "Б/х.md"); n != "[[Имя]] [[Б/Имя]]\n" || x != "[[А/Имя]] [[Б/Имя]]\n" && x != "[[А/Имя]] [[Имя]]\n" {
		t.Fatal(n, x)
	}
	// Переехала сама заметка со ссылкой.
	put(t, b, "у.md", "[[Имя]]\n")
	if err := moved(t, b, "у.md", "Б/у.md"); err != nil || get(t, b, "Б/у.md") != "[[А/Имя]]\n" {
		t.Fatal(err, get(t, b, "Б/у.md"))
	}
	// Файл с тем же именем — в корне базы.
	if err := moved(t, b, "А/Имя.md", "Имя.md"); err != nil || get(t, b, "Б/у.md") != "[[/Имя]]\n" {
		t.Fatal(err, get(t, b, "Б/у.md"))
	}
	f := listFiles(b)
	if f.find("/Имя", "Б/у.md") != "Имя.md" || f.find("/Другое", "") != "" || f.find("/Б/Имя", "") != "Б/Имя.md" {
		t.Fatal(f.names)
	}
}

// Имя, которого в ссылку не записать, и заметка, куда не записать ничего: сказать.
func TestFollowLinksFail(t *testing.T) {
	b := treeBase(t)
	put(t, b, "Си.md", "")
	put(t, b, "n.md", "[[Си]]\n")
	if err := moved(t, b, "Си.md", "C#.md"); err == nil || err.Error() != "can't link to C#: 1 note not updated" || get(t, b, "n.md") != "[[Си]]\n" {
		t.Fatal(err)
	}
	put(t, b, "Дом.md", "")
	put(t, b, "Закрытая/к.md", "[[Дом]]\n")
	d := filepath.Join(b, "Закрытая")
	os.Chmod(d, 0o500)
	t.Cleanup(func() { os.Chmod(d, 0o700) })
	if err := moved(t, b, "Дом.md", "Дача.md"); err == nil || err.Error() != "1 note not updated" {
		t.Fatal(err)
	}
}

// Большая база: перенос не ждёт долго, когда ссылки уже прочитаны.
func TestFollowLinksBig(t *testing.T) {
	b := treeBase(t)
	for i := range 100 {
		d := filepath.Join(b, "Книги", fmt.Sprint(i))
		os.MkdirAll(d, 0o700)
		for j := range 50 {
			os.WriteFile(filepath.Join(d, fmt.Sprint(i, "-", j, ".md")), fmt.Appendf(nil, "%s [[%d-%d]]\n", strings.Repeat("слово ", 300), i, (j+1)%50), 0o600)
		}
	}
	noteLinks.reset(b)
	t.Cleanup(func() { noteLinks.reset("") })
	start := time.Now()
	noteLinks.load(b, listFiles(b).linking())
	first := time.Since(start)
	start = time.Now()
	if err := moved(t, b, "Книги/7/7-7.md", "Книги/7/Новая.md"); err != nil || !strings.HasSuffix(get(t, b, "Книги/7/7-6.md"), "[[Новая]]\n") {
		t.Fatal(err)
	}
	d := time.Since(start)
	t.Log("первое чтение:", first, "перенос:", d)
	if d > 500*time.Millisecond {
		t.Error("долго:", d)
	}
	start = time.Now()
	if err := moved(t, b, "Книги", "Полки"); err != nil {
		t.Fatal(err)
	}
	t.Log("вся папка:", time.Since(start))
}

// С настоящим Neovim: открытая заметка меняется на глазах, курсор на месте, её
// Ctrl+Z этого не трогает.
func TestFollowLinksNvim(t *testing.T) {
	lv := newLinks(t, "первая\nвот [[а]] и [[б]]\nконец\n")
	b := lv.m.base
	put(t, b, "б.md", "к [[а]]\n")
	lv.write()
	rename := func(from, to string) {
		t.Helper()
		lv.typ(keyed("alt+left"))
		lv.m.tree.cur = from
		lv.typ(keyed("ctrl+n"), keyed("ctrl+backspace"))
		lv.typ(append(txt(to), enterKey)...)
	}
	lv.press("ctrl+end")
	lv.settle()
	was := lv.m.pos
	rename("а.md", "Альфа")
	lv.pump("в тексте", screenHas("вот Альфа и б"))
	lv.settle()
	if get(t, b, "n.md") != "первая\nвот [[Альфа]] и [[б]]\nконец\n" || get(t, b, "б.md") != "к [[Альфа]]\n" || lv.m.err != "" || lv.m.pos != was {
		t.Fatal(get(t, b, "n.md"), get(t, b, "б.md"), lv.m.err, lv.m.pos, was)
	}
	if got := lv.linked("Альфа"); got != "true false" {
		t.Error("ссылка тусклая:", got)
	}
	lv.typ(keyed("alt+right"))
	lv.typ(keyed("ctrl+z"))
	lv.settle()
	if !strings.Contains(lv.buf(), "[[Альфа]]") {
		t.Fatal(lv.buf())
	}
	// Перешли по ссылке, файл переименовали: Ctrl+Z возвращает, как обычно.
	lv.clickOn("б", 0)
	lv.pump("в б", tabsAre("б.md", "б.md"))
	lv.settle()
	rename("Альфа.md", "Бета")
	lv.pump("в тексте", screenHas("к Бета"))
	lv.settle()
	lv.typ(keyed("alt+right"))
	lv.typ(keyed("ctrl+z"))
	lv.pump("назад", tabsAre("n.md", "n.md"))
	lv.pump("и здесь", screenHas("вот Бета и б"))
	// Отмена в дереве.
	lv.typ(keyed("alt+left"), keyed("ctrl+z"))
	lv.pump("отменено", screenHas("вот Альфа и б"))
	lv.settle()
	if !slices.Contains(listFiles(b).linking(), "Альфа.md") || get(t, b, "б.md") != "к [[Альфа]]\n" {
		t.Fatal(get(t, b, "б.md"))
	} // Переименована сама открытая заметка, со ссылкой на себя.
	lv.typ(keyed("alt+right"))
	lv.clickOn("б", 0)
	lv.pump("в б", tabsAre("б.md", "б.md"))
	put(t, b, "б.md", "сам [[б]] и [[Альфа]]\n")
	lv.pump("перечитано", screenHas("сам"))
	rename("б.md", "Гамма")
	lv.pump("новое имя", func(m model) bool {
		return tabsAre("Гамма.md", "Гамма.md")(m) && screenHas("сам Гамма")(m)
	})
	// Есть правки, которых нет на диске (конфликт): такую заметку не трогать, но сказать.
	lv.m.ed.lua("vim.b.lagezentrum_conflict = true")
	rename("Альфа.md", "Омега")
	lv.pump("сказано", func(m model) bool { return m.err == "1 note not updated" })
	if get(t, b, "Гамма.md") != "сам [[Гамма]] и [[Альфа]]\n" || !strings.Contains(get(t, b, "n.md"), "[[Омега]]") {
		t.Fatal(get(t, b, "Гамма.md"), get(t, b, "n.md"))
	}
}
