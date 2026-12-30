package sheet

import (
	"fmt"
	"slices"

	tea "charm.land/bubbletea/v2"

	"mos/internal/theme"
)

// Окошко формата: вид выделенных ячеек. Каждая строка раскрывает список; выбранное
// видно сразу, окошко остаётся.

type formatWin struct {
	sel  int
	list *theme.Choice // раскрытый список
}

const (
	winType = iota
	winDecimals
	winCurrency
	winBold
	winAlign
	winRows
)

var winNames = [winRows]string{"type", "decimals", "currency", "bold", "align"}

var aligns = []string{"auto", "left", "center", "right"}

// winDecimalsMax — больше знаков в списке не предлагается.
const winDecimalsMax = 6

// options — варианты строки i и какой сейчас стоит.
func (f Format) options(i int) (list []string, now int) {
	switch i {
	case winType:
		return Types, int(f.Type)
	case winDecimals:
		for n := 0; n <= winDecimalsMax; n++ {
			list = append(list, fmt.Sprint(n))
		}
		return list, f.Decimals
	case winCurrency:
		return Currencies, slices.Index(Currencies, f.Currency)
	case winBold:
		return []string{"off", "on"}, map[bool]int{true: 1}[f.Bold]
	}
	return aligns, max(slices.Index(aligns, f.Align), 0)
}

// fits — строка i к такому виду подходит.
func (f Format) fits(i int) bool {
	switch i {
	case winDecimals:
		return f.Type == Number || f.Type == Money || f.Type == Percent
	case winCurrency:
		return f.Type == Money
	}
	return true
}

// set — выбран вариант n строки i. whole — среди чисел нет дробей.
func (f *Format) set(i, n int, whole bool) {
	switch i {
	case winType:
		counts := f.fits(winDecimals)
		f.Type = Type(n)
		switch {
		case !f.fits(winDecimals):
			f.Decimals = 0
		case f.Type == Money && !counts:
			f.Decimals = 2
		case !counts && !whole:
			f.Decimals = 2
		}
		if f.Currency = ""; f.Type == Money {
			f.Currency = Currencies[0]
		}
	case winDecimals:
		if f.fits(i) {
			f.Decimals = n
		}
	case winCurrency:
		if f.fits(i) {
			f.Currency = Currencies[n]
		}
	case winBold:
		f.Bold = n == 1
	case winAlign:
		if f.Align = aligns[n]; n == 0 {
			f.Align = ""
		}
	}
}

// look — вид, который показывает окошко: первой ячейки выделенного.
func (t *Tab) look() Format {
	p, c := t.now(), t.selected().A
	if t.whole == Cells {
		c = p.anchor(c)
	} else if t.whole == Columns {
		id, _ := t.doc.f.GetColStyle(p.name, colName(c.Col))
		return t.doc.formatOf(id)
	} else {
		c.Col = min(p.last().Col+1, MaxCols)
	}
	return t.doc.format(p, c)
}

// mixed — какие строки окошка у выделенных ячеек разные.
func (t *Tab) mixed() (out [winRows]bool) {
	key := lookKey{t.doc, t.rev.Load(), t.page, t.selected(), t.whole}
	if t.mix.key == key {
		return t.mix.rows
	}
	p, f := t.now(), t.look()
	ids := map[int]bool{}
	see := func(id int, err error) {
		if err != nil || ids[id] {
			return
		}
		ids[id] = true
		g := t.doc.formatOf(id)
		for i := range out {
			_, a := f.options(i)
			_, b := g.options(i)
			out[i] = out[i] || a != b
		}
	}
	r, end := t.selected(), p.last()
	if t.whole == Columns {
		for c := r.A.Col; c <= r.B.Col; c++ {
			see(t.doc.f.GetColStyle(p.name, colName(c)))
		}
	}
	for row := r.A.Row; row <= min(r.B.Row, end.Row+1); row++ { // ниже и правее данных всё одинаково
		for col := r.A.Col; col <= min(r.B.Col, end.Col+1); col++ {
			if c := (Ref{col, row}); p.anchor(c) == c {
				see(t.doc.styleAt(p, c))
			}
		}
	}
	t.mix.key, t.mix.rows = key, out
	return out
}

// lookKey — для чего посчитано mixed: окошко рисуется много раз в секунду.
type lookKey struct {
	doc   *Book
	rev   int64
	page  string
	sel   Range
	whole Whole
}

