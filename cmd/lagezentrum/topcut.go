package main

import _ "embed"

// Прокрутка по строкам экрана. Абзац в заметке — одна строка Neovim, сколько бы
// строк на экране он ни занимал. По умолчанию Neovim листает целыми строками, и
// длинный абзац проскакивал весь за один шаг колеса. С smoothscroll (init.lua)
// шаг всегда одинаков, а абзац может быть разрезан верхним краем окна; начало
// такого Neovim закрывает знаком «<<<». Настоящие знаки присылает topcut.lua —
// во время перерисовки, — и в сетку они ложатся последними в том же кадре.

//go:embed topcut.lua
var topcutLua string

// topcutEvent — событие со знаками под «<<<»: его добавляет в кадр сам
// Lagezentrum (editor.redraw), у Neovim такого нет.
const topcutEvent = "lagezentrum_topcut"

// topcut — поставить на место знаки cells с клетки (row, col): каждый —
// [знак, вид]. Номера их видов — отрицательные: у Neovim таких нет.
func (s *screen) topcut(row, col int, cells []any) {
	if row < 0 || row >= len(s.cells) {
		return
	}
	line := s.cells[row]
	for i, c := range cells {
		p, _ := c.([]any)
		if len(p) < 2 || col+i < 0 || col+i >= len(line) {
			continue
		}
		m, _ := p[1].(map[string]any)
		line[col+i] = cell{text: toStr(p[0]), hl: s.ownAttr(parseHl(m))}
	}
}

// parseHl — оформление из nvim_get_hl: цвета там названы короче, чем в
// hl_attr_define.
func parseHl(m map[string]any) hlAttr {
	long := map[string]any{}
	for k, v := range m {
		switch k {
		case "fg":
			k = "foreground"
		case "bg":
			k = "background"
		case "sp":
			k = "special"
		}
		long[k] = v
	}
	return parseAttr(long)
}

// ownAttr — номер своего оформления a; одинаковым — один номер.
func (s *screen) ownAttr(a hlAttr) int {
	for id := -1; ; id-- {
		have, ok := s.attrs[id]
		if !ok {
			s.attrs[id] = a
		}
		if !ok || have == a {
			return id
		}
	}
}
