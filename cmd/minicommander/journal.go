package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// errNothingToUndo — отменять нечего.
var errNothingToUndo = errors.New("nothing to undo")

// opEntry — одна отменяемая операция: desc коротко (для сводки),
// check проверяет, что мир не изменился с момента операции,
// undo возвращает всё, как было. Сорвалось посередине — rest хранит то,
// что осталось отменить: повтор не споткнётся об уже отменённое.
type opEntry struct {
	desc  string
	check func() error
	undo  func(j *job) (rest *opEntry, err error)
}

// journal — стек операций для Ctrl+Z. Живёт в модели, только в памяти:
// с закрытием проводника исчезает (хранение между запусками — открытый
// вопрос автора). Многофайловая операция — одна запись: отменяется целиком.
type journal struct {
	entries []opEntry
}

func (j *journal) push(e opEntry) { j.entries = append(j.entries, e) }

// peek — последняя запись (не снимая).
func (j *journal) peek() (opEntry, bool) {
	if len(j.entries) == 0 {
		return opEntry{}, false
	}
	return j.entries[len(j.entries)-1], true
}

// pop — снять последнюю запись.
func (j *journal) pop() {
	if len(j.entries) > 0 {
		j.entries = j.entries[:len(j.entries)-1]
	}
}

// undone — итог отмены последней записи: вышло — запись снята; сорвалось
// посередине — вместо неё то, что осталось; отказ — запись как была.
func (j *journal) undone(rest *opEntry, err error) {
	if err == nil {
		j.pop()
	} else if rest != nil {
		j.pop()
		j.push(*rest)
	}
}

// undoEntry — проверить и отменить запись (журнал не трогает: так это
// можно делать в фоне, а снять запись — потом, в модели).
func undoEntry(e opEntry, j *job) (rest *opEntry, err error) {
	if e.check != nil {
		if err := e.check(); err != nil {
			return nil, fmt.Errorf("cannot undo %q: %w", e.desc, err)
		}
	}
	if rest, err = e.undo(j); err != nil {
		return rest, fmt.Errorf("undo %q: %w", e.desc, err)
	}
	return nil, nil
}

// pastedFile — одна вставленная вещь: откуда (src), куда (dst), вырезана
// ли; old — то, что было на месте dst и ушло в корзину (замена). file,
// size, mtime — снимок вставленного файла: отмена не тронет файл, который
// успели изменить.
type pastedFile struct {
	src, dst string
	cut      bool
	old      *trashed
	file     bool
	size     int64
	mtime    time.Time
	gone     bool // вставленное уже отменено, осталось вернуть old

	// Вернулось из корзины (F там): src — место в ней, info — сведения о
	// вещи, снятые с неё (пусто — лежала внутри удалённой папки).
	back bool
	info []byte
}

// binInfo — где лежали сведения о вернувшемся из корзины.
func (p pastedFile) binInfo() string {
	return infoPath(filepath.Dir(filepath.Dir(p.src)), filepath.Base(p.src))
}

