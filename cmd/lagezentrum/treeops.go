package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/neovim/go-client/nvim"

	"mos/internal/sheet"
	"mos/internal/theme"
)

// Операции в дереве — как в ex:
//   - Ctrl+A — меню создания (типы файлов, icons.go, и папка), имя — полем прямо в дереве;
//   - Ctrl+N — переименовать (поле на месте строки);
//   - X — удалить: у строки «delete?», подтверждает Enter;
//   - Ctrl+E — убрать в архив (archiveview.go);
//   - Ctrl+X, Ctrl+V — вырезать и вставить (перенос); мышью — перетащить;
//   - Space — выделить: удаление и перенос берут всё выделенное (select.go);
//   - Ctrl+Z — отменить, Ctrl+Shift+Z — вернуть отменённое.
//
// Сочетания работают и из редактора: фокус переходит на дерево. X — буква, она
// удаляет, только когда фокус на дереве.
//
// Каждое действие — запись журнала (journal.go), удалённое — в корзине
// базы (trash.go). Новое место — папка под курсором, а если курсор на
// файле — папка этого файла.
//
// Открытый в Neovim файл идёт за операцией: переименовали или перенесли —
// буфер получает новое имя, удалили — буфер закрывается. Поэтому операция
// выполняется в очереди запросов Neovim: сначала сохраняются правки, потом
// меняется диск, потом буферы — автосохранение не запишет старый путь.

// field — поле имени в дереве: новая заметка, новая папка или новое имя.
type field struct {
	what   string // тип файла (icons.go), "folder" или "rename"
	dir    string // папка, где имя (от корня базы; "" — корень)
	old    string // переименование: прежний путь
	ext    string // окончание, которое не показывается и дописывается само («.md»)
	text   []rune
	pos    int
	picked time.Time
}

// createItems — пункты меню создания: все типы файлов и папка.
var createItems = func() []sortItem {
	var out []sortItem
	for _, t := range fileTypes {
		out = append(out, sortItem{t.letter, t.name, t.name})
	}
	return append(out, sortItem{"f", "folder", "folder"})
}()

// treeOpMsg — операция выполнена.
type treeOpMsg struct {
	err    error
	cursor string      // курсор — сюда ("" — не трогать)
	open   string      // открыть в редакторе (от корня базы)
	expand string      // раскрыть папку
	moves  [][2]string // что переехало (от корня базы): вкладки идут следом
	gone   []string    // что пропало: вкладки закрываются
	kept   [][2]string // что из этого цело — в корзине или архиве: свои настройки идут за ним
	steps  []step      // что записано в журнал и когда (отмена таблицы)
	at     time.Time
	made   []string // созданные файлы (born.go)
	tree   bool     // фокус — на дерево
	link   *visit   // файл создан по ссылке: открыть его, в новой вкладке — newTab (links.go)
	newTab bool
}

