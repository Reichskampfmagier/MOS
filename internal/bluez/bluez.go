// Package bluez — Bluetooth через BlueZ. Адаптерами, поиском, сопряжением и
// подключением занимается служба bluetooth (bluetoothd), пакет читает и меняет
// её состояние по D-Bus. Описание API — doc/org.bluez.*.rst в исходниках BlueZ.
//
// Все вызовы — с FlagNoAutoStart: служба выключена — так и показываем, D-Bus не
// должен запускать её ради окна.
package bluez

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"

	"mos/internal/radio"
)

const (
	busName      = "org.bluez"
	ifAdapter    = busName + ".Adapter1"
	ifDevice     = busName + ".Device1"
	ifBattery    = busName + ".Battery1"
	ifAgentMgr   = busName + ".AgentManager1"
	errPrefix    = busName + ".Error."
	ifProps      = "org.freedesktop.DBus.Properties"
	ifDBus       = "org.freedesktop.DBus"
	ifObjManager = ifDBus + ".ObjectManager"
)

// Пределы времени (тесты подменяют).
var (
	readLimit    = 5 * time.Second
	setLimit     = 10 * time.Second
	connectLimit = 60 * time.Second  // подключиться: BlueZ сам сдаётся раньше
	pairLimit    = 120 * time.Second // сопряжение: код ещё набирают
	powerWait    = 5 * time.Second   // сколько ждать, пока адаптер поднимется после снятия блокировки
	retryAfter   = 5 * time.Second   // через сколько снова спросить службу, если она не ответила
	settle       = 150 * time.Millisecond
)

// Adapter — Bluetooth-модуль компьютера.
type Adapter struct {
	Path         dbus.ObjectPath
	Name         string // hci0
	Alias        string // под этим именем компьютер видят другие
	Powered      bool
	Discoverable bool
	Discovering  bool
	Block        radio.State
}

// Device — устройство, знакомое или найденное рядом.
type Device struct {
	Path      dbus.ObjectPath
	Name      string // "" — имени устройство не назвало
	Address   string
	Kind      string // keyboard, mouse, headphones…; "" — неизвестно
	Known     bool   // уже подключали: сопряжено
	Trusted   bool   // подключается само
	Connected bool
	Battery   int // заряд в процентах; -1 — не сообщает
}

// Snapshot — всё, что известно сейчас.
type Snapshot struct {
	Running  bool        // служба bluetooth работает
	Hardware bool        // модуль у компьютера есть, даже если служба выключена
	Block    radio.State // блокировка переключателем, даже если модуль из-за неё исчез
	Adapter  *Adapter
	Devices  []Device // устройства адаптера, по адресу
}

// State — свежий снимок или ошибка.
type State struct {
	Snap Snapshot
	Err  error
}

// ErrOff — служба не работает.
var ErrOff = errors.New("bluetooth service is off")

// Client следит за BlueZ и присылает снимок после каждого изменения.
type Client struct {
	conn  *dbus.Conn
	agent *agent
	out   chan State
	kick  chan struct{}

	block  func(on bool) error           // блокировка rfkill (тесты подменяют)
	blocks func() map[string]radio.State // и её состояние
	sw     func() (radio.State, bool)    // переключатель Bluetooth, если он есть

	mu      sync.Mutex
	owner   string          // кто сейчас org.bluez: сменился — агент у прежнего забыт
	visible dbus.ObjectPath // какой адаптер видим из-за нас; "" — никакой
}

// Watch подключается к системной шине. Служба bluetooth может и не работать.
func Watch() (*Client, error) {
	conn, err := dbus.ConnectSystemBus()
	if err != nil {
		return nil, err
	}
	c, err := newClient(conn)
	if err != nil {
		conn.Close()
		return nil, err
	}
	go radio.Watch(c.Poke)
	return c, nil
}

