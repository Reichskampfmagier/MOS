package main

import (
	"fmt"
	"math"
	"path/filepath"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"mos/internal/board"
	"mos/internal/theme"
)

// Клавиши доски, её меню и подписи в нижней линии. Действуют на выбранное: F — вид, A —
// выровнять, G — группа вокруг него, X, потом Enter — удалить.

const (
	GroupNewW, GroupNewH = 30, 8 // пустая группа
	groupPadX, groupPadY = 2, 1  // от группы до карточек внутри
)

// boardKey — клавиша над доской; ok — она была для неё.
func (m model) boardKey(msg tea.KeyPressMsg, k string) (_ model, _ tea.Cmd, ok bool) {
	b := m.shownBoard()
	if b == nil || !b.ready || b.err != "" {
		return m, nil, tableOff(k)
	}
	if m.help {
		return m, nil, false
	}
	if b.menu != nil {
		m, cmd := m.boardMenuKey(b, k)
		return m, cmd, true
	}
	if b.ask {
		if k == "x" {
			return m, nil, true // повторное нажатие ничего не меняет
		}
		if b.ask = false; k == "enter" {
			ids := b.sel
			return m, m.boardEdit(b, func(d *board.Board) { d.Remove(ids) }), true
		}
		return m, nil, true // любая другая клавиша только снимает вопрос
	}
	f, drawn := m.boardFrameNow()
	switch k {
	case "+", "=", "shift+=", "-":
		if by := BoardZoom; drawn {
			if k == "-" {
				by = 1 / by
			}
			b.zoom(f, by, b.mouseOn(f))
		}
		return m, nil, true
	case "esc", "backspace":
		m.err = ""
		if b.press.on {
			b.drop()
		} else {
			b.pick()
		}
		return m, nil, true
	case "ctrl+c":
		return m, m.boardCopy(b), true
	case "ctrl+z":
		if v := m.lastVisit(); v.step != 0 && v.to == m.board() && v.edits == b.edits { // пришли по ссылке и ничего не правили
			m, cmd := m.goBack(nvimBackMsg{step: v.step}) // links.go
			return m, cmd, true
		}
	}
	if !m.write() || !drawn {
		return m, nil, tableOff(k)
	}
	var cmd tea.Cmd
	switch k {
	case "f", "a":
		b.openMenu(k == "a")
	case "x":
		m.err = ""
		b.ask = len(b.sel) > 0
	case "g":
		cmd = m.newGroup(b, f)
	case "ctrl+z", "ctrl+shift+z":
		m.err = ""
		cmd = m.boardAct(b, boardOp{back: k == "ctrl+z", again: k != "ctrl+z"})
	case "ctrl+v":
		cmd = pasteBoard(m.boardPasteHere(b, ""))
	case "ctrl+a":
		var all []string
		d := b.now()
		for _, g := range d.Groups {
			all = append(all, g.ID)
		}
		for _, c := range d.Cards {
			all = append(all, c.ID)
		}
		for _, a := range d.Arrows {
			all = append(all, a.ID)
		}
		b.pick(all...)
	default:
		return m, nil, tableOff(k)
	}
	return m, cmd, true
}

// mouseOn — где мышь на картинке; не над доской — середина.
func (b *boardTab) mouseOn(f boardFrame) board.Vec {
	if b.mouse == (board.Vec{}) {
		return f.middle()
	}
	return b.mouse
}

// boxes — выбранные карточки и группы: без стрелок.
func (b *boardTab) boxes() []string {
	return slices.DeleteFunc(slices.Clone(b.sel), func(id string) bool { return b.data.Arrow(id) != nil })
}

// newGroup — группа вокруг выбранного; ничего не выбрано — пустая под мышью. Сразу
// вводится её название.
func (m *model) newGroup(b *boardTab, f boardFrame) tea.Cmd {
	var r board.Rect
	for _, id := range b.boxes() {
		if x, ok := b.data.Rect(id); ok {
			if b.data.Group(id) != nil {
				x = x.Grow(0, 1) // и её название
			}
			r = r.Join(x)
		}
	}
	if r == (board.Rect{}) {
		p := f.from(b.mouseOn(f))
		r = board.Rect{X: snap(p.X-GroupNewW/2, GridX), Y: snap(p.Y-GroupNewH/2, GridY), W: GroupNewW, H: GroupNewH}
	} else {
		r = r.Grow(groupPadX, groupPadY)
	}
	return m.boardOpen(b, &boardField{made: true, group: &board.Group{ID: b.data.NextID(), X: r.X, Y: r.Y, W: r.W, H: r.H}})
}

