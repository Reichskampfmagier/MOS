package power

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Замок держит живой pacman; забытый после сбоя файл ничего не значит.
func TestPacmanBusy(t *testing.T) {
	dir := t.TempDir()
	lock := filepath.Join(dir, "db.lck")
	proc := filepath.Join(dir, "proc")
	fd := filepath.Join(proc, "42", "fd")
	os.MkdirAll(fd, 0o755)
	os.MkdirAll(filepath.Join(proc, "sys"), 0o755)
	os.WriteFile(filepath.Join(proc, "42", "comm"), []byte("pacman\n"), 0o644)
	if pacmanBusy(proc, lock) {
		t.Fatal("no lock, nobody works")
	}
	os.WriteFile(lock, nil, 0o600)
	if pacmanBusy(proc, lock) {
		t.Fatal("stale lock")
	}
	os.Symlink(lock, filepath.Join(fd, "6"))
	if !pacmanBusy(proc, lock) {
		t.Fatal("the lock is held")
	}
	if os.Getuid() == 0 {
		return
	}
	os.Remove(filepath.Join(fd, "6"))
	os.Chmod(fd, 0) // чужой процесс: открытых файлов не видно, но имя видно
	defer os.Chmod(fd, 0o755)
	if !pacmanBusy(proc, lock) {
		t.Fatal("foreign pacman")
	}
	os.WriteFile(filepath.Join(proc, "42", "comm"), []byte("sshd\n"), 0o644)
	if pacmanBusy(proc, lock) {
		t.Fatal("foreign process is not pacman")
	}
}

// Настоящий замок: файл держит открытым этот же процесс.
func TestPacmanBusyProc(t *testing.T) {
	lock := filepath.Join(t.TempDir(), "db.lck")
	f, err := os.Create(lock)
	if err != nil {
		t.Fatal(err)
	}
	if !pacmanBusy("/proc", lock) {
		t.Fatal("held")
	}
	f.Close()
	if pacmanBusy("/proc", lock) {
		t.Fatal("stale")
	}
}

func TestLowBattery(t *testing.T) {
	type dev map[string]string
	bat := func(c, st string) dev { return dev{"type": "Battery", "capacity": c, "status": st} }
	mains := func(on string) dev { return dev{"type": "Mains", "online": on} }
	for name, c := range map[string]struct {
		devs []dev
		low  bool
	}{
		"desktop":      {nil, false},
		"low":          {[]dev{bat("6", "Discharging"), mains("0")}, true},
		"plugged in":   {[]dev{bat("6", "Not charging"), mains("1")}, false},
		"usb-c":        {[]dev{bat("6", "Discharging"), {"type": "USB", "online": "1"}}, false},
		"charging":     {[]dev{bat("6", "Charging")}, false},
		"enough":       {[]dev{bat("30", "Discharging")}, false},
		"second is ok": {[]dev{bat("2", "Not charging"), bat("80", "Discharging")}, false},
		"mouse":        {[]dev{{"type": "Battery", "scope": "Device", "capacity": "3", "status": "Discharging"}}, false},
	} {
		dir := t.TempDir()
		for i, d := range c.devs {
			p := filepath.Join(dir, string(rune('a'+i)))
			os.Mkdir(p, 0o755)
			for f, v := range d {
				os.WriteFile(filepath.Join(p, f), []byte(v+"\n"), 0o644)
			}
		}
		if n, low := LowBattery(dir); low != c.low {
			t.Errorf("%s: %d%% %v", name, n, low)
		}
	}
}

