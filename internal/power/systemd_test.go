package power

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

// Стенд: две свои шины D-Bus (dbus-daemon в папке теста) — пользователя и
// системная, на каждой поддельный systemd. Настоящих служб тесты не
// касаются. Нет dbus-daemon — такие тесты пропускаются.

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

// testBus — своя шина и два подключения к ней: службы и утилиты.
func testBus(t *testing.T) (server, client *dbus.Conn) {
	t.Helper()
	bin, err := exec.LookPath("dbus-daemon")
	if err != nil {
		t.Skip("no dbus-daemon")
	}
	dir, err := os.MkdirTemp("", "powerbus") // путь сокета — не длиннее 107 знаков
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
	conns := make([]*dbus.Conn, 2)
	for i := range conns {
		if conns[i], err = dbus.Connect(strings.TrimSpace(addr)); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { conns[i].Close() })
	}
	return conns[0], conns[1]
}

// fakeSystemd — юниты и их состояния. Запущенный юнит получает состояние из
// then («» — сразу кончился и забыт).
type fakeSystemd struct {
	mu    sync.Mutex
	units map[string]string
	then  map[string]string
	props map[string][]property // с чем запускали
	calls []string
}

// set — юнит name в состоянии state.
func (f *fakeSystemd) set(name, state string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.units[name] = state
}

// after — в каком состоянии окажется запущенный юнит name.
func (f *fakeSystemd) after(name, state string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.then[name] = state
}

func (f *fakeSystemd) state(name string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.units[name]
}

func (f *fakeSystemd) called() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}

// prop — свойство name юнита unit, с которым его запустили.
func (f *fakeSystemd) prop(unit, name string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, p := range f.props[unit] {
		if p.Name == name {
			return fmt.Sprint(p.Value.Value())
		}
	}
	return ""
}

func (f *fakeSystemd) note(verb, name string) {
	f.calls = append(f.calls, verb+" "+name)
}

func (f *fakeSystemd) ListUnitsByPatterns(states, patterns []string) ([]unitStatus, *dbus.Error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	res := []unitStatus{}
	for n, st := range f.units {
		for _, p := range patterns {
			if ok, _ := path.Match(p, n); ok {
				res = append(res, unitStatus{Name: n, ActiveState: st, Path: "/unit", JobPath: "/"})
			}
		}
	}
	return res, nil
}

func (f *fakeSystemd) StartTransientUnit(name, mode string, props []property, aux []auxUnit) (dbus.ObjectPath, *dbus.Error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.note("start", name)
	if _, ok := f.units[name]; ok {
		return "/", &dbus.Error{Name: systemdName + ".UnitExists", Body: []any{"exists"}}
	}
	if f.props[name] = props; len(aux) > 0 {
		f.props[aux[0].Name] = aux[0].Props
	}
	if st := f.then[name]; st != "" {
		f.units[name] = st
	}
	return "/job", nil
}

func (f *fakeSystemd) StopUnit(name, mode string) (dbus.ObjectPath, *dbus.Error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.note("stop", name)
	delete(f.units, name)
	return "/job", nil
}

func (f *fakeSystemd) ResetFailedUnit(name string) *dbus.Error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.note("reset", name)
	delete(f.units, name)
	return nil
}

func (f *fakeSystemd) GetUnit(name string) (dbus.ObjectPath, *dbus.Error) { return "/unit", nil }

type fakeUnit struct{}

func (fakeUnit) Get(iface, prop string) (dbus.Variant, *dbus.Error) {
	if prop == "InvocationID" {
		return dbus.MakeVariant([]byte{0xab, 0xcd}), nil
	}
	return dbus.MakeVariant(uint64(time.Now().Add(time.Hour).UnixMicro())), nil
}

// fakeSystem — Manager над двумя поддельными systemd.
func fakeSystem(t *testing.T) (m *Manager, user, system *fakeSystemd) {
	t.Helper()
	start := func() (*fakeSystemd, *dbus.Conn) {
		server, client := testBus(t)
		f := &fakeSystemd{units: map[string]string{}, then: map[string]string{}, props: map[string][]property{}}
		server.Export(f, systemdPath, ifManager)
		server.Export(fakeUnit{}, "/unit", "org.freedesktop.DBus.Properties")
		if r, err := server.RequestName(systemdName, dbus.NameFlagDoNotQueue); err != nil || r != dbus.RequestNameReplyPrimaryOwner {
			t.Fatalf("name: %v %v", r, err)
		}
		return f, client
	}
	user, uc := start()
	system, sc := start()
	return NewManager(uc, sc), user, system
}

func fakeJournal(t *testing.T, f func(args []string) string) {
	old := readJournal
	readJournal = func(args []string) ([]byte, error) { return []byte(f(args)), nil }
	t.Cleanup(func() { readJournal = old })
}

