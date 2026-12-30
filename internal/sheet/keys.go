package sheet

import (
	"fmt"
	"time"

	tea "charm.land/bubbletea/v2"

	"mos/internal/theme"
)

// Key — клавиша листа, k — её имя (theme.Key); write — можно править. ok — false:
// клавиша не для листа.
func (t *Tab) Key(msg tea.KeyPressMsg, k string, write bool) (cmd tea.Cmd, ok bool) {
	if t.doc == nil {
		return nil, false
	}
	if t.clash != nil {
		return t.clashKey(k)
	}
	if mine(k) && t.later(func() tea.Cmd { cmd, _ := t.Key(msg, k, write); return cmd }) {
		return nil, true
	}
	write = write && !t.doc.heavy
	t.note = ""
	switch k { // страницы — и посреди ввода: адрес бывает и с другой
	case "ctrl+alt+up", "ctrl+alt+down":
		if f := t.field; f != nil && !f.canPick() {
			if cmd, ok = t.save(); !ok {
				return nil, true
			}
		}
		t.win, t.ask = nil, ""
		t.nearPage(map[string]int{"ctrl+alt+up": -1, "ctrl+alt+down": 1}[k])
		return cmd, true
	}
	switch {
	case t.field != nil:
		return t.fieldKey(msg, k), true
	case t.win != nil:
		return t.winKey(k), true
	case t.ask != "":
		return t.askKey(k), true
	}
	if t.onPages {
		return t.pagesKey(k, write)
	}
	if t.none {
		if cmd, done := t.noneKey(msg, k, write); done {
			return cmd, true
		}
	}
	if dc, dr, more, ok := arrow(k); ok {
		t.step(dc, dr, more)
		return nil, true
	}
	end := t.now().last()
	switch k {
	case "home":
		t.moveTo(Ref{1, t.cur.Row}, false)
	case "end":
		t.moveTo(Ref{end.Col, t.cur.Row}, false)
	case "ctrl+home", "ctrl+end":
		t.whole = Cells
		if t.moveTo(Ref{1, 1}, false); k == "ctrl+end" {
			t.moveTo(end, false)
		}
	case "pgup", "pgdown":
		d := max(t.body()-1, 1)
		if k == "pgup" {
			d = -d
		}
		if t.whole != Columns {
			t.moveTo(Ref{t.cur.Col, min(max(t.cur.Row+d, 1), MaxRows)}, false)
		}
	case "tab", "shift+tab":
		t.whole = Cells
		t.moveTo(t.now().moved(t.cur, map[string]int{"tab": 1, "shift+tab": -1}[k], 0), false)
	case "ctrl+c":
		return t.copy(false), true
	case "esc", "backspace":
		if t.none {
			return nil, false
		}
		t.unpick()
	default:
		if write {
			return t.writeKey(msg, k)
		}
		return nil, map[string]bool{"ctrl+a": true, "ctrl+n": true, "ctrl+x": true, "ctrl+v": true, "ctrl+z": true, "ctrl+shift+z": true, "ctrl+b": true}[k]
	}
	return nil, true
}

// noneKey — ничего не выбрано: стрелка выбирает ячейку, а менять нечего. done — false:
// клавиша работает как обычно.
func (t *Tab) noneKey(msg tea.KeyPressMsg, k string, write bool) (cmd tea.Cmd, done bool) {
	if _, _, _, ok := arrow(k); ok {
		t.pick()
		return nil, true
	}
	switch k {
	case "tab", "shift+tab", "enter":
		t.pick()
		return nil, true
	case "home", "end", "pgup", "pgdown":
		t.pick() // и дальше — от неё
	case "ctrl+z", "ctrl+shift+z", "ctrl+n":
		if write {
			return t.writeKey(msg, k)
		}
	case "ctrl+a", "ctrl+b", "ctrl+c", "ctrl+v", "ctrl+x", "delete":
		return nil, true
	default:
		return nil, msg.Text != "" && msg.Mod&(tea.ModCtrl|tea.ModAlt) == 0
	}
	return nil, false
}

