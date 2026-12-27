package main

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/neovim/go-client/nvim"
	"golang.org/x/sys/unix"
)

// Удалить базу или перенести её в другое место (окно настроек, prefs.go).
//
// Перенос: всё копируется, копия сверяется с тем, что было, и только потом старое
// удаляется. До этого можно передумать (Esc): недоделанная копия убирается, база остаётся,
// где была. Служебная папка — признак базы (isBase) — кладётся на новое место последней:
// пока копия не готова, базой она не выглядит. Где база, записывается в настройки до того,
// как удаляется старая.
//
// Пока работа идёт, Neovim остановлен, за папками никто не следит, клавиши и мышь ничего
// не делают. Потом база открывается заново.
//
// Ссылки переносятся ссылками, и по ним никуда не ходят: снаружи базы ничего не
// копируется и не стирается. Внутри базы смонтирован другой диск — отказ.

var (
	errInsideBase = errors.New("inside data folder")
	errNoRoom     = errors.New("not enough space")
	errMoving     = errors.New("files changed while moving")
	errBadCopy    = errors.New("copy does not match")
	errConflicts  = errors.New("changed on disk: choose reload or keep mine first")
	errTexts      = errors.New("unsaved changes")
	errMounted    = errors.New("another disk is mounted inside")
)

// baseJob — удаление или перенос. Общий у копий модели.
type baseJob struct {
	word   string // «moving», «deleting»
	path   string // куда; "" — удаление
	store  string
	ctx    context.Context
	cancel context.CancelFunc

	done, total atomic.Int64 // байт
	past        atomic.Bool  // старое уже удаляется: не отменить
	started     atomic.Bool
	ended       chan struct{} // работа кончилась
}

func newBaseJob(word, path, store string) *baseJob {
	j := &baseJob{word: word, path: path, store: store, ended: make(chan struct{})}
	j.ctx, j.cancel = context.WithCancel(context.Background())
	return j
}

// sure — отменить уже нельзя.
func (j *baseJob) sure() bool { return j.path == "" || j.past.Load() }

func (j *baseJob) stop() {
	if !j.sure() {
		j.cancel()
	}
}

// label — что идёт; у переноса — сколько сделано.
func (j *baseJob) label() string {
	if n := j.total.Load(); j.path != "" && n > 0 {
		return fmt.Sprintf("%s %d %%", j.word, min(j.done.Load()*100/n, 100))
	}
	return j.word
}

// baseReadyMsg — всё сохранено, можно начинать.
type baseReadyMsg struct {
	job *baseJob
	err error
}

// baseMovedMsg — работа кончилась. moved — база на новом месте (удалена); err — что не
// вышло, и тогда тоже: старое стёрлось не всё.
type baseMovedMsg struct {
	job   *baseJob
	moved bool
	err   error
}

// startMove — перенести базу в path. Сначала сохраняется всё несохранённое.
func (m model) startMove(path, store string) (model, tea.Cmd) {
	if len(m.conflicts) > 0 {
		m.prefs.err = errConflicts.Error()
		return m, nil
	}
	tree := m.saveTree() // вкладки и раскрытые папки: на новом месте — те же
	job := newBaseJob("moving", path, store)
	m.move, m.prefs.list = job, false
	jobs, ed, down := m.jobs, m.ed, m.nvimDown
	ready := func() tea.Msg {
		jobs.wait(QuitWait)
		if tree != nil {
			if msg, _ := tree().(treeSavedMsg); msg.err != nil {
				return baseReadyMsg{job, msg.err}
			}
		}
		left, ok := inNvim(ed, down, func(v *nvim.Nvim) int {
			n := 0
			if v != nil && v.ExecLua(unsavedLua, &n) != nil {
				return 1
			}
			return n
		})
		switch {
		case !ok:
			return baseReadyMsg{job, errLost}
		case left > 0:
			return baseReadyMsg{job, errTexts}
		}
		return baseReadyMsg{job, nil}
	}
	return m, tea.Batch(m.startTick(), ready)
}

// unsavedLua — сохранить всё; ответ — сколько файлов с правками осталось.
const unsavedLua = `
lagezentrum_save()
local n = 0
for _, b in ipairs(vim.api.nvim_list_bufs()) do
	if vim.api.nvim_buf_is_loaded(b) and vim.bo[b].modified and vim.api.nvim_buf_get_name(b) ~= '' then n = n + 1 end
end
return n`

