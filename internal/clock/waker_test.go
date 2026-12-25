package clock

import (
	"testing"
	"time"
)

// Настоящий таймер ядра: срабатывает в свой срок, прошедший — сразу,
// отменённый — никогда.
func TestWaker(t *testing.T) {
	rings := make(chan time.Time, 10)
	w, err := newWaker(func() { rings <- time.Now() })
	if err != nil {
		t.Fatal(err)
	}
	defer w.f.Close()
	wait := func(d time.Duration) (time.Time, bool) {
		select {
		case at := <-rings:
			return at, true
		case <-time.After(d):
			return time.Time{}, false
		}
	}
	due := time.Now().Add(150 * time.Millisecond)
	w.set(due)
	if at, ok := wait(5 * time.Second); !ok || at.Before(due) {
		t.Fatalf("future: rang %v, due %v", at, due)
	}
	w.set(time.Now().Add(-time.Hour))
	if _, ok := wait(5 * time.Second); !ok {
		t.Fatal("past: silent")
	}
	w.set(time.Now().Add(200 * time.Millisecond))
	w.set(time.Time{})
	if _, ok := wait(400 * time.Millisecond); ok {
		t.Fatal("rang after cancel")
	}
}

// После Run таймер срабатывает сам, без проверок снаружи.
func TestRun(t *testing.T) {
	changed := make(chan struct{}, 10)
	s := NewStore(func() { changed <- struct{}{} })
	must(t, s.Run())
	id, _ := s.Add(100 * time.Millisecond)
	must(t, s.Start(id))
	for range 3 { // создан, запущен, сработал
		select {
		case <-changed:
		case <-time.After(5 * time.Second):
			t.Fatal("the timer did not fire")
		}
	}
	if s.Ringing() != 1 {
		t.Fatalf("not ringing: %+v", s.List())
	}
}