// opsKey — клавиши операций; ok — клавиша была для них.
func (m model) opsKey(msg tea.KeyPressMsg, k string) (model, tea.Cmd, bool) {
	t := &m.tree
	switch {
	case t.field != nil:
		mm, cmd := m.fieldKey(msg, k)
		return mm, cmd, true
	case t.create:
		mm, cmd := m.createKey(k)
		return mm, cmd, true
	case t.confirm != "":
		if k == t.asked.key {
			return m, nil, true // повторное нажатие ничего не меняет
		}
		paths := t.pend
		t.confirm, t.pend = "", nil
		if k == "enter" {
			mm, cmd := m.answer(t.asked, paths) // archiveview.go
			return mm, cmd, true
		}
		return m, nil, true // любая другая клавиша только снимает вопрос (как в ex)
	}
	i := t.index()
	cur := treeRow{}
	if i >= 0 {
		cur = t.rows[i]
	}
	if t.arch() && notInArchive[k] {
		return m, nil, true
	}
	switch k {
	case "ctrl+a":
		t.create, t.sel = true, 0
	case "ctrl+n":
		if i < 0 {
			return m, nil, true
		}
		name := cur.e.name
		ext := ""
		if cur.e.kind == kindNote {
			ext = ".md"
			name = name[:len(name)-len(ext)]
		}
		m.err = ""
		t.field = &field{what: "rename", dir: parentOf(cur.path), old: cur.path, ext: ext,
			text: []rune(name), pos: len([]rune(name)), picked: time.Now()}
		return m, m.startTick(), true
	case "x":
		if t.arch() {
			t.askAbout(i, askForever) // select.go
		} else {
			t.askAbout(i, askTrash)
		}
	case "ctrl+e":
		t.askAbout(i, askArchive)
	case "f":
		if !t.arch() {
			return m, nil, false
		}
		t.askAbout(i, askRestore)
	case "ctrl+x":
		t.cut = t.targets(i)
	case "ctrl+v":
		if len(t.cut) == 0 {
			// В дереве ничего не вырезано — вставляют текст, а мышь просто
			// осталась над деревом.
			if m.note() && m.write() && !m.inConflict() {
				m.focus = focusEditor
				mm, cmd := m.textKey(msg, k)
				return mm, cmd, true
			}
			return m, nil, true
		}
		from := t.cut
		t.cut = nil
		mm, cmd := m.moveOp(from, m.targetDir(i))
		return mm, cmd, true
	case "ctrl+z":
		mm, cmd := m.undoOp()
		return mm, cmd, true
	case "ctrl+shift+z":
		mm, cmd := m.redoOp()
		return mm, cmd, true
	case "esc", "backspace":
		switch { // по одному: сначала вырезанное, потом выделение
		case len(t.cut) > 0:
			t.cut = nil
		case len(t.marked) > 0:
			t.marked, t.anchor = nil, ""
		default:
			return m, nil, false
		}
	default:
		ok := t.selectKey(k, i) // select.go
		return m, nil, ok
	}
	return m, nil, true
}

// parentOf — папка пути от корня базы ("" — корень).
func parentOf(p string) string {
	if d := filepath.Dir(p); d != "." {
		return d
	}
	return ""
}

// targetDir — куда класть новое: папка под курсором (строка i) или папка
// файла под курсором; строк нет — корень.
func (m model) targetDir(i int) string {
	if i < 0 || i >= len(m.tree.rows) {
		return ""
	}
	r := m.tree.rows[i]
	if r.e.dir {
		return r.path
	}
	if r.layer { // на слое — в папку родителя, не в папку-спутник
		return parentOf(layerParent(r.path))
	}
	return parentOf(r.path)
}

// createKey — клавиша при открытом меню создания.
func (m model) createKey(k string) (model, tea.Cmd) {
	t := &m.tree
	what := ""
	switch k {
	case "esc", "backspace":
		t.create = false
		return m, nil
	case "up":
		t.sel = max(t.sel-1, 0)
	case "down":
		t.sel = min(t.sel+1, len(createItems)-1)
	case "enter", "space":
		what = createItems[t.sel].key
	default:
		for _, it := range createItems {
			if k == it.letter {
				what = it.key
			}
		}
	}
	if what == "" {
		return m, nil
	}
	t.create = false
	if ft, _ := typeNamed(what); ft.kind == kindPass { // уже есть — сразу слово, а не поле имени
		if p := t.passbase(); p != "" { // passbase.go
			m.err = onePass(p).Error()
			return m, nil
		}
	}
	dir := m.targetDir(t.index())
	m.err = ""
	ft, _ := typeNamed(what) // у папки окончания нет
	t.field = &field{what: what, dir: dir, ext: ft.ext, picked: time.Now()}
	var cmd tea.Cmd
	if dir != "" && !t.open[dir] { // новое — видно внутри раскрытой папки
		m, cmd = m.fold(dir, true)
	}
	return m, tea.Batch(cmd, m.startTick())
}

