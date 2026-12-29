package wifi

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/godbus/dbus/v5"
)

var errFailed = dbus.Error{Name: iwdName + ".Failed", Body: []any{"Operation failed"}}

// connecting — снимок around(), где интерфейс подключается к сети id.
func connecting(id string) snapshot {
	s := withKnown()
	h := s.Networks[dev+"/home"]
	h.Connected = false
	s.Networks[h.Path] = h
	n := s.Networks[dev+"/"+dbus.ObjectPath(id)]
	n.Connected = true
	s.Networks[n.Path] = n
	s.Devices[0].Station.State, s.Devices[0].Station.Network = "connecting", n.Path
	return s
}

// Пароль роутера сменили: сохранённый не подходит — сказано, что делать, и F
// открывает поле нового. Забывать сеть не нужно.
func TestNewPassword(t *testing.T) {
	f := &fake{err: errFailed}
	m := onRow(t, loaded(f, withKnown()), "work")
	if !strings.Contains(screenText(m), "f new pass") {
		t.Fatalf("no hint:\n%s", screenText(m))
	}
	m, cmd := key(m, '\r')
	m = run(m, cmd)
	if l := row(t, m, "work"); !strings.Contains(l, "! failed · f new password") {
		t.Fatalf("row: %q", l)
	}
	m, _ = key(m, 'а') // f в русской раскладке
	if l := row(t, m, "work"); !strings.Contains(l, "new password ") || m.errs[dev+"/work"] != "" {
		t.Fatalf("no field: %q", l)
	}
	m = typeText(m, "newsecret")
	m, cmd = press(m, tea.KeyEnter)
	m = run(m, cmd)
	if got := f.connects[len(f.connects)-1]; got != string(dev)+"/work|work|newsecret" {
		t.Fatalf("connect: %q", got)
	}
	if l := row(t, m, "work"); !strings.Contains(l, "! failed · check password") {
		t.Fatalf("row: %q", l)
	}

	// То же — из меню на вкладке known: подключаемся к сети, а не к записи о ней.
	m = knownTab(t, f, "work")
	m, _ = key(m, '\r')
	m, _ = key(m, 'f')
	if l := row(t, m, "work"); !strings.Contains(l, "new password ") {
		t.Fatalf("known tab: %q", l)
	}
	m = typeText(m, "newsecret")
	m, cmd = press(m, tea.KeyEnter)
	run(m, cmd)
	if got := f.connects[len(f.connects)-1]; got != string(dev)+"/work|work|newsecret" {
		t.Fatalf("connect: %q", got)
	}

	// Подключены, без пароля, незнакома, не рядом — нового пароля нет.
	for _, name := range []string{"home", "free", "cafe", "corp"} {
		if m, _ := key(onRow(t, loaded(f, withKnown()), name), 'f'); m.field != nil {
			t.Errorf("%s: a field for a new password", name)
		}
	}
	for _, name := range []string{"home", "far"} {
		if m, _ := key(knownTab(t, f, name), 'f'); m.field != nil {
			t.Errorf("known %s: a field for a new password", name)
		}
	}
}

