package menuwin

import (
	"bufio"
	"encoding/json"
	"io"
	"reflect"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"mos/internal/theme"
)

// fake — меню из одной строки: показывает последнюю клавишу.
type fake struct {
	text    string
	w       int
	focused bool
	busy    *bool
}

func (m fake) Init() tea.Cmd  { return nil }
func (m fake) Busy() bool     { return *m.busy }
func (m fake) View() tea.View { return tea.NewView("top\n" + m.text) }
func (m fake) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w = msg.Width
	case tea.FocusMsg:
		m.text = "focus"
	case tea.PasteMsg:
		m.text = "paste " + msg.Content
	case tea.KeyReleaseMsg:
		m.text = "up " + theme.Key(tea.KeyPressMsg(msg))
	case tea.KeyPressMsg:
		m.text = theme.Key(msg)
		if m.text == "enter" {
			return m, Hide()
		}
	}
	return m, nil
}

func TestPanel(t *testing.T) {
	defer func(d time.Duration) { linger, inPanel = d, false }(linger)
	linger = 50 * time.Millisecond
	busy := true
	inR, in := io.Pipe()
	outR, out := io.Pipe()
	done := make(chan error, 1)
	go func() { done <- runPanel(fake{busy: &busy}, inR, out); out.Close() }()
	lines := bufio.NewScanner(outR)
	next := func() (r struct {
		Rows map[string][]seg
		Hide bool
	}) {
		t.Helper()
		if !lines.Scan() {
			t.Fatal("no reply")
		}
		if err := json.Unmarshal(lines.Bytes(), &r); err != nil {
			t.Fatal(err)
		}
		return
	}
	send := func(s string) { io.WriteString(in, s+"\n") }

	send(`{"type":"show","cols":40,"rows":2}`)
	if r := next(); len(r.Rows) != 2 || r.Rows["1"][0].T != "focus" {
		t.Fatalf("show: %+v", r)
	}
	send(`{"type":"key","key":65,"scan":38,"text":"a"}`)
	if r := next(); len(r.Rows) != 1 || r.Rows["1"][0].T != "a" { // верхняя строка не менялась
		t.Fatalf("key: %+v", r)
	}
	send(`not json`)
	send(`{"type":"paste","text":"x\ny"}`)
	if r := next(); r.Rows["1"][0].T != "paste x" {
		t.Fatalf("paste: %+v", r)
	}
	send(`{"type":"key","key":16777220}`)
	if r := next(); r.Rows["1"][0].T != "enter" {
		t.Fatalf("enter: %+v", r)
	}
	if r := next(); !r.Hide {
		t.Fatalf("no hide: %+v", r)
	}
	// Спрятано, но дело не закончено — программа ждёт; открыли снова — та же.
	time.Sleep(3 * linger)
	send(`{"type":"show","cols":40,"rows":2}`)
	if r := next(); len(r.Rows) != 2 {
		t.Fatalf("show again: %+v", r)
	}
	busy = false
	send(`{"type":"hide"}`)
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("hidden and idle, but still running")
	}
}

func TestKeys(t *testing.T) {
	cases := []struct {
		e           keyEvent
		text        string
		name, typed string
	}{
		{keyEvent{Key: 0x41, Scan: 38}, "a", "a", "a"},
		{keyEvent{Key: 0x41, Scan: 38, Shift: true}, "A", "shift+a", "A"},
		{keyEvent{Key: 0x427, Scan: 53, Alt: true}, "ч", "alt+x", ""}, // ч — там же, где x
		{keyEvent{Key: 0x424, Scan: 38, Shift: true}, "Ф", "shift+a", "Ф"},
		{keyEvent{Key: 0x43, Scan: 54, Ctrl: true}, "\x03", "ctrl+c", ""},
		{keyEvent{Key: 0x31, Scan: 10, Alt: true}, "1", "alt+1", ""},
		{keyEvent{Key: 0x31, Scan: 87}, "1", "1", "1"}, // цифровой блок
		{keyEvent{Key: 0x20, Scan: 65}, " ", "space", " "},
		{keyEvent{Key: 0x01000004, Shift: true}, "\r", "shift+enter", ""},
		{keyEvent{Key: 0x01000003, Ctrl: true}, "\x7f", "ctrl+backspace", ""},
		{keyEvent{Key: 0x01000013, Alt: true}, "", "alt+up", ""},
	}
	for _, c := range cases {
		k, ok := c.e.key(c.text)
		if got := theme.Key(tea.KeyPressMsg(k)); !ok || got != c.name || k.Text != c.typed {
			t.Errorf("%+v %q: %q %q %v, want %q %q", c.e, c.text, got, k.Text, ok, c.name, c.typed)
		}
	}
	for _, code := range []int{0x01000020, 0x01000023, 0x01000030} { // shift, alt, F1
		if _, ok := (keyEvent{Key: code}).key(""); ok {
			t.Errorf("%#x: must be ignored", code)
		}
	}
}

func TestSegments(t *testing.T) {
	red := lipgloss.NewStyle().Foreground(lipgloss.Color("#ff0000")).Background(lipgloss.Color("#000010"))
	got := segments("┌──┐ab" + red.Render("ж●") + "漢c")
	want := []seg{
		{X: 0, N: 1, T: "┌", Line: true}, {X: 1, N: 2, T: "─", Line: true}, {X: 3, N: 1, T: "┐", Line: true},
		{X: 4, N: 2, T: "ab"},
		{X: 6, N: 1, T: "ж", C: "#ff0000", B: "#000010"}, {X: 7, N: 1, T: "●", C: "#ff0000", B: "#000010"},
		{X: 8, N: 2, T: "漢"}, {X: 10, N: 1, T: "c"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("\n%+v\n%+v", got, want)
	}
	if got := segments(""); len(got) != 0 {
		t.Errorf("empty: %+v", got)
	}
}
