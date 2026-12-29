package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"mos/internal/theme"
)

// with — новый снимок, как после события.
func (m model) with(s snapshot) model {
	mm, _ := m.Update(snapMsg{s: s, gen: m.actGen})
	return mm.(model)
}

// settled — время, когда клавиши после пропажи не слушают, прошло.
func (m model) settled() model {
	m.guardUntil = time.Time{}
	return m
}

func hold(m model, k string) model {
	msg := press(k)
	msg.IsRepeat = true
	mm, _ := m.Update(msg)
	return mm.(model)
}

func plain(m model) string { return ansi.Strip(m.View().Content) }

// without — снимок без выхода name; по умолчанию — def.
func without(s snapshot, name, def string) snapshot {
	s.sinks = slices.DeleteFunc(slices.Clone(s.sinks), func(d device) bool { return d.name == name })
	s.defSink = def
	return s
}

// ── процессы ──────────────────────────────────────────────────────────

// fakeTools — подменные pactl, pw-metadata и parec первыми в PATH: настоящий
// звук тест не трогает. pactl subscribe и parec пишут свой PID и ждут.
func fakeTools(t *testing.T, pactl string) (dir string) {
	t.Helper()
	dir = t.TempDir()
	for name, body := range map[string]string{
		"pactl": pactl, "pw-metadata": "exit 0", "wpctl": "echo 'Value: true'",
		"parec": `echo $$ >> "$DIR/pids"; exec sleep 60`,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("DIR", dir)
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	return dir
}

const fakePactl = `case "$*" in
subscribe) echo $$ >> "$DIR/pids"; exec sleep 60 ;;
*info) echo '{"default_sink_name":"a"}' ;;
*list*) echo "$4" >> "$DIR/asked"; echo '[]' ;;
*) sleep 0.05; echo "$*" >> "$DIR/done" ;;
esac`

func lines(path string) []string {
	b, _ := os.ReadFile(path)
	return strings.Fields(string(b))
}

func alive(pid string) bool {
	b, err := os.ReadFile("/proc/" + pid + "/stat")
	return err == nil && !strings.Contains(string(b), ") Z ")
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); !ok(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("timeout: " + what)
		}
	}
}

// Находка 1: после выхода не остаётся ни pactl subscribe, ни parec, а
// последняя команда успевает выполниться.
func TestCloseStopsChildren(t *testing.T) {
	dir := fakeTools(t, fakePactl)
	p := newPulse()
	p.startMeter("mic", 1)
	waitFor(t, "children", func() bool { return len(lines(dir+"/pids")) == 2 })
	p.send(pactl("set-sink-volume", "a", "1"))
	p.send(pactl("set-sink-volume", "a", "2"))
	p.close()
	for _, pid := range lines(dir + "/pids") {
		if alive(pid) {
			t.Errorf("process %s outlived volume", pid)
		}
	}
	if got := lines(dir + "/done"); len(got) != 6 || got[5] != "2" {
		t.Errorf("commands before quit: %q", got)
	}
}

// Находка 1: утилиту убили (kill -9) — её процессы умирают с ней.
func TestKilledTakesChildren(t *testing.T) {
	if os.Getenv("VOLUME_VICTIM") != "" {
		newPulse().startMeter("mic", 1)
		select {}
	}
	dir := fakeTools(t, fakePactl)
	cmd := exec.Command(os.Args[0], "-test.run=^TestKilledTakesChildren$")
	cmd.Env = append(os.Environ(), "VOLUME_VICTIM=1")
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "children", func() bool { return len(lines(dir+"/pids")) == 2 })
	time.Sleep(50 * time.Millisecond)
	cmd.Process.Kill()
	cmd.Wait()
	waitFor(t, "children to die", func() bool {
		return !slices.ContainsFunc(lines(dir+"/pids"), alive)
	})
}

// Подписка оборвалась — новая после паузы, а не сразу по кругу.
func TestSubscribePauses(t *testing.T) {
	dir := fakeTools(t, strings.Replace(fakePactl, "exec sleep 60 ;;\n*info", "exit 1 ;;\n*info", 1))
	p := newPulse()
	time.Sleep(1500 * time.Millisecond)
	p.close()
	if n := len(lines(dir + "/pids")); n < 1 || n > 2 {
		t.Errorf("%d subscriptions in 1.5 s", n)
	}
}