// writeKey — клавиши, которые меняют лист.
func (t *Tab) writeKey(msg tea.KeyPressMsg, k string) (tea.Cmd, bool) {
	switch k {
	case "ctrl+x":
		return t.copy(true), true
	case "ctrl+v":
		return t.askPaste(), true
	case "ctrl+z", "ctrl+shift+z":
		return t.back(k == "ctrl+shift+z"), true
	case "ctrl+b":
		t.win = &formatWin{}
		return nil, true
	case "ctrl+n":
		t.openName()
		return nil, true
	case "ctrl+a":
		if t.whole == Cells {
			return nil, true
		}
		col, at := t.whole == Columns, t.selected().B.Row
		if col {
			at = t.selected().B.Col
		}
		page := t.page
		return t.arrange(func(b *Book) error { return b.insert(b.page(page), col, at+1, at) }, func(t *Tab) {
			if col {
				t.moveTo(Ref{at + 1, t.cur.Row}, false)
			} else {
				t.moveTo(Ref{t.cur.Col, at + 1}, false)
			}
		}), true
	case "enter":
		if t.many() {
			t.openRun()
		} else {
			t.open("")
		}
		return nil, true
	case "delete":
		return nil, true
	}
	if t.whole != Cells {
		if k == "x" && !msg.IsRepeat {
			r, n := t.selected(), 0
			if n = r.B.Row - r.A.Row + 1; t.whole == Columns {
				n = r.B.Col - r.A.Col + 1
			}
			if t.ask = "delete?"; n > 1 {
				t.ask = fmt.Sprintf("delete %d?", n)
			}
		}
		return nil, msg.Text != ""
	}
	if msg.Text != "" && msg.Mod&(tea.ModCtrl|tea.ModAlt) == 0 {
		t.mark = t.cur
		t.open(msg.Text)
		return nil, true
	}
	return nil, false
}

// askKey — ответ на вопрос: только Enter — да.
func (t *Tab) askKey(k string) tea.Cmd {
	if k == "x" { // повторное нажатие ничего не меняет
		return nil
	}
	if t.ask = ""; k != "enter" {
		return nil
	}
	if t.onPages {
		name := t.page
		return t.arrange(func(b *Book) error { return b.removePage(name) }, nil)
	}
	r, col, page := t.selected(), t.whole == Columns, t.page
	at, n := r.A.Row, r.B.Row-r.A.Row+1
	if col {
		at, n = r.A.Col, r.B.Col-r.A.Col+1
	}
	return t.arrange(func(b *Book) error {
		p := b.page(page)
		if end := p.last(); !col { // дальше данных удалять нечего
			n = min(n, max(end.Row-at+1, 1))
		} else {
			n = min(n, max(end.Col-at+1, 1))
		}
		return b.slide(p, col, at, -n)
	}, func(t *Tab) {
		if t.cur = r.A; col {
			t.cur.Row = 1
		} else {
			t.cur.Col = 1
		}
		t.mark = t.cur
	})
}

// pagesKey — курсор на именах страниц: ←→ листают, ↓ — обратно к данным.
func (t *Tab) pagesKey(k string, write bool) (tea.Cmd, bool) {
	switch k {
	case "left", "right":
		t.nearPage(map[string]int{"left": -1, "right": 1}[k])
	case "down", "esc", "backspace", "enter":
		t.onPages = false
	case "ctrl+a":
		if write {
			return t.newPage(), true
		}
	case "ctrl+n":
		if write {
			t.openName()
		}
	case "x":
		if write {
			if t.ask = "delete?"; len(t.doc.Pages()) < 2 {
				t.ask, t.note = "", errOnlyPage.Error()
			}
		}
	case "ctrl+z", "ctrl+shift+z":
		if write {
			return t.back(k == "ctrl+shift+z"), true
		}
	case "ctrl+x", "ctrl+v", "ctrl+c", "ctrl+b", "up", "delete":
	default:
		return nil, false
	}
	return nil, true
}

