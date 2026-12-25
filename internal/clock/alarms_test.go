package clock

import (
	"testing"
	"time"
)

func alarmStatus(t *testing.T, s *Store, id uint32) Alarm {
	t.Helper()
	for _, a := range s.ListAlarms() {
		if a.ID == id {
			return a
		}
	}
	t.Fatalf("alarm %d not found", id)
	return Alarm{}
}

// Часы в тестах стоят на 23.11.2026 12:00 (fakeStore).
func TestAlarmTodayOrTomorrow(t *testing.T) {
	s, now, _ := fakeStore(t)
	later, _ := s.AddAlarm(12, 30, 0) // сегодня ещё будет
	passed, _ := s.AddAlarm(7, 0, 0)  // сегодня уже прошло — завтра
	exact, _ := s.AddAlarm(12, 0, 0)  // ровно сейчас — тоже завтра
	day := now.Truncate(24 * time.Hour)
	for _, c := range []struct {
		id   uint32
		want time.Time
	}{
		{later, day.Add(12*time.Hour + 30*time.Minute)},
		{passed, day.Add(24*time.Hour + 7*time.Hour)},
		{exact, day.Add(24*time.Hour + 12*time.Hour)},
	} {
		a := alarmStatus(t, s, c.id)
		if a.Status != On || a.At != c.want.UnixMilli() {
			t.Errorf("alarm %d: %+v, want at %v", c.id, a, c.want)
		}
	}
}

func TestAlarmRingsAndOff(t *testing.T) {
	s, now, changes := fakeStore(t)
	id, _ := s.AddAlarm(12, 1, 0)
	*now = now.Add(59 * time.Second)
	s.Check()
	if a := alarmStatus(t, s, id); a.Status != On {
		t.Fatalf("too early: %+v", a)
	}
	before := *changes
	*now = now.Add(time.Second) // 12:01:00
	s.Check()
	if a := alarmStatus(t, s, id); a.Status != Ringing || a.At != 0 {
		t.Fatalf("should ring: %+v", a)
	}
	if *changes != before+1 {
		t.Fatalf("no Changed on ring")
	}
	// Будильник одноразовый: погасили — выключен, сам больше не сработает.
	must(t, s.AlarmOff(id))
	*now = now.Add(24 * time.Hour)
	s.Check()
	if a := alarmStatus(t, s, id); a.Status != Off {
		t.Fatalf("after off: %+v", a)
	}
	// Включили снова — ближайшее 12:01, то есть завтра.
	must(t, s.AlarmOn(id))
	want := time.Date(2026, 11, 25, 12, 1, 0, 0, time.UTC)
	if a := alarmStatus(t, s, id); a.Status != On || a.At != want.UnixMilli() {
		t.Fatalf("on again: %+v", a)
	}
}

// После сна компьютера проспанный будильник срабатывает при первой проверке.
func TestAlarmAfterSleep(t *testing.T) {
	s, now, _ := fakeStore(t)
	id, _ := s.AddAlarm(7, 0, 0)   // завтра в 7:00
	*now = now.Add(30 * time.Hour) // проснулись послезавтра в 18:00
	s.Check()
	if a := alarmStatus(t, s, id); a.Status != Ringing {
		t.Fatalf("after sleep: %+v", a)
	}
}

func TestAlarmEditRenameRemove(t *testing.T) {
	s, _, _ := fakeStore(t)
	id, _ := s.AddAlarm(7, 0, 0)
	must(t, s.AlarmOff(id))
	must(t, s.SetAlarm(id, 13, 15, 0)) // правка включает
	if a := alarmStatus(t, s, id); a.Status != On || a.Hour != 13 || a.Minute != 15 {
		t.Fatalf("after set: %+v", a)
	}
	must(t, s.RenameAlarm(id, "  подъём  "))
	if a := alarmStatus(t, s, id); a.Name != "подъём" {
		t.Fatalf("name = %q", a.Name)
	}
	for _, bad := range [][2]int{{24, 0}, {0, 60}, {-1, 0}} {
		if _, err := s.AddAlarm(bad[0], bad[1], 0); err != ErrBadTime {
			t.Errorf("add %v: %v", bad, err)
		}
	}
	// У будильников свои номера: таймер с тем же номером — не помеха.
	tid, _ := s.Add(time.Minute)
	if tid != id {
		t.Fatalf("ids: timer %d, alarm %d", tid, id)
	}
	must(t, s.RemoveAlarm(id))
	if len(s.ListAlarms()) != 0 || len(s.List()) != 1 {
		t.Fatalf("remove alarm touched timers")
	}
	if err := s.AlarmOn(id); err != ErrNotFound {
		t.Fatalf("on removed: %v", err)
	}
}

