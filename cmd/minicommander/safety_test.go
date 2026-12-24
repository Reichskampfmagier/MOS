package main

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// otherDiskMoves — перенос идёт как на другой диск: копия, потом удаление.
func otherDiskMoves(t *testing.T) {
	t.Helper()
	real := renameFn
	t.Cleanup(func() { renameFn = real })
	renameFn = func(string, string) error { return unix.EXDEV }
}

// names — что лежит в папке.
func names(t *testing.T, dir string) string {
	t.Helper()
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range ents {
		out = append(out, e.Name())
	}
	return strings.Join(out, " ")
}

// once — report, который делает f при первом сообщении о ходе: посреди копии.
func once(f func()) *job {
	did := false
	return &job{report: func(int64, int64) {
		if !did {
			did = true
			f()
		}
	}}
}

// Пока идёт копия, под настоящим именем ничего нет — только временное;
// в конце — только настоящее.
func TestCopyTempName(t *testing.T) {
	dir := t.TempDir()
	tree(t, dir, map[string]string{"big.bin": strings.Repeat("x", 3*copyChunk)})
	to := filepath.Join(dir, "to")
	os.Mkdir(to, 0o755)
	var during string
	if err := CopyAny(filepath.Join(dir, "big.bin"), filepath.Join(to, "big.bin"), once(func() { during = names(t, to) })); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(during, "big.bin.part-") {
		t.Fatalf("посреди копии: %q", during)
	}
	if got := names(t, to); got != "big.bin" {
		t.Fatalf("после копии: %q", got)
	}
}

// Пока шла копия, другая программа заняла место: чужое цело, копия — отказ,
// временного не осталось.
func TestCopyKeepsForeign(t *testing.T) {
	dir := t.TempDir()
	tree(t, dir, map[string]string{"src/a": "a", "src/b": "b"})
	dst := filepath.Join(dir, "to", "src")
	os.Mkdir(filepath.Dir(dst), 0o755)
	err := CopyAny(filepath.Join(dir, "src"), dst, once(func() { tree(t, dst, map[string]string{"precious": "чужое"}) }))
	if !errors.Is(err, fs.ErrExist) {
		t.Fatalf("err %v", err)
	}
	if readStr(filepath.Join(dst, "precious")) != "чужое" || names(t, filepath.Dir(dst)) != "src" {
		t.Fatalf("чужое %q, рядом %q", readStr(filepath.Join(dst, "precious")), names(t, filepath.Dir(dst)))
	}
}

// Перенос на другой диск: дописанное и изменённое за время копии остаётся
// на старом месте, скопированное удаляется; об этом сказано.
func TestMoveKeepsChanged(t *testing.T) {
	otherDiskMoves(t)
	dir := t.TempDir()
	tree(t, dir, map[string]string{"src/a": "a", "src/b": "b", "src/sub/c": "c", "src/z": "z"})
	src := filepath.Join(dir, "src")
	err := Move(src, filepath.Join(dir, "dst"), once(func() {
		os.WriteFile(filepath.Join(src, "new"), []byte("новое"), 0o644)
		os.WriteFile(filepath.Join(src, "a"), []byte("изменено"), 0o644)
	}))
	var part *partError
	if !errors.As(err, &part) || !part.kept {
		t.Fatalf("err %v", err)
	}
	if got := names(t, src); got != "a new" || readStr(filepath.Join(src, "a")) != "изменено" {
		t.Fatalf("на старом месте: %q", got)
	}
	if got := names(t, filepath.Join(dir, "dst")); !strings.HasPrefix(got, "a b") || !strings.HasSuffix(got, "sub z") {
		t.Fatalf("копия: %q", got)
	}
}

// Часть папки удалить нельзя: перенос на другой диск отказывает сразу,
// ничего не скопировав и не удалив.
func TestMoveNoRight(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root может всё")
	}
	otherDiskMoves(t)
	dir := t.TempDir()
	tree(t, dir, map[string]string{"src/a": "a", "src/ro/b": "b"})
	ro := filepath.Join(dir, "src", "ro")
	os.Chmod(ro, 0o555)
	t.Cleanup(func() { os.Chmod(ro, 0o755) })
	err := Move(filepath.Join(dir, "src"), filepath.Join(dir, "dst"), nil)
	if !errors.Is(err, unix.EACCES) || names(t, dir) != "src" || names(t, filepath.Join(dir, "src")) != "a ro" {
		t.Fatalf("err %v, рядом %q", err, names(t, dir))
	}
}

