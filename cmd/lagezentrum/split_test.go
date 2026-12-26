package main

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

var (
	ctrlEnter = tea.KeyPressMsg{Code: tea.KeyEnter, Mod: tea.ModCtrl}
	altEnter  = tea.KeyPressMsg{Code: tea.KeyEnter, Mod: tea.ModAlt}
)

// newSplit — окно с Neovim, n.md открыт, рядом в базе — а, б, в.
func newSplit(t *testing.T, w, h int) *live {
	lv := newLive(t, "первая\n", w, h)
	for _, f := range []string{"а", "б", "в"} {
		os.WriteFile(filepath.Join(lv.m.base, f+".md"), []byte(f+"-текст\nвторая\nтретья\n"), 0o600)
	}
	lv.m.open = true
	lv.m.tree = loadTree(lv.m.base)
	lv.update(readTree(lv.m.base, "")())
	lv.pump("первая вкладка", tabsAre("n.md", "n.md"))
	return lv
}

// pairIs — вкладки такие, у текущей второй файл — second, курсор — в cur, и
// Neovim показывает именно это.
func pairIs(cur, second string, tabs ...string) func(model) bool {
	return func(m model) bool {
		return tabsAre(cur, tabs...)(m) && m.pair().file == second && m.split == (second != "") &&
			(second == "" || m.active(m.curTab()) == cur)
	}
}

// inNvim — какие файлы в окнах Neovim слева направо и где курсор.
func (lv *live) inNvim() string {
	lv.settle()
	s, _ := lv.luaResult(`local out = {}
for _, w in ipairs(vim.api.nvim_tabpage_list_wins(0)) do
	local n = vim.fn.fnamemodify(vim.api.nvim_buf_get_name(vim.api.nvim_win_get_buf(w)), ':t')
	table.insert(out, (w == vim.api.nvim_get_current_win() and '*' or '') .. n)
end
return table.concat(out, ' ')`).(string)
	return s
}

func (lv *live) wants(what, nvim string) {
	lv.t.Helper()
	if got := lv.inNvim(); got != nvim {
		lv.t.Fatalf("%s: в Neovim %q, нужно %q\nвкладки %q %v, файл %q, ошибка %q", what, got, nvim, lv.m.tabs, lv.m.pairs, lv.m.file, lv.m.err)
	}
}

// pick — строка дерева p и клавиша k на ней.
func (lv *live) pick(p string, k tea.KeyPressMsg) {
	lv.m.focus, lv.m.tree.cur = focusTree, p
	lv.typ(k)
}

func (lv *live) dbl(p string, mod tea.KeyMod) {
	lv.t.Helper()
	y := slices.IndexFunc(lv.m.tree.rows, func(r treeRow) bool { return r.path == p }) - lv.m.tree.top + 1
	ms := tea.MouseClickMsg{X: 4, Y: y, Button: tea.MouseLeft, Mod: mod}
	for range 2 {
		lv.update(ms)
		lv.update(tea.MouseReleaseMsg(ms))
	}
}

// Alt — в новой вкладке с первым свободным номером; уже открытый — переход;
// девять заняты — ошибка словом.
func TestOpenNewTab(t *testing.T) {
	lv := newSplit(t, 120, 14)
	lv.dbl("б.md", tea.ModAlt)
	lv.pump("б в новой", tabsAre("б.md", "n.md", "б.md"))
	lv.typ(ctrlDigit('4'))
	lv.pick("в.md", altEnter) // текущая пустая — в ней
	lv.pump("в", tabsAre("в.md", "n.md", "б.md", "в.md"))
	lv.pick("а.md", altEnter)
	lv.pump("а третьей", tabsAre("а.md", "n.md", "б.md", "а.md", "в.md"))
	if !slices.Equal(lv.m.nums, []int{1, 2, 3, 4}) {
		t.Fatalf("номера %v", lv.m.nums)
	}
	lv.pick("n.md", altEnter)
	lv.pump("переход", tabsAre("n.md", "n.md", "б.md", "а.md", "в.md"))
	for n := 5; n <= 9; n++ {
		lv.m, _ = lv.m.tabInsert(n, strings.Repeat("x", n)+".md")
	}
	os.WriteFile(filepath.Join(lv.m.base, "г.md"), nil, 0o600)
	if m := lv.m.openNew("г.md"); m.err == "" || len(m.tabs) != 9 {
		t.Fatalf("десятая вкладка: %q %q", m.tabs, m.err)
	}
}

