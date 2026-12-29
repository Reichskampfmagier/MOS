package main

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"mos/internal/screenspy"
)

// fake — backend без системы: службы и мониторы — в памяти, вызовы
// записываются.
type fake struct {
	snap    snapshot
	loadErr error
	calls   []string
}

func newFake() *fake {
	c := screenspy.Defaults()
	c.Shots.Folder = "/pics"
	c.Record.Folder = "/rec"
	c.Replay.Folder = "/rep"
	return &fake{snap: snapshot{
		conf: c,
		state: screenspy.State{
			Replay: map[string]screenspy.Unit{"HDMI-A-2": {Output: "HDMI-A-2", Active: "active", Enabled: true, Memory: 160e6}},
			Record: map[string]screenspy.Unit{},
		},
		outputs: []screenspy.Output{{Name: "HDMI-A-1", Active: true}, {Name: "HDMI-A-2", Active: true, Focused: true}},
		sizes:   [3]int64{1.2e9, 4.1e9, 2e9},
	}}
}

// load — копия: как настоящее состояние, прочитанное не меняется следом.
func (f *fake) load() (snapshot, error) {
	s := f.snap
	s.outputs = slices.Clone(s.outputs)
	s.state = screenspy.State{Replay: maps.Clone(s.state.Replay), Record: maps.Clone(s.state.Record)}
	return s, f.loadErr
}
func (f *fake) save(change func(*screenspy.Settings) error) (screenspy.Settings, error) {
	c := f.snap.conf
	if err := change(&c); err != nil {
		return c, err
	}
	f.snap.conf = c
	f.calls = append(f.calls, "save")
	return c, nil
}
func (f *fake) replaySwitch(o string, on bool) error {
	f.calls = append(f.calls, fmt.Sprintf("replay %s %v", o, on))
	if on {
		f.snap.state.Replay[o] = screenspy.Unit{Output: o, Active: "active", Enabled: true}
	} else {
		delete(f.snap.state.Replay, o)
	}
	return nil
}
func (f *fake) replayRestart(outs []string) error {
	f.calls = append(f.calls, "restart "+strings.Join(outs, ","))
	return nil
}
func (f *fake) recordStart(outs []string) error {
	f.calls = append(f.calls, "record start "+strings.Join(outs, ","))
	for _, o := range outs {
		f.snap.state.Record[o] = screenspy.Unit{Output: o, Active: "active", Since: time.Now().Add(-75 * time.Second)}
	}
	return nil
}
func (f *fake) recordStop(outs []string) error {
	f.calls = append(f.calls, "record stop "+strings.Join(outs, ","))
	for _, o := range outs {
		delete(f.snap.state.Record, o)
	}
	return nil
}
func (f *fake) setKey(a screenspy.Action, combo string) error {
	if combo == "" {
		combo = screenspy.DefaultKeys[a]
	}
	if err := f.snap.conf.SetKey(a, combo); err != nil {
		return err
	}
	f.calls = append(f.calls, "key "+string(a)+" "+f.snap.conf.Key(a))
	return nil
}

func press(k string) tea.KeyPressMsg {
	codes := map[string]rune{"enter": tea.KeyEnter, "esc": tea.KeyEscape, "backspace": tea.KeyBackspace,
		"up": tea.KeyUp, "down": tea.KeyDown, "left": tea.KeyLeft, "right": tea.KeyRight}
	if c, ok := codes[k]; ok {
		return tea.KeyPressMsg{Code: c}
	}
	r := []rune(k)[0]
	return tea.KeyPressMsg{Code: r, Text: k}
}

// keys — нажать клавиши; команды (долгие действия) выполняются сразу.
func keys(m model, ks ...any) model {
	for _, k := range ks {
		var msg tea.Msg
		switch k := k.(type) {
		case string:
			msg = press(k)
		case tea.KeyPressMsg:
			msg = k
		}
		mm, cmd := m.Update(msg)
		m = mm.(model)
		if cmd != nil {
			if d, ok := runCmd(cmd).(doneMsg); ok {
				mm, _ = m.Update(d)
				m = mm.(model)
			}
		}
	}
	return m
}

