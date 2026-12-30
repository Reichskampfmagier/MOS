package main

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/xuri/excelize/v2"

	"mos/internal/sheet"
)

// sheetModel — открытый пустой лист «Траты.xlsx».
func sheetModel(t *testing.T, w, h int) (model, string) {
	t.Helper()
	b := treeBase(t)
	put(t, b, "Траты.xlsx", string(sheet.Blank()))
	put(t, b, "б.md", "к [[Траты.xlsx]]\n")
	m := treeModel(t, b)
	m.width, m.height, m.open, m.focus, m.set.Write = w, h, true, focusEditor, true
	m.cw, m.ch, m.ready = 10, 20, true
	m.tabs, m.nums = []string{"Траты.xlsx"}, []int{1}
	return drive(t, m, nil), b
}

func seen(m model) []string { return strings.Split(ansi.Strip(m.render()), "\n") }

// sheetText — что в файле, по строкам, через табуляцию.
func sheetText(t *testing.T, base, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(base, name))
	if err != nil {
		t.Fatal(err)
	}
	f, err := excelize.OpenReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	rows, err := f.GetRows(f.GetSheetName(0), excelize.Options{RawCellValue: true})
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for y, r := range rows {
		for x := range r {
			c, _ := excelize.CoordinatesToCellName(x+1, y+1)
			if s, _ := f.GetCellFormula(f.GetSheetName(0), c); s != "" {
				r[x] = "=" + s
			}
		}
		out = append(out, strings.TrimRight(strings.Join(r, "\t"), "\t"))
	}
	return strings.TrimRight(strings.Join(out, "\n"), "\n")
}

func TestSheetTab(t *testing.T) {
	m, b := sheetModel(t, 100, 30)
	m = tkeys(t, m, "'2 enter down '3 enter down '=SUM( up shift+up enter")
	if got := sheetText(t, b, "Траты.xlsx"); got != "2\n3\n=SUM(A1:A2)" {
		t.Fatalf("в файле %q", got)
	}
	rows := seen(m)
	text := strings.Join(rows, "\n")
	for _, want := range []string{"A3  =SUM(A1:A2)", " Sheet1 ", "│        5 │", "Траты.xlsx ─ write", "┴"} {
		if !strings.Contains(text, want) {
			t.Errorf("нет %q:\n%s", want, text)
		}
	}
	for i, r := range rows {
		if n := ansi.StringWidth(r); n != 100 && i < len(rows)-1 {
			t.Errorf("строка %d: %d знаков", i, n)
		}
	}
	if m.layout().open {
		t.Error("у листа открылась боковая панель")
	}
	// Уходят на другую вкладку посреди набора — набранное сохраняется.
	m = tkeys(t, m, "down '7 ctrl+y")
	if got := sheetText(t, b, "Траты.xlsx"); got != "2\n3\n=SUM(A1:A2)\n7" {
		t.Errorf("после ухода %q", got)
	}
	m = tkeys(t, m, "ctrl+1")
	if m.sheet() == "" || m.shownSheet().Typing() {
		t.Error("вкладка листа не вернулась")
	}
	// Незаконченная формула не отпускает.
	if m = tkeys(t, m, "'=1+ ctrl+y"); m.graphOn() || !m.shownSheet().Typing() {
		t.Error("ушли с недописанной формулой")
	}
	m = tkeys(t, m, "esc ctrl+i '9 enter")
	if got := sheetText(t, b, "Траты.xlsx"); strings.Contains(got, "9") {
		t.Errorf("правка в read: %q", got)
	}
}

func TestSheetCreate(t *testing.T) {
	b := treeBase(t)
	m := treeModel(t, b)
	m.focus = focusTree
	m = dkeys(t, at(t, m, "а.md"), ctrlA, tea.KeyPressMsg{Code: 'e', Text: "e"})
	m = dkeys(t, dkeys(t, m, txt("смета")...), enterKey)
	if m.err != "" || sheetText(t, b, "смета.xlsx") != "" {
		t.Fatalf("%q", m.err)
	}
	m.focus = focusTree
	if m = tkeys(t, m, "ctrl+z"); has(t, filepath.Join(b, "смета.xlsx")) {
		t.Errorf("создание не отменилось: %q", m.err)
	}
}

