package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// Копирование и перенос. Правила:
//   - копия пишется рядом с местом назначения под временным именем
//     («отпуск.mp4.part-1a2b3c») и получает настоящее имя одним действием в
//     самом конце: оборвалось что угодно — под настоящим именем никогда не
//     лежит обрывок;
//   - поверх существующего ничего не пишется, и удаляется только то, что
//     создала сама эта копия (в том числе когда её отменили, C);
//   - при переносе на другой диск оригинал удаляется, когда копия уже
//     записана на диск, и только то, что скопировано и с тех пор не
//     изменилось.

// job — ход одной операции: сколько байт предстоит скопировать и сколько
// уже готово, на всю операцию сразу (сколько бы файлов в ней ни было).
type job struct {
	total, done int64
	files       int                     // сколько файлов уже скопировано
	report      func(done, total int64) // сообщить о ходе; nil — некому
	plans       map[string]jobPlan      // посчитанное заранее (prepare)
	ctx         context.Context         // отмена; nil — отменить нельзя
	op          *operation              // что показывает окно; nil — некому
}

// canceled — errCanceled, если операцию отменили.
func (j *job) canceled() error {
	if j != nil && j.ctx != nil && j.ctx.Err() != nil {
		return errCanceled
	}
	return nil
}

// name — операция теперь называется так (copy, move…).
func (j *job) name(what string) {
	if j != nil && j.op != nil {
		j.op.name(what)
	}
}

// jobPlan — размер одного источника; err — копировать его нельзя.
type jobPlan struct {
	size int64
	err  error
}

// prepare — посчитать источник заранее, чтобы процент был общим на всю
// операцию. Второй раз тот же источник не обходится.
func (j *job) prepare(src string) jobPlan {
	if p, ok := j.plans[src]; ok {
		return p
	}
	var p jobPlan
	p.size, p.err = copyPlan(src, j)
	if j.plans == nil {
		j.plans = map[string]jobPlan{}
	}
	j.plans[src] = p
	if p.err == nil {
		j.total += p.size
	}
	return p
}

// add — готово ещё n байт.
func (j *job) add(n int64) { j.set(j.done + n) }

func (j *job) set(done int64) {
	j.done = done
	if j.report != nil {
		j.report(j.done, j.total)
	}
	if j.op != nil {
		j.op.progress(j.done, j.total)
	}
}

// partError — копия готова и стоит на месте, но не всё вышло: ссылки новый
// диск хранить не умеет или оригинал после переноса остался. kept —
// оригинал (или его часть) на старом месте.
type partError struct {
	what string
	path string
	kept bool
}

func (e *partError) Error() string { return e.what + ": " + filepath.Base(e.path) }

// errSpecial — канал, сокет или устройство: копировать у них нечего, а
// молча пропустить нельзя — при переносе на другой диск они бы пропали.
var errSpecial = errors.New("pipe, socket or device: not copied")

// CopyAny — копия src в новое место dst (там что-то есть — отказ «exists»):
//   - файл — содержимое, права, ACL, пользовательские атрибуты и время;
//     пустые места разреженного файла остаются пустыми;
//   - ссылка — ссылкой (ведёт туда же, куда вела);
//   - папка — деревом; жёсткие ссылки внутри неё остаются жёсткими; права
//     и время папок ставятся после содержимого, иначе в папку «только для
//     чтения» было бы не записать.
//
// Канал, сокет или устройство где угодно в дереве — отказ errSpecial ещё
// до начала. Ошибка посередине — недоделанная копия удаляется. Права,
// атрибуты и время — по возможности (флешка с FAT их не хранит), их ошибки
// копию не отменяют. Ссылки внутри папки, которые новый диск не хранит,
// пропускаются: копия на месте, а ошибка — partError.
func CopyAny(src, dst string, j *job) error {
	_, err := copyAny(src, dst, j)
	return err
}

