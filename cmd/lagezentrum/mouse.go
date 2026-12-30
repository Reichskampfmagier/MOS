package main

import (
	"time"

	tea "charm.land/bubbletea/v2"
)

// Мышь. Фокус идёт за ней: мышь зашла в другую панель — фокус там, без
// клика. Внутри панели мышь фокус не трогает: Alt+←/→ перевёл фокус —
// он остаётся, пока мышь не зайдёт в другую панель. Клик тоже переводит
// фокус. Границу между деревом и редактором можно тянуть — ширина
// дерева запоминается, когда кнопку отпустили.
//
// В тексте мышь — у Neovim (nvim_input_mouse): клик ставит курсор,
// двойной и тройной — выделяют слово и строку, перетаскивание выделяет,
// колесо прокручивает. В write выделенное заменяется набранным, в read
// выделение — обычное, буквы — команды (appmode.go). Правая и средняя
// кнопки в Neovim не идут: меню и вставку выделения он рисовал бы сам.

// noPanel — мышь ещё не была ни над одной панелью.
const noPanel focus = -1

// panelAt — панель под мышью в столбце x, строке y; ok — false над
// границей, строкой подсказок или в окне без рамки.
func (m model) panelAt(x, y int) (f focus, ok bool) {
	l := m.layout()
	if l.small || y > l.h+1 {
		return noPanel, false
	}
	switch b := l.border(); {
	case b >= 0 && x == b:
		return noPanel, false
	case b >= 0 && x < b:
		return focusTree, true
	}
	if l.open && x == l.sideX-1 {
		return noPanel, false
	}
	if l.inSide(x) {
		return focusSide, true
	}
	return focusEditor, true
}

// mouse — событие мыши.
func (m model) mouse(msg tea.Msg) (model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.MouseClickMsg:
		return m.click(msg.Mouse())
	case tea.MouseMotionMsg:
		return m.motion(msg.Mouse())
	case tea.MouseReleaseMsg:
		return m.release(msg.Mouse())
	case tea.MouseWheelMsg:
		return m.wheel(msg.Mouse())
	}
	return m, nil
}

// click — нажата кнопка мыши.
func (m model) click(ms tea.Mouse) (model, tea.Cmd) {
	m.mouseY = ms.Y
	if m.format.open { // щелчок мимо меню только закрывает его: выделение цело
		m.format.open = false
		return m, nil
	}
	if m.insert != nil {
		return m.insertClick(ms), nil // insert.go
	}
	if m.bset != nil {
		return m.setClick(ms) // fileset.go
	}
	if m.stamp != nil {
		mm, done := m.stampClick(ms) // berichttime.go
		if done {
			return mm, nil
		}
		m = mm // щёлкнули мимо: время сохранено
	}
	if l := m.layout(); m.open && !l.small && !m.menu && !m.help && ms.Y == 0 && ms.X >= l.editX && ms.X < l.editX+l.editW && !l.inSide(ms.X) {
		var saved tea.Cmd
		if m.panel.field != nil {
			mm, cmd, ok := m.saveProp() // propedit.go
			if !ok {
				return mm, nil
			}
			m, saved = mm, cmd
		}
		if mm, ok := m.tabClick(ms, ms.X-l.editX); ok { // tabs.go
			mm.panel.closeWin()
			return mm, saved
		}
		if saved != nil {
			mm, cmd := m.click(ms) // поля уже нет
			return mm, tea.Batch(saved, cmd)
		}
	}
	if ms.Button != tea.MouseLeft {
		return m, nil
	}
	var saved tea.Cmd
	if t := m.editing(); t != nil {
		mm, cmd, done := m.clickCell(t, ms) // tablefield.go
		if done {
			return mm, cmd
		}
		m, saved = mm, cmd // щёлкнули мимо: набранное сохранено
	}
	if m.panel.field != nil {
		mm, cmd, done := m.propFieldClick(ms) // propedit.go
		if done {
			return mm, cmd
		}
		m, saved = mm, cmd
	}
	if m.panel.win {
		m, cmd := m.winClick(ms) // propwin.go
		return m, tea.Batch(saved, cmd)
	}
	if t := m.sideInput(); t != nil {
		if mm, cmd, done := m.sideInputClick(t, ms); done { // side.go
			return mm, cmd
		}
		t.side.close() // щёлкнули мимо
	}
	if b := m.boardUnder(); b != nil && !m.boardPressed() {
		mm, cmd, done := m.boardClick(b, ms) // boardmouse.go
		if done {
			return mm, cmd
		}
		m, saved = mm, tea.Batch(saved, cmd)
	}
	if mm, cmd, done := m.sheetClick(ms); done { // sheettab.go
		return mm, tea.Batch(saved, cmd)
	} else {
		saved = tea.Batch(saved, cmd)
	}
	if m.noteFieldAt(ms) { // notetablemouse.go
		return m, nil
	}
	m.noteFinish()
	m, cmd := m.leftClick(ms)
	return m, tea.Batch(saved, cmd)
}

