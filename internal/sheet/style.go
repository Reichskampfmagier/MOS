package sheet

import (
	"reflect"
	"slices"

	"github.com/charmbracelet/x/ansi"
)

// Вид ячеек. Меняется только выбранное: запись стиля копируется и правится, поэтому
// цвета, рамки и шрифты чужого файла остаются.

// format — вид ячейки c.
func (b *Book) format(p *page, c Ref) Format {
	id, err := b.styleAt(p, c)
	if err != nil {
		return Format{}
	}
	return b.formatOf(id)
}

// styleAt — номер стиля; за концом страницы ячейку не заводит.
func (b *Book) styleAt(p *page, c Ref) (int, error) {
	if c.Row > p.bottom {
		return b.f.GetColStyle(p.name, colName(c.Col))
	}
	return b.f.GetCellStyle(p.name, c.String())
}

func (b *Book) formatOf(id int) Format {
	s := b.f.Styles
	if s == nil || s.CellXfs == nil || id < 0 || id >= len(s.CellXfs.Xf) {
		return Format{}
	}
	x := s.CellXfs.Xf[id]
	f := Format{}
	if x.NumFmtID != nil {
		f = readCode(b.codeOf(*x.NumFmtID))
	}
	if x.FontID != nil && s.Fonts != nil && *x.FontID < len(s.Fonts.Font) && s.Fonts.Font[*x.FontID] != nil {
		b := s.Fonts.Font[*x.FontID].B
		f.Bold = b != nil && (b.Val == nil || *b.Val)
	}
	if x.Alignment != nil && slices.Contains([]string{"left", "center", "right"}, x.Alignment.Horizontal) {
		f.Align = x.Alignment.Horizontal
	}
	return f
}

// builtin — встроенные форматы Excel: в файле лежит только номер.
var builtin = map[int]string{1: "0", 2: "0.00", 3: "#,##0", 4: "#,##0.00", 9: "0%", 10: "0.00%", 11: "0.00E+00", 14: "m/d/yy",
	15: "d-mmm-yy", 16: "d-mmm", 17: "mmm-yy", 18: "h:mm", 19: "h:mm:ss", 20: "h:mm", 21: "h:mm:ss", 22: "m/d/yy h:mm",
	37: "#,##0", 38: "#,##0", 39: "#,##0.00", 40: "#,##0.00", 41: "#,##0", 42: "$#,##0", 43: "#,##0.00", 44: "$#,##0.00",
	45: "mm:ss", 46: "h:mm:ss", 47: "mm:ss", 48: "0.0E+0", 49: "@"}

func (b *Book) codeOf(id int) string {
	if n := b.f.Styles.NumFmts; n != nil {
		for _, x := range n.NumFmt {
			if x != nil && x.NumFmtID == id {
				return x.FormatCode
			}
		}
	}
	return builtin[id]
}

// own — своя копия того, на что показывает *p: меняем её, а не общую.
func own[T any](p **T) *T {
	v := new(T)
	if *p != nil {
		*v = **p
	}
	*p = v
	return v
}

// find — где в list такой же v; нет — в конец.
func find[T any](list *[]T, v T) int {
	for i := range *list {
		if reflect.DeepEqual((*list)[i], v) {
			return i
		}
	}
	*list = append(*list, v)
	return len(*list) - 1
}

// firstCustom — с этого номера форматы — свои.
const firstCustom = 164

// restyle — номер стиля, который отличается от id только видом f.
func (b *Book) restyle(id int, f Format) int {
	s := b.f.Styles
	if s.CellXfs == nil || id < 0 || id >= len(s.CellXfs.Xf) {
		return id
	}
	was, x, yes := b.formatOf(id), s.CellXfs.Xf[id], true
	if was == f {
		return id
	}
	if was.Type != f.Type || was.Decimals != f.Decimals || was.Currency != f.Currency {
		num, code := 0, f.code()
		if code == "@" {
			num = 49
		} else if code != "" {
			list := own(&s.NumFmts)
			num = firstCustom
			for _, n := range list.NumFmt {
				if n.FormatCode == code {
					num = n.NumFmtID
					code = ""
					break
				}
				num = max(num, n.NumFmtID+1)
			}
			if code != "" {
				list.NumFmt = append(list.NumFmt, nil)
				n := own(&list.NumFmt[len(list.NumFmt)-1])
				n.NumFmtID, n.FormatCode = num, code
				list.Count = len(list.NumFmt)
			}
		}
		x.NumFmtID, x.ApplyNumberFormat = &num, &yes
	}
	if was.Bold != f.Bold {
		if s.Fonts == nil {
			own(&s.Fonts)
		}
		var font = slices.Clone(s.Fonts.Font[:0:0])
		if x.FontID != nil && *x.FontID < len(s.Fonts.Font) {
			font = append(font, s.Fonts.Font[*x.FontID])
		} else {
			font = append(font, nil)
		}
		fnt := own(&font[0])
		if fnt.B = nil; f.Bold {
			own(&fnt.B).Val = &yes
		}
		n := find(&s.Fonts.Font, fnt)
		s.Fonts.Count = len(s.Fonts.Font)
		x.FontID, x.ApplyFont = &n, &yes
	}
	if was.Align != f.Align {
		own(&x.Alignment).Horizontal = f.Align
		x.ApplyAlignment = &yes
	}
	n := find(&s.CellXfs.Xf, x)
	s.CellXfs.Count = len(s.CellXfs.Xf)
	return n
}

