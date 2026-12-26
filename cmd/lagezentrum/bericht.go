package main

import (
	_ "embed"
	"regexp"
	"strings"

	"charm.land/lipgloss/v2"

	"magicos/internal/theme"
)

// Журнал .brht: текст разбит на блоки, у каждого — своё время. Время стоит слева
// от текста, между блоками — линия. Новый блок — Ctrl+Enter, встаёт на своё место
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

	// StampW — ширина времени без даты слева от текста, StampGap — зазор между ними.
	StampW   = len(noStamp)
	StampGap = 6

	// StampTextMin — меньше стольких знаков тексту не оставляем: сначала
	// сужается зазор.
	StampTextMin = 40

	// StampWideMin — если рядом с датой тексту осталось бы меньше, время —
	// короче (berichtside.go).
	StampWideMin = 24
)

// isBericht — файл p — журнал.
func isBericht(p string) bool { return strings.HasSuffix(strings.ToLower(p), ".brht") }

// stamped — l с местом под время look слева от колонки: хватает и так — та же.
func (l layout) stamped(look stampLook) layout {
	l.look = look.fit(l.editW)
	lead := l.look.lead()
	if l.editW-lead < StampTextMin {
		lead = l.look.tight()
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
	stamp string // здесь начинается блок с этим временем (stampText), "" — нет
	mine  bool   // это блок с курсором
}

var stampRe = regexp.MustCompile(`(\d{4}-\d\d-\d\d)\s*(\d\d:\d\d)`)

// stampText — время блока: «2026-12-26 10:42» или noStamp.
func stampText(s string) string {
	if x := stampRe.FindStringSubmatch(s); x != nil {
		return x[1] + " " + x[2]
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
	from := 0 // над текстом — название (title.go)
	for from < l.h-1 {
		if _, ok := p.titleRow(from); !ok {
			break
		}
		from++
	}
	at := from // начало блока с курсором
	for r := from; r < l.h; r++ {
		if !isSep(r) {
			if r == from {
				out[r].stamp = stampText(top)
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

// drawBlocks — разделители поверх строк колонки rows: line — линия, иначе — пустая
// строка.
func drawBlocks(st theme.Styles, l layout, rows []string, lines []blockLine, line bool) {
	for i, b := range lines {
		if !b.sep {
			continue
		}
		rows[i] = spaces(l.textW)
		if b.line && line {
			rows[i] = lipgloss.NewStyle().Foreground(st.Rule).Render(strings.Repeat("─", l.textW))
		}
	}
}

// stampSide — n клеток слева от строки текста: время блока.
func stampSide(st theme.Styles, n int, look stampLook, b blockLine) string {
	gap := look.gap(n) // berichttime.go
	if b.stamp == "" || n < gap+look.w {
		return spaces(n)
	}
	style := lipgloss.NewStyle().Foreground(st.Gray[1])
	if b.mine {
		style = style.Foreground(st.Gray[3])
	}
	return spaces(n-gap-look.w) + style.Render(look.text(b.stamp)) + spaces(gap)
}
