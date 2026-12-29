package bluez

import (
	"crypto/rand"
	"fmt"
	"math/big"
	"sync"

	"github.com/godbus/dbus/v5"
)

// Агент сопряжения — объект org.bluez.Agent1: через него BlueZ показывает коды
// и задаёт вопросы. Решает человек в окне (NextAsk). Окна нет — нет и агента, и
// незнакомым BlueZ отказывает сам.

const (
	agentPath = dbus.ObjectPath("/org/mos/bluetooth/agent")
	ifAgent   = busName + ".Agent1"
)

// AskKind — что нужно от человека.
type AskKind int

const (
	AskType  AskKind = iota // набрать Code на самом устройстве и нажать там Enter
	AskMatch                // тот же ли Code показывает устройство
	AskAllow                // пустить ли устройство: кода нет
	AskEnter                // ввести код, который показывает устройство
	AskGone                 // прежний вопрос больше не нужен
)

// Ask — вопрос о сопряжении. На AskType отвечать не нужно.
type Ask struct {
	N       int // номер вопроса; AskGone снимает вопрос с этим номером
	Kind    AskKind
	Device  dbus.ObjectPath
	Code    string
	Entered int  // сколько цифр уже набрано на устройстве (AskType)
	Digits  bool // код — только цифры (AskEnter)
	Mine    bool // подключение начали мы, а не устройство
	reply   chan answer
}

type answer struct {
	ok   bool
	text string
}

// Reply — ответ человека; text — введённый код (AskEnter). Вопрос уже снят —
// ничего не делает.
func (a Ask) Reply(ok bool, text string) {
	if a.reply == nil {
		return
	}
	select {
	case a.reply <- answer{ok, text}:
	default:
	}
}

type agent struct {
	c    *Client
	asks chan Ask

	mu      sync.Mutex
	pairing map[dbus.ObjectPath]int  // к кому подключаемся сами
	stop    chan struct{}            // снять текущий вопрос; nil — вопроса нет
	about   dbus.ObjectPath          // о каком устройстве текущий вопрос
	n       int                      // номер последнего вопроса
	let     map[dbus.ObjectPath]bool // кого впустил человек, а сопряжение ещё не кончилось
}

// NextAsk ждёт следующий вопрос о сопряжении.
func (c *Client) NextAsk() Ask { return <-c.agent.asks }

// register называет нас агентом у BlueZ — и главным, чтобы вопросы об
// устройствах, которые просятся сами, тоже приходили сюда.
func (a *agent) register() error {
	err := a.c.call("/org/bluez", readLimit, ifAgentMgr+".RegisterAgent", agentPath, "KeyboardDisplay")
	if err != nil && !named(err, "AlreadyExists") {
		return err
	}
	return a.c.call("/org/bluez", readLimit, ifAgentMgr+".RequestDefaultAgent", agentPath)
}

// expect — подключаемся к dev сами; возвращает конец этого.
func (a *agent) expect(dev dbus.ObjectPath) func() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.pairing == nil {
		a.pairing = map[dbus.ObjectPath]int{}
	}
	a.pairing[dev]++
	return func() {
		a.mu.Lock()
		if a.pairing[dev]--; a.pairing[dev] <= 0 {
			delete(a.pairing, dev)
		}
		about := a.about
		a.mu.Unlock()
		if about == dev {
			a.drop() // код на экране больше не нужен
		}
	}
}

func (a *agent) mine(dev dbus.ObjectPath) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.pairing[dev] > 0
}

// allowed — человек впустил устройство, которое попросилось само.
func (a *agent) allowed(dev dbus.ObjectPath) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.let == nil {
		a.let = map[dbus.ObjectPath]bool{}
	}
	a.let[dev] = true
}

// welcome — сопряжённое устройство dev впустил человек: ему надо доверять, иначе
// без окна (на экране входа) оно само не подключится. Отвечает один раз.
func (a *agent) welcome(dev dbus.ObjectPath) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	ok := a.let[dev]
	delete(a.let, dev)
	return ok
}

// begin — новый вопрос q вместо прежнего: даёт ему номер.
func (a *agent) begin(q *Ask) chan struct{} {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.stop != nil {
		close(a.stop)
	}
	a.n++
	q.N, q.Mine = a.n, a.pairing[q.Device] > 0
	a.stop, a.about = make(chan struct{}), q.Device
	return a.stop
}

// drop снимает вопрос, если он есть.
func (a *agent) drop() {
	a.mu.Lock()
	had, n := a.stop != nil, a.n
	if had {
		close(a.stop)
		a.stop = nil
	}
	a.mu.Unlock()
	if had {
		go func() { a.asks <- Ask{N: n, Kind: AskGone} }()
	}
}

var (
	rejected = &dbus.Error{Name: errPrefix + "Rejected", Body: []any{"rejected"}}
	canceled = &dbus.Error{Name: errPrefix + "Canceled", Body: []any{"canceled"}}
)

