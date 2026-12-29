// Package radio — блокировка радиомодулей (rfkill): Wi-Fi и Bluetooth.
// Аппаратная (hard) — переключатель или клавиша на ноутбуке, программно её не
// снять. Программная (soft) — её ставят и снимают программы; она переживает
// перезагрузку: её хранит systemd-rfkill.
package radio

import (
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// State — блокировка одного модуля.
type State struct{ Soft, Hard bool }

// Root — откуда читать sysfs, Dev — устройство rfkill (тесты подменяют).
var (
	Root = "/sys"
	Dev  = "/dev/rfkill"
)

// Read — блокировки модулей класса class ("ieee80211" — Wi-Fi, "bluetooth"):
// имя модуля (phy0, hci0) → блокировка. Каждый модуль — со своей записью в
// /sys/class/<class>/<модуль>/rfkill*/.
func Read(class string) map[string]State {
	res := map[string]State{}
	dirs, _ := filepath.Glob(filepath.Join(Root, "class", class, "*/rfkill*"))
	for _, d := range dirs {
		res[filepath.Base(filepath.Dir(d))] = State{Soft: flag(d, "soft"), Hard: flag(d, "hard")}
	}
	return res
}

// Blocked — блокировка по всем переключателям вида kind ("bluetooth"). У части
// ноутбуков переключатель принадлежит плате, а не модулю, и модуль при
// блокировке исчезает совсем — остаётся только переключатель. ok — он есть.
func Blocked(kind string) (s State, ok bool) {
	dirs, _ := filepath.Glob(filepath.Join(Root, "class/rfkill/rfkill*"))
	for _, d := range dirs {
		if b, err := os.ReadFile(filepath.Join(d, "type")); err != nil || strings.TrimSpace(string(b)) != kind {
			continue
		}
		s, ok = State{Soft: s.Soft || flag(d, "soft"), Hard: s.Hard || flag(d, "hard")}, true
	}
	return s, ok
}

func flag(dir, name string) bool {
	b, err := os.ReadFile(filepath.Join(dir, name))
	return err == nil && strings.TrimSpace(string(b)) == "1"
}

// Watch вызывает changed при каждом событии rfkill: блокировку поставили или
// сняли. Устройство читается без прав. Не открылось — просто не следим.
func Watch(changed func()) {
	f, err := os.Open(Dev)
	if err != nil {
		return
	}
	defer f.Close()
	buf := make([]byte, 64) // одно событие за чтение; размер зависит от ядра
	for {
		if _, err := f.Read(buf); err != nil {
			return
		}
		changed()
	}
}

// Из linux/rfkill.h: struct rfkill_event { u32 idx; u8 type, op, soft, hard }.
const (
	typeBluetooth = 2
	opChangeAll   = 3
)

// BlockBluetooth ставит или снимает программную блокировку всех модулей
// Bluetooth. Пользователю за компьютером /dev/rfkill доступен без пароля.
func BlockBluetooth(on bool) error {
	f, err := os.OpenFile(Dev, os.O_WRONLY, 0)
	if err != nil {
		if errors.Is(err, os.ErrPermission) {
			return errors.New("no access to " + Dev)
		}
		return err
	}
	defer f.Close()
	ev := make([]byte, 8)
	binary.NativeEndian.PutUint32(ev, 0)
	ev[4], ev[5] = typeBluetooth, opChangeAll
	if on {
		ev[6] = 1
	}
	_, err = f.Write(ev)
	return err
}
