package main

import (
	"strings"
	"testing"
)

const plan = "текст\n\n| а | б | в |\n| --- | --- | --- |\n| 1 | 2 | 3 |\n| 4 | 5 | 6 |\n\nниже"

// Правка таблицы клавишами: keys — от строки над таблицей, в write.
func TestNoteTableEdit(t *testing.T) {
	const head, rule = "| а | б | в |", "| --- | --- | --- |"
	table := func(lines ...string) string { return "текст\n\n" + strings.Join(lines, "\n") + "\n\nниже" }
	for _, c := range []struct{ name, keys, want string }{
		{"заменить буквами", "down 'щука enter", table(head, rule, "| щука | 2 | 3 |", "| 4 | 5 | 6 |")},
		{"дописать", "down enter '0 enter", table(head, rule, "| 10 | 2 | 3 |", "| 4 | 5 | 6 |")},
		{"Esc оставляет", "down enter '0 esc", plan},
		{"черта", "down enter '|_б enter", table(head, rule, `| 1\| б | 2 | 3 |`, "| 4 | 5 | 6 |")},
		{"черта со своей \\", "down 'a\\|b enter", table(head, rule, `| a\|b | 2 | 3 |`, "| 4 | 5 | 6 |")},
		{"вопрос и read", "down x ctrl+i enter", plan},
		{"текст вплотную", "down down down 'п|р", strings.Replace(plan, "\n\nниже", "\n\nп|р\nниже", 1)},
		{"Tab", "down '7 tab '8 enter", table(head, rule, "| 7 | 28 | 3 |", "| 4 | 5 | 6 |")},
		{"Shift+Tab", "down right '7 shift+tab '8 enter", table(head, rule, "| 18 | 7 | 3 |", "| 4 | 5 | 6 |")},
		{"щёлкнули в другую зону", "down '7 ctrl+i", table(head, rule, "| 7 | 2 | 3 |", "| 4 | 5 | 6 |")},
		{"очистить", "down delete", table(head, rule, "|  | 2 | 3 |", "| 4 | 5 | 6 |")},
		{"очистить несколько", "down shift+right shift+right delete", table(head, rule, "|  |  |  |", "| 4 | 5 | 6 |")},
		{"новая строка", "down ctrl+a '7 enter ' enter '9 enter", table(head, rule, "| 1 | 2 | 3 |", "| 7 |  | 9 |", "| 4 | 5 | 6 |")},
		{"удалить строку", "down x enter", table(head, rule, "| 4 | 5 | 6 |")},
		{"не удалить", "down x x esc", plan},
		{"удалить последнюю", "down down x enter x enter", table(head, rule)},
		{"подвинуть", "down alt+down", table(head, rule, "| 4 | 5 | 6 |", "| 1 | 2 | 3 |")},
		{"у края — ничего", "down alt+up", plan},
		{"переименовать", "'г enter", table("| г | б | в |", rule, "| 1 | 2 | 3 |", "| 4 | 5 | 6 |")},
		{"новый столбец", "ctrl+a 'н enter", table("| а | н | б | в |", "| --- | --- | --- | --- |", "| 1 |  | 2 | 3 |", "| 4 |  | 5 | 6 |")},
		{"удалить столбец", "right x enter", table("| а | в |", "| --- | --- |", "| 1 | 3 |", "| 4 | 6 |")},
		{"удалить два", "shift+right x enter", table("| в |", "| --- |", "| 3 |", "| 6 |")},
		{"удалить таблицу", "shift+right shift+right x enter", "текст\n\n\nниже"},
		{"подвинуть столбец", "alt+right alt+right", table("| б | в | а |", rule, "| 2 | 3 | 1 |", "| 5 | 6 | 4 |")},
		{"столбец у края", "alt+left", plan},
		{"подряд", "down shift+right shift+right enter '0 enter '1 enter '2 enter", table(head, rule, "| 10 | 21 | 32 |", "| 4 | 5 | 6 |")},
		{"подряд прервать", "down shift+right enter '0 enter '1 esc", table(head, rule, "| 10 | 2 | 3 |", "| 4 | 5 | 6 |")},
		{"подряд заголовки", "shift+right enter '1 enter '2 enter", table("| а1 | б2 | в |", rule, "| 1 | 2 | 3 |", "| 4 | 5 | 6 |")},
		{"отменить", "down '7 enter ctrl+z", plan},
		{"отменить по шагу", "down '7 enter right '8 enter ctrl+z", table(head, rule, "| 7 | 2 | 3 |", "| 4 | 5 | 6 |")},
		{"отменить столбец и вернуть", "ctrl+a 'н enter ctrl+z ctrl+z ctrl+shift+z", table("| а |  | б | в |", "| --- | --- | --- | --- |", "| 1 |  | 2 | 3 |", "| 4 |  | 5 | 6 |")},
		{"отменить удаление", "down x enter ctrl+z", plan},
	} {
		t.Run(c.name, func(t *testing.T) {
			lv := newNoted(t, plan, 80, 24)
			lv.write()
			lv.press("down down " + c.keys)
			if got := lv.buf(); got != c.want {
				t.Fatalf("получилось:\n%s\nнужно:\n%s", got, c.want)
			}
		})
	}
}

