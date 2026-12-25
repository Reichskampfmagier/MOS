package main

import (
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"magicos/internal/power"
)

// Лишнего помощник не принимает. Верных команд здесь нет: они настоящие.
func TestStepRefuses(t *testing.T) {
	for _, args := range []string{"on-time", "on-time -5", "on-time +5", "on-time 05", "on-time 1.5", "on-time 5 6", "on-time 99999999999999999999",
		"pacman-idle x", "update now", "update --noconfirm", "finish", "finish suspend", "finish halt", "finish reboot --force", "reboot", "--help"} {
		if err := step(strings.Fields(args)); err == nil {
			t.Errorf("accepted %q", args)
		}
	}
	if err := step([]string{"finish", ""}); err != errUsage {
		t.Errorf("empty action: %v", err)
	}
	if when, err := parseTime("1798221138"); err != nil || when.Unix() != 1798221138 {
		t.Errorf("%v %v", when, err)
	}
}

// clock — часы и чужой pacman понарошку: pacman кончит через left проверок,
// каждая длится every.
func clock(left int, every time.Duration) (waiter, *int) {
	now, asked := time.Unix(1000, 0), 0
	return waiter{
		busy:  func() bool { asked++; return asked <= left },
		now:   func() time.Time { return now },
		sleep: func(time.Duration) { now = now.Add(every) },
	}, &asked
}

func TestWait(t *testing.T) {
	w, asked := clock(0, waitEvery)
	if err := w.wait(); err != nil || *asked != 1 {
		t.Fatalf("free: %v, asked %d", err, *asked)
	}
	w, asked = clock(5, waitEvery)
	if err := w.wait(); err != nil || *asked != 6 {
		t.Fatalf("done in time: %v, asked %d", err, *asked)
	}
	w, _ = clock(1<<30, waitEvery) // остановился на вопросе [Y/n]
	if err := w.wait(); err == nil || !strings.Contains(err.Error(), "still running") {
		t.Fatalf("stuck: %v", err)
	}
	w, _ = clock(1, 8*time.Hour) // пока ждали, компьютер спал
	if err := w.wait(); err == nil || !strings.Contains(err.Error(), "asleep") {
		t.Fatalf("slept: %v", err)
	}
}

// Код выхода 0, но хук не удался: порядок строк вывода и ошибок сохраняется.
func TestHookFailure(t *testing.T) {
	const script = `echo ":: Running post-transaction hooks..."; echo "(1/2) Updating initcpios"; echo "error: command failed to execute correctly" >&2; echo "(2/2) Cleaning"`
	lines, err := tell(exec.Command("sh", "-c", script))
	if err != nil {
		t.Fatal(err)
	}
	if err := hookFailure(lines); err == nil || err.Error() != "hook failed: updating initcpios" {
		t.Fatalf("%v", err)
	}
	if err := hookFailure(slices.DeleteFunc(lines, func(l string) bool { return strings.HasPrefix(l, "error") })); err != nil {
		t.Fatal(err)
	}
	if _, err := tell(exec.Command("false")); err == nil {
		t.Fatal("a failed command must fail")
	}
	if p := power.ParseProgress(lines); p.Stage != power.StageHooks {
		t.Fatalf("%+v", p)
	}
}