// runCmd — выполнить команду, если это долгое действие (doneMsg); таймеры
// и прочее не ждём.
func runCmd(cmd tea.Cmd) tea.Msg {
	done := make(chan tea.Msg, 1)
	go func() { done <- cmd() }()
	select {
	case msg := <-done:
		if b, ok := msg.(tea.BatchMsg); ok {
			for _, c := range b {
				if c != nil {
					if d, ok := runCmd(c).(doneMsg); ok {
						return d
					}
				}
			}
		}
		return msg
	case <-time.After(20 * time.Millisecond):
		return nil
	}
}

func frame(m model) string { return ansi.Strip(m.View().Content) }

func TestTabsAndSummary(t *testing.T) {
	m := newModel(newFake())
	out := frame(m)
	for _, want := range []string{"screenspy · HDMI-A-1 · HDMI-A-2", "● HDMI-A-2 · 01m 00s", "○ idle",
		"7.3 GB on disk · replay 160 MB in RAM", "area → clipboard", "Print", "/pics · 1.2 GB", "auto-clean", "30 days"} {
		if !strings.Contains(out, want) {
			t.Errorf("frame lacks %q:\n%s", want, out)
		}
	}
	out = frame(keys(m, "2"))
	for _, want := range []string{"all", "1 hour ≈ 9.0 GB per monitor\n  fps", "start", "Mod4+Ctrl+Print", "Mod4+Shift+Print"} {
		if !strings.Contains(out, want) {
			t.Errorf("recording tab lacks %q:\n%s", want, out)
		}
	}
	out = frame(keys(m, "3"))
	for _, want := range []string{"in RAM ≈ 198 MB per monitor · 198 MB for 1 now\n  buffer", "HDMI-A-1", "Mod4+Print"} {
		if !strings.Contains(out, want) {
			t.Errorf("replay tab lacks %q:\n%s", want, out)
		}
	}
}

// Запись — действие с вопросом: F ставит «start?», Enter подтверждает;
// Enter без вопроса и второе F ничего не делают, другая клавиша снимает вопрос.
func TestRecordAsk(t *testing.T) {
	f := newFake()
	m := keys(newModel(f), "2", "enter")
	if len(f.calls) != 0 {
		t.Fatalf("enter acted: %v", f.calls)
	}
	m = keys(m, "f", "f")
	if m.ask != askStart || len(f.calls) != 0 {
		t.Fatalf("ask %q calls %v", m.ask, f.calls)
	}
	m = keys(m, "down")
	if m.ask != "" || m.cursor != 0 {
		t.Fatalf("other key: ask %q cursor %d", m.ask, m.cursor)
	}
	m = keys(m, "f", "enter")
	if !slices.Contains(f.calls, "record start HDMI-A-2") {
		t.Fatalf("calls = %v", f.calls)
	}
	if out := frame(m); !strings.Contains(out, "HDMI-A-2 1:1") {
		t.Errorf("recording time missing:\n%s", out)
	}
	m = keys(m, "f")
	if m.ask != askStop {
		t.Fatalf("ask = %q", m.ask)
	}
	keys(m, "enter")
	if !slices.Contains(f.calls, "record stop HDMI-A-2") {
		t.Fatalf("calls = %v", f.calls)
	}
}

// Выбор «all» в окне — запись всех мониторов из окна.
func TestRecordAllFromWindow(t *testing.T) {
	f := newFake()
	m := keys(newModel(f), "2", "down", "enter", "up", "enter") // focused → (вверх по кругу) all
	if f.snap.conf.Record.Output != screenspy.AllOutputs {
		t.Fatalf("output = %q", f.snap.conf.Record.Output)
	}
	keys(m, "up", "f", "enter")
	if !slices.Contains(f.calls, "record start HDMI-A-1,HDMI-A-2") {
		t.Fatalf("calls = %v", f.calls)
	}
}