func newClient(conn *dbus.Conn) (*Client, error) {
	c := &Client{conn: conn, out: make(chan State, 1), kick: make(chan struct{}, 1),
		block: radio.BlockBluetooth, blocks: func() map[string]radio.State { return radio.Read("bluetooth") },
		sw: func() (radio.State, bool) { return radio.Blocked("bluetooth") }}
	c.agent = &agent{c: c, asks: make(chan Ask)}
	if err := conn.Export(c.agent, agentPath, ifAgent); err != nil {
		return nil, err
	}
	for _, m := range [][]dbus.MatchOption{
		{dbus.WithMatchSender(busName)},
		{dbus.WithMatchInterface(ifDBus), dbus.WithMatchMember("NameOwnerChanged"), dbus.WithMatchArg(0, busName)},
	} {
		if err := conn.AddMatchSignal(m...); err != nil {
			return nil, err
		}
	}
	sig := make(chan *dbus.Signal, 256)
	conn.Signal(sig)
	go func() {
		for range sig {
			c.Poke()
		}
	}()
	go c.loop()
	c.Poke()
	return c, nil
}

// Next ждёт следующий снимок.
func (c *Client) Next() State { return <-c.out }

// Poke просит перечитать снимок.
func (c *Client) Poke() {
	select {
	case c.kick <- struct{}{}:
	default: // уже попросили
	}
}

func (c *Client) loop() {
	for range c.kick {
		time.Sleep(settle) // при поиске сигналы идут пачками
		select {
		case <-c.kick:
		default:
		}
		s, err := c.fetch()
		c.out <- State{s, err}
		if err != nil {
			time.AfterFunc(retryAfter, c.Poke)
		}
	}
}

func call(conn *dbus.Conn, dest string, path dbus.ObjectPath, limit time.Duration, method string, args ...any) *dbus.Call {
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	return conn.Object(dest, path).CallWithContext(ctx, method, dbus.FlagNoAutoStart, args...)
}

func (c *Client) call(path dbus.ObjectPath, limit time.Duration, method string, args ...any) error {
	return call(c.conn, busName, path, limit, method, args...).Err
}

func (c *Client) set(path dbus.ObjectPath, iface, name string, v any) error {
	return c.call(path, setLimit, ifProps+".Set", iface, name, dbus.MakeVariant(v))
}

type props = map[string]dbus.Variant

func get[T any](p props, name string) T {
	v, _ := p[name].Value().(T)
	return v
}

// fetch читает всё дерево объектов BlueZ одним вызовом.
func (c *Client) fetch() (Snapshot, error) {
	blocks := c.blocks()
	block, found := c.sw()
	s := Snapshot{Hardware: len(blocks) > 0 || found, Block: block}
	var owner string
	if err := call(c.conn, ifDBus, "/org/freedesktop/DBus", readLimit, ifDBus+".GetNameOwner", busName).Store(&owner); err != nil {
		var de dbus.Error
		if errors.As(err, &de) && de.Name == ifDBus+".Error.NameHasNoOwner" {
			c.setOwner("")
			return s, nil
		}
		return s, err
	}
	s.Running = true
	c.setOwner(owner)
	var objs map[dbus.ObjectPath]map[string]props
	if err := call(c.conn, busName, "/", readLimit, ifObjManager+".GetManagedObjects").Store(&objs); err != nil {
		return s, err
	}
	// Модулей может быть несколько: показываем включённый, иначе первый.
	for path, ifs := range objs {
		p, ok := ifs[ifAdapter]
		if !ok {
			continue
		}
		name := string(path[strings.LastIndexByte(string(path), '/')+1:])
		a := &Adapter{Path: path, Name: name, Alias: get[string](p, "Alias"), Powered: get[bool](p, "Powered"),
			Discoverable: get[bool](p, "Discoverable"), Discovering: get[bool](p, "Discovering"), Block: blocks[name]}
		if o := s.Adapter; o == nil || a.Powered && !o.Powered || a.Powered == o.Powered && a.Path < o.Path {
			s.Adapter = a
		}
	}
	if s.Adapter == nil {
		return s, nil
	}
	s.Hardware = true
	for path, ifs := range objs {
		p, ok := ifs[ifDevice]
		if !ok || get[dbus.ObjectPath](p, "Adapter") != s.Adapter.Path {
			continue
		}
		d := Device{Path: path, Name: strings.TrimSpace(get[string](p, "Name")), Address: get[string](p, "Address"),
			Kind: kindOf(p), Known: get[bool](p, "Paired"), Trusted: get[bool](p, "Trusted"),
			Connected: get[bool](p, "Connected"), Battery: -1}
		if b, ok := ifs[ifBattery]; ok {
			if v, ok := b["Percentage"].Value().(byte); ok {
				d.Battery = min(int(v), 100)
			}
		}
		if d.Known && c.agent.welcome(path) && !d.Trusted {
			d.Trusted = c.set(path, ifDevice, "Trusted", true) == nil
		}
		s.Devices = append(s.Devices, d)
	}
	slices.SortFunc(s.Devices, func(a, b Device) int { return strings.Compare(a.Address, b.Address) })
	return s, nil
}

