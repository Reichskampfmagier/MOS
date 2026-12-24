package wifi

import (
	"errors"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

// Q посреди смены VPN: окно ждёт её конца и только потом закрывается.
func TestQuitWaitsForVPN(t *testing.T) {
	f := vpnFake()
	m := vpnTab(t, f, "us")
	m, cmd := key(m, '\r')
	m, quit := key(m, 'q')
	if m.quit || quit != nil && isQuit(quit) {
		t.Fatal("the window closed in the middle of the switch")
	}
	if text := screenText(m); !strings.Contains(text, "closing when vpn is done") || !strings.Contains(text, "esc stay") {
		t.Fatalf("no word about waiting:\n%s", text)
	}
	// Пока ждём, другие клавиши ничего не делают.
	m, _ = key(m, 'x')
	m, _ = key(m, 'q')
	if m.quit || m.vpn.ask != "" {
		t.Fatal("a key worked while closing")
	}
	mm, _ := m.Update(cmd())
	if m = mm.(model); !m.quit || strings.Join(f.vpnCalls, ";") != "start us [nl]" {
		t.Fatalf("quit %v, calls %v", m.quit, f.vpnCalls)
	}
}

func isQuit(cmd tea.Cmd) bool { _, ok := cmd().(tea.QuitMsg); return ok }

// Смена не удалась — окно остаётся и говорит почему; Esc — передумать.
func TestQuitStaysOnError(t *testing.T) {
	f := vpnFake()
	m := vpnTab(t, f, "us")
	f.vpnErr = errors.New("failed")
	m, cmd := key(m, '\r')
	m, _ = key(m, 'q')
	mm, _ := m.Update(cmd())
	if m = mm.(model); m.quit || m.leaving || !strings.Contains(screenText(m), "! failed") {
		t.Fatalf("quit %v:\n%s", m.quit, screenText(m))
	}

	f.vpnErr = nil
	m, cmd = key(m, '\r')
	m, _ = key(m, 'q')
	m, _ = press(m, tea.KeyEscape)
	mm, _ = m.Update(cmd())
	if m = mm.(model); m.quit || m.leaving {
		t.Fatal("esc must keep the window")
	}
	if m, _ = key(m, 'q'); !m.quit {
		t.Fatal("q must close when nothing is going on")
	}
}

// Закрыли, пока удаление ждёт пароль системы: пароля не будет, отказ — не
// ошибка, окно закрывается.
func TestQuitCancelsPassword(t *testing.T) {
	m := vpnTab(t, vpnFake(), "us")
	m, _ = key(m, 'x')
	m, _ = key(m, '\r')
	m, _ = press(m, 'c') // пока пароля не спросили — ничего
	mm, _ := m.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	m = mm.(model)
	if m.quit || !m.leaving {
		t.Fatal("must wait for the helper")
	}
	req := authRequest{User: "me", Reply: make(chan []byte), Result: make(chan error, 1), Done: make(chan struct{})}
	mm, _ = m.Update(authRequestMsg{req})
	if m = mm.(model); m.vpn.auth != nil {
		t.Fatal("asked for a password while closing")
	}
	select {
	case p := <-req.Reply:
		if p != nil {
			t.Fatal("a password was sent")
		}
	case <-time.After(time.Second):
		t.Fatal("polkit got no answer")
	}
	mm, _ = m.Update(vpnOpMsg{name: "us", op: "delete", err: errCanceled})
	if !mm.(model).quit {
		t.Fatal("did not close after the refusal")
	}
}

// Ctrl+C ещё раз, сигнал, закрытый терминал — окна нет, а смена доводится
// до конца: Finish ждёт её.
func TestFinishWaits(t *testing.T) {
	f, w := newSystemd(t, "nl")
	m := loaded(&fake{}, around())
	m.w = systemdBackend{&fake{}, w}
	m.tab, m.vpn.loaded = tabVPN, true
	m.vpn.confs = []vpnConf{{"nl", ""}, {"us", ""}}
	m.vpn.states = map[string]vpnUnit{"nl": {state: "active"}, "us": {state: "inactive"}}
	m.cursor, m.sel = 1, vpnKey("us")
	m, cmd := key(m, '\r')
	ctrlC := tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}
	mm, _ := m.Update(ctrlC)
	mm, _ = mm.(model).Update(ctrlC)
	if m = mm.(model); !m.quit {
		t.Fatal("second ctrl+c must close at once")
	}
	go cmd()
	Model(m).Finish()
	if got := f.calls(); got != "start us, stop nl, boot us" {
		t.Fatalf("finished with: %s", got)
	}
	start := time.Now() // ничего не идёт — не ждём
	Model(loaded(&fake{}, around())).Finish()
	if time.Since(start) > time.Second {
		t.Fatal("waited for nothing")
	}
}

// systemdBackend — подделка iwd с настоящими включением и выключением VPN.
type systemdBackend struct {
	*fake
	w *watcher
}

func (b systemdBackend) vpnStart(name string, others []string) error {
	return b.w.vpnStart(name, others)
}
func (b systemdBackend) vpnStop(name string) error                   { return b.w.vpnStop(name) }
func (b systemdBackend) vpnStates(names []string) map[string]vpnUnit { return b.w.vpnStates(names) }
