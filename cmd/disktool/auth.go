package main

import (
	"time"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"

	"mos/internal/polkit"
	"mos/internal/theme"
)

// passLimit — самый длинный пароль системы, в знаках.
const passLimit = 256

// authField — поле пароля системы: его просит polkit, когда чистится или
// настраивается системное.
type authField struct {
	req      polkit.Request
	text     []rune // место — сразу на passLimit: набранное не переносится в новую память
	picked   time.Time
	checking bool
	err      string
}

func newAuth(req polkit.Request) *authField {
	return &authField{req: req, text: make([]rune, 0, passLimit), picked: time.Now()}
}

func (a *authField) of(req polkit.Request) bool { return a != nil && a.req.Done == req.Done }

// watch ждёт конца запроса: поле на экране живёт столько же.
func (a *authField) watch() tea.Cmd {
	req := a.req
	return func() tea.Msg { <-req.Done; return authGoneMsg{req} }
}

// wipe затирает введённое, и стёртое Backspace тоже.
func (a *authField) wipe() {
	clear(a.text[:cap(a.text)])
	a.text = a.text[:0]
}

// bytes — пароль в UTF-8 сразу в []byte: строку (string) из памяти не стереть.
func (a *authField) bytes() []byte {
	b := make([]byte, 0, len(a.text)*utf8.UTFMax)
	for _, r := range a.text {
		b = utf8.AppendRune(b, r)
	}
	return b
}

func (a *authField) paste(s string) {
	text, _, ok := theme.PasteText(s, a.text, len(a.text), passLimit)
	if a.err = ""; !ok {
		a.err = "too long to paste"
	}
	a.text = text
}

// authKey — клавиша в поле пароля: Enter — проверить, Esc или Backspace на
// пустом поле — отказаться.
func (m model) authKey(msg tea.KeyPressMsg, k string) (model, tea.Cmd) {
	a := m.auth
	if k == "esc" || k == "backspace" && len(a.text) == 0 && !a.checking {
		m.dropAuth()
		return m, nil
	}
	if a.checking {
		return m, nil
	}
	if k == "enter" {
		if len(a.text) == 0 {
			return m, nil
		}
		pass := a.bytes()
		a.wipe()
		a.checking, a.err = true, ""
		req := a.req
		return m, func() tea.Msg { return authResultMsg{req, req.Answer(pass)} }
	}
	if text, ok := theme.EditText(msg, a.text, passLimit); ok {
		a.text = text
	}
	return m, nil
}

func (m *model) clearAuth() {
	if m.auth != nil {
		m.auth.wipe()
		m.auth = nil
	}
}

func (m *model) dropAuth() {
	go m.auth.req.Cancel()
	m.clearAuth()
}