// Перечитывается только то, о чём пришло событие; своя команда — тоже
// повод, даже если событие ещё не пришло.
func TestLoadAsksOnlyStale(t *testing.T) {
	dir := fakeTools(t, fakePactl)
	p := barePulse() // без подписки: события здесь — от теста
	p.wg.Go(p.work)
	defer p.close()
	asked := func() []string {
		os.Remove(dir + "/asked")
		if _, err := p.load(); err != nil {
			t.Fatal(err)
		}
		return lines(dir + "/asked")
	}
	if got := asked(); len(got) != 5 {
		t.Errorf("first load: %q", got)
	}
	if got := asked(); len(got) != 0 {
		t.Errorf("nothing changed: %q", got)
	}
	p.touch(eventOf("Event 'change' on sink-input #52"))
	if got := asked(); !slices.Equal(got, []string{"sink-inputs"}) {
		t.Errorf("after a stream event: %q", got)
	}
	p.send(pactl("set-sink-volume", "a", "1"))
	if got := asked(); !slices.Equal(got, []string{"sinks"}) || len(lines(dir+"/done")) == 0 {
		t.Errorf("after own command: %q, done %q", got, lines(dir+"/done"))
	}
	p.touch(eventOf("Event 'change' on card #1"))
	if got := asked(); len(got) != 5 {
		t.Errorf("after a card event: %q", got)
	}
}

// Находка 14: сервер завис — ошибка словами, а нажатое за это время не
// срабатывает, когда он оживёт.
func TestHungServer(t *testing.T) {
	dir := fakeTools(t, strings.Replace(fakePactl, "*) sleep 0.05;", "*999) exec sleep 60 ;;\n*)", 1))
	p := newPulse()
	defer p.close()
	p.send(pactl("set-sink-volume", "a", "999"))
	p.send(pactl("set-sink-volume", "a", "1"))
	began := time.Now()
	if err := p.failed(); err == nil || err.Error() != "sound server is not responding" {
		t.Errorf("error: %v", err)
	}
	if d := time.Since(began); d > CmdWait+2*time.Second {
		t.Errorf("waited %v", d)
	}
	p.load()
	if got := lines(dir + "/done"); len(got) != 0 {
		t.Errorf("late command ran: %q", got)
	}
}

// Находка 2: поток индикатора помечен, WirePlumber не считает его записью.
func TestMeterIsMonitor(t *testing.T) {
	if !slices.Contains(meterArgs("mic"), "--property=stream.monitor=true") {
		t.Error("no stream.monitor")
	}
}

// Находка 12: источник, на котором индикатор оборвался, пробуется снова.
func TestMeterRetries(t *testing.T) {
	s := testSnap()
	for i := range s.sources {
		s.sources[i].mute = false
	}
	m := loadedModel(&fake{snap: s}, true, WindowCols, WindowRows)
	var started []string
	m.startMeter = func(src string, gen int) *meter {
		started = append(started, src)
		return &meter{src: src, gen: gen, cancel: func() {}, ch: make(chan peaks)}
	}
	m = keys(m, "2")
	mm, _ := m.Update(meterDoneMsg{m.mgen})
	m = mm.(model)
	if len(started) != 1 || m.mtr != nil {
		t.Fatalf("started %q", started)
	}
	mm, _ = m.Update(meterRetryMsg{"yeti"})
	if len(started) != 2 || mm.(model).mtr == nil {
		t.Errorf("not retried: %q", started)
	}
}

// ── размеры ───────────────────────────────────────────────────────────