// setOwner — служба (пере)запустилась: представиться ей заново.
func (c *Client) setOwner(owner string) {
	c.mu.Lock()
	changed := c.owner != owner
	c.owner = owner
	if changed {
		c.visible = ""
	}
	c.mu.Unlock()
	if changed && owner != "" && c.agent.register() != nil {
		c.mu.Lock()
		c.owner = "" // не вышло — представимся при следующем чтении
		c.mu.Unlock()
		time.AfterFunc(retryAfter, c.Poke)
	}
}

// kinds — тип устройства словом по его значку (Icon) в BlueZ.
var kinds = map[string]string{
	"input-keyboard": "keyboard", "input-mouse": "mouse", "input-gaming": "gamepad", "input-tablet": "tablet",
	"audio-headset": "headset", "audio-headphones": "headphones", "audio-card": "speaker",
	"phone": "phone", "computer": "computer", "video-display": "display", "multimedia-player": "player",
	"camera-photo": "camera", "camera-video": "camera", "printer": "printer", "scanner": "scanner", "modem": "modem",
	"network-wireless": "network",
}

func kindOf(p props) string { return kinds[get[string](p, "Icon")] }

// Search начинает или кончает поиск устройств рядом.
func (c *Client) Search(adapter dbus.ObjectPath, on bool) error {
	if !on {
		err := c.call(adapter, setLimit, ifAdapter+".StopDiscovery")
		if named(err, "Failed") || named(err, "NotReady") { // и так не искали
			return nil
		}
		return err
	}
	err := c.call(adapter, setLimit, ifAdapter+".StartDiscovery")
	if named(err, "InProgress") {
		return nil
	}
	return err
}

// Show делает компьютер видимым для других или прячет его. Срок видимости не
// трогаем: BlueZ сам прячет через 3 минуты, а открытое окно продлевает. Упадёт
// окно — компьютер не останется виден навсегда.
func (c *Client) Show(adapter dbus.ObjectPath, on bool) error {
	c.mu.Lock()
	if c.visible = ""; on {
		c.visible = adapter
	}
	c.mu.Unlock()
	return c.set(adapter, ifAdapter, "Discoverable", on)
}

// Close прячет компьютер, если видимым его сделали мы. Поиск и сопряжение
// BlueZ обрывает сам, когда мы уходим с шины.
func (c *Client) Close() {
	c.mu.Lock()
	visible := c.visible
	c.mu.Unlock()
	if visible != "" {
		c.set(visible, ifAdapter, "Discoverable", false)
	}
	c.conn.Close()
}

// Power включает или выключает Bluetooth. Выключение — блокировка rfkill:
// свойство Powered перезагрузку не переживает, а блокировка переживает.
func (c *Client) Power(adapter dbus.ObjectPath, on bool) error {
	if err := c.block(!on); err != nil {
		return err
	}
	if !on || adapter == "" { // модуль ещё не вернулся: включится сам (AutoEnable)
		return nil
	}
	// Сразу после снятия блокировки модуль ещё поднимается.
	var err error
	for deadline := time.Now().Add(powerWait); ; time.Sleep(200 * time.Millisecond) {
		if err = c.set(adapter, ifAdapter, "Powered", true); err == nil || time.Now().After(deadline) {
			return err
		}
	}
}

