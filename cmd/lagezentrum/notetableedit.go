package main

import (
	"fmt"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"mos/internal/theme"
)

// Правка таблицы в заметке (notetable.go). Каждое действие — новые строки файла на
// месте прежних, одним шагом общей с текстом отмены: переписываются только те, что
// изменились. На экране — сразу, Neovim сверяет прежние строки и меняет текст.

const (
	askRow   = "delete?"
	askTable = "delete table?"
)

// noteSet — строки [from, to) таблицы становятся lines, курсор — на строке row.
func (m model) noteSet(t *noteTable, from, to int, lines []string, row int) {
	n := m.notes
	old := slices.Clone(t.raw[from:to])
	t.raw = slices.Concat(t.raw[:from], lines, t.raw[to:])
	n.seq++
	n.edited, n.path = n.seq, t.path
	if len(t.raw) < noteFirst {
		n.drop()
		n.id = 0
		delete(n.all, t.id)
	} else {
		t.parse()
		n.row = row
		n.clamp()
	}
	m.ed.lua("lagezentrum_table_set(...)", n.seq, t.id, from, to, old, append([]string{}, lines...), row)
}

// noteRows — переписать каждую строку: change меняет её ячейки.
func (m model) noteRows(t *noteTable, change func(row int, cells []string) []string) {
	lines := make([]string, len(t.cells))
	for i, c := range t.cells {
		lines[i] = t.line(i, change(i, slices.Clone(c)))
	}
	m.noteSet(t, 0, len(t.raw), lines, m.notes.row)
}

// noteEditKey — клавиша правки, в write.
func (m model) noteEditKey(t *noteTable, msg tea.KeyPressMsg, k string) (model, tea.Cmd, bool) {
	n := m.notes
	if n.field != nil {
		mm, cmd := m.noteFieldKey(t, msg, k)
		return mm, cmd, true
	}
	if n.ask != "" {
		if k == "x" {
			return m, nil, true // повторное нажатие ничего не меняет
		}
		n.ask = ""
		if k == "enter" {
			m.noteDelete(t)
		}
		return m, nil, true
	}
	if !m.write() {
		return m, nil, false
	}
	switch k {
	case "enter":
		return m, m.noteStart(t), true
	case "ctrl+a":
		if n.row == 0 {
			return m, m.noteNewColumn(t), true
		}
		return m, m.noteNewRow(t), true
	case "x": // не буква: значение на x начинают с Enter
		m.err, n.ask = "", askRow
		if n.row == 0 && n.width() == t.cols {
			n.ask = askTable
		}
	case "delete":
		m.noteClear(t)
	case "ctrl+x":
		if s := n.copied(t); s != "" {
			m.noteClear(t)
			return m, copyText(s), true
		}
	case "ctrl+v":
		id, row, col := n.id, n.row, n.leftmost()
		return m, func() tea.Msg {
			text, err := clipPaste()
			if err != nil {
				return clipErrMsg{err}
			}
			return notePasteMsg{id, row, col, text}
		}, true
	case "ctrl+z":
		m.noteUndo("undo")
	case "ctrl+shift+z":
		m.noteUndo("redo")
	case "alt+up", "alt+down":
		m.noteMoveRow(t, map[string]int{"alt+up": -1, "alt+down": 1}[k])
	case "alt+left", "alt+right":
		if n.row != 0 { // в соседнюю зону
			return m, nil, false
		}
		m.noteMoveColumn(t, n.col, n.col+map[string]int{"alt+left": -1, "alt+right": 1}[k])
	default:
		if strings.TrimSpace(msg.Text) == "" || msg.Mod&(tea.ModCtrl|tea.ModAlt) != 0 {
			return m, nil, false
		}
		n.run = nil
		return m, m.noteOpen(t, msg.Text), true
	}
	return m, nil, true
}

// width — сколько ячеек выделено; leftmost — самая левая из них.
func (n *noteTables) width() int {
	if n.run == nil {
		return 1
	}
	return max(n.run.from, n.run.to) - min(n.run.from, n.run.to) + 1
}

func (n *noteTables) leftmost() int {
	if n.run == nil {
		return n.col
	}
	return min(n.run.from, n.run.to)
}

// ——— Ввод ———

// noteStart — Enter: править ячейку, а выделены несколько — подряд слева.
func (m model) noteStart(t *noteTable) tea.Cmd {
	n := m.notes
	if n.run != nil {
		n.run.on, n.col = true, n.leftmost()
	}
	return m.noteOpen(t, "")
}

