package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"mos/internal/clock"
)

// fakeClock — clockd в памяти.
type fakeClock struct{ x clock.Sleep }

func (c *fakeClock) Sleep() (clock.Sleep, error)  { return c.x, nil }
func (c *fakeClock) SetSleep(x clock.Sleep) error { c.x = x; return nil }

// fakeGamma — гамма экранов в памяти: что поставили и закрыли ли.
type fakeGamma struct {
	temp   int
	closed bool
}

func (g *fakeGamma) Set(t int) error { g.temp = t; return nil }
func (g *fakeGamma) Close() error    { g.closed = true; return nil }

// testFiles — backend в своей временной папке; now — часы теста.
func testFiles(t *testing.T, demo bool) *files {
	dir := t.TempDir()
	now := time.UnixMilli(1_800_000_000_000)
	return &files{
		conf: filepath.Join(dir, "intrusive.json"), state: filepath.Join(dir, EyeState),
		sleepState: filepath.Join(dir, SleepState), guardState: filepath.Join(dir, GuardState), previewFile: filepath.Join(dir, Preview),
		clock: &fakeClock{clock.DefaultSleep}, clockBusy: make(chan struct{}, 1),
		now: func() time.Time { return now }, demo: demo, demoUntil: now.Add(30 * time.Second),
	}
}