// fieldKey — клавиша в поле имени: буквы — просто буквы; Enter — готово,
// Esc — отмена.
func (m model) fieldKey(msg tea.KeyPressMsg, k string) (model, tea.Cmd) {
	f := m.tree.field
	text, pos, ok := theme.EditCaret(msg, f.text, f.pos, maxName)
	if ok {
		f.text, f.pos, f.picked = text, pos, time.Now()
		return m, nil
	}
	switch k {
	case "esc":
		m.tree.field = nil
	case "enter":
		name := strings.TrimSpace(string(f.text))
		if name != "" && !strings.HasSuffix(strings.ToLower(name), f.ext) {
			name += f.ext
		}
		if f.what == "rename" {
			if name == "" || name == filepath.Base(f.old) {
				m.tree.field = nil // пустое или то же имя — ничего (как в ex)
				return m, nil
			}
		}
		if err := checkName(name); err != nil {
			m.err = err.Error()
			return m, nil
		}
		m.tree.field = nil
		to := filepath.Join(f.dir, name)
		switch f.what {
		case "rename":
			return m, m.runOp(func(base string) (treeOpMsg, []step, [][2]string, []string) {
				steps, moves, err := moveWithLayers(base, f.old, to) // слои — следом (layers.go)
				if err != nil {
					return treeOpMsg{err: err}, nil, nil, nil
				}
				return treeOpMsg{cursor: to}, steps, moves, nil
			})
		default:
			dir := f.what == "folder"
			return m, m.runOp(func(base string) (treeOpMsg, []step, [][2]string, []string) {
				if err := createIn(base, to, dir); err != nil {
					return treeOpMsg{err: err}, nil, nil, nil
				}
				r := treeOpMsg{cursor: to}
				if !dir {
					r.open, r.made = to, []string{to}
				}
				return r, []step{{Op: opCreate, To: to, Dir: dir}}, nil, nil
			})
		}
	}
	return m, nil
}

// checkName — имя годится: без «/», не скрытое (в дереве его не было бы
// видно), не длиннее предела.
func checkName(name string) error {
	switch {
	case name == "":
		return errors.New("empty name")
	case strings.ContainsRune(name, '/'):
		return errors.New("no / in names")
	case strings.HasPrefix(name, "."):
		return errors.New("no . at start")
	case strings.ContainsRune(name, 0):
		return errors.New("bad name")
	case len(name) > maxName:
		return errors.New("name too long")
	}
	return nil
}

// createIn — создать пустой файл или папку rel; там что-то есть — отказ.
func createIn(base, rel string, dir bool) error {
	p, err := basePath(base, rel)
	if err != nil {
		return err
	}
	if !dir {
		if err := checkPass(base, "", rel); err != nil { // passbase.go
			return err
		}
	}
	if dir {
		err = os.Mkdir(p, 0o700)
	} else {
		var f *os.File
		if f, err = os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600); err == nil {
			if isSheet(p) { // у .xlsx и пустого есть содержимое: его откроет и другая программа
				_, err = f.Write(sheet.Blank())
			}
			if cerr := f.Close(); err == nil {
				err = cerr
			}
			if err != nil {
				os.Remove(p)
			}
		}
	}
	if errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("%s: %w", filepath.Base(rel), errExists)
	}
	return err
}

// eachOp — одно действие над несколькими путями: one — над каждым, в
// журнале — одна запись. С одним не вышло — остальные всё равно делаются
// (как в ex), первая ошибка — словом, со счётом остальных. r — ответ; без
// своего курсора он — на первом переехавшем.
func (m model) eachOp(paths []string, one func(base, p string) ([]step, [][2]string, []string, error), r treeOpMsg) (model, tea.Cmd) {
	if len(paths) == 0 {
		return m, nil
	}
	return m, m.runOp(func(base string) (treeOpMsg, []step, [][2]string, []string) {
		var steps []step
		var moves [][2]string
		var gone []string
		failed := 0
		for _, p := range paths {
			s, mv, g, err := one(base, p)
			if err != nil {
				if failed++; failed == 1 {
					r.err = err
				}
			} // и с ошибкой что-то могло быть сделано
			steps, moves, gone = append(steps, s...), append(moves, mv...), append(gone, g...)
		}
		if failed > 1 {
			r.err = fmt.Errorf("%w (+%d more)", r.err, failed-1)
		}
		switch {
		case len(steps) == 0 && len(gone) == 0:
			r.cursor, r.expand = "", ""
		case r.cursor == "" && len(moves) > 0:
			r.cursor = moves[0][1]
		}
		return r, steps, moves, gone
	})
}

// trashOp — удалить paths в корзину базы вместе со слоями.
func (m model) trashOp(paths []string, r treeOpMsg) (model, tea.Cmd) {
	return m.eachOp(paths, func(base, p string) ([]step, [][2]string, []string, error) {
		steps, gone, err := trashWithLayers(base, p) // layers.go
		return steps, nil, gone, err
	}, r)
}

