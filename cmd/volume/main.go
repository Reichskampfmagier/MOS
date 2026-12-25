// volume — утилита MagicOS для звука. Звук ведёт PipeWire, утилита
// показывает и меняет его состояние через pactl (pulse.go). Своих служб нет.
//
//	volume           — строчная: блок прямо под командой в терминале;
//	volume --window  — окно с вкладками output, input и apps (его запускает
//	                   служба magicos-volume, sway ставит его в центр);
//	volume --toggle  — win+shift+v: окна нет — открыть, есть — закрыть;
//	volume --up      — клавиши громкости: выход по умолчанию на шаг громче
//	volume --down      (не выше 100 %) или тише, баланс — тот же.
package main

import (
	"fmt"
	"os"
	"os/exec"

	tea "charm.land/bubbletea/v2"

	"magicos/internal/notify"
	"magicos/internal/theme"
)

func main() {
	window := false
	switch {
	case len(os.Args) == 1:
	case len(os.Args) == 2 && os.Args[1] == "--window":
		window = true
	case len(os.Args) == 2 && os.Args[1] == "--toggle":
		if err := toggle(); err != nil {
			notify.Error("volume", "window did not open: "+err.Error()) // это клавиша: терминала нет
			fail(err)
		}
		return
	case len(os.Args) == 2 && (os.Args[1] == "--up" || os.Args[1] == "--down"):
		d := VolumeStep
		if os.Args[1] == "--down" {
			d = -VolumeStep
		}
		if err := nudge(d); err != nil {
			fail(err)
		}
		return
	default:
		fmt.Fprintln(os.Stderr, "usage: volume [--window | --toggle | --up | --down]")
		os.Exit(2)
	}
	p := newPulse()
	m := newModel(p)
	m.window, m.startMeter = window, p.startMeter
	// Строчная — без alt-screen: блок рисуется прямо под командой.
	_, err := tea.NewProgram(m).Run()
	p.close() // и после ошибки: pactl и parec не должны нас пережить
	if err != nil {
		fail(err)
	}
}

// toggle — окно открыто — закрыть (остановить его службу), нет — открыть.
func toggle() error {
	if exec.Command("systemctl", "--user", "is-active", "--quiet", WindowUnit).Run() == nil {
		return exec.Command("systemctl", "--user", "stop", WindowUnit).Run()
	}
	exec.Command("systemctl", "--user", "reset-failed", WindowUnit).Run() // после неудачных запусков
	return exec.Command("systemctl", "--user", "start", WindowUnit).Run()
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, theme.New().Error.Render("volume: "+err.Error()))
	os.Exit(1)
}
