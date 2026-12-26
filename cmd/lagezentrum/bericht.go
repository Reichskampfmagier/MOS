package main

import (
	_ "embed"
	"regexp"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"magicos/internal/theme"
)

// Журнал .brht: текст разбит на блоки, у каждого — своё время. Время стоит слева
// от листа, между блоками — линия. Новый блок — Ctrl+Enter, встаёт на своё место
// по времени; Backspace в самом начале блока приклеивает его к предыдущему.
//
// Блоки живут в тексте Neovim (bericht.lua): граница — строка «###### дата
// время». Её клетки помечены (blockMark), как у заголовков (heads.go): вид
// приходит вместе с текстом и не расходится с ним ни в одном кадре. На месте
// границы здесь рисуется разделитель, а время — у строки под ней. План —
// docs/specs/bericht.md.

//go:embed bericht.lua
var berichtLua string

// blockMark — sp клеток границы блока.
const blockMark = headMark + 0x10

// blockEvent — событие «время блока у верхнего края окна» (bericht.lua): как
// topcutEvent, у Neovim такого нет.
const blockEvent = "lagezentrum_block"

const (
	noStamp = "--:--" // у текста нет времени

	// StampW — ширина времени слева от листа, StampGap — зазор между ними.
	StampW   = len(noStamp)
	StampGap = 2

	// StampTextMin — меньше стольких знаков тексту не оставляем: сначала
	// сужаются зазор и край листа.
	StampTextMin = 40
)

// isBericht — файл p — журнал.
func isBericht(p string) bool { return strings.HasSuffix(strings.ToLower(p), ".brht") }

// stampLead — сколько места слева от текста нужно времени: с обычными зазорами и
// в тесноте.
const (
	stampLead      = 1 + StampW + StampGap + PagePad
	stampLeadTight = StampW + 2
)

// stamped — l с местом под время слева от колонки: хватает и так — та же.
func (l layout) stamped() layout {
	lead := stampLead
	if l.editW-lead < StampTextMin {
		lead = stampLeadTight
	}
	if l.textX-l.editX >= lead {
		return l
	}
	l.textX = l.editX + lead
	l.textW = max(min(TextWMax, l.editW-lead), 1)
	l.gridW = l.textW
	return l
}

// blockLine — что рисуется на месте строки сетки журнала.
type blockLine struct {
	sep   bool   // граница: разделитель
	line  bool   // её первая строка — здесь линия (в узкой колонке граница переносится)
	stamp string // здесь начинается блок с этим временем, "" — нет
	mine  bool   // это блок с курсором
}

var stampRe = regexp.MustCompile(`(\d{4}-\d\d-\d\d)\s*(\d\d:\d\d)`)

// stampText — время блока, как оно видно слева.
func stampText(s string) string {
	if x := stampRe.FindStringSubmatch(s); x != nil {
		return x[2]
	}
	return noStamp
}

// setTop — время блока у верхнего края окна Neovim, которое начинается со
// столбца col; stamp не строка — в окне не журнал.
func (s *screen) setTop(col int, stamp any) {
	if t, ok := stamp.(string); ok {
		s.tops[col] = t
	} else {
		delete(s.tops, col)
	}
}

// blocks — строки колонки l; nil — в ней не журнал. cursor — курсор в ней.
func (s *screen) blocks(l layout, cursor bool) []blockLine {
	top, ok := s.tops[l.gridX]
	if !ok {
		return nil
	}
	p := s.part(l)
	out := make([]blockLine, l.h)
	isSep := func(r int) bool {
		return r < len(p.cells) && len(p.cells[r]) > 0 && s.attrs[p.cells[r][0].hl].sp == blockMark
	}
	at := 0 // начало блока с курсором
	for r := 0; r < l.h; r++ {
		if !isSep(r) {
			if r == 0 {
				out[0].stamp = stampText(top)
			}
			continue
		}
		var text strings.Builder
		out[r].line = true
		for ; r < l.h && isSep(r); r++ {
			out[r].sep = true
			for _, c := range p.cells[r] {
				text.WriteString(c.text)
			}
		}
		if r < l.h {
			out[r].stamp = stampText(text.String())
			if r <= s.row {
				at = r
			}
		}
	}
	out[at].mine = cursor
	return out
}

// drawBlocks — разделители поверх строк колонки rows.
func drawBlocks(st theme.Styles, l layout, rows []string, lines []blockLine) {
	for i, b := range lines {
		if !b.sep {
			continue
		}
		rows[i] = pageGap(l.textW, st.PageBg)
		if b.line {
			rows[i] = onPage(tableSep(st, false).Render(strings.Repeat("─", l.textW)), st.PageBg)
		}
	}
}

// stampSide — n клеток слева от строки текста: время блока и край листа.
func stampSide(st theme.Styles, n int, b blockLine) string {
	pad := min(PagePad, max(n-StampW-1, 0))
	gap := max(min(StampGap, n-pad-StampW), 0)
	left := pageGap(n-pad-gap-StampW, nil)
	if b.stamp == "" || n < pad+gap+StampW {
		return pageGap(n-pad, nil) + pageGap(pad, st.PageBg)
	}
	style := lipgloss.NewStyle().Foreground(st.Gray[1])
	if b.mine {
		style = style.Foreground(st.Gray[3])
	}
	return left + style.Render(ansi.Truncate(b.stamp, StampW, "")) + pageGap(gap, nil) + pageGap(pad, st.PageBg)
}