// leftClick — нажата левая кнопка.
func (m model) leftClick(ms tea.Mouse) (model, tea.Cmd) {
	if l := m.layout(); !l.small && ms.X == l.border() && ms.Y <= l.h+1 {
		m.drag = true
		return m, nil
	}
	if l := m.layout(); l.open && ms.X == l.sideX-1 && ms.Y <= l.h+1 {
		m.dragSide = true
		return m, nil
	}
	if f, ok := m.panelAt(ms.X, ms.Y); ok {
		m.focus, m.hover = f, f
	}
	if name, ok := m.treeNameAt(ms.X, ms.Y); ok {
		return m.showArchive(name == archiveName) // archiveview.go
	}
	if m.focus == focusSide {
		if m.graphOn() {
			return m.graphSideClick(ms) // graphside.go
		}
		if m.panelOn() {
			return m.panelClick(ms) // notepanel.go
		}
		return m.sideClick(ms)
	}
	if i, ok := m.treeAt(ms.X, ms.Y); ok {
		return m.treeClick(i, ms.Mod) // tree.go
	}
	if m.graphDown(ms) { // graph.go
		return m, nil
	}
	if mm, cmd, ok := m.boardDown(ms); ok { // boardmouse.go
		return mm, cmd
	}
	if l := m.layout(); m.board() != "" && l.two && m.focus == focusEditor { // с доски — в заметку рядом
		m = m.toHalf(l.half(ms.X) == 1)
	}
	if name, ok := m.viewAt(ms.X, ms.Y); ok { // viewtabs.go
		return m.showView(m.shownTable(), name)
	}
	if col, w, ok := m.tableEdge(ms.X, ms.Y); ok { // table.go
		t := m.shownTable()
		t.freeze()
		t.drag, t.dragW, t.was, t.widths[col] = col+1, w, w, w
		return m, nil
	}
	if col, ok := m.pullAt(ms.X, ms.Y); ok { // tablepull.go
		m.shownTable().pullColumn(col)
		return m, nil
	}
	if row, col, ok := m.tableAt(ms.X, ms.Y); ok {
		return m.tableClick(row, col, ms.Mod) // table.go
	}
	if col, ok := m.headAt(ms.X, ms.Y); ok {
		m.shownTable().pickHead(col)
		return m, nil
	}
	if m.plusAt(ms.X, ms.Y) {
		return m.newRow(m.shownTable())
	}
	if mm, cmd, ok := m.noteClick(ms); ok { // notetablemouse.go
		return mm, cmd
	}
	if m.stampPick(ms) { // время блока журнала
		return m, nil
	}
	if l, row, col, ok := m.gridAt(ms.X, ms.Y); ok {
		m.pressed = true
		m.press = pressPlace{x: ms.X, y: ms.Y, half: l.half(ms.X)}
		m.hoverHalf = m.press.half
		if r, c := m.gridCell(l, row, col); r != row || c != col {
			m.press.slack = 1 // крупный заголовок: дрогнувшая рука — ещё не выделение
		}
		if time.Since(m.link.last) < DoubleClick && ms.X == m.link.x && ms.Y == m.link.y {
			m.pressed = false
			return m, nil
		}
		if m.overLink(l, row, col) { // links.go
			m.link = linkPress{on: true, ms: ms}
			return m, nil
		}
		m.toNvimMouse(l, "left", "press", ms, row, col)
	}
	return m, nil
}