// Копия готова, а оригинал удалился не весь: в журнале — копия с заменой,
// Ctrl+Z возвращает заменённое.
func TestLeftoverUndo(t *testing.T) {
	_, dir := homeTrash(t)
	tree(t, dir, map[string]string{"a/f": "новое", "b/f": "старое"})
	src, dst := filepath.Join(dir, "a", "f"), filepath.Join(dir, "b", "f")
	old, err := trashOne(dst)
	if err != nil {
		t.Fatal(err)
	}
	real := renameFn
	renameFn = func(string, string) error { return unix.EXDEV }
	var f fails
	done := pasteAll([]transfer{{src: src, dst: dst, old: &old}}, true, once(func() { os.WriteFile(src, []byte("изменено, длиннее"), 0o644) }), &f)
	renameFn = real
	if len(done) != 1 || f.n != 1 || done[0].cut {
		t.Fatalf("%+v %+v", done, f)
	}
	if _, err := undoEntry(pastedEntry(done), nil); err != nil {
		t.Fatal(err)
	}
	if readStr(dst) != "старое" || readStr(src) != "изменено, длиннее" {
		t.Fatalf("dst %q src %q", readStr(dst), readStr(src))
	}
}

// Жёсткие ссылки, дыры и пользовательские атрибуты переживают копию.
func TestCopyKeepsLinksHolesAttrs(t *testing.T) {
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "src"), filepath.Join(dir, "dst")
	tree(t, src, map[string]string{"one": "1"})
	os.Link(filepath.Join(src, "one"), filepath.Join(src, "two"))
	attr := unix.Setxattr(filepath.Join(src, "one"), "user.note", []byte("hi"), 0) == nil
	os.Chmod(filepath.Join(src, "one"), 0o400)
	f, err := os.Create(filepath.Join(src, "holes"))
	if err != nil {
		t.Fatal(err)
	}
	f.WriteAt([]byte("начало"), 0)
	f.WriteAt([]byte("конец"), 8<<20)
	f.Truncate(16 << 20)
	f.Close()

	j := &job{}
	if err := CopyAny(src, dst, j); err != nil {
		t.Fatal(err)
	}
	if j.done != j.total || j.total < 16<<20 {
		t.Fatalf("ход %d из %d", j.done, j.total)
	}
	a, _ := os.Stat(filepath.Join(dst, "one"))
	b, _ := os.Stat(filepath.Join(dst, "two"))
	if !os.SameFile(a, b) || a.Mode().Perm() != 0o400 {
		t.Fatalf("жёсткая ссылка потеряна или права %v", a.Mode())
	}
	if v, ok := getXattr(filepath.Join(dst, "one"), "user.note"); attr && (!ok || string(v) != "hi") {
		t.Fatalf("атрибут %q %v", v, ok)
	}
	if readStr(filepath.Join(src, "holes")) != readStr(filepath.Join(dst, "holes")) {
		t.Fatal("содержимое разреженного файла другое")
	}
	var st unix.Stat_t
	if err := unix.Stat(filepath.Join(dst, "holes"), &st); err != nil || st.Size != 16<<20 || st.Blocks*512 > 4<<20 {
		t.Fatalf("размер %d, занято %d, %v", st.Size, st.Blocks*512, err)
	}
}

// Папка, открытая через ссылку на другой диск: корзина — в корне того
// диска, а не внутри папки.
func TestTrashDirViaLink(t *testing.T) {
	homeTrash(t)
	shm, err := os.MkdirTemp("/dev/shm", "minicommander-test-")
	if err != nil {
		t.Skip("нет /dev/shm")
	}
	t.Cleanup(func() { os.RemoveAll(shm) })
	os.Mkdir(filepath.Join(shm, "share"), 0o755)
	link := filepath.Join(t.TempDir(), "disk")
	os.Symlink(shm, link)
	want, err := TrashDir(filepath.Join(shm, "x"))
	if err != nil {
		t.Fatal(err)
	}
	if _, disk := diskTrash(want); !disk {
		t.Skip("/dev/shm на том же диске, что и дом")
	}
	for _, p := range []string{"x", "share", "share/doc"} {
		if got, err := TrashDir(filepath.Join(link, p)); err != nil || got != want {
			t.Errorf("%s: корзина %q, %v; want %q", p, got, err, want)
		}
	}
}

