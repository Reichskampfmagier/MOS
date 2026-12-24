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
)

// Корзина на экране (T): всё, что лежит в корзине диска, на котором
// открытая папка, откуда бы оно ни было удалено. Список, поиск, выделение
// и вход в папки — те же, что и в обычной папке; F возвращает на прежнее
// место, X удаляет насовсем. T или Esc — обратно в папку.
//
// Ссылка из корзины не открывается как папка: она ведёт к настоящим
// файлам, и X удалил бы их.

// binView — открытая корзина.
type binView struct {
	dir string // папка корзины (в ней files и info)
	// Куда вернуться: папка, имя под курсором, её сортировка.
	back, backOn string
	sortKey      string
	sortAsc      bool
}

// files — папка, где лежит само удалённое.
func (b *binView) files() string { return filepath.Join(b.dir, "files") }

// binRoot — открыта корзина, и не папка внутри неё: у строк известно,
// откуда они и когда удалены.
func (m model) binRoot() bool { return m.bin != nil && m.dir == m.bin.files() }

// binOff — клавиши, которые в корзине ничего не делают: переходить в неё,
// вырезать, вставлять и переименовывать там нечего.
var binOff = []string{"enter", "n", "ctrl+x", "ctrl+v"}

// toggleBin — T: открыть корзину или вернуться из неё.
func (m *model) toggleBin() {
	if m.bin != nil {
		m.closeBin()
		return
	}
	// Папку, где мы стоим, могли удалить — корзина того же диска.
	tdir, err := trashOf(realPath(nearest(m.dir)))
	if err == nil {
		err = checkTrash(tdir)
	}
	if err != nil {
		m.err = "trash: " + say(err)
		return
	}
	bin := &binView{dir: tdir, back: m.dir, backOn: m.cursorName(), sortKey: m.sortKey, sortAsc: m.sortAsc}
	m.sortKey, m.sortAsc = "dtime", sortDefaultAsc("dtime")
	delete(m.memo, bin.files()) // открывается всегда сверху: там удалённое последним
	m.gotoDir(bin.files(), "", bin)
}

// closeBin — вернуться из корзины в папку, откуда её открыли.
func (m *model) closeBin() {
	b := m.bin
	m.sortKey, m.sortAsc = b.sortKey, b.sortAsc
	m.gotoDir(b.back, b.backOn, nil)
}

// binPath — путь для верхней линии: папка корзины, без служебной files.
func (m model) binPath() string {
	return filepath.Join(m.bin.dir, strings.TrimPrefix(m.dir, m.bin.files()))
}

// readBin — список папки корзины: ссылки — не папки. В самой корзине у
// каждой вещи — прежнее имя, откуда она и когда удалена; сведений нет —
// имя в корзине и прочерки. Корзины ещё нет — она пуста.
func readBin(tdir, dir string) ([]entry, error) {
	list, err := readDirFn(dir)
	root := dir == filepath.Join(tdir, "files")
	if root && errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	for i := range list {
		e := &list[i]
		if e.link {
			e.dir = false
		}
		if !root {
			continue
		}
		orig, when, err := readInfo(tdir, e.name)
		e.deleted = when
		if err == nil {
			e.title, e.from = filepath.Base(orig), displayPath(filepath.Dir(orig))
		}
	}
	return list, err
}

// binPlace — куда вернуть src из корзины tdir: удалённое — на его место,
// вещь изнутри удалённой папки — туда, где она в той папке лежала.
func binPlace(tdir, src string) (string, error) {
	if err := inBin(tdir, src); err != nil {
		return "", err
	}
	rel, err := filepath.Rel(filepath.Join(tdir, "files"), src)
	if err != nil {
		return "", err
	}
	top, inner, _ := strings.Cut(rel, "/")
	orig, err := TrashInfo(tdir, top)
	if errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("its place is unknown: %s", top)
	} else if err != nil {
		return "", err
	}
	if err := checkPlace(tdir, orig); err != nil {
		return "", err
	}
	return filepath.Join(orig, inner), nil
}

// inBin — p и правда лежит в корзине tdir: папку на пути к нему не
// подменили ссылкой наружу.
func inBin(tdir, p string) error {
	files := filepath.Join(tdir, "files")
	if err := checkTrash(tdir); err != nil {
		return err
	}
	if p == files || !within(realPath(filepath.Dir(p)), realPath(files)) {
		return fmt.Errorf("not in trash: %s", filepath.Base(p))
	}
	return nil
}

