// superfetch — утилита MagicOS для системной сводки: что за машина и что
// за система.
//
//	superfetch           — строчная: блок прямо под командой, без
//	                       alt-screen, с отступом theme.BottomGap;
//	superfetch --open    — открыть новое окно: заменяет себя на kitty с
//	                       app_id magicos-superfetch, в котором работает
//	                       --window (так его запускает лаунчер,
//	                       magicos-superfetch.desktop; окон может быть
//	                       несколько, sway ставит их в центр);
//	superfetch --window  — то же, что строчная, в рамке во весь терминал:
//	                       форма для окна, которое открывает --open.
//
// -md — конфигурация миниатюры (на всех формах): -md 1-4-2 или -md=1-4-2, без
// значения — случайная сборка.
package main

import (
	"flag"
	"fmt"
	"os"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"magicos/internal/theme"
)

func main() {
	md := flag.String("md", "", "miniature config: sockets-slots-sticks, one digit per parameter; without a value — random build")
	window := flag.Bool("window", false, "framed full-terminal form (run inside the window opened by --open)")
	open := flag.Bool("open", false, "open a new superfetch window")
	// Одиночный -md пакет flag не принимает (нужен аргумент), поэтому
	// токен вырезается до парсинга: без значения — случайная сборка.
	args, random := stripBareMD(os.Args[1:])
	if err := flag.CommandLine.Parse(args); err != nil {
		fail(err)
	}
	if flag.NArg() > 0 {
		fail(fmt.Errorf("unexpected argument: %s", theme.Safe(flag.Arg(0))))
	}
	var mini MiniConfig
	if random {
		mini = randomMini()
	} else if err := parseMD(*md, &mini); err != nil {
		fail(err)
	}
	if *open {
		var extra []string // окну — та же миниатюра
		if random {
			extra = []string{"-md"}
		} else if *md != "" {
			extra = []string{"-md=" + *md}
		}
		fail(openWindow(extra...)) // возвращается только с ошибкой
	}
	// Строчная — без alt-screen: сводка рисуется прямо под командой;
	// окно — во весь терминал своего kitty (View: AltScreen).
	m := newModel(mini, *md != "" || random)
	m.window = *window
	m = m.relayout()
	if *window {
		// Второй экран — сразу, не дожидаясь первого кадра: у kitty картинки
		// у каждого экрана свои, и ушедшая до него пропала бы.
		fmt.Print(ansi.SetModeAltScreenSaveCursor)
	}
	if _, err := tea.NewProgram(m).Run(); err != nil {
		fail(err)
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, theme.New().Error.Render("superfetch: "+err.Error()))
	os.Exit(1)
}
