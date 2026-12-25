package main

import (
	"cmp"
	"math"
	"slices"
	"time"
)

// Запуск графа: открыли его вкладку — на пустой сетке резко, пачками появляются файлы,
// сектор за сектором, с заминками, как при настоящей загрузке; внизу растёт счёт. Пока
// раскладка не готова, файлов видно не больше, чем она успела: на слабом компьютере
// это и есть ход работы. Клавиша, щелчок или колесо над графом — показать всё сразу.
// Возврат из файла (Ctrl+Z) запуска не повторяет.

// GraphTick — шаг запуска; весь запуск — 16 шагов, 0,4 секунды.
const GraphTick = 25 * time.Millisecond

// graphBoot — сколько появляется за каждый шаг, в долях; 0 — заминка.
var graphBoot = [...]int{2, 3, 0, 4, 6, 0, 13, 1, 12, 9, 0, 0, 23, 3, 10, 6}

// graphQueue — какой по счёту появляется точка: группа за группой, большие — первыми, а
// в группе — от самых связанных.
func (d graphData) queue() []int32 {
	size, first := map[int32]int{}, map[int32]int32{}
	for i, g := range d.group {
		if size[g]++; size[g] == 1 {
			first[g] = int32(i)
		}
	}
	list := slices.Clone(d.order)
	slices.SortStableFunc(list, func(a, b int32) int {
		a, b = d.group[a], d.group[b]
		return cmp.Or(size[b]-size[a], int(first[a]-first[b]))
	})
	rank := make([]int32, len(list))
	for n, i := range list {
		rank[i] = int32(n)
	}
	return rank
}

// booted — сколько точек уже появилось.
func (g *graph) booted() int {
	n := len(g.paths)
	if !g.boot {
		return n
	}
	if g.started.IsZero() {
		return 0
	}
	sum, all, last := 0, 0, int(time.Since(g.started)/GraphTick)
	for i, x := range graphBoot {
		if all += x; i <= last {
			sum += x
		}
	}
	return int(float64(n) * min(float64(sum)/float64(all), g.ready))
}

// bootStep — запуск идёт: начать его, закончить или узнать, через сколько следующий
// шаг.
func (g *graph) bootStep() time.Duration {
	if g.started.IsZero() {
		g.started = time.Now()
	}
	past := time.Since(g.started)
	if g.boot = g.ready < 1 || past < GraphTick*time.Duration(len(graphBoot)); !g.boot {
		return 0
	}
	return GraphTick - past%GraphTick
}

// progress — какая доля раскладки позади.
func (s *graphSim) progress() float64 {
	if s.done() {
		return 1
	}
	moving := 1 - float64(s.live)/float64(max(s.long, 1)) // сперва движется, потом остывает
	cooling := math.Log(graphStart/s.alpha) / math.Log(graphStart/graphStop)
	return min(max((moving+cooling)/2, 0), 0.99)
}
