package power

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Что помощник power-conf проверяет до обновления и перед самим действием:
// не работает ли чужой pacman, хватит ли заряда, не проспал ли компьютер срок.

// PacmanLock — замок базы pacman. Живой pacman держит его открытым всю
// операцию; сам по себе файл ничего не значит: он остаётся и после сбоя.
const PacmanLock = "/var/lib/pacman/db.lck"

// PacmanBusy — pacman прямо сейчас работает с базой пакетов.
func PacmanBusy() bool { return pacmanBusy("/proc", PacmanLock) }

// pacmanBusy — кто-то держит замок lock. Чужие открытые файлы видит только
// root; обычному пользователю вместо них — процесс по имени pacman.
func pacmanBusy(proc, lock string) bool {
	if _, err := os.Lstat(lock); err != nil {
		return false
	}
	ents, err := os.ReadDir(proc)
	if err != nil {
		return true // не узнать — считаем, что занято
	}
	for _, e := range ents {
		if _, err := strconv.Atoi(e.Name()); err != nil {
			continue
		}
		dir := filepath.Join(proc, e.Name())
		fds, err := os.ReadDir(filepath.Join(dir, "fd"))
		if errors.Is(err, os.ErrPermission) {
			if comm, _ := os.ReadFile(filepath.Join(dir, "comm")); strings.TrimSpace(string(comm)) == "pacman" {
				return true
			}
			continue
		}
		for _, fd := range fds { // процесс мог кончиться — тогда список пуст
			if to, _ := os.Readlink(filepath.Join(dir, "fd", fd.Name())); to == lock {
				return true
			}
		}
	}
	return false
}

// PowerSupplies — батареи и зарядки по версии ядра.
const PowerSupplies = "/sys/class/power_supply"

// MinBattery — без зарядки и ниже этого заряда (в процентах) обновление не
// начинается: компьютер мог бы погаснуть посреди установки.
const MinBattery = 30

// LowBattery — заряд мал и компьютер не заряжается; percent — самый большой
// заряд среди батарей компьютера. Батареи мышей и наушников не считаются.
func LowBattery(dir string) (percent int, low bool) {
	names, _ := filepath.Glob(filepath.Join(dir, "*"))
	best, found := 0, false
	for _, n := range names {
		read := func(f string) string {
			b, _ := os.ReadFile(filepath.Join(n, f))
			return strings.TrimSpace(string(b))
		}
		switch {
		case read("scope") == "Device":
		case read("type") != "Battery":
			if read("online") == "1" {
				return 0, false // от сети
			}
		default:
			c, err := strconv.Atoi(read("capacity"))
			if err != nil {
				continue
			}
			if s := read("status"); s == "Charging" || s == "Full" {
				return 0, false
			}
			best, found = max(best, c), true
		}
	}
	return best, found && best < MinBattery
}

// MaxLate — на сколько действие может опоздать к сроку. Таймер, чей срок
// прошёл во сне, systemd выполняет сразу после пробуждения — человек только
// открыл крышку, а компьютер выключается.
const MaxLate = 2 * time.Minute

// OnTime — в момент now ещё не поздно выполнять действие со сроком when.
func OnTime(when, now time.Time) error {
	if now.Sub(when) > MaxLate {
		return errors.New("missed at " + when.Local().Format("15:04") + ": the computer was asleep")
	}
	return nil
}
