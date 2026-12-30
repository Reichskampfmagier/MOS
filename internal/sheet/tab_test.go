package sheet

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"mos/internal/theme"
)

// Лист целиком: файл на диске, клавиши и мышь — на входе, экран и файл — на выходе.
type window struct {
	*testing.T
	tab   *Tab
	path  string
	clip  string
	write bool
}

func sheet(t *testing.T, data []byte) *window {
	t.Helper()
	w := &window{T: t, path: filepath.Join(t.TempDir(), "книга.xlsx"), write: true}
	if err := os.WriteFile(w.path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	w.tab = New(Env{
		Read:  func() ([]byte, error) { return os.ReadFile(w.path) },
		Write: func(b []byte) error { return os.WriteFile(w.path, b, 0o600) },
		Job:   func(fn func()) { fn() },
		Copy:  func(s string) tea.Cmd { w.clip = s; return nil },
		Paste: func() (string, error) { return w.clip, nil },
		Depth: func() int { return 100 },
	})
	w.tab.Resize(80, 16)
	w.run(w.tab.Load())
	return w
}

// run — выполнить команду и всё, что из неё вышло.
func (w *window) run(cmd tea.Cmd) {
	w.Helper()
	if cmd == nil {
		return
	}
	switch m := cmd().(type) {
	case nil:
	case tea.BatchMsg:
		for _, c := range m {
			w.run(c)
		}
	case Msg:
		w.run(m.Handle())
	default:
		w.Fatalf("лишнее сообщение %T", m)
	}
}

var codes = map[string]rune{"up": tea.KeyUp, "down": tea.KeyDown, "left": tea.KeyLeft, "right": tea.KeyRight, "enter": tea.KeyEnter, "esc": tea.KeyEscape,
	"tab": tea.KeyTab, "home": tea.KeyHome, "end": tea.KeyEnd, "backspace": tea.KeyBackspace, "delete": tea.KeyDelete, "pgdown": tea.KeyPgDown, "pgup": tea.KeyPgUp}

// keys — нажать подряд: «shift+down», а в кавычках «'текст» — набрать знаками.
func (w *window) keys(list ...string) *window {
	w.Helper()
	for _, s := range list {
		if text, ok := strings.CutPrefix(s, "'"); ok {
			for _, r := range text {
				w.press(tea.KeyPressMsg{Code: r, Text: string(r)})
			}
			continue
		}
		msg := tea.KeyPressMsg{}
		for {
			mod, rest, ok := strings.Cut(s, "+")
			if !ok {
				break
			}
			msg.Mod |= map[string]tea.KeyMod{"ctrl": tea.ModCtrl, "shift": tea.ModShift, "alt": tea.ModAlt}[mod]
			s = rest
		}
		if msg.Code = codes[s]; msg.Code == 0 {
			msg.Code = []rune(s)[0]
			if msg.Mod == 0 {
				msg.Text = s
			}
		}
		w.press(msg)
	}
	return w
}

func (w *window) press(msg tea.KeyPressMsg) {
	w.Helper()
	cmd, _ := w.tab.Key(msg, theme.Key(msg), w.write)
	w.run(cmd)
}

func (w *window) screen() []string {
	w.Helper()
	rows := w.tab.View(Look{St: theme.New(), Now: time.Now(), Focus: true})
	if len(rows) != w.tab.h {
		w.Fatalf("строк %d, нужно %d", len(rows), w.tab.h)
	}
	for i, r := range rows {
		if n := ansi.StringWidth(r); n != w.tab.w {
			w.Fatalf("строка %d: %d знаков, нужно %d: %q", i, n, w.tab.w, ansi.Strip(r))
		}
		rows[i] = strings.TrimRight(ansi.Strip(r), " ")
	}
	return rows
}

// top — строка над сеткой.
func (w *window) top(want string) *window {
	w.Helper()
	got := strings.Join(strings.Fields(strings.ReplaceAll(w.screen()[0], theme.GlyphCaret, "")), " ")
	if want = strings.Join(strings.Fields(strings.ReplaceAll(want, "×", theme.GlyphError)), " "); got != want {
		w.Errorf("над сеткой %q, нужно %q", got, want)
	}
	return w
}

// disk — что в файле: адрес, что там, адрес, что там…
func (w *window) disk(list ...string) *window {
	w.Helper()
	data, err := os.ReadFile(w.path)
	if err != nil {
		w.Fatal(err)
	}
	d := open(w.T, data)
	formulas(w.T, d, list...)
	return w
}

func TestTypeAndSave(t *testing.T) {
	t.Parallel()
	w := sheet(t, nil)
	w.keys("'12,5", "enter").top("A1  12.5").keys("down", "'7", "tab").top("B2").keys("'слово", "enter")
	w.keys("left", "down", "'=sum(a1:a2", "enter").top("A3  =SUM(A1:A2)").disk("A1", "12.5", "A2", "7", "B2", "слово", "A3", "=SUM(A1:A2)")
	rows := w.screen()
	if !strings.Contains(rows[4], "1 │     12.5 │") || !strings.Contains(rows[6], "3 │     19.5 │") {
		t.Errorf("сетка:\n%s", strings.Join(rows, "\n"))
	}
	w.keys("enter", "'9", "esc").top("A3  =SUM(A1:A2)")
	w.keys("delete").top("A3  =SUM(A1:A2)")
	w.keys("ctrl+z").disk("A3", "", "B2", "слово").keys("ctrl+shift+z").disk("A3", "=SUM(A1:A2)")
	w.write = false
	w.keys("up", "'5", "enter", "ctrl+x", "ctrl+z").top("A2  7").disk("A2", "7")
}

func TestErrorsInWords(t *testing.T) {
	t.Parallel()
	w := sheet(t, nil).keys("'=1/0", "enter").top("A1  =1/0  × division by zero")
	w.keys("down", "'=a2", "enter").top("A2  =A2  × refers to itself")
	w.keys("down", "'=1+", "enter").top("A3  =1+  × formula is not finished").keys("'2", "enter").top("A3  =1+2")
}

func TestWalk(t *testing.T) {
	t.Parallel()
	w := sheet(t, nil)
	w.keys("ctrl+right", "ctrl+down").top("F6").keys("shift+right", "shift+down").top("F6:G7").keys("ctrl+shift+left").top("B6:F7")
	w.keys("esc", "ctrl+left", "ctrl+left", "ctrl+up", "ctrl+up", "ctrl+up").top("A1").keys("right", "ctrl+down", "down").top("B7").keys("'1", "enter", "ctrl+home").top("A1").keys("ctrl+end").top("B7  1")
	w.keys("ctrl+home", "up").top("column A").keys("shift+right").top("column A:B").keys("down").top("B1")
	w.keys("left", "left").top("row 1").keys("ctrl+down").top("row 6").keys("right").top("A6")
	w.keys("ctrl+down", "ctrl+down", "ctrl+down").top("A21")
	if rows := w.screen(); !strings.Contains(rows[len(rows)-1], " 21 │") {
		t.Errorf("курсора не видно:\n%s", strings.Join(rows, "\n"))
	}
}

// Адрес выбирают стрелками и мышью, с Shift — диапазон; и с другой страницы.
func TestPickCell(t *testing.T) {
	t.Parallel()
	w := sheet(t, nil).keys("'1", "enter", "down", "'2", "enter", "down")
	w.keys("'=", "up", "'+", "up", "up", "enter").top("A3  =A2+A1")
	w.keys("right", "'=su", "enter", "left", "shift+up", "shift+up", "enter").top("B3  =SUM(A1:A3)")
	w.keys("up", "enter", "'=IF(", "left", "'>1,", "'\"да\"", "enter").top(`B2  =IF(A2>1,"да")`)
	w.keys("right", "'=")
	w.tab.Click(w.tab.gutter()+2, headLines, 0, true)
	w.top("C2  =A1").keys("'*2", "enter").top("C2  =A1*2")
	w.keys("up", "up", "up", "ctrl+a").top("A1").keys("'5", "enter", "ctrl+alt+up").top("C1")
	w.keys("'=", "ctrl+alt+down", "down", "up", "enter").top("C1  =Sheet2!A1").disk("C1", "=Sheet2!A1")
	if got := w.screen()[4]; !strings.Contains(got, " 5 │") {
		t.Errorf("значение с другой страницы: %q", got)
	}
}

func TestEditInTurn(t *testing.T) {
	t.Parallel()
	w := sheet(t, nil).keys("shift+down", "shift+right", "enter", "'1", "enter", "'2", "enter", "'3", "enter", "'4", "enter")
	w.disk("A1", "1", "A2", "2", "B1", "3", "B2", "4").top("B2  4")
}

// Не вместе с другими: «что скопировано последним» — одно на всю программу.
func TestCopyKeys(t *testing.T) {
	w := sheet(t, nil).keys("'2", "enter", "right", "'=A1*2", "enter", "ctrl+c", "down", "shift+down", "ctrl+v")
	w.disk("B2", "=A2*2", "B3", "=A3*2").keys("ctrl+home", "right", "ctrl+x").disk("B1", "")
	w.keys("ctrl+right", "ctrl+v").disk("G1", "=A1*2")
	w.clip = "а\t5%\nб\t6"
	w.keys("ctrl+home", "ctrl+down", "ctrl+v").disk("A6", "а", "B6", "5%", "B7", "6").top("A6:B7  а")
}

func TestHeads(t *testing.T) {
	t.Parallel()
	w := sheet(t, nil).keys("'1", "enter", "down", "'2", "enter", "down", "'=A2", "enter")
	w.keys("ctrl+home", "left", "ctrl+a").top("row 2").disk("A3", "2", "A4", "=A3")
	w.keys("x", "esc").top("row 2").disk("A3", "2")
	w.keys("x", "down").top("row 2").disk("A3", "2") // другая клавиша тоже снимает вопрос
	w.keys("x", "x").top("row 2 delete?").keys("enter").disk("A2", "2", "A3", "=A2").top("row 2")
	w.keys("shift+down", "x").top("row 2:3   delete 2?").keys("enter").disk("A1", "1", "A2", "", "A3", "").keys("ctrl+z").disk("A3", "=A2")
	w.keys("ctrl+home", "up", "ctrl+a").disk("A1", "1").top("column B").keys("left", "x", "enter").disk("A1", "")
}

func TestPageKeys(t *testing.T) {
	t.Parallel()
	w := sheet(t, nil).keys("'1", "enter", "up", "up", "ctrl+a", "ctrl+n")
	for range "Sheet2" {
		w.keys("backspace")
	}
	w.keys("'Итоги", "enter").top("A1")
	if names, cur, _ := w.tab.Pages(); !slices.Equal(names, []string{"Sheet1", "Итоги"}) || cur != 1 {
		t.Fatal(names, cur)
	}
	w.keys("'7", "enter").disk("Итоги!A1", "7", "A1", "1")
	w.keys("up", "up").top("Итоги").keys("x").top("Итоги  delete?").keys("enter")
	if names, _, _ := w.tab.Pages(); len(names) != 1 {
		t.Error(names)
	}
	w.keys("x").top("Sheet1  × the only page")
}

func TestFormatKeys(t *testing.T) {
	t.Parallel()
	w := sheet(t, nil).keys("'1234.5", "enter", "ctrl+b", "enter", "down", "down", "down", "enter") // type: money
	if got := w.screen()[4]; !strings.Contains(got, "€1,234.50") {                                  // столбец раздвинулся
		t.Errorf("деньги: %q", got)
	}
	w.keys("down", "down", "enter", "down", "enter", "down", "enter", "down", "enter", "esc") // $, bold on
	d := open(t, func() []byte { b, _ := os.ReadFile(w.path); return b }())
	if f := d.format(d.pages[0], Ref{1, 1}); f != (Format{Type: Money, Decimals: 2, Currency: "$", Bold: true}) {
		t.Errorf("%+v", f)
	}
	w.keys("ctrl+z", "ctrl+z", "ctrl+z").disk("A1", "1234.5")
	if f := w.tab.look(); f != (Format{}) {
		t.Errorf("отмена вида: %+v", f)
	}
}

// Файл изменила другая программа: без своих правок — видно сразу, с ними — вопрос.
func TestForeignChange(t *testing.T) {
	t.Parallel()
	w := sheet(t, nil).keys("'1", "enter")
	other := open(t, nil)
	fill(t, other, "A1", "чужое")
	data, _ := other.Bytes()
	theirs := func() {
		if err := os.WriteFile(w.path, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	theirs()
	w.run(w.tab.Check())
	w.top("A1  чужое")
	fill(t, other, "A1", "ещё")
	data, _ = other.Bytes()
	theirs()
	w.keys("down", "'моё", "enter")
	if !w.tab.Clash() {
		t.Fatal("чужая правка затёрта")
	}
	if now, _ := os.ReadFile(w.path); !bytes.Equal(now, data) {
		t.Fatal("файл записан до ответа")
	}
	w.keys("k").disk("A1", "чужое", "A2", "моё")
	theirs()
	w.keys("'5", "enter", "r").disk("A1", "ещё", "A2", "").top("A2")
}

func TestMouse(t *testing.T) {
	t.Parallel()
	w := sheet(t, nil).keys("'1", "enter")
	g := w.tab.gutter()
	w.run(w.tab.Click(g+13, headLines+2, 0, true))
	w.top("B3")
	w.tab.Drag(g+24, headLines+4)
	w.run(first(w.tab.Release()))
	w.top("B3:C5")
	w.run(w.tab.Click(g+2, 2, 0, true))
	w.top("column A")
	w.tab.Release()
	// Граница столбца A.
	w.run(w.tab.Click(g+10, 2, 0, true))
	w.tab.Drag(g+20, 2)
	w.run(first(w.tab.Release()))
	if got := w.tab.now().colWide(1); got != 20 {
		t.Errorf("ширина %d", got)
	}
	data, _ := os.ReadFile(w.path)
	if d := open(t, data); d.pages[0].colWide(1) != 20 {
		t.Error("ширина не в файле")
	}
	w.run(w.tab.Click(g+2, headLines, 0, true))
	w.run(w.tab.Click(g+2, headLines, 0, true))
	if !w.tab.Typing() {
		t.Error("двойной щелчок не правит")
	}
}

func first(c tea.Cmd, _ bool) tea.Cmd { return c }

// Любой файл и любой размер окна: строк и знаков — ровно сколько просили.
func TestSizes(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"Book1.xlsx", "MergeCell.xlsx", "SharedStrings.xlsx", "encryptAES.xlsx"} {
		w := sheet(t, excelFile(t, name))
		for _, s := range [][2]int{{20, 5}, {40, 8}, {80, 24}, {237, 60}, {9, 4}, {3, 2}} {
			w.tab.Resize(s[0], s[1])
			w.keys("ctrl+down", "right")
			w.screen()
			w.keys("ctrl+b")
			w.screen()
			w.keys("esc", "ctrl+home", "left", "ctrl+b") // и у строки целиком
			w.screen()
			w.keys("esc", "right", "'=s")
			w.screen()
			w.keys("esc")
		}
	}
}

// Esc снимает всё, вместе с ячейкой курсора; стрелка возвращает её.
func TestEscUnpicks(t *testing.T) {
	t.Parallel()
	w := sheet(t, nil).keys("'1", "enter", "down", "right", "shift+down", "shift+right", "esc").top("")
	w.keys("'5", "ctrl+x", "ctrl+b", "delete").top("").disk("A1", "1", "B2", "")
	w.tab.Paste("чужое")
	w.keys("down").top("C3").keys("down").top("C4")
	w.keys("up", "up", "up", "up", "esc").top("").keys("right").top("C1") // и столбец целиком
	w.keys("esc", "ctrl+z").top("A1").disk("A1", "")
	w.keys("esc")
	w.tab.Wheel(2, 200)
	w.keys("right").top("C201")
}

// Колесо не держится за данные и за курсор.
func TestWheelFar(t *testing.T) {
	t.Parallel()
	w := sheet(t, nil)
	for range 100 {
		w.tab.Wheel(0, 3)
		w.tab.Wheel(1, 0)
	}
	if s := strings.Join(w.screen(), "\n"); !strings.Contains(s, " 301 ") || !strings.Contains(s, " CW ") {
		t.Error(s)
	}
	w.top("A1")
	w.tab.Wheel(2*MaxCols, 2*MaxRows)
	w.screen()
	w.tab.Wheel(-2*MaxCols, -2*MaxRows)
	holds(t, "экран", w.screen()[4], "1 ")
}
