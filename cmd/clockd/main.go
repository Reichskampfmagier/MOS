// clockd — служба таймеров, будильников, секундомеров и событий календаря
// MOS. Всё живёт здесь, окно
// clock только рисует. Будильник срабатывает и при закрытом окне. Служба сидит на сессионной шине D-Bus под именем
// org.mos.Clock; запускает её systemd при входе в систему или при первом обращении окна. Всё состояние она
// записывает в файл после каждого изменения и читает при старте (state.go). Ради будильника и таймера спящий
// компьютер будит systemd (wake.go).
package main

import (
	"errors"
	"fmt"
	"os"
	"os/signal"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/godbus/dbus/v5/introspect"

	"mos/internal/clock"
)

// server — методы, которые видны на шине.
type server struct {
	s   *clock.Store
	snd *player
	bad *trouble
}

// Trouble — что у службы не так; пустая строка — всё в порядке.
func (v server) Trouble() (string, *dbus.Error) { return v.bad.String(), nil }

func (v server) Volume() (int32, *dbus.Error) { return int32(v.s.Volume()), nil }

// SetVolume — новая громкость сигнала. Звучащий сигнал сразу берёт её.
func (v server) SetVolume(p int32) *dbus.Error {
	if err := v.s.SetVolume(int(p)); err != nil {
		return busErr(err)
	}
	v.snd.Restart()
	return nil
}

// PreviewVolume — коротко сыграть сигнал с громкостью p, не сохраняя её.
func (v server) PreviewVolume(p int32) *dbus.Error {
	if p < 0 || p > 100 {
		return busErr(clock.ErrBadVolume)
	}
	v.snd.Preview(int(p))
	return nil
}

// Sleep — время сна: показывать ли, подъём и отбой (минуты от полуночи).
func (v server) Sleep() (bool, int32, int32, *dbus.Error) {
	x := v.s.Sleep()
	return x.On, x.Wake, x.Bed, nil
}

// SetSleep — новое время сна.
func (v server) SetSleep(on bool, wake, bed int32) *dbus.Error {
	return busErr(v.s.SetSleep(clock.Sleep{On: on, Wake: wake, Bed: bed}))
}

// Daylight — показывать ли световой день.
func (v server) Daylight() (bool, *dbus.Error) { return v.s.Daylight(), nil }

// SetDaylight — показывать ли световой день.
func (v server) SetDaylight(on bool) *dbus.Error {
	v.s.SetDaylight(on)
	return nil
}

// Compact — открывать ли окно в компактном режиме.
func (v server) Compact() (bool, *dbus.Error) { return v.s.Compact(), nil }

// SetCompact — открывать ли окно в компактном режиме.
func (v server) SetCompact(on bool) *dbus.Error {
	v.s.SetCompact(on)
	return nil
}

func (v server) List() ([]clock.Timer, *dbus.Error) { return v.s.List(), nil }

func (v server) Add(totalMs int64) (uint32, *dbus.Error) {
	id, err := v.s.Add(ms(totalMs))
	return id, busErr(err)
}

func (v server) Set(id uint32, totalMs int64) *dbus.Error {
	return busErr(v.s.Set(id, ms(totalMs)))
}

func (v server) Rename(id uint32, name string) *dbus.Error {
	return busErr(v.s.Rename(id, name))
}

func (v server) Start(id uint32) *dbus.Error  { return busErr(v.s.Start(id)) }
func (v server) Pause(id uint32) *dbus.Error  { return busErr(v.s.Pause(id)) }
func (v server) Reset(id uint32) *dbus.Error  { return busErr(v.s.Reset(id)) }
func (v server) Remove(id uint32) *dbus.Error { return busErr(v.s.Remove(id)) }

func (v server) ListAlarms() ([]clock.Alarm, *dbus.Error) { return v.s.ListAlarms(), nil }

func (v server) AddAlarm(hour, minute int32, days clock.Days) (uint32, *dbus.Error) {
	id, err := v.s.AddAlarm(int(hour), int(minute), days)
	return id, busErr(err)
}

func (v server) SetAlarm(id uint32, hour, minute int32, days clock.Days) *dbus.Error {
	return busErr(v.s.SetAlarm(id, int(hour), int(minute), days))
}

func (v server) RenameAlarm(id uint32, name string) *dbus.Error {
	return busErr(v.s.RenameAlarm(id, name))
}

