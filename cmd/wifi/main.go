// wifi — утилита MagicOS для Wi-Fi. Wi-Fi ведёт iwd, утилита показывает и
// меняет его состояние по D-Bus. Своих служб нет. Само окно — в пакете
// internal/wifi (его же, мини-версией, показывает установщик).
//
//	wifi           — строчная: блок прямо под командой в терминале;
//	wifi --window  — то же в своём плавающем окне с рамкой (его запускает
//	                 служба magicos-wifi, sway ставит его в центр);
//	wifi --toggle  — окна нет — открыть, есть — закрыть.
package main

import (
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"syscall"

	tea "charm.land/bubbletea/v2"

	"magicos/internal/theme"
	"magicos/internal/wifi"
)

func main() {
	window := false
	switch {
	case len(os.Args) == 1:
	case len(os.Args) == 2 && os.Args[1] == "--window":
		window = true
	case len(os.Args) == 2 && os.Args[1] == "--toggle":
		if err := toggle(); err != nil {
			fail(err)
		}
		return
	default:
		fmt.Fprintln(os.Stderr, "usage: wifi [--window | --toggle]")
		os.Exit(2)
	}
	m, err := wifi.New(wifi.Options{Window: window})
	if err != nil {
		fail(err)
	}
	if err := run(m, m.Finish); err != nil {
		fail(err)
	}
}

// run показывает окно (строчное — без alt-screen: блок рисуется прямо под
// командой), а после него доводит до конца начатое (finish). Терминал
// закрыли или службу окна остановили — то же самое: сигнал закрывает окно,
// но не обрывает finish.
func run(m tea.Model, finish func(), opts ...tea.ProgramOption) error {
	p := tea.NewProgram(m, opts...)
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGHUP, syscall.SIGTERM)
	go func() {
		for range stop {
			p.Quit()
		}
	}()
	_, err := p.Run()
	finish()
	return err
}

// toggle — окно открыто — закрыть (остановить его службу), нет — открыть.
func toggle() error {
	unit := wifi.WindowUnit
	if exec.Command("systemctl", "--user", "is-active", "--quiet", unit).Run() == nil {
		return exec.Command("systemctl", "--user", "stop", unit).Run()
	}
	exec.Command("systemctl", "--user", "reset-failed", unit).Run() // после неудачных запусков
	return exec.Command("systemctl", "--user", "start", unit).Run()
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, theme.New().Error.Render("wifi: "+err.Error()))
	os.Exit(1)
}