// Находка 3: любой размер терминала, во всех видах.
func TestAnySize(t *testing.T) {
	s := testSnap()
	s.defSrc = "front-mic"
	f := &fake{snap: s}
	for _, window := range []bool{true, false} {
		for _, ks := range [][]string{{}, {"2"}, {"3"}, {"3", "tab"}, {"3", "r"}, {"4"}, {"4", "enter"}, {"4", "tab"}, {"f"},
			{"3", "f"}, {"3", "enter"}, {"b"}, {"h"}, {"enter"}} {
			for _, w := range []int{1, 2, 3, 4, 5, 8, 13, 24, 40, 66, 67, 68, 90, 124, 130} {
				for _, h := range []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 13, 16, 20, 24, 30} {
					m := keys(loadedModel(f, window, w, h), ks...)
					m.mtr = &meter{ch: make(chan peaks)}
					m.actErr = "some error"
					frame := m.View().Content
					ls := strings.Split(frame, "\n")
					if window && w >= 4 && h >= 3 && len(ls) != h {
						t.Fatalf("%v %d×%d: %d rows", ks, w, h, len(ls))
					}
					for _, l := range ls {
						if x := ansi.StringWidth(l); window && x > w || !window && w >= 24 && x > w {
							t.Fatalf("window %v %v %d×%d: line %d wide: %q", window, ks, w, h, x, ansi.Strip(l))
						}
					}
					if !window && len(ks) == 0 && h >= 6 && len(ls) > h {
						t.Fatalf("inline %d×%d: %d rows", w, h, len(ls))
					}
				}
			}
		}
	}
}

// В низком окне открытое меню видно: иначе Enter выбирал бы вслепую.
func TestLowWindowShowsMenu(t *testing.T) {
	f := &fake{snap: testSnap()}
	for h := 7; h <= 30; h++ {
		m := keys(loadedModel(f, true, WindowCols, h), "3", "enter")
		if !strings.Contains(plain(m), "USB DAC") && !strings.Contains(plain(m), "Realtek") {
			t.Errorf("height %d: menu is not visible:\n%s", h, plain(m))
		}
	}
	for h := 8; h <= 30; h++ {
		m := keys(loadedModel(f, false, 90, h), "enter")
		if got := theme.FrameLines(m.View().Content); got > h || !strings.Contains(plain(m), "output device") {
			t.Errorf("inline height %d: %d rows:\n%s", h, got, plain(m))
		}
	}
}

// Меню — выбор: под курсором › и тихий фон, а не инверсия.
func TestMenuCursor(t *testing.T) {
	m := keys(loadedModel(&fake{snap: testSnap()}, false, 90, 30), "enter", "down")
	if keys(loadedModel(&fake{snap: testSnap()}, false, 90, 30), "f").menu == nil {
		t.Error("f does not open the list")
	}
	if out := plain(m); strings.Count(out, "│›") != 1 || !strings.Contains(out, "│› 2 ○ USB DAC") {
		t.Errorf("menu:\n%s", out)
	}
}

// Кадр из кеша — такой же, как нарисованный заново, и меняется с уровнем.
func TestMeterFrame(t *testing.T) {
	f := &fake{snap: testSnap()}
	for _, tab := range []string{"1", "2"} {
		m := keys(loadedModel(f, true, WindowCols, WindowRows), tab)
		m.mtr, m.mgen = &meter{gen: 1, ch: make(chan peaks)}, 1
		m.cache = &frameCache{}
		quiet := m.View().Content
		for _, p := range []peaks{{0.5, 0.1}, {0.9, 0.9}, {0.001, 0}} {
			mm, _ := m.Update(meterMsg{1, p})
			m = mm.(model)
			got := m.View().Content
			fresh := m
			fresh.cache = &frameCache{}
			if got != fresh.View().Content {
				t.Fatalf("tab %s: cached frame differs", tab)
			}
			if got == quiet {
				t.Fatalf("tab %s: level is not shown", tab)
			}
		}
	}
}

func BenchmarkMeterFrame(b *testing.B) {
	m := loadedModel(&fake{snap: testSnap()}, true, WindowCols, WindowRows)
	m.mtr, m.mgen = &meter{gen: 1, ch: make(chan peaks)}, 1
	for i := range b.N {
		mm, _ := m.Update(meterMsg{1, peaks{float64(i%7+1) / 8, float64(i%5+1) / 6}})
		m = mm.(model)
		m.View()
	}
}

// ── вещь, а не строка ─────────────────────────────────────────────────