// Клавиши sway: win+ctrl — монитор с фокусом (выбор в окне не важен),
// win+shift — все.
func TestHotkeyTargets(t *testing.T) {
	outs := newFake().snap.outputs
	if got := recordTargets("", outs); !slices.Equal(got, []string{"HDMI-A-2"}) {
		t.Errorf("focused = %v", got)
	}
	if got := recordTargets(screenspy.AllOutputs, outs); !slices.Equal(got, []string{"HDMI-A-1", "HDMI-A-2"}) {
		t.Errorf("all = %v", got)
	}
}

// Звук — у первого из включённых мониторов: включили HDMI-A-1 — звук
// переходит к нему, HDMI-A-2 перезапускается без звука.
func TestSoundMovesToFirst(t *testing.T) {
	f := newFake()
	f.snap.conf.Replay.Sound = true
	m := newModel(f)
	if !strings.Contains(frame(keys(m, "3")), "HDMI-A-2             off   on    sound") {
		t.Errorf("sound mark:\n%s", frame(keys(m, "3")))
	}
	m = keys(m, "3", "enter")
	if !f.snap.state.Replay["HDMI-A-1"].Enabled || !slices.Contains(f.calls, "restart HDMI-A-2") {
		t.Fatalf("state %v calls %v", f.snap.state.Replay, f.calls)
	}
	if out := frame(m); !strings.Contains(out, "HDMI-A-1             off   on    sound") {
		t.Errorf("sound should move to HDMI-A-1:\n%s", out)
	}
}

func TestBufferRestartsRunning(t *testing.T) {
	f := newFake()
	// buffer: строки HDMI-A-1, HDMI-A-2, audio, buffer.
	keys(newModel(f), "3", "down", "down", "down", "enter", "0", "2", "enter")
	if f.snap.conf.Replay.Seconds != 120 || !slices.Contains(f.calls, "restart HDMI-A-2") {
		t.Fatalf("seconds %d calls %v", f.snap.conf.Replay.Seconds, f.calls)
	}
	m := keys(newModel(f), "3", "down", "down", "down", "enter", "0", "0", "right", "0", "0", "enter")
	if m.err == "" || f.snap.conf.Replay.Seconds != 120 {
		t.Errorf("zero buffer accepted: %d", f.snap.conf.Replay.Seconds)
	}
}

func TestCleanRow(t *testing.T) {
	f := newFake()
	// screenshots: area, edit, full, folder, auto-clean.
	row := []any{"down", "down", "down", "down"}
	m := keys(newModel(f), append(row, "enter")...)
	if out := frame(m); !strings.Contains(out, "14 days") || !strings.Contains(out, "60 days") {
		t.Fatalf("no list:\n%s", out)
	}
	keys(m, "down", "enter")
	if c := f.snap.conf.Shots.Clean; c.Off || c.Days != 60 {
		t.Fatalf("clean = %+v", c)
	}
	keys(newModel(f), append(row, "f", "up", "up", "up", "enter")...)
	if c := f.snap.conf.Shots.Clean; !c.Off || c.Days != 60 {
		t.Fatalf("clean = %+v", c)
	}
	keys(newModel(f), append(row, "enter", "down", "esc")...)
	if !f.snap.conf.Shots.Clean.Off {
		t.Fatal("esc chose a value")
	}
	// Число из прежних версий остаётся в списке, пока не выберут другое.
	f.snap.conf.Shots.Clean = screenspy.Clean{Days: 7}
	m = keys(newModel(f), append(row, "enter")...)
	if out := frame(m); strings.Count(out, " 7 days") != 2 {
		t.Fatalf("own number is lost:\n%s", out)
	}
	keys(m, "enter")
	if c := f.snap.conf.Shots.Clean; c.Off || c.Days != 7 {
		t.Fatalf("clean = %+v", c)
	}
}

