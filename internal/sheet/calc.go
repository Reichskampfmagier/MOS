package sheet

import (
	"archive/zip"
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/xuri/excelize/v2"
)

// Формулы. Считает библиотека, в фоне и на копии книги: долгий расчёт не держит
// клавиш. Копия — тот же файл, что идёт на диск.

// loopCode — вместо значения у формулы, которая ссылается на саму себя, в том числе
// через другие: библиотека молча даёт число.
const loopCode = "loop"

var errorText = map[string]string{
	"#DIV/0!": "division by zero",
	"#NAME?":  "unknown name",
	"#REF!":   "refers to a deleted cell",
	"#VALUE!": "wrong kind of value",
	"#N/A":    "not found",
	"#NUM!":   "impossible number",
	"#NULL!":  "ranges do not meet",
	loopCode:  "refers to itself",
}

// errorWords — ошибка словами; пусто — code не ошибка.
func errorWords(code string) string { return errorText[code] }

// newFunctions — функции, которым в файле нужна приставка: без неё Excel их не узнаёт.
var newFunctions = map[string]bool{}

func init() {
	for _, f := range strings.Fields(`ACOT ACOTH ARABIC ARRAYTOTEXT BASE BETA.DIST BETA.INV BINOM.DIST BINOM.DIST.RANGE BINOM.INV
		BITAND BITLSHIFT BITOR BITRSHIFT BITXOR CEILING.MATH CEILING.PRECISE CHISQ.DIST CHISQ.DIST.RT CHISQ.INV CHISQ.INV.RT
		CHISQ.TEST COMBINA CONCAT CONFIDENCE.NORM CONFIDENCE.T COT COTH COVARIANCE.P COVARIANCE.S CSC CSCH DAYS DECIMAL
		ENCODEURL ERF.PRECISE ERFC.PRECISE EXPON.DIST F.DIST F.DIST.RT F.INV F.INV.RT F.TEST FLOOR.MATH FLOOR.PRECISE
		FORECAST.LINEAR FORMULATEXT GAMMA GAMMA.DIST GAMMA.INV GAMMALN.PRECISE GAUSS HYPGEOM.DIST IFNA IFS IMCOSH IMCOT IMCSC
		IMCSCH IMSEC IMSECH IMSINH IMTAN ISFORMULA ISOWEEKNUM LOGNORM.DIST LOGNORM.INV MAXIFS MINIFS MODE.MULT MODE.SNGL MUNIT
		NEGBINOM.DIST NORM.DIST NORM.INV NORM.S.DIST NORM.S.INV PDURATION PERCENTILE.EXC PERCENTILE.INC PERCENTRANK.EXC
		PERCENTRANK.INC PERMUTATIONA PHI POISSON.DIST QUARTILE.EXC QUARTILE.INC RANK.EQ RRI SEC SECH SHEET SHEETS SKEW.P
		STDEV.P STDEV.S SWITCH T.DIST T.DIST.2T T.DIST.RT T.INV T.INV.2T T.TEST TEXTAFTER TEXTBEFORE TEXTJOIN UNICHAR UNICODE
		UNIQUE VALUETOTEXT VAR.P VAR.S WEIBULL.DIST XLOOKUP XOR Z.TEST`) {
		newFunctions[f] = true
	}
}

var errFormula = errors.New("formula is not finished")

// readFormula — набранная после «=» формула, как она ляжет в файл: имена функций и
// столбцы — заглавными, недостающие скобки в конце — на месте. Негодная — ошибка:
// Excel отказался бы открыть с ней весь файл.
func readFormula(s string) (string, error) {
	s = strings.TrimSpace(s)
	var b strings.Builder
	depth := 0
	for i := 0; i < len(s); {
		switch c := s[i]; c {
		case '"', '\'':
			end := quoted(s, i, c)
			if end-i < 2 || s[end-1] != c {
				return "", errors.New("quote is not closed")
			}
			b.WriteString(s[i:end])
			i = end
			continue
		case '(':
			depth++
		case ')':
			if depth--; depth < 0 {
				return "", errors.New("extra )")
			}
		}
		end := word(s, i)
		if end == i {
			_, n := utf8.DecodeRuneInString(s[i:])
			b.WriteString(s[i : i+n])
			i += n
			continue
		}
		w := s[i:end]
		big := strings.ToUpper(w)
		_, ref := readCorner(w)
		switch {
		case end < len(s) && s[end] == '(':
			if w = big; newFunctions[w] {
				w = "_xlfn." + w
			}
		case end < len(s) && s[end] == '!': // имя страницы
		case ref || big == "TRUE" || big == "FALSE":
			w = big
		}
		b.WriteString(w)
		i = end
	}
	out := b.String() + strings.Repeat(")", depth)
	return out, checkFormula(out)
}