// Находка 4: в меню выбраны наушники, устройство выше пропало — Enter
// включает их же, цифры не сдвигаются.
func TestMenuKeepsThing(t *testing.T) {
	s := testSnap()
	s.sinks = append(s.sinks, device{out: true, index: 3, name: "tv", vol: stereo(50), channels: lr,
		props: map[string]string{"device.description": "TV"}})
	f := &fake{snap: s}
	m := keys(loadedModel(f, false, 100, 40), "enter")
	gone := s
	gone.sinks = []device{s.sinks[0], s.sinks[2]}
	if got := keys(m, "3"); f.last() != "pactl set-default-sink tv" {
		t.Errorf("3: %q %v", f.last(), got.menu)
	}
	f.sent = nil
	m = keys(loadedModel(f, false, 100, 40), "enter", "down", "down").with(gone)
	m = keys(m, "enter")
	if f.last() != "pactl set-default-sink tv" {
		t.Errorf("enter after a device above vanished: %q", f.last())
	}
	f.sent = nil
	m = keys(loadedModel(f, false, 100, 40), "enter").with(gone)
	m = keys(m, "2")
	if len(f.sent) != 0 {
		t.Errorf("2 belongs to the vanished device, sent %q", f.last())
	}
	keys(m, "3")
	if f.last() != "pactl set-default-sink tv" {
		t.Errorf("3 after a device above vanished: %q", f.last())
	}

	// Пропал сам выбранный — меню закрыто, Enter соседнего не включает.
	f.sent = nil
	m = keys(loadedModel(f, false, 100, 40), "enter", "down").with(gone)
	if m.menu != nil {
		t.Error("menu is open on a vanished device")
	}
	if m = keys(m, "enter"); len(f.sent) != 0 || m.menu != nil {
		t.Errorf("enter went to a neighbour: %q", f.last())
	}
}

// Находка 5: устройство под курсором пропало — курсор на том, что по
// умолчанию, баланс закрыт, нажатия для пропавшего соседу не достаются.
func TestVanishedDevice(t *testing.T) {
	s := testSnap()
	s.defSink = "dac"
	for _, window := range []bool{true, false} {
		f := &fake{snap: s}
		m := loadedModel(f, window, WindowCols, WindowRows)
		if window {
			m = keys(m, "b")
		} else {
			m = keys(m, "+")
		}
		f.sent = nil
		m = m.with(without(s, "dac", "speakers"))
		if m.balance || m.target() != "speakers" {
			t.Errorf("window %v: balance %v, target %q", window, m.balance, m.target())
		}
		m = keys(m, "right", "+", "m", "enter", "esc", "q")
		if len(f.sent) != 0 || m.quit {
			t.Errorf("window %v: keys for the vanished device: %q, quit %v", window, f.last(), m.quit)
		}
		// Клавишу держат с тех пор — и через полсекунды тоже нет.
		if m = hold(m.settled(), "+"); len(f.sent) != 0 {
			t.Errorf("window %v: held key moved to %q", window, f.last())
		}
		if m = keys(m.settled(), "+"); len(f.sent) != 1 {
			t.Errorf("window %v: a new press must work", window)
		}
	}
}

// Устройство пропало, а новое по умолчанию ещё не названо — курсор ни на
// ком, потом на нём.
func TestVanishedBeforeNewDefault(t *testing.T) {
	s := testSnap()
	s.defSink = "dac"
	f := &fake{snap: s}
	m := loadedModel(f, true, WindowCols, WindowRows).with(without(s, "dac", "dac"))
	if got := m.target(); got != "" {
		t.Errorf("target %q", got)
	}
	plain(m)
	if m = m.with(without(s, "dac", "speakers")); m.target() != "speakers" {
		t.Errorf("target %q", m.target())
	}
}

// Приложение под курсором закрылось — вопрос снят, Enter соседнему не достаётся.
func TestVanishedStream(t *testing.T) {
	s := testSnap()
	f := &fake{snap: s}
	m := keys(loadedModel(f, true, WindowCols, WindowRows), "3", "r")
	s.playback = s.playback[1:]
	m = keys(m.with(s), "enter", "+")
	if len(f.sent) != 0 || m.ask != "" || m.menu != nil {
		t.Errorf("sent %q, ask %q, menu %v", f.last(), m.ask, m.menu)
	}
	// Тот же номер у другого процесса — другая вещь.
	a := stream{index: 7, props: map[string]string{"application.process.id": "100"}}
	b := stream{index: 7, props: map[string]string{"application.process.id": "200"}}
	if a.key() == b.key() {
		t.Error("streams of different processes have one key")
	}
}

