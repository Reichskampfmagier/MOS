package main

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// paneled — заметка в окне w×h, экраны панели не выбирали.
func paneled(w, h int) model {
	m := sized(settings{Write: true}, w, h)
	m.scr, m.file, m.tabs, m.nums, m.focus = newScreen(), "Щука.md", []string{"Щука.md"}, []int{1}, focusEditor
	return m
}

func pressed(t *testing.T, m model, keys string) model {
	t.Helper()
	for _, k := range strings.Fields(keys) {
		m = press(t, m, keyed(k))
	}
	return m
}

// panelLook — панель на экране: верхняя линия, строки, нижняя.
func panelLook(m model) []string {
	l := m.layout()
	var out []string
	for _, r := range strings.Split(ansi.Strip(m.render()), "\n")[:l.h+2] {
		out = append(out, ansi.Cut(r, l.sideX-1, l.sideX+l.sideW+1))
	}
	return out
}

// Две части: у каждой свои экраны; текст — посередине того, что осталось.
func TestPanelHalves(t *testing.T) {
	m := paneled(190, 30)
	l := m.layout()
	if !l.open || l.over || l.textX-l.editX != (l.editW-l.textW)/2 || l.sideX != l.editX+l.editW+1 {
		t.Fatalf("место: %+v", l)
	}
	p := m.panelPlace(l.h)
	if p.one || p.h[0] != 17 || p.h[1] != 9 { // квадрату нужно 24 строки, но низу — треть
		t.Fatalf("части: %+v", p)
	}
	look := panelLook(m)
	for y, want := range map[int]string{0: "┬─ graph  properties ──", p.line + 1: "├─ outline  properties ─", l.h + 1: "┴────"} {
		if !strings.HasPrefix(look[y], want) {
			t.Errorf("строка %d: %q", y, look[y])
		}
	}
	if !strings.HasSuffix(look[p.line+1], "─┤") {
		t.Errorf("линия: %q", look[p.line+1])
	}
}

// Клавиши: Alt+→ — туда, где были; Tab — другая часть; Ctrl+Alt+←→ — экран. Свойства
// и там и там — одна панель; дальше меняется экран части, где были до объединения.
func TestPanelKeys(t *testing.T) {
	m := pressed(t, paneled(190, 30), "alt+right")
	if m.focus != focusSide || m.panel.low {
		t.Fatal("не в верхней части")
	}
	m = pressed(t, m, "tab alt+left alt+right")
	if !m.panel.low {
		t.Fatal("вернулись не туда")
	}
	m = pressed(t, m, "tab ctrl+alt+right tab ctrl+alt+right")
	l := m.layout()
	if p := m.panelPlace(l.h); !p.one || p.h[0] != l.h || !m.panelMerged() {
		t.Fatalf("не объединились: %+v", p)
	}
	look := panelLook(m)
	if !strings.HasPrefix(look[0], "┬─ graph  properties ─") || !strings.HasPrefix(look[l.h+1], "┴─ outline  properties ─") {
		t.Fatalf("названия:\n%s", strings.Join(look, "\n"))
	}
	m = pressed(t, m, "tab ctrl+alt+left")
	if m.panelMerged() || m.panelScreen(true) != screenOutline || m.panelScreen(false) != screenProps || !m.panel.low {
		t.Fatal("разделились не там")
	}
	if m = pressed(t, m, "esc"); m.focus != focusEditor {
		t.Fatal("esc")
	}
}

// Мышь: щелчок по названию — его экран, линию тянут; часть под мышью — с курсором.
func TestPanelMouse(t *testing.T) {
	m := paneled(190, 40)
	l := m.layout()
	at := func(y int) tea.Mouse { return tea.Mouse{X: l.sideX + 3, Y: y, Button: tea.MouseLeft} }
	send := func(msg tea.Msg) { mm, _ := m.Update(msg); m = mm.(model) }
	line := m.panelPlace(l.h).line
	send(tea.MouseMotionMsg{X: l.sideX + 3, Y: line + 4})
	if m.focus != focusSide || !m.panel.low {
		t.Fatal("мышь над низом")
	}
	x := l.sideX + ansi.StringWidth(strings.SplitN(ansi.Strip(m.panelTitle(m.st, true, l.sideW)), "properties", 2)[0])
	send(tea.MouseClickMsg{X: x, Y: line + 1, Button: tea.MouseLeft})
	send(tea.MouseReleaseMsg{X: x, Y: line + 1})
	if m.panelScreen(true) != screenProps || m.panel.drag {
		t.Fatal("щелчок по properties")
	}
	drag := at(line + 1)
	drag.X = l.sideX + l.sideW - 2
	send(tea.MouseClickMsg(drag))
	drag.Y = 10
	send(tea.MouseMotionMsg(drag))
	send(tea.MouseReleaseMsg(drag))
	if got := m.panelPlace(l.h).line; got != 9 || m.panel.drag {
		t.Fatalf("линия: %d", got)
	}
	drag.Y = 10
	send(tea.MouseClickMsg(drag))
	drag.Y = 0
	send(tea.MouseMotionMsg(drag))
	if got := m.panelPlace(l.h); got.h[0] != HalfMin {
		t.Fatalf("край: %+v", got)
	}
}

