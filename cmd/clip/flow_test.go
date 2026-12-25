package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"magicos/internal/notify"
)

// history — cliphist в памяти: новые записи в конце, одинаковые
// объединяются, у картинок (начинаются с «PNG») превью одно на всех.
type history struct {
	seq     int
	ids     []int
	data    map[int][]byte
	decodes int
	noStore bool // store молча ничего не берёт
	err     error
}

func (h *history) run(in []byte, name string, args ...string) ([]byte, error) {
	if name == "wl-paste" {
		return nil, nil
	}
	if name != "cliphist" {
		return nil, fmt.Errorf("unexpected %s", name)
	}
	if h.err != nil {
		return nil, h.err
	}
	switch args[len(args)-1] {
	case "list":
		var b strings.Builder
		for _, id := range slices.Backward(h.ids) {
			p := strings.Join(strings.Fields(string(h.data[id])), " ")
			if strings.HasPrefix(p, "PNG") {
				p = "[[ binary data 1 MiB png 1920x1080 ]]"
			}
			if r := []rune(p); len(r) > PreviewWidth {
				p = string(r[:PreviewWidth]) + "…"
			}
			fmt.Fprintf(&b, "%d\t%s\n", id, p)
		}
		return []byte(b.String()), nil
	case "store":
		if !h.noStore {
			h.add(string(in))
		}
		return nil, nil
	case "wipe":
		h.ids = nil
		return nil, nil
	case "delete":
		for _, e := range parseList(in) {
			h.ids = slices.DeleteFunc(h.ids, func(id int) bool { return fmt.Sprint(id) == e.ID })
		}
		return nil, nil
	}
	h.decodes++
	for _, id := range h.ids {
		if fmt.Sprint(id) == args[1] {
			return h.data[id], nil
		}
	}
	return nil, fmt.Errorf("id %s not found", args[1])
}

func (h *history) add(texts ...string) {
	for _, t := range texts {
		h.ids = slices.DeleteFunc(h.ids, func(id int) bool { return string(h.data[id]) == t })
		h.seq++
		h.ids = append(h.ids, h.seq)
		h.data[h.seq] = []byte(t)
	}
}

func (h *history) all() []string {
	var out []string
	for _, id := range slices.Backward(h.ids) {
		out = append(out, string(h.data[id]))
	}
	return out
}

// world подменяет всё внешнее: историю, буфер, уведомления, домашнюю папку.
func world(t *testing.T, texts ...string) (h *history, copied, notes *[]string) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	t.Setenv("KITTY_WINDOW_ID", "")
	h, copied, notes = &history{data: map[int][]byte{}}, &[]string{}, &[]string{}
	h.add(texts...)
	oldRun, oldCopy, oldNote := run, copyData, notify.Run
	t.Cleanup(func() { run, copyData, notify.Run = oldRun, oldCopy, oldNote })
	run = h.run
	copyData = func(data []byte, _ string) error {
		*copied = append(*copied, string(data))
		return nil
	}
	notify.Run = func(name string, args ...string) error {
		*notes = append(*notes, args[len(args)-1])
		return nil
	}
	return
}

// msgs выполняет команду и возвращает её сообщения (без часов).
func msgs(cmd tea.Cmd) []tea.Msg {
	if cmd == nil || reflect.ValueOf(cmd).Pointer() == reflect.ValueOf(pulse()).Pointer() {
		return nil
	}
	msg := cmd()
	if b, ok := msg.(tea.BatchMsg); ok {
		var out []tea.Msg
		for _, c := range b {
			out = append(out, msgs(c)...)
		}
		return out
	}
	return []tea.Msg{msg}
}

// send отправляет сообщения и доводит все команды до конца.
func send(m model, in ...tea.Msg) model {
	for len(in) > 0 {
		mm, cmd := m.Update(in[0])
		m = mm.(model)
		in = append(slices.Clone(in[1:]), msgs(cmd)...)
	}
	return m
}