func copyAny(src, dst string, j *job) (*copier, error) {
	if exists(dst) {
		return nil, &os.LinkError{Op: "copy", Old: src, New: dst, Err: fs.ErrExist}
	}
	if j == nil {
		j = &job{}
	}
	plan := j.prepare(src)
	if plan.err != nil {
		return nil, plan.err
	}
	end := j.done + plan.size
	defer func() { j.set(end) }() // не вышло — общий процент всё равно идёт дальше
	c := &copier{job: j, src: src, links: map[fileID]string{}}
	tmp := tempName(dst)
	err := c.walk(src, tmp)
	if err == nil {
		err = renameNoReplace(tmp, dst)
	}
	if err != nil {
		if c.made {
			forceRemove(tmp)
		}
		return nil, err
	}
	if len(c.skipped) > 0 {
		return c, &partError{what: "links not copied", path: c.skipped[0]}
	}
	return c, nil
}

// tempName — временное имя копии рядом с dst: своё у каждой копии, не
// длиннее предела ФС.
func tempName(dst string) string {
	suffix := fmt.Sprintf(".part-%06x", rand.Uint32()&0xffffff)
	return filepath.Join(filepath.Dir(dst), cutName(filepath.Base(dst), maxName-len(suffix))+suffix)
}

// copyPlan — сколько байт копировать; особый файл — отказ errSpecial.
func copyPlan(src string, j *job) (int64, error) {
	var total int64
	err := filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := j.canceled(); err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		switch m := info.Mode(); {
		case m&fs.ModeSymlink != 0, m.IsDir():
		case m.IsRegular():
			total += info.Size()
		default:
			return fmt.Errorf("%w: %s", errSpecial, filepath.Base(p))
		}
		return nil
	})
	return total, err
}

// fileID — файл на диске, как бы он ни назывался (жёсткие ссылки).
type fileID struct{ dev, ino uint64 }

// copier — одна копия дерева.
type copier struct {
	job     *job
	src     string            // что копируется
	made    bool              // под временным именем что-то создано — нами
	links   map[fileID]string // файл с несколькими именами → его готовая копия
	items   []copied          // скопированное, в порядке обхода: папка раньше содержимого
	skipped []string          // ссылки, которые новый диск хранить не умеет
}

// copied — скопированная вещь: путь и какой она была до копирования.
type copied struct {
	path string
	info fs.FileInfo
}

// walk — само копирование (см. CopyAny). Папки создаются с правами 0700 и
// получают свои права и время в конце, от глубоких к верхним: запись
// внутрь папки меняет её время.
func (c *copier) walk(src, dst string) error {
	type dirCopy struct {
		from, to string
		info     fs.FileInfo
	}
	var dirs []dirCopy
	err := filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := c.job.canceled(); err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		to := filepath.Join(dst, rel)
		info, err := d.Info()
		if err != nil {
			return err
		}
		switch m := info.Mode(); {
		case m&fs.ModeSymlink != 0:
			target, err := os.Readlink(p)
			if err != nil {
				return err
			}
			if err := os.Symlink(target, to); err != nil {
				if p != src && noSymlinks(err) {
					c.skipped = append(c.skipped, p)
					return nil
				}
				return err
			}
			c.made = true
			setLinkTime(to, info.ModTime())
		case m.IsDir():
			if err := os.Mkdir(to, 0o700); err != nil {
				return err
			}
			c.made = true
			dirs = append(dirs, dirCopy{p, to, info})
		case m.IsRegular():
			if err := c.file(p, to, info); err != nil {
				return err
			}
		default:
			return fmt.Errorf("%w: %s", errSpecial, filepath.Base(p)) // появился после copyPlan
		}
		c.items = append(c.items, copied{p, info})
		return nil
	})
	if err != nil {
		return err
	}
	for i := len(dirs) - 1; i >= 0; i-- {
		copyMeta(dirs[i].from, dirs[i].to, dirs[i].info)
	}
	return nil
}

