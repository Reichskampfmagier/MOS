package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mos/internal/clock"
)

func write(t *testing.T, data string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "clock.json")
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// Одна негодная запись не стоит всех остальных, а испорченная громкость —
// тишины.
func TestLoadSkipsBadRecord(t *testing.T) {
	path := write(t, `{"Version": 2, "Volume": "loud", "Daylight": false,
		"Timers": [{"ID": 1, "Status": "wait", "Total": 60000}],
		"Alarms": [{"ID": 1, "Status": "on", "Hour": 7}, {"ID": 2, "Status": "on", "Hour": 99999999999}, {"ID": 3, "Status": "off", "Hour": 9}],
		"Events": 5}`)
	st, damage, err := load(path)
	if err != nil || damage == nil {
		t.Fatalf("damage %v, err %v", damage, err)
	}
	if len(st.Timers) != 1 || len(st.Alarms) != 2 || st.Alarms[1].ID != 3 || st.Daylight == nil || *st.Daylight {
		t.Fatalf("state %+v", st)
	}
	s := clock.NewStore(func() {})
	if n := s.Restore(st); n != 0 || s.Volume() != clock.DefaultVolume {
		t.Fatalf("skipped %d, volume %d", n, s.Volume())
	}
}

// Файл не разобрать совсем — пустое состояние; файл новой версии читается,
// насколько понятен.
func TestLoadWholeFile(t *testing.T) {
	if st, damage, err := load(write(t, `{"Version": 2, "Alarms": [`)); err != nil || damage == nil || len(st.Alarms) != 0 {
		t.Fatalf("cut file: %+v, %v, %v", st, damage, err)
	}
	if st, damage, _ := load(write(t, `{"Version": 99, "Alarms": [{"ID": 1, "Status": "on", "Hour": 7}]}`)); damage == nil || len(st.Alarms) != 1 {
		t.Fatalf("newer file: %+v, %v", st, damage)
	}
	if _, damage, err := load(filepath.Join(t.TempDir(), "none")); damage != nil || err != nil {
		t.Fatalf("no file: %v, %v", damage, err)
	}
}

// Записанное читается обратно без потерь и замечаний; права — только свои.
func TestSaveLoad(t *testing.T) {
	s := clock.NewStore(func() {})
	id, _ := s.AddAlarm(7, 30, 1)
	s.RenameAlarm(id, "work")
	if err := s.SetVolume(0); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "mos", "clock.json")
	if err := save(path, s.State()); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", fi.Mode())
	}
	if fi, _ := os.Stat(filepath.Dir(path)); fi.Mode().Perm() != 0o700 {
		t.Fatalf("dir mode %v", fi.Mode())
	}
	st, damage, err := load(path)
	if err != nil || damage != nil {
		t.Fatalf("damage %v, err %v", damage, err)
	}
	r := clock.NewStore(func() {})
	if n := r.Restore(st); n != 0 || r.Volume() != 0 || r.ListAlarms()[0] != s.ListAlarms()[0] {
		t.Fatalf("restored %+v, skipped %d", r.State(), n)
	}
}

// Отложенный раньше файл новая порча не затирает.
func TestSetAside(t *testing.T) {
	path := write(t, "broken")
	old := path + ".bad"
	if err := os.WriteFile(old, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	name, err := setAside(path)
	if err != nil || !strings.HasPrefix(name, "clock.json.bad-") {
		t.Fatalf("%q, %v", name, err)
	}
	if b, _ := os.ReadFile(filepath.Join(filepath.Dir(path), name)); string(b) != "broken" {
		t.Fatalf("saved %q", b)
	}
	if b, _ := os.ReadFile(old); string(b) != "old" {
		t.Fatalf("old copy %q", b)
	}
}

// Не записалось — коротко почему, без путей; окнам — один раз.
func TestSaveTrouble(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	err := save(filepath.Join(file, "clock.json"), clock.State{}) // папки быть не может
	if got := saveTrouble(err); got != "not saved: not a directory" {
		t.Fatalf("got %q", got)
	}
	told := 0
	bad := &trouble{changed: func() { told++ }, tell: func(string, func() bool) {}}
	bad.set(&bad.save, saveTrouble(err))
	bad.set(&bad.save, saveTrouble(err))
	if told != 1 || bad.String() == "" {
		t.Fatalf("told %d, %q", told, bad)
	}
	bad.set(&bad.save, saveTrouble(nil))
	if told != 2 || bad.String() != "" {
		t.Fatalf("told %d, %q", told, bad)
	}
}

func TestWakeName(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	for _, c := range []struct {
		at   time.Time
		want string
	}{
		{time.Time{}, ""},
		{now, ""},
		{now.Add(90*time.Second + 300*time.Millisecond), "mos-clock-wake@1800000090.timer"},
	} {
		if got := wakeName(c.at, now); got != c.want {
			t.Errorf("%v: %q, want %q", c.at, got, c.want)
		}
	}
}
