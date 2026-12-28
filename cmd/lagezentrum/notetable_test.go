package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

const fishing = "над таблицей\n\n| дата | место | вода |\n| --- | --- | --- |\n| 23 ноя | [[Русло\\|русло]], **поворот** | 5 °C |\n| 14 ноя | Старица | 12 °C |\n\nпод таблицей"

// newNoted — заметка с таблицами: по цветам строк видно, где они.
func newNoted(t *testing.T, text string, w, h int) *live {
	t.Helper()
	lv := newLive(t, text, w, h)
	lv.m.ed.lua(highlightLua, hlGroups(lv.m.st))
	lv.settle()
	return lv
}

// noted — таблица нарисована и под курсором Neovim сказал, где он.
func (lv *live) noted(row, col int) {
	lv.t.Helper()
	lv.settle()
	if n := lv.m.notes; n.id == 0 || n.row != row || n.col != col {
		lv.t.Fatalf("курсор: таблица %d, %d:%d, нужно %d:%d\n%s", n.id, n.row, n.col, row, col, strings.Join(lv.column(), "\n"))
	}
	if c := lv.luaResult("return vim.fn.line('.')"); toInt(c) != lv.m.notes.at(lv)+row {
		lv.t.Fatalf("Neovim на строке %v, а курсор — на %d таблицы", c, row)
	}
}

// at — строка файла (с 1), где начинается таблица под курсором.
func (n *noteTables) at(lv *live) int {
	lines := strings.Split(lv.buf(), "\n")
	return slices.Index(lines, n.all[n.id].raw[0]) + 1
}

func (lv *live) outside() {
	lv.t.Helper()
	lv.settle()
	if lv.m.noteOn() != nil {
		lv.t.Fatalf("курсор остался в таблице: %+v", lv.m.notes)
	}
}

// Таблица нарисована и в read, и в write: чёрточек не видно, рамка вокруг, числа —
// вправо, ссылки и форматирование — без знаков.
func TestNoteTableLook(t *testing.T) {
	lv := newNoted(t, fishing, 80, 20)
	want := []string{
		"над таблицей", "",
		"┌────────┬────────────────┬───────┐",
		"│   дата │ место          │  вода │",
		"├────────┼────────────────┼───────┤",
		"│ 23 ноя │ русло, поворот │  5 °C │",
		"│ 14 ноя │ Старица        │ 12 °C │",
		"└────────┴────────────────┴───────┘",
		"", "под таблицей",
	}
	lv.settle()
	lv.starts("read", want...)
	lv.write()
	lv.starts("write", want...)
	if lv.buf() != fishing {
		t.Fatal("текст изменился")
	}
}

// ↓ заходит в заголовок, дальше — по строкам, ниже последней — в текст; ↑ — обратно.
func TestNoteTableWalk(t *testing.T) {
	for _, write := range []bool{false, true} {
		lv := newNoted(t, fishing, 80, 20)
		lv.settle()
		if write {
			lv.write()
		}
		lv.press("down down")
		lv.noted(0, 0)
		lv.press("right down")
		lv.noted(2, 1)
		lv.press("end down")
		lv.noted(3, 2)
		lv.press("right home")
		lv.noted(3, 0)
		lv.press("down")
		lv.outside()
		lv.press("up")
		lv.noted(3, 0)
		lv.press("ctrl+up")
		lv.noted(0, 0)
		lv.press("up")
		lv.outside()
		lv.press("down esc")
		lv.outside()
		if l := toInt(lv.luaResult("return vim.fn.line('.')")); l != 7 {
			t.Fatalf("после Esc — строка %d", l)
		}
		if lv.buf() != fishing {
			t.Fatalf("текст изменился:\n%s", lv.buf())
		}
	}
}

// Клавиши быстрее, чем Neovim успевает ответить: в скрытый текст ничего не попадает.
func TestNoteTableFast(t *testing.T) {
	lv := newNoted(t, fishing, 80, 20)
	lv.write()
	lv.typ(keyed("down"), keyed("down"), keyed("down"))
	lv.typ(txt("щука")...)
	lv.typ(keyed("enter"))
	lv.settle()
	if got := lv.buf(); got != strings.Replace(fishing, "| 23 ноя |", "| щука |", 1) {
		t.Fatalf("получилось:\n%s", got)
	}
}

// Таблица в начале и в конце файла: из неё можно выйти, в write — в новую строку.
func TestNoteTableAlone(t *testing.T) {
	const alone = "| а | б |\n|---|---|\n| 1 | 2 |"
	lv := titled(t, "n.md", alone, 80, 30)
	lv.settle()
	lv.noted(0, 0)
	if !slices.ContainsFunc(lv.column(), func(s string) bool { return s == "┌───┬───┐" }) || !strings.Contains(strings.Join(lv.column()[:3], ""), "n") {
		t.Fatalf("не видно названия или рамки:\n%s", strings.Join(lv.column(), "\n"))
	}
	lv.press("down down") // под таблицей текста нет: только нет выделения
	lv.settle()
	if !lv.m.notes.off {
		t.Fatal("выделение осталось")
	}
	lv.press("up")
	lv.noted(2, 0)
	lv.write()
	lv.noted(2, 0)
	lv.press("down 'ниже")
	if got := lv.buf(); got != alone+"\n\nниже" {
		t.Fatalf("получилось:\n%s", got)
	}
}