// Connect подключает устройство d: незнакомое — сначала сопрягает, и дальше
// оно подключается само. Коды и вопросы приходят в NextAsk.
func (c *Client) Connect(d Device) error {
	defer c.agent.expect(d.Path)()
	if !d.Known {
		err := c.call(d.Path, pairLimit, ifDevice+".Pair")
		if err != nil && !named(err, "AlreadyExists") {
			if errors.Is(err, context.DeadlineExceeded) {
				c.call(d.Path, setLimit, ifDevice+".CancelPairing")
			}
			return err
		}
	}
	if !d.Trusted {
		if err := c.set(d.Path, ifDevice, "Trusted", true); err != nil {
			return err
		}
	}
	err := c.call(d.Path, connectLimit, ifDevice+".Connect")
	if named(err, "AlreadyConnected") {
		return nil
	}
	return err
}

// Cancel обрывает подключение, которое идёт.
func (c *Client) Cancel(dev dbus.ObjectPath) error {
	c.call(dev, setLimit, ifDevice+".CancelPairing") // не сопрягали — ошибка, и пусть
	return c.Disconnect(dev)
}

// Disconnect отключает устройство.
func (c *Client) Disconnect(dev dbus.ObjectPath) error {
	err := c.call(dev, setLimit, ifDevice+".Disconnect")
	if named(err, "NotConnected") {
		return nil
	}
	return err
}

// Forget забывает устройство: само оно больше не подключится.
func (c *Client) Forget(adapter, dev dbus.ObjectPath) error {
	err := c.call(adapter, setLimit, ifAdapter+".RemoveDevice", dev)
	if named(err, "DoesNotExist") {
		return nil
	}
	return err
}

// named — ошибка BlueZ org.bluez.Error.<name>.
func named(err error, name string) bool {
	var de dbus.Error
	return errors.As(err, &de) && de.Name == errPrefix+name
}

// Describe — короткая причина ошибки.
func Describe(err error) string {
	if errors.Is(err, context.DeadlineExceeded) {
		return "timeout"
	}
	var de dbus.Error
	if !errors.As(err, &de) {
		return firstLine(err.Error())
	}
	msg := ""
	if len(de.Body) > 0 {
		msg, _ = de.Body[0].(string)
	}
	switch strings.TrimPrefix(de.Name, errPrefix) {
	case ifDBus + ".Error.ServiceUnknown", ifDBus + ".Error.NameHasNoOwner":
		return ErrOff.Error()
	case ifDBus + ".Error.NoReply", ifDBus + ".Error.Timeout":
		return "bluetooth service is not responding"
	case ifDBus + ".Error.UnknownObject", "DoesNotExist":
		return "it is gone · search again"
	case "NotReady":
		return "bluetooth is off"
	case "AuthenticationFailed":
		return "wrong code or refused"
	case "AuthenticationRejected":
		return "refused"
	case "AuthenticationCanceled":
		return "canceled"
	case "AuthenticationTimeout":
		return "nobody confirmed in time"
	case "ConnectionAttemptFailed":
		return "no answer · is it in pairing mode?"
	case "InProgress":
		return "busy"
	case "Blocked":
		return "blocked"
	}
	switch {
	case strings.Contains(msg, "page-timeout"), strings.Contains(msg, "abort-by-local"), strings.Contains(msg, "Host is down"):
		return "no answer · is it on?"
	case strings.Contains(msg, "profile-unavailable"):
		return "nothing here works with it"
	case strings.Contains(msg, "key-missing"), strings.Contains(msg, "refused"):
		return "it forgot us · x forget, then connect again"
	case strings.Contains(msg, "canceled"):
		return "canceled"
	case msg != "":
		return firstLine(msg)
	}
	return strings.ToLower(de.Name[strings.LastIndexByte(de.Name, '.')+1:])
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(s, "\n")
	return s
}