// Проверка назначается ровно на ближайший срок, а когда ждать нечего —
// ни на какой.
func TestAlarmSchedulesCheck(t *testing.T) {
	s, _, _ := fakeStore(t)
	var planned time.Time
	s.plan = func(at time.Time) { planned = at }
	id, _ := s.AddAlarm(7, 0, 0)
	if want := time.Date(2026, 11, 24, 7, 0, 0, 0, time.UTC); !planned.Equal(want) {
		t.Fatalf("check at %v, want %v", planned, want)
	}
	must(t, s.AlarmOff(id))
	if !planned.IsZero() {
		t.Fatalf("nothing to wait for, but check at %v", planned)
	}
}

// Будильник по дням, который не погасили, звонит и на следующий день: и
// сам, и после перезапуска службы.
func TestAlarmRepeatsUnstopped(t *testing.T) {
	s, now, _ := fakeStore(t)
	id, _ := s.AddAlarm(12, 1, AllDays)
	*now = now.Add(time.Minute)
	s.Check()
	_, first := s.Signal()
	tomorrow := time.Date(2026, 11, 24, 12, 1, 0, 0, time.UTC)
	if a := alarmStatus(t, s, id); a.Status != Ringing || a.At != tomorrow.UnixMilli() {
		t.Fatalf("ringing: %+v", a)
	}
	s.Check() // в тот же день второй раз не звонит
	if _, n := s.Signal(); n != first {
		t.Fatal("rang twice")
	}
	r := restored(t, s, tomorrow)
	r.Check()
	if _, n := r.Signal(); n != 2 { // непогашенное после старта и новый звонок
		t.Fatalf("restored: fired %d", n)
	}
	*now = tomorrow
	s.Check()
	if _, n := s.Signal(); n != first+1 {
		t.Fatal("silent the next day")
	}
	// Проспал неделю — звонок один, следующий — завтра.
	*now = tomorrow.AddDate(0, 0, 7).Add(time.Hour)
	s.Check()
	if a := alarmStatus(t, s, id); a.At != tomorrow.AddDate(0, 0, 8).UnixMilli() {
		t.Fatalf("after a week: %+v", a)
	}
}

// Прежние версии не хранили срок у звенящего: он назначается заново.
func TestRestoreOldRinging(t *testing.T) {
	r, _, _ := fakeStore(t)
	r.Restore(State{Version: 2, Alarms: []Alarm{{ID: 1, Status: Ringing, Hour: 7, Days: AllDays}, {ID: 2, Status: Ringing, Hour: 7}}})
	if a := alarmStatus(t, r, 1); a.Status != Ringing || a.At != time.Date(2026, 11, 24, 7, 0, 0, 0, time.UTC).UnixMilli() {
		t.Fatalf("daily: %+v", a)
	}
	if a := alarmStatus(t, r, 2); a.Status != Ringing || a.At != 0 {
		t.Fatalf("one-shot: %+v", a)
	}
}

// Часы врали на год вперёд и поправились — будильник не ждёт следующего
// года, а таймер — дольше своего времени.
func TestClockSetBack(t *testing.T) {
	s, now, _ := fakeStore(t)
	right := *now
	*now = now.AddDate(1, 0, 0)
	id, _ := s.AddAlarm(13, 0, 0)
	tid, _ := s.Add(time.Minute)
	must(t, s.Start(tid))
	*now = right
	s.Check()
	if a := alarmStatus(t, s, id); a.At != right.Add(time.Hour).UnixMilli() {
		t.Fatalf("alarm: %+v", a)
	}
	if x := status(t, s, tid); x.Left != 60_000 {
		t.Fatalf("timer: %+v", x)
	}
	// Подвели на две секунды сразу после звонка — второй раз не звонит.
	daily, _ := s.AddAlarm(12, 30, AllDays)
	*now = right.Add(30 * time.Minute)
	s.Check()
	must(t, s.AlarmStop(daily))
	*now = now.Add(-2 * time.Second)
	s.Check()
	if a := alarmStatus(t, s, daily); a.At != right.Add(24*time.Hour+30*time.Minute).UnixMilli() {
		t.Fatalf("daily: %+v", a)
	}
}

// Переехали: будильник на 7:00 звонит в 7:00 по новому поясу — и на ходу,
// и после перезапуска службы.
func TestAlarmFollowsZone(t *testing.T) {
	kyiv, ny := zone(t, "Europe/Kyiv"), zone(t, "America/New_York")
	s, now, _ := fakeStore(t)
	*now = time.Date(2026, 11, 23, 22, 0, 0, 0, kyiv)
	id, _ := s.AddAlarm(7, 0, 0)
	saved := s.State()
	*now = now.In(ny)
	want := time.Date(2026, 11, 24, 7, 0, 0, 0, ny).UnixMilli()
	s.Check()
	if a := alarmStatus(t, s, id); a.At != want {
		t.Fatalf("live: %v", time.UnixMilli(a.At).In(ny))
	}
	r, rnow, _ := fakeStore(t)
	*rnow = *now
	r.Restore(saved)
	if a := alarmStatus(t, r, id); a.At != want {
		t.Fatalf("restored: %v", time.UnixMilli(a.At).In(ny))
	}
}

