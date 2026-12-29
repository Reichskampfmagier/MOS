package main

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"

	"mos/internal/theme"
)

// Монтирование — через udisks2 по D-Bus. Права проверяет polkit:
// для флешек в локальной сессии пароль обычно не нужен, а если нужен —
// его спросит polkit в момент действия. Своего кода с root нет.

const (
	udisksDest    = "org.freedesktop.UDisks2"
	udisksRoot    = "/org/freedesktop/UDisks2"
	udisksManager = udisksRoot + "/Manager"
	udisksErr     = udisksDest + ".Error."

	ifBlock     = udisksDest + ".Block"
	ifFS        = udisksDest + ".Filesystem"
	ifEncrypted = udisksDest + ".Encrypted"
	ifDrive     = udisksDest + ".Drive"
)

// BusyWait — сколько ждать, пока udev отпустит только что запертый диск.
// Переменная — для тестов.
var BusyWait = 3 * time.Second

var (
	errChanged = errors.New("device changed")
	errMounted = errors.New("still mounted")
)

type noOpts = map[string]dbus.Variant

// resolve находит объект udisks2 для устройства d и проверяет, что это всё
// ещё оно: путь /dev/… мог достаться другой флешке.
func resolve(conn *dbus.Conn, d device) (dbus.BusObject, error) {
	var paths []dbus.ObjectPath
	err := conn.Object(udisksDest, udisksManager).Call(
		udisksDest+".Manager.ResolveDevice", 0,
		map[string]dbus.Variant{"path": dbus.MakeVariant(d.Path)}, noOpts{},
	).Store(&paths)
	if err != nil {
		return nil, err
	}
	if len(paths) == 0 {
		return nil, fmt.Errorf("device not found")
	}
	o := conn.Object(udisksDest, paths[0])
	size, err := o.GetProperty(ifBlock + ".Size")
	if err != nil {
		return nil, err
	}
	uuid, err := o.GetProperty(ifBlock + ".IdUUID")
	if err != nil {
		return nil, err
	}
	n, _ := size.Value().(uint64)
	id, _ := uuid.Value().(string)
	if n != d.Size || (id != "" && str(d.UUID) != "" && id != str(d.UUID)) {
		return nil, errChanged
	}
	return o, nil
}

// withFilesystem находит объект udisks2 для устройства и вызывает на нём fn.
func withFilesystem(d device, fn func(dbus.BusObject) error) error {
	conn, err := dbus.ConnectSystemBus()
	if err != nil {
		return err
	}
	defer conn.Close()
	o, err := resolve(conn, d)
	if err != nil {
		return err
	}
	return fn(o)
}

// mount монтирует устройство и возвращает, куда.
func mount(d device) (string, error) {
	var where string
	err := withFilesystem(d, func(o dbus.BusObject) error {
		return o.Call(ifFS+".Mount", 0, noOpts{}).Store(&where)
	})
	return where, err
}

// unmount отмонтирует устройство отовсюду: одно отмонтирование — одна точка.
func unmount(d device) error {
	return withFilesystem(d, func(o dbus.BusObject) error {
		for i := range d.mounts() {
			err := o.Call(ifFS+".Unmount", 0, noOpts{}).Err
			if i > 0 && isDBus(err, udisksErr+"NotMounted") {
				return nil
			}
			if err != nil {
				return err
			}
		}
		return nil
	})
}

// eject безопасно извлекает несмонтированный диск целиком: запирает открытое
// зашифрованное и отключает питание. После этого флешку можно вынуть. Если
// отключить питание нельзя — просит диск извлечь носитель (так бывает у
// кардридеров). От извлечения занятого диска защищает сам udisks2.
func eject(disk device) error {
	conn, err := dbus.ConnectSystemBus()
	if err != nil {
		return err
	}
	defer conn.Close()

	// Сам накопитель находим до того, как что-то менять: его объект — по
	// модели и серийному номеру, другой флешке он не достанется.
	block, err := resolve(conn, disk)
	if err != nil {
		return err
	}
	v, err := block.GetProperty(ifBlock + ".Drive")
	if err != nil {
		return err
	}
	drivePath, ok := v.Value().(dbus.ObjectPath)
	if !ok || drivePath == "/" {
		return fmt.Errorf("no drive")
	}
	drive := conn.Object(udisksDest, drivePath)

	opened := opened(disk)
	for _, d := range opened {
		o, err := resolve(conn, d)
		if err != nil {
			return err
		}
		if err := patient(func() error { return o.Call(ifEncrypted+".Lock", 0, noOpts{}).Err }); err != nil {
			return err
		}
	}

	method := ".Eject"
	if v, err := drive.GetProperty(ifDrive + ".CanPowerOff"); err == nil {
		if can, _ := v.Value().(bool); can {
			method = ".PowerOff"
		}
	}
	off := func() error { return drive.Call(ifDrive+method, 0, noOpts{}).Err }
	if len(opened) > 0 {
		return patient(off)
	}
	return off()
}

// opened — открытые зашифрованные устройства на диске, вложенные — первыми.
func opened(d device) []device {
	var res []device
	open := false
	for _, c := range d.Children {
		res = append(res, opened(c)...)
		open = open || c.Type == "crypt"
	}
	if open {
		res = append(res, d)
	}
	return res
}

// patient — действие над устройством, которое ещё мгновение может быть занято.
func patient(do func() error) error {
	for deadline := time.Now().Add(BusyWait); ; time.Sleep(100 * time.Millisecond) {
		if err := do(); !isBusy(err) || time.Now().After(deadline) {
			return err
		}
	}
}

func isDBus(err error, name string) bool {
	var de dbus.Error
	return errors.As(err, &de) && de.Name == name
}

// isBusy — устройство кто-то держит. udisks2 говорит это и именем ошибки, и
// только текстом внутри Failed.
func isBusy(err error) bool {
	return isDBus(err, udisksErr+"DeviceBusy") ||
		(isDBus(err, udisksErr+"Failed") && strings.Contains(err.Error(), "busy"))
}

// describe переводит ошибку в состояние строки и короткую подпись.
func describe(err error) (theme.State, string) {
	switch {
	case isBusy(err):
		return theme.Busy, "busy · in use"
	case errors.Is(err, errChanged):
		return theme.Error, "device changed · nothing done"
	case errors.Is(err, errMounted):
		return theme.Error, "still mounted"
	}
	var de dbus.Error
	if errors.As(err, &de) {
		switch strings.TrimPrefix(de.Name, udisksErr) {
		case "NotAuthorized", "NotAuthorizedCanObtain", "NotAuthorizedDismissed":
			return theme.Error, "not allowed"
		case "AlreadyMounted":
			return theme.Error, "already mounted"
		case "NotMounted":
			return theme.Error, "not mounted"
		}
	}
	return theme.Error, "failed · " + firstLine(err.Error())
}

// dismissed — человек сам закрыл окно пароля.
func dismissed(err error) bool {
	var de dbus.Error
	return errors.As(err, &de) && de.Name == udisksErr+"NotAuthorizedDismissed"
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(s, "\n")
	return s
}
