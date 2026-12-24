package wifi

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

// Стенд: своя шина D-Bus (dbus-daemon в папке теста) и на ней поддельный
// systemd. Настоящих служб тесты не касаются. Нет dbus-daemon — такие
// тесты пропускаются.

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

// testBus запускает шину и возвращает её адрес.
func testBus(t *testing.T) string {
	t.Helper()
	bin, err := exec.LookPath("dbus-daemon")
	if err != nil {
		t.Skip("no dbus-daemon")
	}
	dir, err := os.MkdirTemp("", "wifibus") // путь сокета — не длиннее 107 знаков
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
	return strings.TrimSpace(addr)
}

func busConn(t *testing.T, addr string) *dbus.Conn {
	t.Helper()
	c, err := dbus.Connect(addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

// fakeSystemd — поддельный systemd: службы wg-quick@ и их состояния.
type fakeSystemd struct {
	conn *dbus.Conn

	mu     sync.Mutex
	state  map[string]string // подключение → ActiveState
	broken map[string]string // «start nl» → состояние, в котором служба окажется вместо нужного
	log    []string          // что просили и какие подключения включены в этот миг
	jobs   int
	both   int // сколько самое большее было включено сразу
}

// sysProps — свойства объекта (Properties.Get).
type sysProps func(prop string) (string, bool)

func (p sysProps) Get(iface, prop string) (dbus.Variant, *dbus.Error) {
	if v, ok := p(prop); ok {
		return dbus.MakeVariant(v), nil
	}
	return dbus.Variant{}, &dbus.Error{Name: "org.freedesktop.DBus.Error.UnknownObject", Body: []any{"gone"}}
}

type sysManager struct{ f *fakeSystemd }

// newSystemd — поддельный systemd и watcher, который говорит с ним; on —
// что включено.
func newSystemd(t *testing.T, on ...string) (*fakeSystemd, *watcher) {
	t.Helper()
	addr := testBus(t)
	f := &fakeSystemd{conn: busConn(t, addr), state: map[string]string{}, broken: map[string]string{}}
	for _, n := range on {
		f.state[n] = "active"
	}
	f.conn.Export(sysManager{f}, systemdPath, ifManager)
	if r, err := f.conn.RequestName(systemdName, dbus.NameFlagDoNotQueue); err != nil || r != dbus.RequestNameReplyPrimaryOwner {
		t.Fatalf("name: %v %v", r, err)
	}
	return f, &watcher{conn: busConn(t, addr), boot: func(name string) error { f.note("boot " + name); return nil }}
}

func (f *fakeSystemd) note(s string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.log = append(f.log, s)
}

// breaks — после действия what («start nl») служба окажется в состоянии
// state; stuck — не кончит его никогда.
func (f *fakeSystemd) breaks(what, state string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.broken[what] = state
}

// together — сколько самое большее было включено сразу.
func (f *fakeSystemd) together() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.both
}

func (f *fakeSystemd) calls() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return strings.Join(f.log, ", ")
}

func (f *fakeSystemd) is(name string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.state[name]
}

func (f *fakeSystemd) unit(unit string) (string, dbus.ObjectPath) {
	name := strings.TrimSuffix(strings.TrimPrefix(unit, "wg-quick@"), ".service")
	return name, dbus.ObjectPath("/org/freedesktop/systemd1/unit/" + name)
}

func (m sysManager) LoadUnit(unit string) (dbus.ObjectPath, *dbus.Error) {
	name, p := m.f.unit(unit)
	m.f.conn.Export(sysProps(func(prop string) (string, bool) {
		if prop == "UnitFileState" {
			return "disabled", true
		}
		if s := m.f.is(name); s != "" {
			return s, true
		}
		return "inactive", true
	}), p, "org.freedesktop.DBus.Properties")
	return p, nil
}

func (m sysManager) StartUnit(unit, mode string) (dbus.ObjectPath, *dbus.Error) {
	return m.f.job("start", unit, "activating", "active"), nil
}

func (m sysManager) StopUnit(unit, mode string) (dbus.ObjectPath, *dbus.Error) {
	return m.f.job("stop", unit, "deactivating", "inactive"), nil
}