// Ctrl — рядом с открытым; замена второго; переезд из другой вкладки; Ctrl+W —
// сначала второй, хоть курсор и в первом.
func TestSplit(t *testing.T) {
	lv := newSplit(t, 140, 14)
	lv.dbl("а.md", tea.ModCtrl)
	lv.pump("пара", pairIs("а.md", "а.md", "n.md"))
	lv.wants("пара", "n.md *а.md")
	if got := tabsText(lv.m); !strings.Contains(got, "¹n & а ") {
		t.Fatalf("подпись: %q", got)
	}
	scr := ansi.Strip(lv.m.render())
	if row := strings.Split(scr, "\n")[1]; !strings.Contains(row, "первая") || !strings.Contains(row, "а-текст") {
		t.Fatalf("оба текста рядом:\n%s", scr)
	}
	if n := lv.m.focus; n != focusEditor {
		t.Fatalf("фокус %v", n)
	}
	lv.pick("а.md", ctrlEnter) // уже виден — ничего
	lv.pick("n.md", ctrlEnter)
	lv.wants("уже видны", "n.md *а.md")

	lv.pick("б.md", ctrlEnter)
	lv.pump("второй заменён", pairIs("б.md", "б.md", "n.md"))
	lv.wants("замена", "n.md *б.md")

	// Вторая вкладка с а и в; в из неё — сюда: там остаётся а.
	lv.pick("а.md", altEnter)
	lv.pick("в.md", ctrlEnter)
	lv.pump("вторая пара", pairIs("в.md", "в.md", "n.md", "а.md"))
	lv.wants("вторая пара", "а.md *в.md")
	lv.typ(ctrlDigit('1'))
	lv.pump("первая пара", pairIs("б.md", "б.md", "n.md", "а.md"))
	lv.wants("первая пара", "n.md *б.md")
	lv.pick("в.md", ctrlEnter)
	lv.pump("переезд", pairIs("в.md", "в.md", "n.md", "а.md"))
	if lv.m.pairs["а.md"].file != "" {
		t.Fatalf("пары %v", lv.m.pairs)
	}
	lv.pick("а.md", ctrlEnter) // единственный во вкладке — вкладка пропала
	lv.pump("переезд целиком", pairIs("а.md", "а.md", "n.md"))
	lv.wants("переезд целиком", "n.md *а.md")

	lv.typ(altLeft)
	lv.pump("в первом", pairIs("n.md", "а.md", "n.md"))
	lv.wants("в первом", "*n.md а.md")
	lv.typ(ctrlW)
	lv.pump("второй закрыт", pairIs("n.md", "", "n.md"))
	lv.wants("второй закрыт", "*n.md")
	lv.typ(ctrlW)
	lv.pump("вкладок нет", tabsAre(""))
}

