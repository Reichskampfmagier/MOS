package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"mos/internal/board"
)

// menuBericht — журнал с меню, база открыта, фокус в тексте.
func menuBericht(t *testing.T, text string, w, h int) *live {
	t.Helper()
	lv := newBericht(t, text, w, h)
	lv.m.open, lv.m.tree = true, loadTree(lv.m.base)
	lv.update(readTree(lv.m.base, "")())
	lv.m.focus = focusEditor
	lv.settle()
	return lv
}

const head = "---\ntime: date time\nseparator: gap\n---\n"

// Настройки в файле не видны и не мешают: курсор, счёт строк, правка — как без них.
func TestBerichtProps(t *testing.T) {
	two := []string{"10:42 один", "11:15 два"}
	for _, c := range []struct{ name, keys, want string }{
		{"вверх некуда", "right up up 'Я", berichtText("10:42 Яодин", "11:15 два")},
		{"в начало", "down ctrl+home 'Я", berichtText("10:42 Яодин", "11:15 два")},
		{"backspace в начале", "backspace ctrl+backspace", berichtText(two...)},
		{"всё", "ctrl+a 'Я", berichtText("10:42 Я")},
		{"новый блок", "ctrl+enter 'Я", berichtText("10:42 один", "11:15 два", "14:05 Я")},
		{"время", "left '13 enter", berichtText("11:15 два", "13:42 один")},
		{"склейка", "down backspace", berichtText("10:42 один|два")},
	} {
		t.Run(c.name, func(t *testing.T) {
			lv := newBericht(t, head+berichtText(two...), 100, 16)
			if lv.m.pos != [2]int{1, 1} {
				t.Error("курсор в начале:", lv.m.pos)
			}
			lv.press(c.keys)
			lv.settle()
			if got := lv.buf(); got != head+c.want {
				t.Errorf("%s:\n%s\nнужно\n%s", c.keys, got, head+c.want)
			}
			if s := strings.Join(lv.frameRows(), "\n"); strings.Contains(s, "separator: ") || strings.Contains(s, "---\n") {
				t.Error("свойства видны:\n", s)
			}
		})
	}
	// Текст без времени под свойствами, и одни свойства без текста.
	lv := newBericht(t, head+"старый", 100, 16)
	lv.press("backspace left enter")
	lv.settle()
	if got := lv.buf(); !strings.HasPrefix(got, head+"###### 20") || !strings.HasSuffix(got, "\nстарый") {
		t.Errorf("%q", got)
	}
	lv = newBericht(t, strings.TrimSuffix(head, "\n"), 100, 16)
	lv.press("ctrl+enter 'Я")
	if got := lv.buf(); got != head+berichtText("14:05 Я") {
		t.Errorf("%q", got)
	}
}

// Меню меняет свойства файла; по умолчанию — ничего лишнего в нём нет, чужое цело.
func TestBerichtMenuFile(t *testing.T) {
	text := berichtText("10:42 один", "11:15 два")
	for _, c := range []struct{ name, was, keys, want string }{
		{"дата и время", "", "down enter", "---\ntime: date time\n---\n"},
		{"буквой", "", "n", "---\ntime: date time\n---\n"},
		{"F", "", "down f", "---\ntime: date time\n---\n"},
		{"оба", "", "n g", head},
		{"обратно", head, "up enter up enter", ""},
		{"чужое остаётся", "---\ntags: a\ntime: date\n---\n", "t", "---\ntags: a\n---\n"},
		{"ещё раз своё — как у всех", head, "enter g", ""},
		{"отмена", "", "n ctrl+z", ""},
		{"отмена и повтор", "", "n ctrl+z ctrl+shift+z", "---\ntime: date time\n---\n"},
		{"буква не из меню", "", "'я 'q", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			lv := menuBericht(t, c.was+text, 150, 24)
			lv.press("down right ctrl+s")
			lv.settle()
			for _, k := range strings.Fields(c.keys) {
				lv.press(k)
				lv.settle()
			}
			if got := lv.buf(); got != c.want+text {
				t.Errorf("%s:\n%s\nнужно\n%s", c.keys, got, c.want+text)
			}
			if lv.m.bset == nil || lv.m.focus != focusEditor || lv.m.pos != [2]int{2, 2} || lv.m.err != "" {
				t.Error("меню закрылось или курсор ушёл:", lv.m.bset, lv.m.focus, lv.m.pos, lv.m.err)
			}
			lv.press("esc 'Я")
			if got := lv.buf(); lv.m.bset != nil || !strings.HasSuffix(got, "\nдЯва") {
				t.Errorf("после esc: %q", got)
			}
		})
	}
}

