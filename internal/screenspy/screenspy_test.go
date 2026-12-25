package screenspy

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestLoadMissingIsDefaults(t *testing.T) {
	s, err := load(filepath.Join(t.TempDir(), "none.json"))
	if err != nil {
		t.Fatal(err)
	}
	if s.Replay.Seconds != 60 || s.Replay.FPS != 60 || s.Replay.Bitrate != 10000 {
		t.Errorf("defaults = %+v", s.Replay)
	}
}

func TestSaveLoadRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", ConfFile)
	in := Defaults()
	in.Replay.Seconds = 120
	in.Replay.Sound = true
	in.Replay.Clean = Clean{Off: true, Days: 7}
	in.Keys = map[Action]string{RecordOne: "Mod4+Shift+r"}
	if _, err := update(path, func(s *Settings) error { *s = in; return nil }); err != nil {
		t.Fatal(err)
	}
	out, err := load(path)
	if err != nil {
		t.Fatal(err)
	}
	if out.Replay.Seconds != 120 || !out.Replay.Sound || out.Replay.Clean != (Clean{Off: true, Days: 7}) ||
		out.Shots.Clean.Days != DefaultCleanDays || out.Key(RecordOne) != "Mod4+Shift+r" {
		t.Errorf("round trip = %+v", out)
	}
}

func TestFixClampsAndDropsUnknownKeys(t *testing.T) {
	s := Settings{
		Replay: Replay{Seconds: 1, FPS: 1000, Bitrate: 0},
		Keys:   map[Action]string{"nope": "x", Full: "  "},
	}
	s.fix()
	if s.Replay.Seconds != MinSeconds || s.Replay.FPS != MaxFPS || s.Replay.Bitrate != 10000 {
		t.Errorf("fix = %+v", s.Replay)
	}
	if len(s.Keys) != 0 {
		t.Errorf("keys = %v", s.Keys)
	}
}

func TestReplayArgs(t *testing.T) {
	s := Defaults()
	s.Replay.Folder = "/v"
	a := ReplayArgs(s, "HDMI-A-2", SavedHook, true)
	want := []string{"-w", "HDMI-A-2", "-c", "mp4", "-k", "h264", "-fallback-cpu-encoding", "yes",
		"-f", "60", "-bm", "cbr", "-q", "10000", "-sc", SavedHook, "-a", "default_output",
		"-r", "60", "-replay-storage", "ram", "-o", "/v/HDMI-A-2"}
	if !slices.Equal(a, want) {
		t.Errorf("args =\n%q\nwant\n%q", a, want)
	}
	if slices.Contains(ReplayArgs(s, "HDMI-A-1", "", false), "-a") {
		t.Error("HDMI-A-1 has audio")
	}
}

func TestRecordArgs(t *testing.T) {
	s := Defaults()
	s.Record.Folder = "/r"
	now := time.Date(2026, 12, 6, 14, 3, 9, 0, time.Local)
	a := RecordArgs(s, "DP-1", RecordFile(s, "DP-1", now), false)
	if got := a[len(a)-1]; got != "/r/2026-12-06_14-03-09_DP-1.mp4" {
		t.Errorf("file = %q", got)
	}
	if slices.Contains(a, "-r") || slices.Contains(a, "-a") {
		t.Errorf("args = %q", a)
	}
}

func TestFolderTilde(t *testing.T) {
	t.Setenv("HOME", "/home/u")
	if got := folder("~/Clips", "VIDEOS", "x"); got != "/home/u/Clips" {
		t.Errorf("folder = %q", got)
	}
	if got := Short("/home/u/Clips/a.mp4"); got != "~/Clips/a.mp4" {
		t.Errorf("short = %q", got)
	}
	if got := Short("/home/user2/a"); got != "/home/user2/a" {
		t.Errorf("short other = %q", got)
	}
}

