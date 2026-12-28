package main

import (
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// winLooks — окно свойств на экране: верхняя линия и строки, вместе с линиями по бокам.
func winLooks(m model) []string {
	l, p := m.layout(), m.winPlace()
	from := l.editX + p.x - btoi(p.edge)
	var out []string
	for _, r := range strings.Split(ansi.Strip(m.render()), "\n")[p.y : p.y+p.h+2] {
		out = append(out, ansi.Cut(r, from, l.editX+p.x+p.w+1))
	}
	return out
}

// newWin — заметка со свойствами, панель спрятана, окно открыто.
func newWin(t *testing.T) *live {
	t.Helper()
	lv := newProps(t, propText)
	lv.press("esc")
	lv.m.set.HidePanel = true
	lv.settle()
	lv.press("down right right ctrl+o")
	if !lv.m.panel.win {
		t.Fatal("не открылось")
	}
	return lv
}

// Высота — по числу строк, у правого края; стыки с рамкой; Esc и Ctrl+O возвращают в текст.
func TestPropWin(t *testing.T) {
	lv := newWin(t)
	look := winLooks(lv.m)
	if len(look) != 6+1+7+1+2 || !strings.HasPrefix(look[0], "┌─ properties ─") || !strings.HasSuffix(look[0], "─┤") {
		t.Fatalf("%q", look)
	}
	for _, r := range look[1 : len(look)-1] {
		if !strings.HasPrefix(r, "│") || !strings.HasSuffix(r, "│") || ansi.StringWidth(r) != SideWDef+2 {
			t.Errorf("%q", r)
		}
	}
	if foot := look[len(look)-1]; !strings.HasPrefix(foot, "┴") || !strings.HasSuffix(foot, "┘") {
		t.Errorf("%q", foot)
	}
	if !strings.HasPrefix(look[8], "│›○ автор") {
		t.Errorf("курсор: %q", look[8])
	}
	pos := lv.m.pos
	lv.press("'я") // буквы — не в текст
	lv.press("esc")
	if lv.m.panel.win || lv.m.focus != focusEditor || lv.m.pos != pos || lv.head()+"\nпервая\nвторая" != strings.TrimPrefix(strings.Replace(propText, "\n---\n", "\n", 1), "---\n")[:len(lv.head()+"\nпервая\nвторая")] {
		t.Fatalf("после esc: %v %q", lv.m.pos, lv.buf())
	}
	lv.press("ctrl+o ctrl+o")
	if lv.m.panel.win {
		t.Fatal("ctrl+o не закрыл")
	}
	lv.press("ctrl+o alt+v")
	if lv.m.panel.win || !lv.m.menu {
		t.Fatal("меню панелей")
	}
}

// Правка — как в панели: значение, новое, удаление, показ; окно остаётся.
func TestPropWinEdit(t *testing.T) {
	lv := newWin(t)
	lv.press("enter ctrl+backspace 'Лем")
	if s := strings.Join(winLooks(lv.m), "\n"); !strings.Contains(s, "автор     Лем") {
		t.Fatalf("поле:\n%s", s)
	}
	lv.press("esc") // поле, а не окно
	if lv.m.panel.field != nil || !lv.m.panel.win || !strings.Contains(lv.head(), "автор: Марк\n") {
		t.Fatal("esc в поле")
	}
	lv.press("enter ctrl+backspace 'Лем enter")
	lv.settle()
	if !strings.Contains(lv.head(), "автор: Лем\n") || !lv.m.panel.win {
		t.Fatalf("%q", lv.head())
	}
	lv.press("v x")
	if here, _ := lv.m.propShown("n.md", "автор"); !here || !lv.m.panel.props.ask {
		t.Fatal("v или x")
	}
	lv.press("esc")
	if !lv.m.panel.win {
		t.Fatal("esc снял вопрос и закрыл окно")
	}
	h := lv.m.winPlace().h
	lv.press("x enter")
	lv.settle()
	if strings.Contains(lv.head(), "автор") || lv.m.winPlace().h != h-1 {
		t.Fatalf("%q", lv.head())
	}
	// Дата: календарь ложится и за окно.
	lv.press("enter")
	if s := strings.Join(lv.frameRows(), "\n"); !strings.Contains(s, "December 2026") {
		t.Fatalf("нет календаря:\n%s", s)
	}
}

// Мышь: строка, поле, мимо — закрыть; щелчок мимо до текста не доходит.
func TestPropWinMouse(t *testing.T) {
	lv := newWin(t)
	l, p := lv.m.layout(), lv.m.winPlace()
	x, y := l.editX+p.x+12, p.y+1+8 // дата
	pos := lv.m.pos
	lv.update(tea.MouseMotionMsg{X: x, Y: y})
	if lv.m.panel.props.cur != propKey+"дата" || lv.m.focus != focusEditor {
		t.Fatalf("под мышью %q", lv.m.panel.props.cur)
	}
	lv.update(tea.MouseClickMsg{X: l.editX + p.x + 1, Y: y, Button: tea.MouseLeft}) // кружок
	if here, _ := lv.m.propShown("n.md", "дата"); !here {
		t.Fatal("кружок")
	}
	lv.update(tea.MouseClickMsg{X: l.textX + 1, Y: 5, Button: tea.MouseLeft})
	lv.update(tea.MouseReleaseMsg{X: l.textX + 1, Y: 5, Button: tea.MouseLeft})
	lv.settle()
	if lv.m.panel.win || lv.m.pos != pos {
		t.Fatalf("мимо: %v, был %v", lv.m.pos, pos)
	}
}

// Любое окно: кадр ровный, список в пределах; рядом с панелью — вплотную к ней.
func TestPropWinSizes(t *testing.T) {
	lv := newWin(t)
	for _, hide := range []bool{true, false} {
		lv.m.set.HidePanel = hide
		for w := MinW; w < 230; w += 9 {
			for h := MinH; h < 45; h += 6 {
				lv.m.width, lv.m.height = w, h
				for i, r := range strings.Split(ansi.Strip(lv.m.render()), "\n") {
					if ansi.StringWidth(r) > w || i <= h-2 && ansi.StringWidth(r) != w {
						t.Fatalf("%d×%d, строка %d: %q", w, h, i, r)
					}
				}
				l, p := lv.m.layout(), lv.m.winPlace()
				if !p.edge {
					row := strings.Split(ansi.Strip(lv.m.render()), "\n")[p.y]
					if c := ansi.Cut(row, l.editX-1, l.editX); c != "├" {
						t.Fatalf("%d×%d: слева %q", w, h, c)
					}
				}
				if p.y < 1 || p.h > l.h-1 || p.x < 0 || p.x+p.w != l.editW {
					t.Fatalf("%d×%d: %+v", w, h, p)
				}
			}
		}
	}
}

// Доска: свойства пишет она сама; в двойной вкладке окно — в половине с курсором.
func TestPropWinBoard(t *testing.T) {
	h := hand(t, fishBoard)
	h.key("ctrl+o")
	if !h.m.panel.win || !slices.ContainsFunc(winLooks(h.m), func(s string) bool { return strings.Contains(s, "тема") }) {
		t.Fatalf("%q", winLooks(h.m))
	}
	h.key("x", "enter")
	h.send(nil)
	if got := get(t, h.m.base, "Рыба.board"); !strings.HasPrefix(got, "{") {
		t.Fatalf("файл:\n%s", got)
	}
	h.m.set.Write = false
	h.key("esc", "ctrl+o")
	if !h.m.panel.win || strings.Contains(strings.Join(winLooks(h.m), ""), "+ add") {
		t.Fatal("read")
	}
	h.key("ctrl+s", "g")
	if h.m.bset != nil || len(h.file().Groups) != 1 {
		t.Fatal("клавиши ушли доске")
	}
}

// Двойная вкладка: окно — в половине, где курсор, и о её файле; панели там нет.
func TestPropWinSplit(t *testing.T) {
	withTitle = true // свойства рассказывает title.lua
	defer func() { withTitle = false }()
	lv := newSplit(t, 200, 30)
	lv.write()
	lv.pick("а.md", ctrlEnter)
	lv.pump("рядом", func(m model) bool { return m.split && m.file == "а.md" })
	for _, c := range []struct {
		file string
		end  func(l layout) int
	}{{"а.md", func(l layout) int { return l.editW }}, {"n.md", func(l layout) int { return l.sep - l.editX }}} {
		if lv.m.file != c.file {
			lv.press("alt+left")
			lv.pump("другая половина", func(m model) bool { return m.file == c.file })
		}
		lv.pump("свойства прочитаны", func(m model) bool { return m.factsOf(c.file).known })
		lv.press("ctrl+o")
		if p := lv.m.winPlace(); !lv.m.panel.win || p.x+p.w != c.end(lv.m.layout()) {
			t.Fatalf("%s: %+v", c.file, p)
		}
		look := winLooks(lv.m)
		if !strings.HasSuffix(look[0], "┤") || !strings.HasSuffix(look[2], "│") {
			t.Fatalf("%s: %q", c.file, look)
		}
		lv.press("ctrl+a 'место enter enter 'Ладога enter") // имя, вид — текст, значение
		lv.settle()
		if lv.head() != "место: Ладога" {
			t.Fatalf("%s: %q %s", c.file, lv.buf(), lv.m.err)
		}
		lv.press("esc")
		if lv.m.panel.win || lv.m.panel.field != nil {
			t.Fatal("не закрылось")
		}
	}
}

// Щелчок по вкладке сохраняет начатое в окне и закрывает его; Ctrl+O из поля — тоже.
func TestPropWinKeeps(t *testing.T) {
	lv := newWin(t)
	tab := tea.MouseClickMsg{X: lv.m.layout().editX + 3, Y: 0, Button: tea.MouseLeft}
	for i, c := range []struct {
		name  string
		leave func()
	}{{"Лем", func() { lv.update(tab) }}, {"Гай", func() { lv.press("ctrl+o") }}} {
		if i > 0 {
			lv.press("ctrl+o")
		}
		lv.press("enter ctrl+backspace '" + c.name)
		if lv.m.panel.field == nil {
			t.Fatal("поле не открылось")
		}
		c.leave()
		lv.settle()
		if lv.m.panel.win || !strings.Contains(lv.head(), "автор: "+c.name+"\n") {
			t.Fatalf("%s: %v %q", c.name, lv.m.panel.win, lv.head())
		}
	}
}

// Из текста карточки: набранное записано, окно открыто. Файл доски вдруг не разобрать —
// сочетания не зацикливаются, набранное ждёт.
func TestPropWinFromCard(t *testing.T) {
	h := hand(t, twoCards)
	h.double(3, 1)
	h.typ("!")
	h.key("ctrl+o")
	if h.b().field != nil || !h.m.panel.win || !strings.Contains(h.texts(), "!") {
		t.Fatalf("%v %q", h.m.panel.win, h.texts())
	}
	h.key("esc")
	h.double(3, 1)
	h.typ("?")
	h.b().err = "broken"
	h.key("ctrl+o", "alt+v")
	if h.b().field == nil {
		t.Fatal("набранное пропало")
	}
}
