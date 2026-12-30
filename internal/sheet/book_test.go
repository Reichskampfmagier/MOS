package sheet

import (
	"archive/zip"
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/xuri/excelize/v2"
)

// Файлы из Excel — тестовые файлы библиотеки: свои в репозиторий не кладутся.
func excelFile(t *testing.T, name string) []byte {
	t.Helper()
	dir, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", "github.com/xuri/excelize/v2").Output()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(strings.TrimSpace(string(dir)), "test", name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func open(t *testing.T, data []byte) *doc {
	t.Helper()
	d, err := newDoc(data, func() int { return 100 })
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// at — ячейка по адресу «B7» или «Data!B7».
func at(t *testing.T, d *doc, s string) (*page, Range) {
	t.Helper()
	p := d.pages[0]
	if name, rest, ok := strings.Cut(s, "!"); ok {
		if p, s = d.page(name), rest; p == nil {
			t.Fatalf("страницы %s нет", name)
		}
	}
	r, ok := parseRange(s)
	if !ok {
		t.Fatalf("адрес %q", s)
	}
	return p, r
}

// fill — набрать: адрес, текст, адрес, текст…
func fill(t *testing.T, d *doc, list ...string) {
	t.Helper()
	for i := 0; i < len(list); i += 2 {
		p, r := at(t, d, list[i])
		if err := d.do(p.name, r, func(b *Book) error { return b.enter(p, r.A, list[i+1]) }); err != nil {
			t.Fatalf("%s %q: %v", list[i], list[i+1], err)
		}
	}
}

func count(t *testing.T, d *doc) {
	t.Helper()
	data, err := d.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	c, err := Load(data)
	if err != nil {
		t.Fatal(err)
	}
	vals := Values{}
	c.calculate("", Range{}, func() bool { return false }, vals.put, func() {})
	d.take(vals)
}

// want — после расчёта: адрес, что видно, адрес, что видно…
func want(t *testing.T, d *doc, list ...string) {
	t.Helper()
	count(t, d)
	for i := 0; i < len(list); i += 2 {
		p, r := at(t, d, list[i])
		if got := d.cell(p, r.A).Text; got != list[i+1] {
			t.Errorf("%s: %q, нужно %q", list[i], got, list[i+1])
		}
	}
}

// formulas — что в ячейке, если её править.
func formulas(t *testing.T, d *doc, list ...string) {
	t.Helper()
	for i := 0; i < len(list); i += 2 {
		p, r := at(t, d, list[i])
		if got := d.edit(p, r.A); got != list[i+1] {
			t.Errorf("%s: %q, нужно %q", list[i], got, list[i+1])
		}
	}
}

func change(t *testing.T, d *doc, fn func(b *Book) error) {
	t.Helper()
	if err := d.do(d.pages[0].name, Range{}, fn); err != nil {
		t.Fatal(err)
	}
}

// again — книга, записанная и прочитанная снова.
func again(t *testing.T, d *doc) *doc {
	t.Helper()
	data, err := d.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	return open(t, data)
}

func TestEnterAndCount(t *testing.T) {
	t.Parallel()
	d := open(t, nil)
	fill(t, d, "A1", "12,5", "A2", "7", "A3", "=sum(a1:a2", "A4", "15%", "B1", "=A3/0", "B2", "=foo(1)", "B3", `=if(A2>5,"да","нет")`, "B4", "=A2>5")
	want(t, d, "A1", "12.5", "A3", "19.5", "A4", "15%", "B1", "#DIV/0!", "B2", "#NAME?", "B3", "да", "B4", "TRUE")
	formulas(t, d, "A3", "=SUM(A1:A2)", "A1", "12.5")
	p := d.pages[0]
	if c := d.cell(p, Ref{2, 1}); c.Err != "division by zero" {
		t.Errorf("слова ошибки: %q", c.Err)
	}
	if !d.cell(p, Ref{1, 1}).Number || d.cell(p, Ref{1, 4}).Number {
		t.Error("число — к правому краю, текст — к левому")
	}
	d = again(t, d)
	want(t, d, "A3", "19.5", "B3", "да")
	for _, bad := range []string{"=1+", "=SUM(A1))", `="abc`, "=*2"} {
		if err := d.do("", Range{}, func(b *Book) error { return b.enter(d.pages[0], Ref{5, 5}, bad) }); err == nil {
			t.Errorf("%s: принята", bad)
		}
	}
	if d.pages[0].used[Ref{5, 5}] {
		t.Error("негодная формула осталась в ячейке")
	}
}

// Формула ссылается сама на себя, прямо, через другие и через диапазон.
func TestLoop(t *testing.T) {
	t.Parallel()
	d := open(t, nil)
	fill(t, d, "A1", "=A1+1", "B1", "=B2", "B2", "=B3*2", "B3", "=B1", "C1", "1", "C2", "=SUM(C1:C3)", "C3", "=C2", "D1", "=B1+1", "D2", "=C1+1")
	want(t, d, "A1", "loop", "B1", "loop", "B2", "loop", "B3", "loop", "C2", "loop", "D1", "loop", "D2", "2")
	fill(t, d, "B3", "4", "C3", "2")
	want(t, d, "B1", "8", "D1", "9", "C1", "1", "C2", "loop")
	fill(t, d, "C2", "=C1+C3")
	want(t, d, "C2", "3")
}

// Ошибка в ячейке — ошибка и у суммы, где она есть; IFERROR её ловит.
func TestErrorsSpread(t *testing.T) {
	t.Parallel()
	d := open(t, nil)
	fill(t, d, "A1", "1", "A2", "=1/0", "A3", "=SUM(A1:A2)", "A4", "=A3+1", "A5", "=IFERROR(SUM(A1:A2),7)", "A6", "=COUNT(A1:A2)", "A7", "=IF(A1=1,3,SUM(A1:A2))", "A8", "=SUM(A3:A4)")
	want(t, d, "A3", "#DIV/0!", "A4", "#DIV/0!", "A5", "7", "A6", "1", "A7", "3", "A8", "#DIV/0!")
	fill(t, d, "A2", "4")
	want(t, d, "A3", "5", "A4", "6", "A5", "5", "A8", "11")
}

// Отмена возвращает файл в точности, возврат — правку.
func TestUndo(t *testing.T) {
	t.Parallel()
	was := excelFile(t, "Book1.xlsx")
	d := open(t, was)
	fill(t, d, "A1", "новое")
	if _, ok, err := d.back(false); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if now, _ := d.Bytes(); !bytes.Equal(now, was) {
		t.Error("после отмены файл другой")
	}
	if _, ok, _ := d.back(false); ok {
		t.Error("отменять больше нечего")
	}
	if _, ok, err := d.back(true); !ok || err != nil {
		t.Fatal(ok, err)
	}
	want(t, d, "A1", "новое")
}

// parts — части книги; у XML — только то, что в ней значит.
func parts(t *testing.T, data []byte) map[string][]byte {
	t.Helper()
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string][]byte{}
	for _, f := range z.File {
		r, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		out[strings.ToLower(f.Name)], _ = io.ReadAll(r)
		r.Close()
	}
	return out
}