// Фокус: Alt+←/→ — дерево, первый, второй; мышь — над чьей половиной; клик
// по имени; набранное — в свой файл, отмена — тоже в своём.
func TestSplitFocus(t *testing.T) {
	lv := newSplit(t, 140, 14)
	lv.typ(ctrlI)
	lv.pick("а.md", ctrlEnter)
	lv.pump("пара", pairIs("а.md", "а.md", "n.md"))
	lv.pump("write", func(m model) bool { return m.scr.mode == "insert" })
	lv.settle()
	lv.typ(txt("XX")...)
	lv.typ(altLeft)
	lv.typ(txt("YY")...)
	lv.pump("набрано", func(m model) bool { return screenHas("XXа-текст")(m) && screenHas("YYпервая")(m) })
	lv.wants("первый", "*n.md а.md")
	lv.typ(tea.KeyPressMsg{Code: 'z', Mod: tea.ModCtrl})
	lv.pump("отмена в первом", func(m model) bool { return screenHas("XXа-текст")(m) && !screenHas("YYпервая")(m) })
	lv.typ(altRight)
	lv.typ(tea.KeyPressMsg{Code: 'z', Mod: tea.ModCtrl})
	lv.pump("отмена во втором", func(m model) bool { return !screenHas("XXа")(m) })

	lv.typ(altRight) // дальше некуда
	lv.wants("край", "n.md *а.md")
	lv.typ(altLeft, altLeft)
	if lv.m.focus != focusTree {
		t.Fatal("из первого — в дерево")
	}
	lv.typ(altRight)
	lv.wants("из дерева", "*n.md а.md")

	l := lv.m.layout()
	lv.update(tea.MouseMotionMsg{X: l.panes[1].x + 3, Y: 2})
	lv.pump("мышь — во второй", pairIs("а.md", "а.md", "n.md"))
	lv.typ(altLeft) // мышь стоит — фокус не сбивает
	lv.update(tea.MouseMotionMsg{X: l.panes[1].x + 4, Y: 2})
	lv.wants("мышь на месте", "*n.md а.md")
	lv.update(tea.MouseClickMsg{X: l.panes[1].x + 2, Y: 2, Button: tea.MouseLeft})
	lv.update(tea.MouseReleaseMsg{X: l.panes[1].x + 2, Y: 2, Button: tea.MouseLeft})
	lv.pump("клик", func(m model) bool { return pairIs("а.md", "а.md", "n.md")(m) && m.pos == [2]int{2, 3} })
	lv.pump("курсор на экране", func(m model) bool { c := m.cursor(); return c != nil && c.X == l.panes[1].x+2 && c.Y == 2 })
	_, spans := lv.m.tabsLine(lv.m.st, l.editW)
	lv.update(tea.MouseClickMsg{X: l.editX + spans[0].x0 + 2, Y: 0, Button: tea.MouseLeft})
	lv.pump("имя первого", pairIs("n.md", "а.md", "n.md"))
	lv.wants("имя первого", "*n.md а.md")
	lv.update(tea.MouseClickMsg{X: l.editX + spans[0].x1 - 2, Y: 0, Button: tea.MouseLeft})
	lv.pump("имя второго", pairIs("а.md", "а.md", "n.md"))
	lv.wants("имя второго", "n.md *а.md")
	if lv.m.scr.mode != "insert" {
		t.Fatalf("режим %q", lv.m.scr.mode)
	}

	// Выделение мышью: увели мышь в другую половину — цело.
	lv.update(tea.MouseClickMsg{X: l.panes[1].x, Y: 1, Button: tea.MouseLeft})
	lv.settle()
	lv.update(tea.MouseMotionMsg{X: l.panes[0].x, Y: 1, Button: tea.MouseLeft}) // за край своей половины
	lv.update(tea.MouseMotionMsg{X: l.panes[1].x + 4, Y: 1, Button: tea.MouseLeft})
	lv.update(tea.MouseReleaseMsg{X: l.panes[1].x + 4, Y: 1, Button: tea.MouseLeft})
	lv.pump("выделено", func(m model) bool { return m.scr.word() == "select" })
	lv.update(tea.MouseMotionMsg{X: l.panes[0].x + 3, Y: 2})
	lv.wants("выделение цело", "n.md *а.md")
	if lv.m.scr.word() != "select" {
		t.Fatal("выделение снято")
	}
}

