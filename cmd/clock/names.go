package main

import (
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"magicos/internal/clock"
	"magicos/internal/theme"
)

// naming — ввод имени (n). Enter сохраняет, Esc отменяет; пустое имя при
// сохранении удаляется. У событий календаря имя обязательно (пустое не
// сохраняется), а у нового события id 0 и at — его время: оно уходит в
// службу только вместе с именем. Правка текста — общая, theme.EditText.
type naming struct {
	on   bool
	id   uint32
	text []rune
	at   time.Time // новое событие календаря: когда

	picked time.Time // когда открыли поле: место ввода коротко гаснет
}

// nameKey — клавиши, пока вводится имя. Буквы берутся такими, какие
// напечатаны (в русской раскладке — русские).
func (m model) nameKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	id := m.name.id
	m.actErr = ""
	switch theme.Key(msg) {
	case "esc":
		m.name = naming{}
	case "enter":
		if m.scr == scrCalendar {
			return m.saveEventName()
		}
		name := string(m.name.text)
		m.name = naming{}
		mm, cmd := m.repaint()
		return mm, tea.Batch(cmd, m.act(m.renameOn(id, name)))
	default:
		m.name.text, _ = theme.EditText(msg, m.name.text, clock.MaxName)
	}
	return m.repaint()
}

// namePaste — вставка в поле имени (Ctrl+Shift+V в терминале).
func (m model) namePaste(content string) (tea.Model, tea.Cmd) {
	text, _, ok := theme.PasteText(content, m.name.text, len(m.name.text), clock.MaxName)
	m.name.text, m.actErr = text, ""
	if !ok {
		m.actErr = "too long to paste"
	}
	return m.repaint()
}

// NameMin — уже этого колонка имён не бывает.
const NameMin = 8

// nameWidth — ширина колонки имён: по самому длинному, но так, чтобы
// остальным колонкам хватило места (room — сколько его остаётся). 0 — имён нет.
func (m model) nameWidth(names []string, room int) int {
	w := 0
	for _, n := range names {
		w = max(w, lipgloss.Width(n))
	}
	if m.name.on {
		w = max(w, lipgloss.Width(string(m.name.text))+1) // +1 — место ввода
	}
	return min(w, max(room, NameMin))
}

// nameCell — имя строки id в колонке шириной w. Длинное обрезается; пока
// имя вводят, видны конец набранного и место ввода.
func (m model) nameCell(st theme.Styles, text lipgloss.Style, w int, id uint32, name string) string {
	var s string
	if m.name.on && m.name.id == id {
		caret := text.Foreground(st.Blink(m.now, m.name.picked)).Render(theme.GlyphCaret)
		s = text.Render(tail(string(m.name.text), w-1)) + caret
	} else {
		s = text.Render(ansi.Truncate(name, w, "…"))
	}
	return s + text.Render(strings.Repeat(" ", max(w-lipgloss.Width(s), 0)))
}

// tail — конец строки s, который влезает в w знаков.
func tail(s string, w int) string {
	r := []rune(s)
	for len(r) > 0 && lipgloss.Width(string(r)) > w {
		r = r[1:]
	}
	return string(r)
}
