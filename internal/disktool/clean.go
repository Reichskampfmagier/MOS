package disktool

import (
	"cmp"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

// remove удаляет path целиком, не ходя по ссылкам и на другие диски.
// Возвращает, сколько места освободилось. Не удалилось что-то одно —
// остальное всё равно удаляется, ошибка — первая.
func remove(path string) (freed int64, err error) {
	st, ok := lstat(path)
	if !ok {
		return 0, nil // уже нет
	}
	mnt := mountID(path)
	if mnt == 0 {
		return 0, errors.New("cannot tell which disk holds " + path)
	}
	return removeOn(path, st, mnt)
}

func removeOn(path string, st *syscall.Stat_t, mnt uint64) (freed int64, err error) {
	if mountID(path) != mnt {
		return 0, errors.New("something else is mounted at " + path)
	}
	if isDir(st) {
		if st.Mode&0o700 != 0o700 {
			_ = os.Chmod(path, 0o700) // папки только для чтения бывают в кэшах сборки
		}
		names, rerr := readNames(path)
		err = rerr
		for _, name := range names {
			p := filepath.Join(path, name)
			if kst, ok := lstat(p); ok {
				n, kerr := removeOn(p, kst, mnt)
				freed, err = freed+n, cmp.Or(err, kerr)
			}
		}
		if err != nil {
			return freed, err
		}
	}
	if rerr := os.Remove(path); rerr != nil && !errors.Is(rerr, fs.ErrNotExist) {
		return freed, rerr
	}
	if isDir(st) || st.Nlink <= 1 {
		freed += st.Blocks * 512
	}
	return freed, nil
}

// CleanHome очищает строку /home. Каждый путь проверяется заново: это всё
// ещё кэш одной программы (cleanable), и программа не работает.
func (s Sys) CleanHome(it Item) (freed int64, err error) {
	switch it.Kind {
	case Trash:
		if !s.hasTrash() {
			return 0, nil
		}
		for _, d := range []string{"files", "info", "expunged"} {
			dir := filepath.Join(s.trash(), d)
			if !realDir(dir) {
				continue
			}
			names, _ := readNames(dir)
			for _, n := range names {
				k, rerr := remove(filepath.Join(dir, n))
				freed, err = freed+k, cmp.Or(err, rerr)
			}
		}
		return freed, err
	case Yay, Cache, Caches:
		open := s.openFiles()
		for _, p := range it.Paths {
			if !s.cleanable(p) {
				continue
			}
			if open.uses(p, s.cacheName(p)) {
				err = cmp.Or(err, errors.New(s.cacheName(p)+" is in use"))
				continue
			}
			n, rerr := remove(p)
			freed, err = freed+n, cmp.Or(err, rerr)
		}
		return freed, err
	}
	return 0, errors.New("unknown item " + string(it.Kind))
}