// gridAt — клетка под мышью в колонке текста l (у двойной вкладки — в
// ближней к мыши); ok — мышь над редактором. Слева и
// справа от колонки текста столбец — за краем сетки: toNvimMouse берёт
// крайний, и клик в отступ ставит курсор в начало или конец строки.
func (m model) gridAt(x, y int) (l layout, row, col int, ok bool) {
	l = m.layout()
	l = l.on(l.half(x))
	row, col = y-1, x-l.textX
	ok = !l.small && !m.menu && !m.help && m.ed != nil && !m.nvimDown && m.file != "" &&
		row >= 0 && row < l.h && x >= l.editX && x < l.editX+l.editW && !l.inSide(x)
	return l, row, col, ok
}

// toNvimMouse — событие мыши в Neovim, клетка — в колонке l. Сообщения уходят, как от клавиши.
func (m model) toNvimMouse(l layout, button, action string, ms tea.Mouse, row, col int) {
	if m.ed == nil || m.nvimDown {
		return
	}
	row, col = m.gridCell(l, row, col) // на крупном заголовке — своя буква
	row, col = max(min(row, l.h-1), 0), max(min(col, l.textW-1), 0)
	mod := ""
	if ms.Mod&tea.ModShift != 0 {
		mod += "S"
	}
	if ms.Mod&tea.ModCtrl != 0 {
		mod += "C"
	}
	if ms.Mod&tea.ModAlt != 0 {
		mod += "A"
	}
	if m.scr != nil {
		m.scr.clearMessages()
	}
	if !m.ed.mouse(button, action, mod, row, l.gridX+col) {
		m.err = "nvim: " + errLost.Error()
	}
}

// wheel — колесо над текстом прокручивает его, над деревом — листает дерево.
func (m model) wheel(ms tea.Mouse) (model, tea.Cmd) {
	if m.insert != nil {
		m.insertWheel(ms) // insert.go
		return m, nil
	}
	if m.bset != nil { // меню стоит у курсора: текст под ним не едет
		return m, nil
	}
	if m.inTree(ms.X, ms.Y) {
		if ms.Button == tea.MouseWheelUp || ms.Button == tea.MouseWheelDown {
			m = m.treeWheel(ms.Button == tea.MouseWheelUp).treeHover(ms.X, ms.Y)
		}
		return m, nil
	}
	if m.panel.field != nil {
		m.propFieldWheel(ms) // propedit.go
		return m, nil
	}
	if m.panel.win {
		m.winWheel(ms) // propwin.go
		return m, nil
	}
	if m.stamp != nil {
		m.stampWheel(ms) // berichttime.go
		return m, nil
	}
	if m.graphOn() && m.layout().inSide(ms.X) {
		if ms.Button == tea.MouseWheelUp || ms.Button == tea.MouseWheelDown {
			m.graphSideWheel(ms)
		}
		return m, nil
	}
	if m.panelOn() && m.layout().inSide(ms.X) {
		m.panelWheel(ms) // notepanel.go
		return m, nil
	}
	if t := m.shownTable(); t != nil && t.field != nil && t.field.side { // поле в панели не уезжает
		if t.field.date != nil {
			m.dateWheel(t, ms)
		}
		return m, nil
	}
	if t := m.shownTable(); t != nil && m.layout().inSide(ms.X) {
		if ms.Button == tea.MouseWheelUp || ms.Button == tea.MouseWheelDown {
			m.sideWheel(t, ms.Button == tea.MouseWheelUp)
		}
		return m, nil
	}
	if f, ok := m.panelAt(ms.X, ms.Y); ok && f == focusEditor && m.shownTable() != nil && !m.menu && !m.help {
		return m.tableWheel(ms), nil // table.go
	}
	if _, _, ok := m.sheetPlace(ms); ok { // sheettab.go
		d := map[tea.MouseButton][2]int{tea.MouseWheelUp: {0, -1}, tea.MouseWheelDown: {0, 1}, tea.MouseWheelLeft: {-1, 0}, tea.MouseWheelRight: {1, 0}}[ms.Button]
		if ms.Mod.Contains(tea.ModShift) && d[0] == 0 {
			d[0], d[1] = d[1], 0
		}
		m.shownSheet().Wheel(d[0], d[1]*3)
		return m, nil
	}
	if m.graphWheel(ms) || m.boardWheel(ms) { // graph.go, boardmouse.go
		return m, nil
	}
	l, row, col, ok := m.gridAt(ms.X, ms.Y)
	if !ok || m.notes.field != nil { // поле ввода не уезжает
		return m, nil
	}
	dir := map[tea.MouseButton]string{
		tea.MouseWheelUp: "up", tea.MouseWheelDown: "down",
		tea.MouseWheelLeft: "left", tea.MouseWheelRight: "right",
	}[ms.Button]
	if dir != "" {
		m.toNvimMouse(l, "wheel", dir, ms, row, col)
	}
	return m, nil
}

