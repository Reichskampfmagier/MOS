package wifi

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/godbus/dbus/v5"
)

// downloads — папка загрузок теста с файлами files.
func downloads(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, text := range files {
		os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600)
	}
	old := downloadsDir
	downloadsDir = func() string { return dir }
	t.Cleanup(func() { downloadsDir = old })
	return dir
}

// Папка и файл читаются в фоне: пока диск молчит, окно отвечает, Esc
// отменяет, а запоздалый ответ ничего не меняет и ключей не оставляет.
func TestReadInBackground(t *testing.T) {
	downloads(t, map[string]string{"home.conf": providerConf})
	m := vpnTab(t, vpnFake(), "nl")
	m, list := key(m, 'a')
	if text := screenText(m); !strings.Contains(text, "looking for configs…") || !strings.Contains(text, "manually…") {
		t.Fatalf("frame:\n%s", text)
	}
	m, _ = press(m, tea.KeyDown) // курсор — на «manually…», список придёт позже
	m = feed(m, list)
	if a := m.vpn.add; len(a.found) != 1 || a.sel != 1+pickManual {
		t.Fatalf("found %d, cursor on %d", len(a.found), a.sel)
	}
	m, _ = press(m, tea.KeyUp)
	m, _ = press(m, tea.KeyUp)
	m, read := press(m, tea.KeyEnter)
	if text := screenText(m); !strings.Contains(text, "home.conf") || !strings.Contains(text, "reading…") || !strings.Contains(text, "esc cancel") {
		t.Fatalf("frame:\n%s", text)
	}
	m, _ = press(m, tea.KeyEscape)
	if m.vpn.add == nil || m.vpn.add.opening {
		t.Fatal("esc must only cancel the reading")
	}
	m = feed(m, read)
	if m.vpn.add.stage != addPick || len(m.vpn.add.fields[iPrivate]) != 0 {
		t.Fatal("a canceled file got into the form")
	}
	// Закрыли совсем и открыли снова — старый ответ не про это добавление.
	m, _ = press(m, tea.KeyEscape)
	m, _ = key(m, 'a')
	if m = feed(m, list); !m.vpn.add.listing {
		t.Fatal("an old answer filled the new list")
	}
}

// Канал (FIFO) вместо файла: никто в него не пишет, а чтение не зависает.
func TestReadFIFO(t *testing.T) {
	dir := downloads(t, nil)
	p := filepath.Join(dir, "trap.conf")
	if err := syscall.Mkfifo(p, 0o600); err != nil {
		t.Skip(err)
	}
	in(t, "fifo", func() {
		if _, err := loadConfig(p); err == nil || err.Error() != "not a file" {
			t.Errorf("%v", err)
		}
	})
	m := vpnTab(t, vpnFake(), "nl")
	m = feed(key(m, 'a'))
	m, _ = key(m, 'p')
	m = feed(press(pasteIn(m, p), tea.KeyEnter))
	if text := screenText(m); !strings.Contains(text, "! not a file") {
		t.Fatalf("frame:\n%s", text)
	}
}

// VPN до офиса: в файле в туннель идёт одна сеть, а у нас пойдёт всё — это
// сказано до сохранения.
func TestSplitTunnelNotice(t *testing.T) {
	downloads(t, map[string]string{"office.conf": strings.Replace(providerConf, "0.0.0.0/0, ::/0", "10.0.0.0/8, 192.168.10.0/24", 1)})
	m := resized(vpnTab(t, vpnFake(), "nl"), 80, 40, false)
	m = feed(key(m, 'a'))
	m = feed(key(m, '\r'))
	if text := screenText(m); !strings.Contains(text, "the file sends only 10.0.0.0/8 +1 through it · here all traffic goes") {
		t.Fatalf("no notice:\n%s", text)
	}
	downloads(t, map[string]string{"full.conf": providerConf})
	m = vpnTab(t, vpnFake(), "nl")
	m = feed(key(m, 'a'))
	m = feed(key(m, '\r'))
	if text := screenText(m); strings.Contains(text, "all traffic") {
		t.Fatalf("a notice for a full tunnel:\n%s", text)
	}
}

// Ошибка в том, чего нет в форме (MTU), называет поле.
func TestMTUError(t *testing.T) {
	downloads(t, map[string]string{"home.conf": strings.Replace(providerConf, "DNS = ", "MTU = 100\nDNS = ", 1)})
	m := vpnTab(t, vpnFake(), "nl")
	m = feed(key(m, 'a'))
	m = feed(key(m, '\r'))
	m = feed(key(m, '\r'))
	if text := screenText(m); !strings.Contains(text, "! mtu: 1280–9000") {
		t.Fatalf("frame:\n%s", text)
	}
}

// Состояние ещё не прочитано — «—», а не «off»: VPN может быть включён.
func TestVPNUnread(t *testing.T) {
	f := vpnFake()
	f.vpnState = nil
	m := vpnTab(t, f, "nl")
	text := screenText(m)
	if strings.Contains(text, "off  ") || !strings.Contains(text, "vpn:         —") || !strings.Contains(text, " nl    —") || strings.Contains(text, "turn on") {
		t.Fatalf("frame:\n%s", text)
	}
	m, cmd := key(m, '\r')
	feed(m, cmd)
	if len(f.vpnCalls) != 0 || len(m.vpn.op) != 0 {
		t.Fatalf("enter acted blindly: %v", f.vpnCalls)
	}
}

// Поле пароля системы говорит, что им подтверждается.
func TestAuthSaysWhat(t *testing.T) {
	m, _, _ := askPass(t)
	if text := screenText(m); !strings.Contains(text, "show password · password for alice") {
		t.Errorf("frame:\n%s", text)
	}
	m = vpnTab(t, vpnFake(), "us")
	m, _ = key(m, 'x')
	m, _ = key(m, '\r')
	mm, _ := m.Update(authRequestMsg{authRequest{User: "alice", Done: make(chan struct{})}})
	if text := screenText(mm.(model)); !strings.Contains(text, "delete us · password for alice") {
		t.Errorf("frame:\n%s", text)
	}
}

// Не из wheel — сказано, что делать; из wheel — правило ни при чём.
func TestNotAllowed(t *testing.T) {
	old := inWheel
	defer func() { inWheel = old }()
	err := dbus.Error{Name: "org.freedesktop.DBus.Error.InteractiveAuthorizationRequired"}
	for in, want := range map[bool]string{false: "not allowed · join group wheel", true: "not allowed by polkit"} {
		inWheel = func() bool { return in }
		if got := vpnDescribe(err); got != want {
			t.Errorf("wheel %v: %q, want %q", in, got, want)
		}
	}
}
