package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"

	"magicos/internal/notify"
)

// Ни один тест не должен дойти до настоящих дисков: системной шины у них нет,
// lsblk и уведомления подменены. Тесты с udisks2 поднимают свою шину (bus).
func TestMain(m *testing.M) {
	os.Setenv("DBUS_SYSTEM_BUS_ADDRESS", "unix:path=/nonexistent/magicos-test")
	lsblk = func() ([]byte, error) { return nil, errors.New("lsblk is not faked") }
	notify.Run = func(string, ...string) error { return errors.New("no notifications in tests") }
	os.Exit(m.Run())
}

func ptr(s string) *string { return &s }

// Образцы устройств.
func disk(name string, seq int, parts ...device) device {
	return device{Name: name, Path: "/dev/" + name, Size: 16 << 30, Serial: ptr("S-" + name), TableUUID: ptr("T-" + name),
		Seq: json.Number(fmt.Sprint(seq)), Type: "disk", Removable: true, Hotplug: true, Tran: ptr("usb"), Children: parts}
}

func part(name, fs string, mounts ...string) device {
	d := device{Name: name, Path: "/dev/" + name, Size: 8 << 30, Type: "part", UUID: ptr("U-" + name), PartUUID: ptr("P-" + name)}
	if fs != "" {
		d.FSType = ptr(fs)
	}
	for _, m := range mounts {
		d.MountPoints = append(d.MountPoints, ptr(m))
	}
	return d
}

func crypt(name string, mounts ...string) device {
	d := part(name, "ext4", mounts...)
	d.Path, d.Type, d.PartUUID = "/dev/mapper/"+name, "crypt", nil
	return d
}

func with(d device, children ...device) device { d.Children = children; return d }

// world — поддельные диски: их показывает lsblk и меняет udisks2.
type world struct {
	sync.Mutex
	devs   []device
	calls  []string
	fail   map[string]*dbus.Error // действие → отказ
	before func(call string)      // перед действием
	server *dbus.Conn
}

func (w *world) install(t *testing.T) {
	old := lsblk
	t.Cleanup(func() { lsblk = old })
	lsblk = func() ([]byte, error) {
		w.Lock()
		defer w.Unlock()
		return json.Marshal(map[string]any{"blockdevices": w.devs})
	}
}

func (w *world) set(devs ...device) {
	w.Lock()
	defer w.Unlock()
	w.devs = devs
}

func (w *world) log() string {
	w.Lock()
	defer w.Unlock()
	return strings.Join(w.calls, ", ")
}

func dig(devs []device, path string) *device {
	for i := range devs {
		if devs[i].Path == path {
			return &devs[i]
		}
		if d := dig(devs[i].Children, path); d != nil {
			return d
		}
	}
	return nil
}

func (w *world) do(call string, change func()) *dbus.Error {
	if w.before != nil {
		w.before(call)
	}
	w.Lock()
	defer w.Unlock()
	w.calls = append(w.calls, call)
	if err := w.fail[call]; err != nil {
		return err
	}
	change()
	return nil
}

func objPath(dev string) dbus.ObjectPath {
	return dbus.ObjectPath(udisksRoot + "/block_devices/" + strings.ReplaceAll(filepath.Base(dev), "-", "_"))
}

type fakeManager struct{ w *world }

func (f fakeManager) ResolveDevice(spec, _ noOpts) ([]dbus.ObjectPath, *dbus.Error) {
	path, _ := spec["path"].Value().(string)
	f.w.Lock()
	defer f.w.Unlock()
	if dig(f.w.devs, path) == nil {
		return nil, nil
	}
	return []dbus.ObjectPath{objPath(path)}, nil
}

type fakeBlock struct {
	w    *world
	path string
}