// ——— Буфер обмена ———

// boardCopy — выбранное — в буфер обмена: текстом, а сами карточки со стрелками помнит
// Lagezentrum.
func (m model) boardCopy(b *boardTab) tea.Cmd {
	part := b.data.Pick(b.boxes())
	if len(part.Cards)+len(part.Groups) == 0 {
		return nil
	}
	text := part.Text()
	if text == "" {
		var names []string
		for _, g := range part.Groups {
			names = append(names, g.Name)
		}
		if text = strings.TrimSpace(strings.Join(names, "\n")); text == "" {
			text = "group" // пустой буфер не отличить от чужого
		}
	}
	m.boardPic.part, m.boardPic.copied = part, text
	return copyText(text)
}

// boardPasteMsg — вставить text на доску b в точку at или в поле f, где нажали Ctrl+V.
type boardPasteMsg struct {
	b    *boardTab
	f    *boardField
	at   board.Vec
	text string
}

// boardPasteHere — вставка text туда, где сейчас мышь.
func (m model) boardPasteHere(b *boardTab, text string) boardPasteMsg {
	p := boardPasteMsg{b: b, f: b.field, text: text}
	if f, ok := m.boardFrameNow(); ok {
		p.at = f.from(b.mouseOn(f))
	}
	return p
}

// pasteBoard — прочитать буфер обмена для вставки p.
func pasteBoard(p boardPasteMsg) tea.Cmd {
	return func() tea.Msg {
		text, err := clipPaste()
		if err != nil {
			return clipErrMsg{err}
		}
		p.text = text
		return p
	}
}

// boardPaste — вставить: в поле — у каретки; скопированные на доске карточки — карточками
// со стрелками, любой другой текст — одной карточкой.
func (m model) boardPaste(p boardPasteMsg) (model, tea.Cmd) {
	b, g := p.b, m.boardPic
	if b != m.shownBoard() || b == nil || !b.ready || b.err != "" || !m.write() || p.f != b.field {
		return m, nil
	}
	if f := b.field; f != nil {
		if r := f.clean(p.text); len(r) > 0 && !f.insert(r, "") {
			m.err = "text is too long"
		}
		return m, m.boardTyped(b)
	}
	b.ask, b.menu = false, nil
	if g.part != nil && strings.TrimSpace(p.text) == strings.TrimSpace(g.copied) {
		part := b.data.Renumber(g.part)
		r, _ := part.Whole()
		dx, dy := snap(p.at.X-r.Mid().X, GridX), snap(p.at.Y-r.Mid().Y, GridY)
		var ids []string
		cmd := m.boardEdit(b, func(d *board.Board) {
			if put := d.Put(part, dx, dy); ids == nil {
				ids = put
			}
		})
		b.pick(ids...)
		return m, cmd
	}
	text := strings.Trim(string(cleanText(p.text, false)), "\n")
	switch {
	case strings.TrimSpace(text) == "":
		return m, nil
	case len([]rune(text)) > BoardTextMax:
		m.err = "text is too long"
		return m, nil
	}
	c := b.newCard(p.at)
	c.Text = text
	cmd := m.boardEdit(b, func(d *board.Board) { d.AddCard(c) })
	b.pick(c.ID)
	return m, cmd
}

// newCard — новая карточка с серединой верхней строки в точке at.
func (b *boardTab) newCard(at board.Vec) board.Card {
	return board.Card{ID: b.data.NextID(), X: snap(at.X-board.CardNew/2, GridX), Y: snap(at.Y-1, GridY), W: board.CardNew}
}

// ——— Меню ———

// boardMenu — открытое меню: вида (F) или выравнивания (A).
type boardMenu struct {
	align bool
	sel   int
}

// boardItem — пункт меню; do — что он меняет у выбранных.
type boardItem struct {
	winItem
	do func(d *board.Board, ids []string)
}

// openMenu — открыть меню, если ему есть что менять.
func (b *boardTab) openMenu(align bool) {
	b.menu = &boardMenu{align: align}
	b.checkMenu()
}

// checkMenu — пункты меню — от выбранного: выбор сменился — и они.
func (b *boardTab) checkMenu() {
	if b.menu == nil {
		return
	}
	items := b.menuItems()
	if len(items) == 0 {
		b.menu = nil
		return
	}
	b.menu.sel = min(b.menu.sel, len(items)-1)
	for items[b.menu.sel].head {
		b.menu.sel++
	}
}

