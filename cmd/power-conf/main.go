// power-conf — помощник powermenu. Автосон — с правами root:
//
//	power-conf autosleep off|once|always  — через pkexec (polkit:
//	                                        org.magicos.power.autosleep)
//	power-conf autosleep-watch always|once — сторож: службы magicos-autosleep
//	                                        и magicos-autosleep-once
//
// Положение автосна — это состояние служб в systemd (internal/power/
// autosleep.go): помощник их включает и выключает, сторож усыпляет
// компьютер, когда в системе никого нет.
//
// Команды служб отложенных действий (их запускает systemd; без обновления —
// с правами пользователя, с обновлением — от root, см. update.go):
//
//	power-conf on-time <секунды от эпохи> — срок не проспали
//	power-conf pacman-idle                — чужой pacman кончил работу
//	power-conf update                     — обновить систему
//	power-conf finish reboot|poweroff     — действие после обновления
//
// Через pkexec без пароля доступен только autosleep (правило polkit).
package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"magicos/internal/power"
)

func main() {
	args := os.Args[1:]
	var err error
	switch {
	case len(args) == 2 && args[0] == "autosleep":
		var s power.Autosleep
		if s, err = parseAutosleep(args[1]); err == nil {
			err = setAutosleep(s)
		}
	case len(args) == 2 && args[0] == "autosleep-watch" && (args[1] == "always" || args[1] == "once"):
		err = watch(args[1] == "once")
	case len(args) > 0 && args[0] != "autosleep" && args[0] != "autosleep-watch":
		if err = step(args); err != nil {
			if err != errTold {
				fmt.Fprintln(os.Stderr, "error: "+err.Error())
			}
			os.Exit(1)
		}
	default:
		err = errUsage
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "power-conf: "+err.Error())
		os.Exit(1)
	}
}

var errUsage = errors.New("usage: power-conf autosleep off|once|always")

// step — команда службы отложенного действия.
func step(args []string) error {
	switch {
	case len(args) == 2 && args[0] == "on-time":
		when, err := parseTime(args[1])
		if err != nil {
			return err
		}
		return power.OnTime(when, time.Now())
	case len(args) == 1 && args[0] == "pacman-idle":
		return newWaiter().wait()
	case len(args) == 1 && args[0] == "update":
		return update()
	case len(args) == 2 && args[0] == "finish" && (args[1] == "reboot" || args[1] == "poweroff"):
		return finish(args[1])
	}
	return errUsage
}

func parseAutosleep(s string) (power.Autosleep, error) {
	for _, a := range []power.Autosleep{power.AutosleepOff, power.AutosleepOnce, power.AutosleepAlways} {
		if a.Name() == s {
			return a, nil
		}
	}
	return 0, fmt.Errorf("unknown autosleep mode %q", s)
}

// unitCommands — какие команды systemctl приводят службы к положению s.
// «Только в этот раз» отменяет «всегда»: так его и выбирают — на один выход.
// Сначала останавливается прежняя служба, и только потом запускается новая:
// каталог отсчёта (RuntimeDirectory) у них общий, и остановленная последней
// унесла бы его с собой.
func unitCommands(s power.Autosleep) [][]string {
	alwaysOff := []string{"disable", "--now", power.AutosleepUnit}
	onceOff := []string{"stop", power.AutosleepOnceUnit}
	switch s {
	case power.AutosleepAlways:
		return [][]string{onceOff, {"enable", "--now", power.AutosleepUnit}}
	case power.AutosleepOnce:
		return [][]string{alwaysOff, {"start", "--no-block", power.AutosleepOnceUnit}}
	}
	return [][]string{alwaysOff, onceOff}
}

// setAutosleep — службы в положении s, старая настройка logind убрана.
func setAutosleep(s power.Autosleep) error {
	if err := removeLegacy("/"); err != nil {
		return err
	}
	for _, args := range unitCommands(s) {
		if err := systemctl(args...); err != nil {
			return err
		}
	}
	return nil
}

// removeLegacy убирает файлы настройки logind, которыми автосон был
// устроен раньше, и просит logind перечитать настройки, если что-то
// убрал. root — корень файловой системы ("/" или каталог в тестах).
func removeLegacy(root string) error {
	removed := false
	for _, p := range power.LegacyAutosleepConf {
		err := os.Remove(filepath.Join(root, p))
		switch {
		case err == nil:
			removed = true
		case !errors.Is(err, os.ErrNotExist):
			return err
		}
	}
	if removed && root == "/" {
		return systemctl("reload", "systemd-logind.service")
	}
	return nil
}

const systemctlBin = "/usr/bin/systemctl"

func systemctl(args ...string) error {
	out, err := exec.Command(systemctlBin, args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("systemctl %s: %v: %s", strings.Join(args, " "), err, bytes.TrimSpace(out))
	}
	return nil
}
