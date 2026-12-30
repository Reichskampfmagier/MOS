// Package sheet — лист расчётов: файл .xlsx с сеткой и формулами. О том, где он
// показан, пакет не знает: вкладка lagezentrum и отдельная программа дают ему место на
// экране, клавиши и доступ к файлу.
package sheet

import (
	"archive/zip"
	"bytes"
	"cmp"
	"encoding/xml"
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/xuri/excelize/v2"
)

// Книга — файл целиком. Всё, чего программа не показывает (диаграммы, картинки,
// сводные таблицы, цвета), хранит библиотека и пишет обратно. Поверх неё здесь: чего
// библиотека не делает или делает молча неверно — адреса после удаления строк
// (refs.go), общие формулы (scan.go), ссылка формулы на саму себя (calc.go).

// Пределы. Больше MaxOpen (без сжатия) не открывается; больше MaxEdit — только
// для чтения: каждая правка переписывала бы файл заметно долго.
const (
	MaxOpen = 256 << 20
	MaxEdit = 48 << 20
)

// maxText — сколько знаков хранит ячейка Excel.
const maxText = 32767

var (
	errPassword = errors.New("password protected")
	errDamaged  = errors.New("damaged file")
	errTooLarge = errors.New("file is too large")
	errOnlyPage = errors.New("the only page")
	errPageName = errors.New("page name is taken")
	errFull     = errors.New("no room on the page")
	errArray    = errors.New("part of an array formula")
)

// rawValue — значение без оформления.
var rawValue = excelize.Options{RawCellValue: true}

func parseFloat(s string) (float64, error) { return strconv.ParseFloat(s, 64) }

// Lost — чего в файле не видно.
type Lost struct{ Charts, Pictures, Pivots int }

// Book — открытая книга.
type Book struct {
	f     *excelize.File
	pages []*page
	lost  Lost
	heavy bool   // больше MaxEdit
	mac   bool   // даты — с 1904 года
	data  []byte // книга файлом, если с тех пор её не меняли
}

// page — страница.
type page struct {
	name     string
	part     string
	used     map[Ref]bool
	formulas map[Ref]string // без «=»
	arrays   map[Ref]Range  // формула массива — в первой ячейке
	values   map[Ref]Value  // посчитано
	fresh    map[Ref]bool   // формула новее значения из файла
	shown    map[Ref]Cell
	end      Ref // нижний правый угол занятого; 0 — посчитать
	bottom   int // ниже этой строки в файле нет ничего, даже вида
	*scanned
}

// Value — чему равна формула.
type Value struct {
	Text  string // как показать
	Words string // ошибка словами
	raw   string
	kind  byte // n — число, s — текст, b — да или нет, e — ошибка
}

func (v Value) cellType() string {
	return map[byte]string{'s': "str", 'b': "b", 'e': "e"}[v.kind]
}

// Cell — ячейка, как её видно.
type Cell struct {
	Text    string
	Number  bool   // к правому краю
	Err     string // ошибка словами; Text — её код
	Formula bool
	Bold    bool
	Align   string
}

// guard — библиотека падает на испорченных файлах: это ошибка файла, а не программы.
func guard(err *error) {
	if r := recover(); r != nil {
		*err = fmt.Errorf("%w: %v", errDamaged, r)
	}
}

