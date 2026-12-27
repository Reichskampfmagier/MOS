package main

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/neovim/go-client/nvim"

	"magicos/internal/database"
)

// Запись правок таблицы. На экране правка видна сразу, на диск она ложится в
// фоне, по порядку (jobs): перед записью файл перечитывается, и меняется свежее
// содержимое, поэтому чужое изменение не затирается. В заметке меняются только
// строки нужного свойства.
//
// Заметка бывает открыта в Neovim: её правки сначала сохраняются, а после записи
// изменившиеся строки попадают и в буфер. Не сохранились (конфликт) — заметка не трогается.
//
// У каждой открытой базы своя история отмены, до закрытия вкладки. Хранится не
// файл целиком, а что в нём изменилось. Файл с тех пор изменили — отмена его не
// трогает; у заметки достаточно, чтобы прежним осталось само свойство.
//
// Столбец переименовали или удалили вместе со свойством в заметках — это одно
// действие над многими файлами. С какой-то заметкой не вышло — остальные
// правятся, внизу «11 of 12 notes».

// jobs — работы по порядку, одна за другой, вне Update.
type jobs struct {
	mu   sync.Mutex
	list []func()
	busy bool
}

func (j *jobs) add(f func()) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.list = append(j.list, f)
	if !j.busy {
		j.busy = true
		go j.run()
	}
}

func (j *jobs) run() {
	for {
		j.mu.Lock()
		if len(j.list) == 0 {
			j.busy = false
			j.mu.Unlock()
			return
		}
		f := j.list[0]
		j.list = j.list[1:]
		j.mu.Unlock()
		f()
	}
}

// wait — дождаться всего, что уже в очереди: выход не теряет правок. Но не
// дольше d с последнего записанного файла: столбец бывает у тысячи заметок.
func (j *jobs) wait(d time.Duration) {
	done := make(chan struct{})
	j.add(func() { close(done) })
	for {
		was := written.Load()
		select {
		case <-done:
			return
		case <-time.After(d):
			if written.Load() == was {
				return
			}
		}
	}
}

// written — сколько файлов записали таблицы.
var written atomic.Int64

var (
	errChanged   = errors.New("changed since then")
	errUnsaved   = errors.New("note is not saved")
	errBaseShut  = errors.New("base closed")
	errRowGone   = errors.New("row is gone")
	errInTheNote = errors.New("edit it in the note")
)

// textEdit — что изменилось в файле: кусок old на месте at стал new. before и
// after — отпечатки файла целиком. У свойства заметки — ещё и каким оно было и
// стало.
type textEdit struct {
	path          string
	at            int
	old, new      string
	before, after [sha256.Size]byte

	prop     string
	kind     database.Kind
	was, now database.Value
	had, has bool // свойство было и есть

	to string // свойство prop теперь зовётся так
}

// diff — чем b отличается от a.
func diff(path, a, b string) textEdit {
	i, n := 0, min(len(a), len(b))
	for i < n && a[i] == b[i] {
		i++
	}
	j := 0
	for j < n-i && a[len(a)-1-j] == b[len(b)-1-j] {
		j++
	}
	// strings.Clone — чтобы кусок не держал в памяти весь файл.
	return textEdit{path: path, at: i, old: strings.Clone(a[i : len(a)-j]), new: strings.Clone(b[i : len(b)-j]),
		before: sha256.Sum256([]byte(a)), after: sha256.Sum256([]byte(b))}
}

// back — обратная правка.
func (e textEdit) back() textEdit {
	e.old, e.new, e.before, e.after = e.new, e.old, e.after, e.before
	e.was, e.now, e.had, e.has = e.now, e.was, e.has, e.had
	if e.to != "" {
		e.prop, e.to = e.to, e.prop
	}
	return e
}

// apply — text с этой правкой. Файл уже не тот — можно, только если свойство
// заметки осталось прежним.
func (e textEdit) apply(text string) (string, error) {
	if sha256.Sum256([]byte(text)) == e.before {
		return text[:e.at] + e.new + text[e.at+len(e.old):], nil
	}
	if e.prop == "" {
		return "", errChanged
	}
	p := database.ReadProps(text)
	v, has := p.Get(e.prop)
	switch {
	case p.Err() == nil && e.to != "" && p.Has(e.prop) && !p.Has(e.to):
		return database.RenameProp(text, e.prop, e.to)
	case p.Err() != nil || e.to != "" || has != e.had || !sameValue(v, e.was):
		return "", errChanged
	case !e.has:
		return database.RemoveProp(text, e.prop)
	}
	return database.SetProp(text, e.prop, e.kind.KindFor(e.now), e.now)
}