func (t *Tab) winKey(k string) tea.Cmd {
	w := t.win
	if w.list != nil {
		n, done := w.list.Press(k)
		if done {
			w.list = nil
		}
		if n >= 0 {
			return t.reformat(w.sel, n)
		}
		return nil
	}
	switch k {
	case "esc", "backspace", "ctrl+b":
		t.win = nil
	case "up":
		w.sel = (w.sel + winRows - 1) % winRows
	case "down":
		w.sel = (w.sel + 1) % winRows
	case "enter", "f":
		f := t.look()
		if !f.fits(w.sel) {
			return nil
		}
		list, now := f.options(w.sel)
		w.list = &theme.Choice{Sel: max(now, 0), Now: now}
		if t.mixed()[w.sel] { // зелёного нет ни у кого
			w.list.Now = -1
		}
		for _, s := range list {
			w.list.Items = append(w.list.Items, theme.ChoiceItem{Label: s})
		}
	case "ctrl+z", "ctrl+shift+z":
		return t.back(k == "ctrl+shift+z")
	}
	return nil
}

// reformat — выбран вариант n строки i: у всего выделенного меняется только она.
func (t *Tab) reformat(i, n int) tea.Cmd {
	r, whole := t.selected(), t.whole
	size := (r.B.Row - r.A.Row + 1) * (r.B.Col - r.A.Col + 1)
	if whole == Cells && size > MaxCopy {
		t.note = "too many cells"
		return nil
	}
	b, p, page := t.doc, t.now(), t.page
	round, scale := true, 1.0
	if i == winType && Type(n) == Percent {
		scale = 100
	}
	exact := func(v float64) bool { v = precise(v * scale); return v == float64(int64(v)) }
	_ = p.each(r, func(c Ref) error {
		if b.isNumber(p, c) {
			raw, _ := b.f.GetCellValue(p.name, c.String(), rawValue)
			v, _ := parseFloat(raw)
			round = round && exact(v)
		} else if _, ok := p.formulas[c]; ok {
			if v, err := parseFloat(p.values[c].raw); err == nil {
				round = round && exact(v)
			}
		}
		return nil
	})
	return t.try(func(b *Book) error {
		return b.reformat(b.page(page), r, whole, func(f *Format) { f.set(i, n, round) })
	})
}

func (w *formatWin) hints() []theme.KeyHint {
	if w.list != nil {
		return theme.ChoiceHints
	}
	return []theme.KeyHint{{Key: "↑↓", Do: "move"}, {Key: "enter", Do: "open"}, {Key: "ctrl+z", Do: "undo"}, {Key: "esc", Do: "close"}}
}

// height — строк в окошке, с рамкой.
func (w *formatWin) height() int {
	n := winRows + 2
	if w.list != nil {
		n += len(w.list.Items)
	}
	return n
}

// winInner — ширина окошка без рамки.
const winInner = 28

// winBox — окошко строками.
func (t *Tab) winBox(st theme.Styles) []string {
	f, w, mixed := t.look(), t.win, t.mixed()
	var rows []string
	for i, name := range winNames {
		list, now := f.options(i)
		value := "—"
		if now >= 0 && now < len(list) {
			value = list[now]
		} else if i == winDecimals {
			value = fmt.Sprint(f.Decimals)
		}
		mark, label, text := " ", st.Row, st.Selected
		if i == w.sel {
			mark, label = st.Cursor.Render(theme.GlyphCursor), st.Selected
		}
		if !f.fits(i) {
			label, text, value = st.Dim, st.Dim, "—"
		} else if mixed[i] {
			value = "mixed"
		}
		row := " " + mark + " " + label.Render(fmt.Sprintf("%-11s", name)) + text.Render(value)
		switch {
		case i == w.sel && w.list != nil:
			row = st.Origin(row, winInner)
		case i == w.sel:
			row = st.RowOn(theme.Inactive, row, winInner)
		}
		if rows = append(rows, row); i == w.sel && w.list != nil {
			rows = append(rows, st.ChoiceLines(*w.list, winInner)...)
		}
	}
	top := st.Tabs([]theme.Tab{{Name: "format " + theme.Safe(t.address())}}, -1, winInner)
	return splitLines(st.Panel(winInner+2, top, rows, st.FrameLine(winInner)))
}

// winClick — строка окошка под мышью: строка настройки или вариант списка.
func (t *Tab) winClick(y int) tea.Cmd {
	w := t.win
	i := y - 1 // под верхней рамкой
	if w.list != nil {
		from := w.sel + 1
		if i >= from && i < from+len(w.list.Items) {
			w.list.Sel = i - from
			return t.winKey("enter")
		}
		if i >= from {
			i -= len(w.list.Items)
		}
		w.list = nil
	}
	if i >= 0 && i < winRows {
		w.sel = i
		return t.winKey("enter")
	}
	return nil
}