// startDelete — удалить базу насовсем.
func (m model) startDelete() (model, tea.Cmd) {
	job := newBaseJob("deleting", "", "")
	m.move = job
	jobs, ed, down := m.jobs, m.ed, m.nvimDown
	return m, tea.Batch(m.startTick(), func() tea.Msg {
		// Начатые операции дерева — до конца: их запись в журнал создала бы служебную
		// папку заново. Neovim завис или вышел — удалению это не мешает.
		jobs.wait(QuitWait)
		inNvim(ed, down, func(*nvim.Nvim) bool { return true })
		return baseReadyMsg{job: job}
	})
}

// baseReady — остановить всё, что держит файлы базы, и начать.
func (m model) baseReady(msg baseReadyMsg) (model, tea.Cmd) {
	j := msg.job
	if m.move != j {
		return m, nil
	}
	if err := cmp.Or(msg.err, j.ctx.Err()); err != nil {
		m.move = nil
		if !errors.Is(err, context.Canceled) {
			m.prefs.err = errWord(err)
		}
		return m, nil
	}
	ed := m.ed
	m.ed = nil
	for _, w := range []*treeWatch{m.watch, m.tableWatch, m.filesWatch} {
		w.Close()
	}
	m.watch, m.tableWatch, m.filesWatch = nil, nil, nil
	base, jobs, set, env := m.base, m.jobs, m.set, m.envBase != ""
	return m, func() tea.Msg {
		j.started.Store(true)
		defer close(j.ended)
		jobs.wait(QuitWait)
		if ed != nil {
			ed.stop()
		}
		if j.path == "" {
			err := wipeBase(base)
			return baseMovedMsg{j, !isBase(base), err}
		}
		moved, err := j.move(base, func() error {
			if env { // тестовая папка: в настройках её нет
				return nil
			}
			set.Store, set.Folder = j.store, ""
			if j.store == StoreFolder {
				set.Folder = j.path
			}
			return set.save()
		})
		return baseMovedMsg{j, moved, err}
	}
}

// baseMoved — работа кончилась: открыть базу там, где она теперь; удалили — экран первого
// входа.
func (m model) baseMoved(msg baseMovedMsg) (model, tea.Cmd) {
	j := msg.job
	if m.move != j {
		return m, nil
	}
	path, store := m.base, m.set.Store
	if msg.moved {
		path, store = j.path, j.store
		if m.envBase == "" { // в файле уже так
			m.set.Store, m.set.Folder = store, ""
			if store == StoreFolder {
				m.set.Folder = path
			}
		}
	}
	p := prefs{open: true, row: m.prefs.row, asked: m.prefs.asked + 1}
	if msg.err != nil && !errors.Is(msg.err, context.Canceled) {
		p.err = errWord(msg.err)
	}
	m = m.baseClosed()
	m.move = nil
	if msg.moved && j.path == "" {
		m.set.Store, m.set.Folder = "", ""
		m, cmd := m.baseCheck()
		return m, tea.Batch(m.save(), cmd)
	}
	if !isBase(path) { // архив arkancrypt закрыли посреди работы
		return m.baseCheck()
	}
	if msg.moved {
		if m.envBase != "" {
			m.envBase = path
		}
		if msg.err == nil {
			p.note = "moved"
		}
	}
	m, cmd := m.openBase(path, store)
	m.prefs = p
	return m, tea.Batch(cmd, readInfo(path))
}

// realPath — путь p без ссылок; чего ещё нет — как написано.
func realPath(p string) string {
	if real, err := filepath.EvalSymlinks(p); err == nil {
		return real
	}
	if dir := filepath.Dir(p); dir != p {
		return filepath.Join(realPath(dir), filepath.Base(p))
	}
	return p
}

// checkTarget — годится ли папка path для базы base: пустая и не внутри неё.
func checkTarget(base, path string) error {
	root, err := realBase(base)
	if err != nil {
		return err
	}
	if strings.HasPrefix(realPath(path)+"/", root) {
		return errInsideBase
	}
	return precheck(path)
}

// baseItem — файл, папка или ссылка базы; path — от её корня.
type baseItem struct {
	path string
	st   fs.FileInfo
}

func (i baseItem) same(o baseItem) bool {
	return i.path == o.path && i.st.Mode() == o.st.Mode() &&
		(i.st.IsDir() || i.st.Size() == o.st.Size() && i.st.ModTime().Equal(o.st.ModTime()))
}

