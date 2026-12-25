package main

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/godbus/dbus/v5"

	"magicos/internal/clock"
	"magicos/internal/theme"
)

// testWindow — окно w×h со списками, как после ответа службы.
func testWindow(w, h int) model {
	m := newModel()
	m.gfx = false
	m.client = &clock.Client{} // команды не выполняются: смотрим только, есть ли они
	m.listed = true
	m.width, m.height = w, h
	return m
}

func send(m model, msg tea.Msg) (model, tea.Cmd) {
	mm, cmd := m.Update(msg)
	return mm.(model), cmd
}

func screenText(m model) string {
	s, _ := m.render()
	return ansi.Strip(s)
}

var (
	keyEnter = tea.KeyPressMsg{Code: tea.KeyEnter}
	keyEsc   = tea.KeyPressMsg{Code: tea.KeyEscape}
	keyBack  = tea.KeyPressMsg{Code: tea.KeyBackspace}
)

func ringingAlarm(id uint32) clock.Alarm {
	return clock.Alarm{ID: id, Status: clock.Ringing, Hour: 7}
}

// Сработало — окно на нужной вкладке, где бы ни было; но первую секунду
// не слушает ничего, кроме Esc: его клавиши — чужой набор.
func TestRingingJumpsAndIsDeaf(t *testing.T) {
	m := testWindow(80, 20)
	m.scr = scrStopwatch
	m.set.on = true
	m, _ = send(m, listsMsg{alarms: []clock.Alarm{ringingAlarm(3)}})
	if m.scr != scrAlarm || m.alarmSel != 3 || m.set.on {
		t.Fatalf("screen %v, alarm %d", m.scr, m.alarmSel)
	}
	for _, k := range []tea.KeyPressMsg{keyEnter, press('x'), press('q'), keyBack} {
		if m2, cmd := send(m, k); m2.confirm != (question{}) || (cmd != nil && isQuit(cmd)) {
			t.Fatalf("%v worked while deaf", k)
		}
	}
	if _, cmd := m.update(keyEnter); cmd != nil {
		t.Fatal("enter stopped the alarm")
	}
	if _, cmd := m.update(keyEsc); cmd == nil || !isQuit(cmd) {
		t.Fatal("esc must work")
	}
	m.deaf = time.Now().Add(-time.Millisecond)
	if _, cmd := m.update(keyEnter); cmd == nil {
		t.Fatal("still deaf after a second")
	}
	// То же самое сработавшее второй раз никуда не ведёт.
	m.scr = scrTime
	m, _ = send(m, listsMsg{alarms: []clock.Alarm{ringingAlarm(3)}})
	if m.scr != scrTime {
		t.Fatal("jumped to an old one")
	}
	// Посреди ввода экран не меняется.
	m.scr, m.ed = scrTimer, timerEditor(0, 0)
	m, _ = send(m, listsMsg{alarms: []clock.Alarm{ringingAlarm(3), ringingAlarm(4)}})
	if m.scr != scrTimer || !m.ed.on {
		t.Fatal("jumped while typing")
	}
}

// Строка списка событий — ровно по ширине, как бы узко ни было.
func TestListRowsWidth(t *testing.T) {
	m := testWindow(24, 20)
	it := []item{{id: 1, name: "a long name", info: "ringing since 13:30", state: theme.Active, color: m.st.Color(theme.Active)}}
	for _, r := range m.listRows(m.st, 22, it, 0) {
		if lipgloss.Width(r) != 22 {
			t.Fatalf("width %d: %q", lipgloss.Width(r), ansi.Strip(r))
		}
	}
}

