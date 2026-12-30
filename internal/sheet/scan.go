package sheet

import (
	"bytes"
	"encoding/xml"
	"io"
	"strconv"
	"strings"
)

// Разбор XML страницы. Библиотека не говорит, какие ячейки заняты, где общие
// формулы и массивы, а без этого их легко потерять: переписал первую ячейку общей
// формулы — у остальных она пропала.

// scanCell — занятая ячейка; числа — байты в тексте страницы.
type scanCell struct {
	ref        Ref
	attrs      []xml.Attr
	prefix     string
	from, body int // <c …> и что после него
	fFrom, fTo int // <f>…</f>; 0 — формулы нет
	to         int // после </c>
	value      string
	full       bool // есть значение
	formula    string
	kind       string // shared, array, dataTable
	area, si   string
}

// scanned — страница целиком.
type scanned struct {
	cells   []scanCell
	merges  []Range
	freeze  Ref // сколько столбцов и строк закреплено
	widths  map[int]float64
	hidCols map[int]bool
	hidRows map[int]bool
	bottom  int     // последняя строка
	width   float64 // столбца без своей ширины; 0 — обычная
}

func scanPage(data []byte) (*scanned, error) {
	s := &scanned{widths: map[int]float64{}, hidCols: map[int]bool{}, hidRows: map[int]bool{}}
	d := xml.NewDecoder(bytes.NewReader(data))
	d.CharsetReader = func(_ string, in io.Reader) (io.Reader, error) { return in, nil }
	var cell *scanCell
	row, col := 0, 0
	in := "" // текст чего читается
	for {
		at := int(d.InputOffset())
		tok, err := d.RawToken()
		if err == io.EOF {
			return s, nil
		}
		if err != nil {
			return nil, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			attr := func(name string) string {
				for _, a := range t.Attr {
					if a.Name.Local == name && a.Name.Space == "" {
						return a.Value
					}
				}
				return ""
			}
			num := func(name string) int { n, _ := strconv.Atoi(attr(name)); return n }
			on := func(name string) bool { v := attr(name); return v == "1" || v == "true" }
			switch t.Name.Local {
			case "sheetFormatPr":
				s.width, _ = strconv.ParseFloat(attr("defaultColWidth"), 64)
			case "pane":
				if st := attr("state"); st == "frozen" || st == "frozenSplit" {
					x, _ := strconv.ParseFloat(attr("xSplit"), 64)
					y, _ := strconv.ParseFloat(attr("ySplit"), 64)
					s.freeze = Ref{int(x), int(y)}
				}
			case "col":
				w, _ := strconv.ParseFloat(attr("width"), 64)
				for c := max(num("min"), 1); c <= min(num("max"), MaxCols); c++ {
					if w > 0 {
						s.widths[c] = w
					}
					if on("hidden") {
						s.hidCols[c] = true
					}
				}
			case "row":
				if row++; num("r") > 0 {
					row = num("r")
				}
				s.bottom = max(s.bottom, row)
				if col = 0; on("hidden") {
					s.hidRows[row] = true
				}
			case "c":
				if cell != nil {
					break
				}
				col++
				ref, ok := parseRef(attr("r"))
				if ok {
					row, col = ref.Row, ref.Col
				}
				cell = &scanCell{ref: Ref{col, row}, attrs: t.Copy().Attr, prefix: t.Name.Space, from: at, body: int(d.InputOffset())}
			case "f":
				if cell != nil {
					cell.fFrom, cell.kind, cell.area, cell.si, in = at, attr("t"), attr("ref"), attr("si"), "f"
				}
			case "v":
				if in = "v"; cell != nil {
					cell.full = true
				}
			case "is":
				if cell != nil {
					cell.full = true
				}
			case "mergeCell":
				if r, ok := parseRange(attr("ref")); ok && !r.single() {
					s.merges = append(s.merges, r)
				}
			}
		case xml.CharData:
			if cell != nil && in == "f" {
				cell.formula += string(t)
			} else if cell != nil && in == "v" {
				cell.value += string(t)
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "c":
				if cell != nil {
					cell.to = int(d.InputOffset())
					s.cells = append(s.cells, *cell)
					cell = nil
				}
			case "f":
				if in = ""; cell != nil {
					cell.fTo = int(d.InputOffset())
				}
			case "v":
				in = ""
			}
		}
	}
}