// Вид: время, дата и время, дата; линия и отступ; в меню отмечено то, что в файле.
func TestBerichtMenuView(t *testing.T) {
	for _, c := range []struct{ head, first, sep string }{
		{"", " 10:42 ", "──────"},
		{"---\ntime: date time\n---\n", " 2026-12-26 10:42 ", "──────"},
		{"---\ntime: date\nseparator: gap\n---\n", " 2026-12-26 ", "      "},
		{"---\ntime: \"date\"\nseparator: чепуха\n---\n", " 2026-12-26 ", "──────"},
	} {
		lv := menuBericht(t, c.head+berichtText("10:42 один", "11:15 два"), 170, 20)
		l, rows := lv.m.layout(), lv.frameRows()
		left := ansi.Cut(rows[1], l.editX, l.textX)
		if strings.TrimSpace(left) != strings.TrimSpace(c.first) || !strings.HasPrefix(ansi.Cut(rows[1], l.textX, l.textX+9), "один") {
			t.Errorf("%q: %q", c.head, rows[1])
		}
		if got := ansi.Cut(rows[2], l.textX, l.textX+6); got != c.sep {
			t.Errorf("%q: разделитель %q", c.head, got)
		}
		lv.press("ctrl+s")
		all := strings.Join(lv.frameRows(), "\n")
		when, _ := lv.m.setOf("ж.brht", propTime)
		sep, _ := lv.m.setOf("ж.brht", propSep)
		if !strings.Contains(all, "─ bericht ─") || !strings.Contains(all, "● "+when+" ") || !strings.Contains(all, "● "+sep+" ") || strings.Count(all, "●") != 2 {
			t.Errorf("меню:\n%s", all)
		}
	}
}

// Где видна только дата, ввод начинается с числа.
func TestBerichtMenuDate(t *testing.T) {
	lv := menuBericht(t, "---\ntime: date\n---\n"+berichtText("10:42 один"), 170, 20)
	lv.press("left '24 enter")
	lv.settle()
	if got := lv.buf(); !strings.Contains(got, "###### 2026-12-24 10:42") {
		t.Error(got)
	}
}

// Мышь: щелчок по пункту выбирает, по названию раздела — ничего, мимо — закрывает.
func TestBerichtMenuMouse(t *testing.T) {
	text := berichtText("10:42 один", "11:15 два")
	lv := menuBericht(t, text, 150, 20)
	at := func(s string) (x, y int) {
		for y, r := range lv.frameRows() {
			if i := strings.Index(r, s); i >= 0 {
				return ansi.StringWidth(r[:i]), y
			}
		}
		t.Fatal("нет строки", s)
		return
	}
	lv.press("ctrl+s")
	lv.clickAt(at("separator"))
	lv.clickAt(at("○ date time"))
	lv.pump("выбрано", func(m model) bool { return m.ownSet("ж.brht", propTime) == stampDateTime })
	if lv.m.bset == nil {
		t.Fatal("меню закрылось")
	}
	l := lv.m.layout()
	lv.clickAt(l.editX+l.editW-2, l.h)
	if lv.m.bset != nil || lv.buf() != "---\ntime: date time\n---\n"+text {
		t.Errorf("щелчок мимо: меню %v, %q", lv.m.bset, lv.buf())
	}
}

// Где Ctrl+S меню не открывает и чем оно закрывается.
func TestBerichtMenuNowhere(t *testing.T) {
	text := berichtText("10:42 один", "11:15 два")
	lv := menuBericht(t, text, 150, 20)
	for _, k := range []string{"esc", "backspace", "ctrl+s", "ctrl+i", "alt+v", "alt+s", "alt+left"} {
		if !lv.m.write() {
			lv.write()
		}
		lv.m.focus, lv.m.menu, lv.m.prefs.open = focusEditor, false, false
		lv.press("ctrl+s")
		if lv.m.bset == nil {
			t.Fatalf("перед %s меню нет", k)
		}
		lv.press(k)
		if lv.m.bset != nil {
			t.Errorf("%s не закрыл меню", k)
		}
	}
	lv.m.focus, lv.m.menu, lv.m.prefs.open = focusEditor, false, false
	lv.press("ctrl+s ctrl+h 'n") // помощь закрывает его собой
	if lv.m.bset == nil || !lv.m.help || lv.buf() != text {
		t.Error("клавиша под помощью дошла до меню")
	}
	lv.press("esc esc ctrl+i ctrl+s")
	if lv.m.write() || lv.m.bset != nil {
		t.Error("меню открылось в read")
	}
	if got := lv.buf(); got != text {
		t.Errorf("текст изменился: %q", got)
	}

	note := newNoted(t, "один", 100, 20)
	note.write()
	note.press("ctrl+s 'я")
	if note.m.bset != nil || note.buf() != "яодин" {
		t.Error("меню журнала у заметки:", note.buf())
	}
}

