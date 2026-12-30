package sheet

import (
	"encoding/csv"
	"slices"
	"strings"
)

// Правки книги и их отмена. Отмена — прежний файл целиком: чего программа не
// показывает, она так тоже вернёт в точности.

// undoRoom — больше этого прежние файлы вместе не занимают; самые старые уходят.
const undoRoom = 64 << 20

// doc — книга с историей.
type doc struct {
	*Book
	undo, redo []version
	depth      func() int // сколько действий помнить
}

// version — книга до правки и где была правка.
type version struct {
	data []byte
	page string
	sel  Range
}

func newDoc(data []byte, depth func() int) (*doc, error) {
	b, err := Load(data)
	if err != nil {
		return nil, err
	}
	return &doc{Book: b, depth: depth}, nil
}

// do — правка fn у выделенного sel страницы page; не вышла — книга прежняя.
func (d *doc) do(on string, sel Range, fn func(b *Book) error) error {
	was, err := d.Bytes()
	if err != nil {
		return err
	}
	if err := d.try(fn); err != nil {
		if e := d.load(was); e != nil { // могла измениться наполовину
			return e
		}
		return err
	}
	d.undo = append(d.undo, version{was, on, sel})
	d.redo = nil
	d.trim()
	return nil
}

// try — правка fn; библиотека на испорченном файле падает.
func (b *Book) try(fn func(b *Book) error) (err error) {
	defer func() {
		if recover() != nil {
			b.data, err = nil, errDamaged
		}
	}()
	if err := fn(b); err != nil {
		return err
	}
	return b.tableHeads()
}

func (d *doc) trim() {
	if n := len(d.undo) - d.depth(); n > 0 {
		d.undo = slices.Delete(d.undo, 0, n)
	}
	size := 0
	for i := len(d.undo) - 1; i >= 0; i-- {
		if size += len(d.undo[i].data); size > undoRoom {
			d.undo = slices.Delete(d.undo, 0, i+1)
			return
		}
	}
}

// load — книга из data.
func (d *doc) load(data []byte) error {
	b, err := Load(data)
	if err != nil {
		return err
	}
	d.Book = b
	return nil
}

// replace — чужой файл data вместо книги; она остаётся в отмене.
func (d *doc) replace(data []byte, page string, sel Range) error {
	was, err := d.Bytes()
	if err != nil {
		return err
	}
	if err := d.load(data); err != nil {
		return err
	}
	d.undo = append(d.undo, version{was, page, sel})
	d.redo = nil
	d.trim()
	return nil
}

// keepValues — посчитанное в книге was остаётся у формул, которые не изменились.
func (b *Book) keepValues(was *Book) {
	for _, p := range b.pages {
		q := was.page(p.name)
		if q == nil {
			continue
		}
		for c, f := range p.formulas {
			if v, ok := q.values[c]; ok && q.formulas[c] == f {
				p.values[c] = v
			}
		}
	}
}

// back — отменить, а с again — вернуть отменённое; ok — false: нечего.
func (d *doc) back(again bool) (v version, ok bool, err error) {
	from, to := &d.undo, &d.redo
	if again {
		from, to = to, from
	}
	n := len(*from)
	if n == 0 {
		return v, false, nil
	}
	now, err := d.Bytes()
	if err != nil {
		return v, false, err
	}
	v = (*from)[n-1]
	if err := d.load(v.data); err != nil {
		return v, false, err
	}
	*from = (*from)[:n-1]
	*to = append(*to, version{now, v.page, v.sel})
	return v, true, nil
}