func TestKeysConf(t *testing.T) {
	if c := KeysConf(Defaults()); strings.Contains(c, "bindsym") {
		t.Errorf("defaults produce bindings:\n%s", c)
	}
	s := Defaults()
	s.Keys = map[Action]string{ReplaySave: "Mod4+Shift+Print", AreaClip: "Print"}
	c := KeysConf(s)
	want := "unbindsym --to-code Mod4+Print\nbindsym --to-code --no-warn --no-repeat Mod4+Shift+Print exec /usr/bin/screenspy save\n"
	if !strings.HasSuffix(c, want) {
		t.Errorf("conf =\n%s", c)
	}
}

func TestNormalizeKey(t *testing.T) {
	for in, want := range map[string]string{
		"print":            "print",
		"shift+ctrl+Print": "Ctrl+Shift+Print",
		"super+shift+S":    "Mod4+Shift+s",
		" win + F12 ":      "Mod4+F12",
		"control+mod1+r":   "Ctrl+Alt+r",
		"Shift+f5":         "Shift+f5",
		"XF86Launch1":      "XF86Launch1",
		"Ctrl+Return":      "Ctrl+Return",
	} {
		if got, err := NormalizeKey(in); err != nil || got != want {
			t.Errorf("NormalizeKey(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "+", "Ctrl+", "Shift", "Hyper+a", "Ctrl+Ctrl+a", "a b", "Ctrl+a;exec x",
		// Без Ctrl, Alt и Win sway отобрал бы эти клавиши у всех программ.
		"Return", "Escape", "BackSpace", "Tab", "Down", "space", "a", "Shift+a", "Shift+Return", "1", "F99"} {
		if got, err := NormalizeKey(bad); err == nil {
			t.Errorf("NormalizeKey(%q) = %q, want error", bad, got)
		}
	}
}

func TestSetKey(t *testing.T) {
	s := Defaults()
	if err := s.SetKey(RecordOne, "Mod4+shift+r"); err != nil || s.Key(RecordOne) != "Mod4+Shift+r" {
		t.Fatalf("set = %v, key %q", err, s.Key(RecordOne))
	}
	if err := s.SetKey(Full, "Mod4+Shift+R"); err == nil {
		t.Error("duplicate accepted")
	}
	if err := s.SetKey(RecordOne, "mod4+ctrl+Print"); err != nil || len(s.Keys) != 0 {
		t.Errorf("back to default: %v, keys %v", err, s.Keys)
	}
	if err := s.SetKey("nope", "a"); err == nil {
		t.Error("unknown action accepted")
	}
}

func TestParseOutputs(t *testing.T) {
	js := `[{"name":"HDMI-A-1","active":true,"focused":false},
		{"name":"HDMI-A-2","active":true,"focused":true},
		{"name":"DP-3","active":false},
		{"name":"bad name","active":true}]`
	outs, err := parseOutputs([]byte(js))
	if err != nil {
		t.Fatal(err)
	}
	if len(outs) != 2 || Focused(outs) != "HDMI-A-2" {
		t.Errorf("outputs = %+v", outs)
	}
	if Focused(nil) != "" || Focused(outs[:1]) != "HDMI-A-1" {
		t.Error("focused fallback")
	}
}

func TestInstance(t *testing.T) {
	if o, ok := instance("magicos-replay@HDMI-A-1.service", replayPrefix); !ok || o != "HDMI-A-1" {
		t.Errorf("instance = %q %v", o, ok)
	}
	if _, ok := instance("magicos-replay@.service", replayPrefix); ok {
		t.Error("empty instance accepted")
	}
	if ReplayUnit("DP-1") != "magicos-replay@DP-1.service" || RecordUnit("DP-1") != "magicos-record@DP-1.service" {
		t.Error("unit names")
	}
}

func TestAudioOutput(t *testing.T) {
	if got := AudioOutput([]string{"HDMI-A-2", "HDMI-A-1"}); got != "HDMI-A-1" {
		t.Errorf("first by number = %q", got)
	}
	if got := AudioOutput([]string{"DP-10", "DP-9"}); got != "DP-9" {
		t.Errorf("numbers compare as numbers = %q", got)
	}
	if AudioOutput(nil) != "" {
		t.Error("none")
	}
}

func TestEstimates(t *testing.T) {
	if got := HourBytes(10000, false); got != 4_500_000_000 {
		t.Errorf("hour = %d", got)
	}
	if got := ReplayBytes(60, 10000, true); got != ReplayBase+(10000+AudioKbps)*1000/8*62 {
		t.Errorf("replay = %d", got)
	}
}

func TestCleanOldOnlyOurs(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	old := now.AddDate(0, 0, -40)
	mk := func(rel string, mod time.Time) string {
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, mod, mod); err != nil {
			t.Fatal(err)
		}
		return p
	}
	a := mk("Area_2026-01-01_10-00-00.png", old)
	mk("Area_2026-12-01_10-00-00.png", now)     // свежий
	mk("holiday.png", old)                      // не наш
	mk("sub/Full_2026-01-01_10-00-00.png", old) // во вложенной папке — не наш
	if got := Old(KindShots, dir, 30, now); !slices.Equal(got, []string{a}) {
		t.Errorf("shots old = %v", got)
	}
	r := mk("HDMI-A-1/Replay_2026-01-01_10-00-00.mp4", old)
	mk("Replay_2026-01-01_10-00-00.mp4", old) // не в папке монитора
	if got := Old(KindReplay, dir, 30, now); !slices.Equal(got, []string{r}) {
		t.Errorf("replay old = %v", got)
	}
	rec := mk("2026-01-01_10-00-00_HDMI-A-2.mp4", old)
	if got := Old(KindRecord, dir, 30, now); !slices.Equal(got, []string{rec}) {
		t.Errorf("record old = %v", got)
	}
	if DirSize(dir) != 7 {
		t.Errorf("size = %d", DirSize(dir))
	}
}

func TestOutputsByNumber(t *testing.T) {
	js := `[{"name":"HDMI-A-2","active":true,"focused":true},{"name":"DP-10","active":true},{"name":"HDMI-A-1","active":true},{"name":"DP-9","active":true}]`
	outs, err := parseOutputs([]byte(js))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, o := range outs {
		names = append(names, o.Name)
	}
	if got := strings.Join(names, " "); got != "DP-9 DP-10 HDMI-A-1 HDMI-A-2" {
		t.Errorf("order = %q", got)
	}
}

// Негодная клавиша, записанная прошлой версией, не действует.
func TestStoredBareKeyDropped(t *testing.T) {
	path := filepath.Join(t.TempDir(), ConfFile)
	if err := os.WriteFile(path, []byte(`{"keys":{"area":"Return","full":"mod4+S"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := load(path)
	if err != nil || s.Key(AreaClip) != "Print" || s.Key(Full) != "Mod4+s" {
		t.Fatalf("keys %v, %v", s.Keys, err)
	}
	if c := KeysConf(s); strings.Contains(c, "Return") {
		t.Errorf("conf:\n%s", c)
	}
}

func TestBoundKeys(t *testing.T) {
	s := Defaults()
	s.Keys = map[Action]string{AreaClip: "Mod4+a", Full: "F12"}
	conf := KeysConf(s) + "bindsym --to-code --no-warn Return exec /usr/bin/screenspy save\n"
	if got := BoundKeys(conf); !slices.Equal(got, []string{"Mod4+a", "F12", "Return"}) {
		t.Errorf("bound = %q", got)
	}
}

// Испорченный файл не перезаписывается; пустой — настройки по умолчанию.
func TestUpdateKeepsBroken(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	path := filepath.Join(t.TempDir(), ConfFile)
	set := func(s *Settings) error { s.Record.Audio = true; return nil }
	broken := `{"replay":{"seconds":90},}`
	os.WriteFile(path, []byte(broken), 0o644)
	if _, err := update(path, set); err == nil {
		t.Error("broken file accepted")
	}
	if b, _ := os.ReadFile(path); string(b) != broken {
		t.Errorf("file changed: %s", b)
	}
	os.WriteFile(path, nil, 0o644)
	if s, err := update(path, set); err != nil || !s.Record.Audio || s.Record.FPS != 60 {
		t.Errorf("empty file: %+v, %v", s.Record, err)
	}
}

func TestFolders(t *testing.T) {
	t.Setenv("HOME", "/home/u")
	for in, want := range map[string]string{
		"~/Clips/": "/home/u/Clips", "~": "/home/u", " /v/x/ ": "/v/x", "Videos/x": "/home/u/Videos/x",
	} {
		if got := folder(in, "VIDEOS", "x"); got != want {
			t.Errorf("folder(%q) = %q, want %q", in, got, want)
		}
	}
	for _, ok := range []string{"", " ~/a ", "/b", "~"} {
		if got, err := CleanFolder(ok); err != nil || got != strings.TrimSpace(ok) {
			t.Errorf("CleanFolder(%q) = %q, %v", ok, got, err)
		}
	}
	for _, bad := range []string{"Videos/x", "$HOME/x", "~bob/x", "./x"} {
		if _, err := CleanFolder(bad); err == nil {
			t.Errorf("CleanFolder(%q) accepted", bad)
		}
	}
}

// Папка-ссылка чистится и считается; переименованная запись — уже не наша.
func TestCleanThroughLink(t *testing.T) {
	disk, now := t.TempDir(), time.Now()
	old := now.AddDate(0, 0, -40)
	for _, n := range []string{"2026-01-01_10-00-00_DP-1.mp4", "2026-01-01_10-00-00_DP-1_birthday.mp4",
		"2026-01-01_10-00-00_wedding.mp4", "2026-01-01_10-00-00_eDP-1.mp4"} {
		p := filepath.Join(disk, n)
		os.WriteFile(p, []byte("x"), 0o644)
		os.Chtimes(p, old, old)
	}
	link := filepath.Join(t.TempDir(), "rec")
	if err := os.Symlink(disk, link); err != nil {
		t.Fatal(err)
	}
	real, _ := filepath.EvalSymlinks(disk)
	want := []string{filepath.Join(real, "2026-01-01_10-00-00_DP-1.mp4"), filepath.Join(real, "2026-01-01_10-00-00_eDP-1.mp4")}
	for _, dir := range []string{link, link + "/", disk + "/"} {
		if got := Old(KindRecord, dir, 30, now); !slices.Equal(got, want) {
			t.Errorf("Old(%q) = %q", dir, got)
		}
		if n := DirSize(dir); n != 4 {
			t.Errorf("DirSize(%q) = %d", dir, n)
		}
	}
}

func TestUserDirAskedOnce(t *testing.T) {
	bin, home := t.TempDir(), t.TempDir()
	log := filepath.Join(bin, "log")
	os.WriteFile(filepath.Join(bin, "xdg-user-dir"), []byte("#!/bin/sh\necho x >> "+log+"\necho /media/v\n"), 0o755)
	t.Setenv("PATH", bin+":/usr/bin")
	t.Setenv("HOME", home)
	for range 5 {
		if got := Defaults().RecordDir(); got != "/media/v/Recordings" {
			t.Fatalf("dir = %q", got)
		}
	}
	if b, _ := os.ReadFile(log); strings.Count(string(b), "x") != 1 {
		t.Errorf("asked %d times", strings.Count(string(b), "x"))
	}
}

func TestReason(t *testing.T) {
	for _, c := range [][3]string{
		{"no space left", "exit-code", ": no space left"}, {"", "exit-code", ""}, {StatusCPU, "exit-code", ""},
		{StatusCPU, "timeout", ": did not finish in time"}, {"", "oom-kill", ": out of memory"},
	} {
		if got := reason(c[0], c[1]); got != c[2] {
			t.Errorf("reason(%q, %q) = %q", c[0], c[1], got)
		}
	}
}