func sameValue(a, b database.Value) bool {
	return a.Empty() && b.Empty() || slices.Equal(a, b)
}

// tableAction — одно действие в истории таблицы: правки файлов либо шаги
// журнала (переименование, корзина), либо запись, ставшая заметкой.
type tableAction struct {
	edits      []textEdit
	steps      []step
	at         time.Time // запись журнала
	undone     bool      // шаги отменены: их записи в журнале нет
	note       *madeNote // созданная заметка (tonote.go); правка тогда одна — базы
	many       bool      // первая правка — базы, остальные — её заметок: с какой-то не вышло — не беда
	view       string    // над каким видом
	key, field string    // ячейка: сюда вернётся курсор
}

// tableLog — история таблицы. Трогают её только работы (jobs).
type tableLog struct{ undo, redo []tableAction }

// follow — файлы переехали: правки в них — тоже.
func (h *tableLog) follow(moves [][2]string) {
	for _, list := range [][]tableAction{h.undo, h.redo} {
		for i := range list {
			list[i].key = movedPath(list[i].key, moves)
			for j := range list[i].edits {
				e := &list[i].edits[j]
				e.path = movedPath(e.path, moves)
			}
			if n := list[i].note; n != nil {
				to := *n
				to.path = movedPath(n.path, moves)
				list[i].note = &to
			}
		}
	}
}

// movedPath — где теперь файл p.
func movedPath(p string, moves [][2]string) string {
	for _, mv := range moves {
		if p != "" && under(p, mv[0]) {
			return mv[1] + p[len(mv[0]):]
		}
	}
	return p
}

// tableOp — действие над таблицей. Либо правка (change — самой базы, note —
// свойства заметки, бывают обе; notes — свойства from у многих, теперь оно
// зовётся to, "" — удалено), либо операция с файлом, либо отмена.
type tableOp struct {
	change func(*database.Database) error

	note, prop string
	kind       database.Kind
	value      database.Value

	notes    []string
	from, to string

	file opFunc

	make, id, ftype string // запись id становится файлом вида ftype в папке make (tonote.go)
	unmake          string // отменить создание этого файла, где бы в истории оно ни стояло (born.go)

	view        string // над каким видом: отмена его покажет
	back, again bool   // отменить, вернуть

	key, field string // над какой ячейкой
}

// tableDoneMsg — действие записано на диск (err — не вышло).
type tableDoneMsg struct {
	base       string
	t          *table
	files      treeOpMsg // что стало с файлами
	key, field string    // отмена: курсор — сюда
	view       string    // и на этот вид
	made       string    // созданная заметка: открыть её
	path, born string    // база; созданный или возвращённый файл (born.go)
	unmade     bool      // отменяли создание из редактора
	err        error
}

// partly — с какими-то заметками не вышло.
type partly struct{ done, all int }

func (p partly) Error() string { return fmt.Sprintf("%d of %d notes", p.done, p.all) }