// moveOp — перенести from в папку dir (имена те же). Кто уже там —
// остаётся. Папку — в неё же саму — отказ, и не переносится ничего.
func (m model) moveOp(from []string, dir string) (model, tea.Cmd) {
	from = slices.DeleteFunc(slices.Clone(from), func(f string) bool { return parentOf(f) == dir })
	for _, f := range from {
		if under(dir, f) {
			m.err = filepath.Base(f) + ": into itself"
			return m, nil
		}
	}
	return m.eachOp(from, func(base, f string) ([]step, [][2]string, []string, error) {
		steps, moves, err := moveWithLayers(base, f, filepath.Join(dir, filepath.Base(f)))
		return steps, moves, nil, err
	}, treeOpMsg{expand: dir})
}

// undoOp — Ctrl+Z: отменить последнее действие журнала.
func (m model) undoOp() (model, tea.Cmd) {
	m.err = ""
	return m, m.runOp(func(base string) (treeOpMsg, []step, [][2]string, []string) {
		done, err := journalUndo(base)
		r, moves, gone := undone(done)
		r.err = err
		return r, nil, moves, gone
	})
}

// undone — что изменила отмена шагов: курсор, что переехало и что пропало.
func undone(steps []step) (r treeOpMsg, moves [][2]string, gone []string) {
	for _, s := range steps {
		switch s.Op {
		case opMove:
			moves = append(moves, [2]string{s.To, s.From})
			r.cursor = s.From
		case opCreate:
			gone = append(gone, s.To)
		case opTrash, opEmpty:
			r.cursor = s.From
		case opArchive:
			moves = append(moves, [2]string{s.To, s.From})
			r.cursor = s.From
		case opRestore: // снова в архиве
			gone = append(gone, s.To)
			r.cursor = s.From
		}
	}
	r.kept = keptBy(steps, true)
	return r, moves, gone
}

// keptBy — что шаги убрали в корзину или архив и что достали оттуда; undo — их отменили.
func keptBy(steps []step, undo bool) (out [][2]string) {
	for _, s := range steps {
		mv := [2]string{s.From, s.To}
		switch s.Op {
		case opTrash:
			mv[1] = filepath.Join(TrashDir, "files", s.Trash)
		case opArchive, opRestore:
		default:
			continue
		}
		if undo {
			mv[0], mv[1] = mv[1], mv[0]
		}
		out = append(out, mv)
	}
	return out
}

// redone — то же, когда шаги выполнены снова.
func redone(steps []step) (r treeOpMsg, moves [][2]string, gone []string) {
	for _, s := range steps {
		switch s.Op {
		case opMove:
			moves = append(moves, [2]string{s.From, s.To})
			r.cursor = s.To
		case opCreate:
			r.cursor = s.To
			if !s.Dir {
				r.made = append(r.made, s.To)
			}
		case opTrash, opArchive, opEmpty:
			gone = append(gone, s.From)
		case opRestore:
			moves = append(moves, [2]string{s.From, s.To})
			if !strings.HasSuffix(s.To, LayersExt) { // у папки слоёв своей строки нет
				r.cursor = s.To
			}
		}
	}
	r.kept = keptBy(steps, false)
	return r, moves, gone
}

// redoOp — Ctrl+Shift+Z: вернуть отменённое.
func (m model) redoOp() (model, tea.Cmd) {
	m.err = ""
	return m, m.runOp(func(base string) (treeOpMsg, []step, [][2]string, []string) {
		done, err := journalRedo(base)
		r, moves, gone := redone(done)
		r.err = err
		return r, nil, moves, gone
	})
}

// treeKeys — сочетания дерева, которые работают и из редактора (фокус
// переходит на дерево). Открыт файл — часть из них достаётся тексту
// (textKeys).
var treeKeys = map[string]bool{
	"ctrl+a": true, "ctrl+n": true,
	"ctrl+x": true, "ctrl+v": true, "ctrl+z": true, "ctrl+shift+z": true,
}

// opFunc — сама операция над базой: ответ модели, шаги для журнала (nil —
// не писать), что переехало и что пропало (для буферов Neovim).
type opFunc func(base string) (treeOpMsg, []step, [][2]string, []string)

