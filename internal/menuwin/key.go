package menuwin

import (
	"unicode"

	tea "charm.land/bubbletea/v2"
)

// Клавиши от графического слоя — такими же, какими их прислал бы kitty:
// знак на текущей раскладке, напечатанный текст и место на клавиатуре (по
// нему theme.Key узнаёт клавишу на любой раскладке).

// keyEvent — клавиша из Qt.
type keyEvent struct {
	Key    int  `json:"key"`  // Qt.Key
	Scan   int  `json:"scan"` // код xkb: evdev + 8
	Shift  bool `json:"shift"`
	Ctrl   bool `json:"ctrl"`
	Alt    bool `json:"alt"`
	Up     bool `json:"up"` // отпустили
	Repeat bool `json:"repeat"`
}

// special — клавиши без знака: коды Qt.
var special = map[int]rune{
	0x01000000: tea.KeyEscape, 0x01000001: tea.KeyTab, 0x01000002: tea.KeyTab, // Backtab — это shift+tab
	0x01000003: tea.KeyBackspace, 0x01000004: tea.KeyEnter, 0x01000005: tea.KeyEnter,
	0x01000006: tea.KeyInsert, 0x01000007: tea.KeyDelete,
	0x01000010: tea.KeyHome, 0x01000011: tea.KeyEnd,
	0x01000012: tea.KeyLeft, 0x01000013: tea.KeyUp, 0x01000014: tea.KeyRight, 0x01000015: tea.KeyDown,
	0x01000016: tea.KeyPgUp, 0x01000017: tea.KeyPgDown,
}

// qtSpecial — с этого кода у Qt идут клавиши без знака.
const qtSpecial = 0x01000000

// places — знаки стандартной раскладки по рядам: первый код xkb ряда и ряд.
var places = func() map[int]rune {
	m := map[int]rune{}
	for first, row := range map[int]string{10: "1234567890-=", 24: "qwertyuiop[]", 38: "asdfghjkl;'`", 51: `\zxcvbnm,./`} {
		for i, r := range row {
			m[first+i] = r
		}
	}
	return m
}()

// key — клавиша для Bubble Tea; text — что она напечатала. ok = false — меню
// такие не нужны: Shift сам по себе, F1.
func (e keyEvent) key(text string) (tea.Key, bool) {
	k := tea.Key{IsRepeat: e.Repeat}
	if e.Shift {
		k.Mod |= tea.ModShift
	}
	if e.Ctrl {
		k.Mod |= tea.ModCtrl
	}
	if e.Alt {
		k.Mod |= tea.ModAlt
	}
	if c, ok := special[e.Key]; ok {
		k.Code = c
		return k, true
	}
	if r := []rune(text); len(r) > 0 && !unicode.IsControl(r[0]) && !e.Ctrl && !e.Alt { // как kitty: alt+x ничего не печатает
		k.Text = text
	}
	k.BaseCode = places[e.Scan]
	switch {
	case e.Key > 0 && e.Key < qtSpecial:
		k.Code = unicode.ToLower(rune(e.Key))
	case k.Text != "": // знак собран из нескольких клавиш
		k.Code = []rune(k.Text)[0]
	default:
		return k, false
	}
	return k, true
}