// Load — книга из файла; пустой файл — новая книга с одной страницей.
func Load(data []byte) (b *Book, err error) {
	defer guard(&err)
	if len(data) == 0 {
		data = Blank()
	}
	if bytes.HasPrefix(data, []byte{0xD0, 0xCF, 0x11, 0xE0}) {
		return nil, errPassword // так лежит и файл с паролем, и старый .xls
	}
	size, sheets, err := unpacked(data)
	if err != nil {
		return nil, err
	}
	if size > MaxOpen {
		return nil, errTooLarge
	}
	b = &Book{heavy: sheets > MaxEdit, data: data}
	// Временных файлов не писать: базу могли расшифровать, а /tmp — нет.
	b.f, err = excelize.OpenReader(bytes.NewReader(data), excelize.Options{UnzipSizeLimit: MaxOpen, UnzipXMLSizeLimit: MaxOpen})
	if err != nil {
		return nil, fmt.Errorf("%w: %v", errDamaged, err)
	}
	if len(b.f.GetSheetList()) == 0 || b.f.WorkBook == nil {
		return nil, errDamaged
	}
	if p := b.f.WorkBook.WorkbookPr; p != nil {
		b.mac = p.Date1904
	}
	if _, err := b.f.GetStyle(0); err != nil && b.f.Styles == nil {
		return nil, errDamaged
	}
	if err := b.readPages(); err != nil {
		return nil, err
	}
	b.lost = b.countLost()
	return b, nil
}

// Blank — новая книга.
func Blank() []byte {
	f := excelize.NewFile()
	buf, err := f.WriteToBuffer()
	if err != nil {
		panic(err) // без ввода-вывода не бывает
	}
	return buf.Bytes()
}

// IsBlank — в книге data пусто: одна страница без содержимого.
func IsBlank(data []byte) bool {
	b, err := Load(data)
	return err == nil && len(b.pages) == 1 && len(b.pages[0].used)+len(b.pages[0].formulas) == 0 && b.lost.String() == ""
}

// unpacked — сколько в книге байт без сжатия, всего и на страницах.
func unpacked(data []byte) (size, sheets uint64, err error) {
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return 0, 0, errDamaged
	}
	for _, f := range z.File {
		size += f.UncompressedSize64
		if strings.Contains(f.Name, "worksheets/") {
			sheets += f.UncompressedSize64
		}
	}
	return size, sheets, nil
}

// part — часть книги, как она лежит в файле.
func (b *Book) part(name string) []byte {
	v, _ := b.f.Pkg.Load(name)
	data, _ := v.([]byte)
	return data
}

// readPages — страницы по порядку; листы-диаграммы и спрятанные — мимо.
func (b *Book) readPages() error {
	dir, rels := "xl", []byte(nil)
	b.f.Pkg.Range(func(k, v any) bool {
		if name := k.(string); path.Base(name) == "workbook.xml.rels" {
			dir, rels = path.Dir(path.Dir(name)), v.([]byte)
		}
		return true
	})
	var links struct {
		Rel []struct {
			ID     string `xml:"Id,attr"`
			Type   string `xml:"Type,attr"`
			Target string `xml:"Target,attr"`
		} `xml:"Relationship"`
	}
	if err := xml.Unmarshal(rels, &links); err != nil {
		return errDamaged
	}
	parts := map[string]string{}
	for _, r := range links.Rel {
		if !strings.HasSuffix(r.Type, "/worksheet") {
			continue
		}
		if parts[r.ID] = path.Join(dir, r.Target); strings.HasPrefix(r.Target, "/") {
			parts[r.ID] = strings.TrimPrefix(r.Target, "/")
		}
	}
	var hidden []*page
	for _, s := range b.f.WorkBook.Sheets.Sheet {
		name := parts[s.ID]
		if name == "" {
			continue
		}
		data := b.part(name)
		sc, err := scanPage(data)
		if err != nil {
			return errDamaged
		}
		if now := unshare(data, sc); !bytes.Equal(now, data) {
			b.f.Pkg.Store(name, now)
		}
		p := &page{name: s.Name, part: name, bottom: sc.bottom, scanned: sc, used: map[Ref]bool{}, formulas: map[Ref]string{},
			arrays: map[Ref]Range{}, values: map[Ref]Value{}, fresh: map[Ref]bool{}, shown: map[Ref]Cell{}}
		for _, c := range sc.cells {
			if c.full || c.fTo > 0 {
				p.used[c.ref] = true
			}
			if c.formula != "" {
				p.formulas[c.ref] = c.formula
			}
			if c.kind != "" { // массив и таблица данных: ячейки в них считаются вместе
				if r, ok := parseRange(c.area); ok {
					p.arrays[c.ref] = r
				}
			}
		}
		sc.cells = nil
		if s.State == "hidden" || s.State == "veryHidden" {
			hidden = append(hidden, p)
			continue
		}
		b.pages = append(b.pages, p)
	}
	if b.pages = append(b.pages, hidden...); len(b.pages) == 0 {
		return errDamaged
	}
	return nil
}