// Из ячейки таблицы: набранное сохраняется, меню открывается.
func TestBerichtMenuTable(t *testing.T) {
	const table = "\n| а | б |\n|---|---|\n| 1 | 2 |\n"
	lv := menuBericht(t, berichtText("10:42 один")+table, 150, 24)
	lv.press("down down '7 ctrl+s d")
	lv.settle()
	want := "---\ntime: date\n---\n" + berichtText("10:42 один") + strings.Replace(table, "| 1 |", "| 7 |", 1)
	if got := lv.buf(); lv.m.bset == nil || got != strings.TrimSuffix(want, "\n") {
		t.Errorf("меню %v, %q", lv.m.bset, got)
	}
}

// Двойная вкладка: вид каждой половины — из её файла, меню меняет свою.
func TestBerichtMenuSplit(t *testing.T) {
	text := berichtText("10:42 один", "11:15 два")
	lv := newSplit(t, 170, 30)
	if err := os.WriteFile(filepath.Join(lv.m.base, "ж.brht"), []byte(head+text), 0o600); err != nil {
		t.Fatal(err)
	}
	lv.m.ed.lua(highlightLua, hlGroups(lv.m.st))
	lv.pick("а.md", enterKey)
	lv.m = lv.m.openPair("ж.brht")
	lv.pump("пара", pairIs("ж.brht", "ж.brht", "а.md"))
	lv.settle()
	l := lv.m.layout()
	rows := lv.frameRows()
	if got := ansi.Cut(rows[1], l.sep+1, l.sep+60); !strings.Contains(got, "2026-12-26 10:42") || !strings.Contains(got, "один") {
		t.Errorf("половина: %q", got)
	}
	if got := ansi.Cut(rows[2], l.sep+1, l.sep+60); strings.Contains(got, "─") {
		t.Errorf("отступ: %q", got)
	}
	if !lv.m.write() {
		lv.write()
	}
	lv.m.focus = focusEditor
	lv.press("ctrl+s t")
	lv.settle()
	if got := lv.buf(); got != "---\nseparator: gap\n---\n"+text {
		t.Errorf("половина после выбора: %q", got)
	}
}

// Любое окно и любой вид времени: кадр ровный, время видно, меню целиком.
func TestBerichtMenuSizes(t *testing.T) {
	lv := menuBericht(t, berichtText("10:42 один", "11:15 два"), 150, 20)
	lv.press("ctrl+s")
	menu := lv.m.bset
	for w := MinW; w < 200; w += 3 {
		for _, format := range []string{stampTime, stampDateTime, stampDate} {
			for _, open := range []*setMenu{nil, menu} {
				lv.m.width, lv.m.height, lv.m.bset = w, 14, open
				lv.m.berichts["ж.brht"].time = format
				l := lv.m.layout()
				if x, from := l.stampX(); l.textW < 1 || x+l.look.w >= l.textX || x < from || l.textX+l.textW > l.editX+l.editW {
					t.Fatalf("ширина %d, %s: %+v", w, format, l)
				}
				rows := strings.Split(lv.m.render(), "\n")
				for i, r := range rows[:l.h+2] {
					if lipgloss.Width(r) != w {
						t.Fatalf("ширина %d, %s: строка %d — %d", w, format, i, lipgloss.Width(r))
					}
				}
				if s := ansi.Strip(strings.Join(rows, "\n")); open != nil && (!strings.Contains(s, "separator") || !strings.Contains(s, "l ● line")) {
					t.Fatalf("ширина %d: меню не видно\n%s", w, s)
				}
			}
		}
	}
}

