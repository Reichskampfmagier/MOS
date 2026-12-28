package main

import (
	tea "charm.land/bubbletea/v2"

	"mos/internal/board"
)

// Мышь над доской. Колесо меняет масштаб к месту под мышью, поле тянут за пустое место.

// boardPress — кнопку нажали над доской.
type boardPress struct {
	on, moved bool
	x, y      int // где мышь была в прошлый раз
}

// boardPoint — мышь x, y на картинке доски, в пикселях; ok — она над доской.
func (m model) boardPoint(x, y int) (at board.Vec, ok bool) {
	p, a := m.boardSeen()
	at = board.Vec{X: (float64(x-a.x) + 0.5) * float64(m.cw), Y: (float64(y) - 0.5) * float64(m.ch)}
	b := m.boards[p]
	return at, b != nil && b.ready && b.err == "" && !m.menu && !m.help && m.cw > 0 && m.ch > 0 &&
		x >= a.x && x < a.x+a.w && y >= 1 && y <= a.h && !m.layout().inSide(x)
}

// boardDown — левую кнопку нажали.
func (m model) boardDown(ms tea.Mouse) (_ model, _ tea.Cmd, ok bool) {
	_, ok = m.boardPoint(ms.X, ms.Y)
	if !ok {
		return m, nil, false
	}
	b := m.boardUnder()
	b.press = boardPress{on: true, x: ms.X, y: ms.Y}
	return m, nil, true
}

// boardUnder — доска на экране; nil — её нет.
func (m model) boardUnder() *boardTab {
	p, _ := m.boardSeen()
	return m.boards[p]
}

// boardPressed — кнопку держат над доской.
func (m model) boardPressed() bool {
	b := m.boardUnder()
	return b != nil && b.press.on
}

// boardMotion — мышь двинулась.
func (m model) boardMotion(ms tea.Mouse) (model, tea.Cmd) {
	b := m.boardUnder()
	if b == nil {
		return m, nil
	}
	at, over := m.boardPoint(ms.X, ms.Y)
	if b.mouse = at; !over {
		b.mouse = board.Vec{}
	}
	p := &b.press
	if !p.on {
		return m, nil
	}
	if ms.Button != tea.MouseLeft { // отпустили за окном
		return m.boardUp(ms)
	}
	dx, dy := ms.X-p.x, ms.Y-p.y
	if dx == 0 && dy == 0 {
		return m, nil
	}
	if f, ok := m.boardFrameNow(); ok {
		b.pan(f, float64(dx*m.cw), float64(dy*m.ch))
	}
	p.moved, p.x, p.y = true, ms.X, ms.Y
	return m, nil
}

// boardUp — кнопку отпустили.
func (m model) boardUp(ms tea.Mouse) (model, tea.Cmd) {
	b := m.boardUnder()
	b.press = boardPress{}
	return m, nil
}

// boardWheel — колесо: место под мышью не двигается.
func (m model) boardWheel(ms tea.Mouse) bool {
	at, ok := m.boardPoint(ms.X, ms.Y)
	if !ok {
		return false
	}
	by := map[tea.MouseButton]float64{tea.MouseWheelUp: BoardZoom, tea.MouseWheelDown: 1 / BoardZoom}[ms.Button]
	if f, ok := m.boardFrameNow(); ok && by > 0 {
		m.boardUnder().zoom(f, by, at)
	}
	return true
}