// step — одно сообщение; команды остаются невыполненными.
func step(m model, in tea.Msg) (model, tea.Cmd) {
	mm, cmd := m.Update(in)
	return mm.(model), cmd
}

func open(t *testing.T) model {
	t.Helper()
	m := send(newModel(), tea.WindowSizeMsg{Width: 80, Height: 12}, tea.FocusMsg{})
	if m.busy {
		t.Fatal("список не прочитан")
	}
	return m
}

func (m model) texts() []string {
	var out []string
	for _, r := range m.rows {
		s, _ := m.preview(r)
		if r.pin >= 0 {
			s = "*" + s
		}
		out = append(out, s)
	}
	return out
}

func want(t *testing.T, what string, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("%s: %q, want %q", what, got, want)
	}
}

func hide(m model) model { return send(m, tea.BlurMsg{}) }

var (
	altF    = tea.KeyPressMsg{Code: 'f', Mod: tea.ModAlt}
	altDown = tea.KeyPressMsg{Code: tea.KeyDown, Mod: tea.ModAlt}
	end     = tea.KeyPressMsg{Code: tea.KeyEnd}
)

// При каждом показе выбрана первая строка, и список — с начала, даже если
// в прошлый раз выбор был внизу, а история с тех пор выросла.
func TestOpenAtTop(t *testing.T) {
	h, _, _ := world(t)
	for i := range 40 {
		h.add(fmt.Sprint("old ", i))
	}
	m := open(t)
	top := func(what, first string) {
		t.Helper()
		if m.sel != 0 || m.top != 0 || m.texts()[0] != first {
			t.Fatalf("%s: sel %d, top %d, first %q", what, m.sel, m.top, m.texts()[0])
		}
	}
	top("first", "old 39")
	m = send(m, end)
	if m.top == 0 {
		t.Fatal("список не прокрутился")
	}
	m = hide(m)
	h.add("new 1", "new 2")
	m, cmd := step(m, tea.FocusMsg{})
	if m.sel != 0 || m.top != 0 {
		t.Fatal("до свежего списка — тоже сверху")
	}
	m = send(m, msgs(cmd)...)
	top("again", "new 2")

	// С закрепами первая строка — первый закреп.
	m = hide(send(m, down, altF))
	h.add("new 3")
	m = send(m, tea.FocusMsg{})
	top("pins", "*new 1")
}

// Быстрые win+v, Enter: копируется новая запись, а не та, что была первой
// в старом списке; ↓ тоже считается от свежего списка.
func TestFastEnter(t *testing.T) {
	h, copied, _ := world(t, "a", "b")
	m := hide(open(t))
	for _, c := range []struct {
		keys []tea.Msg
		want string
	}{
		{[]tea.Msg{enter}, "c0"},
		{[]tea.Msg{down, enter}, "c0"}, // «c1» — первая
		{[]tea.Msg{tea.KeyPressMsg{Code: 'b', Text: "b"}, enter}, "b"},
		{[]tea.Msg{tea.PasteMsg{Content: "a\n"}, enter}, "a"},
	} {
		*copied = nil
		h.add(fmt.Sprint("c", h.seq-2))
		var load, cmd tea.Cmd
		m, load = step(m, tea.FocusMsg{})
		for _, k := range c.keys {
			if m, cmd = step(m, k); cmd != nil {
				t.Fatal("клавиша сработала по старому списку")
			}
		}
		m = hide(send(m, msgs(load)...))
		want(t, "copied", *copied, []string{c.want})
	}

	// Окно спрятали раньше, чем пришёл список, — ничего не копируется.
	for _, leave := range []tea.Msg{esc, tea.BlurMsg{}} {
		*copied = nil
		m, load := step(m, tea.FocusMsg{})
		m, _ = step(m, enter)
		m, _ = step(m, leave)
		send(m, msgs(load)...)
		want(t, "left", *copied, nil)
	}

	// История не прочиталась — тоже, и видно почему.
	h.err = errors.New("db is locked")
	m, load := step(m, tea.FocusMsg{})
	m, _ = step(m, enter)
	m = send(m, msgs(load)...)
	want(t, "failed", *copied, nil)
	if !strings.Contains(m.err, "db is locked") {
		t.Fatalf("err %q", m.err)
	}
}

