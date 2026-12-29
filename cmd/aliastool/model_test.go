package main

import (
	"fmt"
	"os"
	"os/exec"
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

// Модель с тремя алиасами в файле.
func testModel(t *testing.T) model {
	t.Helper()
	path := filepath.Join(t.TempDir(), ".bashrc")
	writeTestFile(t, path, "alias Zebra='z'\nalias apple='a'\nalias mango='m'\n")
	s, err := loadStore(path)
	if err != nil {
		t.Fatal(err)
	}
	m := newModel(s)
	m.width, m.height = 80, 24
	return m
}

// Список отсортирован по имени без учёта регистра; выбор — на первой строке.
func TestRowsSorted(t *testing.T) {
	m := testModel(t)
	if len(m.rows) != 3 || m.rows[0].name != "apple" || m.rows[1].name != "mango" || m.rows[2].name != "Zebra" || m.cursor != 0 {
		t.Fatalf("rows: %+v cursor %d", m.rows, m.cursor)
	}
}

// a → поле имени → Enter → поле команды → Enter: файл записан,
// выбор — на новой строке, статус «saved · restart shell».
func TestAddFlow(t *testing.T) {
	m := testModel(t)
	m = press(m, key('a', "a"))
	if m.view != viewAddName {
		t.Fatalf("view %d", m.view)
	}
	m = press(m, text("qwen4")...)
	if string(m.field) != "qwen4" {
		t.Fatalf("field %q", string(m.field))
	}
	m = press(m, enterMsg())
	if m.view != viewAddCmd {
		t.Fatalf("view %d", m.view)
	}
	if len(m.field) != 0 {
		t.Fatalf("поле команды должно быть пустым: %q", string(m.field))
	}
	m = press(m, text("echo hi")...)
	m = press(m, enterMsg())
	if m.view != viewList || len(m.rows) != 4 {
		t.Fatalf("view %d rows %+v", m.view, m.rows)
	}
	if m.rows[m.cursor].name != "qwen4" {
		t.Fatalf("выбор не на новой строке: %+v cursor %d", m.rows, m.cursor)
	}
	if !strings.Contains(fileOf(t, m.store.path), "alias qwen4='echo hi'") {
		t.Fatalf("file:\n%s", fileOf(t, m.store.path))
	}
	if m.status != "saved · restart shell" {
		t.Fatalf("status %q", m.status)
	}
}

// Пустое или неверное имя: статус «bad name», из поля не выходим.
func TestAddBadName(t *testing.T) {
	m := testModel(t)
	m = press(m, key('a', "a"))
	m = press(m, text("foo-bar")...)
	m = press(m, enterMsg())
	if m.view != viewAddName || m.status != "bad name" {
		t.Fatalf("view %d status %q", m.view, m.status)
	}
	m = press(m, enterMsg()) // пустое поле — тоже «bad name»
	if m.view != viewAddName || m.status != "bad name" {
		t.Fatalf("view %d status %q", m.view, m.status)
	}
}

// Существующее имя: статус «exists», из поля не выходим.
func TestAddDuplicateName(t *testing.T) {
	m := testModel(t)
	m = press(m, key('a', "a"))
	m = press(m, text("apple")...)
	m = press(m, enterMsg())
	if m.view != viewAddName || m.status != "exists" {
		t.Fatalf("view %d status %q", m.view, m.status)
	}
}

// Пустая команда: статус «empty command», из поля не выходим.
func TestAddEmptyCommand(t *testing.T) {
	m := testModel(t)
	m = press(m, key('a', "a"))
	m = press(m, text("newalias")...)
	m = press(m, enterMsg())
	if m.view != viewAddCmd {
		t.Fatalf("view %d", m.view)
	}
	m = press(m, enterMsg())
	if m.view != viewAddCmd || m.status != "empty command" {
		t.Fatalf("view %d status %q", m.view, m.status)
	}
}

// f на строке: поле предзаполнено текущим значением; Enter пишет файл.
// Enter в списке — то же действие.
func TestEditFlow(t *testing.T) {
	m := testModel(t)
	m = press(m, key('f', "f"))
	if m.view != viewEditCmd {
		t.Fatalf("view %d", m.view)
	}
	if string(m.field) != "a" {
		t.Fatalf("поле должно быть предзаполнено: %q", string(m.field))
	}
	m = press(m, text("2")...)
	m = press(m, enterMsg())
	if m.view != viewList {
		t.Fatalf("view %d", m.view)
	}
	if !strings.Contains(fileOf(t, m.store.path), "alias apple='a2'") {
		t.Fatalf("file:\n%s", fileOf(t, m.store.path))
	}
	m = press(m, enterMsg()) // Enter в списке — правка той же строки
	if m.view != viewEditCmd || string(m.field) != "a2" {
		t.Fatalf("view %d field %q", m.view, string(m.field))
	}
	m = press(m, escMsg())
	if m.view != viewList {
		t.Fatalf("view %d", m.view)
	}
}

// x — вопрос; Enter подтверждает; двойное нажатие не действует;
// Esc и любая другая клавиша — отмена.
func TestDeleteFlow(t *testing.T) {
	m := testModel(t)
	m = press(m, key('x', "x"))
	if !m.ask {
		t.Fatal("no question")
	}
	m = press(m, key('x', "x")) // двойное нажатие не выполняет действие
	if !m.ask || len(m.rows) != 3 {
		t.Fatalf("double x: ask %v rows %d", m.ask, len(m.rows))
	}
	m = press(m, escMsg())
	if m.ask || len(m.rows) != 3 {
		t.Fatal("esc must cancel the question")
	}
	m = press(m, key('x', "x"), key('a', "a")) // другая клавиша: снимает вопрос и делает своё
	if m.ask || m.view != viewAddName {
		t.Fatalf("key: ask %v view %d", m.ask, m.view)
	}
	m = press(m, escMsg()) // обратно к списку
	m = press(m, key('x', "x"), enterMsg())
	if len(m.rows) != 2 || m.rows[0].name != "mango" {
		t.Fatalf("rows: %+v", m.rows)
	}
	if strings.Contains(fileOf(t, m.store.path), "apple") {
		t.Fatalf("file:\n%s", fileOf(t, m.store.path))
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
	if !strings.Contains(v, "apple — a") {
		t.Fatalf("view:\n%s", v)
	}
}

// Каретка — на месте следующего знака: после введённого текста; поле
// пусто — после подписи.
func TestFieldCaret(t *testing.T) {
	m := testModel(t)
	m = press(m, key('a', "a"))
	m = press(m, text("qwen4")...)
	v := ansi.Strip(m.View().Content)
	if !strings.Contains(v, "name: qwen4"+theme.GlyphCaret) {
		t.Fatalf("каретка должна идти после текста:\n%s", v)
	}
	m = press(m, backspaceMsg(), backspaceMsg(), backspaceMsg(), backspaceMsg(), backspaceMsg())
	v = ansi.Strip(m.View().Content)
	if !strings.Contains(v, "name: "+theme.GlyphCaret) {
		t.Fatalf("пустое поле — каретка после подписи:\n%s", v)
	}
}

// Фон выбранной строки — до одного и того же края, какой бы короткой она ни
// была, но не до края широкого терминала.
func TestHighlightWidth(t *testing.T) {
	m := testModel(t)
	m.width = 200
	for _, ln := range strings.Split(ansi.Strip(m.View().Content), "\n") {
		if strings.HasPrefix(ln, theme.GlyphCursor) && ansi.StringWidth(ln) != theme.RowW {
			t.Errorf("%d: %q", ansi.StringWidth(ln), ln)
		}
	}
}

// Модель с n алиасами в терминале 80×24.
func longModel(t *testing.T, n int) model {
	t.Helper()
	path := filepath.Join(t.TempDir(), ".bashrc")
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, "alias a%02d='echo %d'\n", i, i)
	}
	writeTestFile(t, path, b.String())
	s, err := loadStore(path)
	if err != nil {
		t.Fatal(err)
	}
	mm, _ := newModel(s).Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	return mm.(model)
}