func (b *boardTab) menuItems() (out []boardItem) {
	if b.menu.align {
		if len(b.boxes()) < 2 {
			return nil
		}
		for i, it := range [][2]string{{"l", "left"}, {"c", "center"}, {"r", "right"}, {"t", "top"}, {"m", "middle"}, {"b", "bottom"}, {"h", "equal gaps across"}, {"v", "equal gaps down"}} {
			how := []board.Edge{board.AlignLeft, board.AlignCenter, board.AlignRight, board.AlignTop, board.AlignMiddle, board.AlignBottom, board.SpreadX, board.SpreadY}[i]
			if i >= 6 && len(b.boxes()) < 3 {
				break
			}
			out = append(out, boardItem{winItem{key: it[0], name: it[1], plain: true}, func(d *board.Board, ids []string) { d.Align(ids, how) }})
		}
		return out
	}
	return b.lookItems()
}

// lookItems — пункты меню F для выбранного.
func (b *boardTab) lookItems() (out []boardItem) {
	var arrows []*board.Arrow
	var cards []*board.Card
	for _, id := range b.sel {
		if a := b.data.Arrow(id); a != nil {
			arrows = append(arrows, a)
		} else if c := b.data.Card(id); c != nil {
			cards = append(cards, c)
		}
	}
	each := func(set func(a *board.Arrow)) func(d *board.Board, ids []string) {
		return func(d *board.Board, ids []string) {
			for _, id := range ids {
				if a := d.Arrow(id); a != nil {
					set(a)
				}
			}
		}
	}
	if len(arrows) > 0 {
		out = append(out, boardItem{winItem: winItem{name: "shape", head: true}})
		for _, it := range []struct {
			key, name string
			to        board.Shape
		}{{"c", "curve", board.Curve}, {"s", "straight", board.Straight}, {"e", "elbow", board.Elbow}} {
			on := !slices.ContainsFunc(arrows, func(a *board.Arrow) bool { return shapeOf(a) != it.to })
			out = append(out, boardItem{winItem{key: it.key, name: it.name, on: on}, each(func(a *board.Arrow) { a.Shape = it.to })})
		}
		out = append(out, boardItem{winItem: winItem{name: "ends", head: true}})
		for _, it := range []struct {
			key, name string
			to        board.Ends
		}{{"o", "one", board.One}, {"b", "both", board.Both}, {"n", "none", board.None}} {
			on := !slices.ContainsFunc(arrows, func(a *board.Arrow) bool { return endsOf(a) != it.to })
			out = append(out, boardItem{winItem{key: it.key, name: it.name, on: on}, each(func(a *board.Arrow) { a.Ends = it.to })})
		}
		if len(arrows) == 1 {
			out = append(out, boardItem{winItem: winItem{key: "l", name: "label", plain: true}})
		}
	}
	if len(cards) > 0 {
		out = append(out, boardItem{winItem: winItem{name: "card", head: true}})
		for _, it := range []struct {
			key, name string
			to        board.Tone
		}{{"m", "normal", ""}, {"r", "bright", board.Bright}, {"d", "dim", board.Faint}} {
			on := !slices.ContainsFunc(cards, func(c *board.Card) bool { return c.Tone != it.to })
			out = append(out, boardItem{winItem{key: it.key, name: it.name, on: on}, func(d *board.Board, ids []string) {
				for _, id := range ids {
					if c := d.Card(id); c != nil {
						c.Tone = it.to
					}
				}
			}})
		}
	}
	if len(out) == 0 && len(b.sel) == 1 && b.data.Group(b.sel[0]) != nil { // у безымянной не по чему щёлкнуть дважды
		out = append(out, boardItem{winItem: winItem{key: "n", name: "name", plain: true}})
	}
	return out
}

// arrowLook — форма и концы стрелки.
type arrowLook struct {
	Shape board.Shape `json:"shape,omitempty"`
	Ends  board.Ends  `json:"ends,omitempty"`
}

func shapeOf(a *board.Arrow) board.Shape {
	if a.Shape == board.Straight || a.Shape == board.Elbow {
		return a.Shape
	}
	return board.Curve
}

func endsOf(a *board.Arrow) board.Ends {
	if a.Ends == board.Both || a.Ends == board.None {
		return a.Ends
	}
	return board.One
}