// runOp — выполнить операцию в фоне. С Neovim — в его очереди: сначала
// сохранить правки, после — переименовать и закрыть буферы.
func (m model) runOp(op opFunc) tea.Cmd {
	base, ed, down := m.base, m.ed, m.nvimDown
	if base == "" {
		return nil
	}
	return func() tea.Msg {
		r, ok := inNvim(ed, down, func(v *nvim.Nvim) treeOpMsg { return doOp(base, v, op) })
		if !ok {
			return treeOpMsg{err: errLost}
		}
		return r
	}
}

// inNvim — выполнить do в очереди запросов Neovim и дождаться ответа; Neovim нет
// или он завершился, не дойдя до do, — без него (v — nil). ok — false, если
// Neovim не отвечает.
func inNvim[T any](ed *editor, down bool, do func(v *nvim.Nvim) T) (r T, ok bool) {
	if ed == nil || down {
		return do(nil), true
	}
	ch := make(chan T, 1)
	if !ed.request(func(v *nvim.Nvim) error { ch <- do(v); return nil }) {
		return r, false
	}
	select {
	case r := <-ch:
		return r, true
	case <-ed.done: // Neovim завершился, не дойдя до операции
		select {
		case r := <-ch:
			return r, true
		default:
			return do(nil), true
		}
	}
}

// doOp — сама операция: правки сохранить, выполнить, записать в журнал, буферы —
// следом.
func doOp(base string, v *nvim.Nvim, op opFunc) treeOpMsg {
	if v != nil {
		// Пока идёт операция, сообщения Neovim о файлах вкладки не
		// трогают (номер запроса -1, tabFile): вкладки обновит opDone.
		var req int
		v.ExecLua("local r = vim.g.lagezentrum_req or 0; vim.g.lagezentrum_req = -1; lagezentrum_save(); return r", &req)
		defer v.ExecLua("vim.g.lagezentrum_req = ...", nil, req)
	}
	r, steps, moves, gone := op(base)
	r.moves, r.gone, r.steps, r.at = moves, gone, steps, time.Now()
	if len(steps) > 0 {
		r.kept = keptBy(steps, false)
	}
	if err := followDatabases(base, outOfArchive(moves)); err != nil && r.err == nil { // follow.go
		r.err = err
	}
	if err := followLinks(base, v, outOfArchive(moves)); err != nil && r.err == nil { // linkfollow.go
		r.err = err
	}
	left := slices.Clone(gone) // откуда ушли: пустая папка-спутник удаляется сама
	for _, mv := range moves {
		left = append(left, mv[0])
	}
	pruneLayers(base, left)
	if len(steps) > 0 { // и когда вышло не всё: что сделано, то можно отменить
		if err := journalAdd(base, r.at, steps...); err != nil && r.err == nil {
			r.err = fmt.Errorf("journal: %w", err)
		}
	}
	if v != nil && (len(moves) > 0 || len(gone) > 0) {
		if err := v.ExecLua(followLua, nil, bufPairs(base, moves), bufPaths(base, gone)); err != nil && r.err == nil {
			r.err = fmt.Errorf("nvim: %w", err)
		}
	}
	return r
}

// bufNames — как Neovim может звать путь rel: через путь базы и через
// настоящий (база — ссылка у arkancrypt).
func bufNames(base, rel string) []string {
	out := []string{filepath.Join(base, rel)}
	if real, err := realBase(base); err == nil {
		if p := filepath.Join(real, rel); p != out[0] {
			out = append(out, p)
		}
	}
	return out
}

func bufPairs(base string, moves [][2]string) [][]string {
	var out [][]string
	for _, mv := range moves {
		from, to := bufNames(base, mv[0]), bufNames(base, mv[1])
		for i := range from {
			out = append(out, []string{from[i], to[min(i, len(to)-1)]})
		}
	}
	return out
}

func bufPaths(base string, rels []string) []string {
	var out []string
	for _, r := range rels {
		out = append(out, bufNames(base, r)...)
	}
	return out
}

