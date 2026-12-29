// disktool — строчная утилита MOS: чем занято место на /home и /, что можно
// очистить и сколько свободно. Без аргументов — окно (строчное, прямо под
// командой). Команды — их вызывают таймеры:
//
//	disktool watch — места мало: уведомление (mos-disktool-watch.timer, раз в час)
//	disktool clean — автоочистка /home (mos-disktool-clean.timer, раз в день);
//	                 систему чистит помощник (disktool-helper auto-run)
//
// Настройки автоочистки — ~/.config/mos/disktool.json и /etc/mos/disktool.json
// (internal/disktool).
package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	tea "charm.land/bubbletea/v2"

	"mos/internal/disktool"
	"mos/internal/notify"
	"mos/internal/theme"
)

const usage = `usage:
  disktool
  disktool watch
  disktool clean`

func main() {
	sys, err := disktool.Real()
	if err == nil {
		err = run(sys, os.Args[1:])
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, theme.New().Error.Render("disktool: "+err.Error()))
		os.Exit(1)
	}
}

func run(sys disktool.Sys, args []string) error {
	switch {
	case len(args) == 0:
		// Без alt-screen: блок рисуется прямо под командой.
		_, err := tea.NewProgram(newModel(newSystem(sys))).Run()
		return err
	case len(args) == 1 && args[0] == "watch":
		return watch(sys)
	case len(args) == 1 && args[0] == "clean":
		a, err := disktool.LoadAuto(sys.HomeConf())
		if err != nil {
			return err
		}
		n, err := sys.AutoHome(a)
		fmt.Println("freed", disktool.Human(n))
		return err
	}
	return errors.New(usage)
}

// watch — предупредить, что места мало. Показать некому (сеанс только
// начался, herald ещё не поднялся) — в следующий раз.
func watch(sys disktool.Sys) error {
	if !notify.Shown() {
		return nil
	}
	home, root, shared, err := sys.Volumes()
	if err != nil {
		return err
	}
	vols := []disktool.Volume{home, root}
	if shared {
		vols = vols[:1]
	}
	warnings, err := disktool.Watch(filepath.Join(stateDir(sys), "mos/disktool.json"), vols)
	for _, w := range warnings {
		if w.Level == disktool.Critical {
			notify.ErrorOpen("disktool", "mos-disktool", w.Text)
		} else {
			notify.Open("disktool", "mos-disktool", w.Text)
		}
	}
	return err
}

func stateDir(sys disktool.Sys) string {
	if d := os.Getenv("XDG_STATE_HOME"); filepath.IsAbs(d) {
		return d
	}
	return filepath.Join(sys.Home, ".local/state")
}
