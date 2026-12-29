package wifi

import (
	"errors"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"

	"mos/internal/bluez"
	"mos/internal/theme"
)

// Поля ввода в строке: пароль сети, имя скрытой сети, пароль системы.
// Набранное и вставленное проверяются одинаково: что не подходит, в поле не
// попадает, и рядом сказано почему. Молча обрезанный пароль просто не
// подошёл бы, а знаки в поле скрыты — заметить это нельзя.

// Пароль WPA — от 8 до 63 знаков латиницы, цифр и знаков препинания (ASCII);
// имя сети — до 32 байт; пароль системы — сколько угодно, но с пределом.
const (
	passMin    = 8
	passMax    = 63
	ssidMax    = 32
	sysPassMax = 256
)

var (
	errLatin = errors.New("latin letters only")
	errLines = errors.New("can't paste more than one line")
)

func tooLong(n int, what string) error {
	return errors.New("too long · " + strconv.Itoa(n) + " " + what + " at most")
}

// checkWiFiPass — годится ли text как пароль Wi-Fi (или его начало).
func checkWiFiPass(text []rune) error {
	for _, r := range text {
		if r < ' ' || r > '~' {
			return errLatin
		}
	}
	if len(text) > passMax {
		return tooLong(passMax, "characters")
	}
	return nil
}

// checkSSID — годится ли text как имя сети: предел — в байтах, русская
// буква занимает два.
func checkSSID(text []rune) error {
	if len(string(text)) > ssidMax {
		return tooLong(ssidMax, "bytes")
	}
	return nil
}

// checkSysPass — годится ли text как пароль системы.
func checkSysPass(text []rune) error {
	if len(text) > sysPassMax {
		return tooLong(sysPassMax, "characters")
	}
	return nil
}

// editText — клавиша в поле text; ok — она к полю относится. Знак, с
// которым текст не годится (check), не вставляется.
func editText(msg tea.KeyPressMsg, text []rune, check func([]rune) error) (out []rune, ok bool, err error) {
	n := len(text)
	out, ok = theme.EditText(msg, text, n+utf8.RuneCountInString(msg.Text))
	if ok && len(out) > n {
		if err = check(out); err != nil {
			clear(out[n:])
			out = out[:n]
		}
	}
	return out, ok, err
}

// pasteText — вставка из буфера в поле text. Перевод строки в конце — от
// скопированной строки, в текст не входит.
func pasteText(s string, text []rune, check func([]rune) error) ([]rune, error) {
	s = strings.TrimRight(s, "\r\n")
	if strings.ContainsFunc(s, unicode.IsControl) {
		return text, errLines
	}
	n := len(text)
	out := append(text, []rune(s)...)
	if err := check(out); err != nil {
		clear(out[n:])
		return out[:n], err
	}
	return out, nil
}

// check — чем проверять то, что в поле.
func (f *field) check() func([]rune) error {
	if f.kind == fHiddenName {
		return checkSSID
	}
	return checkWiFiPass
}

// say — показать, что не так; nil — всё верно.
func (f *field) say(err error) {
	f.err = ""
	if err != nil {
		f.err = err.Error()
	}
}

// paste — вставка из буфера обмена в поле, которое сейчас открыто.
func (m *model) paste(s string) {
	if m.leaving {
		return
	}
	switch a := m.activeAuth(); {
	case m.field != nil:
		f := m.field
		var err error
		f.text, err = pasteText(s, f.text, f.check())
		f.say(err)
	case a != nil:
		a.paste(s)
	case m.tab == tabVPN && m.vpn.add != nil && !m.vpn.add.saving && !m.vpn.add.opening:
		m.vpn.add.paste(s)
	case m.tab == tabBT && m.bt.query != nil && m.bt.query.Kind == bluez.AskEnter:
		if text, err := pasteText(s, m.bt.text, btCheck(*m.bt.query)); err == nil {
			m.bt.text, m.bt.bad = text, ""
		} else {
			m.bt.bad = err.Error()
		}
	}
}
