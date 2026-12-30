package main

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/neovim/go-client/nvim"
)

// Клавиши текста — как в обычных редакторах: Shift+стрелки выделяют,
// Ctrl+C/X/V — буфер обмена, Ctrl+A — выделить всё, Ctrl+Z и
// Ctrl+Shift+Z — отменить и вернуть. С фокусом на дереве те же сочетания
// действуют на файлы (treeops.go).
//
// Сама работа — внутри Neovim (textkeys.lua): клавиши уходят ему по
// порядку вместе с набранным текстом и друг друга не обгоняют. Здесь —
// кому достаётся клавиша, и буфер обмена: у Neovim оболочки нет, сам он
// до него не дотянется.
//
// Буфер системный: текст можно вставить в другую программу. Но он помечен
// sensitive — история буфера (cliphist) такое не записывает, и текст
// заметок не ложится на диск вне архива.

//go:embed textkeys.lua
var textLua string

// textKeys — сочетания текста, когда фокус в редакторе и файл открыт.
var textKeys = map[string]bool{
	"ctrl+c": true, "ctrl+x": true, "ctrl+v": true, "ctrl+a": true,
	"ctrl+z": true, "ctrl+shift+z": true,
}

// textKey — сочетание текста k. Править можно только в write.
func (m model) textKey(msg tea.KeyPressMsg, k string) (model, tea.Cmd) {
	cmdline := m.scr != nil && m.scr.cmdLineOn()
	switch {
	case k == "ctrl+v":
		if m.write() || cmdline {
			m.err = ""
			m.ed.pasteClipboard()
		}
		return m, nil
	case !cmdline && !m.write() && k == "ctrl+z":
		m.ed.lua("lagezentrum_unborn()") // только создание файла (born.go)
		return m, nil
	case !cmdline && !m.write() && k != "ctrl+c" && k != "ctrl+a":
		return m, nil
	}
	return m.toNvim(msg)
}

// paste — текст, вставленный самим терминалом: туда, куда ушёл бы
// набранный.
func (m model) paste(text string) (model, tea.Cmd) {
	if m.prefs.open {
		return m.prefsPaste(text), nil // prefs.go
	}
	cmdline := m.scr != nil && m.scr.cmdLineOn()
	if m.insert != nil || m.bset != nil {
		return m, nil // в поле даты и в меню вставлять нечего
	}
	if m.stamp != nil {
		return m.stampPaste(stampPasteMsg{m.stamp, text}), nil // berichttime.go
	}
	if m.panel.field != nil {
		return m.propPaste(propPasteMsg{m.panel.field, text}), nil // propedit.go
	}
	if m.panel.win {
		return m, nil
	}
	if t := m.sideInput(); t != nil {
		return m.sidePaste(sidePasteMsg{in: t.side.input, text: text}) // side.go
	}
	if t := m.shownTable(); t != nil && !cmdline {
		if m.open && m.focus == focusEditor && !m.menu {
			return m.tablePaste(t.pasteHere(text)) // tablefield.go
		}
		return m, nil
	}
	if s := m.shownSheet(); s != nil && !cmdline {
		if m.open && m.focus == focusEditor && !m.menu && m.write() {
			return m, s.Paste(text) // sheettab.go
		}
		return m, nil
	}
	if b := m.shownBoard(); b != nil && !cmdline {
		if m.open && m.focus == focusEditor && !m.menu {
			return m.boardPaste(m.boardPasteHere(b, text)) // boardkeys.go
		}
		return m, nil
	}
	if t := m.noteOn(); t != nil && m.open && m.focus == focusEditor && !m.menu && !m.inConflict() { // notetableedit.go
		if n := m.notes; n.field != nil {
			return m.noteType(noteTypeMsg{n.field, text}), nil
		} else {
			return m.notePaste(notePasteMsg{n.id, n.row, n.leftmost(), text}), nil
		}
	}
	if m.open && m.focus == focusEditor && !m.menu && !m.format.open && !m.inConflict() && m.ed != nil && !m.nvimDown &&
		(cmdline || m.write() && m.file != "") {
		m.ed.paste(text)
	}
	return m, nil
}

// nvimCopyMsg — Neovim отдал выделенное для буфера обмена.
type nvimCopyMsg string

// clipErrMsg — буфер обмена не ответил.
type clipErrMsg struct{ err error }

// copyText — текст в буфер обмена, в фоне.
func copyText(text string) tea.Cmd {
	return func() tea.Msg {
		if err := clipCopy(text); err != nil {
			return clipErrMsg{err}
		}
		return nil
	}
}

// paste — вставить text у курсора или вместо выделения.
func (e *editor) paste(text string) {
	if e == nil || text == "" {
		return
	}
	e.request(func(v *nvim.Nvim) error { return pasteTo(v, text) })
}

// pasteClipboard — вставить из буфера обмена. Буфер читается в очереди
// запросов: набранное следом ждёт и ложится после вставленного.
func (e *editor) pasteClipboard() {
	if e == nil {
		return
	}
	e.request(func(v *nvim.Nvim) error {
		text, err := clipPaste()
		if err != nil {
			e.send(clipErrMsg{err})
			return nil
		}
		return pasteTo(v, text)
	})
}

func pasteTo(v *nvim.Nvim, text string) error {
	if text == "" {
		return nil
	}
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	return v.ExecLua("lagezentrum_paste(...)", nil, text)
}

// clipTimeout — дольше wl-copy и wl-paste не ждём.
const clipTimeout = 2 * time.Second

func wlCommand(name string, args ...string) (*exec.Cmd, context.CancelFunc, error) {
	if os.Getenv("WAYLAND_DISPLAY") == "" {
		return nil, nil, errors.New("no Wayland")
	}
	bin, err := exec.LookPath(name)
	if err != nil {
		return nil, nil, fmt.Errorf("no %s", name)
	}
	ctx, cancel := context.WithTimeout(context.Background(), clipTimeout)
	return exec.CommandContext(ctx, bin, args...), cancel, nil
}

// copyArgs — wl-copy: обычный текст с пометкой sensitive. Сам текст — через
// stdin: аргументы команд видны всей системе.
var copyArgs = []string{"--sensitive", "--type", "text/plain;charset=utf-8"}

// clipCopy и clipPaste — буфер обмена; тесты подменяют их памятью.
var (
	clipCopy = func(text string) error {
		cmd, cancel, err := wlCommand("wl-copy", copyArgs...)
		if err != nil {
			return err
		}
		defer cancel()
		// Вывод не читаем: wl-copy остаётся в фоне и держал бы трубу.
		cmd.Stdin = strings.NewReader(text)
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("wl-copy: %w", err)
		}
		return nil
	}
	clipPaste = func() (string, error) {
		cmd, cancel, err := wlCommand("wl-paste", "--no-newline", "--type", "text")
		if err != nil {
			return "", err
		}
		defer cancel()
		out, err := cmd.Output()
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.Exited() {
			return "", nil // буфер пуст или в нём не текст — вставлять нечего
		}
		if err != nil {
			return "", fmt.Errorf("wl-paste: %w", err)
		}
		return string(bytes.ToValidUTF8(out, nil)), nil
	}
)
