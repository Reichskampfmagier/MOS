package main

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

const someOutputs = `[
{"name":"DP-1","make":"Dell Inc.","model":"DELL U2720Q","serial":"8K2X","active":true,"focused":true,"rect":{"x":-2560,"y":0},"scale":1.5,"transform":"normal",
 "adaptive_sync_status":"disabled","features":{"adaptive_sync":true,"hdr":false},"modes":[{"width":3840,"height":2160,"refresh":60000},{"width":3840,"height":2160,"refresh":59940},{"width":3840,"height":2160,"refresh":60000},{"width":1920,"height":1080,"refresh":60000}],
 "current_mode":{"width":3840,"height":2160,"refresh":60000}},
{"name":"eDP-1","make":"BOE","model":"0x0A9D","serial":"Unknown","active":true,"rect":{"x":0,"y":0},"scale":1.2000000476837158,"transform":"flipped-90",
 "modes":[{"width":1920,"height":1200,"refresh":60000}],"current_mode":{"width":1920,"height":1200,"refresh":60000}},
{"name":"DP-9","make":"Valve","model":"Index","serial":"1","non_desktop":true}]`

func parsed(t *testing.T, js string) []swayOutput {
	t.Helper()
	was := runSway
	defer func() { runSway = was }()
	runSway = func(...string) ([]byte, error) { return []byte(js), nil }
	outs, err := readOutputs()
	if err != nil {
		t.Fatal(err)
	}
	return outs
}

func TestFromSway(t *testing.T) {
	s := fromSway(parsed(t, someOutputs))
	if len(s.Mons) != 2 || s.Mons[0].Name != "DELL U2720Q" || !s.Mons[1].Builtin || s.Mons[1].Name != "Built-in monitor" {
		t.Fatalf("%+v", s.Mons)
	}
	if m := s.Mons[0].Modes; len(m) != 2 || !slices.Equal(m[0].Rates, []int{60000, 59940}) {
		t.Errorf("modes: %+v", m)
	}
	if c := s.Conf[1]; c.Rot != 90 || !c.Flip || c.Scale != 1.2 || c.transform() != "flipped-90" {
		t.Errorf("conf: %+v", c)
	}
}

// Отрицательных координат sway не получает никогда.
func TestNoNegative(t *testing.T) {
	live := fromSway(parsed(t, someOutputs))
	st, _ := parseStore(nil)
	s, added := st.want(live)
	if added {
		t.Error("the first run is not a new monitor")
	}
	if s.Conf[0].Pos.X != 0 || s.Conf[1].Pos.X != 2560 {
		t.Errorf("places: %v %v", s.Conf[0].Pos, s.Conf[1].Pos)
	}
	bad := live.clone()
	bad.Conf[0].Pos.Y = -300
	for _, set := range []monitorSet{s, live, bad} {
		if c := strings.Join(set.outputCmds(), "\n"); !strings.Contains(c, "position 2560 0") && set.Conf[0].Pos.Y == 0 || strings.Contains(c, "position -") || strings.Contains(c, " -") {
			t.Errorf("negative: %s", c)
		}
	}
}

func TestOutputCmd(t *testing.T) {
	s := mockSets()[0]
	mon, c := s.Mons[0], s.Conf[0]
	mon.Ref = `A "b" c`
	c.Rate, c.HDR = 59951, true
	want := `output "A \"b\" c" enable mode 3840x2160@59.951Hz scale 1.5 transform normal position 0 0 allow_tearing no hdr on render_bit_depth 10`
	if got := outputCmd(mon, c); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	c.On = false
	if got := outputCmd(mon, c); got != `output "A \"b\" c" disable` {
		t.Error(got)
	}
}

// Одинаковые мониторы без серийного номера различаются по разъёму.
func TestTwins(t *testing.T) {
	js := `[{"name":"DP-1","make":"LG","model":"X","serial":"Unknown"},{"name":"DP-2","make":"LG","model":"X","serial":"Unknown"}]`
	s := fromSway(parsed(t, js))
	if s.Mons[0].ID == s.Mons[1].ID || s.Mons[1].Ref != "DP-2" {
		t.Fatalf("%+v", s.Mons)
	}
}

// pick — мониторы макета с этими номерами из набора на троих.
func pick(ids ...int) monitorSet {
	three := mockSets()[2]
	var mons []monitor
	for _, i := range ids {
		mons = append(mons, three.Mons[i])
	}
	return newSet("", mons...)
}

