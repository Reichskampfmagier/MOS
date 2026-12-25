package clock

import (
	"errors"
	"os"
	"time"

	"golang.org/x/sys/unix"
)

// waker — будильник для самой службы: таймер ядра по настенным часам
// (timerfd). Обычный таймер Go во сне компьютера стоит, поэтому раньше
// служба просыпалась каждую секунду и сверялась с часами. Этот срабатывает
// сам: в назначенный момент, сразу после сна и когда часы перевели.
type waker struct {
	f    *os.File
	ring func()
}

// newWaker — будильник, который зовёт ring (из своей горутины).
func newWaker(ring func()) (*waker, error) {
	fd, err := unix.TimerfdCreate(unix.CLOCK_REALTIME, unix.TFD_CLOEXEC|unix.TFD_NONBLOCK)
	if err != nil {
		return nil, os.NewSyscallError("timerfd_create", err)
	}
	w := &waker{f: os.NewFile(uintptr(fd), "timerfd"), ring: ring}
	go w.loop()
	return w, nil
}

func (w *waker) loop() {
	buf := make([]byte, 8)
	for {
		_, err := w.f.Read(buf)
		switch {
		case errors.Is(err, os.ErrClosed):
			return
		case err != nil && !errors.Is(err, unix.ECANCELED): // ECANCELED — часы перевели
			time.Sleep(time.Second) // такого не бывает, но крутиться без передышки нельзя
		}
		w.ring()
	}
}

// set — сработать в момент at (прошедший — сразу); нулевой — не срабатывать.
func (w *waker) set(at time.Time) {
	var spec unix.ItimerSpec
	if !at.IsZero() {
		spec.Value = unix.Timespec{Sec: at.Unix(), Nsec: int64(at.Nanosecond())}
		if spec.Value.Sec < 0 || spec.Value.Nano() == 0 {
			spec.Value = unix.Timespec{Nsec: 1} // ноль для ядра — «выключить»
		}
	}
	c, err := w.f.SyscallConn()
	if err != nil {
		return
	}
	c.Control(func(fd uintptr) {
		err = unix.TimerfdSettime(int(fd), unix.TFD_TIMER_ABSTIME|unix.TFD_TIMER_CANCEL_ON_SET, &spec, nil)
	})
	if errors.Is(err, unix.ECANCELED) {
		go w.ring() // часы перевели только что: срок посчитан по старым
	}
}
