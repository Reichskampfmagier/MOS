package notify

import (
	"context"
	"time"

	"github.com/godbus/dbus/v5"

	"mos/internal/theme"
)

// Flash — уведомление, которое само уходит с экрана через d; возвращается,
// когда его уже не видно. Показать некому — не страшно. Переменная — для
// тестов.
var Flash = func(app, title string, d time.Duration) {
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return
	}
	defer conn.Close()
	const name = "org.freedesktop.Notifications"
	obj := conn.Object(name, "/org/freedesktop/Notifications")
	// Слой завис, а имя на шине держит — не ждать его вечно.
	call := func(method string, args ...any) *dbus.Call {
		ctx, cancel := context.WithTimeout(context.Background(), wait)
		defer cancel()
		return obj.CallWithContext(ctx, name+method, 0, args...)
	}
	var id uint32
	if call(".Notify", app, uint32(0), "", theme.Safe(title), "",
		[]string{}, map[string]dbus.Variant{}, int32(-1)).Store(&id) != nil {
		return
	}
	time.Sleep(d)
	if call(".CloseNotification", id).Err == nil {
		time.Sleep(hiding)
	}
}

// hiding — за сколько закрытое уведомление точно исчезает с экрана.
const hiding = 200 * time.Millisecond

// Shown — уведомления есть кому показать. При входе графический слой
// запускается позже служб.
var Shown = func() bool {
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return false
	}
	defer conn.Close()
	var on bool
	err = conn.BusObject().Call("org.freedesktop.DBus.NameHasOwner", 0, "org.freedesktop.Notifications").Store(&on)
	return err == nil && on
}
