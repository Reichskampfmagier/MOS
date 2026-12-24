package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/neovim/go-client/nvim"

	"magicos/internal/database"
)

// Запись становится заметкой: Enter на её имени. Значения переходят в свойства
// файла, запись уходит из базы — для отмены это одно действие (tableAction.note).
//
// Сначала появляется файл, потом уходит запись; при отмене — сначала запись,
// потом уходит файл. Прервалось посередине — есть и то и другое, но ничего не
// потеряно. В заметке с тех пор что-то написали — отмена её не трогает.
//
// Папка — из new files, вид файла (заметка, board, суперфайл) — из file type;
// спрашивать каждый раз (ask) — списком под строкой. Источник один — папка ясна
// и так.

// madeNote — созданная заметка: где и с каким текстом. gone — создание
// отменено.
type madeNote struct {
	path, text string
	gone       bool
}

// Вопросы о новом файле (cellField.ask).
const (
	askWhere = "where"
	askType  = "type"
)

// makeNote — Enter на имени записи key. folder и kind — где и какой файл; "" —
// ещё не выбрано: берётся из настроек базы, там ask — списком под строкой.
func (m model) makeNote(t *table, key, folder, kind string) (model, tea.Cmd) {
	id := strings.TrimPrefix(key, "#")
	ask := func(what string, list []string) (model, tea.Cmd) {
		cmd := m.openCell(t, &cellField{key: key, name: database.FileName, pick: true, ask: what, folder: folder, all: list})
		return m, cmd
	}
	if folder == "" {
		list := t.db.NewFolders()
		if len(list) > 1 {
			return ask(askWhere, list)
		}
		folder = strings.Join(list, "")
	}
	if kind == "" {
		kind = t.db.NewType
	}
	if kind == "" {
		if _, _, err := t.db.ToNote(id, folder, newTypes()[0]); err != nil { // никакой не вышел бы — нечего и спрашивать
			m.err = safeName(err.Error())
			return m, nil
		}
		return ask(askType, newTypes())
	}
	return m.makeNoteIn(t, id, folder, kind)
}

// makeNoteIn — создать файл записи id в папке folder. Не вышло бы — ошибка
// сразу, запись как была.
func (m model) makeNoteIn(t *table, id, folder, kind string) (model, tea.Cmd) {
	file, text, err := t.db.ToNote(id, folder, kind)
	if err == nil {
		if _, serr := os.Lstat(filepath.Join(m.base, file)); serr == nil {
			err = fmt.Errorf("%s: %w", filepath.Base(file), errExists)
		}
	}
	if err != nil {
		m.err = safeName(err.Error())
		return m, nil
	}
	now := time.Now()
	t.notes = append(slices.Clone(t.notes), database.Note{Path: file, Props: database.ReadProps(text), Created: now, Changed: now})
	t.keep = append(t.keep, file)
	key := t.key
	t.key, t.making = file, file
	m, cmd := m.tableDo(t, tableOp{key: key, field: database.FileName, make: folder, id: id, ftype: kind,
		change: func(db *database.Database) error { return db.RemoveRecord(id) }})
	return m, cmd
}

// makeNote — то же на диске, по свежему содержимому базы path.
func (o tableOp) makeNote(base, path string, v *nvim.Nvim) (r tableDoneMsg, made tableAction) {
	r.files = doOp(base, v, func(base string) (msg treeOpMsg, _ []step, _ [][2]string, _ []string) {
		old, err := readIn(base, path)
		var db database.Database
		if err == nil {
			db, err = database.Parse(old)
		}
		var n madeNote
		if err == nil {
			n.path, n.text, err = db.ToNote(o.id, o.make, o.ftype)
		}
		if err == nil {
			err = o.change(&db)
		}
		var text string
		if err == nil {
			text, err = db.Format()
		}
		if err == nil {
			err = n.swap(base, path, old, text)
		}
		if err != nil {
			msg.err = err
			return
		}
		r.made, r.born = n.path, n.path
		made = tableAction{edits: []textEdit{diff(path, old, text)}, note: &n}
		return
	})
	r.err = r.files.err
	return r, made
}

// swap — создать заметку, и вместо old в базе path — text. База не записалась —
// заметки нет.
func (n madeNote) swap(base, path, old, text string) error {
	if err := createNote(base, n.path, n.text); err != nil {
		return err
	}
	if err := writeIn(base, path, text); err != nil {
		n.remove(base)
		return err
	}
	return nil
}

func (n madeNote) remove(base string) error {
	p, err := basePath(base, n.path)
	if err != nil {
		return err
	}
	return os.Remove(p)
}

// untouched — заметка такая, какой её создали: удалить её — ничего не потерять.
func (n madeNote) untouched(base string) bool {
	text, err := readIn(base, n.path)
	// Набранное в пустом файле стёрли — Neovim оставил пустую строку.
	return err == nil && (text == n.text || n.text == "" && text == "\n") && !hasLayers(base, n.path)
}

// revertNote — отменить создание заметки или вернуть отменённое.
func (a tableAction) revertNote(base string, v *nvim.Nvim) (r tableDoneMsg, made tableAction) {
	n := *a.note
	if !n.gone {
		if r.err = saveNote(base, n.path, v); r.err != nil {
			return r, made
		}
	}
	r.files = doOp(base, v, func(base string) (msg treeOpMsg, _ []step, _ [][2]string, gone []string) {
		e := a.edits[0].back()
		old, err := readIn(base, e.path)
		var text string
		if err == nil {
			text, err = e.apply(old)
		}
		name := e.path
		switch {
		case err != nil:
		case n.gone:
			err = n.swap(base, e.path, old, text)
		case !n.untouched(base):
			err, name = errChanged, n.path
		default:
			if err = writeIn(base, e.path, text); err == nil {
				if err = n.remove(base); err != nil {
					writeIn(base, e.path, old)
				} else {
					gone = []string{n.path}
				}
			}
		}
		if err != nil {
			msg.err = fmt.Errorf("cannot undo: %s: %w", filepath.Base(name), err)
			return
		}
		n.gone = !n.gone
		made = tableAction{edits: []textEdit{diff(e.path, old, text)}, note: &n}
		return
	})
	r.err = r.files.err
	return r, made
}

// createNote — новый файл rel с текстом text: сразу целиком; там что-то есть —
// отказ.
func createNote(base, rel, text string) error {
	if !isBase(base) {
		return errBaseShut
	}
	if st, err := os.Stat(filepath.Join(base, filepath.Dir(rel))); err != nil || !st.IsDir() {
		return fmt.Errorf("%s: %w", filepath.Dir(rel), errGone)
	}
	p, err := basePath(base, rel)
	if err != nil {
		return err
	}
	if hasLayers(base, rel) {
		return fmt.Errorf("%s: %w", filepath.Base(rel)+LayersExt, errExists)
	}
	return replaceFile(p, text, 0o600, moveNoReplace)
}

// toEndLua — курсор на последнюю строку заметки, под свойства: в начале файла
// первая же буква сломала бы их.
const toEndLua = `
local p = ...
if vim.api.nvim_buf_get_name(0):sub(-#p) == p then
	vim.api.nvim_win_set_cursor(0, {vim.api.nvim_buf_line_count(0), 0})
	vim.rpcnotify(0, 'lagezentrum', 'cursor', vim.fn.line('.'), vim.fn.charcol('.'))
end`