// ── громкость ─────────────────────────────────────────────────────────

// Находка 6: на 5.1 меняются только каналы стороны, в одной пропорции.
func TestBalanceSurround(t *testing.T) {
	chans := []string{"front-left", "front-right", "rear-left", "rear-right", "front-center", "lfe"}
	vol := []uint32{800, 800, 200, 200, 500, 900}
	if got := withBalance(vol, vol, chans, 0.1); !slices.Equal(got, []uint32{720, 800, 180, 200, 500, 900}) {
		t.Errorf("right 10 %%: %v", got)
	}
	// До упора и обратно — тыловые те же.
	hard := withBalance(vol, vol, chans, -1)
	if !slices.Equal(hard, []uint32{800, 0, 200, 0, 500, 900}) {
		t.Errorf("left 100 %%: %v", hard)
	}
	if got := withBalance(hard, vol, chans, 0); !slices.Equal(got, vol) {
		t.Errorf("back to center: %v", got)
	}
}

// Находка 7: до нуля и обратно — баланс тот же; и на нуле его правка звук
// не включает.
func TestZeroKeepsBalance(t *testing.T) {
	s := testSnap()
	s.sinks[0].vol = []uint32{Norm / 10, Norm / 20} // 10 %, правый вдвое тише
	f := &fake{snap: s}
	m := keys(loadedModel(f, true, WindowCols, WindowRows), "-", "-")
	if f.last() != "pactl set-sink-volume speakers 0 0" {
		t.Fatalf("to zero: %q", f.last())
	}
	d, _ := m.shownDevice()
	zero := s
	zero.sinks = []device{d, s.sinks[1]}
	m = m.with(zero) // и после перечитывания
	if !strings.Contains(plain(m), "L 50 %") {
		t.Error("balance at zero is not shown")
	}
	m = keys(m, "+")
	if d, _ := m.shownDevice(); d.vol[0] != 3277 || d.vol[1]/2 != 819 {
		t.Errorf("back from zero: %v", d.vol)
	}
	m = keys(m, "-")
	n := len(f.sent)
	m = keys(m, "b", "c", "enter")
	if len(f.sent) != n {
		t.Errorf("balance at zero sent %q", f.last())
	}
	if d, _ := keys(m, "+").shownDevice(); d.vol[0] != d.vol[1] {
		t.Errorf("balance set at zero is lost: %v", d.vol)
	}
}

// Удержание + останавливается на 100 %, выше — только новыми нажатиями.
func TestHoldStopsAt100(t *testing.T) {
	f := &fake{snap: testSnap()}
	m := keys(loadedModel(f, true, WindowCols, WindowRows), "+")
	vol := func() int { d, _ := m.shownDevice(); return percent(d.vol) }
	for range 40 {
		m = hold(m, "+")
	}
	if vol() != 100 {
		t.Errorf("held: %d %%", vol())
	}
	if m = keys(m, "+"); vol() != 105 {
		t.Errorf("new press: %d %%", vol())
	}
	if m = hold(m, "+"); vol() != 105 {
		t.Errorf("held above 100: %d %%", vol())
	}
	if m = hold(m, "-"); vol() != 100 {
		t.Errorf("held down: %d %%", vol())
	}
}

