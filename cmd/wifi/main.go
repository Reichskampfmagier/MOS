// wifi — утилита MOS для Wi-Fi. Wi-Fi ведёт iwd, утилита показывает и
// меняет его состояние по D-Bus. Своих служб нет. Само окно — в пакете
// internal/wifi (его же, мини-версией, показывает установщик).
//
//	wifi           — строчная: блок прямо под командой в терминале;
//	wifi --window  — то же в своём плавающем окне с рамкой (его запускает
//	                 служба mos-wifi, sway ставит его в центр);
//	wifi --toggle  — окна нет — открыть, есть — закрыть.
//
// Команда bluetooth — та же программа (ссылка на wifi), сразу с вкладкой
// bluetooth:
//
//	bluetooth        — строчная; окно wifi открыто — переключить его;
//	bluetooth --open — в окне; оно уже открыто — переключить вкладку.
package main

import (
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"

	tea "charm.land/bubbletea/v2"
	"github.com/godbus/dbus/v5"

	"mos/internal/theme"
	"mos/internal/wifi"
)

func main() {
	bluetooth := filepath.Base(os.Args[0]) == "bluetooth" // ссылка на wifi
	window, usage := false, "usage: wifi [--window | --toggle]"
	if bluetooth {
		usage = "usage: bluetooth [--open]"
	}
	switch args := os.Args[1:]; {
	case len(args) == 0 && bluetooth && windowOpen():
		if err := openBluetooth(); err != nil {
			fail(err)
		}
		return
	case len(args) == 0:
	case len(args) == 1 && bluetooth && args[0] == "--open":
		if err := openBluetooth(); err != nil {
			fail(err)
		}
		return
	case len(args) == 1 && !bluetooth && args[0] == "--window":
		window = true
		bluetooth = os.Getenv(tabEnv) == "bluetooth"
	case len(args) == 1 && !bluetooth && args[0] == "--toggle":
		if err := toggle(); err != nil {
			fail(err)
		}
		return
	default:
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}
	m, err := wifi.New(wifi.Options{Window: window, Bluetooth: bluetooth})
	if err != nil {
		fail(err)
	}
	var started func(*tea.Program)
	if window {
		started = func(p *tea.Program) {
			if conn, err := dbus.ConnectSessionBus(); err == nil {
				_ = listen(conn, p.Send)
			}
		}
	}
	if err := run(m, m.Finish, started); err != nil {
		fail(err)
	}
}

// run показывает окно (строчное — без alt-screen: блок рисуется прямо под
// командой), а после него доводит до конца начатое (finish). Терминал
// закрыли или службу окна остановили — то же самое: сигнал закрывает окно,
// но не обрывает finish. started (если есть) получает программу до запуска.
func run(m tea.Model, finish func(), started func(*tea.Program), opts ...tea.ProgramOption) error {
	p := tea.NewProgram(m, opts...)
	if started != nil {
		started(p)
	}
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

// windowOpen — окно wifi уже открыто.
func windowOpen() bool {
	return exec.Command("systemctl", "--user", "is-active", "--quiet", wifi.WindowUnit).Run() == nil
}

// toggle — окно открыто — закрыть (остановить его службу), нет — открыть.
func toggle() error {
	unit := wifi.WindowUnit
	if windowOpen() {
		return exec.Command("systemctl", "--user", "stop", unit).Run()
	}
	exec.Command("systemctl", "--user", "reset-failed", unit).Run() // после неудачных запусков
	return exec.Command("systemctl", "--user", "start", unit).Run()
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, theme.New().Error.Render(filepath.Base(os.Args[0])+": "+err.Error()))
	os.Exit(1)
}