// unshare — общие формулы — своими у каждой ячейки: s и текст страницы. Текст не
// меняется, если общих нет.
func unshare(data []byte, s *scanned) []byte {
	type master struct {
		text string
		at   Ref
	}
	masters := map[string]master{}
	var out bytes.Buffer
	at := 0
	for i := range s.cells {
		c := &s.cells[i]
		if c.kind != "shared" {
			continue
		}
		if c.formula != "" {
			masters[c.si] = master{c.formula, c.ref}
		} else if m, ok := masters[c.si]; ok {
			c.formula = shiftFormula(m.text, c.ref.Col-m.at.Col, c.ref.Row-m.at.Row)
		} else {
			continue // первой ячейки нет: файл с изъяном, пусть остаётся как есть
		}
		c.kind = ""
		out.Write(data[at:c.fFrom])
		writeTag(&out, c.prefix, "f", c.formula)
		at = c.fTo
	}
	if at == 0 {
		return data
	}
	out.Write(data[at:])
	return out.Bytes()
}

// writeTag — <name>text</name>.
func writeTag(out *bytes.Buffer, prefix, name, text string) {
	if prefix != "" {
		name = prefix + ":" + name
	}
	out.WriteString("<" + name + ">")
	_ = xml.EscapeText(out, []byte(text))
	out.WriteString("</" + name + ">")
}

// putValues — рядом с каждой формулой — её значение: другие программы показывают его,
// пока не пересчитают сами. Чего в vals нет — остаётся как было.
func putValues(data []byte, vals map[Ref]Value) ([]byte, error) {
	s, err := scanPage(data)
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	at := 0
	for _, c := range s.cells {
		v, ok := vals[c.ref]
		if !ok || c.fTo == 0 {
			continue
		}
		name := "c"
		if c.prefix != "" {
			name = c.prefix + ":c"
		}
		out.Write(data[at:c.from])
		out.WriteString("<" + name)
		for _, a := range c.attrs {
			if a.Name.Local == "t" && a.Name.Space == "" {
				continue
			}
			key := a.Name.Local
			if a.Name.Space != "" {
				key = a.Name.Space + ":" + key
			}
			out.WriteString(" " + key + `="`)
			_ = xml.EscapeText(&out, []byte(a.Value))
			out.WriteByte('"')
		}
		if t := v.cellType(); t != "" {
			out.WriteString(` t="` + t + `"`)
		}
		out.WriteByte('>')
		out.Write(data[c.fFrom:c.fTo])
		writeTag(&out, c.prefix, "v", v.raw)
		out.WriteString("</" + name + ">")
		at = c.to
	}
	if at == 0 {
		return data, nil
	}
	out.Write(data[at:])
	return out.Bytes(), nil
}

// rewriteTags — текст каждого <name> части книги, заменённый fn: адреса в диаграммах.
func rewriteTags(data []byte, name string, fn func(string) string) []byte {
	d := xml.NewDecoder(bytes.NewReader(data))
	d.CharsetReader = func(_ string, in io.Reader) (io.Reader, error) { return in, nil }
	var out bytes.Buffer
	at, in := 0, false
	for {
		from := int(d.InputOffset())
		tok, err := d.RawToken()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			in = t.Name.Local == name
		case xml.EndElement:
			in = false
		case xml.CharData:
			if now := fn(string(t)); in && now != string(t) {
				out.Write(data[at:from])
				_ = xml.EscapeText(&out, []byte(now))
				at = int(d.InputOffset())
			}
		}
	}
	if at == 0 {
		return data
	}
	out.Write(data[at:])
	return out.Bytes()
}

// cutPrefixes — имена новых функций в файле с приставкой: _xlfn.XLOOKUP.
var cutPrefixes = strings.NewReplacer("_xlfn._xlws.", "", "_xlfn.", "", "_xlws.", "")
