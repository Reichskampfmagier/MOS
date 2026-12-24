package wifi

import (
	"strings"
	"testing"

	"github.com/godbus/dbus/v5"

	"magicos/internal/theme"
)

// evilNames — имена, которые может раздать любая точка доступа рядом: iwd
// пропускает всё, что годится как UTF-8, а управляющие знаки годятся.
var evilNames = []string{
	"\x1b[2J\nab\x1b",                  // 8 байт: ESC и перевод строки — ширина считалась по-разному, окно падало
	"\x1b_Gi=1;AAAA\x1b\\",             // команда графике kitty (APC)
	"\x1bP+q544e\x1b\\",                // запрос к терминалу (DCS)
	"\x1b]0;title\x07",                 // заголовок окна
	"free\n● home-5g  saved",           // поддельная строка
	"a\rb", "\x7f\u0085\u009b2J", "\t", // DEL, C1, табуляция
	"\u202egpj.exe", // обратное направление письма
	strings.Repeat("\n", 32),
	"👩‍👩‍👧‍👦 кафе 日本語", "e\u0301\u0301\u0301", // обычные, но с хитрой шириной
}

// evil — снимок around(), где у сетей cafe и work — имя name.
func evil(name string) snapshot {
	s := withKnown()
	for _, p := range []dbus.ObjectPath{dev + "/cafe", dev + "/work", dev + "/home"} {
		n := s.Networks[p]
		n.Name = name
		s.Networks[p] = n
	}
	for _, p := range []dbus.ObjectPath{"/net/connman/iwd/home", "/net/connman/iwd/work"} {
		k := s.Known[p]
		k.Name = name
		s.Known[p] = k
	}
	return s
}

// checkFrame — в кадре нет чужих команд терминалу: из ESC-последовательностей
// — только цвета, строк — сколько и без этого имени.
func checkFrame(t *testing.T, what string, m model, rows int) {
	t.Helper()
	text := m.View().Content
	for i := 0; i < len(text); i++ {
		if text[i] != 0x1b {
			continue
		}
		end := strings.IndexByte(text[i:], 'm')
		if !strings.HasPrefix(text[i:], "\x1b[") || end < 0 || strings.Trim(text[i+2:i+end], "0123456789;:") != "" {
			t.Fatalf("%s: a foreign escape sequence got through: %q", what, text[i:min(i+20, len(text))])
		}
	}
	for _, bad := range []string{"\r", "\t", "\x07", "\x7f", "\u0085", "\u009b", "\u202e"} {
		if strings.Contains(text, bad) {
			t.Errorf("%s: %q in the frame", what, bad)
		}
	}
	if n := strings.Count(text, "\n"); n != rows {
		t.Errorf("%s: %d line breaks, want %d", what, n, rows)
	}
}

// Имя чужой сети не роняет окно и не доходит до терминала как команда:
// ни на одной вкладке, ни в верхнем блоке, ни в ошибке.
func TestForeignNames(t *testing.T) {
	for _, name := range evilNames {
		want := strings.Count(loaded(&fake{}, evil("cafe")).View().Content, "\n")
		m := loaded(&fake{}, evil(name))
		for _, w := range []int{0, 40, 74, 120} {
			m.width = w
			checkFrame(t, "available", m, want)
		}
		wantKnown := strings.Count(knownView(evil("cafe")).View().Content, "\n")
		checkFrame(t, "known", knownView(evil(name)), wantKnown)

		m.listErr = name + ": failed"
		checkFrame(t, "error", m, want)
		m.listErr, m.errs[dev+"/free"] = "", "failed · "+name
		checkFrame(t, "row error", m, want)
	}
}

func knownView(s snapshot) model {
	m := loaded(&fake{}, s)
	m.tab = tabKnown
	return m
}

// iwd получает настоящее имя: по нему наш агент узнаёт, чей пароль просят.
func TestForeignNameConnects(t *testing.T) {
	f, name := &fake{}, "ca\nfe\x1b[2J"
	s := evil(name)
	delete(s.Networks, dev+"/work")
	m := loaded(f, s)
	for i, r := range m.rows() {
		if r.path == dev+"/cafe" {
			m.cursor, m.sel = i, r.path
		}
	}
	m, _ = key(m, '\r')
	m = typeText(m, "password1")
	m, cmd := key(m, '\r')
	run(m, cmd)
	if len(f.connects) != 1 || f.connects[0] != string(dev)+"/cafe|"+name+"|password1" {
		t.Fatalf("connect: %q", f.connects)
	}
}

func TestNameCell(t *testing.T) {
	for _, name := range append(evilNames, "", "plain", strings.Repeat("я", 40)) {
		for w := range 30 {
			if s := nameCell(name, w); s != theme.Safe(s) {
				t.Errorf("%q in %d columns: unsafe %q", name, w, s)
			}
		}
	}
}
