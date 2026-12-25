package main

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"

	"magicos/internal/screenspy"
	"magicos/internal/userbus"
)

// snapshot — всё, что показывает окно: настройки, службы в systemd,
// мониторы из sway и сколько места занимают папки.
type snapshot struct {
	conf    screenspy.Settings
	state   screenspy.State
	outputs []screenspy.Output
	sizes   [3]int64 // по screenspy.Kind: сколько занимает папка; unknownSize — ещё считается
	ram     int64    // сколько памяти может занять повтор: свободная и та, что он уже занял; 0 — неизвестно
}

// unknownSize — папка ещё не посчитана.
const unknownSize = -1

// replayOn — пишется ли повтор хоть одного монитора (включена служба).
func (s snapshot) replayOn() bool { return len(s.replayEnabled()) > 0 }

// replayEnabled — мониторы с включённым повтором в порядке строк окна.
func (s snapshot) replayEnabled() []string {
	var outs []string
	for _, o := range s.replayOutputs() {
		if s.state.Replay[o].Enabled {
			outs = append(outs, o)
		}
	}
	return outs
}

// replayOutputs — строки мониторов на вкладке повтора: подключённые по
// счёту и те, у которых служба повтора есть (даже если монитор
// сейчас отключён).
func (s snapshot) replayOutputs() []string {
	var outs []string
	for _, o := range s.outputs {
		outs = append(outs, o.Name)
	}
	var extra []string
	for o := range s.state.Replay {
		if !slices.Contains(outs, o) {
			extra = append(extra, o)
		}
	}
	slices.Sort(extra)
	return append(outs, extra...)
}

// soundOutput — у какого монитора звук повтора; "" — звук выключен или
// повтор не пишется.
func (s snapshot) soundOutput() string {
	if !s.conf.Replay.Sound {
		return ""
	}
	return screenspy.AudioOutput(s.replayEnabled())
}

// replayRAM — сколько памяти сейчас занимают работающие повторы.
func (s snapshot) replayRAM() uint64 {
	var n uint64
	for _, u := range s.state.Replay {
		if u.Running() {
			n += u.Memory
		}
	}
	return n
}

// recording — мониторы, на которых идёт запись (по имени), и с какого
// момента (самое раннее начало).
func (s snapshot) recording() (outs []string, since time.Time) {
	outs = recording(s.state)
	for _, o := range outs {
		u := s.state.Record[o]
		if since.IsZero() || (!u.Since.IsZero() && u.Since.Before(since)) {
			since = u.Since
		}
	}
	return outs, since
}

// running — мониторы, на которых повтор сейчас пишется.
func (s snapshot) running() []string {
	var outs []string
	for _, o := range s.replayOutputs() {
		if s.state.Replay[o].Running() {
			outs = append(outs, o)
		}
	}
	return outs
}

// backend — что окно делает с системой (в тестах — подделка). Всё, кроме
// save, может ждать systemd и sway: окно зовёт это в фоне.
type backend interface {
	load() (snapshot, error)
	save(change func(*screenspy.Settings) error) (screenspy.Settings, error)
	replaySwitch(output string, on bool) error
	replayRestart(outputs []string) error
	recordStart(outputs []string) error
	recordStop(outputs []string) error
	setKey(a screenspy.Action, combo string) error
}

const (
	// sizeEvery — как часто пересчитывать размер папок: обход папки с видео
	// быстрый, но раз в секунду незачем. Обход большой папки (дом, сетевой
	// диск) долгий — тогда и пауза длиннее, в sizePause раз дольше обхода.
	sizeEvery = 5 * time.Second
	sizePause = 20
	// sizeWait — сколько ждать подсчёта, прежде чем показать окно без него.
	sizeWait = 100 * time.Millisecond
)