// setLinkTime — время самой ссылки, а не того, куда она ведёт.
func setLinkTime(p string, mtime time.Time) {
	ts, err := unix.TimeToTimespec(mtime)
	if err != nil {
		return
	}
	unix.UtimesNanoAt(unix.AT_FDCWD, p, []unix.Timespec{{Nsec: unix.UTIME_OMIT}, ts}, unix.AT_SYMLINK_NOFOLLOW)
}

// noSymlinks — отказ symlink: эта ФС ссылок не хранит (FAT, exFAT).
func noSymlinks(err error) bool {
	return errors.Is(err, unix.EPERM) || errors.Is(err, unix.EOPNOTSUPP) || errors.Is(err, unix.ENOSYS)
}

// file — один обычный файл в новое место (O_EXCL: поверх не пишет). Второе
// имя уже скопированного файла становится таким же вторым именем копии.
// Источник открывается без ожидания (O_NONBLOCK): если вместо файла уже
// канал, открытие не повиснет, а проверка ниже откажет.
func (c *copier) file(src, dst string, info fs.FileInfo) error {
	id, many := hardLinked(info)
	if first, ok := c.links[id]; many && ok && os.Link(first, dst) == nil {
		c.job.add(info.Size())
		c.job.files++
		return nil
	}
	in, err := os.OpenFile(src, os.O_RDONLY|unix.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer in.Close()
	if st, err := in.Stat(); err != nil {
		return err
	} else if !st.Mode().IsRegular() {
		return fmt.Errorf("%w: %s", errSpecial, filepath.Base(src))
	}
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	c.made = true
	err = c.data(in, out, info.Size())
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	copyMeta(src, dst, info)
	c.job.files++
	if many {
		c.links[id] = dst
	}
	return nil
}

// hardLinked — какой это файл на диске и есть ли у него другие имена.
func hardLinked(info fs.FileInfo) (fileID, bool) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return fileID{}, false
	}
	return fileID{uint64(st.Dev), st.Ino}, st.Nlink > 1
}

// copyChunk — столько копируется между сообщениями о ходе.
const copyChunk = 1 << 20

// data — содержимое файла длиной size. Где ФС умеет (btrfs, xfs), копия
// делается сразу, без переписывания данных. Иначе — кусками, силами ядра;
// пустые места (дыры) пропускаются.
func (c *copier) data(in, out *os.File, size int64) error {
	if size == 0 { // у файлов /proc размер 0, а содержимое есть
		_, err := io.Copy(out, in)
		return err
	}
	if unix.IoctlFileClone(int(out.Fd()), int(in.Fd())) == nil {
		c.job.add(size)
		return nil
	}
	fd := int(in.Fd())
	for off := int64(0); off < size; {
		from, to := off, size // ФС не знает про дыры — всё подряд
		switch d, err := unix.Seek(fd, off, unix.SEEK_DATA); {
		case errors.Is(err, unix.ENXIO): // до конца файла данных больше нет
			if st, serr := in.Stat(); serr == nil && st.Size() < size {
				return out.Truncate(max(off, st.Size())) // файл успели укоротить
			}
			from = size
		case err == nil:
			from = min(d, size)
			if h, err := unix.Seek(fd, from, unix.SEEK_HOLE); err == nil {
				to = min(h, size)
			}
		}
		c.job.add(from - off)
		n, err := c.span(in, out, from, to)
		if err != nil {
			return err
		}
		if n < to-from { // файл укоротили, пока копировали
			return out.Truncate(from + n)
		}
		off = to
	}
	return out.Truncate(size)
}

// span — кусок файла [from, to); ответ — сколько байт в нём нашлось.
func (c *copier) span(in, out *os.File, from, to int64) (int64, error) {
	if from >= to {
		return 0, nil
	}
	if _, err := in.Seek(from, io.SeekStart); err != nil {
		return 0, err
	}
	if _, err := out.Seek(from, io.SeekStart); err != nil {
		return 0, err
	}
	var done int64
	for done < to-from {
		if err := c.job.canceled(); err != nil {
			return done, err
		}
		n, err := io.CopyN(out, in, min(copyChunk, to-from-done))
		done += n
		c.job.add(n)
		if err == io.EOF {
			return done, nil
		}
		if err != nil {
			return done, err
		}
	}
	return done, nil
}

