package main

// sources.go — сбор значений сводки в фоне. У каждого коллектора своя
// горутина: зависшая команда, шина или диск держат только свою строку, а
// остальные обновляются дальше. Опоздавшее значение не теряется — его
// заберёт следующий сбор.

import (
	"context"
	"fmt"
	"os/exec"
	"sync"
	"time"

	"magicos/internal/theme"
)

const (
	// collectWait — сколько сбор ждёт ответов: обычно хватает с запасом.
	collectWait = 300 * time.Millisecond

	// cmdLimit — предел на один ответ чужой программы: команды, шины, sway.
	cmdLimit = 2 * time.Second
)

// firstWait — сколько ждать первых значений до первого кадра: сводка
// появляется сразу целиком, а не рывком. Переменная — для тестов.
var firstWait = 250 * time.Millisecond

// run — вывод чужой команды с пределом времени: не ответила — убита.
func run(limit time.Duration, name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = 200 * time.Millisecond // вывод может держать её потомок
	return cmd.Output()
}

// entry — одна строка сводки: подпись, значение и занятая доля в процентах
// для шкалы (noMeter — шкалы нет).
type entry struct {
	key, val string
	pct      int
}

const noMeter = -1

// entries — строки из значений коллектора: одинаковые схлопнуты («2x …»),
// нескольким разным — подписи с номером: display1, display2. Чужой текст
// чистится здесь, один раз для всех: перевод строки в имени монитора
// сломал бы рамку.
func entries(key string, vals []string) []entry {
	vals = collapse(vals)
	out := make([]entry, len(vals))
	for i, v := range vals {
		k := key
		if len(vals) > 1 {
			k = fmt.Sprintf("%s%d", key, i+1)
		}
		out[i] = entry{key: k, val: theme.Safe(v), pct: noMeter}
	}
	return out
}

// sources — коллекторы и то, что они сейчас делают.
type sources struct {
	cols []collector

	mu    sync.Mutex
	turn  int             // который по счёту сбор
	last  []int           // в котором сборе коллектор запущен; 0 — ещё ни разу
	busy  []chan struct{} // закроется с ответом; nil — ответил
	ready map[int][]entry // ответы, которых модель ещё не видела
}

func newSources(cols []collector) *sources {
	return &sources{cols: cols, last: make([]int, len(cols)), busy: make([]chan struct{}, len(cols)), ready: map[int][]entry{}}
}

// due — пора ли коллектору: первый раз — всегда, потом — через every
// сборов; every = 0 — значение за сеанс не меняется.
func (s *sources) due(i int) bool {
	c := s.cols[i]
	if s.busy[i] != nil || c.fn == nil && c.rows == nil {
		return false
	}
	return s.last[i] == 0 || c.every > 0 && s.turn-s.last[i] >= c.every
}

// collect запускает коллекторы, которым пора, ждёт их не дольше wait и
// отдаёт всё готовое: номер коллектора → строки. Кто ещё не ответил, второй
// раз не запускается; второй сбор ждёт и опоздавших к первому: иначе их
// строки появились бы в открытом окне только через секунду.
func (s *sources) collect(wait time.Duration) map[int][]entry {
	s.mu.Lock()
	s.turn++
	var started []chan struct{}
	for i, c := range s.cols {
		if s.turn == 2 && s.busy[i] != nil {
			started = append(started, s.busy[i])
		}
		if !s.due(i) {
			continue
		}
		done := make(chan struct{})
		s.busy[i], s.last[i] = done, s.turn
		started = append(started, done)
		go func() {
			var out []entry
			if c.rows != nil {
				out = c.rows()
			} else {
				out = entries(c.key, c.fn())
			}
			s.mu.Lock()
			s.busy[i], s.ready[i] = nil, out
			s.mu.Unlock()
			close(done)
		}()
	}
	s.mu.Unlock()

	late := time.After(wait)
waiting:
	for _, done := range started {
		select {
		case <-done:
		case <-late:
			break waiting
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.ready
	s.ready = map[int][]entry{}
	return out
}