// run — выполнить действие над базой path.
func (o tableOp) run(base, path string, h *tableLog, ed *editor, down bool) (r tableDoneMsg) {
	r.unmade = o.unmake != ""
	var last tableAction
	at := 0
	from, to := &h.undo, &h.redo
	if o.again {
		from, to = to, from
	}
	if o.back || o.again {
		if len(*from) == 0 {
			r.err = errNothingToUndo
			if o.again {
				r.err = errNothingToRedo
			}
			return r
		}
		at = len(*from) - 1
		if o.unmake != "" {
			for at >= 0 && ((*from)[at].note == nil || (*from)[at].note.gone || (*from)[at].note.path != o.unmake) {
				at--
			}
			if at < 0 {
				r.err = errNothingToUndo
				return r
			}
		}
		last = (*from)[at]
	}
	do := func(v *nvim.Nvim) (r tableDoneMsg) {
		var made tableAction
		switch {
		case o.back || o.again:
			if len(last.steps) == 0 {
				dbFiles.Lock()
				defer dbFiles.Unlock()
			}
			r, made = last.revert(base, v)
			if r.err == nil || o.unmake == "" && (errors.As(r.err, &partly{}) || errors.As(r.err, new(notLinked)) || errors.Is(r.err, errChanged) || errors.Is(r.err, errNothingToUndo)) { // это уже не отменить никогда
				*from = slices.Delete(*from, at, at+1)
			}
		case o.make != "":
			dbFiles.Lock()
			defer dbFiles.Unlock()
			r, made = o.makeNote(base, path, v)
		case o.file != nil:
			r.files = doOp(base, v, o.file)
			r.err = r.files.err
			made = tableAction{steps: r.files.steps, at: r.files.at}
		default:
			dbFiles.Lock()
			defer dbFiles.Unlock()
			made.edits, r.err = o.write(base, path, v)
			made.many, made.view = len(o.notes) > 0, o.view
		}
		h.follow(r.files.moves)
		if len(made.edits)+len(made.steps) == 0 {
			return r
		}
		if o.back || o.again {
			made.key, made.field = movedPath(last.key, r.files.moves), last.field
			made.view = last.view
			r.key, r.field, r.view = made.key, made.field, made.view
			if n := made.note; n != nil && !n.gone {
				r.key, r.born = n.path, n.path // запись снова стала заметкой
			}
			*to = append(*to, made)
			return r
		}
		made.key, made.field = movedPath(o.key, r.files.moves), o.field
		h.redo = nil
		h.undo = append(h.undo, made)
		h.undo = h.undo[max(len(h.undo)-JournalMax, 0):]
		return r
	}
	if o.note == "" && len(o.notes) == 0 && o.file == nil && o.make == "" && last.note == nil && len(last.steps) == 0 && !slices.ContainsFunc(last.edits, func(e textEdit) bool { return e.path != path }) {
		return do(nil) // только файл базы: Neovim его не открывает
	}
	r, ok := inNvim(ed, down, do)
	if !ok {
		r.err = errLost
	}
	return r
}

// write — правка: базы, заметки или обеих. Сначала готово новое содержимое
// обеих, потом они записываются.
func (o tableOp) write(base, path string, v *nvim.Nvim) ([]textEdit, error) {
	var list []textEdit
	var texts []string
	if o.change != nil {
		old, err := readIn(base, path)
		if err != nil {
			return nil, err
		}
		db, err := database.Parse(old)
		if err == nil {
			err = o.change(&db)
		}
		if err != nil {
			return nil, err
		}
		text, err := db.Format()
		if err != nil {
			return nil, err
		}
		list, texts = append(list, diff(path, old, text)), append(texts, text)
	}
	if o.note != "" {
		if err := saveNote(base, o.note, v); err != nil {
			return nil, err
		}
		old, err := readIn(base, o.note)
		if err != nil {
			return nil, err
		}
		text, err := database.SetProp(old, o.prop, o.kind, o.value)
		if err != nil {
			return nil, err
		}
		e := diff(o.note, old, text)
		e.prop, e.kind, e.now, e.has = o.prop, o.kind, o.value, true
		e.was, e.had = database.ReadProps(old).Get(o.prop)
		list, texts = append(list, e), append(texts, text)
	}
	if len(o.notes) == 0 {
		return writeAll(base, path, v, list, texts)
	}
	busy, err := busyNotes(base, v)
	if err != nil {
		return nil, err
	}
	for _, p := range o.notes {
		old, err := readIn(base, p)
		if err != nil || busy(p) {
			continue
		}
		e := textEdit{prop: o.from, to: o.to}
		text := old
		if o.to != "" {
			text, err = database.RenameProp(old, o.from, o.to)
		} else {
			e.was, e.had = database.ReadProps(old).Get(o.from)
			text, err = database.RemoveProp(old, o.from)
		}
		if err != nil {
			continue
		}
		d := diff(p, old, text)
		d.prop, d.to, d.was, d.had, d.kind = e.prop, e.to, e.was, e.had, o.kind
		list, texts = append(list, d), append(texts, text)
	}
	return writeMany(base, v, list, texts, len(o.notes))
}

