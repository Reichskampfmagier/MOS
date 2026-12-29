package bluez

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

// Снимок: адаптер, знакомые и найденные, тип и заряд.
func TestSnapshot(t *testing.T) {
	f, c := stand(t)
	kb := f.add("AA:00:00:00:00:01", map[string]any{"Name": "Keys", "Icon": "input-keyboard", "Paired": true, "Trusted": true, "Connected": true})
	f.put(kb, ifBattery, "Percentage", byte(42))
	f.add("AA:00:00:00:00:02", map[string]any{"Alias": "AA-00-00-00-00-02"}) // без имени: Alias — это адрес
	s := until(t, c, "two devices", func(s Snapshot) bool { return len(s.Devices) == 2 && s.Devices[0].Battery == 42 })
	if s.Adapter == nil || s.Adapter.Name != "hci0" || !s.Adapter.Powered || !s.Running || !s.Hardware {
		t.Fatalf("%+v %+v", s, s.Adapter)
	}
	want := Device{Path: kb, Name: "Keys", Address: "AA:00:00:00:00:01", Kind: "keyboard", Known: true, Trusted: true, Connected: true, Battery: 42}
	if !reflect.DeepEqual(s.Devices[0], want) {
		t.Errorf("%+v", s.Devices[0])
	}
	if d := s.Devices[1]; d.Name != "" || d.Battery != -1 || d.Kind != "" {
		t.Errorf("%+v", d)
	}
}

// Службы нет — это не ошибка; запустилась — представляемся ей агентом, и
// после перезапуска — снова.
func TestServiceComesLater(t *testing.T) {
	addr := testBus(t)
	c := client(t, addr, nil)
	until(t, c, "off", func(s Snapshot) bool { return !s.Running && s.Adapter == nil })
	f := newFake(t, addr)
	until(t, c, "on", func(s Snapshot) bool { return s.Running && s.Adapter != nil })
	if f.calls() != "agent KeyboardDisplay | default" {
		t.Fatal(f.calls())
	}
	f.conn.Close()
	until(t, c, "off again", func(s Snapshot) bool { return !s.Running })
	f = newFake(t, addr)
	until(t, c, "on again", func(s Snapshot) bool { return s.Running })
	if f.calls() != "agent KeyboardDisplay | default" {
		t.Fatal(f.calls())
	}
}

// Enter — всё сразу: сопряжение, доверие, подключение. Знакомое — только
// подключение.
func TestConnect(t *testing.T) {
	f, c := stand(t)
	dev := f.add("AA:00:00:00:00:01", map[string]any{"Name": "Ears"})
	until(t, c, "agent", func(s Snapshot) bool { return s.Running })
	if err := c.Connect(Device{Path: dev}); err != nil {
		t.Fatal(err)
	}
	if got := f.calls(); !strings.HasSuffix(got, "default | pair | Trusted=true | connect") {
		t.Fatal(got)
	}
	f.fails("connect", "AlreadyConnected")
	if err := c.Connect(Device{Path: dev, Known: true, Trusted: true}); err != nil {
		t.Fatal(err)
	}
	if got := f.calls(); !strings.HasSuffix(got, "Trusted=true | connect | connect") {
		t.Fatal(got)
	}
	f.fails("pair", "AuthenticationFailed")
	if err := c.Connect(Device{Path: dev}); Describe(err) != "wrong code or refused" {
		t.Fatal(err)
	}
	if err := c.Forget(hci, dev); err != nil || !strings.HasSuffix(f.calls(), "remove") {
		t.Fatal(err, f.calls())
	}
}

func TestPowerSearchShow(t *testing.T) {
	f, c := stand(t)
	until(t, c, "agent", func(s Snapshot) bool { return s.Running })
	f.clear()
	c.Power(hci, false)
	c.Power(hci, true)
	c.Search(hci, true)
	c.Show(hci, true)
	c.Search(hci, false)
	want := "block=true | block=false | Powered=true | start | Discoverable=true | stop"
	if f.calls() != want {
		t.Fatalf("%s\nwant %s", f.calls(), want)
	}
	c.Close() // окно закрыли — компьютер снова не виден
	if f.calls() != want+" | Discoverable=false" {
		t.Fatal(f.calls())
	}
}