// motion — мышь двигается. Тянут границу — дерево шире или уже. Без
// нажатой кнопки зашла в другую панель — фокус туда; над деревом с фокусом
// курсор идёт за мышью. С нажатой кнопкой
// (выделяют текст) фокус не прыгает.
func (m model) motion(ms tea.Mouse) (model, tea.Cmd) {
	if m.drag {
		m.set.TreeW = dragTreeW(ms.X, m.width)
		return m, nil
	}
	if m.dragSide {
		m.set.SideW = m.layout().dragSideW(ms.X, m.width)
		return m, nil
	}
	if m.panel.drag {
		if m.panel.drag = ms.Button == tea.MouseLeft; m.panel.drag {
			m.panelDrag(ms.Y)
			return m, nil
		}
		return m, m.save() // отпустили за окном
	}
	if t := m.shownTable(); t != nil && t.drag > 0 {
		m.dragEdge(t, ms.X) // table.go
		return m, nil
	}
	if t := m.shownTable(); t != nil && t.pull != nil {
		switch { // tablepull.go
		case ms.Button != tea.MouseLeft: // отпустили за окном
			return m.pullUp(t)
		case t.pull.side:
			m.sidePullTo(t, ms)
		default:
			m.pullTo(t, ms.X)
		}
		return m, nil
	}
	if t := m.shownTable(); t != nil && t.grab && t.field == nil {
		if t.grab = ms.Button == tea.MouseLeft; t.grab { // tablerun.go
			if _, col, ok := m.tableAt(ms.X, max(min(ms.Y, tableHead+t.body(m.layout().h)), 1+tableHead)); ok && col >= 0 && col != t.col {
				t.markTo(col)
			}
			return m, nil
		}
	}
	if t := m.sideInput(); t != nil {
		m.sideInputHover(t, ms)
		return m, nil
	}
	if t := m.editing(); t != nil {
		m.dateHover(t, ms) // datefield.go
		return m, nil      // набирают в ячейке: фокус за мышью не уходит
	}
	if m.panel.field != nil {
		m.propFieldHover(ms) // propedit.go
		return m, nil
	}
	if m.panel.win {
		m.winHover(ms) // propwin.go
		return m, nil
	}
	if m.insert != nil {
		m.insertHover(ms) // insert.go
		return m, nil
	}
	if m.stamp != nil {
		m.stampHover(ms) // berichttime.go
		return m, nil
	}
	if m.bset != nil {
		return m, nil
	}
	if m.tree.press != "" && ms.Button == tea.MouseLeft { // тащат строку дерева
		return m.treeDrag(ms.X, ms.Y, ms.Mod.Contains(tea.ModAlt)), nil
	}
	if m.graph.press.on {
		m.graphMotion(ms) // graph.go
		return m, nil
	}
	if m.boardPressed() || m.boardTyping() {
		return m.boardMotion(ms) // boardmouse.go
	}
	if s := m.shownSheet(); s != nil && (s.Drag(ms.X-m.layout().editX, ms.Y-1) || s.Typing()) { // sheettab.go
		return m, nil
	}
	if m.notes.press.on {
		return m.noteDrag(ms), nil // notetablemouse.go
	}
	if m.notes.field != nil {
		return m, nil // набирают в ячейке: фокус за мышью не уходит
	}
	if m.pressed { // выделение; за краем текста — у края
		if !m.press.left(ms) {
			return m, nil
		}
		m.press.moved = true
		l := m.layout().on(m.press.half) // выделение не выходит из своей половины
		if m.link.on {                   // нажали на ссылке и потянули
			ms := m.link.ms
			m.link.on = false
			m.toNvimMouse(l, "left", "press", ms, ms.Y-1, ms.X-l.textX)
			return m, nil // подряд Neovim их не различит; место скажет следующее движение
		}
		m.toNvimMouse(l, "left", "drag", ms, ms.Y-1, ms.X-l.textX)
		return m, nil
	}
	if ms.Button != tea.MouseNone || m.format.open {
		return m, nil
	}
	if f, ok := m.panelAt(ms.X, ms.Y); ok && f != focusEditor && m.focus == focusEditor && m.selected() {
		m.hover = f // выделенное копируют, куда бы ни ушла мышь: фокус уводит только щелчок
	} else if ok && f != m.hover {
		m.focus, m.hover = f, f
		m = m.hoverTo(ms.X, true) // split.go
	} else if ok && f == focusEditor {
		m = m.hoverTo(ms.X, false)
	} else if ok && f == focusTree && ms.Y != m.mouseY {
		// Заметку открыли — фокус в редакторе, а мышь осталась над деревом.
		// Сдвинулась на другую строку — снова выбирают в дереве; дрогнула на
		// той же — набор в редакторе не сбивается.
		m.focus = focusTree
	}
	m.graphMotion(ms)
	m, over := m.boardMotion(ms)
	m.graphSideHover(ms.X, ms.Y)
	m.sideHover(ms.X, ms.Y)  // side.go
	m.panelHover(ms.X, ms.Y) // notepanel.go
	m.mouseY = ms.Y
	return m.treeHover(ms.X, ms.Y), over // tree.go
}