// Команды: :e и обычный выбор меняют файл там, где курсор; :e файла из другой
// половины — переход; :q закрывает тот, где курсор; :vsplit не проходит.
func TestSplitCommands(t *testing.T) {
	lv := newSplit(t, 140, 14)
	lv.pick("а.md", ctrlEnter)
	lv.pump("пара", pairIs("а.md", "а.md", "n.md"))
	cmd := func(s string) {
		lv.typ(txt(":" + s)...)
		lv.pump(s, func(m model) bool { _, ok := m.scr.cmdActive(); return ok })
		lv.typ(enterKey)
	}
	cmd("e б.md")
	lv.pump(":e", pairIs("б.md", "б.md", "n.md"))
	lv.wants(":e", "n.md *б.md")
	lv.typ(altLeft)
	lv.pick("в.md", enterKey)
	lv.pump("выбор", pairIs("в.md", "б.md", "в.md"))
	lv.wants("выбор", "*в.md б.md")
	cmd("e б.md")
	lv.pump(":e соседа", pairIs("б.md", "б.md", "в.md"))
	lv.wants(":e соседа", "в.md *б.md")
	cmd("vsplit")
	lv.wants(":vsplit", "в.md *б.md")
	cmd("only")
	lv.wants(":only", "в.md *б.md")
	lv.typ(altLeft)
	cmd("q")
	lv.pump(":q", pairIs("б.md", "", "б.md"))
	lv.wants(":q", "*б.md")

	// :qa закрывает всё, и соседние вкладки.
	lv.pick("а.md", ctrlEnter)
	lv.pump("пара снова", pairIs("а.md", "а.md", "б.md"))
	lv.pick("n.md", altEnter)
	lv.typ(ctrlDigit('1'))
	lv.pump("и вторая вкладка", pairIs("а.md", "а.md", "б.md", "n.md"))
	cmd("qa")
	lv.pump(":qa", func(m model) bool { return len(m.tabs) == 0 && !m.split })
	lv.settle()
	if len(lv.m.tabs) != 0 || len(lv.m.pairs) != 0 {
		t.Fatalf("после :qa %q %v", lv.m.tabs, lv.m.pairs)
	}
}

// Файлы пары переименовали и удалили в дереве; Neovim упал; база закрыта и
// открыта снова — двойная вкладка на месте.
func TestSplitFollow(t *testing.T) {
	lv := newSplit(t, 140, 14)
	lv.pick("а.md", ctrlEnter)
	lv.pump("пара", pairIs("а.md", "а.md", "n.md"))
	b := lv.m.base
	op := func(moves [][2]string, gone ...string) {
		lv.run(lv.m.runOp(func(string) (treeOpMsg, []step, [][2]string, []string) {
			for _, mv := range moves {
				os.Rename(filepath.Join(b, mv[0]), filepath.Join(b, mv[1]))
			}
			for _, g := range gone {
				os.Remove(filepath.Join(b, g))
			}
			return treeOpMsg{}, nil, moves, gone
		}))
	}
	op([][2]string{{"а.md", "я.md"}, {"n.md", "ю.md"}})
	lv.pump("переименованы", pairIs("я.md", "я.md", "ю.md"))
	lv.wants("переименованы", "ю.md *я.md")

	old := lv.m.ed
	old.lua("vim.cmd('qall!')")
	lv.pump("перезапуск", func(m model) bool { return m.ed != old && pairIs("я.md", "я.md", "ю.md")(m) })
	lv.wants("перезапуск", "ю.md *я.md")

	if msg, _ := lv.m.saveTree()().(treeSavedMsg); msg.err != nil {
		t.Fatal(msg.err)
	}
	tabs, _, pairs, _ := loadTabs(b)
	if !slices.Equal(tabs, []string{"ю.md"}) || pairs["ю.md"] != (half{"я.md", true}) {
		t.Fatalf("сохранено %q %v", tabs, pairs)
	}

	op(nil, "ю.md") // первый, курсор во втором
	lv.pump("первый удалён", pairIs("я.md", "", "я.md"))
	lv.wants("первый удалён", "*я.md")
	if tabs, _, pairs, _ := loadTabs(b); !slices.Equal(tabs, []string{"я.md"}) || len(pairs) != 0 {
		t.Fatalf("без первого файла: %q %v", tabs, pairs)
	}
	lv.pick("б.md", ctrlEnter)
	lv.pump("новая пара", pairIs("б.md", "б.md", "я.md"))
	op(nil, "б.md")
	lv.pump("второй удалён", pairIs("я.md", "", "я.md"))
	lv.wants("второй удалён", "*я.md")
	lv.pick("в.md", ctrlEnter)
	lv.pump("ещё пара", pairIs("в.md", "в.md", "я.md"))
	op(nil, "я.md", "в.md")
	lv.pump("оба удалены", func(m model) bool { return len(m.tabs) == 0 && !m.split })
}