// Pages — имена видимых страниц.
func (b *Book) Pages() []string {
	var out []string
	for i, p := range b.pages {
		if i == 0 || b.visible(p.name) {
			out = append(out, p.name)
		}
	}
	return out
}

func (b *Book) visible(name string) bool {
	on, err := b.f.GetSheetVisible(name)
	return on || err != nil
}

var (
	chartRe   = regexp.MustCompile(`^xl/charts/chart(Ex)?\d*\.xml$`)
	pictureRe = regexp.MustCompile(`^xl/media/`)
	pivotRe   = regexp.MustCompile(`^xl/pivotTables/[^/]+\.xml$`)
)

func (b *Book) countLost() (l Lost) {
	b.f.Pkg.Range(func(k, _ any) bool {
		switch name := k.(string); {
		case chartRe.MatchString(name):
			l.Charts++
		case pictureRe.MatchString(name):
			l.Pictures++
		case pivotRe.MatchString(name):
			l.Pivots++
		}
		return true
	})
	return l
}

// ——— Показ ———

// anchor — ячейка, которую видно на месте c: у объединённых — первая.
func (p *page) anchor(c Ref) Ref {
	if m, ok := p.merged(c); ok {
		return m.A
	}
	return c
}

func (p *page) merged(c Ref) (Range, bool) {
	for _, m := range p.merges {
		if m.has(c) {
			return m, true
		}
	}
	return Range{c, c}, false
}

// last — нижний правый угол занятого.
func (p *page) last() Ref {
	if p.end == (Ref{}) {
		p.end = Ref{1, 1}
		for c := range p.used {
			p.end.Col, p.end.Row = max(p.end.Col, c.Col), max(p.end.Row, c.Row)
		}
	}
	return p.end
}

// cell — ячейка c, как её видно.
func (b *Book) cell(p *page, c Ref) (out Cell) {
	if !p.used[c] {
		return Cell{}
	}
	if v, ok := p.shown[c]; ok {
		return v
	}
	defer func() { // на испорченном файле ячейка просто пуста
		_ = recover()
		p.shown[c] = out
	}()
	f := b.format(p, c)
	out.Bold, out.Align = f.Bold, f.Align
	_, out.Formula = p.formulas[c]
	if out.Formula {
		if v, ok := p.values[c]; ok {
			out.Text, out.Number, out.Err = v.Text, v.kind == 'n', v.Words
			return out
		}
		if p.fresh[c] {
			return out // ещё считается
		}
	}
	text, _ := b.f.GetCellValue(p.name, c.String())
	kind, _ := b.f.GetCellType(p.name, c.String())
	raw, _ := b.f.GetCellValue(p.name, c.String(), rawValue)
	v, err := parseFloat(raw)
	switch {
	case kind == excelize.CellTypeError || out.Formula && errorWords(text) != "":
		out.Err = cmp.Or(errorWords(text), "error")
	case err == nil && (kind == excelize.CellTypeUnset || kind == excelize.CellTypeNumber || kind == excelize.CellTypeDate || kind == excelize.CellTypeFormula):
		if out.Number = true; text == raw {
			text = general(v)
		}
	}
	out.Text = text
	return out
}