// Ответ прошлого чтения не считается свежим списком.
func TestOldLoadIgnored(t *testing.T) {
	h, copied, _ := world(t, "a")
	m := newModel()
	stale := msgs(m.load(""))
	h.add("b")
	m, load := step(m, tea.FocusMsg{})
	m, _ = step(m, enter)
	m = send(m, stale...)
	want(t, "stale", *copied, nil)
	send(m, msgs(load)...)
	want(t, "fresh", *copied, []string{"b"})
}

// После действия в открытом окне выбор держится за свою строку.
func TestKeepPlace(t *testing.T) {
	h, _, _ := world(t, "a", "b", "c", "d")
	m := send(open(t), down, down) // «b»
	h.add("e")
	mm := &m
	cmd := mm.reload("")
	m = send(m, msgs(cmd)...)
	if got := m.texts()[m.sel]; got != "b" {
		t.Fatalf("выбрано %q", got)
	}
	m = send(m, altX, enter)
	want(t, "deleted", m.texts(), []string{"e", "d", "c", "a"})
	if got := m.texts()[m.sel]; got != "a" { // место то же
		t.Fatalf("выбрано %q", got)
	}
	m = send(m, altF)
	if m.sel != 0 || m.texts()[0] != "*a" {
		t.Fatalf("выбор — на новом закрепе: %d %q", m.sel, m.texts())
	}
}

// Картинки с одинаковым превью — разные записи: видны, пока закреплена
// одна, и переживают снятие и удаление закрепа.
func TestSamePreview(t *testing.T) {
	h, copied, _ := world(t, "PNG one")
	m := send(open(t), altF)
	h.add("PNG two", "PNG three")
	const img = "png 1920×1080 · 1 MiB"
	m = send(m, tea.BlurMsg{}, tea.FocusMsg{})
	want(t, "rows", m.texts(), []string{"*" + img, img, img})
	send(m, down, enter)
	want(t, "copied", *copied, []string{"PNG three"})

	h.ids = h.ids[1:] // закреплённое из истории ушло, остались только похожие
	m = send(m, tea.BlurMsg{}, tea.FocusMsg{}, altF)
	want(t, "unpinned", h.all(), []string{"PNG one", "PNG three", "PNG two"})
	want(t, "no pins", m.texts(), []string{img, img, img})

	m = send(m, altF)
	if len(m.pins) != 1 || string(m.pins[0].content()) != "PNG one" {
		t.Fatalf("pins %+v", m.pins)
	}
	m = send(m, altX, enter)
	want(t, "deleted", h.all(), []string{"PNG three", "PNG two"})
	want(t, "rows after", m.texts(), []string{img, img})
}

// Содержимое читается только у похожих на закреп и только один раз.
func TestDecodeCache(t *testing.T) {
	h, _, _ := world(t, "a", "b", "PNG one", "PNG two")
	m := hide(send(open(t), altF))
	h.decodes = 0
	m = hide(send(m, tea.FocusMsg{}))
	if h.decodes > 0 { // буфер в тестах пуст
		t.Fatalf("decodes %d", h.decodes)
	}
	h.add("PNG three")
	send(m, tea.FocusMsg{})
	if h.decodes != 1 {
		t.Fatalf("decodes %d", h.decodes)
	}
}

// Содержимое не вернулось в историю — закреп остаётся.
func TestUnpinFails(t *testing.T) {
	h, _, _ := world(t, "a")
	m := send(open(t), altF)
	h.ids = nil
	h.noStore = true
	m = send(m, altF)
	ps, err := loadPins()
	if err != nil || len(ps) != 1 || len(m.pins) != 1 || m.err == "" {
		t.Fatalf("file %+v %v, pins %+v, err %q", ps, err, m.pins, m.err)
	}
}