// pressPlace — где нажали кнопку над текстом и сдвинулась ли мышь. Клик
// открывает знаки у фрагмента под курсором, а крупный заголовок делает
// обычным: буквы уезжают из-под неподвижной мыши. Поэтому, пока она не
// сдвинулась, Neovim о ней не знает — иначе простой клик выделял бы текст
// от старого места буквы до нового.
type pressPlace struct {
	x, y, slack int // slack — на сколько клеток можно сдвинуться
	moved       bool
	half        int // в какой половине двойной вкладки
}

// left — мышь ушла с места нажатия.
func (p pressPlace) left(ms tea.Mouse) bool {
	return p.moved || ms.Y != p.y || max(ms.X-p.x, p.x-ms.X) > p.slack
}

// release — кнопку отпустили: выделение кончилось или новая ширина
// дерева запоминается.
func (m model) release(ms tea.Mouse) (model, tea.Cmd) {
	if t := m.shownTable(); t != nil && t.drag > 0 {
		return m.dropEdge(t) // table.go
	}
	if t := m.shownTable(); t != nil && t.pull != nil {
		return m.pullUp(t) // tablepull.go
	}
	if t := m.shownTable(); t != nil {
		t.grab = false
	}
	if m.tree.press != "" {
		return m.treeDrop(ms.Mod.Contains(tea.ModAlt)) // tree.go; Alt — вложить слоем
	}
	if m.graph.press.on {
		return m.graphUp() // graph.go
	}
	if m.boardPressed() {
		return m.boardUp(ms) // boardmouse.go
	}
	if s := m.shownSheet(); s != nil {
		if cmd, ok := s.Release(); ok {
			return m, cmd
		}
	}
	if m.notes.press.on {
		return m.noteUp(), nil // notetablemouse.go
	}
	if m.pressed {
		m.pressed = false
		if m.link.on {
			return m.followClick(m.layout().on(m.press.half)), nil // links.go
		}
		if !m.press.moved && !m.press.left(ms) {
			return m, nil // простой клик: курсор уже на месте
		}
		l := m.layout().on(m.press.half)
		m.toNvimMouse(l, "left", "release", ms, ms.Y-1, ms.X-l.textX)
		return m, nil
	}
	if !m.drag && !m.dragSide && !m.panel.drag {
		return m, nil
	}
	m.drag, m.dragSide, m.panel.drag = false, false, false
	return m, m.save()
}
