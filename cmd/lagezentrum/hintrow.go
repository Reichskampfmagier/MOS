package main

import (
	"fmt"
	"image/color"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"magicos/internal/theme"
)

// Ряд клавиш под рамкой. Каждая подпись — под тем, к чему она относится: слева —
// переход в дерево, под текстом — действия панели с фокусом, справа — переход в
// боковое меню и помощь:
//
//	alt+← files          ctrl+b bold    alt+↑↓ heading          alt+→ table   ctrl+h help
//
// Не влезает — убираются последние действия; всё, что здесь не названо, — в помощи
// (Ctrl+H).

// helpHint — помощь: в ряду всегда.
var helpHint = theme.KeyHint{Key: "ctrl+h", Do: "help"}

const (
	HintGap    = 4 // между подписями ряда
	HintMargin = 3 // от края окна: под подписью дерева
)

// hintArrows — стрелки в названиях клавиш: рисуются картинками.
const hintArrows = "←→↑↓"

// arrowKey — ключ картинки стрелки r цвета c.
func (m model) arrowKey(c color.Color, r rune) string {
	return fmt.Sprint("arrow", m.cw, m.ch, c, string(r))
}

// arrows — s, где стрелки — картинки, если они уже у терминала; остальное — видом
// style.
func (m model) arrows(style lipgloss.Style, s string) string {
	if m.cw <= 0 || m.sortPics == nil || !strings.ContainsAny(s, hintArrows) {
		return style.Render(s)
	}
	var b strings.Builder
	from := 0
	for i, r := range s {
		if !strings.ContainsRune(hintArrows, r) {
			continue
		}
		key := m.arrowKey(style.GetForeground(), r)
		if !m.sortPics.Sent(key) {
			continue
		}
		if from < i {
			b.WriteString(style.Render(s[from:i]))
		}
		b.WriteString(theme.PlaceholderRow(m.sortPics.ID(key), 0, 1))
		from = i + len(string(r))
	}
	if from < len(s) {
		b.WriteString(style.Render(s[from:]))
	}
	return b.String()
}

// hint — одна подпись: клавиша ярче действия.
func (m model) hint(st theme.Styles, h theme.KeyHint) string {
	return m.arrows(st.Cursor, h.Key) + lipgloss.NewStyle().Foreground(st.Action).Render(" "+h.Do)
}

func hintW(h theme.KeyHint) int { return ansi.StringWidth(h.Key) + 1 + ansi.StringWidth(h.Do) }

// hintRow — ряд клавиш.
func (m model) hintRow(st theme.Styles) string {
	own, whole := m.actions()
	l := m.layout()
	row := newLineBuf(m.width)
	if !m.open {
		m.putHints(st, row, own, HintMargin, m.width-1)
		return row.String()
	}
	end := m.width - HintMargin + 1 - hintW(helpHint)
	row.put(end, m.hint(st, helpHint), hintW(helpHint))
	from := HintMargin
	if !whole {
		if l.tree { // под деревом — переход в него, из него — обратно к тексту
			h := theme.KeyHint{Key: "alt+←", Do: "files"}
			if m.focus == focusTree {
				h = theme.KeyHint{Key: "alt+→", Do: m.midName()}
			}
			if from+hintW(h) < end {
				row.put(from, m.hint(st, h), hintW(h))
				from += hintW(h) + HintGap
			}
		}
		if l.side {
			h := theme.KeyHint{Key: "alt+→", Do: m.sideName()}
			if m.focus == focusSide {
				h = theme.KeyHint{Key: "alt+←", Do: m.midName()}
			}
			at := end - HintGap - hintW(h)
			if l.open && !l.over {
				at = min(at, l.sideX+2)
			}
			if at >= from {
				row.put(at, m.hint(st, h), hintW(h))
				end = at
			}
		}
	}
	m.putHints(st, row, own, max(from, l.editX+m.axis(l)), end-HintGap)
	return row.String()
}

// putHints — подписи list в столбцах [from, to): сколько влезло. Ни одной — начать
// левее не с чего: ряд остаётся без них.
func (m model) putHints(st theme.Styles, row *lineBuf, list []theme.KeyHint, from, to int) {
	for _, h := range list {
		w := hintW(h)
		if from+w > to {
			return
		}
		row.put(from, m.hint(st, h), w)
		from += w + HintGap
	}
}

// midName — как зовётся середина окна в ряду клавиш, sideName — боковое меню.
func (m model) midName() string {
	switch {
	case m.table() != "":
		return "rows"
	case m.graphOn():
		return "graph"
	}
	return "text"
}

func (m model) sideName() string {
	if m.shownBericht() != nil {
		return "bericht"
	}
	if t := m.shownTable(); t != nil && t.side.row {
		return sideTabs[0]
	}
	return sideTabs[1]
}

// lineBuf — строка, куда подписи кладутся по столбцам слева направо и справа налево.
type lineBuf struct {
	w     int
	parts []linePart
}

type linePart struct {
	x, w int
	s    string
}

func newLineBuf(w int) *lineBuf { return &lineBuf{w: w} }

func (b *lineBuf) put(x int, s string, w int) {
	i := len(b.parts)
	for i > 0 && b.parts[i-1].x > x {
		i--
	}
	b.parts = append(b.parts[:i], append([]linePart{{x, w, s}}, b.parts[i:]...)...)
}

func (b *lineBuf) String() string {
	var out strings.Builder
	x := 0
	for _, p := range b.parts {
		out.WriteString(spaces(p.x-x) + p.s)
		x = max(x, p.x) + p.w
	}
	return ansi.Truncate(out.String(), b.w, "")
}

// axis — столбец колонки текста от начала редактора: с него начинаются имя первой
// вкладки, режим и действия. У таблицы и графа колонки нет — от левого края.
func (m model) axis(l layout) int {
	if m.table() != "" || m.graphOn() || m.file == "" && !l.two {
		return AxisEdge
	}
	return l.on(0).textX - l.editX
}

// AxisEdge — ось, когда колонки текста нет: подписи — вплотную к левому краю.
const AxisEdge = 2
