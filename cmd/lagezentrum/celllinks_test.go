package main

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// Переименовали файл — ссылки на него новые и в свойствах любых файлов, и в базах.
func TestFollowValues(t *testing.T) {
	b := treeBase(t)
	put(t, b, "Люди/Лем.md", "")
	put(t, b, "Книги/Солярис.md", "---\nавтор: \"[[Лем]]\"\nтеги: ['[[Лем|пан]]', x]\n---\n[[Лем]]\n")
	put(t, b, "Доска.board", "---\nавтор: \"[[Лем]]\"\n---\n[[Лем]]\n")
	db := strings.Replace(shelfText, "Толстой", "[[Люди/Лем#Жизнь]]", 1)
	put(t, b, "Полка.database", db)
	was := map[string]string{}
	for _, p := range []string{"Книги/Солярис.md", "Доска.board", "Полка.database"} {
		was[p] = get(t, b, p)
	}
	if err := moved(t, b, "Люди/Лем.md", "Люди/Станислав.md"); err != nil {
		t.Fatal(err)
	}
	if s := get(t, b, "Книги/Солярис.md"); s != "---\nавтор: \"[[Станислав]]\"\nтеги: ['[[Станислав|пан]]', x]\n---\n[[Станислав]]\n" {
		t.Error(s)
	}
	if s := get(t, b, "Доска.board"); s != "---\nавтор: \"[[Станислав]]\"\n---\n[[Лем]]\n" { // текст доски — не заметка
		t.Error(s)
	}
	if s := get(t, b, "Полка.database"); strings.Count(s, "[[Люди/Станислав#Жизнь]]") != 1 || strings.Contains(s, "Люди/Лем") {
		t.Error(s)
	}
	r := doOp(b, nil, func(base string) (treeOpMsg, []step, [][2]string, []string) {
		done, err := journalUndo(base)
		r, moves, gone := undone(done)
		r.err = err
		return r, nil, moves, gone
	})
	if r.err != nil {
		t.Fatal(r.err)
	}
	for p, want := range was {
		if got := get(t, b, p); got != want {
			t.Errorf("%s после отмены:\n%s", p, got)
		}
	}
}

func TestValueLink(t *testing.T) {
	for in, want := range map[string]string{"": "", "Лем": "", "см. [[Лем|пан]] [[Мы]]": "Лем", "[[Лем#Жизнь|x]]": "Лем#Жизнь", "[[ Лем ]]": "Лем", "`[[а]]` [[б]]": "б"} {
		if got := strings.TrimSpace(valueLink([]string{"нет", in})); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}

// Ctrl+Enter и щелчок с Ctrl открывают ссылку из ячейки и из панели; Enter правит.
func TestCellLinkNvim(t *testing.T) {
	lv := newSplit(t, 170, 40)
	b := lv.m.base
	put(t, b, "Полка.database", shelfText)
	put(t, b, "Книги/Дюна.md", "---\nавтор: \"[[Герберт|Фрэнк]]\"\nжанр: [x, \"[[Нет такого]]\"]\n---\n")
	put(t, b, "Люди/Герберт.md", "автор\n")
	lv.write()
	lv.update(readTree(b, "", "Книги")())
	lv.update(readFiles(b, nil, nil, nil)())
	lv.pick("Полка.database", enterKey)
	idle := func(m model) bool {
		t := m.shownTable()
		return t != nil && t.ready && t.pending == 0 && !m.load.busy && !m.fileLoad.busy
	}
	lv.pump("таблица", idle)
	open := func(what string) {
		t.Helper()
		lv.pump(what, tabsAre("Люди/Герберт.md", "Полка.database", "Люди/Герберт.md"))
		lv.settle()
		lv.press("ctrl+z") // ничего не правили — назад, в таблицу
		lv.pump("назад", func(m model) bool { return idle(m) && len(m.tabs) == 1 })
	}
	on(t, lv.m, "Дюна", "автор")
	lv.press("ctrl+enter")
	open("из ячейки")
	on(t, lv.m, "Дюна", "автор")
	l := lv.m.layout()
	x := l.editX + lv.m.shownTable().spans(l.editW)[1].x + 2
	lv.update(tea.MouseClickMsg{X: x, Y: 1 + tableHead + lv.m.shownTable().row, Button: tea.MouseLeft, Mod: tea.ModCtrl})
	open("щелчком")
	on(t, lv.m, "Дюна", "автор")
	lv.m.shownTable().side.row = true
	lv.press("alt+right ctrl+enter")
	open("из панели")
	// Файла нет — появляется рядом с файлом строки, как у ссылки в тексте.
	lv.m.focus = focusEditor
	on(t, lv.m, "Дюна", "жанр")
	lv.press("ctrl+enter")
	lv.pump("новый файл", tabsAre("Книги/Нет такого.md", "Полка.database", "Книги/Нет такого.md"))
	if !has(t, b+"/Книги/Нет такого.md") {
		t.Fatal("не создан")
	}
}

// Ссылка в свойстве и в записи — тоже ссылка: файл виден в used in.
func TestCardUsedInValues(t *testing.T) {
	m := cardShelf(t, 170, 50)
	put(t, m.base, "Книги/Ещё одна.md", "---\nавтор: \"[[Дюна]]\"\n---\n")
	put(t, m.base, "Полка.database", strings.Replace(shelfText, "Толстой", "[[Дюна]]", 1))
	m = drive(t, m, tableChangedMsg{base: m.base})
	m = drive(t, m, readFiles(m.base, nil, nil, nil)())
	m = drive(t, on(t, m, "Дюна", ""), nil)
	if s := menuText(m); !strings.Contains(s, "Ещё одна") || !strings.Contains(s, "Полка") || !strings.Contains(s, "Что читать") {
		t.Fatal(s)
	}
}