// Общая — у всех журналов, своя важнее; Shift снимает её; общая в файл не пишется.
func TestSetsBericht(t *testing.T) {
	text := berichtText("10:42 один", "11:15 два")
	lv := menuBericht(t, text, 150, 20)
	is := func(prop, here, all, file string) {
		t.Helper()
		lv.settle()
		if h, a := lv.m.setOf("ж.brht", prop); h != here || a != all || lv.buf() != file+text {
			t.Fatalf("%s: %q, у всех %q, в файле %q", prop, h, a, lv.buf())
		}
	}
	lv.press("ctrl+s shift+d")
	is(propTime, stampDate, stampDate, "")
	if h, _ := lv.m.setOf("другой.brht", propTime); h != stampDate {
		t.Fatal("у другого журнала", h)
	}
	if x := lv.m.lookOf("ж.brht"); x.w != 10 {
		t.Fatalf("на экране %+v", x)
	}
	lv.press("t")
	is(propTime, stampTime, stampDate, "---\ntime: time\n---\n")
	if s := strings.Join(lv.frameRows(), "\n"); !strings.Contains(s, "t ● time") || !strings.Contains(s, "d ○ date") {
		t.Fatal(s)
	}
	on, own := lv.m.setMark(setItem{"d", propTime, stampDate})
	if on || !own {
		t.Fatal("общая, от которой отошли, не отмечена")
	}
	lv.press("t") // ещё раз своё
	is(propTime, stampDate, stampDate, "")
	lv.press("n shift+n")
	is(propTime, stampDateTime, stampDateTime, "")
	lv.press("up shift+enter") // курсор был на n
	is(propTime, stampTime, stampTime, "")
	if len(lv.m.tree.sets) != 0 {
		t.Fatal("прежнее значение записано зря:", lv.m.tree.sets)
	}
}

// Доска: новые стрелки и карточки — как в настройках, готовые не меняются; настройки
// переживают запуск и переезд, в файл не пишутся.
func TestSetsBoard(t *testing.T) {
	h := hand(t, twoCards)
	h.m.saveTree()()
	h.key("ctrl+s")
	if h.m.bset == nil || !strings.Contains(ansi.Strip(h.m.render()), "─ board ─") {
		t.Fatal("меню не открылось")
	}
	h.key("e", "shift+b", "m", "esc")
	h.want("один|два")
	h.drag(30, 1, 50, 1, 0)
	h.double(20, 10)
	h.typ("три")
	h.key("esc")
	d := h.file()
	if a := d.Arrows[0]; a.Shape != board.Elbow || a.Ends != board.Both {
		t.Fatalf("%+v", a)
	}
	if d.Cards[2].Align != board.TextCenter || d.Card("1").Align != "" {
		t.Fatalf("%+v", d.Cards)
	}
	h.m.tree = loadTree(h.m.base)
	h.m.tree.followOwn([][2]string{{"Рыба.board", "Папка/Рыба.board"}})
	for p, want := range map[string][3]string{"Папка/Рыба.board": {"elbow", "both", "center"}, "Другая.board": {"curve", "both", "left"}} {
		for i, prop := range []string{setShape, setEnds, setText} {
			if got, _ := h.m.setOf(p, prop); got != want[i] {
				t.Errorf("%s, %s: %s", p, prop, got)
			}
		}
	}
	h.m.set.Write = false
	if h.key("ctrl+s"); h.m.bset != nil {
		t.Fatal("меню в read")
	}
}

