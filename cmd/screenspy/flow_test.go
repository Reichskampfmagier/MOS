package main

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"mos/internal/notify"
	"mos/internal/screenspy"
)

// notes — перехватить уведомления: «заголовок|текст», ошибки — с «!».
func notes(t *testing.T) *[]string {
	t.Helper()
	var got []string
	run := notify.Run
	t.Cleanup(func() { notify.Run = run })
	notify.Run = func(name string, args ...string) error {
		mark := ""
		if slices.Contains(args, "critical") {
			mark = "!"
		}
		got = append(got, mark+strings.Join(args[slices.Index(args, "--")+1:], "|"))
		return nil
	}
	return &got
}

// tools — подделки программ в PATH; дом и настройки — временные.
func tools(t *testing.T, scripts map[string]string) (bin string) {
	t.Helper()
	bin = t.TempDir()
	for name, body := range scripts {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+":/usr/bin")
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path=/nonexistent")
	t.Setenv("NOTIFY_SOCKET", "")
	return bin
}

// units — подделка systemd: состояние записей меняет act по команде systemctl.
func units(t *testing.T, act func(verb string, st map[string]screenspy.Unit) error) *[]string {
	t.Helper()
	st := map[string]screenspy.Unit{}
	_ = act("", st)
	var calls []string
	oldState, oldCtl := readState, systemctl
	t.Cleanup(func() { readState, systemctl = oldState, oldCtl })
	readState = func() (screenspy.State, error) { return screenspy.State{Record: st}, nil }
	systemctl = func(args ...string) error {
		calls = append(calls, args[0])
		return act(args[0], st)
	}
	return &calls
}

// О сбое второго монитора говорит служба, а не команда.
func TestStartReportsTruth(t *testing.T) {
	tools(t, nil)
	got := notes(t)
	units(t, func(verb string, st map[string]screenspy.Unit) error {
		if verb != "start" {
			return nil
		}
		st["DP-1"] = screenspy.Unit{Active: "active"}
		st["DP-2"] = screenspy.Unit{Active: "failed", Status: "no space left"}
		return errors.New("Job failed")
	})
	err := recordStartAll([]string{"DP-1", "DP-2"})
	var shown shownError
	if !errors.As(err, &shown) || err.Error() != "recording failed on DP-2: no space left" {
		t.Errorf("err = %v", err)
	}
	if len(*got) != 0 {
		t.Errorf("notes = %q", *got)
	}
}

// Запись дописывается — второе нажатие новую не начинает.
func TestToggleWhileSaving(t *testing.T) {
	calls := units(t, func(_ string, st map[string]screenspy.Unit) error {
		st["DP-1"] = screenspy.Unit{Active: "deactivating"}
		return nil
	})
	if err := recordToggle(false); err != nil || len(*calls) != 0 {
		t.Errorf("err %v calls %v", err, *calls)
	}
}

// Знак выключен — «recording…» до начала съёмки, и пока оно видно, второе
// нажатие ничего не начинает. Знак есть — сообщения нет.
func TestAnnounce(t *testing.T) {
	tools(t, nil)
	calls := units(t, func(string, map[string]screenspy.Unit) error { return nil })
	flash := notify.Flash
	t.Cleanup(func() { notify.Flash = flash })
	flashes := 0
	notify.Flash = func(app, title string, _ time.Duration) {
		flashes++
		if app+title != "screenspyrecording…" || len(*calls) != 0 {
			t.Errorf("%s %s after %v", app, title, *calls)
		}
		if err := recordStartAll([]string{"DP-1"}); err != nil || len(*calls) != 0 || flashes != 1 {
			t.Errorf("second press: %v %v", err, *calls)
		}
	}
	if _, err := screenspy.Update(func(s *screenspy.Settings) error { s.Record.NoSign = true; return nil }); err != nil {
		t.Fatal(err)
	}
	if err := recordStartAll([]string{"DP-1"}); err != nil || flashes != 1 || !slices.Equal(*calls, []string{"reset-failed", "start"}) {
		t.Fatalf("%v, %d, %v", err, flashes, *calls)
	}
	_, _ = screenspy.Update(func(s *screenspy.Settings) error { s.Record.NoSign = false; return nil })
	if err := recordStartAll([]string{"DP-1"}); err != nil || flashes != 1 {
		t.Fatalf("%v, %d", err, flashes)
	}
}