// writeMany — записать базу (первая в списке), потом заметки, по нескольку
// сразу; all — сколько их должно быть.
func writeMany(base string, v *nvim.Nvim, list []textEdit, texts []string, all int) ([]textEdit, error) {
	made, err := writeAll(base, list[0].path, v, list[:1], texts[:1])
	if err != nil {
		return nil, err
	}
	ok := make([]bool, len(list))
	next := make(chan int)
	var wg sync.WaitGroup
	for range noteReaders {
		wg.Go(func() {
			for i := range next {
				ok[i] = list[i].before == list[i].after || writeIn(base, list[i].path, texts[i]) == nil
			}
		})
	}
	for i := 1; i < len(list); i++ {
		next <- i
	}
	close(next)
	wg.Wait()
	done := 0
	var names []string
	for i := 1; i < len(list); i++ {
		if ok[i] {
			done++
			if list[i].before != list[i].after {
				made = append(made, list[i])
				names = append(names, bufNames(base, list[i].path)...)
			}
		}
	}
	if v != nil && len(names) > 0 {
		v.ExecLua("lagezentrum_reread(...)", nil, names) // init.lua
	}
	if done < all {
		return made, partly{done, all}
	}
	return made, nil
}

// busyNotes — сохранить всё, что правят в Neovim; ответ — у каких заметок правки
// остались (конфликт).
func busyNotes(base string, v *nvim.Nvim) (func(p string) bool, error) {
	if v == nil {
		return func(string) bool { return false }, nil
	}
	names := []string{}
	if err := v.ExecLua(`
lagezentrum_save()
local out = {}
for _, b in ipairs(vim.api.nvim_list_bufs()) do
	if vim.api.nvim_buf_is_loaded(b) and (vim.bo[b].modified or vim.b[b].lagezentrum_conflict) then
		table.insert(out, vim.api.nvim_buf_get_name(b))
	end
end
return out`, &names); err != nil {
		return nil, err
	}
	return func(p string) bool {
		return len(names) > 0 && slices.ContainsFunc(bufNames(base, p), func(n string) bool { return slices.Contains(names, n) })
	}, nil
}

// revert — отменить действие; made — что для этого сделано: отменить его —
// значит вернуть.
func (a tableAction) revert(base string, v *nvim.Nvim) (r tableDoneMsg, made tableAction) {
	if len(a.steps) > 0 {
		r.files = doOp(base, v, func(base string) (treeOpMsg, []step, [][2]string, []string) {
			if !a.undone {
				done, err := journalTake(base, a.at)
				made = tableAction{steps: reversed(done), undone: true}
				r, moves, gone := undone(done)
				r.err = err
				return r, nil, moves, gone
			}
			var done []step
			var failed error
			for _, s := range a.steps {
				s, err := redoStep(base, s)
				if err != nil {
					failed = fmt.Errorf("cannot redo: %w", err)
					break
				}
				done = append(done, s)
			}
			r, moves, gone := redone(done)
			r.err = failed
			return r, done, moves, gone
		})
		r.err = r.files.err
		if a.undone {
			made = tableAction{steps: r.files.steps, at: r.files.at}
		}
		return r, made
	}
	if a.note != nil {
		return a.revertNote(base, v)
	}
	var list []textEdit
	var texts []string
	if a.many {
		return a.revertMany(base, v)
	}
	for _, e := range slices.Backward(a.edits) {
		e = e.back()
		if r.err = saveNote(base, e.path, v); r.err != nil {
			return r, made
		}
		old, err := readIn(base, e.path)
		if err == nil {
			var text string
			if text, err = e.apply(old); err == nil {
				d := diff(e.path, old, text)
				d.prop, d.kind, d.was, d.now, d.had, d.has = e.prop, e.kind, e.was, e.now, e.had, e.has
				list, texts = append(list, d), append(texts, text)
			}
		}
		if err != nil {
			r.err = fmt.Errorf("cannot undo: %s: %w", filepath.Base(e.path), err)
			return r, made
		}
	}
	made.edits, r.err = writeAll(base, "", v, list, texts)
	return r, made
}