func TestKeyCaptureAndReset(t *testing.T) {
	f := newFake()
	shiftS := tea.KeyPressMsg{Code: 's', Mod: tea.ModSuper | tea.ModShift}
	m := keys(newModel(f), "enter", shiftS)
	if f.snap.conf.Key(screenspy.AreaClip) != "Mod4+Shift+s" {
		t.Fatalf("key = %q calls %v", f.snap.conf.Key(screenspy.AreaClip), f.calls)
	}
	// R — вопрос; любая другая клавиша снимает его.
	m = keys(m, "r", "down")
	if f.snap.conf.Key(screenspy.AreaClip) != "Mod4+Shift+s" || m.cursor != 0 {
		t.Fatalf("reset without confirm: %q cursor %d", f.snap.conf.Key(screenspy.AreaClip), m.cursor)
	}
	m = keys(m, "r", "r", "enter") // повторное R ничего не меняет — вопрос снят, Enter правит заново
	m = keys(m, "esc")
	keys(m, "r", "enter")
	if f.snap.conf.Key(screenspy.AreaClip) != "Print" {
		t.Fatalf("after reset: %q", f.snap.conf.Key(screenspy.AreaClip))
	}
	// Esc и Backspace отменяют ввод клавиши.
	before := len(f.calls)
	keys(newModel(f), "enter", "backspace", "enter", "esc")
	if len(f.calls) != before {
		t.Errorf("cancel changed something: %v", f.calls[before:])
	}
}

func TestFolderEdit(t *testing.T) {
	f := newFake()
	m := keys(newModel(f), "down", "down", "down", "enter")
	m = keys(m, tea.KeyPressMsg{Code: tea.KeyBackspace, Mod: tea.ModCtrl})
	m = keys(m, "/", "s", "enter")
	if f.snap.conf.Shots.Folder != "/s" {
		t.Fatalf("folder = %q", f.snap.conf.Shots.Folder)
	}
	keys(m, "enter", tea.KeyPressMsg{Code: tea.KeyBackspace, Mod: tea.ModCtrl}, "enter")
	if f.snap.conf.Shots.Folder != "" {
		t.Fatalf("empty folder should mean default, got %q", f.snap.conf.Shots.Folder)
	}
}

func TestSwayCombo(t *testing.T) {
	for _, c := range []struct {
		msg  tea.KeyPressMsg
		want string
		ok   bool
	}{
		{tea.KeyPressMsg{Code: tea.KeyPrintScreen, Mod: tea.ModCtrl | tea.ModShift}, "Ctrl+Shift+Print", true},
		{tea.KeyPressMsg{Code: 'ы', BaseCode: 's', Mod: tea.ModSuper}, "Mod4+s", true},
		{tea.KeyPressMsg{Code: tea.KeyF12}, "F12", true},
		{tea.KeyPressMsg{Code: tea.KeyLeftShift}, "", false},
	} {
		got, ok := swayCombo(c.msg)
		if got != c.want || ok != c.ok {
			t.Errorf("swayCombo(%v) = %q %v, want %q %v", c.msg, got, ok, c.want, c.ok)
		}
	}
}

// Второй Enter подряд, стрелка и буква — не сочетание: ждём дальше.
func TestCaptureRefusesBareKeys(t *testing.T) {
	f := newFake()
	m := keys(newModel(f), "enter", "enter", "down", "a", tea.KeyPressMsg{Code: tea.KeyTab})
	if len(f.calls) != 0 || !m.capture {
		t.Fatalf("capture %v calls %v", m.capture, f.calls)
	}
	if out := frame(m); !strings.Contains(out, "add ctrl, alt or win") {
		t.Errorf("no reason shown:\n%s", out)
	}
	keys(m, tea.KeyPressMsg{Code: tea.KeyF5})
	if f.snap.conf.Key(screenspy.AreaClip) != "F5" {
		t.Errorf("F5 refused: %v", f.calls)
	}
}

