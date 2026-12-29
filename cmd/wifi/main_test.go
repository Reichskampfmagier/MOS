package main

import (
	"io"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

// still — окно, которое само не закрывается.
type still struct{ ready chan struct{} }

func (s still) Init() tea.Cmd                       { close(s.ready); return nil }
func (s still) Update(tea.Msg) (tea.Model, tea.Cmd) { return s, nil }
func (s still) View() tea.View                      { return tea.NewView("") }

// Терминал закрыли (SIGHUP) или службу окна остановили (SIGTERM): окно
// закрывается, а начатое всё равно доводится до конца, и второй сигнал его
// не обрывает.
func TestSignalFinishes(t *testing.T) {
	for _, sig := range []syscall.Signal{syscall.SIGHUP, syscall.SIGTERM} {
		w := still{make(chan struct{})}
		var finished atomic.Bool
		done := make(chan error, 1)
		go func() {
			done <- run(w, func() {
				syscall.Kill(syscall.Getpid(), sig) // ещё один — пока доводим до конца
				time.Sleep(50 * time.Millisecond)
				finished.Store(true)
			}, nil, tea.WithInput(strings.NewReader("")), tea.WithOutput(io.Discard))
		}()
		<-w.ready
		syscall.Kill(syscall.Getpid(), sig)
		select {
		case err := <-done:
			if err != nil || !finished.Load() {
				t.Errorf("%v: %v, finished %v", sig, err, finished.Load())
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%v: the window did not close", sig)
		}
	}
}