func (f fakeBlock) Get(iface, prop string) (dbus.Variant, *dbus.Error) {
	f.w.Lock()
	defer f.w.Unlock()
	d := dig(f.w.devs, f.path)
	switch {
	case d == nil:
		return dbus.Variant{}, &dbus.Error{Name: "org.freedesktop.DBus.Error.UnknownObject"}
	case prop == "Size":
		return dbus.MakeVariant(d.Size), nil
	case prop == "IdUUID":
		return dbus.MakeVariant(str(d.UUID)), nil
	}
	return dbus.MakeVariant(dbus.ObjectPath(udisksRoot + "/drives/stick")), nil
}

func (f fakeBlock) Mount(noOpts) (string, *dbus.Error) {
	where := "/run/media/me/" + filepath.Base(f.path)
	return where, f.w.do("mount "+f.path, func() { dig(f.w.devs, f.path).MountPoints = []*string{&where} })
}

func (f fakeBlock) Unmount(noOpts) *dbus.Error {
	return f.w.do("unmount "+f.path, func() {
		d := dig(f.w.devs, f.path)
		d.MountPoints = d.MountPoints[1:]
	})
}

func (f fakeBlock) Lock(noOpts) *dbus.Error {
	return f.w.do("lock "+f.path, func() { dig(f.w.devs, f.path).Children = nil })
}

type fakeDrive struct {
	w        *world
	powerOff bool
}

func (f fakeDrive) Get(string, string) (dbus.Variant, *dbus.Error) {
	return dbus.MakeVariant(f.powerOff), nil
}
func (f fakeDrive) PowerOff(noOpts) *dbus.Error {
	return f.w.do("power off", func() { f.w.devs = nil })
}
func (f fakeDrive) Eject(noOpts) *dbus.Error { return f.w.do("eject", func() { f.w.devs = nil }) }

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

// bus — своя шина с поддельным udisks2 над дисками w; код под тестом считает
// её системной. stop убивает шину.
func (w *world) bus(t *testing.T, powerOff bool) (stop func()) {
	t.Helper()
	w.install(t)
	bin, err := exec.LookPath("dbus-daemon")
	if err != nil {
		t.Skip("no dbus-daemon")
	}
	dir, err := os.MkdirTemp("", "mntbus") // путь сокета — не длиннее 107 знаков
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
	if !strings.Contains(addr, dir) {
		t.Fatalf("not our bus: %s", addr)
	}
	t.Setenv("DBUS_SYSTEM_BUS_ADDRESS", strings.TrimSpace(addr))
	if w.server, err = dbus.ConnectSystemBus(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { w.server.Close() })

	const props = "org.freedesktop.DBus.Properties"
	w.server.Export(fakeManager{w}, udisksManager, udisksDest+".Manager")
	var export func(d device)
	export = func(d device) {
		o, p := fakeBlock{w, d.Path}, objPath(d.Path)
		for _, i := range []string{props, ifFS, ifEncrypted} {
			w.server.Export(o, p, i)
		}
		for _, c := range d.Children {
			export(c)
		}
	}
	for _, d := range w.devs {
		export(d)
	}
	drive := fakeDrive{w, powerOff}
	w.server.Export(drive, udisksRoot+"/drives/stick", props)
	w.server.Export(drive, udisksRoot+"/drives/stick", ifDrive)
	if _, err := w.server.RequestName(udisksDest, dbus.NameFlagDoNotQueue); err != nil {
		t.Fatal(err)
	}
	return func() { cmd.Process.Kill() }
}

func wantRows(t *testing.T, devs []device, want ...string) {
	t.Helper()
	var got []string
	for _, r := range buildRows(devs) {
		got = append(got, strings.TrimSpace(r.dev.Name+" "+r.note))
	}
	if !slices.Equal(got, want) {
		t.Fatalf("rows %q, want %q", got, want)
	}
}

func soon(t *testing.T, ch <-chan struct{}) bool {
	t.Helper()
	select {
	case _, ok := <-ch:
		return ok
	case <-time.After(5 * time.Second):
		t.Fatal("no signal")
	}
	return false
}