// copyMeta — пользовательские атрибуты, права, ACL и время. Порядок важен:
// атрибуты пишутся, пока файл открыт на запись правами; ACL — после прав,
// иначе права изменили бы его маску; время — последним.
func copyMeta(src, dst string, info fs.FileInfo) {
	attrs := listXattrs(src)
	set := func(prefix string) {
		for _, a := range attrs {
			if !strings.HasPrefix(a, prefix) {
				continue
			}
			if v, ok := getXattr(src, a); ok {
				unix.Lsetxattr(dst, a, v, 0)
			}
		}
	}
	set("user.")
	os.Chmod(dst, info.Mode().Perm())
	set("system.posix_acl_")
	os.Chtimes(dst, time.Time{}, info.ModTime())
}

// listXattrs — имена расширенных атрибутов файла; ФС их не хранит — nil.
func listXattrs(p string) []string {
	n, err := unix.Llistxattr(p, nil)
	if err != nil || n == 0 {
		return nil
	}
	buf := make([]byte, n)
	if n, err = unix.Llistxattr(p, buf); err != nil {
		return nil
	}
	return strings.Split(strings.TrimRight(string(buf[:n]), "\x00"), "\x00")
}

// getXattr — значение атрибута.
func getXattr(p, name string) ([]byte, bool) {
	n, err := unix.Lgetxattr(p, name, nil)
	if err != nil {
		return nil, false
	}
	buf := make([]byte, n)
	if n > 0 {
		if n, err = unix.Lgetxattr(p, name, buf); err != nil {
			return nil, false
		}
	}
	return buf[:n], true
}

// forceRemove — удалить недоделанную копию, даже если в ней уже есть
// папки без права записи.
func forceRemove(p string) {
	filepath.WalkDir(p, func(q string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			os.Chmod(q, 0o700)
		}
		return nil
	})
	os.RemoveAll(p)
}

// renameFn — перенос в пределах диска. Seam для тестов: подменяется на
// «всегда EXDEV», чтобы проверить путь на другой диск.
var renameFn = renameNoReplace

// renameNoReplace — новое имя, которое ничего не перезаписывает: на месте
// dst что-то есть — отказ «file exists». Проверка и перенос — одно действие
// ядра (RENAME_NOREPLACE); ФС так не умеет — проверка, потом перенос.
func renameNoReplace(src, dst string) error {
	err := unix.Renameat2(unix.AT_FDCWD, src, unix.AT_FDCWD, dst, unix.RENAME_NOREPLACE)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, unix.EEXIST):
		err = fs.ErrExist
	case errors.Is(err, unix.EINVAL), errors.Is(err, unix.ENOSYS):
		if !exists(dst) {
			return os.Rename(src, dst)
		}
		err = fs.ErrExist
	}
	return &os.LinkError{Op: "rename", Old: src, New: dst, Err: err}
}

// Move — перемещение; на месте dst что-то есть — отказ «file exists». В
// пределах диска — новым именем (мгновенно). На другой диск — копия
// (moveCopy), она записывается на диск, и только потом удаляется оригинал
// (dropOriginal).
func Move(src, dst string, j *job) error {
	c, err := moveCopy(src, dst, j)
	if err != nil || c == nil {
		return err
	}
	return c.dropOriginal(syncDisk(dst, j))
}

// moveCopy — первая половина переноса. В пределах диска — это весь
// перенос, ответ nil. На другой диск — копия на месте, оригинал ещё цел:
// его удалит dropOriginal, когда копия точно на диске (syncDisk). Половины
// разделены, чтобы много файлов ждали диск один раз, а не каждый свой.
//
// Смонтированный диск так не переносится: «удаление оригинала» стёрло бы
// его. Оригинал, который нельзя будет удалить (нет прав), — отказ сразу,
// до копирования.
func moveCopy(src, dst string, j *job) (*copier, error) {
	err := renameFn(src, dst)
	if !errors.Is(err, unix.EXDEV) {
		return nil, err
	}
	if hasMount(src) {
		return nil, fmt.Errorf("%w: %s", errMount, filepath.Base(src))
	}
	if err := canRemove(src); err != nil {
		return nil, err
	}
	c, err := copyAny(src, dst, j)
	if c == nil {
		return nil, err
	}
	return c, nil // про пропущенные ссылки скажет dropOriginal
}

