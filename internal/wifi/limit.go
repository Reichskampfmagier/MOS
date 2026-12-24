package wifi

import (
	"context"
	"errors"
	"os/exec"
	"time"

	"github.com/godbus/dbus/v5"
)

// Предел времени на всё, что утилита спрашивает у системы. Зависший iwd или
// помощник без него держал бы окно со старыми данными вечно, и ничто не
// говорило бы, что они старые. Тесты подменяют.
var (
	readLimit    = 5 * time.Second  // прочитать
	setLimit     = 10 * time.Second // поменять
	connectLimit = 90 * time.Second // подключиться: с адресом по DHCP — до полминуты и дольше
	helperLimit  = 15 * time.Second // помощник без пароля
	askLimit     = 3 * time.Minute  // помощник, которому нужен пароль системы: его ещё вводят
	retryAfter   = 5 * time.Second  // через сколько снова спросить iwd, если он не ответил
)

var errTimeout = errors.New("timeout")

// call — вызов D-Bus не дольше limit. Не ответили — ошибка
// context.DeadlineExceeded (isTimeout).
func call(conn *dbus.Conn, dest string, path dbus.ObjectPath, limit time.Duration, method string, flags dbus.Flags, args ...any) *dbus.Call {
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	return conn.Object(dest, path).CallWithContext(ctx, method, flags, args...)
}

func isTimeout(err error) bool { return errors.Is(err, context.DeadlineExceeded) }

// iwd — вызов к iwd. Не ответил вовремя — снимок тоже перечитывается: он
// покажет «iwd is not responding» вместо устаревшего состояния.
func (w *watcher) iwd(path dbus.ObjectPath, limit time.Duration, method string, args ...any) *dbus.Call {
	c := call(w.conn, iwdName, path, limit, method, dbus.FlagNoAutoStart, args...)
	if isTimeout(c.Err) {
		w.poke()
	}
	return c
}

// setProp меняет свойство объекта iwd.
func (w *watcher) setProp(path dbus.ObjectPath, iface, name string, v any) error {
	return w.iwd(path, setLimit, "org.freedesktop.DBus.Properties.Set", iface, name, dbus.MakeVariant(v)).Err
}

// runHelper запускает помощника и ждёт его не дольше limit. Помощник под
// pkexec — уже root, и убить его может не выйти: тогда его просто больше не
// ждут. После errTimeout вывод c трогать нельзя — он ещё пишется.
func runHelper(c *exec.Cmd, limit time.Duration) error {
	if err := c.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- c.Wait() }()
	t := time.NewTimer(limit)
	defer t.Stop()
	select {
	case err := <-done:
		return err
	case <-t.C:
		c.Process.Kill()
		return errTimeout
	}
}