// boardMenuKey — клавиша при открытом меню. После выбора оно не закрывается: результат
// виден сразу, и можно поменять ещё.
func (m model) boardMenuKey(b *boardTab, k string) (model, tea.Cmd) {
	items := b.menuItems()
	n := len(items)
	move := func(d int) {
		for i := (b.menu.sel + d + n) % n; ; i = (i + d + n) % n {
			if !items[i].head {
				b.menu.sel = i
				return
			}
		}
	}
	switch k {
	case "esc", "backspace":
		b.menu = nil
	case "up":
		move(-1)
	case "down":
		move(1)
	case "enter":
		return m.boardChoose(b, items[b.menu.sel])
	case "ctrl+z", "ctrl+shift+z":
		return m, m.boardAct(b, boardOp{back: k == "ctrl+z", again: k != "ctrl+z"})
	default:
		for i, it := range items {
			if k == it.key && !it.head {
				b.menu.sel = i
				return m.boardChoose(b, it)
			}
		}
	}
	return m, nil
}

func (m model) boardChoose(b *boardTab, it boardItem) (model, tea.Cmd) {
	if it.do == nil { // подпись или название
		for _, id := range b.sel {
			if g := b.data.Group(id); g != nil {
				g := *g
				return m, m.boardOpen(b, &boardField{group: &g})
			}
			if a := b.data.Arrow(id); a != nil {
				a := *a
				return m, m.boardOpen(b, &boardField{arrow: &a})
			}
		}
		return m, nil
	}
	if it.on {
		return m, nil
	}
	ids := b.sel
	if b.menu.align {
		ids = b.boxes()
	}
	cmd, look := m.boardEdit(b, func(d *board.Board) { it.do(d, ids) }), m.tree.arrow
	if !b.menu.align {
		for _, id := range ids {
			if a := b.data.Arrow(id); a != nil {
				m.tree.arrow = arrowLook{shapeOf(a), endsOf(a)} // такой будет новая
			}
		}
	}
	if look != m.tree.arrow {
		cmd = tea.Batch(cmd, m.saveTree())
	}
	return m, cmd
}

// ——— Окно ———

func (m model) boardHints() []theme.KeyHint {
	b := m.shownBoard()
	esc := theme.KeyHint{Key: "esc", Do: "unselect"}
	switch {
	case b == nil || !b.ready || b.err != "":
		return nil
	case b.field != nil && b.field.oneLine():
		return []theme.KeyHint{{Key: "enter", Do: "save"}, {Key: "ctrl+bksp", Do: "clear"}}
	case b.field != nil && len(b.field.offers) > 0:
		return []theme.KeyHint{{Key: "↑↓", Do: "select"}, {Key: "enter", Do: "link"}, {Key: "esc", Do: "close"}}
	case b.field != nil:
		return []theme.KeyHint{{Key: "esc", Do: "save"}, {Key: "enter", Do: "new line"}, {Key: "[[", Do: "link"}, {Key: "shift+←→", Do: "select"}, {Key: "ctrl+z", Do: "undo"}}
	case b.menu != nil:
		return []theme.KeyHint{{Key: "↑↓", Do: "move"}, {Key: "enter", Do: "choose"}, {Key: "esc", Do: "close"}}
	case b.ask:
		return []theme.KeyHint{{Key: "enter", Do: "delete"}, {Key: "esc", Do: "cancel"}}
	case !m.write():
		return []theme.KeyHint{{Key: "+/−", Do: "zoom"}, {Key: "ctrl+click", Do: "open link"}}
	case len(b.sel) == 0:
		return []theme.KeyHint{{Key: "double click", Do: "new card"}, {Key: "ctrl+drag", Do: "select"}, {Key: "g", Do: "group"}, {Key: "+/−", Do: "zoom"}, {Key: "ctrl+v", Do: "paste"}, {Key: "ctrl+z", Do: "undo"}, {Key: "ctrl+shift+z", Do: "redo"}, {Key: "ctrl+click", Do: "open link"}}
	}
	h := []theme.KeyHint{}
	if len(b.lookItems()) > 0 {
		h = append(h, theme.KeyHint{Key: "f", Do: "look"})
	}
	if len(b.boxes()) > 1 {
		h = append(h, theme.KeyHint{Key: "a", Do: "align"})
	}
	return append(h, theme.KeyHint{Key: "g", Do: "group"}, theme.KeyHint{Key: "x", Do: "delete"}, theme.KeyHint{Key: "ctrl+c/v", Do: "copy/paste"}, esc, theme.KeyHint{Key: "ctrl+z", Do: "undo"}, theme.KeyHint{Key: "ctrl+shift+z", Do: "redo"})
}