// Список длиннее терминала: кадр не выше экрана, а выбранная строка и вопрос
// у неё видны всегда.
func TestLongListScrolls(t *testing.T) {
	m := longModel(t, 40)
	check := func(name string) {
		t.Helper()
		v := ansi.Strip(m.View().Content)
		if n := strings.Count(v, "\n") + 1; n > 24 {
			t.Fatalf("%s: frame of %d lines", name, n)
		}
		if !strings.Contains(v, theme.GlyphCursor+" "+name) {
			t.Fatalf("%s is not visible:\n%s", name, v)
		}
	}
	check("a00")
	for range 39 {
		m = press(m, tea.KeyPressMsg{Code: tea.KeyDown})
	}
	check("a39")
	m = press(m, key('x', "x"))
	check("a39")
	if !strings.Contains(ansi.Strip(m.View().Content), "delete?") {
		t.Fatal("no question on screen")
	}
	m = press(m, enterMsg())
	check("a38") // строкой меньше и со строкой состояния
	for range 20 {
		m = press(m, tea.KeyPressMsg{Code: tea.KeyUp})
	}
	check("a18")
}

// Вопрос виден и у команды шире терминала.
func TestChipOnLongRow(t *testing.T) {
	m := testModel(t)
	if err := m.store.set(m.rows[0], strings.Repeat("long ", 40)); err != nil {
		t.Fatal(err)
	}
	m.rebuildRows(entry{})
	m = press(m, key('x', "x"))
	if v := ansi.Strip(m.View().Content); !strings.Contains(v, "delete?") {
		t.Fatalf("view:\n%s", v)
	}
}