// noteOpen — поле в ячейке под курсором; typed — с какой буквы начали: она заменяет
// старое.
func (m model) noteOpen(t *noteTable, typed string) tea.Cmd {
	n := m.notes
	f := &cellField{was: t.cell(n.row, n.col), text: []rune(typed), picked: time.Now()}
	if typed == "" {
		f.text = []rune(f.was)
	}
	f.pos = len(f.text)
	m.scr.clearMessages()
	n.field, n.ask, n.off = f, "", false
	return m.startTick()
}

// noteSave — записать набранное и закрыть поле.
func (m model) noteSave(t *noteTable) {
	n := m.notes
	f := n.field
	n.field = nil
	if f == nil || n.row >= len(t.cells) || string(f.text) == f.was {
		return
	}
	s := strings.Join(strings.Fields(string(f.text)), " ")
	if s == f.was {
		return
	}
	cells := slices.Clone(t.cells[n.row])
	cells[n.col] = s
	m.noteSet(t, n.row, n.row+1, []string{t.line(n.row, cells)}, n.row)
}

// noteFinish — ввод прерван щелчком или переходом: набранное сохраняется.
func (m model) noteFinish() {
	m.notes.ask = ""
	if n := m.notes; n.field != nil {
		if t := n.all[n.id]; t != nil {
			m.noteSave(t)
		}
		n.field, n.run = nil, nil
	}
}

func (m model) noteFieldKey(t *noteTable, msg tea.KeyPressMsg, k string) (model, tea.Cmd) {
	n := m.notes
	f := n.field
	switch k {
	case "esc":
		n.field, n.run = nil, nil
		return m, nil
	case "enter":
		m.noteSave(t)
		if n.run != nil && n.run.on && n.col < max(n.run.from, n.run.to) {
			n.col++
			return m, m.noteOpen(t, "")
		}
		n.run = nil
		return m, nil
	case "tab", "shift+tab":
		m.noteSave(t)
		if n.run != nil && k == "tab" && n.col >= max(n.run.from, n.run.to) || k == "shift+tab" {
			n.run = nil
		}
		to := n.col + map[string]int{"tab": 1, "shift+tab": -1}[k]
		if to < 0 || to >= t.cols {
			n.run = nil
			return m, nil
		}
		n.col = to
		return m, m.noteOpen(t, "")
	case "home":
		f.pos, f.picked = 0, time.Now()
		return m, nil
	case "end":
		f.pos, f.picked = len(f.text), time.Now()
		return m, nil
	case "delete":
		if f.pos < len(f.text) {
			f.text = slices.Delete(f.text, f.pos, f.pos+1)
			f.picked = time.Now()
		}
		return m, nil
	case "ctrl+c":
		return m, copyText(string(f.text))
	case "ctrl+v":
		return m, func() tea.Msg {
			text, err := clipPaste()
			if err != nil {
				return clipErrMsg{err}
			}
			return noteTypeMsg{f, text}
		}
	}
	if text, pos, ok := theme.EditCaret(msg, f.text, f.pos, CellMax); ok {
		f.text, f.pos, f.picked = text, pos, time.Now()
	}
	return m, nil
}

// noteTypeMsg — вставить text в поле f.
type noteTypeMsg struct {
	f    *cellField
	text string
}

func (m model) noteType(msg noteTypeMsg) model {
	if f := msg.f; f != nil && m.notes.field == f {
		in := []rune(strings.Join(strings.Fields(msg.text), " "))
		in = in[:min(len(in), max(CellMax-len(f.text), 0))]
		f.text = slices.Insert(f.text, f.pos, in...)
		f.pos, f.picked = f.pos+len(in), time.Now()
	}
	return m
}

// noteNew — таблицу вставили: выделены все заголовки, правится первый.
func (m model) noteNew(id int) (model, tea.Cmd) {
	n := m.notes
	t := n.all[id]
	if t == nil || t.path != m.file || !m.write() {
		return m, nil
	}
	n.drop()
	n.id, n.row, n.col, n.off = id, 0, 0, false
	n.run = &noteRun{from: 0, to: t.cols - 1}
	return m, m.noteStart(t)
}

// ——— Строки и столбцы ———

// noteNewRow — пустая строка под курсором: выделена вся, правится первая ячейка.
func (m model) noteNewRow(t *noteTable) tea.Cmd {
	n := m.notes
	at := max(n.row+1, noteFirst)
	m.noteSet(t, at, at, []string{t.line(at, make([]string, t.cols))}, at)
	n.col, n.run = 0, nil
	if t.cols > 1 {
		n.run = &noteRun{from: 0, to: t.cols - 1}
	}
	return m.noteStart(t)
}