// each — занятые ячейки r по строкам.
func (p *page) each(r Range, fn func(c Ref) error) error {
	end := p.last()
	for row := r.A.Row; row <= min(r.B.Row, end.Row); row++ {
		for col := r.A.Col; col <= min(r.B.Col, end.Col); col++ {
			if c := (Ref{col, row}); p.used[c] {
				if err := fn(c); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// wipe — очистить ячейки r; вид остаётся.
func (b *Book) wipe(p *page, r Range) error {
	for _, a := range p.arrays { // массив стирается только целиком
		if a.meets(r) && !(r.has(a.A) && r.has(a.B)) {
			return errArray
		}
	}
	for c, a := range p.arrays {
		if a.meets(r) {
			delete(p.arrays, c)
		}
	}
	return p.each(r, func(c Ref) error { return b.setText(p, c, "") })
}

// ——— Буфер обмена ———

// clip — скопированные ячейки. Text уходит в общий буфер обмена: пока там он же,
// вставляются ячейки с формулами и видом, иначе — чужой текст.
type clip struct {
	Text string
	rows [][]clipCell
	from Ref
	cut  bool // вырезано: адреса в формулах не сдвигаются
}

type clipCell struct {
	text    string // набранное
	formula string // как в файле
	number  bool
	value   string // число как есть
	format  Format
	skip    bool // внутри объединённой
}

// MaxCopy — больше ячеек за раз не копируется.
const MaxCopy = 1 << 20

func (b *Book) copyCells(p *page, r Range, cut bool) (*clip, bool) {
	end := p.last()
	r.B.Row, r.B.Col = min(r.B.Row, max(end.Row, r.A.Row)), min(r.B.Col, max(end.Col, r.A.Col))
	w, h := r.B.Col-r.A.Col+1, r.B.Row-r.A.Row+1
	if w*h > MaxCopy {
		return nil, false
	}
	k := &clip{from: r.A, cut: cut}
	var lines []string
	for row := r.A.Row; row <= r.B.Row; row++ {
		var cells []clipCell
		var texts []string
		for col := r.A.Col; col <= r.B.Col; col++ {
			c := Ref{col, row}
			x := clipCell{format: b.format(p, c), skip: p.anchor(c) != c}
			if x.formula = p.formulas[c]; x.formula == "" && p.used[c] {
				if x.text = b.edit(p, c); b.isNumber(p, c) {
					x.number = true
					x.value, _ = b.f.GetCellValue(p.name, c.String(), rawValue)
				}
			}
			cells = append(cells, x)
			texts = append(texts, inQuotes(b.cell(p, c).Text))
		}
		k.rows = append(k.rows, cells)
		lines = append(lines, strings.Join(texts, "\t"))
	}
	k.Text = strings.Join(lines, "\n")
	return k, true
}

// inQuotes — текст ячейки в строке через Tab: с переносом или Tab внутри — в кавычках.
func inQuotes(s string) string {
	if strings.ContainsAny(s, "\t\n\r\"") {
		return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
	}
	return s
}

// foreign — чужой текст ячейками: через Tab и с новой строки.
func foreign(s string) *clip {
	s = strings.TrimRight(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
	k := &clip{Text: s, cut: true}
	r := csv.NewReader(strings.NewReader(s))
	r.Comma, r.FieldsPerRecord, r.LazyQuotes = '\t', -1, true
	rows, err := r.ReadAll()
	if err != nil || !strings.ContainsAny(s, "\t\n") || strings.Contains(s, "\n\n") { // csv пропускает пустые строки
		rows = nil
		for _, l := range strings.Split(s, "\n") {
			rows = append(rows, strings.Split(l, "\t"))
		}
	}
	for _, row := range rows {
		var cells []clipCell
		for _, t := range row {
			cells = append(cells, clipCell{text: t})
		}
		k.rows = append(k.rows, cells)
	}
	return k
}

// paste — вставить k в r: одна ячейка заполняет его, больше — ложатся от левого
// верхнего угла. Ответ — куда легло.
func (b *Book) paste(p *page, r Range, k *clip, own bool) (Range, error) {
	h, w := len(k.rows), 0
	for _, row := range k.rows {
		w = max(w, len(row))
	}
	fill := h == 1 && w == 1
	if !fill {
		r.B = Ref{r.A.Col + w - 1, r.A.Row + h - 1}
	}
	if r.B.Col > MaxCols || r.B.Row > MaxRows || (r.B.Col-r.A.Col+1)*(r.B.Row-r.A.Row+1) > MaxCopy {
		return r, errFull
	}
	for row := r.A.Row; row <= r.B.Row; row++ {
		for col := r.A.Col; col <= r.B.Col; col++ {
			c := Ref{col, row}
			if p.anchor(c) != c {
				continue
			}
			from, x := k.from, clipCell{}
			if fill {
				x = k.rows[0][0]
			} else if line := k.rows[row-r.A.Row]; col-r.A.Col < len(line) {
				x = line[col-r.A.Col]
				from = Ref{k.from.Col + col - r.A.Col, k.from.Row + row - r.A.Row}
			} else {
				continue
			}
			if x.skip {
				continue
			}
			if err := b.pasteCell(p, c, x, from, k.cut, own); err != nil {
				return r, err
			}
		}
	}
	return r, nil
}

func (b *Book) pasteCell(p *page, c Ref, x clipCell, from Ref, cut, own bool) error {
	if p.arrayAt(c) {
		return errArray
	}
	if !own {
		if b.enter(p, c, x.text) != nil { // негодная формула — текстом
			return b.setText(p, c, x.text)
		}
		return nil
	}
	if err := b.setFormat(p, c, x.format); err != nil {
		return err
	}
	switch {
	case x.formula != "" && cut:
		return b.setFormula(p, c, x.formula)
	case x.formula != "":
		return b.setFormula(p, c, shiftFormula(x.formula, c.Col-from.Col, c.Row-from.Row))
	case x.number:
		v, err := parseFloat(x.value)
		if err != nil {
			return b.setText(p, c, x.text)
		}
		return b.setNumber(p, c, v)
	}
	return b.setText(p, c, x.text)
}

// insert — пустая строка (col — столбец) под номером at: вид — как у соседа before.
func (b *Book) insert(p *page, col bool, at, before int) error {
	name, end := p.name, p.last()
	if err := b.slide(p, col, at, 1); err != nil {
		return err
	}
	p = b.page(name)
	most := end.Col
	if col {
		most = end.Row
	}
	for i := 1; i <= most; i++ {
		from, to := Ref{i, before}, Ref{i, at}
		if col {
			from, to = Ref{before, i}, Ref{at, i}
		}
		if p.anchor(to) != to || p.anchor(from) != from {
			continue
		}
		id, err := b.f.GetCellStyle(p.name, from.String())
		if err != nil || id == 0 {
			continue
		}
		if err := b.setStyle(p, to, id); err != nil {
			return err
		}
	}
	return nil
}