func zone(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Skip("no tzdata")
	}
	return loc
}

// Будит компьютер ближайшее из будильников и таймеров, но не событие.
func TestNextWake(t *testing.T) {
	s, now, _ := fakeStore(t)
	if _, err := s.AddEvent(now.Add(time.Minute), "x"); err != nil || !s.NextWake().IsZero() {
		t.Fatal("an event wakes the computer")
	}
	s.AddAlarm(12, 30, 0)
	if want := now.Add(30 * time.Minute); !s.NextWake().Equal(want) {
		t.Fatalf("alarm: %v", s.NextWake())
	}
	id, _ := s.Add(time.Minute)
	must(t, s.Start(id))
	if want := now.Add(time.Minute); !s.NextWake().Equal(want) {
		t.Fatalf("timer: %v", s.NextWake())
	}
}

// Дни недели: бит 0 — понедельник.
const (
	mo Days = 1 << iota
	tu
	we
	th
	fr
	sa
	su
)

func TestNextAtDays(t *testing.T) {
	mon := time.Date(2026, 11, 23, 12, 0, 0, 0, time.UTC) // понедельник, 12:00
	at := func(day, h, m int) time.Time { return time.Date(2026, 11, day, h, m, 0, 0, time.UTC) }
	for _, c := range []struct {
		name string
		h, m int
		days Days
		want time.Time
	}{
		{"без дней, сегодня ещё будет", 13, 0, 0, at(23, 13, 0)},
		{"будни, сегодня ещё будет", 13, 0, mo | tu | we | th | fr, at(23, 13, 0)},
		{"будни, сегодня прошло — вторник", 7, 0, mo | tu | we | th | fr, at(24, 7, 0)},
		{"только пятница", 7, 0, fr, at(27, 7, 0)},
		{"выходные", 9, 0, sa | su, at(28, 9, 0)},
		{"только понедельник, прошло — через неделю", 7, 0, mo, at(30, 7, 0)},
		{"только понедельник, ровно сейчас — через неделю", 12, 0, mo, at(30, 12, 0)},
	} {
		if got := nextAt(mon, c.h, c.m, c.days); !got.Equal(c.want) {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

func TestAlarmStop(t *testing.T) {
	s, now, _ := fakeStore(t)
	once, _ := s.AddAlarm(12, 1, 0)
	daily, _ := s.AddAlarm(12, 1, mo|tu|we|th|fr)
	if err := s.AlarmStop(once); err != ErrState {
		t.Fatalf("stop not ringing: %v", err)
	}
	*now = now.Add(time.Minute)
	s.Check()
	for _, id := range []uint32{once, daily} {
		if a := alarmStatus(t, s, id); a.Status != Ringing {
			t.Fatalf("alarm %d: %+v", id, a)
		}
	}
	must(t, s.AlarmStop(once))
	must(t, s.AlarmStop(daily))
	if a := alarmStatus(t, s, once); a.Status != Off {
		t.Fatalf("one-shot after stop: %+v", a)
	}
	// С повтором — остаётся включённым до завтра, вторника.
	want := time.Date(2026, 11, 24, 12, 1, 0, 0, time.UTC)
	if a := alarmStatus(t, s, daily); a.Status != On || a.At != want.UnixMilli() || a.Days != mo|tu|we|th|fr {
		t.Fatalf("repeating after stop: %+v", a)
	}
	// Выключить можно и повторяющийся.
	must(t, s.AlarmOff(daily))
	if a := alarmStatus(t, s, daily); a.Status != Off {
		t.Fatalf("repeating off: %+v", a)
	}
	if _, err := s.AddAlarm(7, 0, AllDays+1); err != ErrBadTime {
		t.Fatalf("bad days: %v", err)
	}
}

// Часа, который пропал при переводе часов, нет: звонит позже, а не раньше.
func TestNextAtMissingHour(t *testing.T) {
	for _, c := range []struct {
		zone    string
		y, d    int
		mo      time.Month
		h, m    int
		wantH   int
		wantMin int
	}{
		{"Europe/Kyiv", 2027, 28, time.March, 3, 30, 4, 30},
		{"America/New_York", 2027, 14, time.March, 2, 30, 3, 30},
		{"America/Santiago", 2027, 5, time.September, 0, 30, 1, 30}, // полночь
	} {
		loc := zone(t, c.zone)
		now := time.Date(c.y, c.mo, c.d-1, 12, 0, 0, 0, loc)
		want := time.Date(c.y, c.mo, c.d, c.wantH, c.wantMin, 0, 0, loc)
		if got := nextAt(now, c.h, c.m, 0); !got.Equal(want) {
			t.Errorf("%s: %v, want %v", c.zone, got, want)
		}
	}
}
