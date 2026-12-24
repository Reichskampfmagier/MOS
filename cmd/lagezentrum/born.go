package main

import (
	"maps"
	"os"
	"path/filepath"

	tea "charm.land/bubbletea/v2"
)

// Ctrl+Z в редакторе отменяет текст, а в только что созданном файле, где отменять
// ещё нечего, — само создание: в дереве (journal.go) или в таблице, где запись
// стала файлом (tonote.go). Фокус возвращается туда, откуда файл создали: там
// Ctrl+Shift+Z вернёт его.
//
// В файле набирали, а потом всё отменили — он остаётся: лишнее нажатие Ctrl+Z
// унесло бы и то, что ещё можно вернуть. Отменить создание можно там, где его
// создали.

// birth — где создан файл: table — в этой базе данных, "" — в дереве.
type birth struct{ table string }

// nvimUnbornMsg — Ctrl+Z, а отменять в файле path (полный путь) нечего; typed — в
// нём набирали.
type nvimUnbornMsg struct {
	path  string
	typed bool
}

func (m model) unborn(msg nvimUnbornMsg) (model, tea.Cmd) {
	p := m.relFile(msg.path)
	b, ok := m.born[p]
	if !ok || !m.open {
		return m, nil
	}
	if msg.typed {
		m.err = "to undo creation: ctrl+z in files"
		if b.table != "" {
			m.err = "to undo creation: ctrl+z in the table"
		}
		return m, nil
	}
	if b.table == "" {
		if st, err := os.Stat(filepath.Join(m.base, p)); err != nil || st.Size() > 0 {
			delete(m.born, p) // уже с текстом: файл открыли заново
			return m, nil
		}
		m.err = ""
		return m, m.runOp(func(base string) (treeOpMsg, []step, [][2]string, []string) {
			done, err := journalUncreate(base, p)
			r, moves, gone := undone(done)
			r.err, r.tree = err, true
			return r, nil, moves, gone
		})
	}
	t := m.tables[b.table]
	if t == nil { // таблицу закрыли, её истории больше нет
		delete(m.born, p)
		return m, nil
	}
	return m.tableDoAt(t, b.table, tableOp{back: true, unmake: p})
}

// bornFollow — файлы переехали или пропали. Созданный в дереве и переехавший
// отменяется уже только в дереве, по шагам.
func (m model) bornFollow(moves [][2]string, gone []string) {
	for p, b := range maps.Clone(m.born) {
		to := movedPath(p, moves)
		b.table = movedPath(b.table, moves)
		for _, g := range gone {
			if under(p, g) {
				to = ""
			}
		}
		if to == p {
			m.born[p] = b
			continue
		}
		delete(m.born, p)
		if to != "" && b.table != "" {
			m.born[to] = b
		}
	}
}