// Узкое окно: широкие столбцы сжимаются, потом таблица листается за курсором.
func TestNoteTableNarrow(t *testing.T) {
	lv := newNoted(t, ".\n\n| один | два | три |\n|---|---|---|\n| "+strings.Repeat("длинно ", 20)+"| два | три |\n\n.", 60, 20)
	lv.settle()
	w := lv.m.layout().textW
	for _, r := range lv.column()[2:7] {
		if ansi.StringWidth(r) != w {
			t.Fatalf("не во всю колонку (%d):\n%s", w, strings.Join(lv.column(), "\n"))
		}
	}
	if !strings.Contains(lv.column()[5], "…") {
		t.Fatal("длинное не обрезано")
	}
	head := "|"
	for range 12 {
		head += " столбец |"
	}
	lv = newNoted(t, ".\n\n"+head+"\n"+strings.Repeat("|---", 12)+"|\n"+strings.ReplaceAll(head, "столбец", "x")+"\n\n.", 60, 20)
	lv.settle()
	if !strings.HasSuffix(lv.column()[3], "›") {
		t.Fatalf("не видно, что справа есть ещё:\n%s", strings.Join(lv.column(), "\n"))
	}
	lv.press("down down end")
	if r := lv.column()[3]; !strings.HasPrefix(r, "‹") || !strings.HasSuffix(r, "столбец │") {
		t.Fatalf("не долистали:\n%s", strings.Join(lv.column(), "\n"))
	}
	if r := lv.column()[5]; !strings.HasPrefix(r, "│") {
		t.Fatalf("знак «‹» не только у заголовка:\n%s", strings.Join(lv.column(), "\n"))
	}
	lv.press("home")
	if r := lv.column()[3]; !strings.HasPrefix(r, "│") {
		t.Fatalf("не вернулись:\n%s", strings.Join(lv.column(), "\n"))
	}
}

// Что таблица, а что нет.
func TestNoteTableWhat(t *testing.T) {
	for _, c := range []struct {
		name, text string
		n          int
	}{
		{"обычная", "| а | б |\n|---|---|\n", 1},
		{"без крайних черт", "а | б\n--- | :-:\n1 | 2", 1},
		{"один столбец", "| а |\n| - |\n| 1 |", 1},
		{"две", "| а |\n| - |\n\n| б |\n| - |", 2},
		{"нет чёрточек", "| а | б |\n| 1 | 2 |", 0},
		{"столбцов не столько же", "| а | б |\n|---|\n", 0},
		{"в коде", "```\n| а | б |\n|---|---|\n```", 0},
		{"с отступом — код", "текст\n\n    | а | б |\n    |---|---|", 0},
		{"в свойствах", "---\nx: 1\na | b\n--- | ---\n---\n\nтекст", 0},
		{"просто черта", "один | два\n\nтри", 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			lv := newNoted(t, c.text, 80, 20)
			lv.settle()
			if got := len(lv.m.notes.all); got != c.n {
				t.Fatalf("таблиц %d, нужно %d", got, c.n)
			}
		})
	}
}

// Выделение текста берёт таблицу целиком; Backspace под ней её не портит.
func TestNoteTableSelect(t *testing.T) {
	lv := newNoted(t, fishing, 80, 20)
	lv.write()
	lv.press("down shift+down shift+down")
	lv.settle()
	if len(lv.m.notes.sel) != 1 {
		t.Fatal("таблица не выделена")
	}
	lv.press("shift+up")
	lv.settle()
	if len(lv.m.notes.sel) != 0 {
		t.Fatal("таблица осталась выделенной")
	}
	lv.press("shift+down shift+down shift+down delete")
	if got := lv.buf(); strings.Contains(got, "|") || !strings.HasPrefix(got, "над таблицей") {
		t.Fatalf("таблица не удалилась:\n%s", got)
	}
	lv.press("ctrl+z")
	if got := lv.buf(); got != fishing {
		t.Fatalf("не вернулась:\n%s", got)
	}

	lv = newNoted(t, fishing, 80, 20)
	lv.write()
	lv.press("ctrl+end home up backspace")
	lv.noted(3, 0)
	lv.press("esc up up up up delete")
	lv.noted(0, 0)
	if got := lv.buf(); got != fishing {
		t.Fatalf("текст изменился:\n%s", got)
	}
}

