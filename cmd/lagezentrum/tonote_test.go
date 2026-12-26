package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"magicos/internal/database"
)

// noted — та же база, где вид файла выбран: note.
func noted(text string) string {
	return strings.Replace(text, "\"views\"", "\"newType\": \"note\",\n\"views\"", 1)
}

// noteShelf — shelf с такой базой.
func noteShelf(t *testing.T, w, h int) model {
	t.Helper()
	m := shelf(t, w, h)
	put(t, m.base, "Полка.database", noted(shelfText))
	return drive(t, m, tableChangedMsg{base: m.base})
}

// Один источник — спрашивать нечего; одна отмена возвращает всё.
func TestToNote(t *testing.T) {
	m := noteShelf(t, 130, 26)
	b := m.base
	m = tkeys(t, on(t, m, "Мы", ""), "ctrl+enter")
	if m.err != "" || get(t, b, "Книги/Мы.md") != "---\nжанр:\n  - роман\n---\n" && !strings.Contains(get(t, b, "Книги/Мы.md"), "роман") {
		t.Fatal(m.err, get(t, b, "Книги/Мы.md"))
	}
	tb := m.shownTable()
	if d := disk(t, m); len(d.Records) != 1 || tb.key != "Книги/Мы.md" || rowNames(m) != "Аэлита, Дюна, Мы" || val(t, m, "Мы", "жанр") != "роман" {
		t.Fatal(d.Records, tb.key, rowNames(m))
	}
	if st, _ := os.Stat(filepath.Join(b, "Книги/Мы.md")); st.Mode().Perm() != 0o600 {
		t.Fatal(st.Mode())
	}
	if list, _ := filepath.Glob(filepath.Join(b, "Книги/.lagezentrum-*")); len(list) > 0 {
		t.Fatal(list)
	}
	if journalLen(b) != 0 {
		t.Fatal("создание попало в журнал дерева: его отмена встала бы на непустом файле")
	}
	m = tkeys(t, m, "ctrl+z")
	if has(t, filepath.Join(b, "Книги/Мы.md")) || get(t, b, "Полка.database") != noted(shelfText) || m.shownTable().key != "#2" || m.err != "" {
		t.Fatal("отмена", m.shownTable().key, m.err)
	}
	m = tkeys(t, m, "ctrl+shift+z")
	if !has(t, filepath.Join(b, "Книги/Мы.md")) || len(disk(t, m).Records) != 1 || m.shownTable().key != "Книги/Мы.md" {
		t.Fatal("возврат", m.shownTable().key, m.err)
	}
	// Правка поверх, переименование — отмена идёт через всё.
	m = tkeys(t, on(t, m, "Мы", "автор"), "enter 'Замятин enter")
	m = tkeys(t, on(t, m, "Мы", ""), "ctrl+n ctrl+backspace 'Мы_и_они enter")
	m = tkeys(t, m, "ctrl+z ctrl+z ctrl+z")
	if has(t, filepath.Join(b, "Книги/Мы.md")) || get(t, b, "Полка.database") != noted(shelfText) || m.err != "" {
		t.Fatal("отмена всего", m.err)
	}
}

// В заметке уже писали или у неё есть слои — отмена не трогает ничего.
func TestToNoteUndoKeeps(t *testing.T) {
	for _, touch := range []func(b string){
		func(b string) { put(t, b, "Книги/Мы.md", get(t, b, "Книги/Мы.md")+"мысль\n") },
		func(b string) { put(t, b, "Книги/Мы.md.layers/слой.md", "x") },
		func(b string) { os.Remove(filepath.Join(b, "Книги/Мы.md")) },
	} {
		m := noteShelf(t, 130, 26)
		m = tkeys(t, on(t, m, "Мы", ""), "ctrl+enter")
		touch(m.base)
		was := get(t, m.base, "Полка.database")
		m = tkeys(t, m, "ctrl+z")
		if !strings.Contains(m.err, errChanged.Error()) || get(t, m.base, "Полка.database") != was {
			t.Fatal(m.err)
		}
	}
}