// writeState — как будто EyeSaver.qml записал состояние ago назад.
func writeState(t *testing.T, f *files, es eyeState, ago time.Duration) {
	es.At = f.now().Add(-ago).UnixMilli()
	b, _ := json.Marshal(es)
	if err := os.WriteFile(f.state, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

func press(m model, code rune) model {
	mm, _ := m.Update(tea.KeyPressMsg{Code: code})
	return mm.(model)
}

// pressRun — то же, но дождаться ответа clock (sleepMsg, bedMsg).
func pressRun(m model, code rune) model {
	mm, cmd := m.Update(tea.KeyPressMsg{Code: code})
	return deliver(mm.(model), cmd)
}

func deliver(m model, cmd tea.Cmd) model {
	if cmd == nil {
		return m
	}
	switch msg := cmd().(type) {
	case tea.BatchMsg:
		for _, c := range msg {
			m = deliver(m, c)
		}
	case sleepMsg, bedMsg:
		mm, _ := m.Update(msg)
		m = mm.(model)
	}
	return m
}

// Из нескольких действий показывается самое важное: охрана важнее перерыва.
func TestTopAction(t *testing.T) {
	s, _ := testFiles(t, true).load()
	if a, ok := s.top(); !ok || a.who != neugierGuard {
		t.Fatalf("top = %v %v, want neugier-guard", a, ok)
	}
}

// eye-saver работает, только если его состояние свежее; рамка — действие.
func TestEyeState(t *testing.T) {
	f := testFiles(t, false)
	c := defaults()
	c.EyeSaver.Enabled = true
	f.edit(func(s *settings) { *s = c })
	if s, _ := f.load(); s.running[eyeSaver] {
		t.Fatal("running without a state file")
	}
	writeState(t, f, eyeState{Work: 2800, Warning: true}, time.Second)
	s, _ := f.load()
	if !s.running[eyeSaver] || !s.wants(eyeSaver) || s.work != 2800 {
		t.Fatalf("fresh state: running %v wants %v work %d", s.running[eyeSaver], s.wants(eyeSaver), s.work)
	}
	writeState(t, f, eyeState{Warning: true}, 2*StaleTime)
	if s, _ := f.load(); s.running[eyeSaver] || s.wants(eyeSaver) {
		t.Fatal("stale state still counts")
	}
}

// По умолчанию всё выключено. Enter на «enabled» включает помощника
// текущей вкладки и пишет файл; на nextday — переключает nextday.
func TestToggle(t *testing.T) {
	f := testFiles(t, false)
	m := newModel(f)
	m = press(m, '3')
	m = press(m, tea.KeyEnter)
	c, err := readConf(f.conf)
	if err != nil || !c.NeugierGuard.Enabled || c.EyeSaver.Enabled || c.SleepSaver.Enabled {
		t.Fatalf("after toggle: %+v %v", c, err)
	}
	m = press(m, tea.KeyUp)
	m = press(m, tea.KeyEnter)
	if c, _ := readConf(f.conf); !c.Nextday {
		t.Fatal("nextday not toggled")
	}
}

// Промежуток правится на табло: цифры, ←, Enter — и уходит в файл.
func TestEditDuration(t *testing.T) {
	f := testFiles(t, false)
	m := newModel(f)
	m = press(m, tea.KeyDown) // first warning
	m = press(m, tea.KeyEnter)
	if m.field == nil || m.field.row != rWarn {
		t.Fatal("field not opened")
	}
	m = press(m, '1') // часы: 01
	m = press(m, tea.KeyRight)
	m = press(m, '3') // минуты: 03
	m = press(m, '0') // 30
	m = press(m, tea.KeyEnter)
	if c, _ := readConf(f.conf); c.EyeSaver.WarnAfter != 90*60 {
		t.Fatalf("warnAfter = %d, want 5400", c.EyeSaver.WarnAfter)
	}
	// Ноль не сохраняется; Esc — отмена без записи.
	m = press(m, tea.KeyDown) // idle reset
	m = press(m, tea.KeyEnter)
	m = press(m, '0')
	m = press(m, tea.KeyLeft)
	m = press(m, '0')
	m = press(m, tea.KeyEnter)
	if m.field == nil || m.err == "" {
		t.Fatal("zero accepted")
	}
	m = press(m, tea.KeyEscape)
	if c, _ := readConf(f.conf); m.field != nil || c.EyeSaver.IdleReset != 5*60 {
		t.Fatalf("esc: field %v idle %d", m.field, c.EyeSaver.IdleReset)
	}
}

// На вкладке, где строк меньше, курсор встаёт на последнюю.
func TestCursorClamp(t *testing.T) {
	m := newModel(testFiles(t, false))
	m = press(m, '2')
	for range 6 {
		m = press(m, tea.KeyDown)
	}
	m = press(m, '3')
	if want := len(tabRows(neugierGuard)) - 1; m.cursor != want {
		t.Fatalf("cursor = %d, want %d", m.cursor, want)
	}
}

// Охрана работает, если пишет состояние; взведена — требует win+q, за ПК
// сели — со сроком. Тихий режим и окно ожидания — в настройках.
func TestGuard(t *testing.T) {
	f := testFiles(t, false)
	m := newModel(f)
	m = press(m, '3')
	m = press(m, tea.KeyEnter) // enabled
	m = press(m, tea.KeyDown)
	m = press(m, tea.KeyDown)
	m = press(m, tea.KeyEnter) // silent mode
	m = press(m, tea.KeyDown)
	m = press(m, tea.KeyEnter)
	m = press(m, tea.KeyRight)
	m = press(m, '9')
	m = press(m, tea.KeyEnter) // wait window 9s
	c, _ := readConf(f.conf)
	if g := c.NeugierGuard; !g.Enabled || !g.Silent || g.Wait != 9 || g.ArmAfter != 20*60 {
		t.Fatalf("guard = %+v", g)
	}
	if s, _ := f.load(); s.running[neugierGuard] {
		t.Fatal("no state: the guard is not running")
	}
	deadline := f.now().Add(4 * time.Second)
	b, _ := json.Marshal(guardState{At: f.now().UnixMilli(), Armed: true, Waiting: true, Deadline: deadline.UnixMilli()})
	if err := os.WriteFile(f.guardState, b, 0o644); err != nil {
		t.Fatal(err)
	}
	s, _ := f.load()
	a, ok := s.top()
	if !s.running[neugierGuard] || !ok || a.who != neugierGuard || !a.deadline.Equal(deadline) {
		t.Fatalf("running %v, action %+v", s.running, a)
	}
	b, _ = json.Marshal(guardState{At: f.now().UnixMilli(), Armed: true})
	if err := os.WriteFile(f.guardState, b, 0o644); err != nil {
		t.Fatal(err)
	}
	if s, _ := f.load(); len(s.actions) != 1 || !s.actions[0].deadline.IsZero() {
		t.Fatalf("armed: win+q without a deadline: %+v", s.actions)
	}
}

// Выход — сразу; клавиши в русской раскладке работают.
func TestQuitCyrillic(t *testing.T) {
	if m := press(newModel(testFiles(t, false)), 'й'); !m.quit {
		t.Fatal("й did not quit")
	}
}

// Кадр не шире окна ни в узком, ни в широком терминале, на любой вкладке.
func TestWidth(t *testing.T) {
	for _, w := range []int{30, 64, blockW, 200} {
		for tab := range nHelpers {
			m := newModel(testFiles(t, true))
			for _, line := range strings.Split(render(screen{
				st: m.st, now: m.now, snap: m.snap, tab: tab, cursor: 4, width: w, hints: m.hints(),
				field: newField(rWarm, values(rWarm, m.snap)),
			}), "\n") {
				if got := lipgloss.Width(line); got > min(w, blockW) {
					t.Fatalf("width %d: line %q is %d wide", w, ansi.Strip(line), got)
				}
			}
		}
	}
}

func TestCountdown(t *testing.T) {
	for d, want := range map[time.Duration]string{24 * time.Second: "0:24", 90 * time.Second: "1:30", -time.Second: "0:00", 500 * time.Millisecond: "0:01"} {
		if got := countdown(d); got != want {
			t.Errorf("countdown(%v) = %q, want %q", d, got, want)
		}
	}
}

// bed time — общее с clock: правка уходит в clockd, в файл intrusive — нет.
func TestBedTime(t *testing.T) {
	f := testFiles(t, false)
	m := newModel(f)
	m = deliver(m, m.askSleep())
	m = press(m, '2')
	m = press(m, tea.KeyDown) // bed time
	m = press(m, tea.KeyEnter)
	m = press(m, '2') // часы: 02
	m = press(m, '3') // 23
	m = press(m, tea.KeyRight)
	m = press(m, '3') // минуты: 03
	m = press(m, '0') // 30
	m = pressRun(m, tea.KeyEnter)
	if got := f.clock.(*fakeClock).x.Bed; got != 23*60+30 || m.field != nil {
		t.Fatalf("bed = %d, field %v, err %q", got, m.field, m.err)
	}
	if m.snap.bed != 23*60+30 {
		t.Fatalf("snapshot bed = %d", m.snap.bed)
	}
	// Совпадает с подъёмом — не сохраняется.
	m = press(m, tea.KeyEnter)
	m = press(m, '7')
	m = press(m, tea.KeyRight)
	m = press(m, '0')
	m = press(m, tea.KeyEnter)
	if m.err != errSameAsUp.Error() {
		t.Fatalf("err = %q", m.err)
	}
}

// at — вкладка sleep-saver, курсор на строке r; clock уже ответил (сон 23–7).
func at(t *testing.T, f *files, r rowID) model {
	t.Helper()
	m := newModel(f)
	m = press(deliver(m, m.askSleep()), '2')
	for range slices.Index(tabRows(sleepSaver), r) {
		m = press(m, tea.KeyDown)
	}
	return m
}

func typed(m model, s string) model {
	for _, d := range s {
		if d == '>' {
			d = tea.KeyRight
		}
		m = press(m, d)
	}
	return press(m, tea.KeyEnter)
}

// forced powermenu — время суток, а хранится отсчёт от bed time, и до него
// тоже; сдвинулся bed time — сдвинулось и меню.
func TestPowermenuClock(t *testing.T) {
	f := testFiles(t, false)
	m := at(t, f, rPowermenu)
	has := func(want string) {
		t.Helper()
		if out := ansi.Strip(m.View().Content); !strings.Contains(out, want) {
			t.Errorf("no %q in\n%s", want, out)
		}
	}
	has("23:05  5m after bed time")
	for _, c := range []struct {
		keys, shown string
		off         int
	}{{"22>30", "22:30  30m before bed time", -1800}, {"0>30", "00:30  1h 30m after bed time", 5400}, {"23>0", "23:00  at bed time", 0}} {
		m = typed(press(m, tea.KeyEnter), c.keys)
		if got, _ := readConf(f.conf); got.SleepSaver.PowermenuAt != c.off {
			t.Errorf("%s: %d, want %d", c.keys, got.SleepSaver.PowermenuAt, c.off)
		}
		has(c.shown)
	}
	m.setSleep(clock.Sleep{Bed: 22 * 60, Wake: 7 * 60})
	has("22:00  at bed time")
}

// night light — четыре строки: переключатель, температура, переход, день.
func TestNightLight(t *testing.T) {
	f := testFiles(t, false)
	night := func() nightConf { c, _ := readConf(f.conf); return c.SleepSaver.Night }
	press(at(t, f, rNight), tea.KeyEnter)
	if night().Enabled {
		t.Fatal("enter did not switch night light off")
	}
	typed(press(at(t, f, rTemp), tea.KeyEnter), "2700")
	typed(press(at(t, f, rDay), tea.KeyEnter), "8>15")
	m := at(t, f, rWarm)
	if out := ansi.Strip(m.View().Content); !strings.Contains(out, "22:20 → 22:40") {
		t.Fatalf("warming:\n%s", out)
	}
	m = typed(press(m, tea.KeyEnter), "21>30>0>10") // конец — уже после полуночи
	if n := night(); n != (nightConf{Temp: 2700, Start: -90 * 60, Full: 70 * 60, Day: 8*60 + 15}) {
		t.Fatalf("night = %+v", n)
	}
	if m = typed(press(m, tea.KeyEnter), "1"); m.err != errStartFull.Error() { // начало позже конца
		t.Fatalf("err = %q", m.err)
	}
}

// Рамка sleep-saver — действие «go to sleep»; wlsunset не работает — ошибка.
func TestSleepState(t *testing.T) {
	f := testFiles(t, false)
	c := defaults()
	c.SleepSaver.Enabled = true
	f.edit(func(s *settings) { *s = c })
	// Первое предупреждение — только рамка, действия не требует.
	b, _ := json.Marshal(sleepState{At: f.now().UnixMilli(), Warning: true, Night: true})
	os.WriteFile(f.sleepState, b, 0o644)
	s, _ := f.load()
	if !s.running[sleepSaver] || s.wants(sleepSaver) || !s.nightError {
		t.Fatalf("first: running %v wants %v nightError %v", s.running[sleepSaver], s.wants(sleepSaver), s.nightError)
	}
	// Второе (bed time) — требует.
	b, _ = json.Marshal(sleepState{At: f.now().UnixMilli(), Warning: true, Alarm: true})
	os.WriteFile(f.sleepState, b, 0o644)
	if s, _ := f.load(); !s.wants(sleepSaver) {
		t.Fatal("second warning wants nothing")
	}
}

// Сверху — действие того, кто выше в иерархии: eye-saver выше sleep-saver.
func TestPriority(t *testing.T) {
	s := snapshot{actions: []action{{who: sleepSaver}, {who: eyeSaver}}}
	if a, _ := s.top(); a.who != eyeSaver {
		t.Fatalf("top = %s, want eye-saver", helperNames[a.who])
	}
}

// Пока в night light выбрана температура, она пишется в файл (он
// останавливает wlsunset) и ставится в гамму экранов; меняется — на месте;
// ушли с ячейки или закончили — гамма отдана, файл убран.
func TestPreview(t *testing.T) {
	f := testFiles(t, false)
	m := press(at(t, f, rTemp), tea.KeyEnter)
	if !m.opening {
		t.Fatal("gamma is not being opened")
	}
	g := &fakeGamma{}
	mm, _ := m.Update(gammaMsg{g: g})
	m = mm.(model)
	if g.temp != 3500 {
		t.Fatalf("gamma = %d, want 3500", g.temp)
	}
	m = press(m, tea.KeyDown) // 3400
	b, err := os.ReadFile(f.previewFile)
	var p struct{ Temp int }
	if err != nil || json.Unmarshal(b, &p) != nil || p.Temp != 3400 || g.temp != 3400 {
		t.Fatalf("preview file %s (%v), gamma %d", b, err, g.temp)
	}
	m = press(m, tea.KeyEscape)
	if _, err := os.Stat(f.previewFile); err == nil || !g.closed || m.gamma != nil {
		t.Fatal("preview stays after the edit")
	}
	// Гамма открылась, когда правка уже кончилась, — сразу отдаётся.
	m = press(press(m, tea.KeyEnter), tea.KeyEscape)
	late := &fakeGamma{}
	mm, _ = m.Update(gammaMsg{g: late})
	m = mm.(model)
	if !late.closed || m.gamma != nil {
		t.Fatal("late gamma is kept")
	}
}

// strict и idle logout — переключатели: Enter сразу; время — своей строкой.
func TestLogoutRows(t *testing.T) {
	f := testFiles(t, false)
	press(at(t, f, rStrict), tea.KeyEnter)
	press(at(t, f, rIdleOut), tea.KeyEnter)
	typed(press(at(t, f, rIdleTime), tea.KeyEnter), ">40")
	c, _ := readConf(f.conf)
	if i := c.SleepSaver.IdleLogout; !c.SleepSaver.LockLogout || i.Enabled || i.After != 40*60 {
		t.Fatalf("lock %v, idle logout = %+v", c.SleepSaver.LockLogout, i)
	}
}

// Пока clock не ответил, время подъёма неизвестно: bed time не пишется —
// вместе с ним записалось бы время подъёма по умолчанию.
func TestBedTimeUnknown(t *testing.T) {
	f := testFiles(t, false)
	c := &fakeClock{clock.Sleep{Bed: 60, Wake: 9 * 60}}
	f.clock = c
	m := newModel(f)
	m = press(m, '2')
	m = press(m, tea.KeyDown)
	m = press(m, tea.KeyEnter)
	m = pressRun(m, tea.KeyEnter)
	if c.x.Bed != 60 || c.x.Wake != 9*60 || m.err != errClock.Error() {
		t.Fatalf("clock = %+v, err %q", c.x, m.err)
	}
	// И отсчитывать от bed time тоже не от чего.
	m = press(press(press(m, tea.KeyEscape), tea.KeyDown), tea.KeyDown)
	m = typed(press(m, tea.KeyEnter), "5")
	if c, _ := readConf(f.conf); c.SleepSaver.PowermenuAt != 5*60 || m.err != errClock.Error() {
		t.Fatalf("powermenu at %d, err %q", c.SleepSaver.PowermenuAt, m.err)
	}
}

// hungClock — clockd завис: не отвечает, пока не отпустят.
type hungClock struct{ free chan struct{} }

func (c hungClock) Sleep() (clock.Sleep, error)  { <-c.free; return clock.DefaultSleep, nil }
func (c hungClock) SetSleep(x clock.Sleep) error { <-c.free; return nil }

// clockd завис — окно не замирает: опрос и правка ограничены временем.
func TestHungClock(t *testing.T) {
	defer func(d time.Duration) { clockWait = d }(clockWait)
	clockWait = 20 * time.Millisecond
	f := testFiles(t, false)
	c := hungClock{make(chan struct{})}
	defer close(c.free)
	f.clock = c
	m := newModel(f) // раньше зависало здесь
	mm, _ := m.Update(pollMsg{})
	m = mm.(model)
	for range 3 { // и повторные вопросы не ждут прежнего
		if m = deliver(m, m.askSleep()); m.err != errClock.Error() {
			t.Fatalf("err = %q", m.err)
		}
	}
	if err := f.setBed(clock.DefaultSleep); err != errClock {
		t.Fatalf("setBed: %v", err)
	}
}

// Опечатка в файле: настройки не перезаписываются, ошибка видна.
func TestBrokenConf(t *testing.T) {
	f := testFiles(t, false)
	broken := `{"eyeSaver": {"warnAfter": 2700,},}`
	if err := os.WriteFile(f.conf, []byte(broken), 0o644); err != nil {
		t.Fatal(err)
	}
	m := press(newModel(f), tea.KeyEnter)
	if b, _ := os.ReadFile(f.conf); string(b) != broken {
		t.Fatalf("file overwritten: %s", b)
	}
	if !strings.Contains(m.err, "intrusive.json") {
		t.Fatalf("err = %q", m.err)
	}
}

// Правка идёт по свежему файлу: перемена из другого окна остаётся. Ссылка
// остаётся ссылкой.
func TestEditFresh(t *testing.T) {
	f := testFiles(t, false)
	real := filepath.Join(t.TempDir(), "mine.json")
	if err := os.WriteFile(real, []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, f.conf); err != nil {
		t.Fatal(err)
	}
	m := newModel(f)
	f.edit(func(s *settings) { s.EyeSaver.LockFor = 77 }) // другое окно
	press(m, tea.KeyEnter)
	if c, err := readConf(real); err != nil || c.EyeSaver.LockFor != 77 || !c.EyeSaver.Enabled {
		t.Fatalf("conf = %+v %v", c.EyeSaver, err)
	}
	if to, err := os.Readlink(f.conf); err != nil || to != real {
		t.Fatalf("link = %q %v", to, err)
	}
}

// forced powermenu позже подъёма не появился бы никогда: не сохраняется.
func TestPowermenuAfterWake(t *testing.T) {
	f := testFiles(t, false)
	m := typed(press(at(t, f, rPowermenu), tea.KeyEnter), "7") // 07:05, подъём — 07:00
	if c, _ := readConf(f.conf); m.err != errAfterUp.Error() || c.SleepSaver.PowermenuAt != 5*60 {
		t.Fatalf("err %q, at %d", m.err, c.SleepSaver.PowermenuAt)
	}
	m = press(press(m, tea.KeyDown), tea.KeyEnter) // 06:05
	if c, _ := readConf(f.conf); m.err != "" || c.SleepSaver.PowermenuAt != 7*3600+5*60 {
		t.Fatalf("err %q, at %d", m.err, c.SleepSaver.PowermenuAt)
	}
}

// Между записями eye-saver отсчёт идёт дальше, если он не стоит.
func TestWorkCounts(t *testing.T) {
	f := testFiles(t, false)
	f.edit(func(s *settings) { s.EyeSaver.Enabled = true })
	for counting, want := range map[bool]int{true: 104, false: 100} {
		writeState(t, f, eyeState{Work: 100, Counting: counting}, 4*time.Second)
		if s, _ := f.load(); s.work != want {
			t.Errorf("counting %v: work = %d, want %d", counting, s.work, want)
		}
	}
}

// Меню охраны без срока (выход не удался): действие есть, срока нет.
func TestGuardNoDeadline(t *testing.T) {
	f := testFiles(t, false)
	f.edit(func(s *settings) { s.NeugierGuard.Enabled = true })
	b, _ := json.Marshal(guardState{At: f.now().UnixMilli(), Armed: true, Auth: true})
	os.WriteFile(f.guardState, b, 0o644)
	s, _ := f.load()
	if a, ok := s.top(); !ok || a.what != "type the password" || !a.deadline.IsZero() {
		t.Fatalf("action = %+v", a)
	}
}

// Отступ снизу — не больше места в терминале: верх окна не срезается.
func TestLowTerminal(t *testing.T) {
	m := newModel(testFiles(t, false))
	mm, _ := m.Update(tea.WindowSizeMsg{Width: 80, Height: 12})
	if got := lipgloss.Height(mm.(model).View().Content); got > 12 {
		t.Fatalf("%d lines in 12", got)
	}
}

// Помощник выключен — его значения тусклые; bed time — общее с clock.
func TestIdleRows(t *testing.T) {
	c := settings{}
	if !idle(rWarn, c) || !idle(rTemp, c) || !idle(rArm, c) || idle(rBed, c) || idle(rEnabled, c) {
		t.Error("helpers are off")
	}
	c.EyeSaver.Enabled = true
	if idle(rWarn, c) || !idle(rArm, c) {
		t.Error("only eye-saver is on")
	}
}