// fromBluez — вызов пришёл от самого BlueZ, а не от кого-то ещё на шине.
func (a *agent) fromBluez(sender dbus.Sender) bool {
	a.c.mu.Lock()
	defer a.c.mu.Unlock()
	return a.c.owner != "" && a.c.owner == string(sender)
}

// ask задаёт вопрос и ждёт ответа.
func (a *agent) ask(sender dbus.Sender, q Ask) (string, *dbus.Error) {
	if !a.fromBluez(sender) {
		return "", rejected
	}
	q.reply = make(chan answer, 1)
	stop := a.begin(&q)
	select {
	case a.asks <- q:
	case <-stop:
		return "", canceled
	}
	select {
	case r := <-q.reply:
		a.mu.Lock()
		if a.stop == stop {
			a.stop = nil // отвечено: снимать больше нечего
		}
		a.mu.Unlock()
		if !r.ok {
			return "", rejected
		}
		a.allowed(q.Device)
		return r.text, nil
	case <-stop:
		return "", canceled
	}
}

// show показывает код, который набирают на самом устройстве.
func (a *agent) show(sender dbus.Sender, dev dbus.ObjectPath, code string, entered int) *dbus.Error {
	if !a.fromBluez(sender) {
		return rejected
	}
	a.allowed(dev) // код с нашего экрана набирает сам человек
	q := Ask{Kind: AskType, Device: dev, Code: code, Entered: entered}
	stop := a.begin(&q)
	select {
	case a.asks <- q:
	case <-stop:
	}
	return nil
}

func (a *agent) DisplayPasskey(sender dbus.Sender, dev dbus.ObjectPath, passkey uint32, entered uint16) *dbus.Error {
	return a.show(sender, dev, fmt.Sprintf("%06d", passkey), int(entered))
}

func (a *agent) DisplayPinCode(sender dbus.Sender, dev dbus.ObjectPath, pin string) *dbus.Error {
	return a.show(sender, dev, pin, 0)
}

func (a *agent) RequestConfirmation(sender dbus.Sender, dev dbus.ObjectPath, passkey uint32) *dbus.Error {
	_, err := a.ask(sender, Ask{Kind: AskMatch, Device: dev, Code: fmt.Sprintf("%06d", passkey)})
	return err
}

// RequestAuthorization — сопряжение без кода. Подключали мы сами — Enter уже
// нажали, второй раз не спрашиваем.
func (a *agent) RequestAuthorization(sender dbus.Sender, dev dbus.ObjectPath) *dbus.Error {
	if a.fromBluez(sender) && a.mine(dev) {
		return nil
	}
	_, err := a.ask(sender, Ask{Kind: AskAllow, Device: dev})
	return err
}

func (a *agent) RequestPasskey(sender dbus.Sender, dev dbus.ObjectPath) (uint32, *dbus.Error) {
	text, err := a.ask(sender, Ask{Kind: AskEnter, Device: dev, Digits: true})
	if err != nil {
		return 0, err
	}
	var n uint32
	if _, e := fmt.Sscanf(text, "%d", &n); e != nil || n > 999999 {
		return 0, rejected
	}
	return n, nil
}

// RequestPinCode — старое устройство хочет код. У клавиатуры его придумываем
// мы, а набирают на ней; у остальных он в инструкции — его вводят здесь.
func (a *agent) RequestPinCode(sender dbus.Sender, dev dbus.ObjectPath) (string, *dbus.Error) {
	if !a.fromBluez(sender) {
		return "", rejected
	}
	var icon dbus.Variant
	call(a.c.conn, busName, dev, readLimit, ifProps+".Get", ifDevice, "Icon").Store(&icon)
	if icon.Value() == "input-keyboard" {
		n, err := rand.Int(rand.Reader, big.NewInt(1000000))
		if err != nil {
			return "", rejected
		}
		pin := fmt.Sprintf("%06d", n)
		return pin, a.show(sender, dev, pin, 0)
	}
	return a.ask(sender, Ask{Kind: AskEnter, Device: dev})
}

// AuthorizeService — устройство подключается к звуку, вводу и т. п. Знакомое
// и то, что подключаем сами, пускаем; остальные — нет.
func (a *agent) AuthorizeService(sender dbus.Sender, dev dbus.ObjectPath, uuid string) *dbus.Error {
	if !a.fromBluez(sender) {
		return rejected
	}
	if a.mine(dev) {
		return nil
	}
	var paired dbus.Variant
	if call(a.c.conn, busName, dev, readLimit, ifProps+".Get", ifDevice, "Paired").Store(&paired); paired.Value() == true {
		return nil
	}
	return rejected
}

func (a *agent) Cancel(sender dbus.Sender) *dbus.Error {
	if a.fromBluez(sender) {
		a.drop()
	}
	return nil
}

func (a *agent) Release(sender dbus.Sender) *dbus.Error { return a.Cancel(sender) }