// Два окна: закрепы складываются, а не затирают друг друга.
func TestTwoWindows(t *testing.T) {
	world(t, "a", "b", "c")
	one, two := open(t), open(t)
	send(one, altF)
	two = send(two, down, altF)
	want(t, "both", two.texts(), []string{"*c", "*b", "a"})
	one = send(one, tea.BlurMsg{}, tea.FocusMsg{})
	want(t, "first window", one.texts(), []string{"*c", "*b", "a"})
	one = send(one, altDown)
	want(t, "moved", one.texts(), []string{"*b", "*c", "a"})
	if one.sel != 1 {
		t.Errorf("выбор уехал с закрепа: %d", one.sel)
	}
}

func writePins(t *testing.T, text string) string {
	t.Helper()
	path, _ := statePath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// Испорченный файл не меняется, а ошибка видна и после нового показа.
func TestBrokenPins(t *testing.T) {
	world(t, "a", "b")
	const broken = `{"pins": [{"text": "x"`
	path := writePins(t, broken)
	m := send(open(t), altF)
	m = send(m, tea.BlurMsg{}, tea.FocusMsg{}, tea.KeyPressMsg{Code: 'a', Text: "a"})
	if !strings.Contains(ansi.Strip(m.View().Content), "failed · pins · clip.json") {
		t.Fatal(ansi.Strip(m.View().Content))
	}
	if got, _ := os.ReadFile(path); string(got) != broken {
		t.Fatalf("файл изменён: %q", got)
	}
	writePins(t, `{"pins": []}`)
	if m = send(m, tea.BlurMsg{}, tea.FocusMsg{}); m.errText() != "" {
		t.Fatalf("файл поправили, а ошибка осталась: %q", m.errText())
	}
}

// Файл прошлых версий читается и переживает правку без потерь; права —
// только владельцу.
func TestOldFile(t *testing.T) {
	world(t, "git", "ls")
	path := writePins(t, "{\n\t\"pins\": [\n\t\t{\"text\": \"git\", \"preview\": \"git\"},\n\t\t{\"data\": \"UE5HIG9uZQ==\", \"mime\": \"image/png\", \"preview\": \"png 1×1 · 1 B\"}\n\t]\n}\n")
	m := open(t)
	want(t, "rows", m.texts(), []string{"*git", "*png 1×1 · 1 B", "ls"})
	m = send(m, end, altF)
	ps, err := loadPins()
	if err != nil || len(ps) != 3 || ps[0].Text != "git" || string(ps[1].Data) != "PNG one" || ps[1].Mime != "image/png" || ps[2].Text != "ls" {
		t.Fatalf("%+v %v", ps, err)
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", fi.Mode())
	}
}

// Текст не в UTF-8 сохраняется байт в байт и остаётся текстом.
func TestPinBytes(t *testing.T) {
	const cp1251 = "\xcf\xf0\xe8\xe2\xe5\xf2"
	world(t, cp1251)
	send(open(t), altF)
	m := open(t)
	if len(m.pins) != 1 || string(m.pins[0].content()) != cp1251 {
		t.Fatalf("%q", m.pins)
	}
	if _, label := m.preview(m.rows[0]); label != "text" || len(m.rows) != 1 {
		t.Fatalf("label %q, rows %q", label, m.texts())
	}
}

// Устаревший номер: закрепляется та же запись под новым номером.
func TestPinMoved(t *testing.T) {
	h, _, _ := world(t, "a", "b")
	m := open(t)
	h.add("a", "b")
	if m = send(m, altF); m.err != "" || len(m.pins) != 1 || m.pins[0].Text != "b" {
		t.Fatalf("err %q, pins %+v", m.err, m.pins)
	}
}

// Ошибка действия видна, даже если окно уже спрятали.
func TestErrorHidden(t *testing.T) {
	h, _, notes := world(t, "a")
	m := open(t)
	m, _ = step(m, altX)
	m, cmd := step(m, enter)
	m = hide(m)
	h.err = errors.New("db is locked")
	send(m, msgs(cmd)...)
	want(t, "notes", *notes, []string{"delete · db is locked"})
}

func TestPaste(t *testing.T) {
	world(t, "git clone", "ls")
	m := send(open(t), tea.PasteMsg{Content: "git\nclone\n"})
	want(t, "found", m.texts(), []string{"git clone"})
	m = send(m, tea.PasteMsg{Content: strings.Repeat("x", QueryLimit)})
	if string(m.query) != "git clone" || m.err == "" {
		t.Fatalf("query %q, err %q", string(m.query), m.err)
	}
}

// Чужой текст и ошибка в несколько строк не ломают окно.
func TestFrame(t *testing.T) {
	world(t, "a \u202egpj.exe\x07")
	m := open(t)
	m.err = "one\ntwo\r\n\tthree"
	out := ansi.Strip(m.View().Content)
	lines := strings.Split(out, "\n")
	if len(lines) != 12 || !strings.Contains(out, "one two three") || !strings.Contains(out, "a ?gpj.exe?") {
		t.Fatalf("%d lines:\n%s", len(lines), out)
	}
}

// Базы cliphist ещё нет — история пустая, а не ошибка.
func TestNoHistoryYet(t *testing.T) {
	h, _, _ := world(t)
	h.err = errors.New("opening db: please store something first")
	if m := open(t); m.errText() != "" {
		t.Fatal(m.errText())
	}
}

func TestCopyArgs(t *testing.T) {
	scope := []string{"systemd-run", "--user", "--scope", "--quiet", "--collect", "--", "wl-copy"}
	const plain = "text/plain;charset=utf-8"
	want(t, "pgp", copyArgs([]byte("-----BEGIN PGP MESSAGE-----"), ""), append(slices.Clone(scope), "--type", plain))
	want(t, "image", copyArgs([]byte("\x89PNG"), "image/png"), append(slices.Clone(scope), "--type", "image/png"))
	want(t, "cp1251", copyArgs([]byte("\xcf\xf0"), ""), scope)
}

// CLIP_REAL=1 go test ./cmd/clip -run Real — закрепы с настоящим cliphist в
// отдельной базе: одинаковые превью у разного содержимого.
func TestReal(t *testing.T) {
	if os.Getenv("CLIP_REAL") == "" {
		t.Skip()
	}
	if _, err := exec.LookPath("cliphist"); err != nil {
		t.Skip("no cliphist")
	}
	world(t)
	home := os.Getenv("HOME")
	t.Setenv("XDG_CACHE_HOME", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	t.Setenv("CLIPHIST_DB_PATH", filepath.Join(home, "db"))
	run = func(in []byte, name string, args ...string) ([]byte, error) {
		if name != "cliphist" {
			return nil, nil
		}
		return runCommand(in, name, args...)
	}
	if hist, err := listHistory(); err != nil || len(hist) > 0 {
		t.Fatalf("база не отдельная: %d %v", len(hist), err)
	}
	for _, s := range []string{"a  b", "a b"} { // превью у обеих — «a b»
		if err := store([]byte(s)); err != nil {
			t.Fatal(err)
		}
	}
	m := send(open(t), altF)
	want(t, "pinned", m.texts(), []string{"*a b", "a b"})
	if err := wipe(); err != nil {
		t.Fatal(err)
	}
	if err := store([]byte("a  b")); err != nil {
		t.Fatal(err)
	}
	m = send(m, altF)
	want(t, "unpinned", m.texts(), []string{"a b", "a b"})
	if data, err := decode(m.hist[0].ID); err != nil || !bytes.Equal(data, []byte("a b")) {
		t.Fatalf("%q %v", data, err)
	}
	m = send(m, altF, altX, enter)
	want(t, "deleted", m.texts(), []string{"a b"})
	if data, _ := decode(m.hist[0].ID); string(data) != "a  b" {
		t.Fatalf("удалена чужая запись: %q", data)
	}
}