// listBase — всё, что в базе root; папка — раньше того, что в ней. Каналы и сокеты не в
// счёт: их оставляют работающие программы. Другой диск внутри — отказ.
func listBase(root string) (list []baseItem, size int64, err error) {
	top, err := os.Stat(root)
	if err != nil {
		return nil, 0, err
	}
	disk := func(st fs.FileInfo) uint64 {
		if s, ok := st.Sys().(*syscall.Stat_t); ok {
			return uint64(s.Dev)
		}
		return 0
	}
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if filepath.Clean(p) == filepath.Clean(root) {
			return nil
		}
		st, err := d.Info()
		if err != nil {
			return err
		}
		if disk(st) != disk(top) {
			return fmt.Errorf("%s: %w", d.Name(), errMounted)
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		if m := st.Mode(); m.IsRegular() {
			size += st.Size()
		} else if !m.IsDir() && m.Type() != fs.ModeSymlink {
			return nil
		}
		list = append(list, baseItem{rel, st})
		return nil
	})
	return list, size, err
}

// markerPart — под каким именем копируется служебная папка, пока копия не готова.
const markerPart = MarkerDir + ".part"

// partPath — где на новом месте лежит rel, пока копия не готова.
func partPath(rel string) string {
	if rel == MarkerDir || strings.HasPrefix(rel, MarkerDir+"/") {
		return markerPart + rel[len(MarkerDir):]
	}
	return rel
}

// move — перенести базу base в j.path; commit записывает новое место. moved — база уже
// там.
func (j *baseJob) move(base string, commit func() error) (moved bool, err error) {
	if err := checkTarget(base, j.path); err != nil {
		return false, err
	}
	root, err := realBase(base)
	if err != nil {
		return false, err
	}
	list, size, err := listBase(root)
	if err != nil {
		return false, err
	}
	fresh := !isDir(j.path)
	if err := os.MkdirAll(j.path, 0o700); err != nil {
		return false, err
	}
	dst := realPath(j.path)
	defer func() {
		if moved {
			return
		}
		tops := map[string]bool{markerPart: true, MarkerDir: true}
		for _, it := range list {
			tops[strings.SplitN(partPath(it.path), "/", 2)[0]] = true
		}
		for name := range tops { // только своё: папка была пуста
			wipe(filepath.Join(dst, name))
		}
		if fresh {
			os.Remove(dst)
		}
	}()
	var disk unix.Statfs_t
	if err := unix.Statfs(dst, &disk); err != nil {
		return false, err
	}
	if room, need := int64(disk.Bavail)*int64(disk.Bsize), size+int64(len(list))*4096; room < need {
		return false, fmt.Errorf("%w: needs %s", errNoRoom, sizeWord(need))
	}
	j.total.Store(max(2*size, 1)) // записать и прочитать
	if err := j.copyAll(root, dst, list); err != nil {
		return false, err
	}
	if err := j.ctx.Err(); err != nil {
		return false, err
	}
	if err := os.Rename(filepath.Join(dst, markerPart), filepath.Join(dst, MarkerDir)); err != nil {
		return false, err
	}
	if err := syncDisk(dst); err != nil {
		return false, err
	}
	// Пока копировали, снаружи ничего не поменяли.
	now, _, err := listBase(root)
	if err != nil {
		return false, err
	}
	if !slices.EqualFunc(list, now, baseItem.same) {
		return false, errMoving
	}
	j.past.Store(true)
	if err := j.ctx.Err(); err != nil { // Esc успели нажать раньше
		return false, err
	}
	// Признак базы у старой уходит первым: двух баз не бывает. Не ушёл (архив arkancrypt
	// закрыли) — она и остаётся.
	mark, old := filepath.Join(root, MarkerDir), filepath.Join(root, markerPart)
	if err := os.Rename(mark, old); err != nil {
		return false, err
	}
	if err := commit(); err != nil {
		// Вернуть признак не вышло — база теперь на новом месте, и копию не убирать.
		return os.Rename(old, mark) != nil, err
	}
	if err := wipeIn(root); err != nil {
		return true, fmt.Errorf("old copy not fully removed: %s", errWord(err))
	}
	return true, nil
}

// copyAll — скопировать list из root в dst и сверить.
func (j *baseJob) copyAll(root, dst string, list []baseItem) error {
	sums := make([][]byte, len(list))
	for i, it := range list {
		from, to := filepath.Join(root, it.path), filepath.Join(dst, partPath(it.path))
		var err error
		switch m := it.st.Mode(); {
		case m.IsDir():
			err = os.Mkdir(to, 0o700)
		case m.IsRegular():
			sums[i], err = j.copyFile(from, to)
		default:
			var where string
			if where, err = os.Readlink(from); err == nil {
				err = os.Symlink(where, to)
			}
		}
		if err != nil {
			return err
		}
	}
	for i, it := range list {
		if sums[i] == nil {
			continue
		}
		sum, err := j.sum(filepath.Join(dst, partPath(it.path)))
		if err != nil {
			return err
		}
		if !bytes.Equal(sum, sums[i]) {
			return fmt.Errorf("%s: %w", filepath.Base(it.path), errBadCopy)
		}
	}
	// Права и даты — с конца: папку меняет всё, что в неё кладут, а закрытую на запись уже
	// не наполнить.
	for _, it := range slices.Backward(list) {
		if err := keepLook(filepath.Join(root, it.path), filepath.Join(dst, partPath(it.path)), it.st); err != nil {
			return err
		}
	}
	return nil
}