// edit — содержимое ячейки, как его правят: формула с «=», число без оформления.
func (b *Book) edit(p *page, c Ref) string {
	if !p.used[c] {
		return ""
	}
	if f, ok := p.formulas[c]; ok {
		return "=" + cutPrefixes.Replace(f)
	}
	raw, _ := b.f.GetCellValue(p.name, c.String(), rawValue)
	kind, _ := b.f.GetCellType(p.name, c.String())
	if kind == excelize.CellTypeUnset || kind == excelize.CellTypeNumber {
		if v, err := parseFloat(raw); err == nil {
			return b.format(p, c).write(v, b.mac)
		}
	}
	if kind == excelize.CellTypeBool {
		return map[string]string{"1": "TRUE", "0": "FALSE"}[raw]
	}
	return raw
}

// isNumber — в ячейке число, а не текст и не формула.
func (b *Book) isNumber(p *page, c Ref) bool {
	kind, err := b.f.GetCellType(p.name, c.String())
	_, formula := p.formulas[c]
	return p.used[c] && err == nil && !formula && (kind == excelize.CellTypeUnset || kind == excelize.CellTypeNumber)
}

// ——— Правка ———

// touch — ячейку c изменили.
func (b *Book) touch(p *page, c Ref) {
	b.data = nil
	delete(p.shown, c)
	delete(p.values, c)
}

// arrayAt — ячейка внутри формулы массива: поодиночке их не меняют.
func (p *page) arrayAt(c Ref) bool {
	for _, r := range p.arrays {
		if r.has(c) {
			return true
		}
	}
	return false
}

// enter — записать в ячейку набранное s.
func (b *Book) enter(p *page, c Ref, s string) error {
	if c = p.anchor(c); p.arrayAt(c) {
		return errArray
	}
	f := b.format(p, c)
	if strings.HasPrefix(s, "=") && len(strings.TrimSpace(s)) > 1 && f.Type != Text {
		text, err := readFormula(s[1:])
		if err != nil {
			return err
		}
		if err := b.setFormula(p, c, text); err != nil {
			return err
		}
		if f.Type == None && dateFormulaRe.MatchString(text) {
			f.Type = Date
			return b.setFormat(p, c, f)
		}
		return nil
	}
	if v, ok := f.read(s, b.mac); ok {
		if err := b.setNumber(p, c, v); err != nil {
			return err
		}
		return b.widen(p, c)
	}
	return b.setText(p, c, s)
}

// dateFormulaRe — формула, которая вся — одна функция с датой: без формата она была бы
// непонятным числом.
var dateFormulaRe = regexp.MustCompile(`^(TODAY|DATE|EDATE|EOMONTH)\([^()]*(\([^()]*\)[^()]*)*\)$`)

func (b *Book) setText(p *page, c Ref, s string) error {
	if len([]rune(s)) > maxText {
		return fmt.Errorf("longer than %d characters", maxText)
	}
	b.touch(p, c)
	delete(p.formulas, c)
	if s == "" {
		delete(p.used, c)
		p.end = Ref{}
		return b.f.SetCellValue(p.name, c.String(), nil)
	}
	p.mark(c)
	return b.f.SetCellStr(p.name, c.String(), s)
}

func (b *Book) setNumber(p *page, c Ref, v float64) error {
	b.touch(p, c)
	delete(p.formulas, c)
	p.mark(c)
	return b.f.SetCellFloat(p.name, c.String(), v, -1, 64)
}

func (b *Book) setFormula(p *page, c Ref, text string) error {
	b.touch(p, c)
	if err := b.f.SetCellValue(p.name, c.String(), nil); err != nil { // без прежнего значения
		return err
	}
	p.mark(c)
	p.formulas[c], p.fresh[c] = text, true
	return b.f.SetCellFormula(p.name, c.String(), text)
}

func (p *page) mark(c Ref) {
	p.used[c] = true
	p.bottom = max(p.bottom, c.Row)
	if p.end != (Ref{}) {
		p.end = Ref{max(p.end.Col, c.Col), max(p.end.Row, c.Row)}
	}
}

// Bytes — книга файлом.
func (b *Book) Bytes() (data []byte, err error) {
	defer guard(&err)
	if b.data != nil {
		return b.data, nil
	}
	full := true
	if err := b.f.SetCalcProps(&excelize.CalcPropsOptions{FullCalcOnLoad: &full}); err != nil {
		return nil, err
	}
	buf, err := b.f.WriteToBuffer()
	if err != nil {
		return nil, err
	}
	b.data = buf.Bytes()
	return b.data, nil
}