// dropOriginal — вторая половина переноса на другой диск: удалить
// оригинал, но лишь то, что скопировано и с тех пор не изменилось.
// Остальное остаётся на старом месте, ошибка — partError с kept. saved —
// записалась ли копия на диск (syncDisk): нет — оригинал цел.
func (c *copier) dropOriginal(saved error) error {
	if saved != nil {
		return &partError{what: "original kept, copy not saved, " + reason(saved), path: c.src, kept: true}
	}
	left := c.removeOriginal()
	switch {
	case len(c.skipped) > 0: // непереехавшие ссылки держат и свои папки
		return &partError{what: "links not moved", path: c.skipped[0], kept: true}
	case left != nil:
		return left
	}
	return nil
}

// canRemove — всё дерево можно будет удалить: в папку, где лежит p, и во
// все непустые папки внутри него есть право записи.
func canRemove(p string) error {
	check := func(dir string) error {
		if err := unix.Access(dir, unix.W_OK|unix.X_OK); err != nil {
			return &os.PathError{Op: "remove", Path: dir, Err: err}
		}
		return nil
	}
	if err := check(filepath.Dir(p)); err != nil {
		return err
	}
	last := "" // папка, проверенная последней: её содержимое идёт подряд
	return filepath.WalkDir(p, func(q string, _ fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		dir := filepath.Dir(q)
		if q == p || dir == last {
			return nil
		}
		last = dir
		return check(dir)
	})
}

// syncDisk — дождаться, пока всё записанное на диск, где лежит p, окажется
// на нём на самом деле, а не в памяти. Медленная флешка пишет минутами —
// ожидание можно отменить.
func syncDisk(p string, j *job) error {
	d, err := os.Open(filepath.Dir(p))
	if err != nil {
		return err
	}
	var stop <-chan struct{}
	if j != nil && j.ctx != nil {
		stop = j.ctx.Done()
	}
	if j != nil && j.op != nil {
		j.op.save(true)
		defer j.op.save(false)
	}
	done := make(chan error, 1)
	go func() {
		defer d.Close()
		done <- unix.Syncfs(int(d.Fd()))
	}()
	select {
	case err := <-done:
		return err
	case <-stop:
		return errCanceled
	}
}

// removeOriginal — удалить скопированное, от глубокого к верхнему. Файл,
// который успели изменить, и папка, где появилось новое, остаются; ответ —
// самое глубокое из оставшегося, nil — удалено всё.
func (c *copier) removeOriginal() *partError {
	var left *partError
	keep := func(what, path string) {
		if left == nil {
			left = &partError{what: what, path: path, kept: true}
		}
	}
	for i := len(c.items) - 1; i >= 0; i-- {
		it := c.items[i]
		now, err := os.Lstat(it.path)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			continue
		case err != nil:
			keep("original kept, "+reason(err), it.path)
			continue
		case !unchanged(it.info, now):
			keep("changed while moving, original kept", it.path)
			continue
		}
		if err := os.Remove(it.path); errors.Is(err, unix.ENOTEMPTY) {
			keep("new files while moving, original kept", it.path)
		} else if err != nil {
			keep("original kept, "+reason(err), it.path)
		}
	}
	return left
}

// unchanged — вещь та же, что была до копирования. У папки время меняется
// уже от того, что из неё удаляют, поэтому для неё — только «та же папка».
func unchanged(was, now fs.FileInfo) bool {
	if !os.SameFile(was, now) || was.Mode().Type() != now.Mode().Type() {
		return false
	}
	return was.IsDir() || was.Size() == now.Size() && was.ModTime().Equal(now.ModTime())
}
