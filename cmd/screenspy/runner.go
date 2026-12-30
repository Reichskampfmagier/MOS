package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"mos/internal/screenspy"
	"mos/internal/sdnotify"
)

const (
	// startWindow — сколько рекордер должен проработать, чтобы считать, что
	// кодировщик видеокарты запустился. Сбой кодировщика (например, NVENC
	// «out of memory», когда видеопамять занята нейросетью) виден за доли
	// секунды.
	startWindow = 5 * time.Second

	// readyAfter — сколько рекордер должен проработать, чтобы служба
	// сообщила systemd «запись идёт». До этого systemctl start ждёт, а упал
	// раньше — отвечает ошибкой.
	readyAfter = 1500 * time.Millisecond

	// saveGrace — столько после запуска рекордер ещё не готов принять
	// «сохранить» и от этого сигнала просто завершился бы: сигнал ждёт.
	saveGrace = time.Second
)

// watchEvery — как часто проверять, можно ли писать дальше (место на
// диске). Переменная — для тестов.
var watchEvery = 5 * time.Second

// forwarded — сигналы, которые screenspy передаёт рекордеру: SIGUSR1 —
// сохранить повтор, SIGINT — дописать запись и выйти, SIGTERM — остановка
// службы. Служба шлёт их главному процессу (KillMode=mixed), то есть сюда.
var forwarded = []os.Signal{syscall.SIGUSR1, syscall.SIGUSR2, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP}

// cpuArgs — переход на кодирование процессором (только h264, он и стоит).
var cpuArgs = []string{"-encoder", "cpu"}

// runRecorder запускает рекордер с кодировщиком видеокарты. Если тот сразу
// упал, а остановку никто не просил, — запускает ещё раз с кодированием
// процессором: медленнее, но запись идёт (окно пишет «cpu encoding»).
// -fallback-cpu-encoding этого не делает: он помогает, только когда
// кодировщика у видеокарты нет вовсе. watch — можно ли писать дальше: вернул
// ошибку — рекордер дописывает файл и выходит, а ошибка возвращается.
func runRecorder(bin string, args []string, watch func() error) error {
	sigs := make(chan os.Signal, 4)
	signal.Notify(sigs, forwarded...)
	defer signal.Stop(sigs)

	start := time.Now()
	stopped, err := runChild(bin, args, sigs, watch)
	if err == nil || stopped || time.Since(start) > startWindow {
		return err
	}
	fmt.Fprintln(os.Stderr, "screenspy: gpu encoder failed, switching to cpu encoding")
	sdnotify.Send("STATUS=" + screenspy.StatusCPU)
	_, err = runChild(bin, append(append([]string{}, args...), cpuArgs...), sigs, watch)
	return err
}

// runChild — рекордер дочерним процессом: вывод — в журнал службы, сигналы
// — ему. stopped — его остановили (сигнал или watch), тогда сбой не повод
// переходить на процессор.
func runChild(bin string, args []string, sigs <-chan os.Signal, watch func() error) (stopped bool, err error) {
	var why errorLine
	cmd := exec.Command(bin, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = nil, os.Stdout, io.MultiWriter(os.Stderr, &why)
	// Скрипт после сохранения держит stderr рекордера: долго его не ждать.
	cmd.WaitDelay = 2 * time.Second
	if err := cmd.Start(); err != nil {
		return false, err
	}
	start := time.Now()
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	ready := time.After(readyAfter)
	check := time.NewTicker(watchEvery)
	defer check.Stop()
	var save <-chan time.Time // отложенное «сохранить»
	var full error
	for {
		select {
		case s := <-sigs:
			if left := saveGrace - time.Since(start); s == syscall.SIGUSR1 && left > 0 {
				save = time.After(left)
				continue
			}
			if s == syscall.SIGINT || s == syscall.SIGTERM || s == syscall.SIGHUP {
				stopped = true
			}
			_ = cmd.Process.Signal(s)
		case <-save:
			save = nil
			_ = cmd.Process.Signal(syscall.SIGUSR1)
		case <-ready:
			sdnotify.Send("READY=1")
		case <-check.C:
			if watch == nil || stopped {
				continue
			}
			if full = watch(); full != nil {
				stopped = true
				_ = cmd.Process.Signal(syscall.SIGINT)
			}
		case err := <-done:
			var exit *exec.ExitError
			switch {
			case full != nil:
				return true, full
			case err == nil, errors.Is(err, exec.ErrWaitDelay), errors.As(err, &exit) && stopped:
				return stopped, nil // остановили сами — не ошибка
			case why.line != "":
				return stopped, errors.New(why.line)
			}
			return stopped, fmt.Errorf("%s: %w", screenspy.Recorder, err)
		}
	}
}

// errorLine помнит последнюю строку со словом error: причина сбоя для
// уведомления и окна. Остальной вывод рекордера (кадры в секунду) — только в
// журнале.
type errorLine struct {
	line string
	rest []byte // начало недописанной строки
}

func (e *errorLine) Write(p []byte) (int, error) {
	e.rest = append(e.rest, p...)
	for {
		i := bytes.IndexByte(e.rest, '\n')
		if i < 0 {
			break
		}
		if s := oneLine(string(e.rest[:i])); strings.Contains(strings.ToLower(s), "error") {
			e.line = s
		}
		e.rest = e.rest[i+1:]
	}
	if len(e.rest) > 4096 {
		e.rest = nil
	}
	return len(p), nil
}

// oneLine — текст ошибки одной строкой.
func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }
