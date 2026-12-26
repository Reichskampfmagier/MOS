package main

import (
	"slices"
	"time"
)

// Запуск графа: открыли его вкладку — на пустых кольцах резко, пачками появляются файлы,
// сектор за сектором по кругу, с заминками, как при настоящей загрузке; внизу растёт
// счёт. Клавиша, щелчок или колесо над графом — показать всё сразу. Возврат из файла
// (Ctrl+Z) запуска не повторяет.

// GraphTick — шаг запуска; весь запуск — 16 шагов, 0,4 секунды.
const GraphTick = 25 * time.Millisecond

// graphBoot — сколько появляется за каждый шаг, в долях; 0 — заминка.
var graphBoot = [...]int{2, 3, 0, 4, 6, 0, 13, 1, 12, 9, 0, 0, 23, 3, 10, 6}

// queue — какой по счёту появляется точка: сектор за сектором, а в нём — от самых
// связанных.
func (d *graphData) queue() []int32 {
	list, rank := slices.Clone(d.order), make([]int32, len(d.order))
	slices.SortStableFunc(list, func(a, b int32) int { return int(d.of[a] - d.of[b]) })
	for n, i := range list {
		rank[i] = int32(n)
		d.sectors[d.of[i]].last = int32(n)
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
	return n * sum / all
}

// bootStep — запуск идёт: начать его, закончить или узнать, через сколько следующий
// шаг.
func (g *graph) bootStep() time.Duration {
	if g.started.IsZero() {
		g.started = time.Now()
	}
	past := time.Since(g.started)
	if g.boot = past < GraphTick*time.Duration(len(graphBoot)); !g.boot {
		return 0
	}
	return GraphTick - past%GraphTick
}