// revertMany — отменить правку базы и многих заметок. База изменилась снаружи —
// ничего не трогать, заметка — пропустить её.
func (a tableAction) revertMany(base string, v *nvim.Nvim) (r tableDoneMsg, made tableAction) {
	made.many = true
	busy, err := busyNotes(base, v)
	if err != nil {
		r.err = err
		return r, made
	}
	var list []textEdit
	var texts []string
	for i, e := range a.edits {
		e = e.back()
		old, err := readIn(base, e.path)
		text := ""
		if err == nil {
			text, err = e.apply(old)
		}
		if err != nil && i == 0 {
			r.err = fmt.Errorf("cannot undo: %s: %w", filepath.Base(e.path), err)
			return r, made
		}
		if err != nil || busy(e.path) {
			continue
		}
		d := diff(e.path, old, text)
		d.prop, d.to, d.kind, d.was, d.now, d.had, d.has = e.prop, e.to, e.kind, e.was, e.now, e.had, e.has
		list, texts = append(list, d), append(texts, text)
	}
	made.edits, r.err = writeMany(base, v, list, texts, len(a.edits)-1)
	return r, made
}

// writeAll — записать новое содержимое файлов list; ответ — что записано.
func writeAll(base, db string, v *nvim.Nvim, list []textEdit, texts []string) ([]textEdit, error) {
	for i, e := range list {
		if e.before == e.after {
			continue
		}
		if err := writeIn(base, e.path, texts[i]); err != nil {
			return list[:i], err
		}
		if v != nil && e.path != db {
			v.ExecLua("lagezentrum_reread(...)", nil, bufNames(base, e.path)) // init.lua
		}
	}
	return slices.DeleteFunc(list, func(e textEdit) bool { return e.before == e.after }), nil
}

// saveNote — правки заметки p из Neovim — на диск: таблица меняет то, что в ней
// видно сейчас. Не сохранились — ошибка.
func saveNote(base, p string, v *nvim.Nvim) error {
	if v == nil {
		return nil
	}
	busy := false
	if err := v.ExecLua(saveNoteLua, &busy, bufNames(base, p)); err != nil {
		return err
	}
	if busy {
		return fmt.Errorf("%s: %w", filepath.Base(p), errUnsaved)
	}
	return nil
}

// saveNoteLua — сохранить правки; ответ — остались ли они у файла (список его
// имён).
const saveNoteLua = `
local names = ...
local bufs = {}
for _, b in ipairs(vim.api.nvim_list_bufs()) do
	if vim.api.nvim_buf_is_loaded(b) and vim.tbl_contains(names, vim.api.nvim_buf_get_name(b)) then table.insert(bufs, b) end
end
if #bufs == 0 then return false end
lagezentrum_save()
for _, b in ipairs(bufs) do
	if vim.bo[b].modified or vim.b[b].lagezentrum_conflict then return true end
end
return false`

// inBase — настоящий путь файла rel: и по ссылке он внутри базы, а база на месте
// (архив не закрыли).
func inBase(base, rel string) (string, error) {
	if !isBase(base) {
		return "", errBaseShut
	}
	p, err := basePath(base, rel)
	if err != nil {
		return "", err
	}
	if p, err = filepath.EvalSymlinks(p); errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("%s: %w", filepath.Base(rel), errGone)
	} else if err != nil {
		return "", err
	}
	return checkInside(base, p)
}

// readIn — содержимое файла rel базы.
func readIn(base, rel string) (string, error) {
	p, err := inBase(base, rel)
	if err != nil {
		return "", err
	}
	data, err := os.ReadFile(p)
	return string(data), err
}

// writeIn — новое содержимое файла rel целиком: временный файл рядом, на диск,
// потом переименованием на место. На месте всегда либо старое, либо новое.
func writeIn(base, rel, text string) error {
	p, err := inBase(base, rel)
	if err != nil {
		return err
	}
	st, err := os.Stat(p)
	if err != nil {
		return err
	}
	return replaceFile(p, text, st.Mode().Perm(), os.Rename)
}

// replaceFile — записать text во временный файл рядом с p, на диск, и только потом
// поставить на место (move).
func replaceFile(p, text string, mode os.FileMode, move func(from, to string) error) error {
	dir := filepath.Dir(p)
	tmp, err := os.CreateTemp(dir, ".lagezentrum-*~")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.WriteString(text)
	if err == nil {
		err = tmp.Chmod(mode)
	}
	keepCreated(p, tmp.Name()) // created.go
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = move(tmp.Name(), p)
	}
	if err != nil {
		return err
	}
	written.Add(1)
	if d, err := os.Open(dir); err == nil {
		d.Sync()
		d.Close()
	}
	return nil
}

// tableDo — действие над таблицей: на экране — сразу, на диске — в фоне.
func (m model) tableDo(t *table, o tableOp) (model, tea.Cmd) { return m.tableDoAt(t, m.table(), o) }