// Вопрос «delete?» виден в узком окне и при длинном широком имени.
func TestQuestionVisible(t *testing.T) {
	for _, w := range []int{30, 42, 60, 80} {
		for _, name := range []string{"tea", strings.Repeat("茶", clock.MaxName)} {
			m := testWindow(w, 20)
			m.timers = []clock.Timer{{ID: 1, Status: clock.Wait, Total: 60000, Name: name}}
			m.alarms = []clock.Alarm{{ID: 1, Status: clock.Off, Hour: 7, Name: name}}
			m.watches = []clock.Stopwatch{{ID: 1, Status: clock.Pause, Acc: 1000, Name: name}}
			m.events = []clock.Event{{ID: 1, Status: clock.On, At: m.now.Add(time.Minute).UnixMilli(), Name: name}}
			m.sel, m.alarmSel, m.watchSel, m.eventSel = 1, 1, 1, 1
			m.cal.list = listAll
			for _, s := range []screen{scrTimer, scrAlarm, scrStopwatch, scrCalendar} {
				m.scr = s
				asked, _ := send(m, press('x'))
				text := screenText(asked)
				if !strings.Contains(text, "delete?") {
					t.Errorf("%s, width %d, name %q: no question\n%s", screenNames[s], w, name, text)
				}
				if s == scrStopwatch {
					continue // имя тут уступает место само
				}
				for _, l := range strings.Split(text, "\n") {
					if q := strings.Index(l, "delete?"); q >= 0 && strings.Contains(l[:q], name[:3]) {
						t.Errorf("%s: the name pushes the question away: %q", screenNames[s], l)
					}
				}
			}
		}
	}
}

// Длинное имя не выталкивает «через сколько» в обычном окне 80×20.
func TestLongNameKeepsColumns(t *testing.T) {
	m := testWindow(80, 20)
	m.scr = scrAlarm
	m.alarms = []clock.Alarm{{ID: 1, Status: clock.On, Hour: 7, Days: clock.AllDays, Name: strings.Repeat("w", clock.MaxName),
		At: m.now.Add(5*time.Hour + 3*time.Minute + time.Second/2).UnixMilli()}}
	m.alarmSel = 1
	for _, l := range strings.Split(screenText(m), "\n") {
		if strings.Contains(l, "ww") {
			if !strings.Contains(l, "5h 03m") {
				t.Fatalf("no time left: %q", l)
			}
			return
		}
	}
	t.Fatal("no row")
}

// Любой экран в любом окне: не выше и не шире окна, и нижняя линия рамки
// с подсказками на месте.
func TestFrameFits(t *testing.T) {
	base := testWindow(0, 0)
	base.now = time.Date(2026, 8, 31, 13, 30, 0, 0, time.Local) // август 2026 — шесть недель
	wide := strings.Repeat("名", clock.MaxName)
	for i := range uint32(9) {
		base.timers = append(base.timers, clock.Timer{ID: i + 1, Status: clock.Run, Total: 60000, Deadline: base.now.Add(time.Minute).UnixMilli(), Name: wide})
		base.alarms = append(base.alarms, clock.Alarm{ID: i + 1, Status: clock.On, Hour: 7, At: base.now.Add(time.Hour).UnixMilli(), Name: wide})
		base.watches = append(base.watches, clock.Stopwatch{ID: i + 1, Status: clock.Pause, Acc: 1000, Name: wide, Laps: []int64{1, 2, 3}})
		base.events = append(base.events, clock.Event{ID: i + 1, Status: clock.On, At: base.now.Add(time.Duration(i) * 30 * time.Hour).UnixMilli(), Name: wide})
	}
	base.sel, base.alarmSel, base.watchSel, base.eventSel = 5, 5, 5, 5
	base.trouble = "state was damaged, saved as clock.json.bad-20260831-133000"
	states := map[string]func(*model){"plain": func(*model) {}}
	for s := range nScreens {
		states[screenNames[s]] = func(m *model) { m.scr = s }
	}
	states["pick"] = func(m *model) { m.scr, m.cal.picking, m.cal.day = scrCalendar, true, dayStart(m.now) }
	states["menu"] = func(m *model) { m.scr, m.cal.menu, m.cal.day = scrCalendar, true, dayStart(m.now) }
	states["all"] = func(m *model) { m.scr, m.cal.list = scrCalendar, listAll }
	states["settings"] = func(m *model) { m.set = settings{on: true, sel: setVolume} }
	states["name"] = func(m *model) {
		m.scr, m.name = scrTimer, naming{on: true, id: 5, text: []rune(wide), picked: m.now}
	}
	for name, set := range states {
		for _, help := range []bool{false, true} {
			for _, gfx := range []bool{false, true} {
				for _, w := range []int{24, 42, 62, 80, 200} {
					for _, h := range []int{8, 9, 11, 14, 17, 20, 30, 60} {
						m := base
						set(&m)
						m.width, m.height, m.help = w, h, help
						m.gfx, m.cellW, m.cellH = gfx, 10, 20
						frame, big := m.render()
						lines := strings.Split(ansi.Strip(frame), "\n")
						at := fmt.Sprintf("%s %d×%d help %v gfx %v", name, w, h, help, gfx)
						if len(lines) != h || !strings.HasPrefix(lines[h-1], "└") {
							t.Errorf("%s: %d lines, last %q", at, len(lines), lines[len(lines)-1])
							continue
						}
						for _, l := range lines {
							if lipgloss.Width(l) != w {
								t.Errorf("%s: line of %d: %q", at, lipgloss.Width(l), l)
								break
							}
						}
						for _, b := range big {
							if b.dial == nil && b.strip == nil && b.at.Row+b.scale > h-1 {
								t.Errorf("%s: big text %q below the frame", at, b.text())
							}
						}
					}
				}
			}
		}
	}
}

