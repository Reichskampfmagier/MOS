package main

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// Файл создан в дереве: Ctrl+Z в нём, пока ничего не набрано, отменяет создание.
func TestUnbornTree(t *testing.T) {
	lv := newSplit(t, 100, 20)
	b := lv.m.base
	lv.write()
	lv.settle()
	open := func(p string) func(model) bool {
		return func(m model) bool { return m.file == p && m.focus == focusEditor }
	}
	alt := func() { lv.typ(keyed("alt+left")); lv.settle() }
	alt()
	lv.typ(keyed("ctrl+a"), enterKey)
	lv.typ(txt("новая")...)
	lv.typ(enterKey)
	lv.pump("создан", open("новая.md"))
	lv.settle()
	lv.typ(keyed("ctrl+z"))
	lv.pump("отменён", func(m model) bool { return m.tabAt("новая.md") < 0 && m.focus == focusTree })
	if has(t, filepath.Join(b, "новая.md")) || lv.m.err != "" {
		t.Fatal(lv.m.err)
	}
	lv.typ(keyed("ctrl+shift+z"))
	lv.pump("возвращён", func(m model) bool { i := m.tree.index(); return i >= 0 && m.tree.rows[i].path == "новая.md" })
	lv.typ(enterKey)
	lv.pump("открыт", open("новая.md"))
	lv.settle()
	// Набрали и отменили — файл на месте, в дереве создание отменяется.
	lv.typ(txt("слово")...)
	lv.pump("набрано", func(model) bool { return lv.buf() == "слово" })
	lv.typ(keyed("ctrl+z"))
	lv.pump("стёрто", func(model) bool { return lv.buf() == "" })
	lv.typ(keyed("ctrl+z"))
	lv.pump("подсказка", func(m model) bool { return m.err == "to undo creation: ctrl+z in files" })
	if !has(t, filepath.Join(b, "новая.md")) {
		t.Fatal("файл пропал")
	}
	alt()
	lv.typ(keyed("ctrl+z"))
	lv.pump("отменён в дереве", func(m model) bool { return !has(t, filepath.Join(b, "новая.md")) && m.tabAt("новая.md") < 0 })
}

// Файл, открытый как обычно, Ctrl+Z не трогает; в read созданный тоже отменяется.
func TestUnbornOthers(t *testing.T) {
	lv := newSplit(t, 100, 20)
	lv.write()
	lv.settle()
	lv.typ(keyed("ctrl+z"), keyed("ctrl+z"))
	lv.settle()
	if lv.m.file == "" || !has(t, filepath.Join(lv.m.base, lv.m.file)) || lv.m.err != "" {
		t.Fatal(lv.m.file, lv.m.err)
	}
	lv.typ(keyed("ctrl+i"), keyed("alt+left"))
	lv.settle()
	lv.typ(keyed("ctrl+a"), enterKey)
	lv.typ(txt("вторая")...)
	lv.typ(enterKey)
	lv.pump("создан", func(m model) bool { return m.file == "вторая.md" && m.focus == focusEditor })
	lv.settle()
	lv.typ(keyed("ctrl+z"))
	lv.pump("отменён", func(m model) bool {
		return !has(t, filepath.Join(m.base, "вторая.md")) && m.tabAt("вторая.md") < 0
	})
}

// Создание не последнее в журнале: отменяется оно, а не то, что было после.
func TestJournalUncreate(t *testing.T) {
	b := treeBase(t)
	for _, p := range []string{"а1.md", "а2.md"} {
		if err := createIn(b, p, false); err != nil {
			t.Fatal(err)
		}
		if err := journalPush(b, step{Op: opCreate, To: p}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := journalUncreate(b, "а1.md"); err != nil || has(t, filepath.Join(b, "а1.md")) || !has(t, filepath.Join(b, "а2.md")) || journalLen(b) != 1 {
		t.Fatal(err)
	}
	put(t, b, "а2.md", "текст")
	if _, err := journalUncreate(b, "а2.md"); err == nil || !has(t, filepath.Join(b, "а2.md")) {
		t.Fatal("непустой файл удалён")
	}
	put(t, b, "а2.md", "\n") // всё стёрли
	if _, err := journalUncreate(b, "а2.md"); err != nil || has(t, filepath.Join(b, "а2.md")) {
		t.Fatal(err)
	}
	if _, err := journalUncreate(b, "нет.md"); err != errNothingToUndo {
		t.Fatal(err)
	}
}

func born(t *testing.T, b, p string) time.Time {
	t.Helper()
	var e entry
	statEntry(filepath.Join(b, p), &e)
	if e.btime.IsZero() {
		t.Skip("диск не хранит дату создания")
	}
	return e.btime
}

// Дата создания переживает запись из таблицы.
func TestCreatedKept(t *testing.T) {
	b := treeBase(t)
	put(t, b, "д.md", "1")
	was := born(t, b, "д.md")
	for _, s := range []string{"2", "3"} {
		time.Sleep(20 * time.Millisecond)
		if err := writeIn(b, "д.md", s); err != nil {
			t.Fatal(err)
		}
		if at := born(t, b, "д.md"); !at.Equal(was) {
			t.Fatal(at, was)
		}
	}
	// Переименование — с пометкой; негодная или поздняя пометка не в счёт.
	os.Rename(filepath.Join(b, "д.md"), filepath.Join(b, "е.md"))
	if at := born(t, b, "е.md"); !at.Equal(was) {
		t.Fatal(at)
	}
	put(t, b, "ж.md", "1")
	real := born(t, b, "ж.md")
	for _, s := range []string{"вчера", "-5", strconv.FormatInt(time.Now().Add(time.Hour).UnixNano(), 10)} {
		if err := unix.Setxattr(filepath.Join(b, "ж.md"), CreatedMark, []byte(s), 0); err != nil {
			t.Skip(err)
		}
		if at := born(t, b, "ж.md"); !at.Equal(real) {
			t.Fatal(s, at)
		}
	}
}

// И запись из Neovim, вперемешку с записью из таблицы.
func TestCreatedKeptNvim(t *testing.T) {
	lv := newLive(t, "один\n", 80, 12)
	b, p := lv.m.base, lv.m.file
	was := born(t, b, p)
	lv.write()
	lv.settle()
	for _, s := range []string{"а", "б"} {
		time.Sleep(20 * time.Millisecond)
		lv.typ(txt(s)...)
		lv.pump("сохранено", func(model) bool { return fileHasText(b, p, s) })
		if at := born(t, b, p); !at.Equal(was) {
			t.Fatal(at, was)
		}
	}
	if err := writeIn(b, p, "из таблицы\n"); err != nil || !born(t, b, p).Equal(was) {
		t.Fatal(err, born(t, b, p), was)
	}
}