// «recording saved» — один раз, после последнего монитора и о всех файлах.
func TestRecorded(t *testing.T) {
	tools(t, nil)
	got := notes(t)
	hushEnds = 0
	var st map[string]screenspy.Unit
	units(t, func(_ string, s map[string]screenspy.Unit) error { st = s; return nil })
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(keepRecorded("DP-1", "/v/1.mp4"))
	st["DP-2"] = screenspy.Unit{Active: "deactivating"}
	must(recorded())
	if len(*got) != 0 {
		t.Fatalf("too early: %q", *got)
	}
	delete(st, "DP-2")
	must(keepRecorded("DP-2", "/v/2.mp4"))
	must(recorded())
	must(recorded())
	if !slices.Equal(*got, []string{"recording saved|/v/1.mp4 · /v/2.mp4"}) {
		t.Fatalf("%q", *got)
	}
}

func TestReplaysToSave(t *testing.T) {
	outs := []screenspy.Output{{Name: "DP-1"}, {Name: "DP-2"}}
	on := func(active, status string) screenspy.Unit {
		return screenspy.Unit{Enabled: true, Active: active, Status: status}
	}
	st := screenspy.State{Replay: map[string]screenspy.Unit{
		"DP-1": on("active", ""), "DP-2": on("failed", ""), "DP-3": on("active", screenspy.StatusWaiting),
	}}
	run, down := replaysToSave(st, outs, true)
	if !slices.Equal(run, []string{"DP-1"}) || !slices.Equal(down, []string{"DP-2"}) {
		t.Errorf("run %v down %v", run, down)
	}
	delete(st.Replay, "DP-1")
	delete(st.Replay, "DP-2")
	if run, down = replaysToSave(st, outs, true); len(run) != 0 || !slices.Equal(down, []string{"DP-3"}) {
		t.Errorf("only a missing monitor: run %v down %v", run, down)
	}
}

// Esc в slurp — отмена; остальное — ошибка, и её видно.
func TestShotErrors(t *testing.T) {
	bin := tools(t, map[string]string{"slurp": "echo 'selection cancelled' >&2; exit 1", "grim": "echo 'no space' >&2; exit 1"})
	if err := shot("area"); err != nil {
		t.Errorf("cancel is an error: %v", err)
	}
	os.WriteFile(filepath.Join(bin, "slurp"), []byte("#!/bin/sh\necho 'no display' >&2; exit 1\n"), 0o755)
	if err := shot("area"); err == nil || err.Error() != "slurp: no display" {
		t.Errorf("slurp failure = %v", err)
	}
	got := notes(t)
	err := shot("full")
	if err == nil || err.Error() != "grim: no space" {
		t.Fatalf("grim failure = %v", err)
	}
	report("shot", err)
	report("shot", errReplayOff)
	report("keys", err)
	if !slices.Equal(*got, []string{"!screenspy|grim: no space"}) {
		t.Errorf("notes = %q", *got)
	}
}

// Запись: файл есть — «saved», рекордер упал — причина из его слов и где то,
// что успело записаться.
func TestRunRecord(t *testing.T) {
	last := `for f; do :; done; `
	tools(t, map[string]string{screenspy.Recorder: last + `echo data > "$f"`})
	got := notes(t)
	if err := runRecord("DP-1"); err != nil {
		t.Fatal(err)
	}
	if len(*got) != 0 { // служба ещё идёт, а с ней и тишина
		t.Errorf("too early: %q", *got)
	}
	units(t, func(string, map[string]screenspy.Unit) error { return nil })
	hushEnds = 0
	if err := recorded(); err != nil || len(*got) != 1 || !strings.HasPrefix((*got)[0], "recording saved|~/") {
		t.Errorf("%v, notes = %q", err, *got)
	}
	// Запасной запуск на процессоре передаёт «-encoder cpu» последним.
	tools(t, map[string]string{screenspy.Recorder: `echo "update fps: 60" >&2; echo "gsr error: no encoder" >&2; exit 1`})
	if err := runRecord("DP-1"); err == nil || err.Error() != "gsr error: no encoder" {
		t.Errorf("err = %v", err)
	}
	tools(t, map[string]string{screenspy.Recorder: "exit 0"})
	if err := runRecord("DP-1"); err == nil {
		t.Error("no file, but no error")
	}
}