// В самом низком окне выбранный день и выбранная строка остаются на экране.
func TestLowWindowShowsSelected(t *testing.T) {
	m := testWindow(80, 8)
	m.scr = scrCalendar
	m.cal.picking, m.cal.month, m.cal.day = true, time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 8, 31, 0, 0, 0, 0, time.UTC)
	if s := screenText(m); !strings.Contains(s, "36    31") { // 31 августа — в 36-й неделе
		t.Fatalf("no picked day\n%s", s)
	}
	m = testWindow(80, 10)
	m.scr = scrTimer
	for i := range uint32(9) {
		m.timers = append(m.timers, clock.Timer{ID: i + 1, Status: clock.Wait, Total: 1000, Name: fmt.Sprintf("number%d", i+1)})
	}
	m.sel = 8
	if s := screenText(m); !strings.Contains(s, "number8") {
		t.Fatalf("no selected timer\n%s", s)
	}
}

// Вставка в поле имени: перевод строки — пробел; не влезает — говорит об этом.
func TestPasteName(t *testing.T) {
	m := testWindow(80, 20)
	m.scr = scrTimer
	m.timers = []clock.Timer{{ID: 1, Status: clock.Wait, Total: 60000}}
	m.sel = 1
	m, _ = send(m, press('n'))
	m, _ = send(m, tea.PasteMsg{Content: "green\ntea\n"})
	if got := string(m.name.text); got != "green tea" {
		t.Fatalf("pasted %q", got)
	}
	m, _ = send(m, tea.PasteMsg{Content: strings.Repeat("x", clock.MaxName)})
	if string(m.name.text) != "green tea" || !strings.Contains(screenText(m), "too long") {
		t.Fatalf("long paste: %q, error %q", string(m.name.text), m.actErr)
	}
}

// Backspace вне полей — то же, что Esc.
func TestBackspaceIsEsc(t *testing.T) {
	m := testWindow(80, 20)
	if _, cmd := m.update(keyBack); cmd == nil || !isQuit(cmd) {
		t.Fatal("does not close the window")
	}
	m, _ = send(m, press('s'))
	if m, _ = send(m, keyBack); m.set.on {
		t.Fatal("does not close the settings")
	}
	// Вопрос в списке событий: снимает только вопрос.
	m.scr, m.cal.list = scrCalendar, listAll
	m.events = []clock.Event{{ID: 1, Status: clock.On, At: m.now.UnixMilli(), Name: "x"}}
	m, _ = send(m, press('x'))
	if m, _ = send(m, keyBack); m.confirm != (question{}) || m.cal.list != listAll {
		t.Fatalf("question %v, list %d", m.confirm, m.cal.list)
	}
}