// unmove — переехавшее едет обратно. В корзину — как при удалении: сначала
// сведения, потом сама вещь.
func (p pastedFile) unmove(j *job) error {
	if p.info == nil {
		return Move(p.dst, p.src, j)
	}
	if err := prepareTrash(filepath.Dir(filepath.Dir(p.src))); err != nil {
		return err
	}
	f, err := os.OpenFile(p.binInfo(), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(p.info)
	if err = errors.Join(err, f.Close()); err == nil {
		err = Move(p.dst, p.src, j)
	}
	if err != nil && !exists(p.src) {
		os.Remove(p.binInfo())
	}
	return err
}

// pastedOf — запись о вставке со снимком вставленного.
func pastedOf(src, dst string, cut bool, old *trashed) pastedFile {
	p := pastedFile{src: src, dst: dst, cut: cut, old: old}
	if st, err := os.Lstat(dst); err == nil && st.Mode().IsRegular() {
		p.file, p.size, p.mtime = true, st.Size(), st.ModTime()
	}
	return p
}

// check — вставленное на месте (файл — как в снимке), вырезанного на
// старом месте нет, заменённое в корзине.
func (p pastedFile) check() error {
	if !p.gone {
		if p.cut {
			if err := goneCheck(p.src); err != nil {
				return err
			}
			if p.info != nil {
				if err := goneCheck(p.binInfo()); err != nil {
					return err
				}
			}
		}
		if p.file {
			if err := statCheck(p.dst, p.size, p.mtime); err != nil {
				return err
			}
		} else if _, err := os.Lstat(p.dst); err != nil {
			return err
		}
	}
	if p.old != nil {
		return p.old.check()
	}
	return nil
}

// undo — вырезанное едет обратно, копия уходит в корзину (не насовсем),
// заменённое возвращается из корзины. Поверх ничего не пишется.
func (p *pastedFile) undo(j *job) error {
	if !p.gone {
		var err error
		if p.cut {
			err = p.unmove(j)
		} else {
			_, err = trashOne(p.dst)
		}
		if err != nil {
			return err
		}
		p.gone = true
	}
	if p.old != nil {
		return p.old.restore()
	}
	return nil
}

// pastedEntry — запись журнала вставки или возвращения из корзины. Отмена
// — с конца.
func pastedEntry(items []pastedFile) opEntry {
	desc := "pasted"
	if items[0].back {
		desc = "restored"
	}
	return opEntry{
		desc: desc,
		check: func() error {
			// Одна вставка могла положить на одно место две вещи подряд:
			// первую тогда сменила вторая, и лежит она в корзине.
			later := map[string]bool{}
			for i := len(items) - 1; i >= 0; i-- {
				it := items[i]
				if later[it.dst] {
					if it.cut {
						if err := goneCheck(it.src); err != nil {
							return err
						}
					}
					it.gone = true // само место проверила следующая
				}
				if err := it.check(); err != nil {
					return err
				}
				later[it.dst] = true
			}
			return nil
		},
		undo: func(j *job) (*opEntry, error) {
			for i := len(items) - 1; i >= 0; i-- {
				it := items[i]
				if err := j.canceled(); err != nil {
					rest := pastedEntry(items[:i+1])
					return &rest, err
				}
				if err := it.undo(j); err != nil {
					rest := pastedEntry(append(items[:i:i], it))
					return &rest, err
				}
			}
			return nil, nil
		},
	}
}

// deletedEntry — запись журнала удаления в корзину (X): проверка — на
// старых местах пусто, вещи в корзине на месте; отмена — вернуть.
func deletedEntry(items []trashed) opEntry {
	return opEntry{
		desc: "deleted",
		check: func() error {
			for _, t := range items {
				if err := goneCheck(t.orig); err != nil {
					return err
				}
				if err := t.check(); err != nil {
					return err
				}
			}
			return nil
		},
		undo: func(j *job) (*opEntry, error) {
			for i, t := range items {
				if err := j.canceled(); err != nil {
					rest := deletedEntry(items[i:])
					return &rest, err
				}
				if err := t.restore(); err != nil {
					rest := deletedEntry(items[i:])
					return &rest, err
				}
			}
			return nil, nil
		},
	}
}

// renamedEntry — запись журнала переименования: проверка — новое имя на
// месте, старого нет (при смене регистра на FAT это одно имя); отмена —
// вернуть старое имя, ничего не затирая.
func renamedEntry(src, dst string, same bool) opEntry {
	return opEntry{
		desc: "renamed",
		check: func() error {
			if !same {
				if err := goneCheck(src); err != nil {
					return err
				}
			}
			_, err := os.Lstat(dst)
			return err
		},
		undo: func(j *job) (*opEntry, error) {
			if same {
				return nil, os.Rename(dst, src)
			}
			return nil, renameFn(dst, src)
		},
	}
}

// statCheck — файл на месте, размер и время изменения как в снимке.
func statCheck(path string, size int64, mtime time.Time) error {
	st, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if st.Size() != size {
		return fmt.Errorf("size changed: %s", filepath.Base(path))
	}
	if !st.ModTime().Equal(mtime) {
		return fmt.Errorf("modified time changed: %s", filepath.Base(path))
	}
	return nil
}

// goneCheck — файла там нет.
func goneCheck(path string) error {
	_, err := os.Lstat(path)
	if err == nil {
		return fmt.Errorf("already exists: %s", filepath.Base(path))
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}
