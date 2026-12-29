package bluez

import (
	"bufio"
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

// Стенд: своя шина D-Bus и на ней поддельный BlueZ — один адаптер и устройства,
// которые тест кладёт рядом. Настоящего Bluetooth тесты не касаются. Нет
// dbus-daemon — такие тесты пропускаются.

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

func testBus(t *testing.T) string {
	t.Helper()
	bin, err := exec.LookPath("dbus-daemon")
	if err != nil {
		t.Skip("no dbus-daemon")
	}
	dir, err := os.MkdirTemp("", "bluezbus") // путь сокета — не длиннее 107 знаков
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

const hci = dbus.ObjectPath("/org/bluez/hci0")

type fakeBluez struct {
	conn *dbus.Conn

	mu    sync.Mutex
	objs  map[dbus.ObjectPath]map[string]map[string]dbus.Variant
	log   []string
	agent dbus.Sender                                   // кто назвался агентом
	pair  func(f *fakeBluez, dev dbus.ObjectPath) error // что происходит при сопряжении
	fail  map[string]*dbus.Error                        // метод → ошибка
}

func newFake(t *testing.T, addr string) *fakeBluez {
	t.Helper()
	f := &fakeBluez{conn: busConn(t, addr), fail: map[string]*dbus.Error{},
		objs: map[dbus.ObjectPath]map[string]map[string]dbus.Variant{
			hci: {ifAdapter: {"Alias": dbus.MakeVariant("desk"), "Powered": dbus.MakeVariant(true)}},
		}}
	f.conn.Export(fakeRoot{f}, "/", ifObjManager)
	f.conn.Export(fakeMgr{f}, "/org/bluez", ifAgentMgr)
	f.conn.Export(fakeAdapter{f}, hci, ifAdapter)
	f.conn.Export(fakeProps{f, hci}, hci, ifProps)
	if r, err := f.conn.RequestName(busName, dbus.NameFlagDoNotQueue); err != nil || r != dbus.RequestNameReplyPrimaryOwner {
		t.Fatalf("name: %v %v", r, err)
	}
	return f
}

// add кладёт устройство рядом; возвращает его путь.
func (f *fakeBluez) add(addr string, p map[string]any) dbus.ObjectPath {
	path := hci + dbus.ObjectPath("/dev_"+strings.ReplaceAll(addr, ":", "_"))
	props := map[string]dbus.Variant{"Adapter": dbus.MakeVariant(hci), "Address": dbus.MakeVariant(addr)}
	for k, v := range p {
		props[k] = dbus.MakeVariant(v)
	}
	f.mu.Lock()
	f.objs[path] = map[string]map[string]dbus.Variant{ifDevice: props}
	f.mu.Unlock()
	f.conn.Export(fakeDevice{f, path}, path, ifDevice)
	f.conn.Export(fakeProps{f, path}, path, ifProps)
	f.changed(path)
	return path
}

func (f *fakeBluez) changed(path dbus.ObjectPath) {
	f.conn.Emit(path, ifProps+".PropertiesChanged", ifDevice, map[string]dbus.Variant{}, []string{})
}

func (f *fakeBluez) put(path dbus.ObjectPath, iface, name string, v any) {
	f.mu.Lock()
	if f.objs[path][iface] == nil {
		f.objs[path][iface] = map[string]dbus.Variant{}
	}
	f.objs[path][iface][name] = dbus.MakeVariant(v)
	f.mu.Unlock()
	f.changed(path)
}

func (f *fakeBluez) note(s string, args ...any) *dbus.Error {
	f.mu.Lock()
	defer f.mu.Unlock()
	s = fmt.Sprintf(s, args...)
	f.log = append(f.log, s)
	return f.fail[s]
}

func (f *fakeBluez) calls() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return strings.Join(f.log, " | ")
}

// ask — BlueZ зовёт агента.
func (f *fakeBluez) ask(method string, args ...any) *dbus.Call {
	f.mu.Lock()
	to := string(f.agent)
	f.mu.Unlock()
	return f.conn.Object(to, agentPath).Call(ifAgent+"."+method, 0, args...)
}

// fails — метод method отвечает ошибкой name.
func (f *fakeBluez) fails(method, name string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fail[method] = bluezErr(name)
}

// onPair — что происходит при сопряжении.
func (f *fakeBluez) onPair(do func(f *fakeBluez, dev dbus.ObjectPath) error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pair = do
}

func (f *fakeBluez) clear() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.log = nil
}

func bluezErr(name string) *dbus.Error {
	return &dbus.Error{Name: errPrefix + name, Body: []any{name}}
}