func paste(m model, s string) model {
	mm, _ := m.Update(tea.PasteMsg{Content: s})
	return mm.(model)
}

// Вставка — в поле на место каретки, одной строкой; в списке — ничего.
func TestPaste(t *testing.T) {
	m := paste(testModel(t), "x\n")
	if m.ask || m.view != viewList {
		t.Fatal("paste in the list did something")
	}
	m = paste(press(m, key('a', "a")), "gs\n")
	m = press(m, enterMsg())
	m = press(m, text("X")...)
	m = press(m, tea.KeyPressMsg{Code: tea.KeyLeft})
	m = paste(m, "git status \\\n--short\n")
	m = press(m, enterMsg())
	if !strings.Contains(fileOf(t, m.store.path), "alias gs='git status \\ --shortX'\n") {
		t.Fatalf("file:\n%s", fileOf(t, m.store.path))
	}
	m = press(m, key('f', "f"))
	was := string(m.field)
	m = paste(m, strings.Repeat("y", CommandLimit))
	if string(m.field) != was || m.status != "too long" {
		t.Fatalf("field of %d runes, status %q", len(m.field), m.status)
	}
}

// Каретка ходит по команде, а у длинной остаётся видна.
func TestCommandCaret(t *testing.T) {
	m := press(testModel(t), key('f', "f"), tea.KeyPressMsg{Code: tea.KeyLeft})
	m = press(m, text("l")...)
	if string(m.field) != "la" {
		t.Fatalf("field %q", string(m.field))
	}
	m = paste(m, strings.Repeat("0123456789", 40))
	for range 200 {
		m = press(m, tea.KeyPressMsg{Code: tea.KeyLeft})
	}
	for _, ln := range strings.Split(ansi.Strip(m.View().Content), "\n") {
		if strings.Contains(ln, "apple: ") && (!strings.Contains(ln, theme.GlyphCaret) || ansi.StringWidth(ln) > 80) {
			t.Fatalf("line %q", ln)
		}
	}
}