func (v server) AlarmOn(id uint32) *dbus.Error     { return busErr(v.s.AlarmOn(id)) }
func (v server) AlarmOff(id uint32) *dbus.Error    { return busErr(v.s.AlarmOff(id)) }
func (v server) AlarmStop(id uint32) *dbus.Error   { return busErr(v.s.AlarmStop(id)) }
func (v server) RemoveAlarm(id uint32) *dbus.Error { return busErr(v.s.RemoveAlarm(id)) }

func (v server) ListStopwatches() ([]clock.Stopwatch, *dbus.Error) {
	return v.s.ListStopwatches(), nil
}

func (v server) AddStopwatch() (uint32, *dbus.Error) { return v.s.AddStopwatch(), nil }

func (v server) RenameStopwatch(id uint32, name string) *dbus.Error {
	return busErr(v.s.RenameStopwatch(id, name))
}

func (v server) StopwatchStart(id uint32) *dbus.Error  { return busErr(v.s.StopwatchStart(id)) }
func (v server) StopwatchPause(id uint32) *dbus.Error  { return busErr(v.s.StopwatchPause(id)) }
func (v server) StopwatchReset(id uint32) *dbus.Error  { return busErr(v.s.StopwatchReset(id)) }
func (v server) StopwatchLap(id uint32) *dbus.Error    { return busErr(v.s.StopwatchLap(id)) }
func (v server) RemoveStopwatch(id uint32) *dbus.Error { return busErr(v.s.RemoveStopwatch(id)) }

func (v server) MoveTimer(id uint32, d int32) *dbus.Error {
	return busErr(v.s.MoveTimer(id, int(d)))
}

func (v server) MoveAlarm(id uint32, d int32) *dbus.Error {
	return busErr(v.s.MoveAlarm(id, int(d)))
}

func (v server) MoveStopwatch(id uint32, d int32) *dbus.Error {
	return busErr(v.s.MoveStopwatch(id, int(d)))
}

func (v server) ListEvents() ([]clock.Event, *dbus.Error) { return v.s.ListEvents(), nil }

func (v server) AddEvent(atMs int64, name string) (uint32, *dbus.Error) {
	id, err := v.s.AddEvent(time.UnixMilli(atMs), name)
	return id, busErr(err)
}

func (v server) SetEvent(id uint32, atMs int64) *dbus.Error {
	return busErr(v.s.SetEvent(id, time.UnixMilli(atMs)))
}

func (v server) RenameEvent(id uint32, name string) *dbus.Error {
	return busErr(v.s.RenameEvent(id, name))
}

func (v server) EventSeen(id uint32) *dbus.Error   { return busErr(v.s.EventSeen(id)) }
func (v server) RemoveEvent(id uint32) *dbus.Error { return busErr(v.s.RemoveEvent(id)) }

func ms(n int64) time.Duration { return time.Duration(n) * time.Millisecond }

// busErr переводит ошибку в ошибку D-Bus с понятным именем.
func busErr(err error) *dbus.Error {
	if err == nil {
		return nil
	}
	name := "Failed"
	switch {
	case errors.Is(err, clock.ErrNotFound):
		name = "NotFound"
	case errors.Is(err, clock.ErrBadTotal):
		name = "BadDuration"
	case errors.Is(err, clock.ErrBadTime):
		name = "BadTime"
	case errors.Is(err, clock.ErrState):
		name = "NotPossible"
	case errors.Is(err, clock.ErrNoName):
		name = "NameRequired"
	case errors.Is(err, clock.ErrPast):
		name = "TimePassed"
	case errors.Is(err, clock.ErrBadVolume):
		name = "BadVolume"
	case errors.Is(err, clock.ErrBadSleep):
		name = "BadSleep"
	}
	return dbus.NewError(clock.Interface+".Error."+name, []any{err.Error()})
}

// SaveRetry — через сколько пробовать снова, если состояние не записалось
// (например, кончилось место).
const SaveRetry = time.Minute

// watchZone зовёт changed, когда в системе сменили часовой пояс
// (systemd-timedated говорит об этом на системной шине).
func watchZone(changed func()) {
	conn, err := dbus.ConnectSystemBus()
	if err == nil {
		err = conn.AddMatchSignal(
			dbus.WithMatchObjectPath("/org/freedesktop/timedate1"),
			dbus.WithMatchInterface("org.freedesktop.DBus.Properties"),
			dbus.WithMatchMember("PropertiesChanged"),
		)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "clockd: time zone changes:", err)
		return
	}
	sigs := make(chan *dbus.Signal, 4)
	conn.Signal(sigs)
	for range sigs {
		changed()
	}
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "clockd:", err)
		os.Exit(1)
	}
}