// Клавиши громкости: баланс тот же, выше 100 % не идут и сверху не сбрасывают.
func TestNudge(t *testing.T) {
	for _, c := range []struct {
		l, r, d int
		want    string
	}{
		{65536 * 80 / 100, 65536 * 40 / 100, 5, "55706 27853"},
		{64000, 32000, 5, "65536 32768"},
		{65536 * 13 / 10, 65536 * 13 / 10, 5, ""},
		{65536 * 80 / 100, 65536 * 40 / 100, -5, "49152 24576"},
	} {
		dir := fakeTools(t, fmt.Sprintf(`case "$*" in
*info) echo '{"default_sink_name":"a"}' ;;
*list*) echo '[{"index":1,"name":"a","channel_map":"front-left,front-right","volume":{"front-left":{"value":%d},"front-right":{"value":%d}}}]' ;;
*) echo "$*" >> "$DIR/done" ;;
esac`, c.l, c.r))
		if err := nudge(c.d); err != nil {
			t.Fatal(err)
		}
		got := strings.Join(lines(dir+"/done"), " ")
		if want := strings.TrimSpace("set-sink-volume a " + c.want); (c.want != "" || got != "") && got != want {
			t.Errorf("%d/%d %+d: %q, want %q", c.l, c.r, c.d, got, want)
		}
	}
}

// ── подписи ───────────────────────────────────────────────────────────

// Находка 8: ошибка — одна строка и видна в строчном виде после загрузки.
func TestErrors(t *testing.T) {
	if got := errorLine("Connection failure: Connection refused\npa_context_connect() failed\n"); got != "connection failure: Connection refused" {
		t.Errorf("errorLine = %q", got)
	}
	if got := errorLine("Failure: No such entity"); got != "no such entity" {
		t.Errorf("errorLine = %q", got)
	}
	for _, window := range []bool{true, false} {
		f := &fake{snap: testSnap()}
		m := loadedModel(f, window, WindowCols, WindowRows)
		mm, cmd := m.Update(snapMsg{err: fmt.Errorf("connection refused")})
		m = mm.(model)
		if !strings.Contains(plain(m), "connection refused") || cmd == nil {
			t.Errorf("window %v: no error or no retry", window)
		}
		if keys(m, "+"); len(f.sent) != 0 {
			t.Errorf("window %v: volume changed blindly: %q", window, f.last())
		}
		if strings.Contains(plain(m.with(f.snap)), "connection refused") {
			t.Errorf("window %v: error stays", window)
		}
	}
}

// Находка 9: чужие названия рамку не ломают.
func TestNamesAreSafe(t *testing.T) {
	const evil = `a\nb\u202ec`
	d, err := parseDevices([]byte(`[{"index":1,"name":"x","description":"`+evil+`","active_port":"p",
		"properties":{"device.description":"`+evil+`","device.name":"card\u202e"},
		"ports":[{"name":"p","description":"`+evil+`"}]}]`), true)
	if err != nil {
		t.Fatal(err)
	}
	if got := fullName(d[0]); got != "a?b?c · a?b?c" {
		t.Errorf("device: %q", got)
	}
	if d[0].card != "card\u202e" {
		t.Errorf("card id changed: %q", d[0].card)
	}
	s, err := parseStreams([]byte(`[{"index":1,"properties":{"media.name":"`+evil+`","application.name":"`+evil+`x"}}]`), true)
	if err != nil {
		t.Fatal(err)
	}
	if appName(s[0]) != "a?b?cx" || media(s[0]) != "a?b?c" {
		t.Errorf("stream: %q %q", appName(s[0]), media(s[0]))
	}
	c, err := parseCards([]byte(`[{"name":"x","properties":{"device.description":"` + evil + `"},"active_profile":"p",
		"profiles":{"p":{"description":"` + evil + `"}}}]`))
	if err != nil {
		t.Fatal(err)
	}
	if c[0].desc != "a?b?c" || c[0].activeProfile().desc != "a?b?c" {
		t.Errorf("card: %+v", c[0])
	}
}

// Находка 10: устройство, которое выбрала сама программа.
func TestSetByApp(t *testing.T) {
	s := testSnap()
	s.playback[1].props["target.object"] = "speakers"
	word := func() string { return s.routeWord(s.playback[1]) }
	if word() != "set by app" {
		t.Errorf("app target: %q", word())
	}
	s.pinned = parsePinned([]byte("update: id:71 key:'target.node' value:'-1' type:'Spa:Id'"))
	if word() != "follows default" {
		t.Errorf("−1 in metadata: %q", word())
	}
	s.pinned = parsePinned([]byte("update: id:71 key:'target.node' value:'-1' type:'Spa:Id'\n" +
		"update: id:71 key:'target.object' value:'50' type:'Spa:Id'"))
	if word() != "pinned" {
		t.Errorf("pinned: %q", word())
	}
}