// setWidth — ширина столбца в знаках.
func (b *Book) setWidth(p *page, col int, w float64) error {
	b.data = nil
	p.widths[col] = w
	return b.f.SetColWidth(p.name, colName(col), colName(col), w)
}

// ——— Строки и столбцы ———

// slide — перед строкой at (col — столбцом) вставить n пустых, при n < 0 — удалить -n
// начиная с неё. Адреса сдвигаются во всей книге: в формулах, именах и диаграммах.
func (b *Book) slide(p *page, col bool, at, n int) error {
	end := p.last()
	if n > 0 && (col && end.Col+n > MaxCols || !col && end.Row+n > MaxRows) {
		return errFull
	}
	for _, r := range p.arrays { // массив нельзя разрезать
		lo, hi := r.A.Row, r.B.Row
		if col {
			lo, hi = r.A.Col, r.B.Col
		}
		if n > 0 && at > lo && at <= hi || n < 0 && at <= hi && at-n > lo && !(at <= lo && at-n > hi) {
			return errArray
		}
	}
	type put struct {
		p    *page
		c    Ref
		text string
		area Range
	}
	var puts []put
	for _, q := range b.pages {
		for c, f := range q.formulas {
			to, area := Range{c, c}, q.arrays[c]
			if q == p {
				var ok bool
				if to, ok = adjustRange(to, col, at, n); !ok {
					continue
				}
				if area != (Range{}) {
					area, _ = adjustRange(area, col, at, n)
				}
			}
			puts = append(puts, put{q, to.A, adjustFormula(f, q.name, p.name, col, at, n), area})
		}
	}
	names := b.definedNames()
	fix := func(s string) string { return adjustFormula(s, "", p.name, col, at, n) }
	var err error
	switch {
	case n > 0 && col:
		err = b.f.InsertCols(p.name, colName(at), n)
	case n > 0:
		err = b.f.InsertRows(p.name, at, n)
	default:
		for i := 0; i < -n && err == nil; i++ {
			if col {
				err = b.f.RemoveCol(p.name, colName(at))
			} else {
				err = b.f.RemoveRow(p.name, at)
			}
		}
	}
	if err != nil {
		return err
	}
	for _, x := range puts {
		var opts []excelize.FormulaOpts
		if x.area != (Range{}) {
			opts = arrayOpts(x.area)
		} else if now, err := b.f.GetCellFormula(x.p.name, x.c.String()); err == nil && now == x.text {
			continue
		}
		if err := b.f.SetCellFormula(x.p.name, x.c.String(), x.text, opts...); err != nil {
			return err
		}
	}
	b.setNames(names, fix)
	b.fixCharts(fix)
	return b.reload(&move{part: p.part, name: p.name,
		formula: func(f, home string) string { return adjustFormula(f, home, p.name, col, at, n) },
		shift:   func(r Range) (Range, bool) { return adjustRange(r, col, at, n) }})
}

// arrayOpts — формула массива на area.
func arrayOpts(area Range) []excelize.FormulaOpts {
	ref, kind := area.A.String()+":"+area.B.String(), excelize.STCellFormulaTypeArray
	return []excelize.FormulaOpts{{Ref: &ref, Type: &kind}}
}

// reload — перечитать книгу после перестановок m (nil — адреса прежние): что где лежит,
// считается заново.
func (b *Book) reload(m *move) error {
	b.data = nil
	data, err := b.Bytes()
	if err == nil && m != nil {
		data, err = b.follow(data, *m)
	}
	if err != nil {
		return err
	}
	now, err := Load(data)
	if err != nil {
		return err
	}
	*b = *now
	return nil
}

