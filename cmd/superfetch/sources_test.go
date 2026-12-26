package main

import (
	"encoding/binary"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

// TestSourcesHang — один зависший коллектор не держит остальные, второй раз
// не запускается, а его опоздавший ответ приходит со следующим сбором.
func TestSourcesHang(t *testing.T) {
	release := make(chan bool)
	var hung, n atomic.Int32
	s := newSources([]collector{
		{key: "hung", every: 1, fn: func() []string { hung.Add(1); <-release; return []string{"late"} }},
		{key: "ok", every: 1, fn: func() []string { n.Add(1); return []string{"x"} }},
		{key: "static", fn: func() []string { return []string{"once"} }},
		{key: "slow", every: 3, fn: func() []string { return []string{"y"} }},
	})
	const wait = 50 * time.Millisecond
	var got []map[int][]entry
	for range 4 {
		start := time.Now()
		got = append(got, s.collect(wait))
		if d := time.Since(start); d > 20*wait {
			t.Errorf("сбор ждал %v", d)
		}
	}
	if n.Load() != 4 {
		t.Errorf("живой коллектор обновился %d раз из 4", n.Load())
	}
	for i, g := range got {
		if _, ok := g[0]; ok {
			t.Errorf("сбор %d: зависший ответил", i)
		}
		if _, ok := g[2]; ok != (i == 0) {
			t.Errorf("сбор %d: неизменное значение: %v", i, ok)
		}
		if _, ok := g[3]; ok != (i%3 == 0) {
			t.Errorf("сбор %d: значение раз в три сбора: %v", i, ok)
		}
	}
	if hung.Load() != 1 {
		t.Errorf("зависший запущен %d раз", hung.Load())
	}
	close(release)
	for deadline := time.Now().Add(5 * time.Second); ; {
		if g := s.collect(wait); len(g[0]) == 1 && g[0][0].val == "late" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("опоздавший ответ потерян")
		}
	}
}

// TestSourcesLate — кто опоздал к первому сбору, приходит со вторым, а не
// через секунду.
func TestSourcesLate(t *testing.T) {
	s := newSources([]collector{{key: "late", fn: func() []string { time.Sleep(60 * time.Millisecond); return []string{"x"} }}})
	if g := s.collect(time.Millisecond); len(g) != 0 {
		t.Skip("успел сразу")
	}
	if g := s.collect(5 * time.Second); len(g[0]) != 1 {
		t.Error("второй сбор не дождался опоздавшего")
	}
}

// TestRunLimit — чужая команда не ждётся дольше предела, даже если вывод
// держит её потомок.
func TestRunLimit(t *testing.T) {
	start := time.Now()
	if _, err := run(100*time.Millisecond, "sh", "-c", "sleep 3 & sleep 3"); err == nil {
		t.Error("зависшая команда — без ошибки")
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("ждали %v", d)
	}
}

// TestOneTick — ответ помощника и железо миниатюры не запускают второй
// круг обновлений: следующий тик ставит только dataMsg.
func TestOneTick(t *testing.T) {
	m := newModel(MiniConfig{}, false)
	for _, msg := range []tea.Msg{dimmMsg{inv: parseInventory(helperOut)}, dimmMsg{err: errNoHelper}, miniMsg{}} {
		if _, cmd := m.update(msg); cmd != nil {
			t.Errorf("%T запускает команду", msg)
		}
	}
	if _, cmd := m.update(dataMsg{}); cmd == nil {
		t.Error("после данных нет следующего тика")
	}
}

// fakeSway — сокет, который отвечает на каждое сообщение reply; silent —
// молчит.
func fakeSway(t *testing.T, reply string, silent bool) string {
	t.Helper()
	sock := filepath.Join(t.TempDir(), "sway.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				head := make([]byte, 14)
				io.ReadFull(c, head)
				if silent {
					io.Copy(io.Discard, c)
					return
				}
				out := append([]byte("i3-ipc"), make([]byte, 8)...)
				binary.NativeEndian.PutUint32(out[6:], uint32(len(reply)))
				copy(out[10:], head[10:])
				c.Write(append(out, reply...))
			}()
		}
	}()
	return sock
}

// TestSway — раскладка и мониторы из сокета sway; молчащий sway не держит.
func TestSway(t *testing.T) {
	t.Setenv("SWAYSOCK", fakeSway(t, `[{"type":"pointer"},{"type":"keyboard","xkb_active_layout_name":"Russian"}]`, false))
	if got := strings.Join(keyboardLayout(), "|"); got != "Russian" {
		t.Errorf("раскладка %q", got)
	}
	t.Setenv("SWAYSOCK", fakeSway(t, `[{"name":"DP-1","current_mode":{"width":2560,"height":1440,"refresh":143856}},{"name":"HDMI-A-1"}]`, false))
	if got := strings.Join(display(), "|"); got != "DP-1 · 2560x1440 · 144 Hz" {
		t.Errorf("мониторы %q", got)
	}
	t.Setenv("SWAYSOCK", fakeSway(t, "", true))
	start := time.Now()
	if got := keyboardLayout(); got != nil || time.Since(start) > 2*cmdLimit {
		t.Errorf("молчащий sway: %q за %v", got, time.Since(start))
	}
	t.Setenv("SWAYSOCK", "")
	if got := keyboardLayout(); got != nil {
		t.Errorf("без sway: %q", got)
	}
}

// TestGPUWatts — спящую NVIDIA не будим, потребление помнится в кэше.
func TestGPUWatts(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", filepath.Join(dir, "cache"))
	calls := filepath.Join(dir, "calls")
	write(t, filepath.Join(dir, "bin", "nvidia-smi"), "#!/bin/sh\necho x >> "+calls+"\necho '00000000:01:00.0, 220.00'\n")
	os.Chmod(filepath.Join(dir, "bin", "nvidia-smi"), 0o755)
	t.Setenv("PATH", filepath.Join(dir, "bin")+":"+os.Getenv("PATH"))
	called := func() int { return strings.Count(readFile(calls), "x") }

	nv := gpuCard{path: filepath.Join(dir, "nv"), id: "10de:2702", pci: "0000:01:00.0"}
	amd := gpuCard{path: filepath.Join(dir, "amd"), id: "1002:744c", pci: "0000:03:00.0"}
	status := func(c gpuCard, s string) { write(t, filepath.Join(c.path, "power", "runtime_status"), s+"\n") }
	write(t, filepath.Join(amd.path, "hwmon", "hwmon3", "power1_cap"), "150000000\n")

	status(nv, "suspended")
	status(amd, "active")
	if w := gpuWatts([]gpuCard{nv, amd}); called() != 0 || len(w) != 1 || w["03:00.0"] != 150 {
		t.Errorf("спящая NVIDIA: %v, вызовов nvidia-smi %d", w, called())
	}
	status(nv, "active")
	status(amd, "suspended")
	for range 2 {
		if w := gpuWatts([]gpuCard{nv, amd}); called() != 1 || w["01:00.0"] != 220 || w["03:00.0"] != 150 {
			t.Errorf("проснулась: %v, вызовов nvidia-smi %d", w, called())
		}
	}
	status(nv, "suspended")
	if w := gpuWatts([]gpuCard{nv}); called() != 1 || w["01:00.0"] != 220 {
		t.Errorf("снова спит: %v, вызовов nvidia-smi %d", w, called())
	}
}