func TestToNoteErrors(t *testing.T) {
	try := func(name, text, want string, prepare func(b string)) {
		t.Helper()
		m := shelf(t, 130, 26)
		if prepare != nil {
			prepare(m.base)
		}
		put(t, m.base, "Полка.database", text)
		m = drive(t, m, tableChangedMsg{base: m.base})
		m = tkeys(t, on(t, m, name, ""), "ctrl+enter")
		if !strings.Contains(m.err, want) || get(t, m.base, "Полка.database") != text || rowNames(m) == "" {
			t.Fatalf("%q, нужно %q; %s", m.err, want, rowNames(m))
		}
		if m.shownTable().rowAt("#2") < 0 {
			t.Fatal("запись пропала с экрана")
		}
	}
	try("Мы", noted(shelfText), "already exists", func(b string) { put(t, b, "Книги/Мы.md", "чужое") })
	try("Мы", strings.Replace(shelfText, `  {"folder":"Книги"}`+"\n", "", 1), "add a source first", nil)
	try("Мы/Они", strings.Replace(shelfText, `"name":"Мы"`, `"name":"Мы/Они"`, 1), "does not fit", nil)
	try("Мы", strings.Replace(noted(shelfText), `"folder":"Книги"`, `"folder":"Нет"`, 1), "not found", nil)
	try("Мы", strings.Replace(shelfText, `"folder":"Книги"`, `"folder":"Книги","rules":[{"field":"оценка","op":">","value":"5"}]`, 1), "would not match", nil)
	// read — ничего.
	m := shelf(t, 130, 26)
	m.set.Write = false
	m = tkeys(t, on(t, m, "Мы", ""), "ctrl+enter")
	if get(t, m.base, "Полка.database") != shelfText || has(t, filepath.Join(m.base, "Книги/Мы.md")) {
		t.Fatal("read")
	}
}

// Источников несколько — список под строкой.
func TestToNoteAsk(t *testing.T) {
	two := strings.Replace(noted(shelfText), `{"folder":"Книги"}`, `{"folder":"Книги"},`+"\n"+`  {"folder":"Папка","rules":[{"field":"тип","op":"is","value":"книга"}]}`, 1)
	start := func() model {
		m := shelf(t, 130, 26)
		put(t, m.base, "Полка.database", two)
		m = drive(t, m, tableChangedMsg{base: m.base})
		return tkeys(t, on(t, m, "Мы", ""), "ctrl+enter")
	}
	m := start()
	s := strings.Join(tableText(m), "\n")
	if m.editing() == nil || !strings.Contains(s, "› Книги") && !strings.Contains(s, "›  Книги") || !strings.Contains(s, "Папка") || !strings.Contains(s, "Мы") {
		t.Fatal(s)
	}
	m = tkeys(t, m, "esc")
	if m.editing() != nil || get(t, m.base, "Полка.database") != two {
		t.Fatal("esc")
	}
	// Условие «равно» источника заполнилось само, иначе строка пропала бы.
	m = tkeys(t, m, "ctrl+enter down enter")
	if s := get(t, m.base, "Папка/Мы.md"); !strings.Contains(s, "тип: книга") || !strings.Contains(s, "роман") || m.shownTable().key != "Папка/Мы.md" {
		t.Fatal(s, m.err)
	}
	m = start()
	m = tkeys(t, m, "'нетакой enter")
	if m.editing() == nil || get(t, m.base, "Полка.database") != two {
		t.Fatal("нет такой папки")
	}
	m = tkeys(t, m, "ctrl+backspace 'пап enter")
	if !has(t, filepath.Join(m.base, "Папка/Мы.md")) {
		t.Fatal(m.err)
	}
	// new files названа — вопроса нет.
	m = shelf(t, 130, 26)
	put(t, m.base, "Полка.database", strings.Replace(two, "\"views\"", "\"newFiles\": \"Папка\",\n\"views\"", 1))
	m = drive(t, m, tableChangedMsg{base: m.base})
	m = tkeys(t, on(t, m, "Мы", ""), "ctrl+enter")
	if m.editing() != nil || !has(t, filepath.Join(m.base, "Папка/Мы.md")) {
		t.Fatal(m.err)
	}
	// Уйти из списка мышью или вкладкой — ничего не создать.
	m = tkeys(t, start(), "tab alt+left")
	if m.focus != focusTree || m.editing() != nil || get(t, m.base, "Полка.database") != two {
		t.Fatal(m.focus, m.err)
	}
	for w := MinW; w < 150; w += 11 {
		for _, h := range []int{MinH, 14, 30} {
			m := start()
			m.width, m.height = w, h
			m = drive(t, m, nil)
			for i, r := range strings.Split(m.render(), "\n")[:h-1] {
				if lipgloss.Width(r) != w {
					t.Fatalf("%d×%d: строка %d\n%s", w, h, i, ansi.Strip(m.render()))
				}
			}
		}
	}
}

