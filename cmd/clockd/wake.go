package main

import (
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/godbus/dbus/v5"
)

// Во сне компьютера служба стоит вместе со всеми программами, поэтому
// ближайший будильник или конец таймера она отдаёт systemd: таймер
// пользователя magicos-clock-wake@<секунды Unix>.timer с WakeSystem=yes
// будит компьютер, а если службы нет — и запускает её. root для этого не
// нужен: право будить (CAP_WAKE_ALARM) systemd пользователя получает от
// pam_systemd. Срок сменился — новый таймер и отмена старого; будить
// незачем — таймеров нет. Звонит всё равно сама служба, в свой срок.

const (
	wakeUnit = "magicos-clock-wake@%d.timer"
	wakeAll  = "magicos-clock-wake@*.timer"
)

// sleeper держит в systemd один таймер — на момент next().
type sleeper struct {
	conn *dbus.Conn // шина, где живёт systemd пользователя
	next func() time.Time
	done func(error) // удалось ли завести таймер
	kick chan struct{}
}

func newSleeper(conn *dbus.Conn, next func() time.Time, done func(error)) *sleeper {
	return &sleeper{
		conn: conn, next: next, done: done, kick: make(chan struct{}, 1),
	}
}

// Update — срок мог смениться.
func (w *sleeper) Update() {
	select {
	case w.kick <- struct{}{}:
	default: // уже попросили
	}
}

func (w *sleeper) run() {
	last, first := "", true
	for range w.kick {
		name := wakeName(w.next(), time.Now())
		if name == last && !first {
			continue
		}
		last, first = name, false
		err := w.apply(name)
		if err != nil {
			fmt.Fprintln(os.Stderr, "clockd: wake from sleep:", err)
		}
		if name == "" {
			err = nil // будить и так незачем
		}
		w.done(err)
	}
}

// wakeName — таймер на момент at; "" — будить незачем: срока нет или он
// уже прошёл.
func wakeName(at, now time.Time) string {
	if at.IsZero() || !at.After(now) {
		return ""
	}
	return fmt.Sprintf(wakeUnit, at.Unix())
}

// apply оставляет в systemd только таймер name (пустое — никакого). Сначала
// новый, потом отмена старых: без срока компьютер не остаётся ни на миг.
func (w *sleeper) apply(name string) error {
	var err error
	if name != "" {
		err = w.start(name)
	}
	names, lerr := w.active()
	if lerr != nil {
		return errors.Join(err, lerr)
	}
	for _, n := range names {
		if n != name {
			err = errors.Join(err, w.call("StopUnit", n, "replace").Err)
		}
	}
	return err
}

// start запускает таймер и ждёт, пока он встанет: отказ (нет права будить,
// нет часов с будильником на плате) виден только по его состоянию.
func (w *sleeper) start(name string) error {
	if err := w.call("StartUnit", name, "replace").Err; err != nil {
		return err
	}
	for range 40 {
		var path dbus.ObjectPath
		if err := w.call("LoadUnit", name).Store(&path); err != nil {
			return err
		}
		v, err := w.conn.Object(systemd, path).GetProperty(systemd + ".Unit.ActiveState")
		if err != nil {
			return err
		}
		switch v.Value() {
		case "active":
			return nil
		case "failed":
			w.call("ResetFailedUnit", name)
			return errors.New(name + " failed")
		}
		time.Sleep(50 * time.Millisecond)
	}
	return errors.New(name + " did not start")
}

// active — таймеры пробуждения, которые сейчас есть в systemd.
func (w *sleeper) active() ([]string, error) {
	var units []struct {
		Name, Description, Load, Active, Sub, Following string
		Path                                            dbus.ObjectPath
		Job                                             uint32
		JobType                                         string
		JobPath                                         dbus.ObjectPath
	}
	if err := w.call("ListUnitsByPatterns", []string{"active"}, []string{wakeAll}).Store(&units); err != nil {
		return nil, err
	}
	names := make([]string, len(units))
	for i, u := range units {
		names[i] = u.Name
	}
	return names, nil
}

func (w *sleeper) call(method string, args ...any) *dbus.Call {
	return w.conn.Object(systemd, "/org/freedesktop/systemd1").Call(systemd+".Manager."+method, 0, args...)
}
