package sheet

import (
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Адреса в формулах. Библиотека сдвигает их сама, но адрес удалённой ячейки молча
// переставляет на соседнюю, а новое имя страницы не вписывает, — поэтому свои
// правила: что формула показывала, то и показывает, а удалённое — #REF!.

// Ref — ячейка: столбец и строка, с единицы.
type Ref struct{ Col, Row int }

// Предел листа — как в Excel.
const (
	MaxCols = 16384
	MaxRows = 1048576
)

const refError = "#REF!"

// Range — прямоугольник ячеек, оба угла включены.
type Range struct{ A, B Ref }

// span — прямоугольник с углами a и b в любом порядке.
func span(a, b Ref) Range {
	return Range{Ref{min(a.Col, b.Col), min(a.Row, b.Row)}, Ref{max(a.Col, b.Col), max(a.Row, b.Row)}}
}

func (r Range) has(c Ref) bool {
	return c.Col >= r.A.Col && c.Col <= r.B.Col && c.Row >= r.A.Row && c.Row <= r.B.Row
}

func (r Range) meets(o Range) bool {
	return r.A.Col <= o.B.Col && o.A.Col <= r.B.Col && r.A.Row <= o.B.Row && o.A.Row <= r.B.Row
}

func (r Range) single() bool { return r.A == r.B }

func (r Range) String() string {
	if r.single() {
		return r.A.String()
	}
	return r.A.String() + ":" + r.B.String()
}

func (c Ref) String() string { return colName(c.Col) + strconv.Itoa(c.Row) }

// colName — буквы столбца n: 1 — A, 27 — AA.
func colName(n int) string {
	var b [8]byte
	i := len(b)
	for ; n > 0; n = (n - 1) / 26 {
		i--
		b[i] = byte('A' + (n-1)%26)
	}
	return string(b[i:])
}

func rowName(n int) string { return strconv.Itoa(n) }

// colNumber — номер столбца по буквам; 0 — это не столбец.
func colNumber(s string) int {
	n := 0
	if len(s) == 0 || len(s) > 3 {
		return 0
	}
	for i := range len(s) {
		c := s[i] &^ 0x20
		if c < 'A' || c > 'Z' {
			return 0
		}
		n = n*26 + int(c-'A') + 1
	}
	if n > MaxCols {
		return 0
	}
	return n
}

// parseRef — адрес без «$»: B7.
func parseRef(s string) (Ref, bool) {
	i := strings.IndexFunc(s, unicode.IsDigit)
	if i < 1 {
		return Ref{}, false
	}
	c, r := colNumber(s[:i]), rowNumber(s[i:])
	return Ref{c, r}, c > 0 && r > 0
}

// parseRange — адрес или пара через двоеточие.
func parseRange(s string) (Range, bool) {
	a, b, pair := strings.Cut(s, ":")
	from, ok := parseRef(a)
	if !ok || !pair {
		return Range{from, from}, ok
	}
	to, ok := parseRef(b)
	return span(from, to), ok
}

func rowNumber(s string) int {
	if s == "" || len(s) > 7 || s[0] == '0' {
		return 0
	}
	n, err := strconv.Atoi(s)
	if err != nil || n > MaxRows {
		return 0
	}
	return n
}

// corner — угол адреса; 0 — этой половины нет: у столбца «A» нет строки.
type corner struct {
	Ref
	fixCol, fixRow bool // «$»
}

func (c corner) String() string {
	var b strings.Builder
	if c.Col > 0 {
		if c.fixCol {
			b.WriteByte('$')
		}
		b.WriteString(colName(c.Col))
	}
	if c.Row > 0 {
		if c.fixRow {
			b.WriteByte('$')
		}
		b.WriteString(strconv.Itoa(c.Row))
	}
	return b.String()
}

// token — адрес в тексте формулы: байты [from, to), страница — в [from, at).
type token struct {
	from, at, to int
	page         string // "" — своя
	a, b         corner
	pair         bool // через двоеточие
}

func (t token) text() string {
	if t.pair {
		return t.a.String() + ":" + t.b.String()
	}
	return t.a.String()
}

// area — что адрес накрывает: у столбца целиком — все строки.
func (t token) area() Range {
	r := span(t.a.Ref, t.b.Ref)
	if t.a.Row == 0 {
		r.A.Row, r.B.Row = 1, MaxRows
	}
	if t.a.Col == 0 {
		r.A.Col, r.B.Col = 1, MaxCols
	}
	return r
}

func wordRune(r rune) bool {
	return r == '_' || r == '.' || r == '\\' || r == '?' || unicode.IsLetter(r) || unicode.IsDigit(r)
}

// word — где кончается слово, начатое в f[i:].
func word(f string, i int) int {
	for i < len(f) {
		r, n := utf8.DecodeRuneInString(f[i:])
		if !wordRune(r) && r != '$' {
			break
		}
		i += n
	}
	return i
}

// readCorner — слово как угол адреса: A1, $A$1, A, 1.
func readCorner(s string) (corner, bool) {
	var c corner
	if c.fixCol = strings.HasPrefix(s, "$"); c.fixCol {
		s = s[1:]
	}
	i := 0
	for i < len(s) && (s[i]|0x20) >= 'a' && (s[i]|0x20) <= 'z' {
		i++
	}
	if i == 0 { // только строка
		c.fixCol, c.fixRow = false, c.fixCol
		c.Row = rowNumber(s)
		return c, c.Row > 0
	}
	if c.Col = colNumber(s[:i]); c.Col == 0 {
		return c, false
	}
	if s = s[i:]; s == "" {
		return c, true
	}
	if c.fixRow = s[0] == '$'; c.fixRow {
		s = s[1:]
	}
	c.Row = rowNumber(s)
	return c, c.Row > 0
}

// tokens — адреса формулы f по порядку. Строки в кавычках, имена функций и
// диапазонов, столбцы таблиц Excel и чужие книги — не адреса.
func tokens(f string) []token {
	var out []token
	for i := 0; i < len(f); {
		switch f[i] {
		case '"':
			i = quoted(f, i, '"')
			continue
		case '[': // столбцы таблицы или чужая книга
			depth := 0
			for ; i < len(f); i++ {
				if f[i] == '[' {
					depth++
				} else if f[i] == ']' {
					if depth--; depth == 0 {
						i++
						break
					}
				}
			}
			i = word(f, i) // [1]Лист
			if i < len(f) && f[i] == '!' {
				i = word(f, i+1)
			}
			continue
		}
		t := token{from: i, at: i}
		if f[i] == '\'' {
			end := quoted(f, i, '\'')
			if end >= len(f) || f[end] != '!' {
				i = end
				continue
			}
			t.page, t.at = strings.ReplaceAll(f[i+1:end-1], "''", "'"), end+1
			if strings.Contains(t.page, "[") {
				i = word(f, t.at)
				continue
			}
		}
		end := word(f, t.at)
		if end == t.at {
			_, n := utf8.DecodeRuneInString(f[i:])
			i = max(i+n, t.at)
			continue
		}
		if t.page == "" && end < len(f) && f[end] == '!' {
			t.page, t.at = f[i:end], end+1
			end = word(f, t.at)
		}
		i = max(end, i+1)
		var ok bool
		if t.a, ok = readCorner(f[t.at:end]); !ok {
			continue
		}
		t.to, t.b = end, t.a
		if end < len(f) && f[end] == ':' {
			stop := word(f, end+1)
			if b, ok := readCorner(f[end+1 : stop]); ok && (b.Row > 0) == (t.a.Row > 0) && (b.Col > 0) == (t.a.Col > 0) {
				t.b, t.pair, t.to = b, true, stop
				i = stop
			}
		}
		if !t.pair && (t.a.Row == 0 || t.a.Col == 0) || t.to < len(f) && (f[t.to] == '(' || f[t.to] == '[') {
			continue // слово, число, функция или таблица
		}
		out = append(out, t)
	}
	return out
}

// quoted — где кончается взятое в кавычки q с f[i]; удвоенная кавычка — часть текста.
func quoted(f string, i int, q byte) int {
	for i++; i < len(f); i++ {
		if f[i] != q {
			continue
		}
		if i+1 < len(f) && f[i+1] == q {
			i++
			continue
		}
		return i + 1
	}
	return len(f)
}

// rewrite — формула f, где каждый адрес заменён на fn; ok — false: оставить.
func rewrite(f string, fn func(t token) (string, bool)) string {
	var b strings.Builder
	at := 0
	for _, t := range tokens(f) {
		if s, ok := fn(t); ok {
			b.WriteString(f[at:t.from] + s)
			at = t.to
		}
	}
	if at == 0 {
		return f
	}
	return b.String() + f[at:]
}

// shiftFormula — формула, вставленная на dc столбцов и dr строк дальше.
func shiftFormula(f string, dc, dr int) string {
	return rewrite(f, func(t token) (string, bool) {
		for _, c := range []*corner{&t.a, &t.b} {
			if c.Col > 0 && !c.fixCol {
				if c.Col += dc; c.Col < 1 || c.Col > MaxCols {
					return f[t.from:t.at] + refError, true
				}
			}
			if c.Row > 0 && !c.fixRow {
				if c.Row += dr; c.Row < 1 || c.Row > MaxRows {
					return f[t.from:t.at] + refError, true
				}
			}
		}
		return f[t.from:t.at] + t.text(), true
	})
}

// adjustFormula — формула со страницы home после того, как на странице page перед
// строкой at (col — столбцом) вставили n пустых или, при n < 0, удалили -n с неё.
func adjustFormula(f, home, page string, col bool, at, n int) string {
	return rewrite(f, func(t token) (string, bool) {
		if t.page == "" && !strings.EqualFold(home, page) || t.page != "" && !strings.EqualFold(t.page, page) {
			return "", false
		}
		a, b, most := &t.a.Row, &t.b.Row, MaxRows
		if col {
			a, b, most = &t.a.Col, &t.b.Col, MaxCols
		}
		if *a == 0 { // столбцу целиком строки безразличны
			return "", false
		}
		if t.pair && *a > *b {
			a, b = b, a
		}
		from, to := adjust(*a, at, n, false), adjust(*b, at, n, true)
		if from > to || from > most {
			return f[t.from:t.at] + refError, true
		}
		if *a = from; t.pair {
			*b = min(to, most)
		}
		return f[t.from:t.at] + t.text(), true
	})
}

// adjust — где теперь строка i; удалена — ближайшая уцелевшая, для конца диапазона —
// перед ней.
func adjust(i, at, n int, end bool) int {
	switch {
	case i < at:
		return i
	case i >= at-n: // при вставке — всегда
		return i + n
	case n >= 0:
		return i + n
	case end:
		return at - 1
	}
	return at
}

// adjustRange — прямоугольник после той же вставки или удаления; false — удалён.
func adjustRange(r Range, col bool, at, n int) (Range, bool) {
	a, b := &r.A.Row, &r.B.Row
	if col {
		a, b = &r.A.Col, &r.B.Col
	}
	*a, *b = adjust(*a, at, n, false), adjust(*b, at, n, true)
	return r, *a <= *b
}

// renameInFormula — страница from теперь to; to пусто — её удалили.
func renameInFormula(f, from, to string) string {
	return rewrite(f, func(t token) (string, bool) {
		if t.page == "" || !strings.EqualFold(t.page, from) {
			return "", false
		}
		if to == "" {
			return refError, true
		}
		return quotePage(to) + "!" + f[t.at:t.to], true
	})
}

// quotePage — имя страницы для формулы: похожее не на простое слово — в кавычках.
func quotePage(s string) string {
	plain := s != ""
	for i, r := range s {
		plain = plain && (r == '_' || unicode.IsLetter(r) || i > 0 && unicode.IsDigit(r))
	}
	if _, ref := readCorner(s); plain && !ref {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}