// checkFormula — понимает ли библиотека запись. Считается на пустой книге: ошибки
// значений здесь не в счёт.
func checkFormula(s string) (err error) {
	defer func() {
		if recover() != nil {
			err = errFormula
		}
	}()
	f := excelize.NewFile()
	if err := f.SetCellFormula("Sheet1", "XFD1048576", s); err != nil {
		return errFormula
	}
	_, err = f.CalcCellValue("Sheet1", "XFD1048576")
	if errors.Is(err, excelize.ErrInvalidFormula) || err != nil && strings.HasPrefix(err.Error(), "formula") {
		return errFormula
	}
	return nil
}

// ——— Порядок расчёта ———

// maxSteps — на стольких связях поиск прекращается: огромная книга, а не ошибка.
const maxSteps = 5 << 20

// cellAt — ячейка книги.
type cellAt struct {
	page *page
	Ref
}

// links — на какие формулы ссылается каждая.
type links struct {
	b     *Book
	cols  map[*page]map[int][]int // формулы страницы по столбцам: строки по порядку
	names map[string]string       // имена диапазонов
	steps int
}

func (b *Book) links() *links {
	l := &links{b: b, cols: map[*page]map[int][]int{}, names: map[string]string{}}
	for _, p := range b.pages {
		m := map[int][]int{}
		for c := range p.formulas {
			m[c.Col] = append(m[c.Col], c.Row)
		}
		for _, rows := range m {
			slices.Sort(rows)
		}
		l.cols[p] = m
	}
	if d := b.f.WorkBook.DefinedNames; d != nil {
		for _, n := range d.DefinedName {
			l.names[strings.ToUpper(n.Name)] = n.Data
		}
	}
	return l
}

func (l *links) of(at cellAt) []cellAt {
	var out []cellAt
	f := at.page.formulas[at.Ref]
	list := tokens(f)
	if len(l.names) > 0 {
		for w := range words(f) {
			if data, ok := l.names[strings.ToUpper(w)]; ok {
				list = append(list, tokens(data)...)
			}
		}
	}
	for _, t := range list {
		p := at.page
		if t.page != "" {
			if p = l.b.page(t.page); p == nil {
				continue
			}
		}
		r, cols := t.area(), l.cols[p]
		add := func(col int) {
			rows := cols[col]
			i, _ := slices.BinarySearch(rows, r.A.Row)
			for ; i < len(rows) && rows[i] <= r.B.Row; i++ {
				out = append(out, cellAt{p, Ref{col, rows[i]}})
			}
		}
		if r.B.Col-r.A.Col < len(cols) {
			for c := r.A.Col; c <= r.B.Col; c++ {
				add(c)
			}
			continue
		}
		for c := range cols {
			if c >= r.A.Col && c <= r.B.Col {
				add(c)
			}
		}
	}
	l.steps += len(out)
	return out
}

// order — формулы начиная с first в том порядке, в каком их считать: сначала те, от
// кого зависят. loop — кто ссылается на саму себя, прямо или через другие, и все, кто от
// таких зависит. Обход без рекурсии: цепочка бывает в тысячи ячеек.
func (b *Book) order(first []cellAt) (list []cellAt, loop map[cellAt]bool) {
	const (
		opened = 1
		good   = 2
		bad    = 3
	)
	type frame struct {
		at   cellAt
		next []cellAt
		bad  bool
	}
	l, state := b.links(), map[cellAt]int{}
	loop = map[cellAt]bool{}
	for _, at := range first {
		if state[at] != 0 {
			continue
		}
		if l.steps >= maxSteps {
			state[at], list = good, append(list, at)
			continue
		}
		state[at] = opened
		stack := []frame{{at: at, next: l.of(at)}}
		for len(stack) > 0 {
			top := &stack[len(stack)-1]
			if len(top.next) == 0 {
				was := *top
				if state[was.at], list = good, append(list, was.at); was.bad {
					state[was.at], loop[was.at] = bad, true
				}
				if stack = stack[:len(stack)-1]; len(stack) > 0 && was.bad {
					stack[len(stack)-1].bad = true
				}
				continue
			}
			n := top.next[0]
			top.next = top.next[1:]
			switch state[n] {
			case opened:
				for i := len(stack) - 1; i >= 0; i-- { // весь круг
					if stack[i].bad = true; stack[i].at == n {
						break
					}
				}
			case bad:
				top.bad = true
			case 0:
				state[n] = opened
				stack = append(stack, frame{at: n, next: l.of(n)})
			}
		}
	}
	return list, loop
}

// words — слова формулы вне кавычек: среди них имена диапазонов.
func words(f string) map[string]bool {
	out := map[string]bool{}
	for i := 0; i < len(f); {
		if f[i] == '"' || f[i] == '\'' {
			i = quoted(f, i, f[i])
			continue
		}
		end := word(f, i)
		if end > i {
			out[f[i:end]] = true
			i = end
			continue
		}
		_, n := utf8.DecodeRuneInString(f[i:])
		i += n
	}
	return out
}

