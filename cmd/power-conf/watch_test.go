package main

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"

	"magicos/internal/power"
)

const busConfig = `<!DOCTYPE busconfig PUBLIC "-//freedesktop//DTD D-Bus Bus Configuration 1.0//EN"
 "http://www.freedesktop.org/standards/dbus/1.0/busconfig.dtd">
<busconfig>
  <listen>unix:path=%s</listen>
  <auth>EXTERNAL</auth>
  <policy context="default">
    <allow send_destination="*"/>
    <allow receive_sender="*"/>
    <allow own="*"/>
  </policy>
</busconfig>
`

type session struct {
	ID   string
	UID  uint32
	User string
	Seat string
	Path dbus.ObjectPath
}

// fakeLogind — сессии по их классу и состоянию («user active»); «gone» —
// закрылась, пока спрашивали, «broken» — logind не ответил.
type fakeLogind []string

func (f fakeLogind) ListSessions() ([]session, *dbus.Error) {
	var res []session
	for i := range f {
		res = append(res, session{ID: fmt.Sprint(i), Path: dbus.ObjectPath(fmt.Sprintf("/s%d", i))})
	}
	return res, nil
}

type fakeSession string

func (s fakeSession) Get(iface, prop string) (dbus.Variant, *dbus.Error) {
	class, state, ok := strings.Cut(string(s), " ")
	switch {
	case !ok && class == "gone":
		return dbus.Variant{}, &dbus.Error{Name: "org.freedesktop.DBus.Error.UnknownObject", Body: []any{"gone"}}
	case !ok:
		return dbus.Variant{}, &dbus.Error{Name: "org.freedesktop.DBus.Error.NoReply", Body: []any{"busy"}}
	case prop == "Class":
		return dbus.MakeVariant(class), nil
	}
	return dbus.MakeVariant(state), nil
}

// logind — подключение к своей шине с поддельным logind. stop убивает шину.
func logind(t *testing.T, sessions ...string) (conn *dbus.Conn, stop func()) {
	t.Helper()
	bin, err := exec.LookPath("dbus-daemon")
	if err != nil {
		t.Skip("no dbus-daemon")
	}
	dir, err := os.MkdirTemp("", "confbus") // путь сокета — не длиннее 107 знаков
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	conf := filepath.Join(dir, "bus.conf")
	os.WriteFile(conf, fmt.Appendf(nil, busConfig, filepath.Join(dir, "bus")), 0o600)
	cmd := exec.Command(bin, "--config-file="+conf, "--nofork", "--nopidfile", "--print-address=1")
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	addr, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	connect := func() *dbus.Conn {
		c, err := dbus.Connect(strings.TrimSpace(addr))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		return c
	}
	server := connect()
	server.Export(fakeLogind(sessions), login1Path, ifLogin1)
	for i, s := range sessions {
		server.Export(fakeSession(s), dbus.ObjectPath(fmt.Sprintf("/s%d", i)), "org.freedesktop.DBus.Properties")
	}
	if _, err := server.RequestName(login1Name, dbus.NameFlagDoNotQueue); err != nil {
		t.Fatal(err)
	}
	return connect(), func() { cmd.Process.Kill() }
}

// Человек — любой класс user: у root он user-early. Менеджеры и экран
// входа — не люди.
func TestPeople(t *testing.T) {
	conn, _ := logind(t, "user active", "user-early online", "user-light active", "user closing", "manager active",
		"manager-early active", "greeter active", "background active", "gone")
	if n, err := people(conn); err != nil || n != 3 {
		t.Fatalf("%d %v, want 3", n, err)
	}
	conn, _ = logind(t, "broken")
	if _, err := people(conn); err == nil {
		t.Fatal("unknown sessions must not count as nobody")
	}
}

// Шина пропала — понятная ошибка, а не паника.
func TestWatchNoBus(t *testing.T) {
	conn, stop := logind(t, "user active")
	status := filepath.Join(t.TempDir(), "status.json")
	done := make(chan error, 1)
	go func() { done <- watchBus(conn, false, status) }()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if _, err := os.Stat(status); err == nil {
			break // сторож работает
		}
		if time.Now().After(deadline) {
			t.Fatal("the watch did not start")
		}
	}
	stop()
	select {
	case err := <-done:
		if err != errNoBus {
			t.Fatalf("%v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the watch hangs without the bus")
	}
}

func TestPause(t *testing.T) {
	now := time.Now()
	w := power.IdleWatch{After: power.AutosleepAfter}
	if w.Check(now, 1, false); pause(&w, now) != checkEvery {
		t.Error("someone is in: no need to hurry")
	}
	if w.Check(now, 0, false); pause(&w, now) != countEvery {
		t.Error("the login screen shows the countdown")
	}
}