// Зажатая клавиша действия срабатывает один раз, стрелки — повторяются.
func TestHeldKeys(t *testing.T) {
	m := testWindow(80, 20)
	m.scr = scrStopwatch
	m.watches = []clock.Stopwatch{{ID: 1, Status: clock.Run}, {ID: 2, Status: clock.Run}}
	m.watchSel = 1
	for _, k := range []tea.KeyPressMsg{press('a'), press('f'), keyEnter} {
		if _, cmd := m.update(k); cmd == nil {
			t.Fatalf("%v does nothing", k)
		}
		k.IsRepeat = true
		if _, cmd := m.update(k); cmd != nil {
			t.Fatalf("held %v repeats", k)
		}
	}
	if m, _ = send(m, tea.KeyPressMsg{Code: tea.KeyDown, IsRepeat: true}); m.watchSel != 2 {
		t.Fatal("held arrow does not move")
	}
}

// Имя из иероглифов занимает одну строку списка секундомеров.
func TestWideWatchName(t *testing.T) {
	m := testWindow(80, 20)
	m.watches = []clock.Stopwatch{{ID: 1, Status: clock.Pause, Acc: 1, Name: strings.Repeat("時", 20)}, {ID: 2, Status: clock.Pause, Acc: 1}}
	for _, r := range m.watchList(m.st, 28, 4, 0) {
		if lipgloss.Width(r) != 28 || strings.Contains(r, "\n") {
			t.Fatalf("row %q", ansi.Strip(r))
		}
	}
}

// Стрелками через день, у которого нет полуночи (Чили, 6 сентября 2026):
// события у дней дальше по-прежнему видны.
func TestCalendarMissingMidnight(t *testing.T) {
	loc, err := time.LoadLocation("America/Santiago")
	if err != nil {
		t.Skip("no tzdata")
	}
	m := testWindow(80, 30)
	m.scr = scrCalendar
	m.now = time.Date(2026, 9, 4, 12, 0, 0, 0, loc)
	m.events = []clock.Event{{ID: 1, Status: clock.On, Name: "x", At: time.Date(2026, 9, 8, 9, 0, 0, 0, loc).UnixMilli()}}
	m, _ = send(m, keyEnter)
	for range 4 {
		m, _ = send(m, tea.KeyPressMsg{Code: tea.KeyRight})
	}
	if l := m.dayEvents(); len(l) != 1 || m.cal.day.Day() != 8 {
		t.Fatalf("day %v, events %v", m.cal.day, l)
	}
	// Событие в пропавший час — позже, а не вчера.
	if got := at(time.Date(2026, 9, 6, 0, 0, 0, 0, time.UTC), 0, 30, loc); got.Day() != 6 || got.Hour() != 1 {
		t.Fatalf("0:30 is %v", got)
	}
}

// В день перевода часов отметка события стоит на его часе.
func TestDayStripClockChange(t *testing.T) {
	loc, err := time.LoadLocation("Europe/Kyiv")
	if err != nil {
		t.Skip("no tzdata")
	}
	m := testWindow(80, 20)
	m.now = time.Date(2027, 3, 28, 12, 0, 0, 0, loc)
	l := []clock.Event{{At: time.Date(2027, 3, 28, 18, 0, 0, 0, loc).UnixMilli(), Status: clock.On}}
	row := []rune(ansi.Strip(m.dayStrip(m.st, 52, m.now, l, dayState)[1]))
	if row[1+36] != '▲' || row[1+24] != '┃' || row[1+23] != '━' || row[1+25] == '━' {
		t.Fatalf("row %q", string(row))
	}
}

