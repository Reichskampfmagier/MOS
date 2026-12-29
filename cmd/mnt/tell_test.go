package main

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/godbus/dbus/v5"

	"mos/internal/notify"
)

// noted — перехватить уведомления.
func noted(t *testing.T) *[]string {
	var got []string
	run := notify.Run
	t.Cleanup(func() { notify.Run = run })
	notify.Run = func(_ string, args ...string) error { got = append(got, strings.Join(args, " ")); return nil }
	return &got
}

// Итог — уведомлением, только если окно не в фокусе: об отключении — после
// долгого, об ошибке — всегда, но не когда человек сам закрыл окно пароля.
func TestTell(t *testing.T) {
	got := noted(t)
	for _, c := range []struct {
		name string
		key  rune
		blur bool
		ago  time.Duration
		err  error
		want string
	}{
		{name: "in focus", key: 'x', ago: time.Minute},
		{name: "short", key: 'x', blur: true},
		{name: "eject", key: 'x', blur: true, ago: time.Minute, want: "-a mnt -- safe to unplug sdb1"},
		{name: "unmount", key: 'f', blur: true, ago: time.Minute, want: "-a mnt -- unmounted sdb1"},
		{name: "busy", key: 'f', blur: true, err: errBusy, want: "-a mnt -u critical -- mnt sdb1 · busy · in use"},
		{name: "busy in focus", key: 'f', err: errBusy},
		{name: "password closed", key: 'f', blur: true, err: dbus.Error{Name: udisksErr + "NotAuthorizedDismissed"}},
	} {
		*got = nil
		d := stick("/mnt/a")
		if c.key == 'x' {
			d = stick()
		}
		m := press(newModel([]device{d}), c.key, tea.KeyEnter)
		if c.blur {
			m, _ = send(m, tea.BlurMsg{})
		}
		j := m.jobs["/dev/sdb1"]
		j.start = j.start.Add(-c.ago)
		if _, cmd := finished(m, "/dev/sdb1", c.err, d); cmd != nil {
			cmd()
		}
		if strings.Join(*got, "|") != c.want {
			t.Errorf("%s: %q", c.name, *got)
		}
	}
}

// Терминал закрыли, пока диск отключался: сказать, что можно вынимать.
func TestFinishTells(t *testing.T) {
	got := noted(t)
	m := press(newModel([]device{stick()}), 'x', tea.KeyEnter)
	j := m.jobs["/dev/sdb1"]
	j.start, j.do = j.start.Add(-time.Minute), func() opDoneMsg { return opDoneMsg{question: j.question} }
	if !m.finish(noTerminal{}) || strings.Join(*got, "|") != "-a mnt -- safe to unplug sdb1" {
		t.Fatalf("%q", *got)
	}
}

func TestAppeared(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	got := noted(t)
	plug := func(devs ...device) {
		out, _ := json.Marshal(map[string]any{"blockdevices": devs})
		fakeLsblk(t, string(out), nil)
	}
	card := disk("mmcblk0", 3)
	card.Size, card.Tran = 127_865_454_592, ptr("mmc")
	empty := disk("sdd", 4)
	empty.Size = 0
	stick := disk("sdb", 1, part("sdb1", "vfat"))
	stick.Size = 31_914_983_424
	check := func(want string, names ...string) {
		t.Helper()
		*got = nil
		for _, n := range names {
			if err := appeared(n); err != nil {
				t.Fatal(err)
			}
		}
		if g := strings.ReplaceAll(strings.Join(*got, "|"), "-a mnt -h string:desktop-entry:mos-mnt -- ", ""); g != want {
			t.Fatalf("%q, want %q", g, want)
		}
	}
	old := disk("sda", 9)
	plug(old)
	check("", "sda") // списка ещё нет: диск был раньше
	if err := seen(); err != nil {
		t.Fatal(err)
	}
	plug(old, stick, card, empty)
	check("USB drive · 32 GB|SD card · 128 GB", "sda", "sdb", "mmcblk0", "sdd", "sdz", "sdb1")
	check("", "sdb", "mmcblk0") // диск изменился, но тот же
	stick.Seq = "12"
	plug(old, stick, card, empty)
	check("USB drive · 32 GB", "sdb") // вынули и вставили

	fakeLsblk(t, "", errors.New("no lsblk"))
	if appeared("sdb") == nil {
		t.Fatal("error lost")
	}
}

// Дисков при входе не было — первый вставленный всё равно новость.
func TestSeenNothing(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	got := noted(t)
	fakeLsblk(t, `{"blockdevices":[]}`, nil)
	if err := seen(); err != nil {
		t.Fatal(err)
	}
	out, _ := json.Marshal(map[string]any{"blockdevices": []device{disk("sdb", 1)}})
	fakeLsblk(t, string(out), nil)
	if err := appeared("sdb"); err != nil || len(*got) != 1 {
		t.Fatal(err, *got)
	}
}