// job — задание: служба сначала в состоянии during, потом — в after.
func (f *fakeSystemd) job(verb, unit, during, after string) dbus.ObjectPath {
	name, _ := f.unit(unit)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.log = append(f.log, verb+" "+name)
	if s := f.broken[verb+" "+name]; s != "" {
		after = s
	}
	f.jobs++
	p := dbus.ObjectPath(fmt.Sprintf("/org/freedesktop/systemd1/job/%d", f.jobs))
	f.state[name] = during
	done := false
	f.conn.Export(sysProps(func(string) (string, bool) {
		f.mu.Lock()
		defer f.mu.Unlock()
		return "running", !done
	}), p, "org.freedesktop.DBus.Properties")
	if after == "stuck" {
		return p // задание не кончается никогда
	}
	time.AfterFunc(20*time.Millisecond, func() {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.state[name], done = after, true
		on := 0
		for _, s := range f.state {
			if s == "active" {
				on++
			}
		}
		f.both = max(f.both, on)
	})
	return p
}

// Смена подключения: новое поднимается раньше, чем опускается прежнее, —
// ни мига без защиты. Автозапуск — последним.
func TestVPNStartOrder(t *testing.T) {
	f, w := newSystemd(t, "nl")
	if err := w.vpnStart("us", []string{"nl", "de"}); err != nil {
		t.Fatal(err)
	}
	if got := f.calls(); got != "start us, stop nl, boot us" {
		t.Fatalf("order: %s", got)
	}
	if f.is("us") != "active" || f.is("nl") != "inactive" || f.together() != 2 {
		t.Fatalf("us %s, nl %s, together %d", f.is("us"), f.is("nl"), f.together())
	}
	if err := w.vpnStop("us"); err != nil || f.is("us") != "inactive" {
		t.Fatalf("stop: %v %s", err, f.is("us"))
	}
	if got := f.calls(); !strings.HasSuffix(got, "stop us, boot -") {
		t.Fatalf("stop: %s", got)
	}
}

// Новое не поднялось — прежнее никто не трогал, автозапуск тоже.
func TestVPNStartFails(t *testing.T) {
	f, w := newSystemd(t, "nl")
	f.breaks("start us", "failed")
	err := w.vpnStart("us", []string{"nl"})
	if err == nil || !strings.HasPrefix(err.Error(), "failed") {
		t.Fatalf("error: %v", err)
	}
	if got := f.calls(); got != "start us" || f.is("nl") != "active" {
		t.Fatalf("calls: %s; nl is %s", got, f.is("nl"))
	}
}

// Прежнее не выключилось — новое выключается: вдвоём они не пропускают
// ничего.
func TestVPNOldDoesNotStop(t *testing.T) {
	f, w := newSystemd(t, "nl")
	f.breaks("stop nl", "active")
	err := w.vpnStart("us", []string{"nl"})
	if err == nil || !strings.HasPrefix(err.Error(), "nl: ") {
		t.Fatalf("error: %v", err)
	}
	if got := f.calls(); got != "start us, stop nl, stop us" || f.is("nl") != "active" || f.is("us") != "inactive" {
		t.Fatalf("calls: %s; nl %s, us %s", got, f.is("nl"), f.is("us"))
	}
}

// Новое поднимается бесконечно (имя сервера не находится: у wg-quick@ нет
// предела попыток) — через vpnWait оно отменяется, прежнее работает.
func TestVPNStartTimeout(t *testing.T) {
	old := vpnWait
	vpnWait = 300 * time.Millisecond
	defer func() { vpnWait = old }()
	f, w := newSystemd(t, "nl")
	f.breaks("start us", "stuck")
	if err := w.vpnStart("us", []string{"nl"}); !errors.Is(err, errTimeout) {
		t.Fatalf("error: %v", err)
	}
	if got := f.calls(); got != "start us, stop us" || f.is("nl") != "active" || f.is("us") != "inactive" {
		t.Fatalf("calls: %s; nl %s, us %s", got, f.is("nl"), f.is("us"))
	}
}