// restore — F в корзине: вернуть на место выделенное, а без выделения —
// строку под курсором. Вопроса нет: Ctrl+Z кладёт всё обратно в корзину.
// Место занято — меню совпадения, как при вставке.
func (m *model) restore() {
	if m.busy() {
		return
	}
	paths := m.targetPaths()
	if len(paths) == 0 {
		return
	}
	tdir, touch := m.bin.dir, m.touch
	m.runOp("restore", func(j *job) func(*model) {
		p := pending{what: "restore", bin: tdir, cut: true, touch: touch}
		var todo []transfer
		for _, src := range paths {
			dst, err := binPlace(tdir, src)
			if err != nil {
				p.fails.add(err)
				continue
			}
			todo = append(todo, transfer{src: src, dst: dst, mkdir: true})
		}
		// Папка — раньше того, что удалили из неё отдельно: иначе её место
		// займёт папка, созданная для этого файла.
		slices.SortStableFunc(todo, func(a, b transfer) int { return cmpString(a.dst, b.dst) })
		todo, p.collide = splitTaken(todo)
		p.done = settle(tdir, pasteAll(todo, true, j, &p.fails))
		if j.canceled() != nil {
			p.collide = nil
		}
		return func(m *model) {
			m.reload()
			m.report(p.fails.text())
			if len(p.collide) == 0 {
				m.pushPasted(p.done)
				return
			}
			m.pend = p
		}
	})
}

// splitTaken — что можно переносить сразу, а что ждёт решения: место
// занято или на него уже собирается другая вещь из этих же.
func splitTaken(all []transfer) (free, collide []transfer) {
	taken := map[string]bool{}
	for _, t := range all {
		if exists(t.dst) || taken[t.dst] {
			collide = append(collide, t)
			continue
		}
		taken[t.dst] = true
		free = append(free, t)
	}
	return free, collide
}

// settle — вернувшееся из корзины tdir: сведения о нём там больше не
// нужны. Они запоминаются: отмена вернёт в корзину и вещь, и их.
func settle(tdir string, done []pastedFile) []pastedFile {
	for i := range done {
		p := &done[i]
		p.back = true
		if !p.cut || filepath.Dir(p.src) != filepath.Join(tdir, "files") {
			continue // вещь осталась в корзине или лежала внутри папки
		}
		path := infoPath(tdir, filepath.Base(p.src))
		if data, err := os.ReadFile(path); err == nil {
			p.info = data
			os.Remove(path)
		}
	}
	return done
}

// purge — Enter на «delete forever?» в корзине: удалить насовсем (в фоне).
func (m *model) purge(paths []string) {
	tdir := m.bin.dir
	m.runOp("delete", func(j *job) func(*model) {
		var f fails
		for _, p := range paths {
			if j.canceled() != nil {
				break
			}
			f.add(purgeOne(tdir, p))
		}
		return func(m *model) {
			m.reload()
			m.report(f.text())
		}
	})
}

// purgeOne — удалить p из корзины насовсем: сначала саму вещь, потом
// сведения о ней — не удалилась, и её по-прежнему видно и можно вернуть.
// Папки «только для чтения» внутри удалению не мешают.
func purgeOne(tdir, p string) error {
	if err := inBin(tdir, p); err != nil {
		return err
	}
	if hasMount(p) {
		return fmt.Errorf("%w: %s", errMount, filepath.Base(p))
	}
	if err := os.RemoveAll(p); err != nil {
		if forceRemove(p); exists(p) {
			return err
		}
	}
	if filepath.Dir(p) == filepath.Join(tdir, "files") {
		os.Remove(infoPath(tdir, filepath.Base(p)))
	}
	return nil
}

// nearest — dir, а если её больше нет — ближайшая папка выше, которая есть.
func nearest(dir string) string {
	for !exists(dir) && filepath.Dir(dir) != dir {
		dir = filepath.Dir(dir)
	}
	return dir
}

// parseDeleted — DeletionDate из сведений: местное время без пояса; не
// разобралось — нуль («—»).
func parseDeleted(s string) time.Time {
	t, err := time.ParseInLocation("2006-01-02T15:04:05", strings.TrimSpace(s), time.Local)
	if err != nil {
		return time.Time{}
	}
	return t
}
