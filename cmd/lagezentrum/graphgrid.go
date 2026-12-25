package main

import (
	"fmt"
	"math"
)

// Сетка под графом и шкалы по краям: слева и внизу — координаты её линий, как у
// бортовой карты. Линии прямые, в один пиксель и без сглаживания: рисуются и сжимаются
// почти даром.
//
// Счёт — шестнадцатеричный, и клетка при удалении растёт вчетверо, поэтому числа на
// шкалах всегда круглые.

const (
	gridCell  = 2.0           // клетка сетки — не мельче, в строках
	gridMore  = 4             // во столько раз клетка укрупняется; каждая такая линия ярче
	gridUnit  = LinkLen / 4.0 // единица шкал
	gridFaint = 0.2           // яркость линий сетки от яркости связи
	gridBold  = 0.36
	gridName  = 3.0  // клетка не меньше (в строках) — подписаны все линии, а не только яркие
	gridMark  = 0.3  // засечки шкал, в строках
	gridNameH = 0.62 // высота цифр
)

// gridLine — линия сетки: где она на картинке и какое место отмечает.
type gridLine struct {
	at   int
	unit int // в единицах шкалы
	c    uint8
	bold bool
}

// grid — линии сетки: стоячие и лежачие. Клетки при любом масштабе примерно одной
// величины: приближают — между линиями проступают новые.
func (f graphFrame) grid(edge uint8) (stand, lie []gridLine) {
	least := gridCell * float64(f.ch) / f.view.zoom / gridUnit
	step := math.Pow(gridMore, max(math.Ceil(math.Log(least)/math.Log(gridMore)), 0))
	fresh := min(max(math.Log(step/least)/math.Log(gridMore), 0), 1) // 0 — мелкие линии только проступают
	faint, bold := uint8(float64(edge)*gridFaint*fresh), uint8(float64(edge)*(gridFaint+(gridBold-gridFaint)*fresh))
	lines := func(mid float64, size int) (out []gridLine) {
		half := float64(size) / 2 / f.view.zoom
		for i := math.Ceil((mid - half) / gridUnit / step); i*step*gridUnit <= mid+half; i++ {
			l := gridLine{int((i*step*gridUnit-mid)*f.view.zoom + float64(size)/2), int(i * step), faint, math.Mod(i, gridMore) == 0}
			if l.bold {
				l.c = bold
			}
			out = append(out, l)
		}
		return out
	}
	return lines(f.view.x, f.cols*f.cw), lines(f.view.y, f.rows*f.ch)
}

// drawGrid — сама сетка; up — на сколько полоса k ниже начала картинки.
func (k *ink) drawGrid(stand, lie []gridLine, up int) {
	for _, l := range stand {
		k.rule(true, l.at, 0, k.h, l.c, 0, 0)
	}
	for _, l := range lie {
		k.rule(false, l.at-up, 0, k.w, l.c, 0, 0)
	}
}

// rule — прямая в один пиксель: стоячая или лежачая, на месте at, от from до to. dash
// больше нуля — пунктир: столько пикселей есть, столько нет, считая от zero.
func (k *ink) rule(stand bool, at, from, to int, c uint8, dash, zero int) {
	across, long, step, side := k.h, k.w, 1, k.w
	if stand {
		across, long, step, side = k.w, k.h, k.w, 1
	}
	if at < 0 || at >= across || c == 0 {
		return
	}
	for i := max(from, 0); i < min(to, long); i++ {
		if dash > 0 && ((i-zero)%(2*dash)+2*dash)%(2*dash) >= dash {
			continue
		}
		if p := &k.pix[at*side+i*step]; *p < c {
			*p = c
		}
	}
}

// drawScales — шкалы: засечка у каждой линии сетки и её координата.
func (f graphFrame) drawScales(k *ink, stand, lie []gridLine, c graphInks, names *graphNames) {
	px := max(int(float64(f.ch)*gridNameH), 6)
	cw, mark := names.charW(px), max(int(float64(f.ch)*gridMark), 2)
	corner := int(5*cw) + 2*mark // угол, где шкалы сходятся, пуст
	every := len(stand) > 1 && float64(stand[1].at-stand[0].at) >= gridName*float64(f.ch)
	put := func(l gridLine, x, y func(w float64) float64) {
		if !l.bold && !every {
			return
		}
		text := gridText(l.unit)
		w := float64(len(text)) * cw
		k.name(graphLabel{x0: x(w), y0: y(w)}, names.pic(text, px, int(math.Ceil(w))), c.edge)
	}
	is := func(v float64) func(float64) float64 { return func(float64) float64 { return v } }
	for _, l := range stand {
		if l.at < corner || l.at > k.w-corner/2 {
			continue
		}
		put(l, func(w float64) float64 { return float64(l.at) - w/2 }, is(float64(k.h-mark-px)))
		k.rule(true, l.at, k.h-mark, k.h, c.edge, 0, 0)
	}
	for _, l := range lie {
		if l.at < px || l.at > k.h-corner/2 {
			continue
		}
		put(l, is(float64(mark)+cw/2), is(float64(l.at-px/2)))
		k.rule(false, l.at, 0, mark, c.edge, 0, 0)
	}
}

// gridText — координата на шкале.
func gridText(unit int) string {
	if unit < 0 {
		return fmt.Sprintf("-%03X", -unit)
	}
	return fmt.Sprintf("%04X", unit)
}
