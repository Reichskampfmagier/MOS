// monitortool — строчная утилита MOS для мониторов и рабочих столов.
//
//	monitortool -md — макет: выдуманные мониторы, sway ничего не получает.
//
// Число после -md выбирает набор мониторов (-md=2 или -md 2; без числа —
// третий), Tab в макете
// переключает набор на ходу, как будто подключили кабель. Настоящих
// мониторов пока нет: без -md утилита только говорит об этом.
package main

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"

	"mos/internal/theme"
)

func main() {
	set, err := parseArgs(os.Args[1:])
	if err != nil {
		fail(err)
	}
	// Без alt-screen: окно рисуется прямо под командой.
	if _, err := tea.NewProgram(newModel(mockSets(), set)).Run(); err != nil {
		fail(err)
	}
}

// firstSet — набор без числа после -md: три монитора, есть что двигать.
const firstSet = 2

// parseArgs — какой набор показать первым (с нуля).
func parseArgs(args []string) (int, error) {
	if len(args) == 0 {
		return 0, errors.New("only the mock-up works yet: monitortool -md")
	}
	v, eq := strings.CutPrefix(args[0], "-md=")
	switch {
	case eq && len(args) == 1:
	case args[0] == "-md" && len(args) == 1:
		return firstSet, nil
	case args[0] == "-md" && len(args) == 2:
		v = args[1]
	default:
		return 0, fmt.Errorf("usage: monitortool -md [1-%d]", len(mockSets()))
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 || n > len(mockSets()) {
		return 0, fmt.Errorf("-md takes a number from 1 to %d", len(mockSets()))
	}
	return n - 1, nil
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, theme.New().Error.Render("monitortool: "+err.Error()))
	os.Exit(1)
}