// tableDoAt — то же над базой path: она бывает и не на экране.
func (m model) tableDoAt(t *table, path string, o tableOp) (model, tea.Cmd) {
	m.err = ""
	if inArchive(path) {
		m.err = errReadOnly.Error()
		return m, nil
	}
	if o.change != nil {
		db := t.db.Clone()
		if err := o.change(&db); err != nil {
			m.err = err.Error()
			return m, nil
		}
		t.db = db
	}
	if o.note != "" {
		i := slices.IndexFunc(t.notes, func(n database.Note) bool { return n.Path == o.note })
		if i < 0 {
			m.err = errRowGone.Error()
			return m, nil
		}
		t.notes = slices.Clone(t.notes)
		t.notes[i].Props = t.notes[i].Props.With(o.prop, o.value)
	}
	if len(o.notes) > 0 {
		in := map[string]bool{}
		for _, p := range o.notes {
			in[p] = true
		}
		t.notes = slices.Clone(t.notes)
		for i, n := range t.notes {
			if in[n.Path] {
				t.notes[i].Props = n.Props.Rename(o.from, o.to)
			}
		}
	}
	if o.change != nil || o.note != "" {
		t.build()
	}
	t.pending++
	t.edits++
	base, ed, down := m.base, m.ed, m.nvimDown
	ch := make(chan tableDoneMsg, 1)
	m.jobs.add(func() {
		r := o.run(base, path, &t.log, ed, down)
		r.base, r.path, r.t = base, path, t
		ch <- r
	})
	return m, func() tea.Msg { return <-ch }
}

// tableDone — действие записано. Не вышло — на экран возвращается то, что на
// диске.
func (m model) tableDone(msg tableDoneMsg) (model, tea.Cmd) {
	t := msg.t
	t.pending--
	t.dirty = true // на диске не то, что прочитано: сверить, даже если файл снова стал прежним
	if t.pending == 0 {
		t.making = ""
	}
	if !m.open || msg.base != m.base {
		return m, nil
	}
	var cmd tea.Cmd
	if f := msg.files; len(f.moves)+len(f.gone)+len(f.steps) > 0 || f.cursor != "" || msg.made != "" {
		f.cursor = "" // курсор дерева — только если он был на этом файле
		if p := movedPath(m.tree.cur, f.moves); p != m.tree.cur {
			f.cursor = p
		}
		t.follow(f.moves)
		t.notes = slices.DeleteFunc(slices.Clone(t.notes), func(n database.Note) bool { return slices.Contains(f.gone, n.Path) })
		m, cmd = m.opDone(f)
		t.build()
	}
	if msg.err != nil {
		m.err = safeName(msg.err.Error())
	}
	if msg.born != "" {
		m.born[msg.born] = birth{table: msg.path}
	}
	if msg.unmade && msg.err == nil && m.shownTable() != t && m.tables[msg.path] == t { // откуда создавали, туда и вернуться
		m = m.openTab(m.tabAt(msg.path))
	}
	if msg.made != "" && m.shownTable() == t && m.ed != nil && !m.nvimDown {
		m = m.openNew(msg.made)
		m.ed.lua(toEndLua, msg.made)
		return m, tea.Batch(cmd, m.saveTree())
	}
	if msg.view != "" {
		t.name = msg.view // отменили не то, что видно, — показать, как прочитается
	}
	if msg.key != "" {
		t.key = msg.key
		if c := t.column(msg.field); c >= 0 {
			t.col = c
		}
	}
	if t.pending > 0 {
		return m, cmd
	}
	m, read := m.readShown()
	return m, tea.Batch(cmd, read)
}

// follow — файлы переехали: заметки таблицы, курсор и поле — следом.
func (t *table) follow(moves [][2]string) {
	if len(moves) == 0 {
		return
	}
	t.notes = slices.Clone(t.notes)
	for i := range t.notes {
		t.notes[i].Path = movedPath(t.notes[i].Path, moves)
	}
	if db := t.db.Clone(); db.Follow(moves) { // в файле — то же самое (follow.go)
		t.db = db
	}
	t.key = movedPath(t.key, moves)
	for i := range t.keep {
		t.keep[i] = movedPath(t.keep[i], moves)
	}
	if t.field != nil {
		t.field.key = movedPath(t.field.key, moves)
	}
}
