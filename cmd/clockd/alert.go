package main

import (
	"fmt"
	"os"
	"os/exec"
	"sync"

	"github.com/godbus/dbus/v5"
)

// Когда что-нибудь срабатывает, служба включает сигнал на RingFor и зовёт
// окно часов: magicos-clock --show — открыть его, достать из scratchpad sway,
// где его спрятал win+w, или перенести на рабочий стол, где фокус. Окно
// одно: оно открывается через systemd (WindowUnit) и само видит
// сработавшее по сигналу Changed. Не вышло вызвать — просим systemd
// открыть окно напрямую.

// WindowUnit — единица systemd с окном часов.
const WindowUnit = "magicos-clock.service"

// systemd — имя systemd пользователя на шине.
const systemd = "org.freedesktop.systemd1"

// alerter зовёт человека, когда сработало новое.
type alerter struct {
	signal func() (ringing int, fired uint64) // clock.Store.Signal
	snd    *player
	show   func() // показать окно часов

	mu   sync.Mutex
	seen uint64 // про какое срабатывание уже позвали
}

// Update — что-то изменилось. Сработало новое — сигнал и окно (даже если
// окно закрыли, оно откроется снова). Гасить нечего — сигнал смолкает.
func (a *alerter) Update() {
	a.mu.Lock() // состояние и ответ на него — вместе: старое «тихо» не должно заглушить новое
	defer a.mu.Unlock()
	n, fired := a.signal()
	if fired > a.seen {
		a.seen = fired
		if n > 0 {
			a.snd.Alarm()
			go a.show()
		}
	}
	if n == 0 {
		a.snd.Silence()
	}
}

// ShowCmd — команда, которая зовёт окно часов.
var ShowCmd = []string{"magicos-clock", "--show"}

// showWindow — позвать окно часов.
func showWindow(conn *dbus.Conn) {
	if exec.Command(ShowCmd[0], ShowCmd[1:]...).Run() == nil {
		return
	}
	sd := conn.Object(systemd, "/org/freedesktop/systemd1")
	// Если прошлые попытки исчерпали перезапуски (графическая сессия долго
	// не поднималась), systemd больше не запустит единицу, пока не сбросить.
	sd.Call(systemd+".Manager.ResetFailedUnit", 0, WindowUnit)
	if err := sd.Call(systemd+".Manager.StartUnit", 0, WindowUnit, "replace").Err; err != nil {
		fmt.Fprintln(os.Stderr, "clockd: clock window:", err)
	}
}