// Команда длиннее предела при правке не обрезается.
func TestLongCommandKept(t *testing.T) {
	long := strings.Repeat("x", CommandLimit+100)
	m := testModel(t)
	if err := m.store.set(m.rows[0], long); err != nil {
		t.Fatal(err)
	}
	m.rebuildRows(entry{})
	m = press(m, key('f', "f"), key('y', "y"), enterMsg())
	if !strings.Contains(fileOf(t, m.store.path), "'"+long+"'") {
		t.Fatal("command was cut")
	}
}

// Непростая строка: F, Enter и X только говорят «edit by hand».
func TestLockedRow(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".bashrc")
	text := "alias x='echo hi' # note\n"
	writeTestFile(t, path, text)
	s, err := loadStore(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []tea.KeyPressMsg{key('f', "f"), enterMsg(), key('x', "x")} {
		m := press(newModel(s), k)
		if m.view != viewList || m.ask || m.status != "edit by hand" {
			t.Fatalf("%v: view %d ask %v status %q", k, m.view, m.ask, m.status)
		}
		if v := ansi.Strip(m.View().Content); !strings.Contains(v, "x — 'echo hi' # note") {
			t.Fatalf("view:\n%s", v)
		}
	}
	if fileOf(t, path) != text {
		t.Fatal("file changed")
	}
}

// Запись не удалась: набранное остаётся в поле, и повторный Enter
// срабатывает, а не отвечает «exists».
func TestRetryAfterFailure(t *testing.T) {
	m := testModel(t)
	path := m.store.path
	was := fileOf(t, path)
	m = press(m, key('a', "a"))
	m = press(m, text("new")...)
	m = press(m, enterMsg())
	m = press(m, text("cmd")...)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0o755); err != nil { // писать некуда
		t.Fatal(err)
	}
	m = press(m, enterMsg())
	if !m.statusErr || m.view != viewAddCmd || string(m.field) != "cmd" {
		t.Fatalf("status %q view %d field %q", m.status, m.view, string(m.field))
	}
	os.Remove(path)
	writeTestFile(t, path, was)
	m = press(m, enterMsg())
	if m.statusErr || !strings.Contains(fileOf(t, path), "alias new='cmd'") {
		t.Fatalf("status %q file:\n%s", m.status, fileOf(t, path))
	}
}

// ex.bash: алиасы ex, cat, rm, mktemp и cd, заданные раньше, не ломают ни
// загрузку файла, ни переход в папку.
func TestExWithAliases(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("no bash")
	}
	dir := t.TempDir()
	target := filepath.Join(dir, "to")
	if err := os.Mkdir(target, 0o755); err != nil {
		t.Fatal(err)
	}
	ex, err := filepath.Abs("../../dist/bash/ex.bash")
	if err != nil {
		t.Fatal(err)
	}
	// minicommander — подмена: записывает папку, как настоящий.
	writeTestFile(t, filepath.Join(dir, "rc"), "shopt -s expand_aliases\n"+
		"alias ex='vim -e' cat='cat -n' rm='rm -i' mktemp=false cd=false printf=false\n"+
		"minicommander() { builtin printf '%s\\n' '"+target+"' > \"$1\"; }\n"+
		". '"+ex+"'\n")
	cmd := exec.Command(bash, "--norc", "--noprofile", "-c", ". '"+dir+"/rc'\n\\ex && pwd; ls \"$TMPDIR\"")
	cmd.Dir = dir
	if err := os.Mkdir(filepath.Join(dir, "tmp"), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "TMPDIR=" + filepath.Join(dir, "tmp"), "HOME=" + dir}
	out, err := cmd.CombinedOutput()
	if err != nil || string(out) != target+"\n" {
		t.Fatalf("%v: %s", err, out)
	}
}
