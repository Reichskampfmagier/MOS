package wifi

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"magicos/internal/polkit"
)

func pasteIn(m model, s string) model {
	mm, _ := m.Update(tea.PasteMsg{Content: s})
	return mm.(model)
}

// Пароль Wi-Fi можно вставить целиком; перевод строки в конце — не пароль.
func TestPastePassword(t *testing.T) {
	f := &fake{}
	m, _ := key(onRow(t, loaded(f, around()), "cafe"), '\r')
	m = pasteIn(m, "pass word;1\n")
	if l := row(t, m, "cafe"); !strings.Contains(l, "password "+strings.Repeat("•", 11)) || strings.Contains(l, "word;1") {
		t.Fatalf("row: %q", l)
	}
	m, cmd := press(m, tea.KeyEnter)
	run(m, cmd)
	if len(f.connects) != 1 || f.connects[0] != string(dev)+"/cafe|cafe|pass word;1" {
		t.Fatalf("connects: %q", f.connects)
	}
}

// Что не подходит, в поле не попадает — и сказано почему: обрезанный молча
// пароль не подошёл бы, а знаки скрыты.
func TestPasswordRefuses(t *testing.T) {
	open := func() model {
		m, _ := key(onRow(t, loaded(&fake{}, around()), "cafe"), '\r')
		return typeText(m, "abc")
	}
	for what, c := range map[string]struct {
		m    model
		want string
	}{
		"typed russian":  {typeText(open(), "ф"), "latin letters only"},
		"pasted russian": {pasteIn(open(), "пароль12"), "latin letters only"},
		"two lines":      {pasteIn(open(), "one\ntwo"), "can't paste more than one line"},
		"pasted long":    {pasteIn(open(), strings.Repeat("x", 61)), "too long · 63 characters at most"},
		"typed long":     {typeText(pasteIn(open(), strings.Repeat("x", 60)), "y"), "too long · 63 characters at most"},
	} {
		n := 3
		if what == "typed long" {
			n = 63
		}
		if got := len(c.m.field.text); got != n {
			t.Errorf("%s: %d characters in the field, want %d", what, got, n)
		}
		if l := row(t, c.m, "cafe"); !strings.Contains(l, "! "+c.want) {
			t.Errorf("%s: no %q in %q", what, c.want, l)
		}
	}
	// Следующая верная буква снимает ошибку.
	if m := typeText(typeText(open(), "ф"), "d"); m.field.err != "" || string(m.field.text) != "abcd" {
		t.Errorf("after a good letter: %q %q", m.field.err, string(m.field.text))
	}
}

// Имя скрытой сети: вставка, русские буквы можно, предел — 32 байта.
func TestPasteHiddenName(t *testing.T) {
	f := &fake{}
	m, _ := key(loaded(f, around()), 'a')
	m = pasteIn(m, "кафе 5G")
	m, _ = press(m, tea.KeyEnter)
	m = pasteIn(m, "password1")
	m, cmd := press(m, tea.KeyEnter)
	run(m, cmd)
	if len(f.connects) != 1 || f.connects[0] != "hidden|кафе 5G|password1" {
		t.Fatalf("connects: %q", f.connects)
	}
	m, _ = key(loaded(f, around()), 'a')
	m = typeText(m, strings.Repeat("я", 17)) // 34 байта
	if n := len(m.field.text); n != 16 || !strings.Contains(screenText(m), "! too long · 32 bytes at most") {
		t.Fatalf("%d letters:\n%s", n, screenText(m))
	}
}

// askPass — polkit просит пароль системы, чтобы показать пароль сети work.
func askPass(t *testing.T) (model, tea.Cmd, authRequest) {
	t.Helper()
	m := knownTab(t, &fake{}, "work")
	m.reveal = func(string, int) tea.Cmd { return nil } // pkexec «ждёт»
	m, _ = key(m, 'p')
	m, _ = key(m, '\r')
	req := authRequest{User: "alice", Reply: make(chan []byte), Result: make(chan error, 1), Done: make(chan struct{})}
	mm, cmd := m.Update(authRequestMsg{req})
	return mm.(model), cmd, req
}

func TestPasteSystemPassword(t *testing.T) {
	m, _, req := askPass(t)
	m = pasteIn(m, "пароль 1\n")
	m, cmd := press(m, tea.KeyEnter)
	if m.secret.auth == nil || !m.secret.auth.checking {
		t.Fatal("not checking")
	}
	go cmd()
	if got := string(<-req.Reply); got != "пароль 1" {
		t.Fatalf("sent %q", got)
	}
}

// polkit отменил запрос (вышло время, pkexec завершился): поле закрывается
// само, а не ждёт пароля, который некому отдать.
func TestPolkitCancels(t *testing.T) {
	m, _, req := askPass(t)
	m = typeText(m, "secret")
	a := m.secret.auth
	gone := a.watch()
	close(req.Done)
	mm, _ := m.Update(gone())
	if m = mm.(model); m.activeAuth() != nil || len(a.text) != 0 {
		t.Fatalf("the field stayed:\n%s", screenText(m))
	}
	if !strings.Contains(screenText(m), "authenticating…") { // дальше ответит помощник
		t.Fatalf("frame:\n%s", screenText(m))
	}

	// Отменил, пока проверяли: Enter не зависает.
	m, _, req = askPass(t)
	m = typeText(m, "secret")
	m, cmd := press(m, tea.KeyEnter)
	close(req.Done)
	done := make(chan tea.Msg, 1)
	go func() { done <- cmd() }()
	select {
	case msg := <-done:
		if r, ok := msg.(authResultMsg); !ok || r.err != polkit.ErrCanceled {
			t.Fatalf("%#v", msg)
		}
		mm, _ = m.Update(msg)
		mm, _ = mm.(model).Update(authGoneMsg{req})
		if mm.(model).activeAuth() != nil {
			t.Fatal("the field stayed")
		}
	case <-time.After(time.Second):
		t.Fatal("hung")
	}

	// Конец старого запроса не закрывает поле нового.
	m, _, _ = askPass(t)
	old := authRequest{Done: make(chan struct{})}
	mm, _ = m.Update(authGoneMsg{old})
	mm, _ = mm.(model).Update(authResultMsg{old, polkit.ErrWrongPassword})
	if a := mm.(model).activeAuth(); a == nil || a.err != "" {
		t.Fatal("an old request changed the new field")
	}
	// Esc, когда запроса уже нет, тоже не зависает и ничего не оставляет.
	m, _, req = askPass(t)
	close(req.Done)
	if m, _ = press(m, tea.KeyEscape); m.activeAuth() != nil {
		t.Fatal("esc did not close the field")
	}
}