// База не записалась — заметки нет.
func TestToNoteSwap(t *testing.T) {
	m := shelf(t, 130, 26)
	n := madeNote{path: "Книги/Мы.md", text: "x"}
	if err := n.swap(m.base, "нет.database", "", "y"); err == nil || has(t, filepath.Join(m.base, "Книги/Мы.md")) {
		t.Fatal(err)
	}
}

// С настоящим Neovim: заметка открывается, таблица остаётся, отмена закрывает её
// вкладку.
func TestToNoteNvim(t *testing.T) {
	lv := newSplit(t, 150, 30)
	b := lv.m.base
	put(t, b, "Полка.database", noted(shelfText))
	put(t, b, "Книги/Дюна.md", dune)
	lv.write()
	lv.update(readTree(b, "", "Книги")())
	lv.pick("Полка.database", enterKey)
	idle := func(m model) bool { t := m.shownTable(); return t != nil && t.ready && t.pending == 0 && !m.load.busy }
	lv.pump("таблица", idle)
	tabs := len(lv.m.tabs)
	on(t, lv.m, "Мы", "")
	lv.typ(ctrlEnter, ctrlEnter) // двойной Ctrl+Enter не открывает файл раньше, чем он есть
	lv.pump("заметка", func(m model) bool { return m.file == "Книги/Мы.md" })
	lv.settle()
	if n := len(strings.Split(lv.buf(), "\n")); lv.m.pos[0] != n || !strings.HasSuffix(lv.buf(), "---\n") {
		t.Fatalf("курсор на строке %d из %d: %q", lv.m.pos[0], n, lv.buf())
	}
	// Ещё ничего не набрано — Ctrl+Z и здесь отменяет создание: снова таблица.
	lv.typ(keyed("ctrl+z"))
	lv.pump("отмена из заметки", func(m model) bool { return idle(m) && len(m.tabs) == tabs && m.shownTable().rowAt("#2") >= 0 })
	if has(t, filepath.Join(b, "Книги/Мы.md")) || get(t, b, "Полка.database") != noted(shelfText) || lv.m.err != "" {
		t.Fatal(lv.m.err)
	}
	lv.typ(keyed("ctrl+shift+z"))
	lv.pump("возврат", func(m model) bool { return idle(m) && m.shownTable().rowAt("Книги/Мы.md") >= 0 })
	lv.typ(ctrlEnter)
	lv.pump("заметка", func(m model) bool { return m.file == "Книги/Мы.md" })
	lv.settle()
	// Набрали и всё стёрли отменой — лишний Ctrl+Z файл не уносит.
	lv.typ(txt("а")...)
	lv.typ(keyed("ctrl+z"), keyed("ctrl+z"))
	lv.pump("подсказка", func(m model) bool { return strings.Contains(m.err, "ctrl+z in the table") })
	if !has(t, filepath.Join(b, "Книги/Мы.md")) {
		t.Fatal("файл пропал")
	}
	if len(lv.m.tabs) != tabs+1 || !strings.Contains(lv.buf(), "роман") || lv.m.inConflict() || lv.m.focus != focusEditor {
		t.Fatal(lv.m.tabs, lv.buf())
	}
	back := func() {
		t.Helper()
		lv.typ(ctrlDigit(rune('0' + lv.m.nums[lv.m.tabAt("Полка.database")])))
		lv.pump("таблица", idle)
	}
	back()
	lv.typ(keyed("ctrl+z"))
	lv.pump("отмена", func(m model) bool { return idle(m) && len(m.tabs) == tabs && m.shownTable().rowAt("#2") >= 0 })
	if has(t, filepath.Join(b, "Книги/Мы.md")) {
		t.Fatal("файл остался")
	}
	// Написали в заметке и не сохранили сами — отмена видит и это.
	lv.typ(keyed("ctrl+shift+z"))
	lv.pump("возврат", func(m model) bool { return idle(m) && m.shownTable().rowAt("Книги/Мы.md") >= 0 })
	on(t, lv.m, "Мы", "")
	lv.typ(ctrlEnter)
	lv.pump("заметка", func(m model) bool { return m.file == "Книги/Мы.md" })
	lv.settle()
	lv.typ(txt("мысль")...)
	back()
	lv.typ(keyed("ctrl+z"))
	lv.pump("отказ", func(m model) bool { return idle(m) && strings.Contains(m.err, errChanged.Error()) })
	if !fileHasText(b, "Книги/Мы.md", "мысль") || fileHasText(b, "Полка.database", `"Мы"`) {
		t.Fatal("отмена тронула написанное")
	}
	db, err := database.Parse(get(t, b, "Полка.database"))
	if err != nil || len(db.Records) != 1 {
		t.Fatal(err, db.Records)
	}
}

