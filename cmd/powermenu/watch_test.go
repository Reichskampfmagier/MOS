package main

import (
	"testing"

	"magicos/internal/power"
)

// Наблюдатель: о старом сбое молчит, о новом говорит один раз и, когда
// ничего больше не идёт, заканчивает.
func TestWatcher(t *testing.T) {
	old := power.Pending{Request: power.Request{Action: power.Suspend}, Status: power.Failed}
	upd := power.Pending{Request: power.Request{Action: power.Reboot, Update: true}}
	var w watcher
	if f, _, next := w.step([]power.Pending{upd, old}); len(f) != 0 || next != watchWaiting {
		t.Fatalf("waiting: %v %v", f, next)
	}
	upd.Status = power.Running
	if f, _, next := w.step([]power.Pending{upd, old}); len(f) != 0 || next != watchRunning {
		t.Fatalf("running: %v %v", f, next)
	}
	upd.Status = power.Failed
	f, stayed, next := w.step([]power.Pending{upd, old})
	if len(f) != 1 || f[0].Action != power.Reboot || stayed || next != watchEmpty {
		t.Fatalf("failed: %v %v %v", f, stayed, next)
	}
	if got := failedText(f[0], []string{"error: hook failed: x"}); got != "reboot after update failed: hook failed: x" {
		t.Fatal(got)
	}
	for i := range 2 {
		if f, _, next = w.step([]power.Pending{upd, old}); len(f) != 0 {
			t.Fatal("told twice")
		}
		if (next == 0) != (i == 1) {
			t.Fatalf("step %d: next %v", i, next)
		}
	}
	// Отказались от выключения — сказать, что обновление кончилось.
	w = watcher{}
	upd.Status, upd.Stay = power.Running, true
	w.step([]power.Pending{upd})
	if _, stayed, _ = w.step(nil); !stayed {
		t.Fatal("the update is over, the computer stays on")
	}
	if _, stayed, _ = w.step(nil); stayed {
		t.Fatal("told twice")
	}
}
