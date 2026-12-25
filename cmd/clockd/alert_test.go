package main

import (
	"testing"
	"time"
)

// Зовёт, когда сработало новое, — даже если в тот же миг погасили старое и
// число незамеченных не выросло; погасили всё — тихо.
func TestAlerter(t *testing.T) {
	ringing, fired := 0, uint64(0)
	shown := make(chan struct{}, 10)
	a := &alerter{
		signal: func() (int, uint64) { return ringing, fired },
		snd:    fakePlayer(t, 10*time.Second),
		show:   func() { shown <- struct{}{} },
	}
	defer a.snd.Stop()
	called := func(what string, want bool) {
		t.Helper()
		got := false
		select {
		case <-shown:
			got = true
		case <-time.After(200 * time.Millisecond):
		}
		if got != want {
			t.Fatalf("%s: called %v, want %v", what, got, want)
		}
	}
	a.Update()
	called("nothing", false)
	ringing, fired = 1, 1
	a.Update()
	called("first", true)
	a.Update()
	called("no news", false)
	fired = 2 // одно погасили, другое сработало
	a.Update()
	called("another one", true)
	if !a.snd.playing() {
		t.Fatal("silent")
	}
	ringing = 0
	a.Update()
	called("stopped", false)
	if a.snd.playing() {
		t.Fatal("still ringing")
	}
}