// Любая ширина: обе колонки равны, видны целиком, зазоры — слева, справа и
// между ними.
func TestSplitWidths(t *testing.T) {
	for w := MinW; w <= 300; w++ {
		for _, tree := range []bool{true, false} {
			l := newLayout(w, 30, tree, 30)
			if l.small {
				continue
			}
			l = l.halves(0, [2]stampLook{})
			a, b := l.panes[0], l.panes[1]
			gaps := []int{a.x - l.editX, l.sep - a.x - a.w, b.x - l.sep - 1, l.editX + l.editW - b.x - b.w}
			if a.w != b.w || a.w > TextWMax || a.w < 1 || slices.Min(gaps) < PaneGap || slices.Max(gaps)-slices.Min(gaps) > 2 {
				t.Fatalf("окно %d: колонки %d %d, зазоры %v", w, a.w, b.w, gaps)
			}
			if l.gridW != a.w+1+b.w || b.grid != a.w+1 {
				t.Fatalf("окно %d: сетка %d, вторая с %d", w, l.gridW, b.grid)
			}
		}
	}
	lv := newSplit(t, 140, 14)
	lv.pick("а.md", ctrlEnter)
	lv.pump("пара", pairIs("а.md", "а.md", "n.md"))
	for _, w := range []int{70, 260, 100, 141} {
		lv.update(tea.WindowSizeMsg{Width: w, Height: 14})
		lv.pump("размер", func(m model) bool { return m.scr.w == m.layout().gridW })
		lv.settle()
		l := lv.m.layout()
		got, _ := lv.luaResult(`local o = '' for _, w in ipairs(vim.api.nvim_tabpage_list_wins(0)) do o = o .. vim.api.nvim_win_get_width(w) .. ' ' end return o`).(string)
		if f := strings.Fields(got); len(f) != 2 || f[0] != f[1] || f[0] != strconv.Itoa(l.panes[0].w) {
			t.Fatalf("окно %d: в Neovim %q, на экране %v", w, got, l.panes)
		}
		for i, row := range strings.Split(lv.m.render(), "\n") {
			want := "│"
			switch {
			case i == 0:
				want = "┬"
			case i == l.h+1:
				want = "┴"
			case i > l.h+1:
				want = ""
			}
			if c := ansi.Strip(ansi.Cut(row, l.sep, l.sep+1)); want != "" && c != want && (w > 100 || want == "│") {
				t.Fatalf("окно %d, строка %d: на месте линии %q", w, i, c)
			}
			if n := lipgloss.Width(row); n > w {
				t.Fatalf("окно %d, строка %d: ширина %d", w, i, n)
			}
		}
	}
}

// Скрытые знаки открыты только там, где курсор.
func TestSplitMarks(t *testing.T) {
	lv := newSplit(t, 140, 14)
	for _, f := range []string{"n.md", "а.md"} {
		os.WriteFile(filepath.Join(lv.m.base, f), []byte("**"+f[:len(f)-3]+"жирно** x\n"), 0o600)
	}
	lv.typ(ctrlI)
	lv.pick("а.md", ctrlEnter)
	lv.pump("второй открыт", func(m model) bool {
		return screenHas("**ажирно**")(m) && !screenHas("**nжирно")(m) && screenHas("nжирно")(m)
	})
	lv.typ(altLeft)
	lv.pump("первый открыт", func(m model) bool {
		return screenHas("**nжирно**")(m) && !screenHas("**ажирно")(m) && screenHas("ажирно")(m)
	})
}