// refresh — окно перечитало состояние.
func refresh(m model) model {
	mm, _ := m.Update(m.load()())
	return mm.(model)
}

// Монитор отключили, пока выбирают монитор записи: выбор — из того списка,
// с которым правку открыли.
func TestMonitorGoneWhileChoosing(t *testing.T) {
	f := newFake()
	m := keys(newModel(f), "2", "down", "enter", "up") // all
	f.snap.outputs = f.snap.outputs[:1]
	m = refresh(m)
	if out := frame(m); strings.Count(out, "HDMI-A-2") != 2 { // в сводке повтора и в списке
		t.Errorf("options changed under the choice:\n%s", out)
	}
	keys(m, "enter")
	if got := f.snap.conf.Record.Output; got != screenspy.AllOutputs {
		t.Fatalf("output = %q", got)
	}
}

// Подключили монитор — курсор остаётся на своей строке.
func TestCursorKeepsRow(t *testing.T) {
	f := newFake()
	f.snap.outputs = f.snap.outputs[1:]
	m := keys(newModel(f), "3")
	f.snap.outputs = newFake().snap.outputs
	m = refresh(m)
	if r, _ := m.row(); r.output != "HDMI-A-2" {
		t.Errorf("cursor on %q", r.output)
	}
}

// Ошибка видна целиком, одной-двумя строками, без управляющих знаков; ошибка
// чтения пропадает сама, когда читать снова можно.
func TestErrorShown(t *testing.T) {
	f := newFake()
	f.loadErr = errors.New("open /home/user/.config/mos/screenspy.json:\npermission denied\x1b[31m " + strings.Repeat("x", 200))
	m := newModel(f)
	m.width = 80
	out := frame(m)
	if !strings.Contains(out, "! open /home/user") || !strings.Contains(out, "denied?[31m") {
		t.Errorf("error lost:\n%s", out)
	}
	for _, l := range strings.Split(out, "\n") {
		if ansi.StringWidth(l) > blockW {
			t.Errorf("too wide: %q", l)
		}
	}
	f.loadErr = nil
	if out := frame(refresh(m)); strings.Contains(out, "denied") {
		t.Errorf("error stays:\n%s", out)
	}
}

// Терминал на 24 строки: кадр влезает целиком.
func TestFitsSmallTerminal(t *testing.T) {
	mm, _ := newModel(newFake()).Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	for _, tab := range []string{"1", "2", "3"} {
		if n := strings.Count(frame(keys(mm.(model), tab)), "\n") + 1; n > 24 {
			t.Errorf("tab %s: %d lines", tab, n)
		}
	}
}

// Папка: вставка, пробелы по краям; относительный путь не принимается.
func TestFolderPasteAndCheck(t *testing.T) {
	f := newFake()
	m := keys(newModel(f), "down", "down", "down", "enter", tea.KeyPressMsg{Code: tea.KeyBackspace, Mod: tea.ModCtrl})
	paste := func(s string) {
		mm, _ := m.Update(tea.PasteMsg{Content: s})
		m = mm.(model)
	}
	paste("Videos/x")
	m = keys(m, "enter")
	if m.text == nil || m.err == "" || f.snap.conf.Shots.Folder != "/pics" {
		t.Fatalf("relative path accepted: %q", f.snap.conf.Shots.Folder)
	}
	m = keys(m, tea.KeyPressMsg{Code: tea.KeyBackspace, Mod: tea.ModCtrl})
	paste(" ~/shots \n")
	keys(m, "enter")
	if got := f.snap.conf.Shots.Folder; got != "~/shots" {
		t.Errorf("folder = %q", got)
	}
}