func roundTrip(t *testing.T, st store) store {
	t.Helper()
	b, err := json.Marshal(st)
	if err != nil {
		t.Fatal(err)
	}
	out, err := parseStore(b)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestSets(t *testing.T) {
	st, _ := parseStore(nil)
	two := pick(0, 1)
	two.Conf[0].Pos, two.Conf[1].Pos = two.Conf[1].Pos, two.Conf[0].Pos
	was := places{}
	two.refit(was)
	two.Conf[1].Scale = 2
	two.refit(two.places())
	st.put(two)
	st = roundTrip(t, st)

	// Набор возвращается, каким был, как бы sway его ни поставил.
	got, added := st.want(pick(0, 1))
	if added || !got.sameAs(two) {
		t.Fatalf("the set is not back: %+v", got.Conf)
	}
	// Третий монитор — справа, остальные на месте.
	got, added = st.want(pick(0, 1, 2))
	if !added || got.places().order()[2] != 2 || got.Conf[1].Scale != 2 {
		t.Fatalf("new set: %v %+v", added, got.Conf)
	}
	// Знакомый монитор один — со своим последним масштабом и в нуле.
	got, added = st.want(pick(1))
	if added || got.Conf[0].Scale != 2 || got.Conf[0].Pos.X != 0 {
		t.Fatalf("alone: %v %+v", added, got.Conf)
	}
	// Режима у монитора больше нет — рекомендованный.
	live := pick(0, 1)
	saved := st.Sets[live.key()]
	c := saved.Monitors[live.Mons[0].ID]
	c.W, c.H = 5000, 1
	saved.Monitors[live.Mons[0].ID] = c
	if got, _ = st.want(live); got.Conf[0].W != 2560 || !got.places().valid() {
		t.Fatalf("mode: %+v", got.Conf[0])
	}
}

// Настройки, где всё выключено, экранов не гасят.
func TestNeverAllOff(t *testing.T) {
	st, _ := parseStore(nil)
	s := pick(0, 1)
	s.Conf[0].On, s.Conf[1].On = false, false
	st.put(s)
	if got, _ := st.want(pick(0, 1)); got.on() != 2 {
		t.Fatal("all monitors are off")
	}
	s.Conf[1].On = true
	st.put(s)
	if got, _ := st.want(pick(0)); got.on() != 1 {
		t.Fatal("the only monitor left is off")
	}
}

func TestLid(t *testing.T) {
	saved := mockSets()[1] // ноутбук слева, Dell справа
	saved.Mons[0].Builtin = true
	s := saved.withLid(true)
	if s.Conf[0].On || s.Conf[1].Pos.X != 0 || !saved.Conf[0].On {
		t.Fatalf("closed: %+v", s.Conf)
	}
	// Меняли масштаб внешнего при закрытой крышке: ноутбук вернётся налево.
	was := s.places()
	s.Conf[1].Scale = 1
	s.refit(was)
	back := s.underLid(true, saved)
	if !back.Conf[0].On || back.places().order()[0] != 0 || back.Conf[1].Scale != 1 || !back.places().valid() {
		t.Fatalf("saved: %+v", back.Conf)
	}
	one := newSet("", saved.Mons[0])
	if !one.withLid(true).Conf[0].On {
		t.Fatal("the only monitor went off")
	}
}

func TestDeskMoves(t *testing.T) {
	s, d := mockSets()[1], desks{true, 5} // eDP-1: 1–5, DP-1: 6–10
	if got := len(s.deskConf(d)); got != 10 {
		t.Fatalf("%d lines", got)
	}
	open := []swayWorkspace{{1, "1", "DP-1", true, false}, {6, `6:a"b`, "eDP-1", true, true}, {12, "12", "DP-1", false, false}, {-1, "mail", "DP-1", false, false}}
	want := []string{
		`workspace "1"`, `move workspace to output "eDP-1"`,
		`workspace "6:a\"b"`, `move workspace to output "DP-1"`,
		`workspace "1"`, `workspace "6:a\"b"`, `workspace "6:a\"b"`,
	}
	if got := s.deskMoves(d, open); !slices.Equal(got, want) {
		t.Errorf("%q", got)
	}
	if s.deskMoves(desks{false, 5}, open) != nil || s.deskConf(desks{}) != nil {
		t.Error("shared workspaces moved")
	}
}

func TestParsers(t *testing.T) {
	if now, top, ok := parseVCP("VCP 10 C 35 50\n"); !ok || now != 35 || top != 50 {
		t.Error(now, top, ok)
	}
	if _, _, ok := parseVCP("VCP 10 ERR\n"); ok {
		t.Error("an error is a value")
	}
	b := make([]byte, 128)
	if b[21] = 60; edidWidth(b) != 600 {
		t.Error(edidWidth(b))
	}
	b[54], b[66], b[68] = 1, 0x55, 0x21
	if edidWidth(b) != 0x255 {
		t.Error(edidWidth(b))
	}
	b[66], b[68] = 160, 0
	if edidWidth(b) != 0 {
		t.Error("a projector has a size")
	}
	if _, err := parseStore([]byte("{")); err == nil {
		t.Error("a broken file is accepted")
	}
}

// Монитор выключили — у остальных столы прежние, включили — свои обратно.
func TestBlocksStay(t *testing.T) {
	d, s := desks{true, 5}, pick(0, 1, 2)
	s.deal(d)
	st, _ := parseStore(nil)
	st.put(s)
	off := s.clone()
	off.Conf[0].On = false
	off.refit(s.places())
	if got := off.share(d); got[1] != 1 || got[2] != 2 || len(got) != 2 {
		t.Fatalf("off: %v", got)
	}
	off.Conf[0].On = true
	off.refit(off.places())
	if got := off.share(d); got[0] != 0 {
		t.Fatalf("on again: %v", got)
	}
	if two, _ := st.want(pick(1, 2)); two.share(d)[0] != 1 || two.share(d)[1] != 2 {
		t.Fatalf("unplugged: %v", two.share(d))
	}
}

// Enter не подтверждает то, чего sway ещё не принял.
func TestKeepWaits(t *testing.T) {
	m := newLiveModel(mockSets()[0], desks{Size: 5}, newBackend(nil))
	m.be.jobs = make(chan func(), 64) // никто не выполняет
	was := m.cur().Conf[0]
	press(&m, "enter", "down", "enter")
	m.keep.since = time.Now().Add(-5 * time.Second)
	press(&m, "enter")
	if m.keep == nil {
		t.Fatal("kept before sway answered")
	}
	next, _ := m.Update(doneMsg{errors.New("other")})
	if m = next.(model); m.keep == nil {
		t.Fatal("another error cancelled the question")
	}
	next, _ = m.Update(triedMsg{errors.New("refused")})
	if m = next.(model); m.keep != nil || m.cur().Conf[0] != was || !m.isErr {
		t.Fatal("a refused mode stays")
	}
}

func TestRawBright(t *testing.T) {
	for _, top := range []int{7, 15, 100, 24000} {
		for now := 2; now < min(top, 200); now++ {
			p := (now*100 + top/2) / top
			if up := rawBright(min(p+BrightStep, 100), now, top); up <= now && p < 100 {
				t.Errorf("top %d: %d stuck going up", top, now)
			}
			if down := rawBright(max(p-BrightStep, 0), now, top); down >= now && p > 0 {
				t.Errorf("top %d: %d stuck going down", top, now)
			}
		}
	}
}

// Настоящий sway без экрана, с двумя виртуальными мониторами:
// MOS_SWAY_TEST=1 go test -run RealSway ./cmd/monitortool
func TestRealSway(t *testing.T) {
	if os.Getenv("MOS_SWAY_TEST") == "" {
		t.Skip("MOS_SWAY_TEST is not set")
	}
	dir := t.TempDir()
	sock := filepath.Join(dir, "sock")
	t.Setenv("HOME", dir)
	t.Setenv("SWAYSOCK", sock)
	conf := filepath.Join(dir, "config")
	os.WriteFile(conf, []byte("default_border none\ninclude ~/"+SwayFile+"\n"), 0o644)
	cmd := exec.Command("sway", "-c", conf)
	cmd.Env = append(os.Environ(), "WAYLAND_DISPLAY=", "DISPLAY=", "WLR_BACKENDS=headless", "WLR_LIBINPUT_NO_DEVICES=1", "WLR_RENDERER=pixman")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { cmd.Process.Kill(); cmd.Wait() }()
	until := func(what string, ok func() bool) {
		t.Helper()
		for range 100 {
			if ok() {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatal("timeout: " + what)
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	wasLid, wasRun := lidClosed, runCmd
	defer func() { lidClosed, runCmd = wasLid, wasRun }()
	lidClosed, runCmd = func() bool { return false }, func(string, ...string) error { return nil }
	ws := func() map[int]string {
		var l []swayWorkspace
		must(swayGet("get_workspaces", &l))
		m := map[int]string{}
		for _, w := range l {
			m[w.Num] = w.Output
		}
		return m
	}
	set := func() monitorSet {
		outs, err := readOutputs()
		must(err)
		return fromSway(outs)
	}
	until("sway", func() bool { _, err := readOutputs(); return err == nil })
	must(restore(false, false)) // первый запуск: набор из одного

	done := make(chan error, 1)
	go func() { done <- watch() }()
	time.Sleep(300 * time.Millisecond)
	must(swaymsg("create_output"))
	until("the new set is saved", func() bool { st, _ := loadStore(); return len(st.Sets) == 2 })

	// Масштаб и перестановка — и sway ставит ровно то, что просили.
	live, _, _, _, err := current()
	must(err)
	s := live.clone()
	at := s.places()
	s.Conf[0].Scale, s.Conf[1].Rot = 1.5, 90
	s.refit(at)
	mv, ok := startMove(s.places(), 0)
	if !ok {
		t.Fatal("nothing to move")
	}
	s.setPlaces(mv.step(right).now)
	must(try(live, s))
	if got := set(); !s.sameAs(got) {
		t.Fatalf("sway has %+v\nwant %+v", got.Conf, s.Conf)
	}
	// На «keep?» не ответили: возвращается сохранённое.
	must(revert())
	if got := set(); !live.sameAs(got) {
		t.Fatalf("not back: %+v", got.Conf)
	}
	must(put(s, desks{Size: 5}))
	must(swaymsg("reload")) // win+shift+c ничего не сбивает
	if got := set(); !s.sameAs(got) {
		t.Fatalf("reload: %+v", got.Conf)
	}

	// Столы: включить фиксированные, поменять блоки, перечитать sway.
	must(swaymsg("focus output HEADLESS-1", "workspace number 3", "workspace number 7"))
	d := desks{true, 5} // слева HEADLESS-2: 1–5, справа HEADLESS-1: 6–10
	must(save(s, d))
	if w := ws(); w[7] != "HEADLESS-1" {
		t.Fatalf("fixed: %v", w)
	}
	must(swaymsg("focus output HEADLESS-1", "workspace number 2"))
	if w := ws(); w[2] != "HEADLESS-2" {
		t.Fatalf("a new workspace: %v", w)
	}
	s.give(d, 0, 0)
	must(save(s, d))
	must(swaymsg("focus output HEADLESS-2", "workspace number 4"))
	if w := ws(); w[4] != "HEADLESS-1" || w[2] != "" && w[2] != "HEADLESS-1" {
		t.Fatalf("after the swap: %v", w)
	}

	// Выключить и вернуть; отключить кабель и вернуть.
	off := s.clone()
	off.Conf[1].On = false
	off.refit(s.places())
	must(put(off, d))
	if got := set(); got.Conf[1].On || got.Conf[0].Pos.X != 0 {
		t.Fatalf("off: %+v", got.Conf)
	}
	must(put(s, d))
	must(rescue())
	if got := set(); got.on() != 2 || got.Conf[0].Scale != 1 {
		t.Fatalf("rescue: %+v", got.Conf)
	}
	res := set() // после аварийной клавиши трогают и мониторы, и столы, но не оставляют
	big := res.clone()
	big.Conf[0].Scale = 2
	big.refit(res.places())
	must(try(res, big))
	must(undo(res))
	must(saveDesks(res, desks{true, 10}))
	if got := set(); got.Conf[0].Scale != 1 {
		t.Fatalf("workspaces changed the monitors: %+v", got.Conf)
	}
	if st, _ := loadStore(); st.Sets[s.key()].Monitors[s.Mons[0].ID].Scale != 1.5 {
		t.Fatal("rescue changed the saved set")
	}
	must(swaymsg("output HEADLESS-2 unplug"))
	until("unplugged", func() bool { s := set(); return len(s.Mons) == 1 && s.Conf[0].Pos.X == 0 })
	swaymsg("exit") // ответить sway уже не успевает
	select {
	case err := <-done:
		must(err)
	case <-time.After(5 * time.Second):
		t.Fatal("the service outlived sway")
	}
}
