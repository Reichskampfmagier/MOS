package main

import (
	"cmp"
	"slices"
	"time"

	tea "charm.land/bubbletea/v2"

	"mos/internal/theme"
)

// Архив в дереве: второй его вид, с теми же папками и клавишами. Переключают
// Ctrl+Alt+←→ и щелчок по подписи над деревом. Карты дерева у видов общие — пути
// архива начинаются с ArchiveDir; свои у каждого только корень, курсор и прокрутка.
//
//   - Ctrl+E (в дереве файлов) — «archive?», убрать в архив;
//   - F (в архиве) — «restore?», вернуть туда, где файл был;
//   - X (в архиве) — «delete forever?», удалить насовсем.
//
// Файл из архива открывается только для чтения.

// treeAsk — о чём вопрос у строки дерева.
type treeAsk struct {
	key  string // клавиша, которая его задала: второй раз она ничего не меняет
	do   string // подсказка у Enter
	one  string // вопрос об одном
	many string // и о нескольких
}

var (
	askTrash   = treeAsk{"x", "delete", "delete?", "delete %d?"}
	askArchive = treeAsk{"ctrl+e", "archive", "archive?", "archive %d?"}
	askRestore = treeAsk{"f", "restore", "restore?", "restore %d?"}
	askForever = treeAsk{"x", "delete forever", "delete forever?", "delete %d forever?"}
)

// treePlace — где был курсор в виде, который сейчас не открыт.
type treePlace struct {
	cur string
	top int
}

// arch — открыт архив.
func (t *treeState) arch() bool { return t.root != "" }

// showArchive — показать архив (on) или файлы базы.
func (m model) showArchive(on bool) (model, tea.Cmd) {
	t := &m.tree
	if t.kids == nil || on == t.arch() || t.field != nil {
		return m, nil
	}
	was := treePlace{t.cur, t.top}
	t.cur, t.top, t.away = t.away.cur, t.away.top, was
	t.root = ""
	if on {
		t.root = ArchiveDir
	}
	t.create, t.menu, t.confirm, t.pend = false, false, "", nil
	t.cut, t.marked, t.anchor, t.press, t.crow = nil, nil, "", "", ""
	t.build()
	t.scroll(m.layout().h)
	m.syncWatch()
	return m, m.readShownTree()
}

// readShownTree — перечитать открытый вид: корень и раскрытые папки.
func (m model) readShownTree() tea.Cmd {
	dirs := []string{m.tree.root}
	for d := range m.tree.open {
		if inArchive(d) == m.tree.arch() {
			dirs = append(dirs, d)
		}
	}
	return readTree(m.base, dirs...)
}

// archived — открытый файл, таблица, лист или доска лежит в архиве.
func (m model) archived() bool {
	return inArchive(cmp.Or(m.table(), m.sheet(), m.doc())) && !m.graphOn()
}

// write — открытое можно править: режим write, и это не архив.
func (m model) write() bool { return m.set.Write && !m.archived() }

// notInArchive — чего в архиве нет: создать, переименовать, перенести, убрать в архив.
var notInArchive = map[string]bool{"ctrl+a": true, "ctrl+n": true, "ctrl+x": true, "ctrl+v": true, "ctrl+e": true}

// neighbour — строка дерева рядом с курсором, которая останется, когда paths уйдут.
func (t *treeState) neighbour(paths []string) string {
	i := t.index()
	if i < 0 {
		return ""
	}
	stays := func(r treeRow) bool {
		return !slices.ContainsFunc(paths, func(p string) bool { return goesWith(r.path, p) })
	}
	if j := slices.IndexFunc(t.rows[i:], stays); j >= 0 {
		return t.rows[i+j].path
	}
	for _, r := range slices.Backward(t.rows[:i]) {
		if stays(r) {
			return r.path
		}
	}
	return ""
}

// answer — на вопрос ответили Enter.
func (m model) answer(ask treeAsk, paths []string) (model, tea.Cmd) {
	r := treeOpMsg{cursor: m.tree.neighbour(paths)}
	switch ask {
	case askArchive:
		for p := range m.conflicts { // правок в файле ещё нет, и вкладка закрылась бы с ними
			if slices.ContainsFunc(paths, func(q string) bool { return goesWith(p, q) }) {
				m.err = safeName(p) + ": changed on disk"
				return m, nil
			}
		}
		return m.stepsOp(archiveItem, paths, r)
	case askRestore:
		return m.stepsOp(restoreArchived, paths, r)
	case askForever: // в журнал не пишется: отменить нельзя
		return m.eachOp(paths, func(base, p string) ([]step, [][2]string, []string, error) {
			gone, err := deleteForever(base, p)
			return nil, nil, gone, err
		}, r)
	}
	return m.trashOp(paths, r)
}

// stepsOp — do над каждым из paths; что переехало и пропало, видно по его шагам.
func (m model) stepsOp(do func(base, p string) ([]step, error), paths []string, r treeOpMsg) (model, tea.Cmd) {
	return m.eachOp(paths, func(base, p string) ([]step, [][2]string, []string, error) {
		steps, err := do(base, p)
		_, moves, gone := redone(steps)
		return steps, moves, gone, err
	}, r)
}

// outOfArchive — переезды внутри базы, без отправки в архив и возврата: ссылки и
// источники баз данных за архивом не идут.
func outOfArchive(moves [][2]string) [][2]string {
	return slices.DeleteFunc(slices.Clone(moves), func(mv [2]string) bool { return inArchive(mv[0]) || inArchive(mv[1]) })
}

// returned — куда в базе вернулось то, что было в архиве.
func returned(moves [][2]string) []string {
	var out []string
	for _, mv := range moves {
		if inArchive(mv[0]) && !inArchive(mv[1]) {
			out = append(out, mv[1])
		}
	}
	return out
}

// ——— Вид ———

// Подписи над деревом: файлы базы и архив.
const (
	filesName   = "files"
	archiveName = "archive"
)

// treeNames — подписи над деревом и где каждая. Не влезают в room — только открытая.
func (m model) treeNames(st theme.Styles, room int) (string, []viewSpan) {
	names, open := []string{filesName, archiveName}, filesName
	if m.tree.arch() {
		open = archiveName
	}
	if 1+len(filesName)+len(archiveName)+4 > room {
		names = []string{open}
	}
	return nameRow(st, names, open, m.focus == focusTree) // siderow.go
}

// treeNameAt — подпись под мышью.
func (m model) treeNameAt(x, y int) (string, bool) {
	l := m.layout()
	if y != 0 || !l.tree || l.small || m.menu || m.help {
		return "", false
	}
	_, spans := m.treeNames(m.st, l.treeW)
	return nameAt(spans, x-1)
}

// archivedAt — подпись под архивом: когда убран файл под курсором.
func (t *treeState) archivedAt(now time.Time) string {
	i := t.index()
	if !t.arch() || i < 0 {
		return ""
	}
	s, ok := t.shelf.of(t.rows[i].path)
	if !ok {
		return ""
	}
	return "archived " + factTime(s.At, now)
}

// archiveHints — подсказки архива.
func archiveHints() []theme.KeyHint {
	return []theme.KeyHint{{Key: "↑↓", Do: "move"}, {Key: "←→", Do: "fold"}, {Key: "space", Do: "select"},
		{Key: "enter", Do: "read"}, {Key: "f", Do: "restore"}, {Key: "x", Do: "delete forever"},
		{Key: "ctrl+z", Do: "undo"}, {Key: "ctrl+shift+z", Do: "redo"}, {Key: "ctrl+s", Do: "sort"},
		{Key: "ctrl+alt+←→", Do: "files"}}
}