// Служба старше окна не знает его настройки: списки видны, прежние
// значения остаются, а причина названа.
func TestOldService(t *testing.T) {
	m := testWindow(80, 20)
	m.scr = scrTimer
	m.volume = 45
	unknown := busError(dbus.Error{Name: "org.freedesktop.DBus.Error.UnknownMethod"})
	m, _ = send(m, listsMsg{timers: []clock.Timer{{ID: 1, Status: clock.Wait, Total: 60000, Name: "tea"}}, trouble: unknown})
	s := screenText(m)
	if m.volume != 45 || m.err != "" || !strings.Contains(s, "tea") || !strings.Contains(s, "restart magicos-clockd") {
		t.Fatalf("volume %d, err %q\n%s", m.volume, m.err, s)
	}
}

// Беда службы видна на каждом экране.
func TestTroubleShown(t *testing.T) {
	m := testWindow(80, 24)
	m.trouble = "not saved: no space left on device"
	for s := range nScreens {
		m.scr = s
		if s == scrCalendar {
			m.cal.list = listAll // в самом месяце строк для этого нет
		}
		if !strings.Contains(screenText(m), "not saved") {
			t.Errorf("%s: no trouble\n%s", screenNames[s], screenText(m))
		}
	}
}

// Шины не было или она пропала — окно пробует снова.
func TestReconnect(t *testing.T) {
	m := testWindow(80, 20)
	m, cmd := send(m, connMsg{err: errors.New("no bus")})
	if m.client != nil || m.err == "" || cmd == nil {
		t.Fatalf("client %v, err %q", m.client, m.err)
	}
	// Не живая шина: userbus ищет её сначала в XDG_RUNTIME_DIR.
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path="+t.TempDir()+"/none")
	_, cmd = m.update(retryMsg{})
	if msg, ok := cmd().(connMsg); !ok || msg.err == nil {
		t.Fatal("does not connect again")
	}
	ch := make(chan struct{})
	close(ch)
	if msg, ok := waitChange(ch)().(connMsg); !ok || msg.err == nil {
		t.Fatal("lost bus is not noticed")
	}
}

// Кадры мигания — только когда что-то и правда меняется.
func TestNextPulse(t *testing.T) {
	now := time.UnixMilli(1_800_000_000_130)
	in := func(m model) time.Duration {
		next := m.nextPulse(now)
		if next.IsZero() {
			return 0
		}
		return next.Sub(now)
	}
	m := testWindow(80, 20)
	if d := in(m); d != 0 {
		t.Fatalf("nothing blinks: %v", d)
	}
	m.watches = []clock.Stopwatch{{ID: 1, Status: clock.Run}}
	if d := in(m); d != 370*time.Millisecond {
		t.Fatalf("time screen: %v", d)
	}
	m.scr = scrStopwatch
	if d := in(m); d != 70*time.Millisecond {
		t.Fatalf("tenths: %v", d)
	}
	m.scr, m.watches = scrTimer, nil
	m.timers = []clock.Timer{{ID: 1, Status: clock.Alert}}
	if d := in(m); d != 120*time.Millisecond {
		t.Fatalf("alert: %v", d)
	}
	m.timers = nil
	m.ed = timerEditor(0, 0)
	m.ed.picked = now.Add(-50 * time.Millisecond)
	if d := in(m); d != theme.BlinkOff-50*time.Millisecond {
		t.Fatalf("field just picked: %v", d)
	}
	m.ed.picked = now.Add(-1500 * time.Millisecond)
	if d := in(m); d != theme.BlinkPeriod/2 {
		t.Fatalf("field: %v", d)
	}
}

// Готовый кадр — тот же, что собранный заново, а отменённая заявка на
// мигание ничего не рисует.
func TestFrameCached(t *testing.T) {
	m := testWindow(80, 20)
	m, _ = send(m, press('2'))
	if fresh, _ := m.render(); !m.drawn || m.frame != fresh {
		t.Fatal("stale frame")
	}
	if m, cmd := m.update(pulseMsg{gen: m.pulseGen - 1}); cmd != nil || m.(model).pulseGen != 0 {
		t.Fatal("cancelled pulse worked")
	}
}