// ——— Расчёт ———

// Values — посчитанное: страница → ячейка → значение.
type Values map[string]map[Ref]Value

func (v Values) put(page string, c Ref, x Value) {
	if v[page] == nil {
		v[page] = map[Ref]Value{}
	}
	v[page][c] = x
}

// textFunctions — функции, чей ответ — текст, даже если в нём одни цифры.
var textFunctions = map[string]bool{"TEXT": true, "LEFT": true, "RIGHT": true, "MID": true, "CONCAT": true, "CONCATENATE": true, "TEXTJOIN": true,
	"SUBSTITUTE": true, "REPLACE": true, "UPPER": true, "LOWER": true, "PROPER": true, "TRIM": true, "REPT": true, "CHAR": true, "FIXED": true, "DOLLAR": true}

// calcOne — значение формулы в ячейке c; ok — false: функции в библиотеке нет.
func (b *Book) calcOne(p *page, c Ref) (v Value, ok bool) {
	defer func() {
		if recover() != nil {
			v, ok = failed("#VALUE!", ""), true
		}
	}()
	raw, err := b.f.CalcCellValue(p.name, c.String(), excelize.Options{RawCellValue: true})
	if err != nil {
		if name, found := strings.CutPrefix(err.Error(), "not support "); found {
			return failed("#NAME?", "unknown: "+strings.TrimSuffix(name, " function")), false
		}
		code := raw
		if errorText[code] == "" {
			code = err.Error()
		}
		if errorText[code] == "" {
			code = "#VALUE!"
		}
		return failed(code, ""), true
	}
	if errorText[raw] != "" && raw != loopCode {
		return failed(raw, ""), true
	}
	name, _, _ := strings.Cut(cutPrefixes.Replace(p.formulas[c]), "(")
	n, err := strconv.ParseFloat(raw, 64)
	switch {
	case err == nil && !textFunctions[name]:
		text := raw
		if f, e := b.f.CalcCellValue(p.name, c.String()); e == nil {
			text = f
		}
		if text == raw {
			text = general(n)
		}
		return Value{Text: text, raw: raw, kind: 'n'}, true
	case raw == "TRUE" || raw == "FALSE":
		return Value{Text: raw, raw: map[string]string{"TRUE": "1", "FALSE": "0"}[raw], kind: 'b'}, true
	}
	return Value{Text: raw, raw: raw, kind: 's'}, true
}

func failed(code, words string) Value {
	raw := code
	if code == loopCode {
		raw = "0" // так пишет и Excel: своего кода у круга нет
	}
	v := Value{Text: code, Words: cmp.Or(words, errorText[code]), raw: raw, kind: 'e'}
	if code == loopCode {
		v.kind = 'l'
	}
	return v
}

// strict — функции, которым ошибка в любой ячейке диапазона — ошибка. Библиотека её
// молча пропускает, и сумма выходит неверной.
var strict = map[string]bool{"SUM": true, "AVERAGE": true, "MIN": true, "MAX": true, "PRODUCT": true, "MEDIAN": true, "SUMPRODUCT": true, "SUMSQ": true,
	"STDEV": true, "STDEV.S": true, "STDEV.P": true, "STDEVP": true, "VAR": true, "VAR.S": true, "VAR.P": true, "VARP": true, "LARGE": true, "SMALL": true,
	"GEOMEAN": true, "HARMEAN": true, "NPV": true, "IRR": true, "CONCAT": true, "TEXTJOIN": true}

// errorFormula — запись, которая даёт такую ошибку: ею подменяется то, что библиотека
// не понимает.
var errorFormula = map[string]string{"#REF!": `INDIRECT("#")`, "#DIV/0!": "(1/0)", "#N/A": "NA()", "#NUM!": "SQRT(-1)", "#NAME?": "mos.no.name", "#VALUE!": `("a"+1)`}

// inside — имя функции, в чьих скобках стоит байт at формулы f.
func inside(f string, at int) string {
	var stack []string
	for i := 0; i < at; {
		switch f[i] {
		case '"', '\'':
			i = quoted(f, i, f[i])
			continue
		case '(':
			stack = append(stack, "")
		case ')':
			stack = stack[:max(len(stack)-1, 0)]
		}
		if end := word(f, i); end > i {
			if w := f[i:end]; end < at && f[end] == '(' {
				stack = append(stack, cutPrefixes.Replace(w))
				end++
			}
			i = end
			continue
		}
		i++
	}
	if len(stack) == 0 {
		return ""
	}
	return stack[len(stack)-1]
}