// Клавиатура: код на экране и сколько цифр уже набрано; подключилась — код
// снимается.
func TestKeyboardCode(t *testing.T) {
	f, c := stand(t)
	dev := f.add("AA:00:00:00:00:01", map[string]any{"Name": "Keys", "Icon": "input-keyboard"})
	until(t, c, "agent", func(s Snapshot) bool { return s.Running })
	f.onPair(func(f *fakeBluez, dev dbus.ObjectPath) error {
		f.ask("DisplayPasskey", dev, uint32(1234), uint16(0))
		return f.ask("DisplayPasskey", dev, uint32(1234), uint16(2)).Err
	})
	done := make(chan error, 1)
	go func() { done <- c.Connect(Device{Path: dev}) }()
	for i, entered := range []int{0, 2} {
		q := c.NextAsk()
		if q.Kind != AskType || q.Code != "001234" || q.Entered != entered || !q.Mine || q.Device != dev || q.N != i+1 {
			t.Fatalf("%+v", q)
		}
	}
	if q := c.NextAsk(); q.Kind != AskGone || q.N != 2 {
		t.Fatalf("%+v", q)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

// Просится незнакомое: решает человек; Cancel снимает вопрос.
func TestIncoming(t *testing.T) {
	f, c := stand(t)
	dev := f.add("AA:00:00:00:00:01", map[string]any{"Name": "Phone"})
	until(t, c, "agent", func(s Snapshot) bool { return s.Running })
	ask := func(method string, args ...any) chan error {
		ch := make(chan error, 1)
		go func() { ch <- f.ask(method, args...).Err }()
		return ch
	}
	name := func(err error) string {
		var de dbus.Error
		errors.As(err, &de)
		return de.Name
	}
	for _, ok := range []bool{true, false} {
		res := ask("RequestConfirmation", dev, uint32(42))
		q := c.NextAsk()
		if q.Kind != AskMatch || q.Code != "000042" || q.Mine {
			t.Fatalf("%+v", q)
		}
		q.Reply(ok, "")
		if err := <-res; ok != (err == nil) || !ok && name(err) != errPrefix+"Rejected" {
			t.Fatal(ok, err)
		}
	}
	res := ask("RequestAuthorization", dev)
	q := c.NextAsk()
	if q.Kind != AskAllow {
		t.Fatalf("%+v", q)
	}
	f.ask("Cancel")
	if err := <-res; name(err) != errPrefix+"Canceled" {
		t.Fatal(err)
	}
	if g := c.NextAsk(); g.Kind != AskGone || g.N != q.N {
		t.Fatalf("%+v", g)
	}
	q.Reply(true, "") // поздно — ничего не случается

	// Впустили и сопряглись — доверяем: дальше подключается само.
	pal := f.add("AA:00:00:00:00:09", map[string]any{"Name": "Pal"})
	res = ask("RequestConfirmation", pal, uint32(1))
	c.NextAsk().Reply(true, "")
	<-res
	f.put(pal, ifDevice, "Paired", true)
	until(t, c, "trusted", func(s Snapshot) bool { return s.Devices[len(s.Devices)-1].Trusted })

	// Службы (звук, ввод): незнакомому — нет, знакомому — да.
	if err := f.ask("AuthorizeService", dev, "110b").Err; name(err) != errPrefix+"Rejected" {
		t.Fatal(err)
	}
	f.put(dev, ifDevice, "Paired", true)
	if err := f.ask("AuthorizeService", dev, "110b").Err; err != nil {
		t.Fatal(err)
	}
}

// Код вводят здесь; клавиатуре — придумываем сами.
func TestPin(t *testing.T) {
	f, c := stand(t)
	old := f.add("AA:00:00:00:00:01", map[string]any{"Icon": "audio-headset"})
	kb := f.add("AA:00:00:00:00:02", map[string]any{"Icon": "input-keyboard"})
	until(t, c, "agent", func(s Snapshot) bool { return s.Running })
	type res struct {
		pin string
		err error
	}
	ask := func(dev dbus.ObjectPath) chan res {
		ch := make(chan res, 1)
		go func() {
			var r res
			r.err = f.ask("RequestPinCode", dev).Store(&r.pin)
			ch <- r
		}()
		return ch
	}
	r := ask(old)
	q := c.NextAsk()
	if q.Kind != AskEnter || q.Digits {
		t.Fatalf("%+v", q)
	}
	q.Reply(true, "0000")
	if got := <-r; got.pin != "0000" || got.err != nil {
		t.Fatalf("%+v", got)
	}
	r = ask(kb)
	q = c.NextAsk()
	if got := <-r; q.Kind != AskType || len(q.Code) != 6 || got.pin != q.Code {
		t.Fatalf("%+v %+v", q, got)
	}
}

// Агента слушается только BlueZ.
func TestStrangerOnBus(t *testing.T) {
	addr := testBus(t)
	f := newFake(t, addr)
	c := client(t, addr, f)
	until(t, c, "agent", func(s Snapshot) bool { return s.Running })
	done := make(chan error, 1)
	go func() {
		done <- busConn(t, addr).Object(string(f.agent), agentPath).Call(ifAgent+".DisplayPasskey", 0, hci, uint32(1), uint16(0)).Err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("a stranger was obeyed")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a stranger's code was shown")
	}
}

func TestDescribe(t *testing.T) {
	for want, err := range map[string]error{
		"no answer · is it on?":                       dbus.Error{Name: errPrefix + "Failed", Body: []any{"br-connection-page-timeout"}},
		"it forgot us · x forget, then connect again": dbus.Error{Name: errPrefix + "Failed", Body: []any{"br-connection-key-missing"}},
		"bluetooth is off":                            dbus.Error{Name: errPrefix + "NotReady"},
		"bluetooth service is off":                    dbus.Error{Name: ifDBus + ".Error.ServiceUnknown"},
		"something new":                               dbus.Error{Name: errPrefix + "Failed", Body: []any{"something new"}},
	} {
		if got := Describe(err); got != want {
			t.Errorf("%v: %q, want %q", err, got, want)
		}
	}
}