// Низкое окно — одна часть, Tab меняет; узкое — панель поверх, только по Alt+→.
func TestPanelSmall(t *testing.T) {
	m := pressed(t, paneled(190, 12), "alt+right")
	l := m.layout()
	if p := m.panelPlace(l.h); !p.one || p.h != [2]int{l.h, 0} {
		t.Fatalf("низкое: %+v", p)
	}
	if m = pressed(t, m, "tab"); m.panelPlace(l.h).h != [2]int{0, l.h} {
		t.Fatal("tab не сменил часть")
	}
	n := paneled(110, 30)
	was := n.layout()
	if !was.side || was.open {
		t.Fatalf("узкое: %+v", was)
	}
	n = pressed(t, n, "alt+right")
	if l := n.layout(); !l.open || !l.over || l.textW != was.textW || l.textX != was.textX {
		t.Fatalf("поверх: %+v", l)
	}
	for w := MinW; w < 200; w += 7 {
		for h := MinH; h < 40; h += 5 {
			m := pressed(t, paneled(w, h), "alt+right")
			for i, r := range strings.Split(ansi.Strip(m.render()), "\n") {
				if ansi.StringWidth(r) > w || i <= h-2 && ansi.StringWidth(r) != w {
					t.Fatalf("%d×%d, строка %d: %q", w, h, i, r)
				}
			}
		}
	}
}

// Alt+V, → прячет панель заметки, а не таблицы.
func TestPanelHide(t *testing.T) {
	m := pressed(t, paneled(190, 30), "alt+v right esc")
	if m.layout().side || !m.set.HidePanel || m.set.HideSide {
		t.Fatalf("%+v", m.set)
	}
	if m = pressed(t, m, "alt+right"); m.focus != focusEditor {
		t.Fatal("фокус в спрятанной")
	}
	m.file = "Журнал.brht"
	m.tabs = []string{m.file}
	if !m.layout().side {
		t.Fatal("у журнала спрятана вместе с заметкой")
	}
	if m = pressed(t, m, "alt+v right esc"); m.layout().side || !m.set.HideBericht {
		t.Fatalf("%+v", m.set)
	}
}

// Прежняя общая видимость достаётся каждому типу, один раз.
func TestPanelHideOld(t *testing.T) {
	s := settings{HidePanel: true}.byType()
	if !s.HideBericht || !s.HideBoard || !s.HideSuper || s.HideSide || s.HideGraph {
		t.Fatalf("%+v", s)
	}
	s.HideBoard = false
	if s = s.byType(); s.HideBoard {
		t.Fatal("досталась снова")
	}
}

// В архиве графа нет.
func TestPanelArchive(t *testing.T) {
	m := paneled(190, 30)
	m.file = ArchiveDir + "/Щука.md"
	m.tabs = []string{m.file}
	if n := m.panelNames(false); len(n) != 1 || n[0] != screenProps {
		t.Fatal(n)
	}
}

// Верх — квадрат: ширина панели в точках — его высота. Панель шире — он выше, пока
// линию не двигали.
func TestPanelSquare(t *testing.T) {
	m := paneled(190, 60)
	for _, c := range []struct{ side, cw, ch, h int }{{0, 0, 0, 24}, {0, 10, 20, 24}, {0, 9, 21, 20}, {60, 10, 20, 30}, {200, 10, 20, 37}} {
		m.set.SideW, m.cw, m.ch = c.side, c.cw, c.ch
		if p := m.panelPlace(m.layout().h); p.h[0] != c.h {
			t.Errorf("%+v: %+v", c, p)
		}
	}
	m.set.SideW, m.set.PanelLine = 60, 500
	if p := m.panelPlace(m.layout().h); p.h[0] != 28 {
		t.Errorf("свою линию не помнит: %+v", p)
	}
}

// Рядом встал второй файл — панели нет; остался один — она снова на месте, а
// спрятанная так и спрятана.
func TestPanelSplit(t *testing.T) {
	lv := newSplit(t, 190, 30)
	has := func(what string, on bool) {
		t.Helper()
		lv.settle()
		if l := lv.m.layout(); l.open != on || strings.Contains(ansi.Strip(lv.m.render()), "graph  properties") != on {
			t.Fatalf("%s: %+v\n%s", what, l, ansi.Strip(lv.m.render()))
		}
	}
	has("одна", true)
	for _, hide := range []bool{false, true} {
		if lv.m.set.HidePanel = hide; !hide {
			lv.typ(keyed("alt+right")) // курсор был в панели
		}
		lv.pick("а.md", ctrlEnter)
		lv.pump("пара", pairIs("а.md", "а.md", "n.md"))
		has("пара", false)
		lv.typ(keyed("ctrl+w"))
		lv.pump("снова одна", pairIs("n.md", "", "n.md"))
		has("снова одна", !hide)
	}
	lv.pick("а.md", ctrlEnter)
	lv.pump("пара", pairIs("а.md", "а.md", "n.md"))
	if lv.typ(keyed("alt+v"), keyed("right"), keyed("esc")); lv.m.set.HidePanel || lv.m.set.HideSide {
		t.Fatal("alt+v в паре — о панели заметки")
	}
}
