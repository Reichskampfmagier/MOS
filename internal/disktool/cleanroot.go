package disktool

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
)

// Очистка системы: зовёт её только помощник с правами root. Что удалить,
// каждый раз считается заново, снаружи не приходит ни путей, ни имён.

var errPacmanBusy = errors.New("pacman is running, packages were not touched")

// Digest — короткая подпись списка сирот: помощник по ней видит, тот ли это
// список, который показали человеку.
func Digest(names []string) string {
	h := sha256.Sum256([]byte(strings.Join(names, "\n")))
	return hex.EncodeToString(h[:8])
}

// CleanPackages оставляет в кэше pacman установленную версию и keep старых.
func (s Sys) CleanPackages(keep int) (freed int64, err error) {
	if s.Busy() {
		return 0, errPacmanBusy
	}
	return s.freed(s.oldPackages(keep), func() (err error) {
		for _, args := range packageArgs(keep) {
			err = cmp.Or(err, s.Do("paccache", append([]string{"-r"}, args...)...))
		}
		return err
	})
}

// CleanLogs убирает журналы старше days дней.
func (s Sys) CleanLogs(days int) (freed int64, err error) {
	return s.freed(s.oldLogs(days), func() error {
		return s.Do("journalctl", "--quiet", "--vacuum-time="+strconv.Itoa(days)+"d")
	})
}

// CleanCrashes убирает отчёты о падениях старше days дней.
func (s Sys) CleanCrashes(days int) (freed int64, err error) {
	for _, p := range s.crashes(days) {
		n, rerr := remove(p)
		freed, err = freed+n, cmp.Or(err, rerr)
	}
	return freed, err
}

// CleanOrphans удаляет сирот. digest — подпись показанного списка; за это
// время он изменился — ничего не удаляется. Пусто — удалить тех, кто есть
// (автоочистка).
func (s Sys) CleanOrphans(digest string) (freed int64, err error) {
	if s.Busy() {
		return 0, errPacmanBusy
	}
	names, size := s.orphans()
	if len(names) == 0 {
		return 0, nil
	}
	if digest != "" && digest != Digest(names) {
		return 0, errors.New("the list of orphans has changed, look at it again")
	}
	if err := s.Do("pacman", append([]string{"-Rns", "--noconfirm", "--"}, names...)...); err != nil {
		return 0, err
	}
	return size, nil
}

// freed — сколько из files исчезло после do. Удалять нечего — do не
// зовётся.
func (s Sys) freed(files []string, do func() error) (int64, error) {
	before := total(files)
	if len(files) == 0 {
		return 0, nil
	}
	err := do()
	return before - total(files), err
}
