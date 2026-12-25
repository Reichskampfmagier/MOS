package main

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"

	"magicos/internal/power"
)

// Сторож автосна: считает сессии людей и, когда никого нет
// power.AutosleepAfter, усыпляет компьютер. Решает power.IdleWatch, здесь —
// только logind. О входе и выходе logind сообщает сам; раз в секунду сторож
// проверяет, только пока идёт отсчёт, — его показывает экран входа.

const (
	login1Name = "org.freedesktop.login1"
	login1Path = dbus.ObjectPath("/org/freedesktop/login1")
	ifLogin1   = login1Name + ".Manager"
	ifSession  = login1Name + ".Session"
)

// Как часто проверять сессии: пока идёт отсчёт и пока кто-то в системе (на
// случай, если сессия закрывается без сигнала).
const (
	countEvery = time.Second
	checkEvery = 10 * time.Second
)

// pause — через сколько проверить снова.
func pause(w *power.IdleWatch, now time.Time) time.Duration {
	if _, counting := w.Left(now); counting {
		return countEvery
	}
	return checkEvery
}

// errNoBus — системная шина пропала: без неё сторож слеп. systemd запустит
// его снова (Restart=on-failure).
var errNoBus = errors.New("system bus is gone")

func watch(once bool) error {
	conn, err := dbus.ConnectSystemBus()
	if err != nil {
		return err
	}
	defer conn.Close()
	return watchBus(conn, once, power.AutosleepStatusPath)
}

// watchBus — сторож на шине conn; отсчёт пишет в файл status.
func watchBus(conn *dbus.Conn, once bool, status string) error {
	// Пробуждение — сигнал PrepareForSleep(false).
	for _, member := range []string{"PrepareForSleep", "SessionNew", "SessionRemoved"} {
		if err := conn.AddMatchSignal(dbus.WithMatchInterface(ifLogin1), dbus.WithMatchObjectPath(login1Path),
			dbus.WithMatchMember(member)); err != nil {
			return err
		}
	}
	sig := make(chan *dbus.Signal, 16)
	conn.Signal(sig)

	w := power.IdleWatch{Once: once, After: power.AutosleepAfter}
	warned := false // ошибку записи отсчёта — один раз
	check := func() power.Verdict {
		n, err := people(conn)
		if err != nil {
			fmt.Fprintln(os.Stderr, "power-conf: sessions:", err)
			return power.Wait // logind перезапускается — проверим в следующий раз
		}
		now, held := time.Now(), inhibited(conn)
		v := w.Check(now, n, held)
		// Отсчёт для экрана входа; не вышло — автосон всё равно работает.
		if err := power.WriteAutosleepStatus(status, power.NewAutosleepStatus(now, &w, held)); err != nil && !warned {
			fmt.Fprintln(os.Stderr, "power-conf: status:", err)
			warned = true
		}
		return v
	}
	next := time.NewTimer(0)
	defer next.Stop()
	for {
		v := power.Wait
		select {
		case s, ok := <-sig:
			if !ok {
				return errNoBus
			}
			if s.Name != ifLogin1+".PrepareForSleep" {
				v = check()
			} else if len(s.Body) == 1 && s.Body[0] == false {
				v = w.Resumed(time.Now())
			}
		case <-next.C:
			v = check()
		}
		switch v {
		case power.SleepNow:
			if err := suspend(conn); err != nil {
				fmt.Fprintln(os.Stderr, "power-conf: suspend:", err)
				w.Failed()
			}
		case power.WatchDone:
			return nil
		}
		next.Reset(pause(&w, time.Now()))
	}
}

// suspend — усыпить компьютер через logind.
func suspend(conn *dbus.Conn) error {
	return conn.Object(login1Name, login1Path).Call(ifLogin1+".Suspend", 0, false).Err
}

// inhibited — сон сейчас запрещён: кто-то держит блокировку сна или
// простоя (например, pacman во время обновления перед выключением). root
// logind пропустил бы мимо блокировок, поэтому проверяем сами.
func inhibited(conn *dbus.Conn) bool {
	v, err := conn.Object(login1Name, login1Path).GetProperty(ifLogin1 + ".BlockInhibited")
	if err != nil {
		return true // не знаем — не усыпляем
	}
	s, _ := v.Value().(string)
	return blocksSleep(s)
}

// blocksSleep — среди блокировок («shutdown:sleep:idle») есть сон или простой.
func blocksSleep(what string) bool {
	for _, w := range strings.Split(what, ":") {
		if w == "sleep" || w == "idle" {
			return true
		}
	}
	return false
}

// people — сколько открыто сессий людей, не закрывающихся.
func people(conn *dbus.Conn) (int, error) {
	var list []struct {
		ID   string
		UID  uint32
		User string
		Seat string
		Path dbus.ObjectPath
	}
	if err := conn.Object(login1Name, login1Path).Call(ifLogin1+".ListSessions", 0).Store(&list); err != nil {
		return 0, err
	}
	n := 0
	for _, s := range list {
		ok, err := person(conn, s.Path)
		var de dbus.Error
		if errors.As(err, &de) && de.Name == "org.freedesktop.DBus.Error.UnknownObject" {
			continue // сессия успела закрыться
		}
		if err != nil {
			return 0, err // не знаем — не усыпляем
		}
		if ok {
			n++
		}
	}
	return n, nil
}

// person — сессия человека: класс user или его разновидность (у root —
// user-early, бывают user-light и user-incomplete), не в состоянии closing.
func person(conn *dbus.Conn, path dbus.ObjectPath) (bool, error) {
	obj := conn.Object(login1Name, path)
	class, err := obj.GetProperty(ifSession + ".Class")
	if err != nil {
		return false, err
	}
	state, err := obj.GetProperty(ifSession + ".State")
	if err != nil {
		return false, err
	}
	c, _ := class.Value().(string)
	return (c == "user" || strings.HasPrefix(c, "user-")) && state.Value() != "closing", nil
}