func (t *Tab) newPage() tea.Cmd {
	name := ""
	return t.arrange(func(b *Book) (err error) {
		name, err = b.addPage()
		return err
	}, func(t *Tab) { // дальше — набирать, а имя меняет Ctrl+N
		t.onPages = false
		t.show(name)
	})
}

func (t *Tab) clashKey(k string) (tea.Cmd, bool) {
	switch k {
	case "up", "down":
		t.clashSel = 1 - t.clashSel
	case "enter", "space":
		return t.resolve(t.clashSel == 0), true
	case "r":
		return t.resolve(true), true
	case "k":
		return t.resolve(false), true
	default:
		return nil, len(k) == 1 || k == "backspace"
	}
	return nil, true
}

// Hints — подсказки клавиш; whole — кроме этих, сейчас ничего не работает.
func (t *Tab) Hints(write bool) (h []theme.KeyHint, whole bool) {
	add := func(key, do string) { h = append(h, theme.KeyHint{Key: key, Do: do}) }
	if t.doc == nil {
		return nil, false
	}
	write = write && !t.doc.heavy
	switch {
	case t.clash != nil:
		add("r", "reload")
		add("k", "keep mine")
		return h, true
	case t.field != nil && len(t.field.hints()) > 0:
		add("↑↓", "move")
		add("enter", "insert")
		add("esc", "cancel")
		return h, true
	case t.field != nil:
		if t.field.canPick() {
			add("↑↓←→", "pick cell")
			add("shift+↑↓←→", "range")
			if len(t.doc.Pages()) > 1 {
				add("ctrl+alt+↑↓", "page")
			}
		}
		add("enter", "save")
		add("esc", "cancel")
		if !t.field.name {
			add("tab", "next")
		}
		return h, true
	case t.win != nil:
		return t.win.hints(), true
	case t.ask != "":
		add("enter", "delete")
		add("esc", "cancel")
		return h, true
	}
	pages := func() {
		if len(t.doc.Pages()) > 1 {
			add("ctrl+alt+↑↓", "page")
		}
	}
	if t.onPages {
		add("←→", "page")
		add("↓", "cells")
		if write {
			add("ctrl+a", "new page")
			add("ctrl+n", "rename")
			add("x", "delete")
			add("ctrl+z", "undo")
		}
		return h, false
	}
	if t.none {
		add("↑↓←→", "select")
		if write {
			add("ctrl+z", "undo")
			add("ctrl+shift+z", "redo")
			add("ctrl+n", "rename page")
		}
		pages()
		return h, false
	}
	add("↑↓←→", "move")
	add("shift+↑↓←→", "select")
	add("ctrl+↑↓←→", fmt.Sprintf("by %d", Step))
	if t.whole != Cells {
		if write {
			add("ctrl+a", map[Whole]string{Columns: "new column", Rows: "new row"}[t.whole])
			add("x", "delete")
		}
	}
	if write {
		add("enter", map[bool]string{true: "edit in turn", false: "edit"}[t.many()])
	}
	add("ctrl+c", "copy")
	if write {
		add("ctrl+x", "cut")
		add("ctrl+v", "paste")
		add("ctrl+b", "format")
		add("ctrl+z", "undo")
		add("ctrl+shift+z", "redo")
		add("ctrl+n", "rename page")
	}
	add("ctrl+home/end", "start/end")
	add("esc", "deselect")
	pages()
	return h, false
}

// Animated — на экране что-то мигает: каретка или расчёт.
func (t *Tab) Animated() bool {
	return t.doc != nil && (t.field != nil || t.slow(time.Now()))
}

// slowAfter — расчёт дольше — о нём говорится.
const slowAfter = 300 * time.Millisecond

func (t *Tab) slow(now time.Time) bool {
	return !t.counting.IsZero() && now.Sub(t.counting) > slowAfter
}

// Counting — книга ещё считается: окну пора перерисовываться по часам.
func (t *Tab) Counting() bool { return t.doc != nil && !t.counting.IsZero() }
