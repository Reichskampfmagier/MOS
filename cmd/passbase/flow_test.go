package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"mos/internal/database"
	"mos/internal/lagebase"
	"mos/internal/menuwin"
	"mos/internal/notify"
)

// home — своя домашняя папка с базой паролей и служба кармана в этом же
// процессе; возвращает папку базы и карман.
func home(t *testing.T, names ...string) (base string, p *pocket) {
	t.Helper()
	dir := t.TempDir()
	run := filepath.Join(dir, "r")
	base = filepath.Join(dir, lagebase.DefaultFolder)
	for _, d := range []string{run, filepath.Join(base, lagebase.MarkerDir), filepath.Join(base, "личное")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", dir)
	t.Setenv("XDG_RUNTIME_DIR", run)
	t.Setenv(lagebase.Env, "")
	db := database.NewPass()
	for _, c := range []string{"note", "hidden"} {
		if err := db.AddColumn(database.Column{Name: c, Kind: database.Text, NoPocket: c == "hidden"}, 0); err != nil {
			t.Fatal(err)
		}
	}
	for _, n := range names {
		id := db.AddRecord(n, 0)
		if err := db.Set(id, "hidden", "y"); err != nil { // в карман не попадает и у «пусто»
			t.Fatal(err)
		}
		if n != "пусто" {
			if err := errors.Join(db.Set(id, "password", "p-"+n), db.Set(id, "note", "x")); err != nil {
				t.Fatal(err)
			}
		}
	}
	text, err := db.Format()
	if err == nil {
		err = os.WriteFile(filepath.Join(base, "личное", "a.passbase"), []byte(text), 0o600)
	}
	if err != nil {
		t.Fatal(err)
	}
	p = newPocket(&board{})
	was := startUnit
	startUnit = func() error { return serve(t, p) }
	t.Cleanup(func() { startUnit = was })
	return base, p
}

func serve(t *testing.T, p *pocket) error {
	path, _ := socketPath()
	l, err := listen(path)
	if err != nil {
		return err
	}
	go accept(p, l)
	t.Cleanup(func() { l.Close() })
	return nil
}

func update(m model, msg tea.Msg) (model, bool) {
	hidden := false
	mm, cmd := m.Update(msg)
	m = mm.(model)
	var run func(tea.Cmd)
	run = func(c tea.Cmd) {
		if c == nil {
			return
		}
		switch r := c().(type) {
		case nil, pulseMsg:
		case tea.BatchMsg:
			for _, c := range r {
				run(c)
			}
		case tea.QuitMsg, menuwin.HideMsg:
			hidden = true
		default:
			mm, next := m.Update(r)
			m = mm.(model)
			run(next)
		}
	}
	run(cmd)
	return m, hidden
}

func opened(t *testing.T) model {
	t.Helper()
	m := newModel()
	m.width, m.height = 60, 8
	m.ticking = true
	m, _ = update(m, tea.FocusMsg{})
	return m
}

func keys(m model, list string) (model, bool) {
	hidden := false
	for _, k := range strings.Fields(list) {
		var msg tea.KeyPressMsg
		switch k {
		case "enter":
			msg.Code = tea.KeyEnter
		case "esc":
			msg.Code = tea.KeyEscape
		case "down":
			msg.Code = tea.KeyDown
		case "alt+x":
			msg.Code, msg.Mod = 'x', tea.ModAlt
		default:
			for _, r := range k {
				m, _ = update(m, tea.KeyPressMsg{Code: r, Text: string(r)})
			}
			continue
		}
		var h bool
		m, h = update(m, msg)
		hidden = hidden || h
	}
	return m, hidden
}

func screen(m model) string { return ansi.Strip(m.View().Content) }

func names(m model) string {
	var out []string
	for _, r := range m.rows {
		out = append(out, r.Name)
	}
	return strings.Join(out, " ")
}

func TestWindow(t *testing.T) {
	base, p := home(t, "mail", "банк", "Github", "пусто")
	m := opened(t)
	want(t, names(m), "Github mail банк пусто")
	if s := screen(m); strings.Contains(s, "p-") || strings.Contains(s, "●") {
		t.Errorf("лишнее в окне:\n%s", s)
	}
	m, _ = keys(m, "ьфшд") // mail в русской раскладке
	want(t, names(m), "mail")
	m, hidden := keys(m, "enter")
	if h := p.held(); !hidden || h.Name != "mail" || strings.Join(h.Columns, " ") != "password note" {
		t.Fatalf("в кармане %+v, окно спрятано: %v, %s", h, hidden, m.err)
	}

	m = opened(t)
	want(t, names(m), "mail Github банк пусто")
	if s := screen(m); !strings.Contains(s, "● mail") || !strings.Contains(s, "until "+p.held().Until.Format("15:04")) {
		t.Errorf("карман не виден:\n%s", s)
	}
	m, hidden = keys(m, "пусто enter")
	if hidden || m.err != "nothing to paste" || p.held().Name != "mail" {
		t.Error("пустая строка в кармане", m.err)
	}

	// Архив закрыли: карман остаётся, взять из него строку заново нельзя.
	if err := os.WriteFile(filepath.Join(os.Getenv("HOME"), "x"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	conf := filepath.Join(os.Getenv("HOME"), lagebase.ConfFile)
	os.MkdirAll(filepath.Dir(conf), 0o700)
	os.WriteFile(conf, []byte(`{"store":"arkancrypt"}`), 0o600)
	os.Rename(base, base+"-")
	m = opened(t)
	if s := screen(m); !strings.Contains(s, lagebase.NoAccess) || !strings.Contains(s, "● mail") || strings.Contains(s, "Github") {
		t.Errorf("закрытый архив:\n%s", s)
	}
	if _, hidden = keys(m, "enter"); hidden {
		t.Error("строка взята без базы")
	}
	m, _ = keys(m, "alt+x")
	if !strings.Contains(screen(m), "clear?") {
		t.Errorf("нет вопроса:\n%s", screen(m))
	}
	if h, _ := keys(m, "банк alt+x"); !strings.Contains(screen(h), "clear?") {
		t.Errorf("вопрос спрятан поиском:\n%s", screen(h))
	}
	if m, _ = keys(m, "alt+x esc"); m.ask || p.held().ID == "" {
		t.Error("очищено без Enter")
	}
	if m, hidden = keys(m, "alt+x enter"); p.held().ID != "" || hidden || len(m.rows) != 0 {
		t.Error("не очищено")
	}
	os.Rename(base+"-", base) // настройки говорят «в архиве», а база — в папке по умолчанию
	os.Remove(conf)
	m.now = time.Now().Add(checkEvery * 2)
	if !m.stale() {
		t.Error("окно не ждёт базу")
	}
}

func TestNoPassbase(t *testing.T) {
	base, _ := home(t)
	if s := screen(opened(t)); !strings.Contains(s, "passbase is empty") {
		t.Errorf("\n%s", s)
	}
	os.RemoveAll(filepath.Join(base, "личное"))
	if s := screen(opened(t)); !strings.Contains(s, errNoPass.Error()) {
		t.Errorf("\n%s", s)
	}
	os.WriteFile(filepath.Join(base, "a.passbase"), []byte("{мусор"), 0o600)
	if m := opened(t); m.lost == nil || !strings.Contains(screen(m), "!") {
		t.Errorf("\n%s", screen(m))
	}
}

// Служба не запустилась — окно остаётся и говорит об этом.
func TestNoService(t *testing.T) {
	home(t, "mail")
	startUnit = func() error { return errors.New("unit not found") }
	if m, hidden := keys(opened(t), "enter"); hidden || m.err != "unit not found" {
		t.Error(hidden, m.err)
	}
	if h, err := showHeld(); h.ID != "" || err != nil {
		t.Error("без службы карман пуст", h, err)
	}
}

func TestSocket(t *testing.T) {
	_, p := home(t, "mail")
	keys(opened(t), "enter")
	path, _ := socketPath()
	if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o600 {
		t.Error("сокет", fi.Mode(), err)
	}
	if _, err := ask(request{Do: "pick", ID: p.held().ID, N: 9}); err == nil || err.Error() != errColumn.Error() {
		t.Error(err)
	}
	if _, err := ask(request{Do: "что"}); err == nil {
		t.Error("непонятная просьба выполнена")
	}
}

func TestMain(m *testing.M) {
	os.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path=/nonexistent/bus")
	notify.Run = func(string, ...string) error { return nil }
	os.Exit(m.Run())
}

// Окно спрятали, пока строка шла в карман, и открыли снова: ответ его не прячет.
func TestPutLate(t *testing.T) {
	home(t, "mail")
	m := opened(t)
	mm, put := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	late := put()
	m, _ = update(mm.(model), tea.BlurMsg{})
	m, _ = update(m, tea.FocusMsg{})
	if m, hidden := update(m, late); hidden || !strings.Contains(screen(m), "● mail") {
		t.Errorf("спрятано: %v\n%s", hidden, screen(m))
	}
}

// Строку удалили из базы, а в кармане она ещё есть: Enter об этом говорит.
func TestRowGone(t *testing.T) {
	_, p := home(t, "mail")
	if err := serve(t, p); err != nil {
		t.Fatal(err)
	}
	p.put(entry{ID: "нет", Name: "old"})
	m, hidden := keys(opened(t), "enter")
	if hidden || m.err != errNoRow.Error() || p.held().Name != "old" {
		t.Error(hidden, m.err, p.held())
	}
}
