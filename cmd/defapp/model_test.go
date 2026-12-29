package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"mos/internal/theme"
)

func press(m model, keys ...tea.KeyPressMsg) model {
	for _, k := range keys {
		mm, _ := m.Update(k)
		m = mm.(model)
	}
	return m
}

func text(s string) []tea.KeyPressMsg {
	var out []tea.KeyPressMsg
	for _, r := range s {
		out = append(out, tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	return out
}

func key(r rune, s string) tea.KeyPressMsg { return tea.KeyPressMsg{Code: r, Text: s} }
func enterMsg() tea.KeyPressMsg            { return tea.KeyPressMsg{Code: tea.KeyEnter} }
func escMsg() tea.KeyPressMsg              { return tea.KeyPressMsg{Code: tea.KeyEscape} }
func backspaceMsg() tea.KeyPressMsg        { return tea.KeyPressMsg{Code: tea.KeyBackspace} }

// Модель с двумя связями (html, txt), тремя приложениями и таблицей
// типов, где есть только они.
func testModel(t *testing.T) model {
	t.Helper()
	dir := t.TempDir()
	writeTestFile(t, tables(t, dir), "80:text/html:*.html\n50:text/plain:*.txt\n")
	store := testStore(t)
	for _, e := range []mimeEntry{{"text/plain", "nano.desktop"}, {"text/html", "firefox.desktop"}} {
		if err := store.set([]string{e.key}, e.value); err != nil {
			t.Fatal(err)
		}
	}
	store.names = map[string]string{"firefox.desktop": "Firefox", "nano.desktop": "nano", "imv.desktop": "imv"}
	m := newModel(store, load(t, store), loadMimeMap([]string{dir}, ""), appList{
		apps: []appInfo{
			{ID: "firefox.desktop", Name: "Firefox"},
			{ID: "imv.desktop", Name: "imv"},
			{ID: "nano.desktop", Name: "nano"},
		},
		names: store.names,
	})
	m.width, m.height = 80, 24
	return m
}

// reread — модель заново читает файлы, как при новом запуске.
func reread(t *testing.T, m model) model {
	t.Helper()
	m.list = load(t, m.store)
	m.rebuildRows("")
	return m
}

func fileOf(t *testing.T, m model) string {
	t.Helper()
	data, err := os.ReadFile(m.store.path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// Список отсортирован по типу; выбор — на первой строке.
func TestRowsSorted(t *testing.T) {
	m := testModel(t)
	if len(m.rows) != 2 || m.rows[0].typ != "html" || m.rows[1].typ != "txt" || m.cursor != 0 {
		t.Fatalf("rows: %+v cursor %d", m.rows, m.cursor)
	}
}

// Enter открывает список приложений для выбранного типа.
func TestEnterOpensPick(t *testing.T) {
	m := testModel(t)
	mm, _ := m.Update(enterMsg())
	m2 := mm.(model)
	if m2.view != viewPick || strings.Join(m2.pickKeys, " ") != "text/html" {
		t.Fatalf("view %d pickKeys %q", m2.view, m2.pickKeys)
	}
}

// Буквы сужают список; Enter подвязывает приложение и пишет файл.
func TestPickFiltersAndBinds(t *testing.T) {
	m := testModel(t)
	m = press(m, enterMsg())
	m = press(m, text("imv")...)
	if len(m.found) != 1 || m.apps[m.found[0]].ID != "imv.desktop" {
		t.Fatalf("found: %v", m.found)
	}
	m = press(m, enterMsg())
	if m.view != viewList || len(m.list) != 2 {
		t.Fatalf("view %d entries %v", m.view, m.list)
	}
	if m.rows[0].key != "text/html" || m.rows[0].name != "imv" || m.cursor != 0 {
		t.Fatalf("rows: %+v cursor %d", m.rows, m.cursor)
	}
	if !strings.Contains(fileOf(t, m), "text/html=imv.desktop;firefox.desktop;\n") {
		t.Fatalf("file:\n%s", fileOf(t, m))
	}
}

// Esc в выборе — назад, ничего не записано.
func TestPickEsc(t *testing.T) {
	m := testModel(t)
	m = press(m, enterMsg())
	m = press(m, text("fi")...)
	m = press(m, escMsg())
	if m.view != viewList || len(m.list) != 2 {
		t.Fatalf("view %d entries %d", m.view, len(m.list))
	}
}

// a — поле типа; введённое превращается в ключ связи (расширение → MIME).
func TestAddFlow(t *testing.T) {
	m := testModel(t)
	m = press(m, key('a', "a"))
	if m.view != viewAdd {
		t.Fatalf("view %d", m.view)
	}
	m = press(m, text("txt")...)
	if string(m.field) != "txt" {
		t.Fatalf("field %q", string(m.field))
	}
	m = press(m, enterMsg())
	if m.view != viewPick || strings.Join(m.pickKeys, " ") != "text/plain" {
		t.Fatalf("view %d pickKeys %q", m.view, m.pickKeys)
	}
	if len(m.found) != 3 || m.sel != 0 {
		t.Fatalf("found %v sel %d", m.found, m.sel)
	}
	m = press(m, enterMsg()) // Firefox — первое в списке
	if m.view != viewList || len(m.rows) != 2 {
		t.Fatalf("view %d rows %+v", m.view, m.rows)
	}
	// выбор — на изменённой строке; существующая связь заменена
	if m.rows[m.cursor].key != "text/plain" || m.rows[m.cursor].name != "Firefox" {
		t.Fatalf("rows: %+v cursor %d", m.rows, m.cursor)
	}
	if !strings.Contains(fileOf(t, m), "text/plain=firefox.desktop;nano.desktop;") {
		t.Fatalf("file:\n%s", fileOf(t, m))
	}
}

// Неизвестный тип не сохраняется: поле остаётся, рядом — почему.
func TestAddUnknown(t *testing.T) {
	m := testModel(t)
	before := fileOf(t, m)
	m = press(m, key('a', "a"))
	m = press(m, text("mkvv")...)
	m = press(m, enterMsg())
	if m.view != viewAdd || string(m.field) != "mkvv" || !strings.Contains(ansi.Strip(m.View().Content), "unknown type") {
		t.Fatalf("view %d field %q:\n%s", m.view, string(m.field), ansi.Strip(m.View().Content))
	}
	if fileOf(t, m) != before {
		t.Error("the file must not change")
	}
}

// «browser» — ссылки и страницы сразу.
func TestAddBrowser(t *testing.T) {
	m := testModel(t)
	m = press(m, key('a', "a"))
	m = press(m, text("browser")...)
	m = press(m, enterMsg())
	if v := ansi.Strip(m.View().Content); !strings.Contains(v, "browser: ") {
		t.Errorf("view:\n%s", v)
	}
	m = press(m, enterMsg())
	for _, want := range []string{"x-scheme-handler/http=firefox.desktop\n", "x-scheme-handler/https=firefox.desktop\n", "text/html=firefox.desktop\n"} {
		if !strings.Contains(fileOf(t, m), want) {
			t.Errorf("no %q in\n%s", want, fileOf(t, m))
		}
	}
	if len(m.rows) != 4 || m.rows[m.cursor].key != "x-scheme-handler/http" {
		t.Errorf("rows %+v cursor %d", m.rows, m.cursor)
	}
}

// F — изменить, как Enter; на русской раскладке — тоже.
func TestChangeKey(t *testing.T) {
	for _, k := range []tea.KeyPressMsg{key('f', "f"), key('а', "а")} {
		if m := press(testModel(t), k); m.view != viewPick {
			t.Errorf("%q: view %d", k.Text, m.view)
		}
	}
}

// Приложения, которые называют тип своим, — сверху списка.
func TestPickMatchingFirst(t *testing.T) {
	m := testModel(t)
	m.apps[2].mimes = []string{"text/plain"}
	m = press(m, key('f', "f"))
	if m.apps[m.found[0]].Name != "nano" || m.apps[m.found[1]].Name != "Firefox" {
		t.Errorf("order %v", m.found)
	}
}

// Пока окно открыто, файл поменяли другие: их связи не теряются.
func TestOthersChangesStay(t *testing.T) {
	m := testModel(t)
	if err := m.store.set([]string{"x-scheme-handler/http"}, "firefox.desktop"); err != nil {
		t.Fatal(err)
	}
	m = press(m, key('x', "x"), enterMsg()) // удалить html
	if f := fileOf(t, m); !strings.Contains(f, "x-scheme-handler/http=firefox.desktop") || strings.Contains(f, "text/html") {
		t.Errorf("file:\n%s", f)
	}
	if len(m.rows) != 2 {
		t.Errorf("the new association must be visible: %+v", m.rows)
	}
}

// Не записалось — ошибка на экране, связи — как в файле.
func TestSaveError(t *testing.T) {
	m := testModel(t)
	os.Remove(m.store.path)
	if err := os.Mkdir(m.store.path, 0o755); err != nil {
		t.Fatal(err)
	}
	m = press(m, key('x', "x"), enterMsg())
	if !m.statusErr || len(m.rows) != 2 {
		t.Errorf("status %q rows %d", m.status, len(m.rows))
	}
}

// Файл рабочей среды главнее своего: видно, чья связь, и из defapp её не
// сменить. Связь системы сменить можно, удалить — нет.
func TestOtherFiles(t *testing.T) {
	m := testModel(t)
	writeTestFile(t, m.store.files[0], "[Default Applications]\ntext/html=imv.desktop\n")
	os.MkdirAll(filepath.Dir(m.store.files[2]), 0o755)
	writeTestFile(t, m.store.files[2], "[Default Applications]\nx-scheme-handler/mailto=nano.desktop\n")
	m = reread(t, m)
	v := ansi.Strip(m.View().Content)
	for _, want := range []string{"— imv · ~/config/sway-mimeapps.list", "— nano · ~/sys/mimeapps.list"} {
		if !strings.Contains(v, want) {
			t.Errorf("no %q in\n%s", want, v)
		}
	}
	for _, k := range []rune{'f', 'x'} {
		if got := press(m, key(k, string(k))); got.view != viewList || got.ask || !strings.Contains(got.status, "sway-mimeapps.list") {
			t.Errorf("%c on a locked row: view %d ask %v status %q", k, got.view, got.ask, got.status)
		}
	}
	m = press(m, tea.KeyPressMsg{Code: tea.KeyDown}, tea.KeyPressMsg{Code: tea.KeyDown})
	if got := press(m, key('x', "x")); got.ask {
		t.Error("a system association cannot be deleted")
	}
	m = press(m, key('f', "f"), enterMsg())
	if r, _ := m.selected(); !r.own || r.name != "Firefox" {
		t.Errorf("changed: %+v", r)
	}
}

// Действует первое приложение, которое есть в системе. Ключ, который ничего
// не делает, так и подписан.
func TestRowNotes(t *testing.T) {
	m := testModel(t)
	writeTestFile(t, m.store.path, "[Default Applications]\ntext/html=gone.desktop;imv.desktop\nhttp=firefox.desktop\n")
	v := ansi.Strip(reread(t, m).View().Content)
	if !strings.Contains(v, "html — imv") || !strings.Contains(v, "http — Firefox · unknown type") {
		t.Errorf("view:\n%s", v)
	}
}

// Длинный список: выбранная строка и вопрос видны, кадр не выше терминала.
func TestLongList(t *testing.T) {
	m := testModel(t)
	text := "[Default Applications]\n"
	for i := range 40 {
		text += fmt.Sprintf("a/t%02d=nano.desktop\n", i)
	}
	writeTestFile(t, m.store.path, text)
	m = reread(t, m)
	for _, h := range []int{24, 5} {
		mm, _ := m.Update(tea.WindowSizeMsg{Width: 40, Height: h})
		m = mm.(model)
		m.cursor = 0
		for i := range 40 {
			frame := press(m, key('x', "x")).View().Content
			v := ansi.Strip(frame)
			if !strings.Contains(v, "delete?") {
				t.Fatalf("height %d row %d: no question on screen:\n%s", h, i, v)
			}
			if !strings.Contains(v, fmt.Sprintf(theme.GlyphCursor+" a/t%02d", i)) {
				t.Fatalf("height %d: row %d is not selected on screen:\n%s", h, i, v)
			}
			if n := theme.FrameLines(frame); n > h {
				t.Fatalf("height %d: frame of %d lines", h, n)
			}
			m = press(m, tea.KeyPressMsg{Code: tea.KeyDown})
		}
	}
	if m = press(m, key('f', "f")); theme.FrameLines(m.View().Content) > 5 {
		t.Error("pick frame is higher than the terminal")
	}
}

// Вставка — в поле и в фильтр.
func TestPaste(t *testing.T) {
	paste := func(m model, s string) model {
		mm, _ := m.Update(tea.PasteMsg{Content: s})
		return mm.(model)
	}
	m := paste(press(testModel(t), key('a', "a")), "text/plain\n")
	if string(m.field) != "text/plain" {
		t.Errorf("field %q", string(m.field))
	}
	if m = paste(m, strings.Repeat("x", QueryLimit)); string(m.field) != "text/plain" || !m.statusErr {
		t.Errorf("too long: %q %q", string(m.field), m.status)
	}
	if m = paste(press(testModel(t), key('f', "f")), "imv"); len(m.found) != 1 {
		t.Errorf("filter: %v", m.found)
	}
}

// Чужие имена и ключи не ломают кадр.
func TestSafeText(t *testing.T) {
	m := testModel(t)
	m.names["nano.desktop"] = "na\nno\u202e"
	m.rebuildRows("")
	if v := ansi.Strip(m.View().Content); !strings.Contains(v, "txt  — na?no?") {
		t.Errorf("view:\n%s", v)
	}
}

// Пустое поле и Esc — отмена добавления.
func TestAddCancel(t *testing.T) {
	m := testModel(t)
	m = press(m, key('a', "a"), enterMsg())
	if m.view != viewList {
		t.Fatalf("enter on empty field: view %d", m.view)
	}
	m = press(m, key('a', "a"))
	m = press(m, text("md")...)
	m = press(m, escMsg())
	if m.view != viewList || len(m.list) != 2 {
		t.Fatalf("esc: view %d entries %d", m.view, len(m.list))
	}
}

// x — вопрос; Enter подтверждает; повторное нажатие не действует;
// Esc и любая другая клавиша — отмена.
func TestDeleteFlow(t *testing.T) {
	m := testModel(t)
	m = press(m, key('x', "x"))
	if !m.ask {
		t.Fatal("no question")
	}
	m = press(m, key('x', "x")) // двойное нажатие не выполняет действие
	if !m.ask || len(m.list) != 2 {
		t.Fatalf("double x: ask %v entries %d", m.ask, len(m.list))
	}
	m = press(m, escMsg())
	if m.ask || len(m.list) != 2 {
		t.Fatal("esc must cancel the question")
	}
	m = press(m, key('x', "x"), key('a', "a")) // другая клавиша: снимает вопрос и делает своё
	if m.ask || m.view != viewAdd {
		t.Fatalf("key: ask %v view %d", m.ask, m.view)
	}
	m = press(m, escMsg()) // обратно к списку
	m = press(m, key('x', "x"), enterMsg())
	if len(m.list) != 1 || m.list[0].key != "text/plain" {
		t.Fatalf("entries: %v", m.list)
	}
	if strings.Contains(fileOf(t, m), "text/html") {
		t.Fatalf("file:\n%s", fileOf(t, m))
	}
	if len(m.rows) != 1 || m.cursor != 0 {
		t.Fatalf("rows %d cursor %d", len(m.rows), m.cursor)
	}
}

// q, Esc и Backspace вне поля выходят.
func TestQuit(t *testing.T) {
	m := testModel(t)
	mm, cmd := m.Update(key('q', "q"))
	if !mm.(model).quit || cmd == nil {
		t.Fatal("q must quit")
	}
	m = testModel(t)
	mm, _ = m.Update(escMsg())
	if !mm.(model).quit {
		t.Fatal("esc must quit")
	}
	m = testModel(t)
	mm, _ = m.Update(backspaceMsg())
	if !mm.(model).quit {
		t.Fatal("backspace outside a field — same as esc")
	}
}

// Чип вопроса виден у выбранной строки.
func TestDeleteChip(t *testing.T) {
	m := testModel(t)
	m = press(m, key('x', "x"))
	v := ansi.Strip(m.View().Content)
	if !strings.Contains(v, "delete?") {
		t.Fatalf("view:\n%s", v)
	}
	if !strings.Contains(v, "html — Firefox") {
		t.Fatalf("view:\n%s", v)
	}
}

// Вид выбора: подпись типа, поле, список, подсказки.
func TestPickView(t *testing.T) {
	m := testModel(t)
	m = press(m, enterMsg())
	v := ansi.Strip(m.View().Content)
	for _, want := range []string{"html: ", "Firefox", "enter choose"} {
		if !strings.Contains(v, want) {
			t.Errorf("view lost %q:\n%s", want, v)
		}
	}
}

// Каретка — на месте следующего знака: после введённого текста; поле
// пусто — перед приглашением.
func TestFieldCaret(t *testing.T) {
	m := testModel(t)
	m = press(m, key('a', "a"))
	m = press(m, text("txt")...)
	v := ansi.Strip(m.View().Content)
	if !strings.Contains(v, "type: txt"+theme.GlyphCaret) {
		t.Fatalf("каретка должна идти после текста:\n%s", v)
	}
	m = press(m, backspaceMsg(), backspaceMsg(), backspaceMsg())
	v = ansi.Strip(m.View().Content)
	if !strings.Contains(v, "type: "+theme.GlyphCaret) {
		t.Fatalf("пустое поле — каретка после подписи:\n%s", v)
	}
	m = press(m, escMsg())
	m = press(m, enterMsg()) // выбор для html
	v = ansi.Strip(m.View().Content)
	if !strings.Contains(v, "html: "+theme.GlyphCaret+"filter") {
		t.Fatalf("каретка должна стоять перед приглашением:\n%s", v)
	}
}

// Фон выбранной строки — до одного и того же края, какой бы короткой она ни
// была, но не до края широкого терминала.
func TestHighlightWidth(t *testing.T) {
	m := testModel(t)
	m.width = 200
	check := func(md model, where string) {
		t.Helper()
		for _, ln := range strings.Split(ansi.Strip(md.View().Content), "\n") {
			if strings.HasPrefix(ln, theme.GlyphCursor) && ansi.StringWidth(ln) != theme.RowW {
				t.Errorf("%s, %d: %q", where, ansi.StringWidth(ln), ln)
			}
		}
	}
	check(m, "list")
	check(press(m, enterMsg()), "pick")
}

// Приложения нет в списках — вместо имени показываем id.
func TestUnknownAppName(t *testing.T) {
	m := testModel(t)
	if err := m.store.set([]string{"application/pdf"}, "unknown.desktop"); err != nil {
		t.Fatal(err)
	}
	m = reread(t, m)
	if len(m.rows) != 3 || m.rows[0].key != "application/pdf" {
		t.Fatalf("rows: %+v", m.rows)
	}
	v := ansi.Strip(m.View().Content)
	if !strings.Contains(v, "application/pdf — unknown.desktop") {
		t.Fatalf("view:\n%s", v)
	}
}
