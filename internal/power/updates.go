package power

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"magicos/internal/safefile"
)

// Updates — что ждёт обновления: сколько пакетов и какие из них — ядра
// (после них нужна перезагрузка).
type Updates struct {
	Count   int
	Kernels []string
}

// checkupdates — из pacman-contrib: синхронизирует свою временную копию
// базы пакетов (без root, системную не трогает) и печатает «имя старая ->
// новая» по строке на пакет. Код 2 — обновлений нет.
const checkupdates = "/usr/bin/checkupdates"

// modulesDir — модули ядер: в папке каждого установленного ядра файл
// pkgbase с именем его пакета. Так ядра узнаются без списка имён.
const modulesDir = "/usr/lib/modules"

// Ответ checkupdates годится UpdatesFresh, если с тех пор пакеты не
// менялись: меню открывают часто, а каждая проверка качает базы. Дольше
// updatesWait проверку не ждём.
const (
	UpdatesFresh = 15 * time.Minute
	updatesWait  = 2 * time.Minute
	installedDir = "/var/lib/pacman/local" // установленные пакеты: меняется с каждым из них
)

// CheckUpdates — что ждёт обновления. Может идти несколько секунд: качает
// базу пакетов.
func CheckUpdates() (Updates, error) {
	run := os.Getenv("XDG_RUNTIME_DIR")
	if run == "" {
		return askUpdates()
	}
	return cachedUpdates(filepath.Join(run, "magicos-updates.json"), installedDir, time.Now(), askUpdates)
}

// savedUpdates — ответ checkupdates в файле; At — когда спросили, мс от эпохи.
type savedUpdates struct {
	At int64 `json:"at"`
	Updates
}

// cachedUpdates — ответ из файла path, а если он устарел или пакеты в
// installed с тех пор менялись — от ask.
func cachedUpdates(path, installed string, now time.Time, ask func() (Updates, error)) (Updates, error) {
	var s savedUpdates
	if b, err := os.ReadFile(path); err == nil && json.Unmarshal(b, &s) == nil {
		at := time.UnixMilli(s.At)
		fi, err := os.Stat(installed)
		if age := now.Sub(at); err == nil && age >= 0 && age < UpdatesFresh && fi.ModTime().Before(at) {
			return s.Updates, nil
		}
	}
	u, err := ask()
	if err != nil {
		return u, err
	}
	if b, err := json.Marshal(savedUpdates{now.UnixMilli(), u}); err == nil {
		_ = safefile.Write(path, b, 0o600) // не записали — спросим снова
	}
	return u, nil
}

func askUpdates() (Updates, error) {
	ctx, cancel := context.WithTimeout(context.Background(), updatesWait)
	defer cancel()
	cmd := exec.CommandContext(ctx, checkupdates)
	// Это скрипт: остановить нужно и pacman, который он запустил.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM) }
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.Output()
	var ee *exec.ExitError
	if errors.As(err, &ee) && ee.ExitCode() == 2 {
		return Updates{}, nil
	}
	if err != nil {
		return Updates{}, err
	}
	return parseUpdates(out, Kernels()), nil
}

// parseUpdates — вывод checkupdates; kernels — имена пакетов ядер.
func parseUpdates(out []byte, kernels []string) Updates {
	var u Updates
	sc := bufio.NewScanner(bytes.NewReader(out))
	for sc.Scan() {
		name, _, _ := strings.Cut(strings.TrimSpace(sc.Text()), " ")
		if name == "" {
			continue
		}
		u.Count++
		if slices.Contains(kernels, name) {
			u.Kernels = append(u.Kernels, name)
		}
	}
	return u
}

// Kernels — имена пакетов установленных ядер.
func Kernels() []string {
	files, _ := filepath.Glob(filepath.Join(modulesDir, "*", "pkgbase"))
	var ks []string
	for _, f := range files {
		b, err := os.ReadFile(f)
		if k := strings.TrimSpace(string(b)); err == nil && k != "" && !slices.Contains(ks, k) {
			ks = append(ks, k)
		}
	}
	return ks
}

// Boot — когда загрузилась система (по /proc/uptime); нулевое — не узнали.
func Boot(now time.Time) time.Time {
	b, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return time.Time{}
	}
	f := strings.Fields(string(b))
	if len(f) == 0 {
		return time.Time{}
	}
	d, err := time.ParseDuration(f[0] + "s")
	if err != nil {
		return time.Time{}
	}
	return now.Add(-d)
}
