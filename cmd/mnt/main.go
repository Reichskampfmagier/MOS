// mnt — строчная утилита MagicOS для дисков и разделов.
// Монтирование и извлечение — с вопросом у строки, Enter подтверждает.
package main

import (
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"syscall"

	tea "charm.land/bubbletea/v2"

	"magicos/internal/notify"
	"magicos/internal/theme"
)

func main() {
	devs, err := loadDevices()
	if err != nil {
		fail(err)
	}
	// Без alt-screen: меню рисуется прямо под командой.
	p := tea.NewProgram(newModel(devs))
	// Терминал закрыли: окна больше нет, но начатое доводится до конца.
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGHUP, syscall.SIGTERM)
	go func() {
		for range stop {
			p.Quit()
		}
	}()
	last, err := p.Run()
	ok := true
	if m, is := last.(model); is {
		ok = m.finish(os.Stderr)
	}
	if err != nil {
		fail(err)
	}
	if !ok {
		os.Exit(1)
	}
}

// finish — окно закрыли, не дождавшись действия: дождаться его и сказать в
// терминал, чем кончилось (терминала тоже нет — ошибку уведомлением). Ctrl+C
// здесь прерывает и ожидание. false — что-то не вышло.
func (m model) finish(w io.Writer) bool {
	ok := true
	targets := make([]string, 0, len(m.jobs))
	for t := range m.jobs {
		targets = append(targets, t)
	}
	slices.Sort(targets)
	for _, t := range targets {
		j := m.jobs[t]
		what := theme.Safe(j.name) + " · "
		fmt.Fprintln(w, "mnt: "+what+j.verb()+" do not unplug yet")
		msg := j.do()
		if msg.err == nil {
			_, text := msg.result()
			fmt.Fprintln(w, "mnt: "+what+theme.Safe(text))
			continue
		}
		ok = false
		_, text := describe(msg.err)
		text = what + theme.Safe(text)
		if _, err := fmt.Fprintln(w, theme.New().Error.Render("mnt: "+text)); err != nil {
			notify.Error("mnt", text)
		}
	}
	return ok
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, theme.New().Error.Render("mnt: "+theme.Safe(err.Error())))
	os.Exit(1)
}