// Чужой файл после правки: на месте и все его части, и остальные ячейки с видом.
func TestKeepsForeign(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"Book1.xlsx", "CalcChain.xlsx", "MergeCell.xlsx", "OverflowNumericCell.xlsx", "SharedStrings.xlsx"} {
		was := excelFile(t, name)
		d := open(t, was)
		type look struct {
			text  string
			style string
		}
		see := func(d *doc) map[string]look {
			out := map[string]look{}
			for _, p := range d.pages {
				for c := range p.used {
					id, _ := d.styleAt(p, c)
					st, err := d.f.GetStyle(id)
					if err != nil {
						t.Fatal(name, err)
					}
					fill, font := "", ""
					if len(st.Fill.Color) > 0 {
						fill = st.Fill.Color[0]
					}
					if st.Font != nil {
						font = st.Font.Family + st.Font.Color
					}
					out[p.name+"!"+c.String()] = look{d.cell(p, c).Text + "|" + d.edit(p, c), fill + "|" + font}
				}
			}
			return out
		}
		before := see(d)
		p := d.pages[0]
		change(t, d, func(b *Book) error { return b.enter(p, Ref{30, 90}, "=1+2") })
		change(t, d, func(b *Book) error {
			return b.reformat(b.pages[0], Range{Ref{30, 90}, Ref{31, 91}}, Cells, func(f *Format) { f.Bold = true })
		})
		d = again(t, d)
		after := see(d)
		if delete(after, p.name+"!AD90"); len(before) != len(after) {
			t.Errorf("%s: ячеек %d, было %d", name, len(after), len(before))
		}
		for k, v := range before {
			if after[k] != v {
				t.Errorf("%s %s: %v, было %v", name, k, after[k], v)
			}
		}
		now := parts(t, func() []byte { b, _ := d.Bytes(); return b }())
		for part, data := range parts(t, was) {
			switch {
			case part == "xl/calcchain.xml": // порядок расчёта: Excel строит его сам
			case now[part] == nil:
				t.Errorf("%s: пропала часть %s", name, part)
			case strings.Contains(part, "media/") && !bytes.Equal(now[part], data):
				t.Errorf("%s: изменилась картинка %s", name, part)
			}
		}
	}
}

