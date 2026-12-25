package theme

import (
	"slices"
	"strings"
	"unicode"

	tea "charm.land/bubbletea/v2"
)

// Текстовые поля — одинаково во всех утилитах:
//   - буквы в поле — просто буквы, а не команды;
//   - Backspace стирает последний знак;
//   - Ctrl+Backspace или Alt+Backspace стирает всё;
//   - вставка (tea.PasteMsg) — через PasteText;
//   - если сохранить пустое поле, значение удаляется (например, имя).
// Enter (сохранить) и Esc (отменить) утилита обрабатывает сама.

// EditText правит текст поля по нажатой клавише. limit — самая большая
// длина в знаках: лишнее не принимается, а то, что уже было, не режется.
// ok — клавиша относится к полю (иначе текст не менялся).
func EditText(msg tea.KeyPressMsg, text []rune, limit int) (out []rune, ok bool) {
	switch Key(msg) {
	case "backspace":
		if n := len(text); n > 0 {
			text = text[:n-1]
		}
		return text, true
	case "ctrl+backspace", "alt+backspace":
		return text[:0], true
	}
	if msg.Text == "" || msg.Mod&(tea.ModCtrl|tea.ModAlt) != 0 {
		return text, false
	}
	r := []rune(msg.Text)
	return append(text, r[:room(text, r, limit)]...), true
}

// room — сколько знаков из r ещё влезает в поле. То, что в поле уже было,
// предел не обрезает: значение из файла бывает длиннее него.
func room(text, r []rune, limit int) int { return min(len(r), max(limit-len(text), 0)) }

// PasteText вставляет скопированный текст (tea.PasteMsg) в поле на место
// pos; у поля без каретки pos — len(text). Поле — одна строка: переводы
// строк и табуляция становятся пробелами, по краям их нет, остальные
// управляющие знаки пропадают. ok = false — текст не влезает в limit
// целиком: поле не тронуто, обрезка была бы незаметной.
func PasteText(content string, text []rune, pos, limit int) (out []rune, newPos int, ok bool) {
	pos = min(max(pos, 0), len(text))
	content = strings.ReplaceAll(strings.Trim(content, "\r\n"), "\r\n", "\n")
	r := []rune(strings.Map(func(c rune) rune {
		switch {
		case c == '\n' || c == '\r' || c == '\t':
			return ' '
		case unicode.IsControl(c):
			return -1
		}
		return c
	}, content))
	if room(text, r, limit) < len(r) {
		return text, pos, false
	}
	return slices.Insert(text, pos, r...), pos + len(r), true
}

// EditCaret — та же правка, что EditText, но с кареткой, которая ходит
// ←/→: pos — индекс следующего знака (место вставки), зажат в длине
// текста. Буквы вставляются на месте каретки, Backspace стирает знак
// перед кареткой. Возвращает новый текст, новую позицию каретки и ok.
func EditCaret(msg tea.KeyPressMsg, text []rune, pos int, limit int) (out []rune, newPos int, ok bool) {
	pos = min(max(pos, 0), len(text))
	switch Key(msg) {
	case "left":
		return text, max(pos-1, 0), true
	case "right":
		return text, min(pos+1, len(text)), true
	case "backspace":
		if pos > 0 {
			text = append(text[:pos-1], text[pos:]...)
			pos--
		}
		return text, pos, true
	case "ctrl+backspace", "alt+backspace":
		return text[:0], 0, true
	}
	if msg.Text == "" || msg.Mod&(tea.ModCtrl|tea.ModAlt) != 0 {
		return text, pos, false
	}
	r := []rune(msg.Text)
	r = r[:room(text, r, limit)]
	return slices.Insert(text, pos, r...), pos + len(r), true
}
