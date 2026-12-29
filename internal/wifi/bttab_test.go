package wifi

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/godbus/dbus/v5"

	"mos/internal/bluez"
	"mos/internal/polkit"
	"mos/internal/radio"
)

// fakeBT — подделка BlueZ: запоминает, что у неё просили.
type fakeBT struct {
	log []string
	err error
}

func (f *fakeBT) note(s string, a ...any) error {
	f.log = append(f.log, fmt.Sprintf(s, a...))
	return f.err
}
func (f *fakeBT) calls() string {
	s := strings.Join(f.log, " | ")
	f.log = nil
	return s
}
func (f *fakeBT) Next() bluez.State                      { select {} }
func (f *fakeBT) NextAsk() bluez.Ask                     { select {} }
func (f *fakeBT) Poke()                                  {}
func (f *fakeBT) Close()                                 { f.note("close") }
func (f *fakeBT) Power(_ dbus.ObjectPath, on bool) error { return f.note("power %v", on) }
func (f *fakeBT) Search(_ dbus.ObjectPath, on bool) error {
	return f.note("search %v", on)
}
func (f *fakeBT) Show(_ dbus.ObjectPath, on bool) error { return f.note("show %v", on) }
func (f *fakeBT) Connect(d bluez.Device) error          { return f.note("connect %s", d.Path) }
func (f *fakeBT) Cancel(d dbus.ObjectPath) error        { return f.note("cancel %s", d) }
func (f *fakeBT) Disconnect(d dbus.ObjectPath) error    { return f.note("disconnect %s", d) }
func (f *fakeBT) Forget(_, d dbus.ObjectPath) error     { return f.note("forget %s", d) }

func btSnap(devs ...bluez.Device) bluez.Snapshot {
	return bluez.Snapshot{Running: true, Hardware: true,
		Adapter: &bluez.Adapter{Path: "/hci0", Name: "hci0", Alias: "desk", Powered: true}, Devices: devs}
}

func btDev(path, name string) bluez.Device {
	return bluez.Device{Path: dbus.ObjectPath(path), Name: name, Address: "AA:" + path, Battery: -1}
}

func knownDev(path, name string) bluez.Device {
	d := btDev(path, name)
	d.Known, d.Trusted = true, true
	return d
}

// drain выполняет команду вместе со всем, что из неё следует, кроме того, что
// ждёт системы, и таймеров.
func drain(m model, cmd tea.Cmd) model {
	if cmd == nil {
		return m
	}
	ch := make(chan tea.Msg, 1)
	go func() { ch <- cmd() }()
	var msg tea.Msg
	select {
	case msg = <-ch:
	case <-time.After(30 * time.Millisecond):
		return m
	}
	if b, ok := msg.(tea.BatchMsg); ok {
		for _, c := range b {
			m = drain(m, c)
		}
		return m
	}
	switch msg.(type) {
	case btAirMsg, btAirTickMsg, btPowerMsg, btOpMsg, btEnableMsg:
		mm, next := m.Update(msg)
		return drain(mm.(model), next)
	}
	return m
}

func send(m model, msg tea.Msg) model {
	mm, cmd := m.Update(msg)
	return drain(mm.(model), cmd)
}

// btOpen — окно с открытой вкладкой bluetooth и курсором на первом устройстве.
func btOpen(t *testing.T, s bluez.Snapshot) (model, *fakeBT, *fake) {
	t.Helper()
	w, f := &fake{}, &fakeBT{}
	m := newModel(w)
	m.bt, m.tab = newBTData(f), tabBT
	m = send(m, stateMsg{snap: snap("connected")})
	m = send(m, btStateMsg{Snap: s})
	if len(s.Devices) > 0 {
		m = tap(m, tea.KeyDown)
	}
	return m, f, w
}

func tap(m model, k rune) model {
	text := ""
	if k < 128 && k > ' ' {
		text = string(k)
	}
	return send(m, tea.KeyPressMsg{Code: k, Text: text})
}

func btText(m model) string {
	m.width, m.height = 100, 40
	return ansi.Strip(m.View().Content)
}

func has(t *testing.T, m model, want ...string) {
	t.Helper()
	for _, w := range want {
		if s := btText(m); !strings.Contains(s, w) {
			t.Errorf("no %q in\n%s", w, s)
		}
	}
}

func hasNot(t *testing.T, m model, no ...string) {
	t.Helper()
	for _, w := range no {
		if s := btText(m); strings.Contains(s, w) {
			t.Errorf("unexpected %q in\n%s", w, s)
		}
	}
}