// noteNewColumn — столбец справа от курсора: правится название.
func (m model) noteNewColumn(t *noteTable) tea.Cmd {
	n := m.notes
	at := n.col + 1
	m.noteRows(t, func(row int, c []string) []string {
		return slices.Insert(c, at, map[bool]string{true: "---"}[row == 1])
	})
	n.col, n.run = at, nil
	return m.noteOpen(t, "")
}

// noteDelete — убрать строку, а на заголовке — выделенные столбцы; все — таблицу.
func (m model) noteDelete(t *noteTable) {
	n := m.notes
	if n.row >= noteFirst {
		row := n.row
		if row == len(t.raw)-1 {
			row = t.step(row, -1)
		}
		m.noteSet(t, n.row, n.row+1, nil, row)
		n.run = nil
		return
	}
	from, w := n.leftmost(), n.width()
	if w == t.cols {
		m.noteSet(t, 0, len(t.raw), nil, 0)
		return
	}
	n.run = nil
	m.noteRows(t, func(_ int, c []string) []string { return slices.Delete(c, from, from+w) })
	n.col = min(from, t.cols-1)
}

// noteMoveRow — запись под курсором — на место соседней.
func (m model) noteMoveRow(t *noteTable, d int) {
	n := m.notes
	to := n.row + d
	if n.row < noteFirst || to < noteFirst || to >= len(t.raw) {
		return
	}
	a := min(n.row, to)
	m.noteSet(t, a, a+2, []string{t.raw[a+1], t.raw[a]}, to)
	n.run = nil
}

// noteMoveColumn — столбец from — на место to; у края — ничего.
func (m model) noteMoveColumn(t *noteTable, from, to int) {
	if from == to || to < 0 || to >= t.cols {
		return
	}
	m.noteRows(t, func(_ int, c []string) []string { return placed(c, from, to) })
	m.notes.col, m.notes.run = to, nil
}

// noteClear — выделенные ячейки пусты.
func (m model) noteClear(t *noteTable) {
	n := m.notes
	cells := slices.Clone(t.cells[n.row])
	for c := range t.cols {
		if n.picked(c) {
			cells[c] = ""
		}
	}
	if !slices.Equal(cells, t.cells[n.row]) {
		m.noteSet(t, n.row, n.row+1, []string{t.line(n.row, cells)}, n.row)
	}
}

// ——— Вставка ———

// notePasteMsg — вставить text в таблицу id, начиная с ячейки row, col.
type notePasteMsg struct {
	id, row, col int
	text         string
}

// notePaste — ячейки через табуляцию, строки — с новой строки, как из Excel. Строк не
// хватает — добавляются, столбцы — нет: сколько не вошло, сказано внизу. Одно значение
// на несколько выделенных — во все.
func (m model) notePaste(msg notePasteMsg) model {
	n := m.notes
	t := m.noteOn()
	text := strings.TrimRight(strings.ReplaceAll(msg.text, "\r", ""), "\n")
	if t == nil || t.id != msg.id || msg.row >= len(t.raw) || !m.write() || n.field != nil || text == "" {
		return m
	}
	m.err = ""
	var in [][]string
	wide := 0
	for l := range strings.SplitSeq(text, "\n") {
		c := strings.Split(l, "\t")
		wide = max(wide, len(c))
		in = append(in, c)
	}
	if len(in) == 1 && wide == 1 && n.run != nil {
		for range n.width() - 1 {
			in[0] = append(in[0], in[0][0])
		}
		wide = n.width()
	}
	lines, row := slices.Clone(t.raw), msg.row
	for _, c := range in {
		if row >= len(lines) {
			lines = append(lines, "")
		}
		cells := make([]string, t.cols)
		if row < len(t.cells) {
			cells = slices.Clone(t.cells[row])
		}
		for i, s := range c {
			if msg.col+i < t.cols {
				cells[msg.col+i] = strings.Join(strings.Fields(s), " ")
			}
		}
		lines[row] = t.line(row, cells)
		if row++; row == 1 {
			row = noteFirst
		}
	}
	from, to := msg.row, min(row, len(t.raw)) // не дальше того, что задели
	m.noteSet(t, from, to, lines[from:len(lines)-(len(t.raw)-to)], msg.row)
	n.run = nil
	if out := msg.col + wide - t.cols; out > 0 {
		m.err = fmt.Sprintf("%d more columns did not fit", out)
		if out == 1 {
			m.err = "1 more column did not fit"
		}
	}
	return m
}
