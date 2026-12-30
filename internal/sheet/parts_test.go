package sheet

import (
	"archive/zip"
	"bytes"
	"errors"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/xuri/excelize/v2"
)

// foreignBook — книга с тем, чего лист не показывает: заметка, условный цвет, ссылка на
// ячейку, таблица Excel и сводная.
func foreignBook(t *testing.T) []byte {
	t.Helper()
	f := excelize.NewFile()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(f.SetSheetName("Sheet1", "Data"))
	for i, row := range [][]any{{"Месяц", "Сумма"}, {"Январь", 10}, {"Февраль", 20}, {"Март", 30}} {
		must(f.SetSheetRow("Data", Ref{1, i + 1}.String(), &row))
	}
	must(f.AddComment("Data", excelize.Comment{Cell: "A3", Author: "а", Text: "заметка"}))
	must(f.AddComment("Data", excelize.Comment{Cell: "B4", Author: "а", Text: "вторая"}))
	red, err := f.NewConditionalStyle(&excelize.Style{Font: &excelize.Font{Color: "9A0511"}})
	must(err)
	must(f.SetConditionalFormat("Data", "A2:B4", []excelize.ConditionalFormatOptions{{Type: "formula", Criteria: "$B2>$B$4", Format: &red}}))
	must(f.SetCellHyperLink("Data", "D1", "Data!B4", "Location"))
	must(f.AddTable("Data", &excelize.Table{Range: "A1:B4", Name: "Траты"}))
	_, err = f.NewSheet("Pivot")
	must(err)
	must(f.AddPivotTable(&excelize.PivotTableOptions{DataRange: "Data!A1:B4", PivotTableRange: "Pivot!A3:D9",
		Rows: []excelize.PivotTableField{{Data: "Месяц"}}, Data: []excelize.PivotTableField{{Data: "Сумма"}}}))
	buf, err := f.WriteToBuffer()
	must(err)
	return buf.Bytes()
}

// all — все части файла, чьё имя содержит name.
func all(t *testing.T, data []byte, name string) string {
	t.Helper()
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	for _, f := range z.File {
		if strings.Contains(f.Name, name) {
			r, err := f.Open()
			if err != nil {
				t.Fatal(err)
			}
			text, _ := io.ReadAll(r)
			r.Close()
			out.Write(text)
		}
	}
	return out.String()
}

func (w *window) file() []byte {
	w.Helper()
	data, err := os.ReadFile(w.path)
	if err != nil {
		w.Fatal(err)
	}
	return data
}

func holds(t *testing.T, what, text string, want ...string) {
	t.Helper()
	for _, s := range want {
		if !strings.Contains(text, s) {
			t.Errorf("%s: нет %q в\n%.1500s", what, s, text)
		}
	}
}

func TestHiddenPartsMove(t *testing.T) {
	t.Parallel()
	w := sheet(t, foreignBook(t))
	w.keys("down", "left", "ctrl+a") // пустая строка после второй
	data := w.file()
	holds(t, "заметки", all(t, data, "comments"), `ref="A4"`, `ref="B5"`)
	holds(t, "окошки", all(t, data, ".vml"), "<x:Row>3</x:Row>", "<x:Row>4</x:Row>")
	holds(t, "страница", all(t, data, "worksheets/sheet1.xml"), "$B2&gt;$B$5", `location="Data!B5"`)
	holds(t, "сводная", all(t, data, "pivotCacheDefinition1.xml"), `ref="A1:B5"`)
	w.keys("ctrl+z", "ctrl+home", "down", "down", "left", "x", "enter") // третья — с заметкой
	data = w.file()
	if s := all(t, data, "comments"); strings.Contains(s, "заметка") || !strings.Contains(s, `ref="B3"`) {
		t.Errorf("заметка удалённой строки: %s", s)
	}
	w.keys("ctrl+n")
	for range "Data" {
		w.keys("backspace")
	}
	w.keys("'Год", "enter")
	data = w.file()
	holds(t, "сводная", all(t, data, "pivotCacheDefinition1.xml"), `sheet="Год"`)
	holds(t, "ссылка", all(t, data, "worksheets/sheet1.xml"), `location="Год!B3"`)
	if _, err := excelize.OpenReader(bytes.NewReader(data)); err != nil {
		t.Error(err)
	}
}