// Запись упала или дописывается — это видно; дописывается — F не спрашивает.
func TestRecordStates(t *testing.T) {
	f := newFake()
	f.snap.state.Record["DP-1"] = screenspy.Unit{Output: "DP-1", Active: "failed", Status: "no space left"}
	if out := frame(newModel(f)); !strings.Contains(out, "! DP-1 failed · no space left") {
		t.Errorf("failure hidden:\n%s", out)
	}
	f.snap.state.Record["DP-1"] = screenspy.Unit{Output: "DP-1", Active: "deactivating"}
	m := keys(newModel(f), "2", "f")
	if out := frame(m); m.ask != "" || !strings.Contains(out, "◌ saving DP-1…") {
		t.Errorf("ask %q:\n%s", m.ask, out)
	}
}

// Запись кончилась сама, пока стоял вопрос «stop and save?»: Enter не
// начинает новую.
func TestAskOutdated(t *testing.T) {
	f := newFake()
	f.snap.state.Record["DP-1"] = screenspy.Unit{Output: "DP-1", Active: "active"}
	m := keys(newModel(f), "2", "f")
	delete(f.snap.state.Record, "DP-1")
	keys(refresh(m), "enter")
	if len(f.calls) != 0 {
		t.Errorf("calls = %v", f.calls)
	}
}

// Долгое действие не держит окно; второе в это время не начинается; выход
// ждёт, пока повторы переключатся; прочитанное посреди действия — старое.
func TestSlowReplay(t *testing.T) {
	f := newFake()
	m := keys(newModel(f), "3")
	stale := m.load()
	mm, cmd := m.Update(press("enter")) // HDMI-A-1 on
	m = mm.(model)
	if len(f.calls) != 0 || cmd == nil || !strings.Contains(frame(m), "◌ starting…") {
		t.Fatalf("calls %v:\n%s", f.calls, frame(m))
	}
	mm, _ = m.Update(press("enter"))
	if m = mm.(model); m.err == "" || len(f.calls) != 0 {
		t.Fatalf("second action started: %v", f.calls)
	}
	mm, _ = m.Update(press("q"))
	if m = mm.(model); m.quit {
		t.Fatal("quit in the middle")
	}
	old := stale()
	mm, _ = m.Update(runCmd(cmd))
	m = mm.(model)
	if !m.quit || !m.snap.state.Replay["HDMI-A-1"].Enabled {
		t.Fatalf("quit %v state %v", m.quit, m.snap.state.Replay)
	}
	mm, _ = m.Update(old)
	if !mm.(model).snap.state.Replay["HDMI-A-1"].Enabled {
		t.Error("stale state shown")
	}
}

// Правка повтора предупреждает, что буфер начнётся заново, а слишком большой
// буфер — что не хватит памяти.
func TestReplayWarnings(t *testing.T) {
	f := newFake()
	f.snap.ram = 4e9
	m := keys(newModel(f), "3", "down", "down", "down", "enter")
	if out := frame(m); !strings.Contains(out, "restarts the buffer") || strings.Contains(out, "over half") {
		t.Errorf("frame:\n%s", out)
	}
	if out := frame(keys(m, "3", "0")); !strings.Contains(out, "over half of free RAM") {
		t.Errorf("no RAM warning:\n%s", out)
	}
}

// PREVIEW=1 go test ./cmd/screenspy -run Preview -v — кадры окна на
// подделке и на настоящей системе (только читает).
func TestPreview(t *testing.T) {
	if os.Getenv("PREVIEW") == "" {
		t.Skip()
	}
	show := func(m model, w int, ks ...any) {
		m.width = w
		fmt.Println(frame(keys(m, ks...)))
		fmt.Println()
	}
	f := newFake()
	show(newModel(f), 80)
	show(newModel(f), 80, "2")
	show(newModel(f), 80, "3")
	show(newModel(f), 80, "2", "f")
	show(newModel(f), 80, "down", "down", "down", "down", "enter")
	show(newModel(f), 50, "3")
	show(newModel(newSystem()), 80, "3")
}
