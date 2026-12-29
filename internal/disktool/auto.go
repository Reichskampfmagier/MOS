package disktool

import (
	"cmp"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// AutoHome — ежедневная очистка /home по настройкам a.
func (s Sys) AutoHome(a Auto) (freed int64, err error) {
	if a.Trash > 0 {
		freed, err = s.cleanTrash(a.Trash)
	}
	if a.Caches > 0 {
		n, cerr := s.cleanUnused(a.Caches)
		freed, err = freed+n, cmp.Or(err, cerr)
	}
	return freed, err
}

// AutoRoot — ежедневная очистка / по настройкам a.
func (s Sys) AutoRoot(a Auto) (freed int64, err error) {
	add := func(n int64, cerr error) { freed, err = freed+n, cmp.Or(err, cerr) }
	if a.Logs > 0 {
		add(s.CleanLogs(a.Logs))
		add(s.CleanCrashes(a.Logs))
	}
	if a.Packages > 0 {
		add(s.CleanPackages(a.Packages))
	}
	if a.Orphans {
		add(s.CleanOrphans(""))
	}
	return freed, err
}

// recordsReads — диск под dir помнит, когда файлы читали.
func recordsReads(dir string) bool {
	var fs unix.Statfs_t
	err := unix.Statfs(dir, &fs)
	for err == unix.ENOENT && dir != "/" { // папки ещё нет — диск той, где она появится
		dir = filepath.Dir(dir)
		err = unix.Statfs(dir, &fs)
	}
	return err == nil && fs.Flags&unix.ST_NOATIME == 0
}

// cleanUnused убирает кэши, которые программы не трогали days дней.
func (s Sys) cleanUnused(days int) (freed int64, err error) {
	if !s.Reads(s.Cache) {
		// Система не помнит, когда файлы читали: нужный кэш не отличить.
		return 0, errors.New("unused caches: this disk does not record when files are read")
	}
	open, old := s.openFiles(), s.Now().AddDate(0, 0, -days)
	for _, p := range s.cacheDirs() {
		if open.uses(p, s.cacheName(p)) || !newest(p).Before(old) {
			continue
		}
		n, rerr := remove(p)
		freed, err = freed+n, cmp.Or(err, rerr)
	}
	return freed, err
}

// newest — когда path последний раз трогали: запись или чтение файлов. У
// папок — только запись: читаем их и мы сами. Не прочесть — «только что».
func newest(path string) time.Time {
	st, ok := lstat(path)
	if !ok {
		return time.Now()
	}
	t := time.Unix(st.Mtim.Unix())
	if !isDir(st) {
		if a := time.Unix(st.Atim.Unix()); a.After(t) && st.Mode&syscall.S_IFMT == syscall.S_IFREG {
			return a
		}
		return t
	}
	names, err := readNames(path)
	if err != nil {
		return time.Now()
	}
	for _, n := range names {
		if k := newest(filepath.Join(path, n)); k.After(t) {
			t = k
		}
	}
	return t
}

// cleanTrash убирает из корзины то, что лежит в ней дольше days дней. Когда
// удалили, неизвестно — не трогаем.
func (s Sys) cleanTrash(days int) (freed int64, err error) {
	info, files := filepath.Join(s.trash(), "info"), filepath.Join(s.trash(), "files")
	if !s.hasTrash() || !realDir(info) || !realDir(files) {
		return 0, nil
	}
	names, err := readNames(info)
	old := s.Now().AddDate(0, 0, -days)
	for _, n := range names {
		name, ok := strings.CutSuffix(n, ".trashinfo")
		if !ok || name == "" || name == "." || name == ".." {
			continue
		}
		if at, ok := deletedAt(filepath.Join(info, n)); !ok || !at.Before(old) {
			continue
		}
		k, rerr := remove(filepath.Join(files, name))
		freed, err = freed+k, cmp.Or(err, rerr)
		if rerr != nil {
			continue // запись остаётся: файл ещё в корзине
		}
		k, rerr = remove(filepath.Join(info, n))
		freed, err = freed+k, cmp.Or(err, rerr)
	}
	return freed, err
}

func deletedAt(info string) (time.Time, bool) {
	b, err := os.ReadFile(info)
	if err != nil {
		return time.Time{}, false
	}
	for line := range strings.Lines(string(b)) {
		if v, ok := strings.CutPrefix(line, "DeletionDate="); ok {
			t, err := time.ParseInLocation("2006-01-02T15:04:05", strings.TrimSpace(v), time.Local)
			return t, err == nil
		}
	}
	return time.Time{}, false
}