// Копирование и вставка — ячейки через табуляцию; лишнему столбцов не добавляется.
func TestNoteTablePaste(t *testing.T) {
	const head, rule = "| а | б | в |\n| --- | --- | --- |\n", "\n\nниже"
	clip := fakeClip(t)
	for _, c := range []struct{ name, clip, keys, want, after, err string }{
		{"скопировать ячейку", "", "down ctrl+c", "| 1 | 2 | 3 |\n| 4 | 5 | 6 |", "1", ""},
		{"скопировать несколько", "", "down shift+right shift+right ctrl+c", "| 1 | 2 | 3 |\n| 4 | 5 | 6 |", "1\t2\t3", ""},
		{"вырезать", "", "down shift+right ctrl+x", "|  |  | 3 |\n| 4 | 5 | 6 |", "1\t2", ""},
		{"строка", "7\t8\n", "down ctrl+v", "| 7 | 8 | 3 |\n| 4 | 5 | 6 |", "7\t8\n", ""},
		{"во все выделенные", "0", "down shift+right shift+right ctrl+v", "| 0 | 0 | 0 |\n| 4 | 5 | 6 |", "0", ""},
		{"строки добавляются", "7\n8\n9", "down down ctrl+v", "| 1 | 2 | 3 |\n| 7 | 5 | 6 |\n| 8 |  |  |\n| 9 |  |  |", "7\n8\n9", ""},
		{"столбцы — нет", "7\t8\t9\t0", "down right ctrl+v", "| 1 | 7 | 8 |\n| 4 | 5 | 6 |", "7\t8\t9\t0", "2 more columns did not fit"},
		{"в поле", "x\ny", "down enter ctrl+v enter", "| 1x y | 2 | 3 |\n| 4 | 5 | 6 |", "x\ny", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			clip.set(c.clip)
			lv := newNoted(t, plan, 80, 24)
			lv.write()
			lv.press("down down " + c.keys)
			if got := lv.buf(); got != "текст\n\n"+head+c.want+rule {
				t.Fatalf("получилось:\n%s", got)
			}
			if clip.get() != c.after || lv.m.err != c.err {
				t.Fatalf("буфер %q, внизу %q", clip.get(), lv.m.err)
			}
		})
	}
}

// Правится только то, что меняли: остальные строки — как были, лишние ячейки целы.
func TestNoteTableKeeps(t *testing.T) {
	lv := newNoted(t, "|а|б|\n|:-:|--|\n|1|2|3|\n|4|\n\n.", 80, 24)
	lv.write()
	lv.press("down '0 enter")
	if got := lv.buf(); got != "|а|б|\n|:-:|--|\n| 0 | 2 | 3 |\n|4|\n\n." {
		t.Fatalf("получилось:\n%s", got)
	}
}

// Файл поменяли снаружи, пока набирали: набранное в чужую строку не ложится.
func TestNoteTableStale(t *testing.T) {
	lv := newNoted(t, plan, 80, 24)
	lv.write()
	lv.press("down down down '7")
	lv.luaResult("vim.api.nvim_buf_set_lines(0, 4, 5, true, {'| 9 | 9 | 9 |'}) return 1")
	lv.press("enter")
	if got := lv.buf(); !strings.Contains(got, "| 9 | 9 | 9 |\n| 4 | 5 | 6 |") {
		t.Fatalf("получилось:\n%s", got)
	}
}