// definedNames — чему равны имена диапазонов.
func (b *Book) definedNames() []string {
	var out []string
	if d := b.f.WorkBook.DefinedNames; d != nil {
		for _, n := range d.DefinedName {
			out = append(out, n.Data)
		}
	}
	return out
}

func (b *Book) setNames(was []string, fn func(string) string) {
	if d := b.f.WorkBook.DefinedNames; d != nil && len(d.DefinedName) == len(was) {
		for i := range d.DefinedName {
			d.DefinedName[i].Data = fn(was[i])
		}
	}
}

func (b *Book) fixCharts(fn func(string) string) {
	b.f.Pkg.Range(func(k, v any) bool {
		if name := k.(string); chartRe.MatchString(name) {
			b.f.Pkg.Store(name, rewriteTags(v.([]byte), "f", fn))
		}
		return true
	})
}

// ——— Страницы ———

func (b *Book) page(name string) *page {
	for _, p := range b.pages {
		if strings.EqualFold(p.name, name) {
			return p
		}
	}
	return nil
}

// addPage — новая страница в конце; её имя.
func (b *Book) addPage() (string, error) {
	taken := b.f.GetSheetList()
	name := ""
	for i := len(taken) + 1; name == "" || slices.ContainsFunc(taken, func(s string) bool { return strings.EqualFold(s, name) }); i++ {
		name = fmt.Sprintf("Sheet%d", i)
	}
	if _, err := b.f.NewSheet(name); err != nil {
		return "", err
	}
	return name, b.reload(nil)
}

// renamePage — новое имя страницы; ссылки на неё — следом.
func (b *Book) renamePage(from, to string) error {
	if to == from {
		return nil
	}
	if err := b.nameError(from, to); err != nil {
		return err
	}
	names := b.definedNames()
	if err := b.f.SetSheetName(from, to); err != nil {
		return err
	}
	if p := b.page(from); p != nil {
		p.name = to
	}
	return b.repoint(names, from, to)
}

// repoint — страница from теперь to; пусто — её больше нет.
func (b *Book) repoint(names []string, from, to string) error {
	fix := func(s string) string { return renameInFormula(s, from, to) }
	for _, p := range b.pages {
		for c, f := range p.formulas {
			now := fix(f)
			if now == f {
				continue
			}
			var opts []excelize.FormulaOpts
			if r, ok := p.arrays[c]; ok {
				opts = arrayOpts(r)
			}
			if err := b.f.SetCellFormula(p.name, c.String(), now, opts...); err != nil {
				return err
			}
		}
	}
	if to == "" { // часть имён ушла вместе со страницей
		names = b.definedNames()
	}
	b.setNames(names, fix)
	b.fixCharts(fix)
	return b.reload(&move{
		formula: func(f, _ string) string { return fix(f) },
		page: func(s string) string {
			if to != "" && strings.EqualFold(s, from) {
				return to
			}
			return s
		}})
}

// nameError — почему страницу from нельзя назвать to.
func (b *Book) nameError(from, to string) error {
	switch {
	case !strings.EqualFold(to, from) && slices.ContainsFunc(b.f.GetSheetList(), func(s string) bool { return strings.EqualFold(s, to) }):
		return errPageName
	case to == "":
		return errors.New("empty name")
	case len(utf16.Encode([]rune(to))) > excelize.MaxSheetNameLength:
		return errors.New("longer than 31 characters")
	case strings.ContainsAny(to, `:\/?*[]`):
		return errors.New(`no : \ / ? * [ ] in names`)
	case strings.HasPrefix(to, "'") || strings.HasSuffix(to, "'"):
		return errors.New("no ' at the ends")
	}
	return nil
}

// removePage — удалить страницу; последнюю видимую — нельзя.
func (b *Book) removePage(name string) error {
	if len(b.Pages()) < 2 {
		return errOnlyPage
	}
	if err := b.f.DeleteSheet(name); err != nil {
		return err
	}
	b.pages = slices.DeleteFunc(b.pages, func(p *page) bool { return p.name == name })
	return b.repoint(nil, name, "")
}
