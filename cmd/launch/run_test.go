package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeSystemd подменяет systemd-run скриптом: настоящих юнитов тесты не
// создают. Остальные программы скрипту доступны.
func fakeSystemd(t *testing.T, script string) (dir string) {
	t.Helper()
	dir = t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "systemd-run"), []byte("#!/bin/sh\n"+script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":/usr/bin:/bin")
	t.Setenv("HOME", dir)
	return dir
}

// runScope — как systemd-run --scope: сам становится программой после «--».
const runScope = `while [ "$1" != -- ]; do shift; done; shift; exec "$@"` + "\n"

// Отказ systemd-run виден, а не теряется.
func TestStartError(t *testing.T) {
	fakeSystemd(t, "echo 'Failed to start transient scope unit: Unit name is not valid.' >&2; exit 1\n")
	err := start(app{ID: "a.desktop", Name: "A", Exec: []string{"true"}})
	if err == nil || !strings.Contains(err.Error(), "Unit name is not valid") {
		t.Errorf("err = %v", err)
	}
}

// Приложение запущено — ждать его и читать его ошибки не нужно; аргументы
// доходят как есть, рабочая папка — из Path.
func TestStart(t *testing.T) {
	dir := fakeSystemd(t, runScope)
	work := t.TempDir()
	if err := os.WriteFile(filepath.Join(work, "game.sh"),
		[]byte("#!/bin/sh\necho noise >&2\npwd > "+dir+"/out\nprintf '%s|' \"$@\" >> "+dir+"/out\nmv "+dir+"/out "+dir+"/done\nexec sleep 2\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	begin := time.Now()
	if err := start(app{ID: "g.desktop", Name: "G", Dir: work, Exec: []string{"./game.sh", "a b", "$HOME", "`x`"}}); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(begin); d > time.Second {
		t.Errorf("start waited for the app: %v", d)
	}
	var out []byte
	for range 100 {
		if out, _ = os.ReadFile(dir + "/done"); len(out) > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if want := work + "\na b|$HOME|`x`|"; string(out) != want {
		t.Errorf("app got %q, want %q", out, want)
	}
}

// Рабочей папки нет — это ошибка, а не запуск из домашней.
func TestStartNoDir(t *testing.T) {
	fakeSystemd(t, runScope)
	if err := start(app{ID: "a.desktop", Name: "A", Dir: "/no/such/dir", Exec: []string{"true"}}); err == nil {
		t.Error("no error")
	}
}