// followLua — буферы идут за файлами: переехавший (или лежащий в
// переехавшей папке) получает новое имя и перечитывается (правки уже
// сохранены), пропавший закрывается без записи.
const followLua = `
local moves, gone = ...
if type(moves) ~= 'table' then moves = {} end -- пустой список приходит как vim.NIL
if type(gone) ~= 'table' then gone = {} end
local function under(n, p) return n == p or n:sub(1, #p + 1) == p .. '/' end
for _, b in ipairs(vim.api.nvim_list_bufs()) do
	local n = vim.api.nvim_buf_get_name(b)
	if n ~= '' and vim.api.nvim_buf_is_valid(b) then
		local done = false
		for _, p in ipairs(gone) do
			if not done and under(n, p) then
				if b == vim.api.nvim_get_current_buf() then -- вместо него — пустой, а не чужой файл
					vim.cmd('enew')
					vim.bo.bufhidden = 'wipe'
				end
				vim.api.nvim_buf_delete(b, {force = true})
				done = true
			end
		end
		for _, mv in ipairs(moves) do
			if not done and under(n, mv[1]) then
				vim.api.nvim_buf_set_name(b, mv[2] .. n:sub(#mv[1] + 1))
				for _, o in ipairs(vim.api.nvim_list_bufs()) do -- прежнее имя остаётся пустым буфером
					if o ~= b and vim.api.nvim_buf_get_name(o) == n then
						pcall(vim.api.nvim_buf_delete, o, {force = true})
					end
				end
				vim.api.nvim_buf_call(b, function() vim.cmd('silent! edit!') end)
				done = true
			end
		end
	end
end
-- Пока буфер перечитывается, Neovim на миг считает текущим его и сообщает
-- о нём (BufEnter) — какой файл открыт на самом деле, сказать ещё раз.
local cur = vim.api.nvim_get_current_buf()
vim.rpcnotify(0, 'lagezentrum', 'file', vim.bo[cur].buftype == '' and vim.api.nvim_buf_get_name(cur) or '', -1, 0)`

// opDone — операция выполнена: ошибка — словом; дерево перечитывается,
// курсор — на новое место; новая заметка открывается в редакторе.
func (m model) opDone(msg treeOpMsg) (model, tea.Cmd) {
	if !m.open || m.tree.kids == nil {
		return m, nil
	}
	if msg.err != nil {
		m.err = msg.err.Error()
	} else {
		m.err = ""
	}
	was := m.drawn()
	m = m.tabsFollow(msg.moves, msg.gone) // tabs.go
	if m.tree.followOwn(append(slices.Clone(msg.moves), msg.kept...)) {
		m.tellShown() // noteprops.go
	}
	if was != m.drawn() {
		m = m.openTab(m.curTab()) // сменилось окончание: таблица или доска стала текстом или наоборот
	}
	for _, p := range msg.made {
		m.born[p] = birth{}
	}
	if msg.tree && msg.err == nil && m.layout().tree {
		m.focus = focusTree
	}
	t := &m.tree
	if msg.expand != "" {
		t.open[msg.expand] = true
		m.graph.keep(msg.expand) // graphtree.go
	}
	if t.arch() { // вернули или отменили, глядя в архив: в файлах базы это уже на виду
		show := ""
		if !inArchive(msg.cursor) {
			show, msg.cursor = msg.cursor, ""
		}
		if back := returned(msg.moves); len(back) > 0 {
			show = back[0]
		}
		if show != "" {
			t.away.cur = show
			t.reach(show)
		}
	} else if inArchive(msg.cursor) {
		msg.cursor = ""
	}
	if msg.cursor != "" {
		t.cur = msg.cursor
		m.graph.keep(msg.cursor)
		t.reach(msg.cursor)
	}
	dirs := []string{""}
	if t.arch() {
		dirs = append(dirs, ArchiveDir)
	}
	for d := range t.open {
		dirs = append(dirs, d)
	}
	cmds := []tea.Cmd{readTree(m.base, dirs...), m.saveTree()}
	if len(msg.moves) > 0 && m.table() != "" { // источники могли переехать
		var read tea.Cmd
		m, read = m.readShown()
		cmds = append(cmds, read)
	}
	// Список файлов — сразу: пока он прежний, ссылки на новое имя тусклые.
	if stale := opDirs(msg); len(stale) > 0 {
		var read tea.Cmd
		m, read = m.loadFiles(stale...)
		cmds = append(cmds, read)
	} else if m.filesWatch == nil {
		var read tea.Cmd
		m, read = m.loadFiles("") // само не узнается
		cmds = append(cmds, read)
	}
	if msg.link != nil && msg.err == nil && m.ed != nil && !m.nvimDown {
		var cmd tea.Cmd
		m, cmd = m.goTo(*msg.link, "", msg.newTab)
		cmds = append(cmds, cmd)
	}
	if msg.open != "" && m.ed != nil && !m.nvimDown {
		m = m.openFile(msg.open) // в текущей вкладке (tabs.go)
		m.focus = focusEditor
	}
	return m, tea.Batch(cmds...)
}