// Действие «сразу» не вышло — Schedule говорит почему, а не «всё хорошо».
func TestScheduleNowFails(t *testing.T) {
	m, user, _ := fakeSystem(t)
	fakeJournal(t, func([]string) string { return "Call to PowerOff failed: Operation inhibited\n-- cursor: c\n" })
	if err := m.Schedule(Request{Action: Poweroff}, time.Now()); err != nil {
		t.Fatalf("started: %v", err)
	}
	user.after("magicos-power-poweroff.service", "failed")
	err := m.Schedule(Request{Action: Poweroff}, time.Now())
	if !errors.Is(err, ErrFailed) || !strings.Contains(err.Error(), "Operation inhibited") {
		t.Fatalf("%v", err)
	}
}

// Отметка об упавшем обновлении переживает новое действие; то же действие
// её заменяет.
func TestScheduleKeepsFailed(t *testing.T) {
	m, _, system := fakeSystem(t)
	const failed = "magicos-power-reboot-update.service"
	system.set(failed, "failed")
	if err := m.Schedule(Request{Action: Suspend}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if system.state(failed) != "failed" {
		t.Fatalf("the failure is gone: %v", system.called())
	}
	system.after(failed, "activating")
	if err := m.Schedule(Request{Action: Reboot, Update: true}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if want := []string{"reset " + failed, "start " + failed}; !reflect.DeepEqual(system.called(), want) {
		t.Fatalf("%v, want %v", system.called(), want)
	}
}

// Отложенное действие проверяет срок, а выключение — ещё и чужой pacman;
// обновление говорит по-английски.
func TestScheduleLater(t *testing.T) {
	m, user, system := fakeSystem(t)
	user.after("magicos-power-poweroff.timer", "active")
	if err := m.Schedule(Request{Action: Poweroff, Delay: Delay{Mode: In, In: time.Hour}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	pre := user.prop("magicos-power-poweroff.service", "ExecStartPre")
	if !strings.Contains(pre, "on-time") || !strings.Contains(pre, "pacman-idle") {
		t.Fatalf("checks: %q", pre)
	}
	system.after("magicos-power-reboot-update-anyway.timer", "active")
	r := Request{Action: Reboot, Update: true, OnError: GoOnError, Delay: Delay{Mode: In, In: time.Hour}}
	if err := m.Schedule(r, time.Now()); err != nil {
		t.Fatal(err)
	}
	const svc = "magicos-power-reboot-update-anyway.service"
	if pre, env := system.prop(svc, "ExecStartPre"), system.prop(svc, "Environment"); !strings.Contains(pre, "on-time") || !strings.Contains(env, "LC_ALL=C.UTF-8") {
		t.Fatalf("%q %q", pre, env)
	}
	// Пока вводили пароль, срок прошёл: systemd такой таймер не запускает.
	system.after("magicos-power-reboot-update-anyway.timer", "")
	r.Delay.In = time.Minute
	if err := m.Schedule(r, time.Now().Add(-2*time.Minute)); !errors.Is(err, ErrPassed) {
		t.Fatalf("%v", err)
	}
}

// Отказ от действия после обновления: само обновление не трогаем.
func TestStay(t *testing.T) {
	m, _, system := fakeSystem(t)
	system.set("magicos-power-reboot-update.service", "activating")
	system.after(StayUnit, "active")
	ps, err := m.List()
	if err != nil || len(ps) != 1 || ps[0].Status != Running || ps[0].Stay {
		t.Fatalf("%+v %v", ps, err)
	}
	for range 2 { // второй раз — уже отмечено
		if err := m.Cancel(ps[0]); err != nil {
			t.Fatal(err)
		}
	}
	if system.state("magicos-power-reboot-update.service") != "activating" {
		t.Fatal("the update was interrupted")
	}
	if ps, _ = m.List(); len(ps) != 1 || !ps[0].Stay {
		t.Fatalf("%+v", ps)
	}
	ps[0].Locked = true
	if err := m.Cancel(ps[0]); !errors.Is(err, ErrLocked) {
		t.Fatalf("locked: %v", err)
	}
}

// Журнал читается целиком один раз, дальше — только новое.
func TestLogFollows(t *testing.T) {
	m, _, _ := fakeSystem(t)
	var asked []string
	answers := []string{"one\ntwo\n-- cursor: c2\n", "-- cursor: c2\n", "three\n-- cursor: c3\n"}
	fakeJournal(t, func(args []string) string {
		a := answers[len(asked)]
		asked = append(asked, strings.Join(args, " "))
		return a
	})
	p := Pending{Request: Request{Action: Reboot, Update: true}, Status: Running}
	var got []string
	for range answers {
		var err error
		if got, err = m.Log(p); err != nil {
			t.Fatal(err)
		}
	}
	if !reflect.DeepEqual(got, []string{"one", "two", "three"}) {
		t.Fatalf("%q", got)
	}
	if strings.Contains(asked[0], "-n ") || strings.Contains(asked[0], "after-cursor") || !strings.Contains(asked[2], "--after-cursor=c2") ||
		!strings.HasSuffix(asked[2], "_SYSTEMD_INVOCATION_ID=abcd") {
		t.Fatalf("%q", asked)
	}
}