// reader — чтение с отменой и счётом сделанного.
type reader struct {
	r io.Reader
	j *baseJob
}

func (r reader) Read(p []byte) (int, error) {
	if err := r.j.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := r.r.Read(p)
	r.j.done.Add(int64(n))
	return n, err
}

// copyFile — записать копию файла на диск; ответ — сумма прочитанного.
func (j *baseJob) copyFile(from, to string) ([]byte, error) {
	in, err := os.OpenFile(from, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, err
	}
	h := sha256.New()
	_, err = io.CopyBuffer(struct{ io.Writer }{io.MultiWriter(out, h)}, reader{in, j}, make([]byte, 1<<20))
	if err == nil {
		err = out.Sync()
	}
	if err == nil {
		unix.Fadvise(int(out.Fd()), 0, 0, unix.FADV_DONTNEED) // сверяется диск, а не память
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	return h.Sum(nil), err
}

// sum — сумма файла p.
func (j *baseJob) sum(p string) ([]byte, error) {
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var h hash.Hash = sha256.New()
	_, err = io.CopyBuffer(struct{ io.Writer }{h}, reader{f, j}, make([]byte, 1<<20))
	return h.Sum(nil), err
}

// keepLook — у копии to те же пометки, дата создания (created.go), права и время, что у
// from.
func keepLook(from, to string, st fs.FileInfo) error {
	if n, err := unix.Llistxattr(from, nil); err == nil && n > 0 {
		names := make([]byte, n)
		n, _ = unix.Llistxattr(from, names)
		for _, name := range strings.Split(string(names[:max(n, 0)]), "\x00") {
			if !strings.HasPrefix(name, "user.") {
				continue
			}
			size, err := unix.Lgetxattr(from, name, nil)
			if err != nil {
				continue
			}
			value := make([]byte, size)
			if size, err = unix.Lgetxattr(from, name, value); err != nil {
				continue
			}
			if err := unix.Lsetxattr(to, name, value[:size], 0); err != nil && !errors.Is(err, unix.ENOTSUP) {
				return err
			}
		}
	}
	if st.Mode().Type() == fs.ModeSymlink {
		at := unix.NsecToTimespec(st.ModTime().UnixNano())
		unix.UtimesNanoAt(unix.AT_FDCWD, to, []unix.Timespec{at, at}, unix.AT_SYMLINK_NOFOLLOW)
		return nil
	}
	keepCreated(from, to)
	if err := os.Chmod(to, st.Mode().Perm()); err != nil {
		return err
	}
	return os.Chtimes(to, time.Now(), st.ModTime())
}

// syncDisk — всё записанное — на диск, где папка dir.
func syncDisk(dir string) error {
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer f.Close()
	return unix.Syncfs(int(f.Fd()))
}

// wipe — стереть p; закрытые на запись папки внутри открываются: они свои.
func wipe(p string) error {
	filepath.WalkDir(p, func(p string, d fs.DirEntry, err error) error {
		if d != nil && d.IsDir() && err == nil {
			if st, err := d.Info(); err == nil && st.Mode().Perm()&0o700 != 0o700 {
				os.Chmod(p, 0o700)
			}
		}
		return nil
	})
	return os.RemoveAll(p)
}

// wipeIn — стереть всё в папке dir, служебное — последним; сама она остаётся. Первая
// ошибка — в ответе, остальное всё равно стирается.
func wipeIn(dir string) error {
	list, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	service := func(e os.DirEntry) int { return btoi(e.Name() == MarkerDir || e.Name() == markerPart) }
	slices.SortStableFunc(list, func(a, b os.DirEntry) int { return service(a) - service(b) })
	var first error
	for _, e := range list {
		if service(e) == 1 && first != nil {
			return first // стёрлось не всё: база остаётся базой, удалить можно снова
		}
		if err := wipe(filepath.Join(dir, e.Name())); err != nil && first == nil {
			first = err
		}
	}
	return first
}

// wipeBase — стереть базу насовсем; её папка остаётся пустой.
func wipeBase(base string) error {
	root, err := realBase(base)
	if err != nil {
		return err
	}
	if !isBase(root) {
		return errGone
	}
	if _, _, err := listBase(root); err != nil { // другой диск внутри
		return err
	}
	return wipeIn(root)
}
