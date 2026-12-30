package wl

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// session — свой sway без экрана; нет sway — проверки нет.
func session(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("sway"); err != nil {
		t.Skip("no sway")
	}
	if _, err := exec.LookPath("wl-copy"); err != nil {
		t.Skip("no wl-clipboard")
	}
	dir := t.TempDir()
	os.Chmod(dir, 0o700)
	conf := filepath.Join(dir, "conf")
	if err := os.WriteFile(conf, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for k, v := range map[string]string{"XDG_RUNTIME_DIR": dir, "WAYLAND_DISPLAY": "", "DISPLAY": "", "SWAYSOCK": "",
		"WLR_BACKENDS": "headless", "WLR_RENDERER": "pixman", "WLR_LIBINPUT_NO_DEVICES": "1"} {
		t.Setenv(k, v)
	}
	os.Unsetenv("WAYLAND_DISPLAY")
	os.Unsetenv("DISPLAY")
	c := exec.Command("sway", "-c", conf)
	if err := c.Start(); err != nil {
		t.Skip(err)
	}
	t.Cleanup(func() { c.Process.Kill(); c.Wait() })
	for range 100 {
		if s, _ := filepath.Glob(filepath.Join(dir, "wayland-?")); len(s) > 0 {
			os.Setenv("WAYLAND_DISPLAY", filepath.Base(s[0])) // прежнее вернёт t.Setenv
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Skip("sway did not start")
}

func paste(t *testing.T) string {
	t.Helper()
	out, _ := exec.Command("timeout", "5", "wl-paste", "--no-newline", "--type", "text/plain").Output()
	return string(out)
}

func TestClip(t *testing.T) {
	session(t)
	// Буфер отдаёт отдельный процесс: он кончится сам, когда буфер займут.
	if err := exec.Command("sh", "-c", "printf прежнее | wl-copy --type text/plain >/dev/null 2>&1").Run(); err != nil {
		t.Fatal(err)
	}
	p, err := OpenClip()
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if !slices.Contains(p.Types(), "text/plain") {
		t.Fatal("типы", p.Types())
	}
	if got := p.Read([]string{"text/plain"}, 2*time.Second); len(got) != 1 || string(got[0].Data) != "прежнее" {
		t.Fatalf("прочитано %q", got)
	}

	sent, lost := make(chan Request, 9), make(chan bool, 9)
	src := func(s string) Source {
		return Source{Types: []string{"text/plain"}, Data: func(Request) []byte { return []byte(s) },
			Sent: func(r Request, err error) {
				if err == nil {
					sent <- r
				}
			}, Lost: func() { lost <- true }}
	}
	for _, s := range []string{"раз", "два"} {
		if err := p.Own(src(s)); err != nil {
			t.Fatal(err)
		}
		if got := paste(t); got != s {
			t.Fatalf("вставлено %q, нужно %q", got, s)
		}
		r := <-sent
		if len(r.Readers) == 0 { // читает cat, которого запустил wl-paste
			t.Error("не видно, кто прочитал")
		}
	}
	if len(lost) > 0 {
		t.Error("свою замену принял за чужую")
	}
	if err := exec.Command("sh", "-c", "printf новое | wl-copy --type text/plain >/dev/null 2>&1").Run(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-lost:
	case <-time.After(3 * time.Second):
		t.Error("не узнал, что буфер заняли")
	}
	if got := paste(t); got != "новое" {
		t.Errorf("вставлено %q", got)
	}
	if err := p.Own(src("три")); err != nil {
		t.Fatal(err)
	}
	p.Own(Source{})
	if got := strings.TrimSpace(paste(t)); got != "" {
		t.Errorf("буфер не пуст: %q", got)
	}

	// Обработчики прежних источников не копятся.
	count := func() int { p.c.mu.Lock(); defer p.c.mu.Unlock(); return len(p.c.handlers) }
	was := count()
	for range 50 {
		p.Own(src("ещё"))
	}
	if got := paste(t); got != "ещё" || count() > was+3 {
		t.Errorf("вставлено %q, обработчиков было %d, стало %d", got, was, count())
	}

	// Один тип отдают медленно — остальные всё равно на месте.
	q, err := OpenClip()
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()
	p.Own(Source{Types: []string{"slow", "text/plain"}, Data: func(r Request) []byte {
		if r.Type == "slow" {
			time.Sleep(600 * time.Millisecond)
		}
		return []byte(r.Type)
	}})
	for range 40 {
		if slices.Contains(q.Types(), "slow") {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if got := q.Read([]string{"slow", "text/plain"}, 300*time.Millisecond); len(got) != 1 || got[0].Type != "text/plain" {
		t.Errorf("прочитано %q", got)
	}
}