func TestLost(t *testing.T) {
	t.Parallel()
	if got := open(t, excelFile(t, "Book1.xlsx")).lost.String(); got != "2 charts, 1 picture not shown" {
		t.Errorf("%q", got)
	}
	f := excelize.NewFile()
	for _, at := range []string{"D1", "D20"} {
		if err := f.AddChart("Sheet1", at, &excelize.Chart{Type: excelize.Col, Series: []excelize.ChartSeries{{Name: "Sheet1!$A$1", Categories: "Sheet1!$A$2:$A$5", Values: "Sheet1!$B$2:$B$5"}}}); err != nil {
			t.Fatal(err)
		}
	}
	d := open(t, func() []byte { b, _ := f.WriteToBuffer(); return b.Bytes() }())
	if got := d.lost.String(); got != "2 charts not shown" {
		t.Errorf("%q", got)
	}
	// Диаграмма идёт за своими ячейками.
	change(t, d, func(b *Book) error { return b.slide(b.pages[0], false, 1, 1) })
	change(t, d, func(b *Book) error { return b.renamePage("Sheet1", "Мои данные") })
	data, _ := d.Bytes()
	if chart := string(parts(t, data)["xl/charts/chart1.xml"]); !strings.Contains(chart, "&#39;Мои данные&#39;!$B$3:$B$6") {
		t.Errorf("адреса диаграммы: %s", chart[strings.Index(chart, "<c:f>"):][:80])
	}
}