// Enter во время подключения — отменить: пока iwd ещё не ответил, пока
// подключается, с обеих вкладок. Своя отмена — не ошибка.
func TestCancelConnecting(t *testing.T) {
	aborted := dbus.Error{Name: iwdName + ".Aborted"}
	for _, known := range []bool{false, true} {
		for _, late := range []bool{false, true} { // iwd уже прислал «connecting»
			f := &fake{}
			at := func(m model) model { return onRow(t, m, "work") }
			press := func(m model) (model, tea.Cmd) { return key(m, '\r') }
			m := at(loaded(f, withKnown()))
			if known {
				m = knownTab(t, f, "work")
				press = func(m model) (model, tea.Cmd) { return key(m, 'c') }
			}
			m, _ = press(m) // подключение идёт — ответа ещё нет
			if late {
				mm, _ := m.Update(stateMsg{snap: connecting("work")})
				m = mm.(model)
			}
			if !strings.Contains(screenText(m), "enter cancel") && !known {
				t.Fatalf("no hint:\n%s", screenText(m))
			}
			m, cmd := press(m)
			if cmd == nil {
				t.Fatalf("known %v, late %v: enter did nothing", known, late)
			}
			m = run(m, cmd)
			if f.disconnects != 1 || len(f.connects) != 0 {
				t.Fatalf("disconnects %d, connects %v", f.disconnects, f.connects)
			}
			path := dev + "/work"
			if known {
				path = "/net/connman/iwd/work"
			}
			mm, _ := m.Update(connectMsg{path: path, saved: true, err: aborted}) // ответ на оборванное
			m = mm.(model)
			if len(m.errs) != 0 || m.working[path] != jobNone {
				t.Fatalf("known %v: %v %v", known, m.errs, m.working)
			}
		}
	}
	// Меню известной сети называет это отменой.
	m := loaded(&fake{}, connecting("work"))
	m, _ = press(m, tea.KeyRight)
	for r, ok := m.knownAt(); !ok || r.name != "work"; r, ok = m.knownAt() {
		m, _ = key(m, 'j')
	}
	m, _ = key(m, '\r')
	if it := m.menuOpen(); len(it) == 0 || it[0] != (menuItem{"c", "cancel"}) {
		t.Fatalf("menu: %v", it)
	}
}

// Выбрали другую сеть, пока подключались к первой: iwd обрывает первую, и её
// «aborted» — не ошибка. А оборвал кто-то другой — ошибка.
func TestSupersededConnect(t *testing.T) {
	aborted := dbus.Error{Name: iwdName + ".Aborted"}
	m, _ := key(onRow(t, loaded(&fake{}, withKnown()), "work"), '\r')
	m, _ = key(onRow(t, m, "free"), '\r')
	mm, _ := m.Update(connectMsg{path: dev + "/work", err: aborted})
	m = mm.(model)
	if len(m.errs) != 0 || m.working[dev+"/free"] != jobConnect {
		t.Fatalf("%v %v", m.errs, m.working)
	}
	mm, _ = m.Update(connectMsg{path: dev + "/free", err: aborted})
	if m = mm.(model); m.errs[dev+"/free"] != "aborted" {
		t.Fatalf("%v", m.errs)
	}
}

// Не отменилось — сказано, и Enter снова отменяет; отменять уже нечего — молча.
func TestCancelFails(t *testing.T) {
	m, _ := key(onRow(t, loaded(&fake{}, withKnown()), "work"), '\r')
	f := &fake{err: errFailed}
	m.w = f
	m, cmd := key(m, '\r')
	m = run(m, cmd)
	if m.errs[dev+"/work"] != "failed" || m.working[dev+"/work"] != jobConnect {
		t.Fatalf("%v %v", m.errs, m.working)
	}
	f.err = dbus.Error{Name: iwdName + ".NotConnected"}
	m, cmd = key(m, '\r')
	m = run(m, cmd)
	if len(m.errs) != 0 {
		t.Fatalf("%v", m.errs)
	}
}

// twoDevs — встроенный адаптер wlan0 и USB wlan1 с сетью office.
func twoDevs() snapshot {
	s := withKnown()
	usb := dbus.ObjectPath("/net/connman/iwd/1/40")
	s.Adapters["/net/connman/iwd/1"] = adapter{Path: "/net/connman/iwd/1", Name: "phy1", Model: "RTL8812AU", Powered: true}
	n := network{Path: usb + "/office", Device: usb, Name: "office", Type: "psk", Connected: true}
	s.Networks[n.Path] = n
	s.Ordered = append(s.Ordered, ordered{n.Path, -5000})
	s.Devices = append(s.Devices, device{Path: usb, Adapter: "/net/connman/iwd/1", Name: "wlan1", Mode: "station", Powered: true,
		Station: &station{State: "connected", Network: n.Path}})
	return s
}

// builtinOff — встроенный адаптер выключен.
func builtinOff(s snapshot) snapshot {
	a := s.Adapters[s.Devices[0].Adapter]
	a.Powered = false
	s.Adapters[a.Path] = a
	s.Devices[0].Powered, s.Devices[0].Station = false, nil
	return s
}

