package main

import (
	"fmt"
	"math"
	"path/filepath"
	"strings"

	tea "charm.land/bubbletea/v2"

	"mos/internal/board"
	"mos/internal/theme"
)

// Клавиши доски, её подсказки и подписи в нижней линии.

// boardKey — клавиша над доской; ok — она была для неё.
func (m model) boardKey(msg tea.KeyPressMsg, k string) (_ model, _ tea.Cmd, ok bool) {
	b := m.shownBoard()
	if b == nil || !b.ready || b.err != "" || m.help {
		return m, nil, false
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
	default:
		return m, nil, false
	}
	return m, nil, true
}

// mouseOn — где мышь на картинке; не над доской — середина.
func (b *boardTab) mouseOn(f boardFrame) board.Vec {
	w, h := f.size()
	if b.mouse == (board.Vec{}) {
		return board.Vec{X: w / 2, Y: h / 2}
	}
	return b.mouse
}

func (m model) boardHints() []theme.KeyHint {
	return []theme.KeyHint{{Key: "+/−", Do: "zoom"}}
}

// boardItems — подписи нижней линии: файл, режим, сколько карточек, масштаб.
func (m model) boardItems(st theme.Styles) []string {
	item := func(s string) string { return " " + st.Row.Render(s) + " " }
	left := []string{item(safeName(strings.TrimPrefix(filepath.Clean(m.board()), ArchiveDir+"/")))}
	if m.archived() {
		left = append(left, item("archive"))
	}
	if b := m.shownBoard(); b != nil && b.ready && b.err == "" {
		left = append(left, item(modeName(m.write())), item(countOf(len(b.data.Cards), "card")), item(fmt.Sprintf("%d %%", int(math.Round(b.view.Zoom*100)))))
	}
	return left
}
