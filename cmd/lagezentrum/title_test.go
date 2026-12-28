package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// titled — заметка name с названием и фактами над текстом.
func titled(t *testing.T, name, text string, w, h int) *live {
	t.Helper()
	withTitle = true
	defer func() { withTitle = false }()
	lv := newLiveFile(t, name, text, w, h)
	lv.m.ed.lua(highlightLua, hlGroups(lv.m.st))
	return lv
}

// column — колонка текста на экране, без пустого справа.
func (lv *live) column() []string {
	l := lv.m.layout()
	var out []string
	for _, r := range lv.frameRows()[1 : l.h+1] {
		out = append(out, strings.TrimRight(ansi.Cut(r, l.textX, l.textX+l.textW), " "))
	}
	return out
}

func (lv *live) starts(what string, want ...string) {
	lv.t.Helper()
	if got := lv.column(); !slices.Equal(got[:len(want)], want) {
		lv.t.Fatalf("%s:\n%s\nнужно:\n%s", what, strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

const pike = "---\nсезон: окт – ноя\nпусто:\nвода: 4 – 12 °C\n---\n\n# Щука осенью\n\nпервый абзац\n\n## Где\n"

// Над текстом — имя файла, факты и свойства без пустых; самих свойств и заголовка,
// который повторяет имя, в тексте не видно. В read ↑ с первой строки никуда не ведёт,
// в write — открывает их, ↓ — прячет снова. Прокрутка и возврат к началу ничего не
// теряют.
func TestTitle(t *testing.T) {
	var b strings.Builder
	b.WriteString(pike)
	for i := range 60 {
		fmt.Fprintf(&b, "строка %d\n", i)
	}
	lv := titled(t, "Щука осенью.md", b.String(), 100, 22)
	lv.pump("текст", screenHas("первый"))
	lv.showProps("сезон", "вода", "пусто")
	lv.pump("слова", func(m model) bool { return m.factsOf("Щука осенью.md").words == 123 })
	lv.settle()
	line := strings.Repeat("─", lv.m.layout().textW)
	changed := "changed: –    words: 123    out: –    in: –"
	top := []string{"", "Щука осенью", "", spaces(lv.m.layout().textW-ansi.StringWidth(changed)) + changed, line, "сезон: окт – ноя    вода: 4 – 12 °C", line, "", "первый абзац", "", "Где"}
	lv.starts("открыли", top...)
	lv.press("up")
	lv.press("up")
	lv.settle()
	lv.starts("read: ↑", top...)
	if lv.m.pos[0] != 8 || lv.m.cursor() == nil || lv.m.cursor().Y != 8 {
		t.Fatalf("read: курсор %v", lv.m.pos)
	}

	// Колесо: каждый шаг сдвигает текст ровно, назад — то же самое.
	var seen [][]string
	l := lv.m.layout()
	for range 6 {
		lv.update(tea.MouseWheelMsg{X: l.textX + 1, Y: 5, Button: tea.MouseWheelDown})
		lv.settle()
		seen = append(seen, lv.column())
	}
	for i := len(seen) - 1; i > 0; i-- {
		if !slices.Equal(lv.column(), seen[i]) {
			t.Fatalf("колесо назад, шаг %d:\n%s", i, strings.Join(lv.column(), "\n"))
		}
		lv.update(tea.MouseWheelMsg{X: l.textX + 1, Y: 5, Button: tea.MouseWheelUp})
		lv.settle()
	}
	lv.update(tea.MouseWheelMsg{X: l.textX + 1, Y: 5, Button: tea.MouseWheelUp})
	lv.settle()
	lv.starts("колесо вернулось", top...)

	lv.press("ctrl+end")
	lv.pump("конец", func(m model) bool { return m.part == 100 && m.section == "Где" })
	lv.press("ctrl+home")
	lv.settle()
	lv.starts("ctrl+home", top...)
	if lv.m.part != 0 || lv.m.section != "" {
		t.Fatalf("в начале: %d %q", lv.m.part, lv.m.section)
	}

	lv.typ(ctrlI)
	lv.pump("write", func(m model) bool { return m.scr.mode == "insert" })
	lv.press("up")
	lv.pump("свойства открыты", screenHas("пусто:"))
	if c := lv.column(); !slices.Contains(c, "---") || !slices.Contains(c, "# Щука осенью") {
		t.Fatalf("открыто:\n%s", strings.Join(c, "\n"))
	}
	lv.press("down")
	lv.pump("спрятаны", func(m model) bool { return !screenHas("пусто:")(m) })
	lv.settle()
	lv.starts("write: ↓", top...)
	if data, _ := os.ReadFile(filepath.Join(lv.m.base, "Щука осенью.md")); string(data) != b.String() {
		t.Fatal("файл изменился")
	}
}

// Правка в начале текста не задевает спрятанное: Backspace в начале первой строки
// открывает его, а не приклеивает к нему текст.
func TestTitleBackspace(t *testing.T) {
	lv := titled(t, "Щука осенью.md", "---\nсезон: осень\n---\nабзац\n", 100, 22)
	lv.pump("текст", screenHas("абзац"))
	lv.typ(ctrlI)
	lv.pump("write", func(m model) bool { return m.scr.mode == "insert" })
	lv.typ(txt("я ")...)
	lv.press("ctrl+home")
	lv.typ(tea.KeyPressMsg{Code: tea.KeyBackspace})
	lv.settle()
	got := lv.luaResult("return table.concat(vim.api.nvim_buf_get_lines(0, 0, -1, true), '|')")
	if got != "---|сезон: осень|---|я абзац" {
		t.Fatalf("стало %q", got)
	}
}

// Свойства, которые не разобрать, и файл из одних свойств видны текстом; пустой файл
// — с названием; имя, перенесённое на две строки, занимает две.
func TestTitleOdd(t *testing.T) {
	lv := titled(t, "а.md", "---\nпросто строка\n---\nабзац\n", 100, 22)
	lv.pump("с ошибкой — текстом", screenHas("просто строка"))
	lv.settle()
	if c := lv.column(); c[1] != "а" || !slices.Contains(c, "---") {
		t.Fatalf("с ошибкой:\n%s", strings.Join(c, "\n"))
	}
	for name, text := range map[string]string{"б.md": "---\nx: 1\n---\n", "в.md": "", "г.md": "# г\n"} {
		os.WriteFile(filepath.Join(lv.m.base, name), []byte(text), 0o600)
		lv.m = lv.m.openFile(name)
		lv.pump(name, func(m model) bool { return m.file == name })
		lv.settle()
		if c := lv.column(); c[1] != tabName(name) || lv.m.cursor() == nil {
			t.Fatalf("%s:\n%s", name, strings.Join(c, "\n"))
		}
		if first, _, _ := strings.Cut(text, "\n"); text != "" && !slices.Contains(lv.column(), strings.TrimPrefix(first, "# ")) {
			t.Fatalf("%s: файла не видно:\n%s", name, strings.Join(lv.column(), "\n"))
		}
	}
	long := strings.TrimSpace(strings.Repeat("очень длинное имя ", 6))
	os.WriteFile(filepath.Join(lv.m.base, long+".md"), []byte("текст\n"), 0o600)
	lv.m = lv.m.openFile(long + ".md")
	lv.pump("длинное", screenHas("текст"))
	lv.settle()
	if c := lv.column(); c[1]+" "+c[2] != long {
		t.Fatalf("длинное имя:\n%s", strings.Join(c, "\n"))
	}
}

// Название журнала — над первым блоком, время — у первой строки его текста; настроек
// журнала среди свойств нет.
func TestTitleBericht(t *testing.T) {
	lv := titled(t, "день.brht", "---\ntime: date time\nместо: дом\n---\n###### 2026-12-26 10:42\nпервое\n###### 2026-12-26 11:00\nвторое\n", 130, 24)
	lv.pump("текст", screenHas("второе"))
	lv.showProps("место", "time")
	c := lv.column()
	if c[1] != "день" || !strings.HasPrefix(c[5], "место: дом") || strings.Contains(strings.Join(c, "\n"), "date time") || c[8] != "первое" {
		t.Fatalf("журнал:\n%s", strings.Join(c, "\n"))
	}
	rows := lv.frameRows()
	if !strings.Contains(rows[9], "10:42") || strings.Contains(strings.Join(rows[:9], "\n"), "10:42") {
		t.Fatalf("время не у первой строки:\n%s", strings.Join(rows, "\n"))
	}
	if lv.m.cursor() == nil || lv.m.cursor().Y != 9 {
		t.Fatalf("курсор: %+v", lv.m.cursor())
	}
}

// Двойная вкладка — у каждой половины своё название; файл переименовали — новое.
func TestTitleSplit(t *testing.T) {
	withTitle = true
	defer func() { withTitle = false }()
	lv := newSplit(t, 150, 22)
	lv.m.ed.lua(highlightLua, hlGroups(lv.m.st))
	os.WriteFile(filepath.Join(lv.m.base, "б.md"), []byte("---\nx: 1\n---\nдва\n"), 0o600)
	lv.pick("б.md", ctrlEnter)
	lv.pump("рядом", func(m model) bool { return m.split && screenHas("два")(m) && screenHas("первая")(m) })
	lv.settle()
	if r := lv.frameRows()[2]; !strings.Contains(r, " n ") || !strings.Contains(r, " б ") {
		t.Fatalf("названия:\n%s", strings.Join(lv.frameRows(), "\n"))
	}
	if strings.Contains(strings.Join(lv.frameRows(), "\n"), "---") {
		t.Fatalf("свойства видны:\n%s", strings.Join(lv.frameRows(), "\n"))
	}
}

func TestFactTime(t *testing.T) {
	now := time.Date(2026, 12, 26, 0, 30, 0, 0, time.Local)
	for want, at := range map[string]time.Time{
		"today 00:10":     now.Add(-20 * time.Minute),
		"yesterday 23:50": now.Add(-40 * time.Minute),
		"24-12 23:50":     now.Add(-24*time.Hour - 40*time.Minute),
		"31-12-2025":      time.Date(2025, 12, 31, 5, 0, 0, 0, time.Local),
	} {
		if got := factTime(at, now); got != want {
			t.Errorf("%s, нужно %s", got, want)
		}
	}
}

// Факты и свойства в любой ширине не шире колонки; тесно — первыми уходят последние.
func TestFactsNarrow(t *testing.T) {
	m := framed(120, "а.md")
	f := m.factsOf("Папка/Очень длинная папка/а.md")
	f.words, f.links = 139, &noteWeb{}
	list := []fact{{"сезон", "окт – ноя"}, {"вода", "4 – 12 °C"}, {"глубина", "3 – 6 м"}, {"приманка", "14 – 20 см"}}
	last := 0
	for w := 10; w < 120; w++ {
		s := ansi.Strip(m.factLine(m.st, "Папка/Очень длинная папка/а.md", w))
		if n := ansi.StringWidth(s); n > w {
			t.Fatalf("%d: %q", w, s)
		}
		if n := strings.Count(s, "words") + strings.Count(s, "out"); n < last {
			t.Fatalf("%d: шире, а фактов меньше: %q", w, s)
		} else {
			last = n
		}
		rows := propBlock(m.st, list, w)
		for _, r := range rows {
			if ansi.StringWidth(r) > w {
				t.Fatalf("%d: %q", w, ansi.Strip(r))
			}
		}
		if all := ansi.Strip(strings.Join(rows, " ")); w > 24 && (!strings.HasPrefix(all, "сезон окт – ноя") || !strings.Contains(all, "глубина 3 – 6 м")) {
			t.Fatalf("%d: %q", w, all)
		}
	}
	list[1].value += ", потом куда холоднее"
	if s := ansi.Strip(propBlock(m.st, list[1:], 82)[0]); !strings.HasSuffix(s, "14 – 20 см") || ansi.StringWidth(s) != 82 {
		t.Fatalf("не до края: %q", s)
	}
}

// Связи заметки: на сколько файлов ссылается она и сколько заметок — на неё; ссылка на
// себя и в никуда не считается, повторная — тоже.
func TestReadWeb(t *testing.T) {
	base := t.TempDir()
	for p, text := range map[string]string{
		"Щука.md": "---\nx: 1\n---\n[[Вода]] и [[вода|ещё раз]], [[нет такой]], [[Щука]]\n\n## Где стоит?\n### ГДЕ СТОИТ\n",
		"Вода.md": "---\ny: 2\n---\n# Вода\n\n- [ ] **Малёк** уходит [[Дно|на дно]]\n",
		"План.md": "[[щука|Щука]]\n",
		"Дно.md":  "Про [[Щука#Где стоит|щуку]] и ==паузы==.\n\nИ снова [[Щука#где стоит]], [[Щука]].\n[[Щука#чего нет]]\n",
	} {
		os.WriteFile(filepath.Join(base, p), []byte(text), 0o600)
	}
	noteLinks.reset(base)
	m := framed(120, "Щука.md")
	m.open, m.base, m.files = true, base, listFiles(base)
	mm, _ := m.Update(m.readWeb("Щука.md")())
	web := mm.(model).factsOf("Щука.md").links
	if web.out != 1 || web.in != 2 {
		t.Errorf("отсюда %d, сюда %d", web.out, web.in)
	}
	if web.changed.IsZero() {
		t.Error("нет времени")
	}
}