// Мышь: щелчок выбирает ячейку, двойной — правит, потянуть — выделить.
func TestNoteTableMouse(t *testing.T) {
	lv := newNoted(t, fishing, 80, 20)
	lv.write()
	x := lv.m.layout().textX
	at := func(cx, row int) tea.Mouse { return tea.Mouse{X: x + cx, Y: row + 1, Button: tea.MouseLeft} }
	click := func(cx, row int) {
		lv.update(tea.MouseClickMsg(at(cx, row)))
		lv.update(tea.MouseReleaseMsg(at(cx, row)))
	}
	click(12, 6)
	lv.noted(3, 1)
	click(12, 6)
	if lv.m.notes.field == nil {
		t.Fatal("двойной щелчок не правит")
	}
	click(4, 3) // мимо: поле закрывается
	lv.noted(0, 0)
	if lv.m.notes.field != nil {
		t.Fatal("поле осталось")
	}
	lv.update(tea.MouseClickMsg(at(3, 5)))
	lv.update(tea.MouseMotionMsg(at(30, 5)))
	lv.update(tea.MouseReleaseMsg(at(30, 5)))
	lv.noted(2, 2)
	if r := lv.m.notes.run; r == nil || !r.has(0) || !r.has(2) {
		t.Fatalf("не выделено: %+v", r)
	}
	lv.update(tea.MouseClickMsg(at(3, 3))) // столбец — за заголовок
	lv.update(tea.MouseMotionMsg(at(13, 3)))
	lv.update(tea.MouseReleaseMsg(at(13, 3)))
	if got := lv.buf(); !strings.Contains(got, "| место | дата | вода |") || !strings.Contains(got, "| Старица | 14 ноя | 12 °C |") {
		t.Fatalf("столбец не переехал:\n%s", got)
	}
	click(2, 0)
	lv.outside()
}

// Двойная вкладка: таблица в каждой половине своя, щелчок переводит туда.
func TestNoteTableSplit(t *testing.T) {
	lv := newSplit(t, 160, 24)
	lv.m.ed.lua(highlightLua, hlGroups(lv.m.st))
	os.WriteFile(filepath.Join(lv.m.base, "а.md"), []byte(plan), 0o600)
	os.WriteFile(filepath.Join(lv.m.base, "в.md"), []byte(strings.ReplaceAll(plan, "1", "[[б]]")), 0o600)
	lv.update(readFiles(lv.m.base, nil, nil, nil)())
	lv.m = lv.m.openFile("а.md")
	lv.pump("а", func(m model) bool { return m.file == "а.md" && screenHas("текст")(m) })
	lv.pick("в.md", ctrlEnter)
	lv.pump("пара", func(m model) bool { return m.split && len(m.notes.all) == 2 })
	lv.settle()
	find := func(s string) (x, y int) {
		for y, r := range lv.frameRows() {
			if i := strings.Index(r, s); i >= 0 {
				return ansi.StringWidth(r[:i]), y
			}
		}
		t.Fatalf("нет %q:\n%s", s, strings.Join(lv.frameRows(), "\n"))
		return 0, 0
	}
	x, y := find("│ 1 │")
	lv.clickAt(x+6, y)
	lv.settle()
	if n := lv.m.notes; lv.m.file != "а.md" || lv.m.noteOn() == nil || n.row != 2 || n.col != 1 {
		t.Fatalf("щелчок в левой: %s %d:%d", lv.m.file, n.row, n.col)
	}
	lv.typ(ctrlI)
	lv.settle()
	lv.press("'7 enter")
	lv.settle()
	if got := lv.buf(); !strings.Contains(got, "| 1 | 7 | 3 |") {
		t.Fatalf("левая:\n%s", got)
	}
	lv.typ(altRight)
	lv.settle()
	lv.pump("правая", func(m model) bool { return m.file == "в.md" })
	lv.press("down down down")
	lv.settle()
	if n := lv.m.notes; lv.m.noteOn() == nil || n.row != 2 {
		t.Fatalf("курсор в правой: %+v", n)
	}
	lv.typ(tea.KeyPressMsg{Code: tea.KeyEnter, Mod: tea.ModCtrl}) // ссылка — в новой вкладке
	lv.pump("по ссылке", func(m model) bool { return m.file == "б.md" })
}

// Рамка таблицы в начале заметки — под названием, как бы таблица туда ни попала.
func TestNoteTableUnderTitle(t *testing.T) {
	const alone = "| а | б |\n|---|---|\n| 1 | 2 |\n\n"
	for _, c := range []struct{ name, text, keys string }{
		{"новая в пустой", "", "ctrl+p b esc"},
		{"открыли", alone, ""},
		{"правка заголовка", alone, "enter 'x enter"},
		{"столбец", alone, "ctrl+right"},
		{"отмена", alone, "enter 'x enter ctrl+z"},
		{"удалили текст над ней", "а\n" + alone, "delete delete"},
	} {
		t.Run(c.name, func(t *testing.T) {
			lv := titled(t, "n.md", c.text, 80, 30)
			lv.write()
			lv.settle()
			for _, k := range strings.Fields(c.keys) {
				lv.press(k)
				lv.settle()
			}
			rows := lv.column()
			name := slices.IndexFunc(rows, func(s string) bool { return strings.TrimSpace(s) == "n" })
			top := slices.IndexFunc(rows, func(s string) bool { return strings.HasPrefix(s, "┌") })
			if name < 0 || top < name || !strings.HasPrefix(rows[top+1], "│") {
				t.Fatalf("рамка не на месте:\n%s", strings.Join(rows, "\n"))
			}
		})
	}
}
