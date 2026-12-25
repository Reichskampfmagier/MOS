package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"magicos/internal/power"
)

// Команды служб отложенных действий (internal/power/units.go). Их вывод
// идёт в журнал, powermenu показывает его как ход обновления; причина сбоя —
// последняя строка «error: …».

const (
	pacmanBin = "/usr/bin/pacman"

	// waitEvery и waitLimit — как часто проверять, кончил ли чужой pacman, и
	// сколько его ждать: он мог остановиться на вопросе [Y/n].
	waitEvery = 2 * time.Second
	waitLimit = time.Hour
)

// keyrings — пакеты ключей: после долгого перерыва без новых ключей
// остальные пакеты не прошли бы проверку подписи.
var keyrings = []string{"archlinux-keyring", "magicos-keyring"}

// errTold — причину уже сказал pacman.
var errTold = errors.New("")

// parseTime — срок on-time: секунды от эпохи, только цифры.
func parseTime(s string) (time.Time, error) {
	sec, err := strconv.ParseUint(s, 10, 62)
	if err != nil || strconv.FormatUint(sec, 10) != s {
		return time.Time{}, fmt.Errorf("bad time %q", s)
	}
	return time.Unix(int64(sec), 0), nil
}

// waiter — ожидание чужого pacman; часы и паузу подменяют тесты.
type waiter struct {
	busy  func() bool
	now   func() time.Time
	sleep func(time.Duration)
}

func newWaiter() waiter { return waiter{power.PacmanBusy, time.Now, time.Sleep} }

// wait ждёт, пока чужой pacman кончит. Если компьютер за это время спал,
// действие уже никто не ждёт: как и у таймера, оно не выполняется.
func (w waiter) wait() error {
	start := w.now().Round(0) // без монотонных часов: они во сне стоят
	for last := start; w.busy(); {
		if last.Equal(start) {
			fmt.Println(power.LineWaiting)
		}
		w.sleep(waitEvery)
		now := w.now().Round(0)
		switch {
		case now.Sub(last) > power.MaxLate:
			return errors.New("missed: the computer was asleep")
		case now.Sub(start) > waitLimit:
			return errors.New("another pacman is still running")
		}
		last = now
	}
	return nil
}

// update — обновить систему. Работает под systemd-inhibit: компьютер не
// уснёт и не выключится.
func update() error {
	clearStay() // отметка могла остаться от прошлого обновления
	if percent, low := power.LowBattery(power.PowerSupplies); low {
		return fmt.Errorf("battery at %d%%: plug in to update", percent)
	}
	if err := newWaiter().wait(); err != nil {
		return err
	}
	fmt.Println(power.LineKeyring)
	for _, k := range keyrings {
		if exec.Command(pacmanBin, "-Qq", k).Run() == nil {
			// Не вышло (нет сети) — то же скажет и само обновление.
			_, _ = tell(exec.Command(pacmanBin, "-Sy", "--needed", "--noconfirm", k))
		}
	}
	lines, err := tell(exec.Command(pacmanBin, "-Syu", "--noconfirm"))
	if err != nil {
		return errTold
	}
	if err := hookFailure(lines); err != nil {
		return err
	}
	fmt.Println(power.LineUpdated)
	return nil
}

// hookFailure — после установки не удался хук (образ ядра, загрузчик):
// система может не загрузиться, хотя код выхода pacman — 0.
func hookFailure(lines []string) error {
	if h := power.ParseProgress(lines).BadHook; h != "" {
		return errors.New("hook failed: " + h)
	}
	return nil
}

// tell запускает команду, повторяет её вывод и возвращает его строками.
// Вывод и ошибки идут одной трубой: важен их порядок.
func tell(cmd *exec.Cmd) ([]string, error) {
	var b bytes.Buffer
	out := io.MultiWriter(os.Stdout, &b)
	cmd.Stdout, cmd.Stderr = out, out
	cmd.WaitDelay = 10 * time.Second // программа из хука могла остаться и держать трубу
	err := cmd.Run()
	if errors.Is(err, exec.ErrWaitDelay) {
		err = nil // сама команда удалась
	}
	return strings.Split(b.String(), "\n"), err
}

// finish — действие после обновления: удалось оно или нет, пока работает
// чужой pacman, компьютер не выключается.
func finish(action string) error {
	if stays() {
		return nil
	}
	if err := newWaiter().wait(); err != nil {
		return err
	}
	if stays() { // попросили, пока ждали
		return nil
	}
	return systemctl(action)
}

// stays — просили после обновления не выключаться; отметка сразу снимается.
func stays() bool {
	if exec.Command(systemctlBin, "is-active", "--quiet", power.StayUnit).Run() != nil {
		return false
	}
	clearStay()
	return true
}

// clearStay убирает отметку «не выключаться». Её может и не быть.
func clearStay() { _ = exec.Command(systemctlBin, "stop", power.StayUnit).Run() }