// system — настоящий backend.
type system struct {
	mu   sync.Mutex // читает состояние кто-то один
	conn *dbus.Conn // шина пользователя: systemd; nil — не подключились

	sizeMu  sync.Mutex
	sizes   [3]int64
	sizedOf [3]string     // для каких папок посчитано
	sizeAt  time.Time     // когда считать снова
	sizing  chan struct{} // идёт подсчёт; nil — нет
}

func newSystem() *system { return &system{} }

func (b *system) load() (snapshot, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	var s snapshot
	var first error
	keep := func(err error) {
		if first == nil {
			first = err
		}
	}
	var err error
	s.conf, err = screenspy.Load()
	keep(err)
	if b.conn == nil || !b.conn.Connected() {
		b.conn, err = userbus.Connect()
		keep(err)
	}
	if b.conn != nil {
		s.state, err = screenspy.ReadState(b.conn)
		keep(err)
	}
	if s.state.Replay == nil {
		s.state = screenspy.State{Replay: map[string]screenspy.Unit{}, Record: map[string]screenspy.Unit{}}
	}
	s.outputs, err = screenspy.Outputs()
	keep(err)
	s.sizes = b.folderSizes([3]string{s.conf.ShotsDir(), s.conf.RecordDir(), s.conf.ReplayDir()})
	if free := freeRAM(); free > 0 {
		s.ram = free + int64(s.replayRAM())
	}
	return s, first
}

// folderSizes — сколько занимают папки dirs. Считает в фоне: большая папка
// не задерживает окно, до ответа — прошлое число или unknownSize.
func (b *system) folderSizes(dirs [3]string) [3]int64 {
	b.sizeMu.Lock()
	defer b.sizeMu.Unlock()
	if b.sizing == nil && (dirs != b.sizedOf || time.Now().After(b.sizeAt)) {
		if dirs != b.sizedOf {
			b.sizes, b.sizedOf = [3]int64{unknownSize, unknownSize, unknownSize}, dirs
		}
		done := make(chan struct{})
		b.sizing = done
		go func() {
			start := time.Now()
			var n [3]int64
			for i, d := range dirs {
				n[i] = screenspy.DirSize(d)
			}
			b.sizeMu.Lock()
			defer b.sizeMu.Unlock()
			b.sizes, b.sizing = n, nil
			b.sizeAt = time.Now().Add(max(sizeEvery, sizePause*time.Since(start)))
			close(done)
		}()
	}
	if done := b.sizing; done != nil {
		b.sizeMu.Unlock()
		select {
		case <-done:
		case <-time.After(sizeWait):
		}
		b.sizeMu.Lock()
	}
	if dirs != b.sizedOf { // считаются ещё прежние папки
		return [3]int64{unknownSize, unknownSize, unknownSize}
	}
	return b.sizes
}

// freeRAM — сколько памяти свободно (MemAvailable); неизвестно — 0.
func freeRAM() int64 {
	b, _ := os.ReadFile("/proc/meminfo")
	for line := range strings.Lines(string(b)) {
		var kb int64
		if n, _ := fmt.Sscanf(line, "MemAvailable: %d kB", &kb); n == 1 {
			return kb * 1024
		}
	}
	return 0
}

func (b *system) save(change func(*screenspy.Settings) error) (screenspy.Settings, error) {
	return screenspy.Update(change)
}

func (b *system) replaySwitch(output string, on bool) error { return replaySwitch(output, on) }

// replayRestart — перезапустить работающие повторы, чтобы они взяли новые
// параметры. Буфер при этом начинается заново.
func (b *system) replayRestart(outputs []string) error {
	args := []string{"try-restart"}
	for _, o := range outputs {
		args = append(args, screenspy.ReplayUnit(o))
	}
	return systemctl(args...)
}

func (b *system) recordStart(outs []string) error { return recordStartAll(outs) }
func (b *system) recordStop(outs []string) error  { return recordStopAll(outs) }

func (b *system) setKey(a screenspy.Action, combo string) error { return keySet(string(a), combo) }