func TestTableHeads(t *testing.T) {
	t.Parallel()
	w := sheet(t, foreignBook(t)).keys("'Дата", "enter", "right", "'2024", "enter")
	holds(t, "таблица", all(t, w.file(), "tables/"), `name="Дата"`, `name="2024"`)
	if v := w.tab.doc.cell(w.tab.now(), Ref{2, 1}); v.Number {
		t.Error("заголовок таблицы стал числом")
	}
	w.keys("'Дата", "enter").top("B1  Дата2").keys("enter", "ctrl+backspace", "enter").top("B1  Column2")
}

func TestForeignPageGone(t *testing.T) {
	t.Parallel()
	w := sheet(t, nil).keys("'1", "enter")
	other := open(t, w.file())
	if err := other.renamePage("Sheet1", "Другая"); err != nil {
		t.Fatal(err)
	}
	data, _ := other.Bytes()
	if err := os.WriteFile(w.path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	w.run(w.tab.Check())
	if names, _, _ := w.tab.Pages(); names[0] != "Другая" {
		t.Error(names)
	}
	w.top("A1  1")
}

// Пока спрашивают, чей файл оставить, из листа не уходят: своей правки на диске ещё нет.
func TestClashKeeps(t *testing.T) {
	t.Parallel()
	w := sheet(t, nil).keys("'1", "enter")
	other := open(t, nil)
	fill(t, other, "A1", "чужое")
	data, _ := other.Bytes()
	if err := os.WriteFile(w.path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	w.keys("'2", "enter")
	if _, ok := w.tab.Finish(); ok || !w.tab.Clash() {
		t.Error("своя правка потеряна молча")
	}
}

func TestRenameKeepsPlace(t *testing.T) {
	t.Parallel()
	w := sheet(t, nil).keys("up", "up", "ctrl+a", "right", "down", "down", "ctrl+n", "'x", "enter").top("B3")
	w.keys("ctrl+z", "ctrl+shift+z")
	if names, cur, _ := w.tab.Pages(); cur != 1 || names[1] != "Sheet2x" {
		t.Error(names, cur)
	}
}

func TestFormulaKind(t *testing.T) {
	t.Parallel()
	for f, text := range map[string]bool{`LEFT("12",1)+1`: false, `LEFT("12",1)`: true, `1&2`: true, `SUM(1,2)`: false, `VALUE("1"&"2")`: false,
		`(LEFT("1",1))*2`: false, `CONCATENATE("(",1)`: true} {
		if givesText(f) != text {
			t.Errorf("%s: %v", f, !text)
		}
	}
}

func TestWideAnswer(t *testing.T) {
	t.Parallel()
	w := sheet(t, nil).keys("'=1000000*1000000", "enter")
	holds(t, "экран", w.screen()[4], "1000000000000")
	if d := open(t, w.file()); d.pages[0].widths[1] == 0 {
		t.Error("ширина не в файле")
	}
}

// У выделенных ячеек разный вид — зелёного в списке нет ни у кого.
func TestMixedFormat(t *testing.T) {
	t.Parallel()
	w := sheet(t, nil).keys("'1", "enter", "ctrl+b", "enter", "down", "down", "enter", "esc", "shift+right", "ctrl+b")
	holds(t, "окошко", strings.Join(w.screen(), "\n"), "type       mixed", "bold       off")
	w.keys("enter")
	if s := strings.Join(w.screen(), "\n"); strings.Contains(s, "●") || !strings.Contains(s, "○ number") {
		t.Error(s)
	}
	w.keys("enter") // стоит на number: теперь он у всех
	holds(t, "окошко", strings.Join(w.screen(), "\n"), "type       number")
}

// Правка упала на полпути — книга прежняя, и следующая правка половину не запишет.
func TestHalfDone(t *testing.T) {
	t.Parallel()
	d := open(t, nil)
	fill(t, d, "A1", "1", "A2", "=A1")
	broken := errors.New("не вышло")
	if err := d.do("Sheet1", Range{}, func(b *Book) error {
		if err := b.f.InsertRows("Sheet1", 1, 1); err != nil {
			t.Fatal(err)
		}
		return broken
	}); err != broken {
		t.Fatal(err)
	}
	fill(t, d, "B1", "2")
	formulas(t, d, "A1", "1", "A2", "=A1", "B1", "2", "A3", "")
}
