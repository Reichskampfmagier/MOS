package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

var (
	ctrlE    = tea.KeyPressMsg{Code: 'e', Mod: tea.ModCtrl}
	keyF     = tea.KeyPressMsg{Code: 'f', Text: "f"}
	toArch   = tea.KeyPressMsg{Code: tea.KeyRight, Mod: tea.ModCtrl | tea.ModAlt}
	toFiles  = tea.KeyPressMsg{Code: tea.KeyLeft, Mod: tea.ModCtrl | tea.ModAlt}
	spaceKey = tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}
	shiftSp  = tea.KeyPressMsg{Code: tea.KeySpace, Mod: tea.ModShift}
)

func rowPaths(m model) string {
	var out []string
	for _, r := range m.tree.rows {
		out = append(out, strings.Replace(r.path, ArchiveDir, "@", 1))
	}
	return strings.Join(out, " ")
}

// Ctrl+E спрашивает и убирает; архив показывает те же папки; F возвращает; X удаляет
// насовсем; создавать и переносить в архиве нельзя.
func TestArchiveTree(t *testing.T) {
	b := archiveBase(t)
	m := treeModel(t, b)
	m = dkeys(t, at(t, m, "корень.md"), ctrlE)
	if m.tree.confirm != "корень.md" || !strings.Contains(strings.Join(treeText(m), "\n"), "archive?") {
		t.Fatal(treeText(m))
	}
	m = dkeys(t, m, ctrlE) // второй раз — ничего
	if m.tree.confirm == "" {
		t.Error("вопрос снялся")
	}
	m = dkeys(t, m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.tree.confirm != "" || !has(t, filepath.Join(b, "корень.md")) {
		t.Error("Esc")
	}
	m = dkeys(t, m, ctrlE, enterKey)
	if m.err != "" || rowPaths(m) != "Право" {
		t.Fatal(m.err, rowPaths(m))
	}
	m, _ = m.fold("Право", true)
	m = drive(t, m, readTree(b, "", "Право")())
	m = dkeys(t, at(t, m, "Право/Иск.md"), ctrlE, enterKey, toArch)
	if rowPaths(m) != "@/Право @/корень.md" || !strings.Contains(m.topLine(m.st, m.layout()), "archive") {
		t.Fatal(rowPaths(m))
	}
	line := func() string { return ansi.Strip(m.bottomLine(m.st, m.layout())) }
	m = at(t, m, ArchiveDir+"/корень.md")
	if s := line(); !strings.Contains(s, "archived today") {
		t.Error(s)
	}
	m = at(t, m, ArchiveDir+"/Право")
	if s := line(); strings.Contains(s, "archived") {
		t.Error("папку не убирали", s)
	}
	m = dkeys(t, m, ctrlA, ctrlN, ctrlX, ctrlE)
	if m.tree.create || m.tree.field != nil || len(m.tree.cut) > 0 || m.tree.confirm != "" {
		t.Error("в архиве только смотрят, возвращают и удаляют")
	}
	m = dkeys(t, m, tea.KeyPressMsg{Code: tea.KeyRight})
	if rowPaths(m) != "@/Право @/Право/Иск.md @/Право/Иск.md.layers/слой.md @/корень.md" {
		t.Error(rowPaths(m))
	}
	// Вернуть папку: всё, что в ней убрано; в файлах базы это видно сразу.
	m = dkeys(t, m, keyF)
	if !strings.Contains(strings.Join(treeText(m), "\n"), "restore?") {
		t.Error(treeText(m))
	}
	m = dkeys(t, m, enterKey)
	if m.err != "" || rowPaths(m) != "@/корень.md" || m.tree.cur != ArchiveDir+"/корень.md" {
		t.Fatal(m.err, rowPaths(m), m.tree.cur)
	}
	m = dkeys(t, m, toFiles)
	if s := rowPaths(m); !strings.HasPrefix(s, "Право Право/Рим Право/Иск.md") || m.tree.root != "" || !under(m.tree.cur, "Право/Иск.md") && m.tree.cur != "Право/Иск.md.layers" {
		t.Error(s, m.tree.cur)
	}
	// Отмена возврата, глядя в файлы, — и отмена отправки.
	m = dkeys(t, m, ctrlZ)
	if has(t, filepath.Join(b, "Право/Иск.md")) {
		t.Error("Ctrl+Z не вернул в архив", m.err)
	}
	m = dkeys(t, m, ctrlZ)
	if !has(t, filepath.Join(b, "Право/Иск.md")) || m.err != "" {
		t.Error("Ctrl+Z не вернул из архива", m.err)
	}
	m = dkeys(t, m, toArch, keyX)
	if !strings.Contains(strings.Join(treeText(m), "\n"), "delete forever?") {
		t.Error(treeText(m))
	}
	m = dkeys(t, m, enterKey)
	if m.err != "" || rowPaths(m) != "" || strings.Contains(baseTexts(t, b), "корень") {
		t.Error(m.err, rowPaths(m))
	}
	if s := strings.Join(treeText(m), ""); !strings.Contains(s, "empty") {
		t.Error(s)
	}
}

// Выделенное уходит и удаляется разом; дерево начинает с файлов; в базу раскрытое в
// архиве не пишется.
func TestArchiveMany(t *testing.T) {
	b := archiveBase(t)
	m := treeModel(t, b)
	m = at(t, m, "Право")
	m = dkeys(t, m, spaceKey)
	m = dkeys(t, at(t, m, "корень.md"), shiftSp, ctrlE)
	if m.tree.ask != "archive 2?" {
		t.Error(m.tree.ask)
	}
	m = dkeys(t, m, enterKey, toArch)
	if rowPaths(m) != "@/Право @/корень.md" || m.err != "" {
		t.Fatal(rowPaths(m), m.err)
	}
	m = dkeys(t, at(t, m, ArchiveDir+"/Право"), tea.KeyPressMsg{Code: tea.KeyRight})
	data, _ := os.ReadFile(filepath.Join(b, TreeFile))
	if strings.Contains(string(data), "archive") {
		t.Error(string(data))
	}
	m = dkeys(t, at(t, m, ArchiveDir+"/Право"), spaceKey)
	m = dkeys(t, at(t, m, ArchiveDir+"/корень.md"), shiftSp, keyX, enterKey)
	if s := baseTexts(t, b); s != "" {
		t.Error(s)
	}
}

// Щелчок по подписи переключает вид, узкое дерево показывает только открытый; из архива
// не тащат.
func TestArchiveMouse(t *testing.T) {
	b := archiveBase(t)
	m := treeModel(t, b)
	m = dkeys(t, at(t, m, "корень.md"), ctrlE, enterKey)
	for i, name := range []string{"archive", "files"} {
		x := strings.Index(ansi.Strip(m.frame(m.st, m.layout())), name)
		line := []rune(strings.SplitN(ansi.Strip(m.frame(m.st, m.layout())), "\n", 2)[0])
		x = strings.Index(string(line), name)
		x = len([]rune(string(line)[:x]))
		m = drive(t, m, tea.MouseClickMsg{X: x, Y: 0, Button: tea.MouseLeft})
		if m.tree.arch() != (i == 0) {
			t.Fatal(name, m.tree.root)
		}
	}
	m = dkeys(t, m, toArch)
	m = drive(t, m, tea.MouseClickMsg{X: 5, Y: 1, Button: tea.MouseLeft})
	m = drive(t, m, tea.MouseMotionMsg{X: 5, Y: 4, Button: tea.MouseLeft})
	m = drive(t, m, tea.MouseReleaseMsg{X: 5, Y: 4, Button: tea.MouseLeft})
	if s := baseTexts(t, b); !strings.Contains(s, "@/корень.md") {
		t.Error("вытащили мышью", s)
	}
	if s, spans := m.treeNames(m.st, 12); len(spans) != 1 || !strings.Contains(ansi.Strip(s), "archive") {
		t.Error(s)
	}
}

// Файл из архива открывается только для чтения, и в write тоже; вернули — вкладка та же,
// и его можно править; убрали или удалили — закрывается.
func TestArchiveRead(t *testing.T) {
	lv := newSplit(t, 110, 24)
	b := lv.m.base
	lv.write()
	lv.pick("а.md", enterKey)
	lv.pump("а открыта", func(m model) bool {
		return m.file == "а.md" && m.scr != nil && strings.Contains(m.scr.text(), "а-текст")
	})
	lv.typ(txt("Я")...)
	lv.settle()
	lv.pick("а.md", ctrlE)
	lv.typ(enterKey)
	a := ArchiveDir + "/а.md"
	lv.pump("убрана", func(m model) bool { return m.tabAt("а.md") < 0 && has(t, filepath.Join(b, a)) })
	if data, _ := os.ReadFile(filepath.Join(b, a)); !strings.HasPrefix(string(data), "Я") {
		t.Errorf("правка пропала: %q", data)
	}
	lv.m.focus = focusTree
	lv.typ(toArch)
	lv.pump("архив", func(m model) bool { return len(m.tree.rows) == 1 })
	lv.pick(a, enterKey)
	lv.pump("читается", func(m model) bool { return m.file == a && strings.Contains(m.scr.text(), "а-текст") })
	lv.settle()
	if s := lv.frameRows()[lv.m.layout().h+1]; !strings.Contains(s, "read") || !strings.Contains(s, "archive") {
		t.Error(s)
	}
	if s := strings.Join(lv.frameRows(), "\n"); strings.Contains(s, ".lagezentrum") {
		t.Error("видна служебная папка", s)
	}
	was, _ := os.ReadFile(filepath.Join(b, a))
	lv.typ(txt("iНЕТ")...)
	lv.settle()
	if ok := lv.luaResult(`return vim.bo.modifiable or vim.bo.modified or vim.fn.mode() == 'i'`); ok != false {
		t.Error("файл из архива правится", ok)
	}
	lv.command("w")
	lv.settle()
	if now, _ := os.ReadFile(filepath.Join(b, a)); string(now) != string(was) {
		t.Errorf("%q", now)
	}
	lv.pick(a, keyF)
	lv.typ(enterKey)
	lv.pump("вернулась", func(m model) bool { return m.file == "а.md" })
	lv.settle()
	if ok := lv.luaResult(`return vim.bo.modifiable`); ok != true {
		t.Error("после возврата не правится")
	}
	// Отменили возврат — вкладка закрылась; отменили отправку — открытая из архива
	// остаётся и снова правится.
	lv.m.focus = focusTree
	lv.typ(ctrlZ)
	lv.pump("снова в архиве", func(m model) bool {
		return m.tabAt("а.md") < 0 && has(t, filepath.Join(b, a)) && len(m.tree.rows) == 1
	})
	lv.pick(a, enterKey)
	lv.pump("читается", func(m model) bool { return m.file == a && strings.Contains(m.scr.text(), "а-текст") })
	lv.m.focus = focusTree
	lv.typ(ctrlZ)
	lv.pump("снова в базе", func(m model) bool { return m.file == "а.md" && m.tabAt(a) < 0 })
	lv.settle()
	lv.m.focus = focusEditor
	lv.settle()
	lv.typ(txt("Ж")...)
	lv.settle()
	if !strings.Contains(lv.m.scr.text(), "Ж") {
		t.Error("не набирается", lv.m.scr.text())
	}
}

// Таблица из архива показывает строки, но не правится.
func TestArchiveTable(t *testing.T) {
	lv := newSplit(t, 170, 40)
	b := lv.m.base
	put(t, b, "Полка.database", shelfText)
	put(t, b, "Книги/Дюна.md", duneLong)
	lv.write()
	if _, err := archiveItem(b, "Полка.database"); err != nil {
		t.Fatal(err)
	}
	lv.m.focus = focusTree
	lv.typ(toArch)
	a := ArchiveDir + "/Полка.database"
	lv.pump("архив", func(m model) bool { return len(m.tree.rows) == 1 })
	lv.pick(a, enterKey)
	lv.pump("таблица", func(m model) bool { tb := m.shownTable(); return tb != nil && tb.ready && !m.load.busy })
	if tb := lv.m.shownTable(); tb.err != "" || len(tb.rows) == 0 {
		t.Fatal(tb.err, len(tb.rows))
	}
	was, _ := os.ReadFile(filepath.Join(b, a))
	if s := lv.frameRows()[lv.m.layout().h+1]; !strings.Contains(s, " Полка.database ─ archive ─ read ") {
		t.Error(s)
	}
	lv.typ(ctrlA, keyX, enterKey, tea.KeyPressMsg{Code: tea.KeyRight}, keyF)
	lv.typ(txt("5")...)
	lv.typ(enterKey)
	lv.settle()
	if now, _ := os.ReadFile(filepath.Join(b, a)); string(now) != string(was) || lv.m.editing() != nil {
		t.Error("таблица в архиве изменилась")
	}
	if s := baseTexts(t, b); !strings.Contains(s, "Книги/Дюна.md") {
		t.Error(s)
	}
}

// Файл изменили снаружи, пока в нём правка: сначала решить, чья версия, потом убирать.
func TestArchiveConflict(t *testing.T) {
	b := archiveBase(t)
	m := treeModel(t, b)
	m.conflicts = map[string]bool{"Право/Иск.md": true}
	m = dkeys(t, at(t, m, "Право"), ctrlE, enterKey)
	if m.err == "" || !has(t, filepath.Join(b, "Право/Иск.md")) {
		t.Error(m.err)
	}
}