type fakeRoot struct{ f *fakeBluez }

func (r fakeRoot) GetManagedObjects() (map[dbus.ObjectPath]map[string]map[string]dbus.Variant, *dbus.Error) {
	r.f.mu.Lock()
	defer r.f.mu.Unlock()
	out := map[dbus.ObjectPath]map[string]map[string]dbus.Variant{}
	for p, ifs := range r.f.objs {
		out[p] = map[string]map[string]dbus.Variant{}
		for i, ps := range ifs {
			out[p][i] = map[string]dbus.Variant{}
			for k, v := range ps {
				out[p][i][k] = v
			}
		}
	}
	return out, nil
}

type fakeMgr struct{ f *fakeBluez }

func (m fakeMgr) RegisterAgent(s dbus.Sender, path dbus.ObjectPath, capability string) *dbus.Error {
	m.f.mu.Lock()
	m.f.agent = s
	m.f.mu.Unlock()
	return m.f.note("agent %s", capability)
}
func (m fakeMgr) RequestDefaultAgent(path dbus.ObjectPath) *dbus.Error { return m.f.note("default") }

type fakeAdapter struct{ f *fakeBluez }

func (a fakeAdapter) StartDiscovery() *dbus.Error { return a.f.note("start") }
func (a fakeAdapter) StopDiscovery() *dbus.Error  { return a.f.note("stop") }
func (a fakeAdapter) RemoveDevice(dev dbus.ObjectPath) *dbus.Error {
	a.f.mu.Lock()
	delete(a.f.objs, dev)
	a.f.mu.Unlock()
	a.f.changed(hci)
	return a.f.note("remove")
}

type fakeProps struct {
	f    *fakeBluez
	path dbus.ObjectPath
}

func (p fakeProps) Get(iface, name string) (dbus.Variant, *dbus.Error) {
	p.f.mu.Lock()
	defer p.f.mu.Unlock()
	v, ok := p.f.objs[p.path][iface][name]
	if !ok {
		return dbus.Variant{}, bluezErr("InvalidArguments")
	}
	return v, nil
}
func (p fakeProps) Set(iface, name string, v dbus.Variant) *dbus.Error {
	if err := p.f.note("%s=%v", name, v.Value()); err != nil {
		return err
	}
	p.f.put(p.path, iface, name, v.Value())
	return nil
}

type fakeDevice struct {
	f    *fakeBluez
	path dbus.ObjectPath
}

func (d fakeDevice) Pair() *dbus.Error {
	if err := d.f.note("pair"); err != nil {
		return err
	}
	d.f.mu.Lock()
	pair := d.f.pair
	d.f.mu.Unlock()
	if pair != nil {
		if err := pair(d.f, d.path); err != nil {
			return bluezErr("AuthenticationFailed")
		}
	}
	d.f.put(d.path, ifDevice, "Paired", true)
	return nil
}
func (d fakeDevice) CancelPairing() *dbus.Error { return d.f.note("cancel") }
func (d fakeDevice) Connect() *dbus.Error {
	if err := d.f.note("connect"); err != nil {
		return err
	}
	d.f.put(d.path, ifDevice, "Connected", true)
	return nil
}
func (d fakeDevice) Disconnect() *dbus.Error {
	d.f.put(d.path, ifDevice, "Connected", false)
	return d.f.note("disconnect")
}

// stand — поддельный BlueZ и клиент, который с ним говорит.
func stand(t *testing.T) (*fakeBluez, *Client) {
	t.Helper()
	addr := testBus(t)
	f := newFake(t, addr)
	return f, client(t, addr, f)
}

func client(t *testing.T, addr string, f *fakeBluez) *Client {
	t.Helper()
	c, err := newClient(busConn(t, addr))
	if err != nil {
		t.Fatal(err)
	}
	c.block = func(on bool) error { return f.block(on) }
	return c
}

func (f *fakeBluez) block(on bool) error {
	if f != nil {
		f.note("block=%v", on)
	}
	return nil
}

// until ждёт снимок, который подходит.
func until(t *testing.T, c *Client, what string, ok func(Snapshot) bool) Snapshot {
	t.Helper()
	after := time.After(5 * time.Second)
	var last State
	for {
		ch := make(chan State, 1)
		go func() { ch <- c.Next() }()
		select {
		case s := <-ch:
			if last = s; s.Err == nil && ok(s.Snap) {
				return s.Snap
			}
		case <-after:
			t.Fatalf("no snapshot: %s; last: %+v", what, last)
		}
	}
}