// Негодный файл — слово вместо сетки.
func TestRefuses(t *testing.T) {
	t.Parallel()
	for name, want := range map[string]string{"encryptAES.xlsx": "password protected", "encryptSHA1.xlsx": "password protected", "BadWorkbook.xlsx": "damaged file", "vbaProject.bin": "password protected"} {
		if _, err := Load(excelFile(t, name)); err == nil || !strings.HasPrefix(err.Error(), want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	book := excelFile(t, "Book1.xlsx")
	for _, data := range [][]byte{[]byte("просто текст"), book[:len(book)/2], []byte("PK\x03\x04")} {
		if _, err := Load(data); err == nil {
			t.Error("негодный файл открылся")
		}
	}
}

// Общие формулы Excel: переписали первую — остальные живы.
func TestSharedFormula(t *testing.T) {
	t.Parallel()
	f := excelize.NewFile()
	kind, area := excelize.STCellFormulaTypeShared, "C1:C4"
	for i := 1; i <= 4; i++ {
		_ = f.SetCellValue("Sheet1", Ref{1, i}.String(), i)
	}
	if err := f.SetCellFormula("Sheet1", "C1", "A1*2", excelize.FormulaOpts{Type: &kind, Ref: &area}); err != nil {
		t.Fatal(err)
	}
	buf, _ := f.WriteToBuffer()
	d := open(t, buf.Bytes())
	formulas(t, d, "C1", "=A1*2", "C3", "=A3*2")
	fill(t, d, "C1", "5")
	d = again(t, d)
	formulas(t, d, "C1", "5", "C2", "=A2*2", "C4", "=A4*2")
	want(t, d, "C4", "8")
}

func TestRowsAndColumns(t *testing.T) {
	t.Parallel()
	d := open(t, nil)
	fill(t, d, "A1", "1", "A2", "2", "A3", "3", "B1", "=SUM(A1:A3)", "B2", "=A2", "B3", "=A3*10")
	change(t, d, func(b *Book) error { _, err := b.addPage(); return err })
	fill(t, d, "Sheet2!A1", "=Sheet1!A3")
	change(t, d, func(b *Book) error { return b.insert(b.pages[0], false, 2, 1) })
	formulas(t, d, "B1", "=SUM(A1:A4)", "B3", "=A3", "B4", "=A4*10", "Sheet2!A1", "=Sheet1!A4")
	change(t, d, func(b *Book) error { return b.slide(b.pages[0], false, 3, -1) }) // там была двойка
	formulas(t, d, "B1", "=SUM(A1:A3)", "B3", "=A3*10", "Sheet2!A1", "=Sheet1!A3")
	fill(t, d, "C1", "=A3")
	change(t, d, func(b *Book) error { return b.slide(b.pages[0], false, 3, -1) })
	want(t, d, "C1", "#REF!", "Sheet2!A1", "#REF!", "B1", "1")
	formulas(t, d, "C1", "=#REF!")
	change(t, d, func(b *Book) error { return b.slide(b.pages[0], true, 1, 1) })
	formulas(t, d, "C1", "=SUM(B1:B2)", "B1", "1")
	change(t, d, func(b *Book) error { return b.slide(b.pages[0], true, 2, -1) })
	want(t, d, "A1", "", "B1", "#REF!")
}

func TestPages(t *testing.T) {
	t.Parallel()
	d := open(t, nil)
	change(t, d, func(b *Book) error { _, err := b.addPage(); return err })
	fill(t, d, "Sheet2!A1", "5", "A1", "=Sheet2!A1*2")
	change(t, d, func(b *Book) error { return b.renamePage("Sheet2", "Итоги 2026") })
	formulas(t, d, "A1", "='Итоги 2026'!A1*2")
	want(t, d, "A1", "10")
	for name, want := range map[string]string{"sheet1": "page name is taken", "": "empty name", "a/b": `no : \ / ? * [ ] in names`, strings.Repeat("я", 32): "longer than 31 characters"} {
		if err := d.do("", Range{}, func(b *Book) error { return b.renamePage("Итоги 2026", name) }); err == nil || err.Error() != want {
			t.Errorf("%q: %v", name, err)
		}
	}
	change(t, d, func(b *Book) error { return b.removePage("Итоги 2026") })
	want(t, d, "A1", "#REF!")
	if err := d.removePage("Sheet1"); err != errOnlyPage {
		t.Error("единственная страница удалилась")
	}
	if got := d.Pages(); !slices.Equal(got, []string{"Sheet1"}) {
		t.Error(got)
	}
}

func TestReformat(t *testing.T) {
	t.Parallel()
	d := open(t, nil)
	fill(t, d, "A1", "1234.5", "A2", "24-12-1990", "A3", "15%", "A4", "слово", "A5", "=A1*2", "A6", "0.15")
	set := func(addr string, whole Whole, fn func(*Format)) {
		t.Helper()
		p, r := at(t, d, addr)
		change(t, d, func(b *Book) error { return b.reformat(p, r, whole, fn) })
	}
	set("A1", Cells, func(f *Format) { f.Type, f.Currency, f.Decimals = Money, "$", 2 })
	set("A2", Cells, func(f *Format) { f.Type = Date })
	set("A3", Cells, func(f *Format) { f.Type = Percent })
	set("A5", Cells, func(f *Format) { f.Type, f.Decimals, f.Bold, f.Align = Number, 1, true, "center" })
	set("A6", Cells, func(f *Format) { f.Type = Percent })
	want(t, d, "A1", "$1,234.50", "A2", "24-12-1990", "A3", "15%", "A4", "слово", "A5", "2,469.0", "A6", "15%")
	formulas(t, d, "A1", "1234.5", "A2", "24-12-1990", "A3", "15%", "A6", "15%")
	d = again(t, d)
	want(t, d, "A1", "$1,234.50", "A2", "24-12-1990", "A5", "2,469.0")
	if c := d.cell(d.pages[0], Ref{1, 5}); !c.Bold || c.Align != "center" {
		t.Errorf("вид: %+v", c)
	}
	set("A2", Cells, func(f *Format) { f.Type = None })
	want(t, d, "A2", "24-12-1990")
	set("A1", Cells, func(f *Format) { f.Type = Text })
	if d.cell(d.pages[0], Ref{1, 1}).Number {
		t.Error("под текстом осталось число")
	}
	// Столбец целиком: и занятые ячейки, и будущие.
	set("B1", Columns, func(f *Format) { f.Type = Date })
	fill(t, d, "B40", "1-2-2026")
	want(t, d, "B40", "01-02-2026")
	set("A50", Rows, func(f *Format) { f.Type = Percent })
	fill(t, d, "D50", "7")
	want(t, d, "D50", "7%")
	fill(t, d, "E1", "=TODAY()")
	if got := d.format(d.pages[0], Ref{5, 1}).Type; got != Date {
		t.Error("сегодняшний день — числом")
	}
}

func TestCopy(t *testing.T) {
	t.Parallel()
	d := open(t, nil)
	fill(t, d, "A1", "1", "A2", "2", "B1", "=A1*$A$2")
	paste := func(from, to string, cut bool) {
		t.Helper()
		p, r := at(t, d, from)
		_, to2 := at(t, d, to)
		k, _ := d.copyCells(p, r, cut)
		change(t, d, func(b *Book) error { _, err := b.paste(p, to2, k, true); return err })
	}
	paste("B1", "B2:C3", false)
	formulas(t, d, "B2", "=A2*$A$2", "C3", "=B3*$A$2")
	paste("B1", "D1", true)
	formulas(t, d, "D1", "=A1*$A$2")
	paste("A1:B2", "F1", false)
	formulas(t, d, "F1", "1", "F2", "2", "G1", "=F1*$A$2")
	p := d.pages[0]
	change(t, d, func(b *Book) error {
		_, err := b.paste(p, Range{Ref{1, 10}, Ref{1, 10}}, foreign("имя\t12,5\r\n007\t=A1\r\n"), false)
		return err
	})
	want(t, d, "A10", "имя", "B10", "12.5", "A11", "007", "B11", "1")
	k, _ := d.copyCells(p, Range{Ref{1, 10}, Ref{2, 11}}, false)
	if k.Text != "имя\t12.5\n007\t1" {
		t.Errorf("текст: %q", k.Text)
	}
}

// Рядом с формулами в файле — их значения, и текст при них остаётся текстом.
func TestValuesInFile(t *testing.T) {
	t.Parallel()
	d := open(t, nil)
	fill(t, d, "A1", "2", "A2", "=A1*3", "A3", `="a<"&A1`, "A4", "=1/0", "A5", "=A1=2", "A6", "=A6")
	count(t, d)
	data, _ := d.Bytes()
	vals := Values{"Sheet1": d.pages[0].values}
	data, err := d.withValues(data, vals)
	if err != nil {
		t.Fatal(err)
	}
	f, err := excelize.OpenReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	for at, want := range map[string]string{"A2": "6", "A3": "a<2", "A4": "#DIV/0!", "A5": "TRUE", "A6": "0"} {
		if got, _ := f.GetCellValue("Sheet1", at); got != want {
			t.Errorf("%s: %q, нужно %q", at, got, want)
		}
		if got, _ := f.GetCellFormula("Sheet1", at); got == "" {
			t.Errorf("%s: формула пропала", at)
		}
	}
	d = open(t, data) // сразу видно, без расчёта
	if got := d.cell(d.pages[0], Ref{1, 2}); got.Text != "6" || !got.Number {
		t.Errorf("A2: %+v", got)
	}
}
