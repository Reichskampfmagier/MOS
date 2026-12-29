package main

import (
	"errors"
	"os/exec"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/godbus/dbus/v5"

	"mos/internal/wifi"
)

// Открытое окно (wifi --window) слушает на шине сеанса: команда bluetooth
// просит его открыть вкладку bluetooth, а не открывает второе окно.
const (
	busName  = "org.mos.Wifi"
	busPath  = dbus.ObjectPath("/org/mos/Wifi")
	busIface = "org.mos.Wifi1"
)

// tabEnv — с какой вкладки начать окну, которое только открывается.
const tabEnv = "MOS_WIFI_TAB"

type window struct{ send func(tea.Msg) }

// ShowBluetooth — открыть вкладку bluetooth.
func (w window) ShowBluetooth() *dbus.Error {
	go w.send(wifi.ShowBluetooth())
	return nil
}

// listen выставляет окно на шину. Не вышло — окно работает и так, только
// команда bluetooth его не переключит.
func listen(conn *dbus.Conn, send func(tea.Msg)) error {
	if err := conn.Export(window{send}, busPath, busIface); err != nil {
		return err
	}
	r, err := conn.RequestName(busName, dbus.NameFlagDoNotQueue)
	if err == nil && r != dbus.RequestNameReplyPrimaryOwner {
		err = errors.New(busName + " is taken")
	}
	return err
}

// showBluetooth просит открытое окно переключиться.
func showBluetooth(conn *dbus.Conn) error {
	call := conn.Object(busName, busPath).Go(busIface+".ShowBluetooth", dbus.FlagNoAutoStart, make(chan *dbus.Call, 1))
	select {
	case c := <-call.Done:
		return c.Err
	case <-time.After(2 * time.Second):
		return errors.New("the window is not responding")
	}
}

// openBluetooth — окно закрыто — открыть на вкладке bluetooth, открыто —
// переключить на неё и показать.
func openBluetooth() error {
	unit := wifi.WindowUnit
	if exec.Command("systemctl", "--user", "is-active", "--quiet", unit).Run() != nil {
		exec.Command("systemctl", "--user", "reset-failed", unit).Run()
		if err := exec.Command("systemctl", "--user", "set-environment", tabEnv+"=bluetooth").Run(); err != nil {
			return err
		}
		defer exec.Command("systemctl", "--user", "unset-environment", tabEnv).Run()
		return exec.Command("systemctl", "--user", "start", unit).Run()
	}
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return err
	}
	defer conn.Close()
	if err := showBluetooth(conn); err != nil {
		return err
	}
	exec.Command("swaymsg", `[app_id="mos-wifi"] focus`).Run() // окно могло быть на другом столе
	return nil
}