func run() error {
	conn, err := clock.ConnectBus()
	if err != nil {
		return err
	}
	defer conn.Close()

	path, err := statePath()
	if err != nil {
		return err
	}
	saved, damage, err := load(path)
	if err != nil {
		return err
	}

	// После каждого изменения — сигнал окнам и запись в файл. Пишет одна
	// горутина: пока она пишет, новые изменения копятся в одно, и следом
	// записывается уже самое свежее состояние.
	// Сработало новое — звучит сигнал и открывается окно часов, но только
	// когда имя на шине наше (live), чтобы вторая копия службы не звенела.
	dirty := make(chan struct{}, 1)
	var live atomic.Bool
	var store *clock.Store
	snd := &player{volume: func() int { return store.Volume() }}
	if snd.file, err = soundFile(); err != nil {
		fmt.Fprintln(os.Stderr, "clockd: no sound:", err)
	}
	defer snd.Stop()
	emit := func() { conn.Emit(clock.ObjectPath, clock.Interface+"."+clock.Changed) }
	bad := &trouble{changed: emit, tell: tellTrouble}
	alert := &alerter{signal: func() (int, uint64) { return store.Signal() }, snd: snd, show: func() { showWindow(conn) }}
	wake := newSleeper(conn, func() time.Time { return store.NextWake() }, func(err error) {
		text := ""
		if err != nil {
			text = "can't wake the computer from sleep"
		}
		bad.set(&bad.wake, text)
	})
	store = clock.NewStore(func() {
		emit()
		if live.Load() {
			alert.Update()
			wake.Update()
		}
		select {
		case dirty <- struct{}{}:
		default:
		}
	})
	var saving sync.Mutex // снимок и запись — по одному, иначе старый снимок может лечь поверх нового
	flush := func() error {
		saving.Lock()
		defer saving.Unlock()
		err := save(path, store.State())
		if err != nil {
			fmt.Fprintln(os.Stderr, "clockd: save:", err)
		}
		bad.set(&bad.save, saveTrouble(err))
		return err
	}
	if n := store.Restore(saved); n > 0 {
		damage = errors.Join(damage, fmt.Errorf("%d records make no sense", n))
	}
	srv := server{store, snd, bad}
	if err := conn.Export(srv, clock.ObjectPath, clock.Interface); err != nil {
		return err
	}
	// Описание интерфейса — чтобы busctl и d-spy показывали методы.
	node := &introspect.Node{
		Name: string(clock.ObjectPath),
		Interfaces: []introspect.Interface{
			introspect.IntrospectData,
			{
				Name:    clock.Interface,
				Methods: introspect.Methods(srv),
				Signals: []introspect.Signal{{Name: clock.Changed}},
			},
		},
	}
	if err := conn.Export(introspect.NewIntrospectable(node), clock.ObjectPath, "org.freedesktop.DBus.Introspectable"); err != nil {
		return err
	}

	reply, err := conn.RequestName(clock.BusName, dbus.NameFlagDoNotQueue)
	if err != nil {
		return err
	}
	if reply != dbus.RequestNameReplyPrimaryOwner {
		return errors.New("already running")
	}

	// Трогать файл — только когда имя наше: вторая копия службы не должна
	// затереть состояние первой.
	if damage != nil {
		name, err := setAside(path)
		if err != nil {
			return fmt.Errorf("%w; %w", damage, err)
		}
		fmt.Fprintf(os.Stderr, "clockd: %s: %v; saved as %s\n", path, damage, name)
		bad.set(&bad.damaged, "state was damaged, saved as "+name)
	}
	go func() {
		var retry <-chan time.Time
		for {
			select {
			case <-dirty:
			case <-retry:
			}
			retry = nil
			if flush() != nil {
				retry = time.After(SaveRetry)
			}
		}
	}()
	go wake.run()
	live.Store(true)
	if err := store.Run(); err != nil { // просроченное сработает сразу
		return err
	}
	// Сработавшее до старта или пока службы не было.
	alert.Update()
	wake.Update()
	go watchZone(store.Check)

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop
	flush() // на случай, если служба остановлена посреди записи
	return nil
}
