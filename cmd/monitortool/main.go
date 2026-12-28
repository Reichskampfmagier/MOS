// monitortool — строчная утилита MOS для мониторов и рабочих столов.
//
//	monitortool                — окно: блок прямо под командой в терминале;
//	monitortool --watch        — служба mos-monitors: возвращает настройки,
//	                             когда мониторы подключают и отключают;
//	monitortool --restore      — вернуть сохранённое;
//	monitortool --revert       — на «keep?» не ответили (таймер systemd);
//	monitortool --lid on|off   — крышку закрыли или открыли (правило sway);
//	monitortool --rescue       — win+alt+m: все мониторы в рекомендованном
//	                             режиме, сохранённое остаётся;
//	monitortool --brighter     — клавиши яркости: монитор, где фокус;
//	monitortool --darker
//	monitortool -md            — макет: выдуманные мониторы, sway ничего не
//	                             получает. Число после -md выбирает набор
//	                             (-md=2 или -md 2; без числа — третий), Tab
//	                             переключает на ходу.
package main

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"

	"mos/internal/notify"
	"mos/internal/theme"
)

const usage = "usage: monitortool [-md [N] | --watch | --restore | --revert | --lid on|off | --rescue | --brighter | --darker]"

func main() {
	args := os.Args[1:]
	switch strings.Join(args, " ") {
	case "":
		window()
	case "--watch":
		check(watch())
	case "--restore":
		check(restore(lidClosed(), false))
	case "--revert":
		check(revert())
	case "--lid on", "--lid off":
		check(restore(args[1] == "on", false))
	case "--rescue":
		if err := rescue(); err != nil {
			notify.Error("monitortool", err.Error()) // это клавиша: терминала нет
			fail(err)
		}
	case "--brighter":
		key(nudge(+BrightStep))
	case "--darker":
		key(nudge(-BrightStep))
	default:
		set, err := parseMD(args)
		check(err)
		_, err = tea.NewProgram(newModel(mockSets(), set)).Run()
		check(err)
	}
}

// window — окно с настоящими мониторами.
func window() {
	live, _, st, _, err := current()
	check(err)
	events, stop, err := watchOutputs()
	if err != nil {
		stop = func() {} // просто без слежения
	}
	// Без alt-screen: окно рисуется прямо под командой.
	_, err = tea.NewProgram(newLiveModel(live, st.desks(), newBackend(events))).Run()
	stop()
	check(err)
}

// key — ошибка клавиши яркости. Монитор её просто не умеет — молча.
func key(err error) {
	if errors.Is(err, errNoBright) {
		return
	}
	if err != nil {
		notify.Error("monitortool", err.Error())
	}
	check(err)
}

// firstSet — набор без числа после -md: три монитора, есть что двигать.
const firstSet = 2

// parseMD — какой набор макета показать первым (с нуля).
func parseMD(args []string) (int, error) {
	if len(args) == 0 {
		return 0, errors.New(usage)
	}
	v, eq := strings.CutPrefix(args[0], "-md=")
	switch {
	case eq && len(args) == 1:
	case args[0] == "-md" && len(args) == 1:
		return firstSet, nil
	case args[0] == "-md" && len(args) == 2:
		v = args[1]
	default:
		return 0, errors.New(usage)
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 || n > len(mockSets()) {
		return 0, fmt.Errorf("-md takes a number from 1 to %d", len(mockSets()))
	}
	return n - 1, nil
}

func check(err error) {
	if err != nil {
		fail(err)
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, theme.New().Error.Render("monitortool: "+err.Error()))
	os.Exit(1)
}
