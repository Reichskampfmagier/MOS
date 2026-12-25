package safefile

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// Новый файл — с правами perm и вместе с папкой, у старого права прежние;
// временных файлов не остаётся.
func TestWrite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a", "b.json")
	for _, text := range []string{"one", "two"} {
		if err := Write(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := read(t, path); got != text {
			t.Fatalf("got %q", got)
		}
	}
	if err := os.Chmod(path, 0o640); err != nil {
		t.Fatal(err)
	}
	if err := Write(path, []byte("three"), 0o600); err != nil {
		t.Fatal(err)
	}
	fi, _ := os.Stat(path)
	if fi.Mode().Perm() != 0o640 {
		t.Fatalf("mode %v", fi.Mode())
	}
	if left, _ := os.ReadDir(filepath.Dir(path)); len(left) != 1 {
		t.Fatalf("left: %v", left)
	}
}

// Ссылка остаётся ссылкой; ссылка в никуда не трогается.
func TestLinks(t *testing.T) {
	dir := t.TempDir()
	target, link := filepath.Join(dir, "target"), filepath.Join(dir, "link")
	os.WriteFile(target, []byte("old"), 0o644)
	if err := os.Symlink("target", link); err != nil {
		t.Fatal(err)
	}
	if err := Write(link, []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}
	if to, err := os.Readlink(link); err != nil || to != "target" || read(t, target) != "new" {
		t.Fatalf("link %q %v, target %q", to, err, read(t, target))
	}
	os.Remove(target)
	nothing := func(old []byte) ([]byte, error) { return []byte("x"), nil }
	if err := Write(link, []byte("x"), 0o644); !errors.Is(err, ErrDangling) {
		t.Fatalf("write: %v", err)
	}
	if err := Update(link, 0o644, nothing); !errors.Is(err, ErrDangling) {
		t.Fatalf("update: %v", err)
	}
	if _, err := os.Lstat(target); err == nil {
		t.Fatal("target was created")
	}
}

// Одновременные правки складываются, а не затирают друг друга.
func TestUpdateTogether(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	path := filepath.Join(t.TempDir(), "list")
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			if err := Update(path, 0o644, func(old []byte) ([]byte, error) { return append(old, 'x'), nil }); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if got := read(t, path); got != strings.Repeat("x", 20) {
		t.Fatalf("got %q", got)
	}
}

// Ошибка правки и пустая правка файла не меняют; чужой замок — ErrBusy.
func TestUpdateKeeps(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	path := filepath.Join(t.TempDir(), "f")
	os.WriteFile(path, []byte("old"), 0o644)
	before, _ := os.Stat(path)
	bad := errors.New("no")
	if err := Update(path, 0o644, func([]byte) ([]byte, error) { return []byte("new"), bad }); err != bad {
		t.Fatal(err)
	}
	if err := Update(path, 0o644, func(old []byte) ([]byte, error) { return old, nil }); err != nil {
		t.Fatal(err)
	}
	if after, _ := os.Stat(path); !os.SameFile(before, after) {
		t.Fatal("rewritten without a change")
	}
	real, _ := resolve(path)
	unlock, err := lock(real)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	defer func(d time.Duration) { lockWait = d }(lockWait)
	lockWait = 50 * time.Millisecond
	if err := Update(path, 0o644, func([]byte) ([]byte, error) { return []byte("new"), nil }); !errors.Is(err, ErrBusy) {
		t.Fatal(err)
	}
	if read(t, path) != "old" {
		t.Fatal("changed")
	}
}