// Вид файла не выбран — вопрос после папки; board и суперфайл — тоже строки.
func TestToNoteType(t *testing.T) {
	for i, want := range []string{"Книги/Мы.md", "Книги/Мы.board", "Книги/Мы.super"} {
		m := shelf(t, 130, 26)
		m = tkeys(t, on(t, m, "Мы", ""), "ctrl+enter")
		if f := m.shownTable().field; f == nil || f.ask != askType || !strings.Contains(strings.Join(tableText(m), "\n"), "superfile") {
			t.Fatal(strings.Join(tableText(m), "\n"))
		}
		m = tkeys(t, m, strings.Repeat("down ", i)+"enter")
		if !strings.Contains(get(t, m.base, want), "роман") || m.shownTable().key != want || rowNames(m) != "Аэлита, Дюна, Мы" {
			t.Fatal(want, m.shownTable().key, rowNames(m), m.err)
		}
		m = tkeys(t, m, "ctrl+z")
		if has(t, filepath.Join(m.base, want)) || get(t, m.base, "Полка.database") != shelfText {
			t.Fatal(m.err)
		}
	}
	// Папка и вид — подряд; Esc на втором — ничего.
	two := strings.Replace(shelfText, `{"folder":"Книги"}`, `{"folder":"Книги"},{"folder":"Папка"}`, 1)
	m := shelf(t, 130, 26)
	put(t, m.base, "Полка.database", two)
	m = drive(t, m, tableChangedMsg{base: m.base})
	m = tkeys(t, on(t, m, "Мы", ""), "ctrl+enter down enter esc")
	if m.editing() != nil || get(t, m.base, "Полка.database") != two {
		t.Fatal("esc")
	}
	m = tkeys(t, m, "ctrl+enter down enter 'бор")
	m = tkeys(t, m, "ctrl+backspace 'boa enter")
	if !has(t, filepath.Join(m.base, "Папка/Мы.board")) {
		t.Fatal(m.err)
	}
	// Запись не годится ни для какого файла — вопроса нет.
	m = shelf(t, 130, 26)
	put(t, m.base, "Полка.database", strings.Replace(shelfText, `"name":"Мы"`, `"name":"Мы/Они"`, 1))
	m = drive(t, m, tableChangedMsg{base: m.base})
	if m = tkeys(t, on(t, m, "Мы/Они", ""), "ctrl+enter"); m.editing() != nil || !strings.Contains(m.err, "does not fit") {
		t.Fatal(m.err)
	}
	// Виды файлов базы — те же, что в дереве.
	for _, k := range database.FileTypes {
		if ft, ok := typeNamed(k.Name); !ok || ft.ext != k.Ext {
			t.Fatal(k)
		}
	}
}

// file type в меню.
func TestSideFileType(t *testing.T) {
	m := withMenu(t, 130, 40)
	t0 := m.shownTable()
	t0.side.open[sideSource] = true
	t0.side.cur = "type"
	m = tkeys(t, m, "enter down down enter")
	if disk(t, m).NewType != "board" || !strings.Contains(menuText(m), "board") {
		t.Fatal(disk(t, m).NewType, m.err, menuText(m))
	}
	m = tkeys(t, m, "ctrl+z")
	if disk(t, m).NewType != "" {
		t.Fatal("отмена")
	}
}