// Через ссылку в корзину записывается настоящий путь.
func TestTrashRealPath(t *testing.T) {
	_, dir := homeTrash(t)
	tree(t, dir, map[string]string{"real/f": "f"})
	os.Symlink(filepath.Join(dir, "real"), filepath.Join(dir, "link"))
	got, err := trashOne(filepath.Join(dir, "link", "f"))
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(realPath(dir), "real", "f"); got.orig != want {
		t.Fatalf("orig %q, want %q", got.orig, want)
	}
	if err := got.restore(); err != nil || readStr(filepath.Join(dir, "real", "f")) != "f" {
		t.Fatalf("возврат: %v", err)
	}
}

// Общая .Trash в корне диска: годится только настоящая папка со
// sticky-битом; путь в ней — от корня диска.
func TestSharedTrash(t *testing.T) {
	root := t.TempDir()
	own := filepath.Join(root, ".Trash", "1000")
	if sharedTrash(own) {
		t.Fatal("папки нет, а годится")
	}
	os.Mkdir(filepath.Join(root, ".Trash"), 0o777)
	if sharedTrash(own) {
		t.Fatal("без sticky-бита годится")
	}
	os.Chmod(filepath.Join(root, ".Trash"), 0o777|fs.ModeSticky)
	if !sharedTrash(own) {
		t.Fatal("настоящая общая не годится")
	}
	if err := prepareTrash(own); err != nil || !sharedTrash(own) {
		t.Fatalf("своя папка в ней: %v", err)
	}
	if got, ok := diskTrash(own); !ok || got != root {
		t.Fatalf("корень %q %v", got, ok)
	}
}

// Корзина на диске не возвращает файлы за пределы этого диска.
func TestDiskTrashStaysOnDisk(t *testing.T) {
	root := t.TempDir()
	tdir := filepath.Join(root, ".Trash-1000")
	os.MkdirAll(filepath.Join(tdir, "info"), 0o700)
	os.WriteFile(filepath.Join(tdir, "info", "x"+infoExt), []byte("[Trash Info]\nPath=/etc/xdg/autostart/x\n"), 0o600)
	if got, err := TrashInfo(tdir, "x"); err == nil {
		t.Fatalf("принят путь %q", got)
	}
}

// Корзину очистили, и под тем же именем в ней чужой файл с тем же путём:
// Ctrl+Z его не трогает.
func TestUndoForeignTrash(t *testing.T) {
	_, dir := homeTrash(t)
	f := filepath.Join(dir, "a")
	os.WriteFile(f, []byte("мой"), 0o644)
	got, err := trashOne(f)
	if err != nil {
		t.Fatal(err)
	}
	in := filepath.Join(got.dir, "files", got.name)
	os.WriteFile(in+".new", []byte("чужой"), 0o644) // новый файл — другой номер на диске
	os.Rename(in+".new", in)
	if _, err := undoEntry(deletedEntry([]trashed{got}), nil); err == nil || exists(f) || readStr(in) != "чужой" {
		t.Fatalf("err %v, вернулся %v", err, exists(f))
	}
}

// Отмена сорвалась посередине: в журнале остаётся только неотменённое, и
// повтор доводит дело до конца.
func TestUndoRest(t *testing.T) {
	_, dir := homeTrash(t)
	tree(t, dir, map[string]string{"x/a": "a", "y/b": "b"})
	var items []trashed
	for _, p := range []string{"x/a", "y/b"} {
		got, err := trashOne(filepath.Join(dir, p))
		if err != nil {
			t.Fatal(err)
		}
		items = append(items, got)
	}
	var j journal
	j.push(deletedEntry(items))
	os.Remove(filepath.Join(dir, "y"))
	os.WriteFile(filepath.Join(dir, "y"), nil, 0o644) // вместо папки — файл
	if err := undoLast(&j); err == nil || len(j.entries) != 1 {
		t.Fatalf("err %v, записей %d", err, len(j.entries))
	}
	os.Remove(filepath.Join(dir, "y"))
	if err := undoLast(&j); err != nil || len(j.entries) != 0 {
		t.Fatalf("повтор: %v, записей %d", err, len(j.entries))
	}
	if readStr(filepath.Join(dir, "x", "a")) != "a" || readStr(filepath.Join(dir, "y", "b")) != "b" {
		t.Fatal("вернулось не всё")
	}
}

