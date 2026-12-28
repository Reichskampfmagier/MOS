package main

import (
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"

	"mos/internal/board"
)

// Файл доски: сверху — свойства между ---, как у заметки, ниже — JSON (internal/board).

// boardReadMsg — доска прочитана.
type boardReadMsg struct {
	base, path string
	b          *boardTab
	text, head string
	data       *board.Board
	err        error
}

// parseBoard — свойства и карточки файла text.
func parseBoard(text string) (head string, b *board.Board, err error) {
	n := propsEnd(text)
	b, err = board.Parse(text[n:])
	return text[:n], b, err
}

// readBoard — прочитать доску path; она уже читается — ещё раз потом.
func (m model) readBoard(path string) tea.Cmd {
	b := m.boards[path]
	if b == nil {
		return nil
	}
	if b.busy {
		b.again = true
		return nil
	}
	b.busy, b.again = true, false
	base := m.base
	return func() tea.Msg {
		msg := boardReadMsg{base: base, path: path, b: b}
		data, err := os.ReadFile(filepath.Join(base, path))
		msg.text, msg.err = string(data), err
		if err == nil {
			msg.head, msg.data, msg.err = parseBoard(msg.text)
		}
		return msg
	}
}

// boardRead — доска прочитана: на экран.
func (m model) boardRead(msg boardReadMsg) (model, tea.Cmd) {
	b := msg.b
	b.busy = false
	if !m.open || msg.base != m.base || m.boards[msg.path] != b {
		return m, nil
	}
	switch {
	case msg.err != nil:
		b.ready, b.err, b.text = true, safeName(msg.err.Error()), msg.text
		b.touch()
	case !b.ready || b.err != "" || b.text != msg.text:
		b.take(msg.text, msg.head, msg.data)
	}
	if b.again {
		return m, m.readBoard(msg.path)
	}
	return m, nil
}

// take — на доске теперь это.
func (b *boardTab) take(text, head string, data *board.Board) {
	b.ready, b.err, b.text, b.head, b.data = true, "", text, head, data
	b.touch()
}

// cardLink — ссылка [[имя]] в тексте карточки: знаки [from, to) вместе со скобками.
type cardLink struct {
	from, to int
	target   string // имя#заголовок
}

// cardLinks — ссылки в тексте карточки. Он показывается буквально: кода в нём не бывает.
func cardLinks(text string) []cardLink {
	var out []cardLink
	for _, f := range wikiRe.FindAllStringIndex(text, -1) {
		from := utf8.RuneCountInString(text[:f[0]])
		target, _, _ := strings.Cut(text[f[0]+2:f[1]-2], "|")
		out = append(out, cardLink{from, from + utf8.RuneCountInString(text[f[0]:f[1]]), target})
	}
	return out
}