// Открыли вкладку — ищем и видны; ушли — нет; у окна без Bluetooth вкладки нет.
func TestBTAir(t *testing.T) {
	w, f := &fake{}, &fakeBT{}
	m := newModel(w)
	m.bt = newBTData(f)
	m = send(m, stateMsg{snap: snap("connected")})
	m = send(m, btStateMsg{Snap: btSnap()})
	if got := f.calls(); got != "" {
		t.Fatalf("on another tab: %s", got)
	}
	m = tap(m, tea.KeyLeft) // по кругу — на последнюю вкладку
	if got := f.calls(); m.tab != tabBT || got != "search true | show true" {
		t.Fatalf("tab %d: %s", m.tab, got)
	}
	// BlueZ спрятал компьютер по сроку — показываемся снова, но не чаще airRetry.
	m = send(m, btStateMsg{Snap: btSnap()})
	if got := f.calls(); got != "" {
		t.Fatalf("too soon: %s", got)
	}
	m.bt.airAt = time.Now().Add(-airRetry)
	m = send(m, btStateMsg{Snap: btSnap()})
	if got := f.calls(); got != "search true | show true" {
		t.Fatalf("again: %s", got)
	}
	m = tap(m, tea.KeyLeft)
	if got := f.calls(); got != "search false | show false" {
		t.Fatalf("left: %s", got)
	}
	m.Finish()
	if got := f.calls(); got != "close" {
		t.Fatalf("closed: %s", got)
	}
	if n := newModel(w); len(n.tabs()) != 3 {
		t.Errorf("tabs without bluetooth: %v", n.tabs())
	}
}

// Знакомые — сверху, подключённые первыми; ниже — найденные; безымянные — за
// одной строкой, Enter раскрывает.
func TestBTList(t *testing.T) {
	ears := knownDev("/ears", "Ears")
	ears.Kind = "headphones"
	keys := knownDev("/keys", "Keys")
	keys.Kind, keys.Connected, keys.Battery = "keyboard", true, 80
	m, _, _ := btOpen(t, btSnap(btDev("/1", ""), btDev("/sp", "Speaker"), ears, keys, btDev("/2", "")))
	want := []string{" Keys", " Ears", "  nearby:", " Speaker", " 2 unnamed"}
	at := 0
	s := btText(m)
	for _, w := range want {
		i := strings.Index(s[at:], "\n"+w)
		if i < 0 {
			t.Fatalf("no %q in order in\n%s", w, s)
		}
		at += i + 1
	}
	has(t, m, "● connected", "keyboard", "80%", "headphones", "bluetooth · hci0", "connected:   Keys", "3 devices")
	hasNot(t, m, "AA:/1", "link speed")
	for range 3 {
		m = tap(m, tea.KeyDown)
	}
	m = tap(m, tea.KeyEnter)
	has(t, m, "AA:/1", "AA:/2")
	m = tap(m, tea.KeyEnter)
	hasNot(t, m, "AA:/1")
}

// Enter подключает, ещё раз — отменяет, у подключённого — отключает; X и Enter
// — забыть, повторное X ничего не меняет.
func TestBTActions(t *testing.T) {
	m, f, _ := btOpen(t, btSnap(btDev("/sp", "Speaker")))
	f.calls()
	m = tap(m, tea.KeyEnter)
	if got := f.calls(); got != "connect /sp" {
		t.Fatal(got)
	}
	mm, _ := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter}) // подключается…
	m = mm.(model)
	has(t, m, "connecting…", "enter cancel")
	m = tap(m, tea.KeyEnter)
	if got := f.calls(); got != "cancel /sp" {
		t.Fatal(got)
	}
	m = send(m, btOpMsg{"/sp", btConnect, errors.New("canceled")})
	hasNot(t, m, "! canceled", "connecting…")

	d := knownDev("/sp", "Speaker")
	d.Connected = true
	m = send(m, btStateMsg{Snap: btSnap(d)})
	m = tap(m, tea.KeyEnter)
	if got := f.calls(); got != "disconnect /sp" {
		t.Fatal(got)
	}
	m = tap(m, 'x')
	has(t, m, "forget?")
	m = tap(m, 'x')
	m = tap(m, tea.KeyDown) // другая клавиша снимает вопрос
	m = tap(m, tea.KeyEnter)
	if got := f.calls(); got != "disconnect /sp" {
		t.Fatal(got)
	}
	m = tap(m, 'x')
	m = tap(m, tea.KeyEnter)
	if got := f.calls(); got != "forget /sp" {
		t.Fatal(got)
	}
	f.err = errors.New("no answer")
	m = send(m, btStateMsg{Snap: btSnap(btDev("/sp", "Speaker"))})
	m = tap(m, tea.KeyEnter)
	has(t, m, "! no answer")
}

