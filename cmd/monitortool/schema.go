package main

import (
	"math"
	"strconv"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// Схема: мониторы прямоугольниками в настоящих пропорциях. Клетка терминала
// вдвое выше своей ширины.

// box — монитор на схеме, в клетках.
type box struct {
	id             int
	x0, y0, x1, y1 int // x1 и y1 — уже за краем
}

// boxes раскладывает мониторы по полю w×h клеток.
func boxes(p places, w, h int) []box {
	p = p.normal()
	b := p.bounds()
	if b.W <= 0 || b.H <= 0 {
		return nil
	}
	k := min(float64(w)/float64(b.W), float64(2*h)/float64(b.H))
	cell := func(v int, k float64) int { return int(math.Round(float64(v) * k)) }
	var out []box
	for _, i := range p.order() {
		r := p[i]
		out = append(out, box{i, cell(r.X, k), cell(r.Y, k/2), cell(r.right(), k), cell(r.bottom(), k/2)})
	}
	return out
}

// schema — строки схемы; selected ярче остальных. lines — что написать в
// прямоугольнике монитора.
func (m *model) schema(p places, selected, w, h int, lines func(int) []string) []string {
	type cell struct {
		r   string
		sel bool
		txt bool
	}
	bs := boxes(p, w, h)
	cols, rows := 0, 0
	for _, b := range bs {
		cols, rows = max(cols, b.x1), max(rows, b.y1)
	}
	grid := make([][]cell, rows)
	for y := range grid {
		grid[y] = make([]cell, cols)
	}
	for _, b := range bs {
		sel := b.id == selected
		put := func(x, y int, r string, txt bool) {
			if y < rows && x < cols && x < b.x1 && y < b.y1 {
				grid[y][x] = cell{r, sel, txt}
			}
		}
		r, d := b.x1-1, b.y1-1
		for x := b.x0; x <= r; x++ {
			put(x, b.y0, "─", false)
			put(x, d, "─", false)
		}
		for y := b.y0; y <= d; y++ {
			put(b.x0, y, "│", false)
			put(r, y, "│", false)
		}
		put(b.x0, b.y0, "┌", false)
		put(r, b.y0, "┐", false)
		put(b.x0, d, "└", false)
		put(r, d, "┘", false)
		for i, l := range lines(b.id) {
			y := b.y0 + 1 + i
			room := r - b.x0 - 3
			if i > 0 && ansi.StringWidth(l) > room {
				continue // обрезок разъёма или разрешения ничего не говорит
			}
			if i == 0 && room < 5 {
				l, _, _ = strings.Cut(l, " ") // тесно — только номер
			}
			if y < d && room > 0 {
				x := b.x0 + 2
				for _, g := range ansi.Truncate(l, room, "…") {
					put(x, y, string(g), true)
					x++
				}
			}
		}
	}
	st := m.st
	out := make([]string, rows)
	for y, row := range grid {
		var b strings.Builder
		for _, c := range row {
			fg := st.Line
			switch {
			case c.r == "":
				b.WriteString(" ")
				continue
			case c.txt && c.sel:
				fg = st.Bright
			case c.txt:
				fg = st.Gray[1]
			case c.sel:
				fg = st.Gray[3]
			}
			b.WriteString(lipgloss.NewStyle().Foreground(fg).Render(c.r))
		}
		out[y] = b.String()
	}
	return out
}

// boxLines — подпись монитора на схеме: номер, имя, разрешение; в меню
// столов — его столы.
func (m *model) boxLines(share map[int]int, size int) func(int) []string {
	s := m.cur()
	return func(i int) []string {
		second := s.Mons[i].Output
		if share != nil {
			second = desksText(size, share[i])
		}
		return []string{strconv.Itoa(i+1) + " " + s.Mons[i].Name, second, s.Conf[i].resText()}
	}
}