// reach — раскрыть папки, где лежит p: его видно (слои видны и так).
func (t *treeState) reach(p string) {
	for d := parentOf(p); d != "" && d != ArchiveDir; d = parentOf(d) {
		if !strings.HasSuffix(d, LayersExt) {
			t.open[d] = true
		}
	}
}

// opDirs — папки, где после операции другие файлы.
func opDirs(msg treeOpMsg) []string {
	var out []string
	add := func(p string) {
		if d := parentOf(p); !slices.Contains(out, d) && !inArchive(p) {
			out = append(out, d)
		}
	}
	for _, mv := range msg.moves {
		add(mv[0])
		add(mv[1])
	}
	for _, p := range append(slices.Clone(msg.gone), msg.made...) {
		add(p)
	}
	return out
}

// fieldBox — поле имени окном у строки (как меню): заголовок — что
// вводится (note, folder, rename), в окне — текст и мигающая каретка.
// Дописываемое окончание не показывается; перед именем — значок.
func (m model) fieldBox(st theme.Styles, treeW int) []string {
	f := m.tree.field
	title := f.what
	icon := ""
	if f.what == "folder" {
		icon = m.markCells(markShut, st.Header)
	} else if t, ok := typeOf(f.old + f.ext); ok { // новое — по окончанию, прежнее — по имени
		icon = m.markCells(t.mark, st.Header.Foreground(iconColor(&st, t)))
	}
	inner := max(min(FieldW, treeW-2), len(title)+4)
	room := max(inner-3-2*btoi(icon != ""), 2) // пробелы по краям, каретка, значок
	before, after := safeName(string(f.text[:f.pos])), safeName(string(f.text[f.pos:]))
	keep := min(ansi.StringWidth(after), room/2) // после каретки — не больше половины
	if w := ansi.StringWidth(before); w > room-keep {
		before = ansi.TruncateLeft(before, w-(room-keep)+1, "…")
	}
	after = ansi.Truncate(after, max(room-ansi.StringWidth(before), 0), "…")
	caret := lipgloss.NewStyle().Foreground(st.Blink(m.now, f.picked)).Render(theme.GlyphCaret)
	line := " " + icon
	line += st.List.File.Render(before) + caret + st.List.File.Render(after)
	line += strings.Repeat(" ", max(inner-lipgloss.Width(line), 0))
	top := st.Tabs([]theme.Tab{{Name: title}}, -1, inner)
	return strings.Split(st.Panel(inner+2, top, []string{line}, st.FrameLine(inner)), "\n")
}

// FieldW — ширина поля имени внутри рамки (на узком дереве — уже).
const FieldW = 28

// createBox — меню создания окном, как в map.
func (m model) createBox(st theme.Styles) []string {
	items := make([]winItem, len(createItems))
	for i, it := range createItems {
		items[i] = winItem{key: it.letter, name: it.name, plain: true}
	}
	return winBox(st, "new", items, m.tree.sel)
}

// opsHints — подсказки дерева в поле, меню создания и с вопросом.
func (m model) opsHints() ([]theme.KeyHint, bool) {
	t := m.tree
	switch {
	case t.field != nil:
		return []theme.KeyHint{{Key: "enter", Do: "save"}, {Key: "esc", Do: "cancel"}}, true
	case t.create:
		h := []theme.KeyHint{{Key: "esc", Do: "close"}, {Key: "space", Do: "pick"}}
		for _, it := range createItems {
			h = append(h, theme.KeyHint{Key: it.letter, Do: it.name})
		}
		return h, true
	case t.confirm != "":
		return []theme.KeyHint{{Key: "enter", Do: t.asked.do}, {Key: "esc", Do: "cancel"}}, true
	}
	return nil, false
}