// Радио: выключить, включить; аппаратная блокировка — ничего.
func TestBTRadio(t *testing.T) {
	m, f, _ := btOpen(t, btSnap())
	f.calls()
	m = tap(m, tea.KeyEnter)
	if got := f.calls(); got != "power false" {
		t.Fatal(got)
	}
	s := btSnap()
	s.Adapter.Powered, s.Adapter.Block = false, radio.State{Soft: true}
	m = send(m, btStateMsg{Snap: s})
	has(t, m, "× off", "radio is off")
	m = tap(m, tea.KeyEnter)
	if got := f.calls(); got != "power true" {
		t.Fatal(got)
	}
	s.Adapter.Block.Hard = true
	m = send(m, btStateMsg{Snap: s})
	m = tap(m, tea.KeyEnter)
	if got := f.calls(); got != "" {
		t.Fatal(got)
	}
	has(t, m, "blocked by hardware switch")
	m = send(m, btStateMsg{Snap: bluez.Snapshot{Running: true}})
	has(t, m, "no bluetooth adapter")
}

// Службы нет: Enter включает её с паролем системы, потом — и сам модуль.
func TestBTService(t *testing.T) {
	m, f, w := btOpen(t, bluez.Snapshot{Hardware: true})
	has(t, m, "bluetooth service is off", "enter turn on")
	mm, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = mm.(model)
	req := authRequest{User: "alice", Reply: make(chan []byte, 1), Result: make(chan error, 1), Done: make(chan struct{})}
	m = send(m, authRequestMsg{req})
	has(t, m, "turn on bluetooth service · password for alice")
	m = typeText(m, "qwerty")
	req.Result <- polkit.ErrWrongPassword
	mm, c := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = run(mm.(model), c)
	has(t, m, "! wrong password")
	m = drain(m, cmd)
	if w.btEnables != 1 {
		t.Fatal(w.btEnables)
	}
	s := btSnap()
	s.Adapter.Powered = false
	m = send(m, btStateMsg{Snap: s})
	if got := f.calls(); got != "power true" {
		t.Fatal(got)
	}
	has(t, m, "× off")
}

// Коды и вопросы. Незваный вопрос первую секунду клавиш не слушает, а вне
// вкладки получает отказ.
func TestBTPairing(t *testing.T) {
	kb := btDev("/keys", "Keys")
	kb.Kind = "keyboard"
	m, f, _ := btOpen(t, btSnap(kb))
	f.calls()
	m = send(m, btAskMsg{N: 1, Kind: bluez.AskType, Device: "/keys", Code: "123456", Entered: 2, Mine: true})
	has(t, m, "Keys · keyboard", "type it on the device and press Enter", "2 of 6 typed", "▀█  ▀▀█ ▀▀█ █ █ █▀▀ █▀▀")
	m = send(m, btStateMsg{Snap: btSnap(kb)}) // снимки приходят и во время сопряжения
	m = send(m, btAskMsg{N: 1, Kind: bluez.AskGone})
	hasNot(t, m, "type it on")
	if m.cursor != 0 { // не на radio: следующий Enter выключил бы Bluetooth
		t.Fatalf("cursor %d after pairing", m.cursor)
	}
	m = send(m, btAskMsg{N: 2, Kind: bluez.AskType, Device: "/keys", Code: "123456", Mine: true})
	m = send(m, btAskMsg{N: 1, Kind: bluez.AskGone}) // про прежний вопрос
	has(t, m, "type it on")
	m = tap(m, tea.KeyEscape)
	if got := f.calls(); got != "cancel /keys" {
		t.Fatal(got)
	}

	m = send(m, btAskMsg{N: 3, Kind: bluez.AskMatch, Device: "/x", Code: "000042"})
	has(t, m, "wants to connect", "same code?")
	m = tap(m, tea.KeyEnter)
	has(t, m, "same code?") // слишком рано
	m.bt.picked = time.Now().Add(-guard)
	m = tap(m, tea.KeyEnter)
	hasNot(t, m, "same code?")
	m = send(m, btAskMsg{N: 3, Kind: bluez.AskMatch, Device: "/keys", Code: "000042", Mine: true})
	m = tap(m, tea.KeyEnter) // Enter предназначался строке списка
	has(t, m, "same code?")
	m = send(m, btAskMsg{N: 3, Kind: bluez.AskGone})

	m = send(m, btAskMsg{N: 4, Kind: bluez.AskEnter, Device: "/keys", Digits: true, Mine: true})
	m = typeText(m, "12a34567")
	has(t, m, "its code  123456", "! ")
	m = tap(m, tea.KeyEscape)
	hasNot(t, m, "its code")

	m = tap(m, tea.KeyLeft)
	m = send(m, btAskMsg{N: 5, Kind: bluez.AskAllow, Device: "/x"})
	if m.bt.query != nil {
		t.Fatal("a stranger was asked about outside the tab")
	}
}

