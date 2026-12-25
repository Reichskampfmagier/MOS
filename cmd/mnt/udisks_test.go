package main

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"

	"magicos/internal/theme"
)

func row0(t *testing.T) row {
	t.Helper()
	devs, err := loadDevices()
	if err != nil {
		t.Fatal(err)
	}
	return buildRows(devs)[0]
}

func TestMountUnmount(t *testing.T) {
	w := &world{devs: []device{disk("sdb", 1, part("sdb1", "vfat"))}}
	w.bus(t, true)
	msg := run(ask(row0(t), actToggle))
	if msg.err != nil || msg.where != "/run/media/me/sdb1" || !msg.devs[0].Children[0].mounted() {
		t.Fatalf("%+v", msg)
	}
	// Смонтировано в двух местах — отмонтируется отовсюду.
	w.set(disk("sdb", 1, part("sdb1", "vfat", "/mnt/a", "/mnt/b")))
	if msg = run(ask(row0(t), actToggle)); msg.err != nil || msg.devs[0].Children[0].mounted() {
		t.Fatalf("%+v", msg)
	}
	if w.log() != "mount /dev/sdb1, unmount /dev/sdb1, unmount /dev/sdb1" {
		t.Fatal(w.log())
	}
}

// Перед извлечением открытое шифрование запирается; диск мгновение занят.
func TestEject(t *testing.T) {
	w := &world{devs: []device{disk("sdb", 1, with(part("sdb1", "crypto_LUKS"), crypt("luks-1")), part("sdb2", "vfat"))}}
	w.bus(t, true)
	busy := 0
	w.fail = map[string]*dbus.Error{"power off": {Name: udisksErr + "DeviceBusy"}}
	w.before = func(call string) {
		if call == "power off" {
			if busy++; busy == 2 {
				w.Lock()
				w.fail = nil
				w.Unlock()
			}
		}
	}
	if msg := run(ask(row0(t), actEject)); msg.err != nil || len(msg.devs) != 0 {
		t.Fatalf("%+v", msg)
	}
	if w.log() != "lock /dev/sdb1, power off, power off" {
		t.Fatal(w.log())
	}
}

func TestEjectReader(t *testing.T) {
	w := &world{devs: []device{disk("sdb", 1)}}
	w.bus(t, false)
	if msg := run(ask(row0(t), actEject)); msg.err != nil || w.log() != "eject" {
		t.Fatalf("%v %s", msg.err, w.log())
	}
}

// Не заперлось — питание не отключается, причина видна.
func TestEjectLockFails(t *testing.T) {
	defer func(d time.Duration) { BusyWait = d }(BusyWait)
	BusyWait = 0
	w := &world{devs: []device{disk("sdb", 1, with(part("sdb1", "crypto_LUKS"), crypt("luks-1")))}}
	w.bus(t, true)
	w.fail = map[string]*dbus.Error{"lock /dev/sdb1": {Name: udisksErr + "Failed", Body: []any{"Device or resource busy"}}}
	msg := run(ask(row0(t), actEject))
	if st, text := describe(msg.err); st != theme.Busy || text != "busy · in use" || strings.Contains(w.log(), "power") {
		t.Fatalf("%v %q, calls %s", st, text, w.log())
	}
}

// Между вопросом и ответом флешку подменили, смонтировали или отформатировали —
// udisks2 ничего не получает.
func TestNeverAnotherStick(t *testing.T) {
	was := disk("sdb", 1, part("sdb1", "vfat"))
	w := &world{devs: []device{was}}
	w.bus(t, true)
	r := row0(t)
	other := disk("sdb", 1, part("sdb1", "vfat"))
	other.Serial = ptr("another")
	formatted := disk("sdb", 1, part("sdb1", "vfat"))
	formatted.Children[0].UUID = ptr("new")
	for name, now := range map[string]device{
		"same model, plugged again": disk("sdb", 2, part("sdb1", "vfat")),
		"another serial":            other,
		"formatted":                 formatted,
		"mounted":                   disk("sdb", 1, part("sdb1", "vfat", "/mnt/a")),
		"gone":                      disk("sdc", 1, part("sdc1", "vfat")),
	} {
		w.set(now)
		for _, a := range []action{actToggle, actEject} {
			if msg := run(ask(r, a)); !errors.Is(msg.err, errChanged) {
				t.Errorf("%s: %v", name, msg.err)
			}
		}
	}
	// Смонтирован соседний раздел: вопрос тот же, но извлекать нельзя.
	w.set(disk("sdb", 1, part("sdb1", "vfat"), part("sdb2", "vfat", "/mnt/a")))
	if msg := run(ask(r, actEject)); !errors.Is(msg.err, errMounted) {
		t.Error(msg.err)
	}
	// Подменили уже после lsblk: приметы сверяются и у udisks2.
	w.set(formatted)
	if _, err := mount(r.dev); !errors.Is(err, errChanged) {
		t.Error(err)
	}
	if w.log() != "" {
		t.Fatalf("touched: %s", w.log())
	}
}

// Сигналы udisks2 — повод перечитать список; его работы (jobs) — нет.
func TestWatch(t *testing.T) {
	w := &world{devs: []device{disk("sdb", 1)}}
	stop := w.bus(t, true)
	ch := watchDisks()
	if ch == nil || !soon(t, ch) { // первое — сразу
		t.Fatal("no watch")
	}
	const added = "org.freedesktop.DBus.ObjectManager.InterfacesAdded"
	w.server.Emit(udisksRoot, added, dbus.ObjectPath(udisksRoot+"/jobs/1"), map[string]noOpts{})
	select {
	case <-ch:
		t.Fatal("a job is not a change")
	case <-time.After(3 * Settle):
	}
	for range 5 {
		w.server.Emit(udisksRoot, added, objPath("/dev/sdc"), map[string]noOpts{})
	}
	if !soon(t, ch) {
		t.Fatal("closed")
	}
	select {
	case <-ch:
		t.Fatal("a burst must give one refresh")
	case <-time.After(3 * Settle):
	}
	stop()
	if soon(t, ch) {
		t.Fatal("the bus is gone")
	}
	os.Setenv("DBUS_SYSTEM_BUS_ADDRESS", "unix:path=/nonexistent/magicos-test") // t.Setenv вернёт
	if watchDisks() != nil {
		t.Fatal("no bus — no watch")
	}
}