func TestOnTime(t *testing.T) {
	when := time.Date(2026, 12, 25, 23, 30, 0, 0, time.Local)
	if err := OnTime(when, when.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := OnTime(when, when.Add(8*time.Hour)); err == nil || !strings.Contains(err.Error(), "23:30") {
		t.Fatalf("slept through: %v", err)
	}
}

// Вывод pacman 7.1 из отдельного корня: хуки не удались, код выхода 0.
func TestBadHook(t *testing.T) {
	const scriptlet = ":: Processing package changes...\ninstalling ss...\nerror: command failed to execute correctly\n"
	const hooks = ":: Running post-transaction hooks...\n(1/3) Hook good\nhello\n"
	for out, want := range map[string]string{
		scriptlet + hooks: "", // скрипт пакета: система обновлена
		hooks + "(2/3) Updating linux initcpios...\n==> ERROR: x\nerror: command failed to execute correctly\n(3/3) Hook good\n": "updating linux initcpios",
		hooks + "(2/3) Hook killed\nchecking something\nerror: command terminated by signal 9: Killed\n":                         "hook killed",
		"error: failed retrieving file 'core.db' from mirror\n" + hooks:                                                          "",
	} {
		if p := ParseProgress(strings.Split(out, "\n")); p.BadHook != want || p.Stage != StageHooks {
			t.Errorf("%q: %+v", out, p)
		}
	}
}

// Ключи обновляются до самого обновления: их вывод — не его ход.
func TestProgressHelperLines(t *testing.T) {
	lines := []string{LineWaiting}
	if p := ParseProgress(lines); p.Stage != StageSync || p.Doing != "waiting for another pacman" {
		t.Fatalf("%+v", p)
	}
	lines = append(lines, LineKeyring, "warning: archlinux-keyring-1 is up to date -- skipping", " there is nothing to do",
		"Packages (1) archlinux-keyring-2-1", ":: Running post-transaction hooks...", "error: x")
	if p := ParseProgress(lines); p.Stage != StageSync || p.Doing != "keyrings" || p.Packages != 0 || p.Err != "" {
		t.Fatalf("%+v", p)
	}
	lines = append(lines, ":: Synchronizing package databases...", ":: Starting full system upgrade...", "Packages (2) a-1-1  b-1-1")
	if p := ParseProgress(lines); p.Stage != StagePackages || p.Packages != 2 || p.Doing != "" {
		t.Fatalf("%+v", p)
	}
	lines = append(lines, ":: Running post-transaction hooks...", "(1/1) X", LineUpdated, "error: another pacman is still running")
	if p := ParseProgress(lines); p.Stage != StageDone || p.BadHook != "" || Reason(lines) != "another pacman is still running" {
		t.Fatalf("%+v", p)
	}
	if r := Reason([]string{"\x1b[31mCall failed\x1b[0m", ""}); r != "Call failed" {
		t.Fatalf("%q", r)
	}
}

// Базы не качаются заново, пока ответ свежий и пакеты не менялись.
func TestCachedUpdates(t *testing.T) {
	dir := t.TempDir()
	cache, installed := filepath.Join(dir, "u.json"), filepath.Join(dir, "local")
	os.Mkdir(installed, 0o755)
	now := time.Now().Add(time.Minute)
	asked := 0
	ask := func() (Updates, error) { asked++; return Updates{Count: asked, Kernels: []string{"linux"}}, nil }
	step := func(name string, now time.Time, want int) {
		t.Helper()
		if u, err := cachedUpdates(cache, installed, now, ask); err != nil || u.Count != want || len(u.Kernels) != 1 {
			t.Fatalf("%s: %+v %v", name, u, err)
		}
	}
	step("first", now, 1)
	step("fresh", now.Add(UpdatesFresh/2), 1)
	step("old", now.Add(UpdatesFresh), 2)
	os.Chtimes(installed, time.Time{}, now.Add(UpdatesFresh+time.Minute))
	step("packages changed", now.Add(UpdatesFresh+2*time.Minute), 3)
	step("clock went back", now, 4)
	os.WriteFile(cache, []byte("{"), 0o600)
	step("broken file", now, 5)
	os.Remove(cache)
	bad := errors.New("offline")
	if _, err := cachedUpdates(cache, installed, now, func() (Updates, error) { return Updates{}, bad }); err != bad {
		t.Fatal(err)
	}
	if _, err := os.Stat(cache); err == nil {
		t.Fatal("an error must not be saved")
	}
}