// Ctrl+P, b — новая таблица под абзацем, правятся заголовки подряд.
func TestNoteTableNew(t *testing.T) {
	const empty = "|  |  |  |\n| --- | --- | --- |\n|  |  |  |\n|  |  |  |"
	named := strings.Replace(empty, "|  |  |  |", "| а | б | в |", 1)
	for _, c := range []struct{ name, text, keys, want string }{
		{"пустой файл", "", "ctrl+p b", empty},
		{"заголовки", "", "ctrl+p b 'а enter 'б enter 'в enter", named},
		{"под абзацем", "один\nдва\n\nтри", "ctrl+p b", "один\nдва\n\n" + empty + "\n\nтри"},
		{"на пустой строке", "один\n\nтри", "down ctrl+p b", "один\n\n" + empty + "\n\nтри"},
		{"вплотную", "один\n# два", "ctrl+p b", "один\n\n" + empty + "\n\n# два"},
		{"под заголовком", "# один\nдва", "ctrl+p b", "# один\n\n" + empty + "\n\nдва"},
		{"над кодом", "один\n```\nкод\n\nкод\n```", "ctrl+p b", "один\n\n" + empty + "\n\n```\nкод\n\nкод\n```"},
		{"в коде", "```\nкод\n```\nдва", "down ctrl+p b", "```\nкод\n```\nдва\n\n" + empty},
		{"отменить", "один", "ctrl+p b esc ctrl+z", "один"},
		{"ниже — текст", "один", "ctrl+p b esc esc 'я", "один\n\n" + empty + "\n\nя"},
	} {
		t.Run(c.name, func(t *testing.T) {
			lv := newNoted(t, c.text, 80, 24)
			lv.write()
			lv.press(c.keys)
			lv.settle()
			if got := lv.buf(); got != c.want {
				t.Fatalf("получилось:\n%s\nнужно:\n%s", got, c.want)
			}
		})
	}
}

// Таблица в журнале: своя у блока, под неё можно писать, не уходя в следующий.
func TestNoteTableBericht(t *testing.T) {
	lv := newBericht(t, berichtText("10:42 один", "11:15 два"), 80, 30)
	lv.press("ctrl+p b 'а enter 'б enter 'в enter")
	lv.press("esc 'под")
	want := berichtText("10:42 один||\x00", "11:15 два")
	want = strings.Replace(want, "\x00", "| а | б | в |\n| --- | --- | --- |\n|  |  |  |\n|  |  |  |\n\nпод", 1)
	if got := lv.buf(); got != want {
		t.Fatalf("получилось:\n%s\nнужно:\n%s", got, want)
	}
}

// Ctrl+Z и сразу буквы, не дожидаясь Neovim: они ложатся в уже отменённую таблицу.
func TestNoteTableUndoFast(t *testing.T) {
	lv := newNoted(t, plan, 80, 24)
	lv.write()
	lv.press("down down down '7 enter")
	lv.typ(keyed("ctrl+z"))
	lv.typ(txt("щука")...)
	lv.typ(keyed("enter"))
	if got := lv.buf(); got != strings.Replace(plan, "| 1 |", "| щука |", 1) {
		t.Fatalf("получилось:\n%s", got)
	}
}

// Без правки — ни знака: ни пробелы внутри ячейки, ни отступ таблицы не меняются.
func TestNoteTableUntouched(t *testing.T) {
	const text = "- список\n\n  | а | б |\n  |---|---|\n  | `a  b` | 2 |\n\n."
	lv := newNoted(t, text, 80, 24)
	lv.write()
	lv.press("down down down enter enter")
	if got := lv.buf(); got != text {
		t.Fatalf("получилось:\n%s", got)
	}
	lv.press("right '3 enter")
	if got := lv.buf(); got != strings.Replace(text, "| 2 |", "| 3 |", 1) {
		t.Fatalf("получилось:\n%s", got)
	}
}

// Записанное читается обратно тем же.
func TestNoteCellsBack(t *testing.T) {
	for _, s := range []string{"", "a", "a|b", `a\\`, `\*`, "[[а|б]]", `\\|`, "||", "`|`"} {
		if got := noteCells(noteLine([]string{s, "x"})); len(got) != 2 || got[0] != s || got[1] != "x" {
			t.Errorf("%q → %q", s, got)
		}
	}
}

// Ctrl+P, b и сразу буквы, не дожидаясь Neovim: они ложатся в заголовки.
func TestNoteTableNewFast(t *testing.T) {
	lv := newNoted(t, "", 80, 24)
	lv.write()
	lv.press("ctrl+p")
	lv.typ(txt("bщука")...)
	lv.typ(keyed("enter"))
	lv.typ(txt("сом")...)
	lv.typ(keyed("enter"))
	if got, _, _ := strings.Cut(lv.buf(), "\n"); got != "| щука | сом |  |" {
		t.Fatalf("получилось:\n%s", lv.buf())
	}
}