// Место кончается — запись останавливается сама и дописывает файл.
func TestLowSpaceStops(t *testing.T) {
	bin := tools(t, map[string]string{"rec": `trap 'echo done > "$1"; exit 0' INT; while :; do sleep 0.02; done`})
	defer func(d time.Duration, n uint64) { watchEvery, minFree = d, n }(watchEvery, minFree)
	watchEvery, minFree = 100*time.Millisecond, 1<<62
	file := filepath.Join(bin, "file")
	err := runRecorder(filepath.Join(bin, "rec"), []string{file}, func() error { return lowSpace(bin) })
	if err == nil || !strings.Contains(err.Error(), "free on disk") {
		t.Errorf("err = %v", err)
	}
	if b, _ := os.ReadFile(file); string(b) != "done\n" {
		t.Errorf("file = %q", b)
	}
}

// «Сохранить» сразу после запуска ждёт, пока рекордер готов: иначе сигнал его
// убил бы и повтор ушёл бы на процессор.
func TestEarlySaveWaits(t *testing.T) {
	bin := tools(t, map[string]string{"rec": `[ -e "$1" ] && exit 3; sleep 0.4; trap 'echo saved > "$1"; exit 0' USR1; while :; do sleep 0.02; done`})
	file := filepath.Join(bin, "file")
	done := make(chan error, 1)
	go func() { done <- runRecorder(filepath.Join(bin, "rec"), []string{file}, nil) }()
	time.Sleep(200 * time.Millisecond)
	syscall.Kill(os.Getpid(), syscall.SIGUSR1)
	select {
	case err := <-done:
		if b, _ := os.ReadFile(file); err != nil || string(b) != "saved\n" {
			t.Errorf("err %v, file %q", err, b)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("no save")
	}
}

// Старый файл клавиш с голым Enter переписывается, а в sway Enter
// освобождается; второй раз делать нечего.
func TestKeysSync(t *testing.T) {
	bin := tools(t, nil)
	log := filepath.Join(bin, "log")
	os.WriteFile(filepath.Join(bin, "swaymsg"), []byte("#!/bin/sh\necho \"$1\" >> "+log+"\n"), 0o755)
	path, _ := keysPath()
	os.MkdirAll(filepath.Dir(path), 0o755)
	os.WriteFile(path, []byte("unbindsym --to-code Print\nbindsym --to-code --no-warn Return exec /usr/bin/screenspy shot area\n"), 0o644)
	conf, _ := screenspy.ConfPath()
	os.WriteFile(conf, []byte(`{"keys":{"area":"Return"}}`), 0o644)
	if err := keysSync(); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(path)
	cmds, _ := os.ReadFile(log)
	if strings.Contains(string(b), "Return") || !strings.HasPrefix(string(cmds), "unbindsym --to-code Return\n") ||
		!strings.Contains(string(cmds), " Print exec /usr/bin/screenspy shot area") {
		t.Errorf("file:\n%s\nsway:\n%s", b, cmds)
	}
	os.Remove(log)
	if err := keysSync(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(log); err == nil {
		t.Error("nothing changed, but sway was touched")
	}
}

// Отключённый монитор повтора ждут по событиям sway.
func TestWaitOutput(t *testing.T) {
	bin := tools(t, nil)
	flag := filepath.Join(bin, "on")
	os.WriteFile(filepath.Join(bin, "swaymsg"), []byte(`#!/bin/sh
case "$*" in
*subscribe*) sleep 0.4; touch `+flag+`; echo '{ "change": "unspecified" }'; exec sleep 5 ;;
*) [ -e `+flag+` ] && echo '[{"name":"DP-1","active":true}]' || echo '[]' ;;
esac
`), 0o755)
	waited := 0
	start := time.Now()
	if err := screenspy.WaitOutput("DP-1", func() { waited++ }); err != nil || waited != 1 || time.Since(start) > 3*time.Second {
		t.Errorf("err %v waited %d in %v", err, waited, time.Since(start))
	}
	if err := screenspy.WaitOutput("DP-1", func() { waited++ }); err != nil || waited != 1 {
		t.Errorf("connected: err %v waited %d", err, waited)
	}
}