// Находка 11: «follow default» снимает привязку, громкость та же.
func TestFollowDefault(t *testing.T) {
	s := testSnap()
	s.playback[0].vol, s.playback[0].dev = stereo(20), 2
	f := &fake{snap: s}
	m := keys(loadedModel(f, true, WindowCols, WindowRows), "3", "enter")
	if m.menu.sel != "dac" {
		t.Errorf("menu opens on %q", m.menu.sel)
	}
	if !regexp.MustCompile(`›.*USB DAC +current`).MatchString(plain(m)) {
		t.Errorf("chosen device is not named:\n%s", plain(m))
	}
	m = keys(m, "0")
	if len(f.sent) != 1 || f.last() != "pw-metadata -n default -- 70 target.object -1 Spa:Id" {
		t.Errorf("sent %q", f.sent)
	}
	if st, _ := m.shownStream(); percent(st.vol) != 20 || st.dev != 1 || m.snap.routeWord(st) != "follows default" {
		t.Errorf("after: %+v, %s", st, m.snap.routeWord(st))
	}
	// Уже следует — повторный выбор ничего не шлёт.
	if keys(m, "enter", "enter"); len(f.sent) != 1 {
		t.Errorf("sent again: %q", f.last())
	}
	if m = keys(m, "r"); !strings.Contains(plain(m), "reset to 100 %?") {
		t.Error("the question does not mention 100 %")
	}
}

// Находка 13: строка restore известна без F.
func TestRestoreAtStart(t *testing.T) {
	m := newModel(&fake{snap: testSnap(), rs: restoreSetting{props: true}})
	m.window = true
	batch, _ := m.Init()().(tea.BatchMsg)
	for _, cmd := range batch {
		got := make(chan tea.Msg, 1)
		go func() { got <- cmd() }()
		select {
		case msg := <-got:
			if r, ok := msg.(restoreMsg); ok && r.r.props {
				return
			}
		case <-time.After(100 * time.Millisecond): // ждёт ошибку команды
		}
	}
	t.Error("Init does not read the restore settings")
}

// Находка 16: монитор выхода в роли входа — не микрофон.
func TestMonitorIsNotMic(t *testing.T) {
	s := testSnap()
	s.sources, s.defSrc = s.sources[:1], "speakers.monitor"
	f := &fake{snap: s}
	m := keys(loadedModel(f, false, 100, 40), "down", "m", "-", "enter")
	if len(f.sent) != 0 || m.menu != nil || !strings.Contains(plain(m), "no microphone") {
		t.Errorf("inline: sent %q, menu %v\n%s", f.sent, m.menu, plain(m))
	}
	m = keys(loadedModel(f, true, WindowCols, WindowRows), "2", "m")
	if len(f.sent) != 0 || !strings.Contains(plain(m), "no microphone") {
		t.Errorf("window: sent %q", f.sent)
	}
}

// Находка 17: отключённое устройство по умолчанию.
func TestDefaultUnplugged(t *testing.T) {
	s := testSnap()
	s.sinks[0].port = "hp"
	if got := s.stateWord(s.sinks[0]); got != "default · unplugged" {
		t.Errorf("stateWord = %q", got)
	}
	m := loadedModel(&fake{snap: s}, true, WindowCols, WindowRows)
	if !strings.Contains(plain(m), "default · unplugged") {
		t.Error("does not fit the table")
	}
}

// Запись с микрофона видна с первой вкладки; запись экрана (с монитора) — нет.
func TestMicMark(t *testing.T) {
	s := testSnap()
	mark := "input " + theme.GlyphBusy
	if !strings.Contains(plain(loadedModel(&fake{snap: s}, true, WindowCols, WindowRows)), mark) {
		t.Error("recording is not shown")
	}
	s.record[0].dev = 1
	if strings.Contains(plain(loadedModel(&fake{snap: s}, true, WindowCols, WindowRows)), mark) {
		t.Error("monitor capture is shown as a microphone")
	}
}