// Команда bluetooth при открытом окне переключает вкладку; посреди ввода — нет.
func TestBTShowTab(t *testing.T) {
	m, _, _ := btOpen(t, btSnap())
	m = tap(m, tea.KeyRight)
	if m.tab != tabAvailable {
		t.Fatal(m.tab)
	}
	m = send(m, ShowBluetooth())
	if m.tab != tabBT {
		t.Fatal(m.tab)
	}
	m = tap(m, tea.KeyRight)
	m = tap(m, 'a')
	if m = send(m, ShowBluetooth()); m.tab != tabAvailable {
		t.Fatal("switched in the middle of typing")
	}
}

// Каждый экран вкладки помещается в окно и заполняет его ровно.
func TestBTWindowFits(t *testing.T) {
	ww, wh := windowSize(t)
	var many []bluez.Device
	for i := range 40 {
		many = append(many, knownDev(fmt.Sprint("/k", i), strings.Repeat("name", 9)), btDev(fmt.Sprint("/n", i), "x"))
	}
	m, _, _ := btOpen(t, btSnap(many...))
	m.window = true
	for name, m := range map[string]model{
		"list": m,
		"code": send(m, btAskMsg{N: 1, Kind: bluez.AskType, Device: "/k1", Code: "123456", Entered: 1, Mine: true}),
	} {
		for _, size := range [][2]int{{ww, wh}, {60, 14}, {40, 10}} {
			m := send(m, tea.WindowSizeMsg{Width: size[0], Height: size[1]})
			lines := strings.Split(m.View().Content, "\n")
			if len(lines) != size[1] {
				t.Errorf("%s %v: %d rows", name, size, len(lines))
			}
			for _, l := range lines {
				if w := ansi.StringWidth(l); w != size[0] {
					t.Errorf("%s %v: %d wide: %q", name, size, w, ansi.Strip(l))
				}
			}
		}
	}
}

// Неудача у подключённого устройства не пропадает со следующим снимком.
func TestBTErrorStays(t *testing.T) {
	d := knownDev("/sp", "Speaker")
	d.Connected = true
	m, f, _ := btOpen(t, btSnap(d))
	f.err = errors.New("busy")
	m = tap(m, tea.KeyEnter)
	m = send(m, btStateMsg{Snap: btSnap(d)})
	has(t, m, "! busy")
}

// Поиск не начался — пробуем снова сами.
func TestBTSearchRetry(t *testing.T) {
	m, f, _ := btOpen(t, btSnap())
	f.calls()
	f.err = errors.New("busy")
	mm, cmd := m.Update(btAirMsg{true, f.err})
	m = mm.(model)
	if has(t, m, "search: busy"); cmd == nil {
		t.Fatal("no retry")
	}
	f.err, m.bt.airAt = nil, time.Now().Add(-airRetry)
	m = send(m, btAirTickMsg{})
	if got := f.calls(); got != "search true | show true" {
		t.Fatal(got)
	}
	hasNot(t, m, "search: busy")
}

// Блокировка убрала модуль целиком — включить его всё равно можно.
func TestBTAdapterGoneWithBlock(t *testing.T) {
	m, f, _ := btOpen(t, bluez.Snapshot{Running: true, Hardware: true, Block: radio.State{Soft: true}})
	has(t, m, "× off")
	m = tap(m, tea.KeyEnter)
	if got := f.calls(); got != "power true" {
		t.Fatal(got)
	}
}

// Пароль системы спросили, когда ушли на другую вкладку: поле должно быть видно.
func TestBTAuthVisible(t *testing.T) {
	m, _, _ := btOpen(t, bluez.Snapshot{Hardware: true})
	mm, _ := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = tap(mm.(model), tea.KeyRight)
	m = send(m, authRequestMsg{authRequest{User: "alice", Done: make(chan struct{})}})
	has(t, m, "password for alice")
}