func (b *Book) setFormat(p *page, c Ref, f Format) error {
	id, err := b.styleAt(p, c)
	if err != nil {
		return err
	}
	return b.setStyle(p, c, b.restyle(id, f))
}

func (b *Book) setStyle(p *page, c Ref, id int) error {
	b.data = nil
	delete(p.shown, c)
	p.bottom = max(p.bottom, c.Row)
	return b.f.SetCellStyle(p.name, c.String(), c.String(), id)
}

// Whole — что выделено: ячейки, столбцы целиком или строки целиком.
type Whole int

const (
	Cells Whole = iota
	Columns
	Rows
)

// reformat — изменить вид у r. Содержимое, которое новому виду подходит, становится
// числом, а число под текстом — текстом.
func (b *Book) reformat(p *page, r Range, whole Whole, change func(*Format)) error {
	b.data = nil
	clear(p.shown)
	ids := map[int]int{} // стиль → каким станет
	next := func(id int) int {
		if _, ok := ids[id]; !ok {
			f := b.formatOf(id)
			change(&f)
			ids[id] = b.restyle(id, f)
		}
		return ids[id]
	}
	end := p.last()
	area := r
	switch whole {
	case Columns:
		area.A.Row, area.B.Row = 1, end.Row
	case Rows:
		area.A.Col, area.B.Col = 1, end.Col
	}
	type one struct {
		c        Ref
		was, now int
		text     string
	}
	var list []one
	for row := area.A.Row; row <= area.B.Row; row++ {
		for col := area.A.Col; col <= area.B.Col; col++ {
			c := Ref{col, row}
			if p.anchor(c) != c {
				continue
			}
			id, err := b.styleAt(p, c)
			if err != nil {
				return err
			}
			list = append(list, one{c, id, next(id), b.edit(p, c)})
		}
	}
	switch whole { // столбцу и строке — чтобы новые ячейки были такими же
	case Columns:
		for col := r.A.Col; col <= r.B.Col; col++ {
			id, err := b.f.GetColStyle(p.name, colName(col))
			if err == nil {
				err = b.f.SetColStyle(p.name, colName(col), next(id))
			}
			if err != nil {
				return err
			}
		}
	case Rows:
		for row := r.A.Row; row <= r.B.Row; row++ {
			id, err := b.f.GetCellStyle(p.name, Ref{end.Col + 1, row}.String())
			if err == nil {
				p.bottom = max(p.bottom, row)
				err = b.f.SetRowStyle(p.name, row, row, next(id))
			}
			if err != nil {
				return err
			}
		}
	}
	for _, x := range list {
		if err := b.setStyle(p, x.c, x.now); err != nil {
			return err
		}
		if err := b.convert(p, x.c, b.formatOf(x.was), b.formatOf(x.now), x.text); err != nil {
			return err
		}
		if err := b.widen(p, x.c); err != nil {
			return err
		}
	}
	return nil
}

// widen — столбец, ширину которого никто не выбирал, — по числу в ячейке c, как в Excel:
// иначе на его месте были бы решётки.
func (b *Book) widen(p *page, c Ref) error {
	if m, ok := p.merged(c); p.widths[c.Col] != 0 || ok && m.A.Col != m.B.Col {
		return nil
	}
	v := b.cell(p, c)
	n := ansi.StringWidth(v.Text) + 2
	if !v.Number || v.Err != "" || n <= p.colWide(c.Col) {
		return nil
	}
	return b.setWidth(p, c.Col, fileWidth(min(n, colMax)))
}

// convert — содержимое ячейки после смены вида с was на now; text — каким оно было.
func (b *Book) convert(p *page, c Ref, was, now Format, text string) error {
	if _, formula := p.formulas[c]; formula || !p.used[c] || was.Type == now.Type || p.arrayAt(c) {
		return nil
	}
	if !b.isNumber(p, c) {
		if v, ok := now.read(text, b.mac); ok && now.Type != None {
			return b.setNumber(p, c, v)
		}
		return nil
	}
	// Дата без формата — непонятное число: остаётся, как её видно.
	if now.Type == Text || was.Type == Date && now.Type == None {
		return b.setText(p, c, text)
	}
	return nil
}
