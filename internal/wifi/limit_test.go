package wifi

import (
	"bytes"
	"errors"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"

	"magicos/internal/polkit"
)

// quick — короткие пределы времени на время теста.
func quick(t *testing.T) {
	t.Helper()
	r, s, c, a, p := readLimit, setLimit, connectLimit, retryAfter, polkit.CallLimit
	readLimit, setLimit, connectLimit, retryAfter, polkit.CallLimit =
		100*time.Millisecond, 100*time.Millisecond, 100*time.Millisecond, 100*time.Millisecond, 100*time.Millisecond
	t.Cleanup(func() { readLimit, setLimit, connectLimit, retryAfter, polkit.CallLimit = r, s, c, a, p })
}

// in — do кончилось за разумное время.
func in(t *testing.T, what string, do func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { do(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatalf("%s: hung", what)
	}
}

// iwd завис: окно говорит об этом, а не показывает старое, ни одно действие
// не ждёт вечно, а когда iwd оживёт, окно узнаёт это само.
func TestIwdHangs(t *testing.T) {
	quick(t)
	f, w := newIWD(t)
	f.set(func() { f.hang = true })
	go w.loop()
	w.poke()
	in(t, "snapshot", func() {
		if msg := <-w.out; derive(msg.snap, msg.err).reason != "iwd is not responding" {
			t.Errorf("%v", msg.err)
		}
	})
	in(t, "scan", func() {
		if err := w.scan(dev); describe(err) != "iwd is not responding" {
			t.Errorf("scan: %v", err)
		}
	})
	in(t, "connect", func() {
		if err := w.connect(cafePath, "cafe", "newsecret"); !isTimeout(err) {
			t.Errorf("connect: %v", err)
		}
	})
	f.set(func() { f.hang = false })
	in(t, "recovery", func() {
		for (<-w.out).err != nil {
		}
	})
	time.Sleep(3 * settle) // последние перечитывания — до того, как пределы вернутся
}

// Сеть не отвечает на подключение: «timeout», iwd при этом жив.
func TestConnectTimeout(t *testing.T) {
	quick(t)
	f, w := newIWD(t)
	f.set(func() { f.stored = "slow" })
	in(t, "connect", func() {
		if err := w.connect(cafePath, "cafe", ""); describe(err) != "timeout" {
			t.Errorf("%v", err)
		}
	})
}

type hungPolkit struct{}

func (hungPolkit) RegisterAuthenticationAgent(struct {
	Kind    string
	Details map[string]dbus.Variant
}, string, string) *dbus.Error {
	time.Sleep(time.Minute)
	return nil
}

// polkitd завис: действие с паролем не начинается, но и не ждёт вечно.
func TestPolkitHangs(t *testing.T) {
	quick(t)
	addr := testBus(t)
	srv := busConn(t, addr)
	srv.Export(hungPolkit{}, "/org/freedesktop/PolicyKit1/Authority", "org.freedesktop.PolicyKit1.Authority")
	if _, err := srv.RequestName("org.freedesktop.PolicyKit1", dbus.NameFlagDoNotQueue); err != nil {
		t.Fatal(err)
	}
	a, err := polkit.New(busConn(t, addr), "/test", "x")
	if err != nil {
		t.Fatal(err)
	}
	in(t, "with", func() {
		if err := a.With(func() error { t.Error("ran without an agent"); return nil }); err != polkit.ErrNoAnswer {
			t.Errorf("%v", err)
		}
	})
}

func TestRunHelper(t *testing.T) {
	var out bytes.Buffer
	c := exec.Command("sh", "-c", "echo hello")
	c.Stdout = &out
	if err := runHelper(c, 5*time.Second); err != nil || strings.TrimSpace(out.String()) != "hello" {
		t.Fatalf("%v %q", err, out.String())
	}
	var ee *exec.ExitError
	if err := runHelper(exec.Command("sh", "-c", "exit 3"), 5*time.Second); !errors.As(err, &ee) || ee.ExitCode() != 3 {
		t.Fatalf("exit code lost: %v", err)
	}
	in(t, "helper", func() {
		if err := runHelper(exec.Command("sleep", "60"), 50*time.Millisecond); !errors.Is(err, errTimeout) {
			t.Errorf("%v", err)
		}
	})
}

// systemd завис — сказано, кто не отвечает.
func TestSystemdHangs(t *testing.T) {
	quick(t)
	addr := testBus(t)
	srv := busConn(t, addr)
	srv.Export(hungSystemd{}, systemdPath, ifManager)
	if _, err := srv.RequestName(systemdName, dbus.NameFlagDoNotQueue); err != nil {
		t.Fatal(err)
	}
	w := &watcher{conn: busConn(t, addr)}
	in(t, "start", func() {
		if err := w.vpnStart("us", []string{"nl"}); vpnDescribe(err) != "systemd is not responding" {
			t.Errorf("%v", err)
		}
	})
}

type hungSystemd struct{}

func (hungSystemd) LoadUnit(string) (dbus.ObjectPath, *dbus.Error) {
	time.Sleep(time.Minute)
	return "/", nil
}

func (hungSystemd) StartUnit(string, string) (dbus.ObjectPath, *dbus.Error) {
	time.Sleep(time.Minute)
	return "/", nil
}

func (hungSystemd) StopUnit(string, string) (dbus.ObjectPath, *dbus.Error) {
	time.Sleep(time.Minute)
	return "/", nil
}
