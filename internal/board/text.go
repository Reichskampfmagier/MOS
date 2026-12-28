package board

import (
	"unicode"

	"github.com/charmbracelet/x/ansi"
)

// Текст карточки переносится по словам в её ширину; высота — сколько строк вышло.

// Pad — поле слева и справа от текста, в знаках; сверху и снизу — вдвое меньше строки.
const Pad = 1

// Line — строка карточки: знаки text[From:To]. Hard — за ней перевод строки из текста.
type Line struct {
	From, To int
	Hard     bool
}

// RuneW — сколько клеток занимает знак.
func RuneW(r rune) int {
	if r >= 0x20 && r < 0x7f || r >= 0x400 && r < 0x482 { // латиница и кириллица — без таблиц
		return 1
	}
	if r == '\t' {
		return 1
	}
	return ansi.StringWidth(string(r))
}

// Wrap — text строками не шире w знаков. Пробел, на котором перенесли, остаётся в конце
// строки и может вылезти за край: он не виден. Строка всегда есть хотя бы одна.
func Wrap(text []rune, w int) []Line {
	w = max(w, 1)
	var out []Line
	from, wide, last := 0, 0, -1 // last — где строку можно перенести
	for i := 0; i < len(text); i++ {
		r := text[i]
		if r == '\n' {
			out = append(out, Line{from, i, true})
			from, wide, last = i+1, 0, -1
			continue
		}
		n := RuneW(r)
		if unicode.IsSpace(r) {
			wide += n
			last = i + 1
			continue
		}
		if wide+n > w && i > from {
			at := i
			if last > from {
				at = last
			}
			out = append(out, Line{from, at, false})
			from, last, wide = at, -1, 0
			for _, q := range text[from:i] {
				wide += RuneW(q)
			}
		}
		wide += n
	}
	return append(out, Line{from, len(text), false})
}

// TextW — ширина текста карточки шириной w.
func TextW(w float64) int { return max(int(w)-2*Pad, 1) }

// Lead — сколько знаков пусто слева от строки l текста шириной w: у карточки по центру —
// половина лишнего места. Пробел, на котором перенесли, не в счёт.
func (a Align) Lead(text []rune, l Line, w int) int {
	if a != TextCenter {
		return 0
	}
	n := 0
	for i := l.From; i < l.To; i++ {
		n += RuneW(text[i])
	}
	for i := l.To; n > w && i > l.From && unicode.IsSpace(text[i-1]); i-- {
		n -= RuneW(text[i-1])
	}
	return max((w-n)/2, 0)
}

// Height — высота карточки в строках.
func (c Card) Height() float64 { return float64(len(Wrap([]rune(c.Text), TextW(c.W)))) + 1 }