// Встроенный выключен, подключены через USB — окно показывает USB, а не «off».
func TestPicksUsefulAdapter(t *testing.T) {
	m := loaded(&fake{}, builtinOff(twoDevs()))
	if s := m.status(); s.device != "wlan1" || s.kind != kConnected || s.network != "office" {
		t.Fatalf("shows %q %v", s.device, s.kind)
	}
	if len(m.rows()) != 1 || m.rows()[0].dbm != -50 {
		t.Fatalf("rows: %+v", m.rows())
	}
	// Включён, но не подключён — лучше выключенного.
	s := builtinOff(twoDevs())
	s.Devices[1].Station.State = "disconnected"
	if d, _ := pickDevice(s); d.Name != "wlan1" {
		t.Fatalf("picked %s", d.Name)
	}
}

// D — меню адаптеров: цифра выбирает сразу; окно держится за выбранный, и
// выключатель действует на него.
func TestAdapterMenu(t *testing.T) {
	f := &fake{}
	m := loaded(f, twoDevs())
	if m.status().device != "wlan0" || !strings.Contains(screenText(m), "d adapter") {
		t.Fatalf("frame:\n%s", screenText(m))
	}
	m, _ = key(m, 'd')
	text := screenText(m)
	for _, want := range []string{"› 1  wlan0  ● home", "2  wlan1  ● office", "current", "RTL8812AU", "1–2 adapter"} {
		if !strings.Contains(text, want) {
			t.Fatalf("no %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "› radio") {
		t.Fatalf("two cursors:\n%s", text)
	}
	if m, _ = press(m, tea.KeyEscape); m.devs != nil || m.quit || m.status().device != "wlan0" {
		t.Fatal("esc must only close the menu")
	}
	m, _ = key(m, 'd')
	m, _ = key(m, '2')
	if m.devs != nil || m.status().device != "wlan1" || !strings.Contains(screenText(m), "wifi · wlan1") {
		t.Fatalf("not switched:\n%s", screenText(m))
	}
	// Выключаем: окно не перескакивает на другой адаптер.
	m, cmd := key(m, '\r')
	m = run(m, cmd)
	if len(f.powered) != 1 || f.powered[0] != "/net/connman/iwd/1/40" || f.powers[0] {
		t.Fatalf("power: %v %v", f.powered, f.powers)
	}
	s := twoDevs()
	s.Devices[1].Powered, s.Devices[1].Station = false, nil
	mm, _ := m.Update(stateMsg{snap: s})
	if m = mm.(model); m.status().device != "wlan1" || !m.status().off() {
		t.Fatalf("jumped to %s", m.status().device)
	}
	// Выдернули — показываем то, что осталось; меню больше нет.
	m, _ = key(m, 'd')
	mm, _ = m.Update(stateMsg{snap: withKnown()})
	if m = mm.(model); m.status().device != "wlan0" || m.devs != nil || strings.Contains(screenText(m), "d adapter") {
		t.Fatalf("after unplugging:\n%s", screenText(m))
	}
	if m, _ = key(m, 'd'); m.devs != nil {
		t.Fatal("a menu of one adapter")
	}
}

// Сетей не видно (другая вкладка) — эфир не сканируем; вернулись — сразу.
func TestScansOnlyWhenVisible(t *testing.T) {
	f := &fake{}
	m := loaded(f, withKnown())
	m, _ = press(m, tea.KeyRight)
	m, cmd := press(m, tea.KeyLeft) // тика не было — лишнего сканирования нет
	runAll(m, cmd)
	m, _ = press(m, tea.KeyRight)
	mm, cmd := m.Update(scanTickMsg{gen: m.scanGen})
	m = mm.(model)
	runAll(m, cmd)
	if f.scans != 0 {
		t.Fatalf("scanned %d times out of sight", f.scans)
	}
	m, cmd = press(m, tea.KeyLeft)
	runAll(m, cmd)
	if f.scans != 1 || m.scanGen != 1 {
		t.Fatalf("back to available: scans %d, gen %d", f.scans, m.scanGen)
	}
}