// Файл переехал — лист тот же, и пишет уже туда; файл изменили снаружи — видно.
func TestSheetFollow(t *testing.T) {
	m, b := sheetModel(t, 100, 30)
	m = tkeys(t, m, "'2 enter")
	s := m.shownSheet()
	if err := os.Rename(filepath.Join(b, "Траты.xlsx"), filepath.Join(b, "Год.xlsx")); err != nil {
		t.Fatal(err)
	}
	m = drive(t, m, treeOpMsg{moves: [][2]string{{"Траты.xlsx", "Год.xlsx"}}})
	if m.shownSheet() != s {
		t.Fatal("лист потерялся")
	}
	m.focus = focusEditor
	m = tkeys(t, m, "down '3 enter")
	if got := sheetText(t, b, "Год.xlsx"); got != "2\n3" || has(t, filepath.Join(b, "Траты.xlsx")) {
		t.Fatalf("%q", got)
	}
	put(t, b, "Год.xlsx", string(sheet.Blank()))
	m = drive(t, m, filesChangedMsg{base: m.base, dirs: []string{""}})
	if strings.Contains(strings.Join(seen(m), "\n"), "│        2 │") {
		t.Error("чужой правки не видно")
	}
}

func TestSheetLinks(t *testing.T) {
	_, b := sheetModel(t, 100, 30)
	files := listFiles(b)
	if got := files.find("Траты.xlsx", "б.md"); got != "Траты.xlsx" {
		t.Errorf("ссылка ведёт в %q", got)
	}
	if slices.Contains(files.linking(), "Траты.xlsx") {
		t.Error("в листе ищут ссылки")
	}
	d := readGraph(b, files)().(graphDataMsg).data
	i := slices.Index(d.paths, "Траты.xlsx")
	if i < 0 || len(d.in[i]) != 1 || d.kinds[i] != kindSheet {
		t.Errorf("в графе: %d", i)
	}
}

func TestSheetMouse(t *testing.T) {
	m, b := sheetModel(t, 100, 30)
	m = tkeys(t, m, "'2 enter up up ctrl+a")
	l := m.layout()
	x := strings.Index(ansi.Strip(m.topLine(m.st, l)), "Sheet1")
	x = ansi.StringWidth(ansi.Strip(m.topLine(m.st, l))[:x]) + 1
	m = drive(t, m, tea.MouseClickMsg{X: x + 1, Y: 0, Button: tea.MouseLeft})
	m = drive(t, m, tea.MouseReleaseMsg{X: x + 1, Y: 0, Button: tea.MouseLeft})
	if _, cur, _ := m.shownSheet().Pages(); cur != 0 {
		t.Fatal("щелчок по имени страницы")
	}
	seps := m.shownSheet().Seps()
	cx, cy := l.editX+seps[1].X+3, 1+4+1 // B2
	m = drive(t, m, tea.MouseClickMsg{X: cx, Y: cy, Button: tea.MouseLeft})
	m = drive(t, m, tea.MouseReleaseMsg{X: cx, Y: cy, Button: tea.MouseLeft})
	m = tkeys(t, m, "'= up left enter")
	if got := sheetText(t, b, "Траты.xlsx"); got != "2\n\t=A1" {
		t.Errorf("%q", got)
	}
	m = drive(t, m, tea.MouseWheelMsg{X: cx, Y: cy, Button: tea.MouseWheelDown})
	if !strings.Contains(strings.Join(seen(m), "\n"), "   4 │") || strings.Contains(strings.Join(seen(m), "\n"), "│   1 │") {
		t.Error("колесо не листает")
	}
}

// Своя правка ещё не записана, а файл изменили: ни вкладка, ни окно не закрываются, пока
// не выбрано, чью оставить.
func TestSheetClash(t *testing.T) {
	m, b := sheetModel(t, 100, 30)
	m = tkeys(t, m, "'2 enter")
	put(t, b, "Траты.xlsx", string(sheet.Blank()))
	m = tkeys(t, m, "down '3 enter")
	if !strings.Contains(strings.Join(seen(m), "\n"), "changed on disk") {
		t.Fatal("вопроса нет")
	}
	for _, k := range []string{"ctrl+w", "ctrl+y", "ctrl+q"} {
		if _, cmd := m.key(keyed(k)); cmd != nil {
			if _, quit := cmd().(tea.QuitMsg); quit {
				t.Error("окно закрылось")
			}
		}
		if m = tkeys(t, m, k); m.sheet() == "" || !m.shownSheet().Clash() {
			t.Fatalf("%s: ушли без ответа", k)
		}
	}
	m = tkeys(t, m, "k")
	if got := sheetText(t, b, "Траты.xlsx"); got != "2\n3" {
		t.Errorf("%q", got)
	}
}

// Кадр не тяжелеет с шириной окна: цветовые коды в линиях рамки не множатся.
func TestSheetFrameSize(t *testing.T) {
	size := func(w int) int {
		m, _ := sheetModel(t, w, 40)
		return len(m.render())
	}
	if narrow, wide := size(120), size(200); wide > 3*narrow {
		t.Errorf("120 столбцов — %d байт, 200 — %d", narrow, wide)
	}
}
