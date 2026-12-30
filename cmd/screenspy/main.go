// screenspy — строчная утилита MOS: скриншоты, запись экрана и
// мгновенный повтор. Без аргументов — окно (строчное, прямо под командой):
// сводка, вкладки screenshots, recording, instant replay и их настройки.
// Команды — их вызывают клавиши sway, службы systemd и само окно:
//
//	screenspy shot area|edit|full      — скриншот: зона в файл и буфер (Print), зона в
//	                                     редактор (ctrl+Print), весь экран (shift+Print)
//	screenspy keys                     — клавиши действий (* — переназначенная)
//	screenspy keys set <действие> <сочетание> — переназначить (area, edit, full, record, save)
//	screenspy keys reset <действие>    — вернуть клавишу по умолчанию
//	screenspy keys sync                — привести файл клавиш sway к настройкам (при входе)
//	screenspy replay on|off <монитор>  — включить или выключить повтор монитора
//	screenspy save                     — сохранить повтор всех мониторов (win+Print)
//	screenspy record toggle            — запись монитора с фокусом: начать или остановить (win+ctrl+Print)
//	screenspy record toggle-all        — запись всех мониторов (win+shift+Print)
//	screenspy clean                    — автоочистка: старые файлы в корзину (таймер раз в день)
//	screenspy run replay|record <монитор> — сам повтор или запись: запускают службы
//	                                     mos-replay@ и mos-record@
//	screenspy saved <файл> <тип>       — после сохранения повтора: вызывает gpu-screen-recorder (-sc)
//	screenspy recorded                 — запись закончилась: уведомление (mos-screenspy-recorded@)
//	screenspy failed <служба>          — запись или повтор упали: уведомление (mos-screenspy-failed@)
//
// Что включено, живёт в systemd (службы mos-replay@ и mos-record@), параметры —
// в ~/.config/mos/screenspy.json (internal/screenspy).
package main

import (
	"errors"
	"fmt"
	"os"

	tea "charm.land/bubbletea/v2"

	"mos/internal/notify"
	"mos/internal/theme"

	"mos/internal/sdnotify"
)

const usage = `usage:
  screenspy shot area|edit|full
  screenspy keys [set <action> <combo> | reset <action> | sync]
  screenspy replay on|off <monitor>
  screenspy save
  screenspy record toggle|toggle-all
  screenspy clean
  screenspy run replay|record <monitor>
  screenspy saved <file> <type>
  screenspy recorded
  screenspy failed <service>`

func main() {
	if len(os.Args) == 1 {
		// Без alt-screen: блок рисуется прямо под командой.
		if _, err := tea.NewProgram(newModel(newSystem())).Run(); err != nil {
			fail(err)
		}
		return
	}
	if err := run(os.Args[1:]); err != nil {
		report(os.Args[1], err)
		fail(err)
	}
}

// report — ошибка команды там, где её увидят: команды с клавиш запускает
// sway, и stderr у них никто не читает; у служб причина сбоя — в состоянии
// службы, её покажут окно и уведомление (failed).
func report(cmd string, err error) {
	var shown shownError
	if errors.Is(err, errUsage) || errors.As(err, &shown) {
		return
	}
	switch cmd {
	case "shot", "record", "save":
		notify.Error("screenspy", oneLine(err.Error()))
	case "run":
		sdnotify.Send("STATUS=" + oneLine(err.Error()))
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, theme.New().Error.Render("screenspy: "+err.Error()))
	os.Exit(1)
}

var errUsage = errors.New(usage)

func run(args []string) error {
	switch {
	case len(args) == 1 && args[0] == "keys":
		return keysList()
	case len(args) == 2 && args[0] == "keys" && args[1] == "sync":
		return keysSync()
	case len(args) == 4 && args[0] == "keys" && args[1] == "set":
		return keySet(args[2], args[3])
	case len(args) == 3 && args[0] == "keys" && args[1] == "reset":
		return keySet(args[2], "")
	case len(args) == 2 && args[0] == "shot":
		return shot(args[1])
	case len(args) == 3 && args[0] == "replay" && (args[1] == "on" || args[1] == "off"):
		return replaySwitch(args[2], args[1] == "on")
	case len(args) == 1 && args[0] == "save":
		return save()
	case len(args) == 2 && args[0] == "record" && (args[1] == "toggle" || args[1] == "toggle-all"):
		return recordToggle(args[1] == "toggle-all")
	case len(args) == 1 && args[0] == "clean":
		return clean()
	case len(args) == 3 && args[0] == "run" && args[1] == "replay":
		return runReplay(args[2])
	case len(args) == 3 && args[0] == "run" && args[1] == "record":
		return runRecord(args[2])
	case len(args) == 3 && args[0] == "saved":
		return saved(args[1])
	case len(args) == 1 && args[0] == "recorded":
		return recorded()
	case len(args) == 2 && args[0] == "failed":
		return failed(args[1])
	}
	return errUsage
}