// Экран settings: есть у журнала и доски в обеих частях, у заметки его нет; клавиши и
// щелчок — как в меню.
func TestSetsScreen(t *testing.T) {
	if m := paneled(190, 40); len(m.panelNames(false)) != 2 || len(m.panelNames(true)) != 2 {
		t.Fatal("настройки у заметки")
	}
	h := hand(t, twoCards)
	h.m.width, h.m.set.HideBoard, h.m.focus = 200, false, focusSide
	h.m.set.Upper, h.m.set.Lower = screenProps, screenSets
	h.m.panel.low = true
	h.send(nil)
	h.key("up", "up") // выше первой строки — только название раздела
	if on, _ := h.m.setMark(setsOf("Рыба.board")[0]); !on || h.m.panel.sets.at != 1 {
		t.Fatalf("курсор %+v", h.m.panel.sets)
	}
	h.key("down", "enter", "shift+b")
	if s, all := h.m.setOf("Рыба.board", setShape); s != "straight" || all != "curve" {
		t.Fatal(s, all)
	}
	if s, all := h.m.setOf("Рыба.board", setEnds); s != "both" || all != "both" {
		t.Fatal(s, all)
	}
	l := h.m.layout()
	for y, r := range strings.Split(ansi.Strip(h.m.render()), "\n") {
		if side := ansi.Cut(r, l.sideX, l.sideX+l.sideW); strings.Contains(side, "m ○ center") {
			h.send(tea.MouseClickMsg{X: l.sideX + 6, Y: y, Button: tea.MouseLeft})
			break
		}
	}
	if s, _ := h.m.setOf("Рыба.board", setText); s != "center" {
		t.Fatal("щелчок:", s)
	}
	h.m.set.Upper = screenSets
	if !h.m.panelMerged() {
		t.Fatal("не объединились")
	}
	h.m.set.Write = false
	h.key("shift+c")
	if s, _ := h.m.setOf("Рыба.board", setShape); s != "straight" || len(h.m.setsHints()) != 1 {
		t.Fatal("сменилось в read:", s)
	}
	h.m.height = 9 // низко: листается
	h.key("end")
	if s := h.m.panel.sets; s.top == 0 {
		t.Fatalf("%+v", s)
	}
	h.key("home")
	if s := h.m.panel.sets; s.top != 0 {
		t.Fatalf("%+v", s)
	}
}

// Журнал: из панели пишется в файл, отмена — общая с текстом.
func TestSetsScreenBericht(t *testing.T) {
	text := berichtText("10:42 один")
	lv := menuBericht(t, text, 190, 40)
	lv.m.set.HideBericht, lv.m.set.Lower = false, screenSets
	lv.m.focus, lv.m.panel.low = focusSide, true
	lv.press("g")
	lv.settle()
	if got := lv.buf(); got != "---\nseparator: gap\n---\n"+text || lv.m.focus != focusSide {
		t.Fatalf("%q", got)
	}
	lv.press("ctrl+z")
	lv.settle()
	if s, _ := lv.m.setOf("ж.brht", propSep); lv.buf() != text || s != sepLine {
		t.Fatalf("%q, %s", lv.buf(), s)
	}
}

// Своя настройка доски переживает корзину, архив, отмену и перезапуск, а новой доске на
// том же месте не достаётся.
func TestSetsFollow(t *testing.T) {
	const p = "Рыба.board"
	for name, away := range map[string]opFunc{
		"корзина": func(b string) (treeOpMsg, []step, [][2]string, []string) {
			steps, gone, err := trashWithLayers(b, p)
			return treeOpMsg{err: err}, steps, nil, gone
		},
		"архив": func(b string) (treeOpMsg, []step, [][2]string, []string) {
			steps, err := archiveItem(b, p)
			return treeOpMsg{err: err}, steps, nil, []string{p}
		},
	} {
		h := hand(t, twoCards)
		h.key("ctrl+s", "m", "esc")
		h.m.setOwn(p, "тема", true)
		own := func() bool {
			to, _ := h.m.setOf(p, setText)
			return to == string(board.TextCenter)
		}
		again := func() {
			if msg := h.m.saveTree()(); msg != nil {
				h.send(msg)
			}
			ts := loadTree(h.m.base)
			h.m.tree.sets, h.m.tree.ownSets, h.m.tree.own = ts.sets, ts.ownSets, ts.own
		}
		do := func(op opFunc) {
			msg := doOp(h.m.base, nil, op)
			if msg.err != nil {
				t.Fatal(name, msg.err)
			}
			h.send(msg)
			again()
		}
		undo := func(b string) (treeOpMsg, []step, [][2]string, []string) {
			done, err := journalUndo(b)
			r, moves, gone := undone(done)
			r.err = err
			return r, nil, moves, gone
		}
		redo := func(b string) (treeOpMsg, []step, [][2]string, []string) {
			done, err := journalRedo(b)
			r, moves, gone := redone(done)
			r.err = err
			return r, nil, moves, gone
		}
		for i, step := range []opFunc{away, undo, redo, undo} {
			do(step)
			if back := i%2 == 1; own() != back || h.m.tree.own[p]["тема"] != back {
				t.Fatalf("%s, шаг %d: %v %v", name, i, h.m.tree.ownSets, h.m.tree.own)
			}
		}
	}
}
