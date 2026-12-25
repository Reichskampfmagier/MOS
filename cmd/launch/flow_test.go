package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"magicos/internal/notify"
)

// home — своя домашняя папка с файлом состояния text ("" — без него).
func home(t *testing.T, text string) (path string) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("XDG_RUNTIME_DIR", dir)
	t.Setenv("XDG_DATA_HOME", dir)
	t.Setenv("XDG_DATA_DIRS", dir)
	t.Setenv("SWAYSOCK", "")
	path = filepath.Join(dir, ConfFile)
	os.MkdirAll(filepath.Dir(path), 0o755)
	if text != "" {
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return path
}

// file — модель с состоянием из файла.
func fileModel(t *testing.T) model {
	t.Helper()
	st, err := loadState()
	m := newModel(testApps(), st, err)
	m.width, m.height, m.shown = 100, 20, true
	return m
}

// settle выполняет команды записи и чтения состояния, пока они есть.
func settle(m model, cmd tea.Cmd) model {
	for cmd != nil {
		msg, ok := cmd().(stateMsg)
		if !ok {
			return m
		}
		var mm tea.Model
		mm, cmd = m.Update(msg)
		m = mm.(model)
	}
	return m
}

// show — окно показали: состояние перечитано.
func show(m model) model {
	m.reset()
	return settle(m, m.sync())
}

func pin(m model, slot string) model {
	m = press(m, alt('a'))
	mm, cmd := m.Update(text(slot)[0])
	return settle(mm.(model), cmd)
}

// Испорченный файл: ошибка видна и после показа, закрепить нельзя, файл цел;
// поправили — всё работает снова.
func TestBrokenState(t *testing.T) {
	path := home(t, "{broken")
	m := show(fileModel(t))
	if v := ansi.Strip(m.View().Content); !strings.Contains(v, "failed · state") {
		t.Errorf("the error must stay on screen:\n%s", v)
	}
	if m = press(m, alt('a')); m.menu.open {
		t.Error("pin menu must not open: nothing can be saved")
	}
	mm, _ := m.Update(launchedMsg{id: "a.desktop"})
	m = mm.(model)
	if data, _ := os.ReadFile(path); string(data) != "{broken" {
		t.Errorf("the file was overwritten: %s", data)
	}
	os.WriteFile(path, []byte(`{"slots":["b.desktop"]}`), 0o644)
	if m = show(m); m.errText() != "" || m.st.Slots[0] != "b.desktop" || !m.inSlots {
		t.Errorf("after the fix: %q %q", m.errText(), m.st.Slots)
	}
}

// Два окна: каждое меняет своё, ничего не теряется; при показе видно чужое.
func TestTwoWindows(t *testing.T) {
	home(t, "")
	one, two := fileModel(t), fileModel(t)
	one = pin(one, "1")
	two = press(two, tea.KeyPressMsg{Code: tea.KeyDown})
	two = pin(two, "2")
	st, err := loadState()
	if err != nil || st.Slots[0] != "a.desktop" || st.Slots[1] != "b.desktop" {
		t.Errorf("file: %q %v", st.Slots, err)
	}
	if one = show(one); one.st.Slots[1] != "b.desktop" {
		t.Errorf("the other window's slot is not visible: %q", one.st.Slots)
	}
}

// Правки идут по очереди: вторая ждёт первую и ложится поверх неё.
func TestChangesInOrder(t *testing.T) {
	home(t, "")
	m := fileModel(t)
	first := m.change(func(s *state) { s.pin("a.desktop", 0) })
	if second := m.change(func(s *state) { s.unpin("a.desktop") }); second != nil {
		t.Error("two writes at once")
	}
	if m.st.Slots[0] != "" {
		t.Error("the screen must show the change at once")
	}
	m = settle(m, first)
	if st, _ := loadState(); st.Slots[0] != "" || m.st.Slots[0] != "" {
		t.Errorf("file %q, screen %q", st.Slots, m.st.Slots)
	}
}

// Не записалось — на экране снова то, что в файле, и ошибка.
func TestSaveFails(t *testing.T) {
	path := home(t, `{"slots":["b.desktop"]}`)
	m := fileModel(t)
	cmd := m.change(func(s *state) { s.pin("a.desktop", 0) })
	os.WriteFile(path, []byte("{broken"), 0o644)
	msg := cmd()
	os.WriteFile(path, []byte(`{"slots":["b.desktop"]}`), 0o644)
	mm, cmd := m.Update(msg)
	m = settle(mm.(model), cmd)
	if m.st.Slots[0] != "b.desktop" || !strings.Contains(m.errText(), "save · ") {
		t.Errorf("slots %q err %q", m.st.Slots, m.errText())
	}
}

// Окно уже спрятали — ошибка запуска приходит уведомлением.
func TestErrorAfterHide(t *testing.T) {
	var got []string
	old := notify.Run
	notify.Run = func(name string, args ...string) error { got = append(got, args...); return nil }
	defer func() { notify.Run = old }()
	m := newModel(testApps(), state{}, nil)
	_, cmd := m.Update(launchedMsg{"a.desktop", errString("no alpha")})
	if cmd == nil {
		t.Fatal("no notification")
	}
	cmd()
	if !strings.Contains(strings.Join(got, " "), "no alpha") {
		t.Errorf("notification: %q", got)
	}
}

// Вставка — в поиск, одной строкой; слишком длинная не обрезается молча.
func TestPaste(t *testing.T) {
	m := newModel(testApps(), state{}, nil)
	mm, _ := m.Update(tea.PasteMsg{Content: "bet\n"})
	m = mm.(model)
	if string(m.query) != "bet" || len(m.found) != 1 {
		t.Errorf("query %q found %v", string(m.query), m.found)
	}
	mm, _ = m.Update(tea.PasteMsg{Content: strings.Repeat("x", QueryLimit)})
	if m = mm.(model); string(m.query) != "bet" || m.err == "" {
		t.Errorf("too long: %q %q", string(m.query), m.err)
	}
}

// Чужое имя не ломает кадр и не показывает одно вместо другого.
func TestSafeNames(t *testing.T) {
	m := newModel([]app{{ID: "a.desktop", Name: "a\nb\u202ec", Exec: []string{"a"}}}, state{}, nil)
	m.width, m.height = 60, 10
	v := ansi.Strip(m.View().Content)
	if !strings.Contains(v, "a?b?c") || strings.Count(v, "\n") != 9 {
		t.Errorf("frame:\n%s", v)
	}
}

// Второй Enter, пока первый выполняется, второй раз не запускает.
func TestEnterOnce(t *testing.T) {
	m := newModel(testApps(), state{}, nil)
	mm, first := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	_, second := mm.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if first == nil || second != nil {
		t.Errorf("first %v second %v", first != nil, second != nil)
	}
}

// Окно спрятано — дерево окон не перечитывается.
func TestHiddenIgnoresEvents(t *testing.T) {
	m := newModel(testApps(), state{}, nil)
	if _, cmd := m.Update(windowEventMsg{}); cmd != nil {
		t.Error("hidden: windows must not be read")
	}
	m.shown = true
	if _, cmd := m.Update(windowEventMsg{}); cmd == nil {
		t.Error("shown: windows must be read")
	}
}