// boardOverlay — поверх доски: меню у выбранного, вопрос об удалении, список файлов
// после [[.
func (m model) boardOverlay(st theme.Styles, l layout, rows []string) []string {
	b := m.shownBoard()
	if b == nil || b.menu == nil && !b.ask && (b.field == nil || len(b.field.offers) == 0) {
		return rows
	}
	f, ok := m.boardFrameNow()
	if !ok {
		return rows
	}
	_, a := m.boardSeen()
	left := a.x - l.editX
	cell := func(x, y float64) (int, int) {
		return left + int(math.Floor(x/float64(m.cw))), int(math.Floor(y / float64(m.ch)))
	}
	if b.field != nil {
		c, _ := b.caretRect(f, m.boardPic.art)
		at, _, _ := b.field.linkName()
		x, y := cell(c.X-float64(runesW(b.field.text[max(at, 0):b.field.pos]))*float64(m.cw), c.Y+c.H-1) // нижний край строки: клетки окна с ней не совпадают
		p := &popup{sel: b.field.offer}
		for _, o := range b.field.offers {
			p.items = append(p.items, popupItem{word: safeName(m.files.nameTo(o)), menu: safeName(parentOf(o))})
		}
		box := (&screen{pum: p}).popupBox(st, a.w, a.h)
		if len(box) == 0 {
			return rows
		}
		if y++; y+len(box) > a.h {
			_, y = cell(c.X, c.Y)
			y -= len(box)
		}
		return overlay(rows, box, max(min(x-2, left+a.w-lipgloss.Width(box[0])), left), max(y, 0), l.editW)
	}
	var r board.Rect
	d := b.now()
	for _, id := range b.sel {
		if x, ok := f.boxOf(d, id); ok {
			r = r.Join(x)
		}
	}
	x0, y0 := cell(r.X, r.Y)
	x1, _ := cell(r.X+r.W, r.Y)
	if b.ask {
		word := "delete?"
		if n := len(b.sel); n > 1 {
			word = fmt.Sprintf("delete %d?", n)
		}
		chip := st.Chip(theme.Alert, word)
		w := lipgloss.Width(chip)
		return overlay(rows, []string{chip}, max(min(x1-w, left+a.w-w), left), min(max(y0-1, 0), a.h-1), l.editW)
	}
	items := b.menuItems()
	win := make([]winItem, len(items))
	for i, it := range items {
		win[i] = it.winItem
	}
	name := "look"
	if b.menu.align {
		name = "align"
	}
	box := winBox(st, name, win, b.menu.sel)
	w := lipgloss.Width(box[0])
	x := x1 + 2
	if x+w > left+a.w {
		x = x0 - w - 2
	}
	if x < left { // ни справа, ни слева — у края
		x = left + a.w - w
	}
	return overlay(rows, box, max(x, left), max(min(y0, a.h-len(box)), 0), l.editW)
}

// boxOf — место карточки, группы или стрелки id на картинке.
func (f boardFrame) boxOf(d *board.Board, id string) (r board.Rect, ok bool) {
	if r, ok = d.Rect(id); ok {
		return f.rect(r), true
	}
	if a := d.Arrow(id); a != nil {
		if path, ok := f.arrowPath(d, *a); ok {
			return around(path), true
		}
	}
	return r, false
}

// boardItems — подписи нижней линии: файл, режим, сколько карточек, масштаб.
func (m model) boardItems(st theme.Styles) []string {
	item := func(s string) string { return " " + st.Row.Render(s) + " " }
	left := []string{item(safeName(strings.TrimPrefix(filepath.Clean(m.board()), ArchiveDir+"/")))}
	if m.archived() {
		left = append(left, item("archive"))
	}
	if b := m.shownBoard(); b != nil && b.ready && b.err == "" {
		n := countOf(len(b.data.Cards), "card")
		if len(b.data.Cards) == 0 {
			n = "no cards"
		}
		left = append(left, item(modeName(m.write())), item(n))
		if len(b.sel) > 1 {
			left = append(left, item(fmt.Sprintf("%d selected", len(b.sel))))
		}
		left = append(left, item(fmt.Sprintf("%d %%", int(math.Round(b.view.Zoom*100)))))
	}
	return left
}