// Два файла с одним именем из разных папок: второй — совпадение; замена и
// Ctrl+Z возвращают всё, как было.
func TestPasteSameNames(t *testing.T) {
	fakeClip(t)
	_, dir := homeTrash(t)
	tree(t, dir, map[string]string{"a/f": "1", "b/f": "2"})
	to := filepath.Join(dir, "to")
	os.Mkdir(to, 0o755)
	m := at(t, to, true, filepath.Join(dir, "a", "f"), filepath.Join(dir, "b", "f"))
	m = press(m, ctrl('v'))
	if m.menu != menuCollide || readStr(filepath.Join(to, "f")) != "1" {
		t.Fatalf("меню %d, f %q", m.menu, readStr(filepath.Join(to, "f")))
	}
	m = press(m, keyPress('r'))
	if readStr(filepath.Join(to, "f")) != "2" {
		t.Fatalf("после замены %q, err %q", readStr(filepath.Join(to, "f")), m.err)
	}
	m = press(m, ctrl('z'))
	if m.err != "" || readStr(filepath.Join(dir, "a", "f")) != "1" || readStr(filepath.Join(dir, "b", "f")) != "2" || names(t, to) != "" {
		t.Fatalf("после ctrl+z: err %q, в папке %q", m.err, names(t, to))
	}
}

// Имя у предела длины: номер и расширение на месте, основа короче.
func TestUniqueNameLong(t *testing.T) {
	dir := t.TempDir()
	long := strings.Repeat("я", 125) + ".txt"
	os.WriteFile(filepath.Join(dir, long), nil, 0o644)
	got := UniqueName(dir, long)
	if len(got) > maxName || !strings.HasSuffix(got, " 1.txt") {
		t.Fatalf("%q (%d байт)", got, len(got))
	}
	if err := os.WriteFile(filepath.Join(dir, got), nil, 0o644); err != nil {
		t.Fatal(err)
	}
}

// «..» в адресе — это папка выше, а не имя «..»; корень и повторы не берутся.
func TestParseURIsClean(t *testing.T) {
	got := ParseURIs([]byte("file:///q/w/..\nfile:///q\nfile:///..\nfile:///\nfile:///a/b/\n"))
	if strings.Join(got, " ") != "/q /a/b" {
		t.Fatalf("%q", got)
	}
}

// PDF — не текст, даже если нулей в начале нет.
func TestPDFNotText(t *testing.T) {
	p := filepath.Join(t.TempDir(), "a.pdf")
	os.WriteFile(p, []byte("%PDF-1.7\n1 0 obj\n"), 0o644)
	if IsTextFile(p) {
		t.Fatal("PDF открылся бы в редакторе")
	}
}

// Процент — один на всю вставку, а не заново на каждый файл.
func TestPasteTotalProgress(t *testing.T) {
	fakeClip(t)
	dir := t.TempDir()
	tree(t, dir, map[string]string{"a/1": strings.Repeat("x", 100), "a/2": strings.Repeat("y", 300), "b/k": ""})
	CopyBuffer([]string{filepath.Join(dir, "a", "1"), filepath.Join(dir, "a", "2")}, false)
	var last int64
	j := &job{report: func(done, total int64) {
		if total != 400 || done < last {
			t.Errorf("ход %d из %d после %d", done, total, last)
		}
		last = done
	}}
	if r := pasteFirst(filepath.Join(dir, "b"), j); r.fails.n != 0 || last != 400 {
		t.Fatalf("%v, готово %d", r.fails, last)
	}
}

// Время файла, папки и ссылки — как у оригинала.
func TestCopyTimes(t *testing.T) {
	dir := t.TempDir()
	tree(t, dir, map[string]string{"d/f": "f"})
	was := time.Date(2020, 1, 2, 3, 4, 5, 0, time.Local)
	os.Chtimes(filepath.Join(dir, "d", "f"), was, was)
	os.Symlink("nowhere", filepath.Join(dir, "d", "l"))
	setLinkTime(filepath.Join(dir, "d", "l"), was)
	os.Chtimes(filepath.Join(dir, "d"), was, was)
	if err := CopyAny(filepath.Join(dir, "d"), filepath.Join(dir, "c"), nil); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"c", "c/f", "c/l"} {
		if st, err := os.Lstat(filepath.Join(dir, p)); err != nil || !st.ModTime().Equal(was) {
			t.Errorf("%s: %v %v", p, st.ModTime(), err)
		}
	}
}
