package main

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"os/signal"
	"slices"
	"syscall"

	"github.com/godbus/dbus/v5"

	"magicos/internal/notify"
	"magicos/internal/screenspy"
	"magicos/internal/userbus"
)

// hookEnv — путь к скрипту после сохранения вместо SavedHook: для проверки
// из репозитория, пока пакет не установлен.
const hookEnv = "SCREENSPY_HOOK"

// hook — скрипт после сохранения; его нет — без уведомления, но повтор пишется.
func hook() string {
	h := screenspy.SavedHook
	if e := os.Getenv(hookEnv); e != "" {
		h = e
	}
	if _, err := os.Stat(h); err != nil {
		return ""
	}
	return h
}

// runReplay — повтор монитора: настройки из файла и gpu-screen-recorder
// дочерним процессом (runRecorder): сигналы службы (SIGUSR1 — сохранить)
// screenspy передаёт ему, а при сбое кодировщика видеокарты перезапускает
// его с кодированием процессором. Звук — только у первого из мониторов с
// включённым повтором.
func runReplay(output string) error {
	if !screenspy.ValidOutput(output) {
		return fmt.Errorf("bad monitor name %q", output)
	}
	if err := waitOutput(output); err != nil {
		return err
	}
	s, err := screenspy.Load() // после ожидания: за это время настройки могли сменить
	if err != nil {
		return err
	}
	if err := os.MkdirAll(screenspy.ReplayOutDir(s, output), 0o755); err != nil {
		return err
	}
	bin, err := exec.LookPath(screenspy.Recorder)
	if err != nil {
		return err
	}
	return runRecorder(bin, screenspy.ReplayArgs(s, output, hook(), s.Replay.Sound && replayAudio(output)), nil)
}

// waitOutput — монитор повтора отключён: ждать, пока вернётся, а не падать
// раз за разом. sway не ответил — не ждём: рекордер разберётся сам.
func waitOutput(output string) error {
	signal.Ignore(syscall.SIGUSR1) // «сохранить», пока рекордера нет: сохранять нечего
	waited := false
	err := screenspy.WaitOutput(output, func() {
		waited = true
		sdStatus(screenspy.StatusWaiting)
	})
	if waited {
		sdStatus("")
		return err
	}
	return nil
}

// replayAudio — у этого ли монитора звук повтора: он первый по счёту
// из мониторов с включённым повтором. Не узнать — звук у него (лучше лишний
// звук, чем никакого).
func replayAudio(output string) bool {
	st, err := readState()
	if err != nil {
		return true
	}
	var on []string
	for o, u := range st.Replay {
		if u.Enabled {
			on = append(on, o)
		}
	}
	if !slices.Contains(on, output) {
		on = append(on, output)
	}
	return screenspy.AudioOutput(on) == output
}

// replaySwitch — включить или выключить повтор монитора: служба включается
// (переживает вход) и сразу запускается, или наоборот.
func replaySwitch(output string, on bool) error {
	if !screenspy.ValidOutput(output) {
		return fmt.Errorf("bad monitor name %q", output)
	}
	verb := "disable"
	if on {
		verb = "enable"
	}
	return systemctl(verb, "--now", screenspy.ReplayUnit(output))
}

// errReplayOff — сохранять нечего: повтор не включён.
var errReplayOff = shownError{errors.New("instant replay is off")}

// save — сохранить повтор всех работающих мониторов: SIGUSR1 главному
// процессу службы (gpu-screen-recorder). Файл и уведомление — в saved.
// Включённый повтор, который не работает, — ошибка, а не «off».
func save() error {
	conn, err := userbus.Connect()
	if err != nil {
		return err
	}
	defer conn.Close()
	st, err := screenspy.ReadState(conn)
	if err != nil {
		return err
	}
	outs, outsErr := screenspy.Outputs()
	run, down := replaysToSave(st, outs, outsErr == nil)
	for _, out := range run {
		if killUnit(conn, screenspy.ReplayUnit(out), syscall.SIGUSR1) != nil {
			down = append(down, out) // упал и ждёт перезапуска: процесса нет
		}
	}
	switch {
	case len(down) > 0:
		return fmt.Errorf("instant replay is not running on %s", joinOutputs(down))
	case len(run) == 0:
		notify.Info("screenspy", errReplayOff.Error(), "")
		return errReplayOff
	}
	return nil
}

// replaysToSave — повторы, которые работают (run), и включённые, которые
// должны бы, но не работают (down). Монитор отключён — его повтору и нечего
// писать: о нём говорим, только если сохранять больше нечего. known — список
// мониторов outs известен.
func replaysToSave(st screenspy.State, outs []screenspy.Output, known bool) (run, down []string) {
	var away []string
	for _, out := range slices.Sorted(maps.Keys(st.Replay)) {
		u := st.Replay[out]
		connected := !known || slices.ContainsFunc(outs, func(o screenspy.Output) bool { return o.Name == out })
		switch {
		case u.Running():
			run = append(run, out)
		case u.Enabled && connected:
			down = append(down, out)
		case u.Enabled:
			away = append(away, out)
		}
	}
	if len(run) == 0 && len(down) == 0 {
		down = away
	}
	return run, down
}

// killUnit — сигнал главному процессу службы (systemctl kill --kill-whom=main).
func killUnit(conn *dbus.Conn, unit string, sig syscall.Signal) error {
	return conn.Object("org.freedesktop.systemd1", "/org/freedesktop/systemd1").
		Call("org.freedesktop.systemd1.Manager.KillUnit", 0, unit, "main", int32(sig)).Err
}

// saved — файл сохранён: уведомление. Повтор — из скрипта после сохранения
// (gsrType «replay»), запись — из runRecord («regular»).
func saved(path, gsrType string) error {
	what := "recording"
	if gsrType == "replay" {
		what = "replay"
	}
	notify.Info("screenspy", what+" saved", screenspy.Short(path))
	return nil
}