// carry — ошибки errs там, где библиотека их теряет: удалённый адрес и диапазон с
// ошибкой внутри. Меняет только эту копию книги.
func (b *Book) carry(p *page, c Ref, errs map[*page]map[Ref]string) {
	was := p.formulas[c]
	f := was
	if len(errs) > 0 {
		f = rewrite(f, func(t token) (string, bool) {
			q := p
			if t.page != "" {
				q = b.page(t.page)
			}
			if q == nil || len(errs[q]) == 0 || !strict[inside(was, t.from)] {
				return "", false
			}
			r := t.area()
			for at, code := range errs[q] {
				if r.has(at) {
					return errorFormula[code], errorFormula[code] != ""
				}
			}
			return "", false
		})
	}
	if strings.Contains(f, refError) {
		f = brokenRe.ReplaceAllStringFunc(f, func(m string) string {
			if m[0] == '"' {
				return m
			}
			return errorFormula[refError]
		})
	}
	if f != was && len(p.arrays) == 0 {
		_ = b.f.SetCellFormula(p.name, c.String(), f)
	}
}

// brokenRe — удалённый адрес, вместе со страницей перед ним; текст в кавычках — чтобы
// не искать внутри.
var brokenRe = regexp.MustCompile(`"(?:[^"]|"")*"|(?:'(?:[^']|'')+'!|[\pL_][\pL\d_.]*!)?#REF!`)

// calculate — посчитать все формулы книги: сначала те, что видно (on, see), и всё, от
// чего они зависят; потом — seen и остальные. stop — прекратить: книгу уже изменили.
func (b *Book) calculate(on string, see Range, stop func() bool, done func(string, Ref, Value), seen func()) (whole bool) {
	var first, rest []cellAt
	for _, p := range b.pages {
		for c := range p.formulas {
			if strings.EqualFold(p.name, on) && see.has(c) {
				first = append(first, cellAt{p, c})
			} else {
				rest = append(rest, cellAt{p, c})
			}
		}
	}
	left := map[cellAt]bool{}
	for _, x := range first {
		left[x] = true
	}
	list, loop := b.order(append(first, rest...))
	errs := map[*page]map[Ref]string{}
	if len(left) == 0 {
		seen()
	}
	for _, x := range list {
		if stop() {
			return false
		}
		p, c := x.page, x.Ref
		v, known := failed(loopCode, ""), true
		if !loop[x] {
			b.carry(p, c, errs)
			v, known = b.calcOne(p, c)
		}
		if v.kind == 'e' {
			if errs[p] == nil {
				errs[p] = map[Ref]string{}
			}
			errs[p][c] = v.Text
		}
		// Чужой файл с функцией, которой здесь нет: верно то, что посчитал Excel.
		if was := ""; !known {
			was, _ = b.f.GetCellValue(p.name, c.String())
			known = was == ""
		}
		if known {
			done(p.name, c, v)
		}
		if left[x] {
			if delete(left, x); len(left) == 0 {
				seen()
			}
		}
	}
	return true
}

// withValues — файл data со значениями формул рядом с ними.
func (b *Book) withValues(data []byte, vals Values) ([]byte, error) {
	in, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, err
	}
	parts := map[string]map[Ref]Value{}
	for _, p := range b.pages {
		if len(vals[p.name]) > 0 {
			parts[p.part] = vals[p.name]
		}
	}
	var buf bytes.Buffer
	out := zip.NewWriter(&buf)
	for _, f := range in.File {
		put, ok := parts[f.Name]
		if !ok {
			if err := out.Copy(f); err != nil {
				return nil, err
			}
			continue
		}
		r, err := f.Open()
		if err != nil {
			return nil, err
		}
		var text bytes.Buffer
		_, err = text.ReadFrom(r)
		r.Close()
		if err != nil {
			return nil, err
		}
		now, err := putValues(text.Bytes(), put)
		if err != nil {
			return nil, err
		}
		w, err := out.Create(f.Name)
		if err != nil {
			return nil, err
		}
		if _, err := w.Write(now); err != nil {
			return nil, err
		}
	}
	if err := out.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// take — показать посчитанное.
func (b *Book) take(vals Values) {
	for name, cells := range vals {
		p := b.page(name)
		if p == nil {
			continue
		}
		for c, v := range cells {
			if _, ok := p.formulas[c]; ok {
				p.values[c] = v
				delete(p.fresh, c)
				delete(p.shown, c)
			}
		}
	}
}

func (l Lost) String() string {
	var out []string
	for _, x := range []struct {
		n    int
		name string
	}{{l.Charts, "chart"}, {l.Pictures, "picture"}, {l.Pivots, "pivot table"}} {
		switch {
		case x.n == 1:
			out = append(out, "1 "+x.name)
		case x.n > 1:
			out = append(out, fmt.Sprintf("%d %ss", x.n, x.name))
		}
	}
	if len(out) == 0 {
		return ""
	}
	return strings.Join(out, ", ") + " not shown"
}
