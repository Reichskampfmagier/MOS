package wifi

import (
	"sync"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

// fakeIWD — поддельный iwd на своей шине (testBus): одна сеть cafe,
// которая уже известна со старым паролем.
type fakeIWD struct {
	conn *dbus.Conn

	mu     sync.Mutex
	router string   // какой пароль у роутера на самом деле
	stored string   // какой сохранён у iwd; "" — спросить у агента
	never  bool     // пароль не спрашивает никогда
	hang   bool     // не отвечать
	agent  string   // кто назвался агентом
	tries  []string // какие пароли пробовал
	aborts chan struct{}
}

const cafePath = dbus.ObjectPath("/net/connman/iwd/0/29/cafe")

type (
	iwdAgents  struct{ f *fakeIWD }
	iwdNetwork struct{ f *fakeIWD }
	iwdStation struct{ f *fakeIWD }
	iwdProps   struct{ f *fakeIWD }
	iwdRoot    struct{ f *fakeIWD }
)

func newIWD(t *testing.T) (*fakeIWD, *watcher) {
	t.Helper()
	addr := testBus(t)
	f := &fakeIWD{conn: busConn(t, addr), router: "newsecret", stored: "oldsecret", aborts: make(chan struct{}, 1)}
	f.conn.Export(iwdAgents{f}, "/net/connman/iwd", iwdName+".AgentManager")
	f.conn.Export(iwdNetwork{f}, cafePath, ifNetwork)
	f.conn.Export(iwdProps{f}, cafePath, "org.freedesktop.DBus.Properties")
	f.conn.Export(iwdStation{f}, dev, ifStation)
	f.conn.Export(iwdRoot{f}, "/", "org.freedesktop.DBus.ObjectManager")
	if r, err := f.conn.RequestName(iwdName, dbus.NameFlagDoNotQueue); err != nil || r != dbus.RequestNameReplyPrimaryOwner {
		t.Fatalf("name: %v %v", r, err)
	}
	conn := busConn(t, addr)
	a, err := newAgent(conn)
	if err != nil {
		t.Fatal(err)
	}
	return f, &watcher{conn: conn, agent: a, out: make(chan stateMsg, 1), kick: make(chan struct{}, 1)}
}

func (f *fakeIWD) set(change func()) { f.mu.Lock(); defer f.mu.Unlock(); change() }

func (f *fakeIWD) tried() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string{}, f.tries...)
}

// wait — завис: не отвечать, сколько ни ждут.
func (f *fakeIWD) wait() {
	f.mu.Lock()
	hang := f.hang
	f.mu.Unlock()
	if hang {
		time.Sleep(time.Minute)
	}
}

func (a iwdAgents) RegisterAgent(sender dbus.Sender, path dbus.ObjectPath) *dbus.Error {
	a.f.wait()
	a.f.set(func() { a.f.agent = string(sender) })
	return nil
}

func (p iwdProps) Get(iface, prop string) (dbus.Variant, *dbus.Error) {
	return dbus.MakeVariant("cafe"), nil
}

func (r iwdRoot) GetManagedObjects() (map[dbus.ObjectPath]map[string]map[string]dbus.Variant, *dbus.Error) {
	r.f.wait()
	return map[dbus.ObjectPath]map[string]map[string]dbus.Variant{}, nil
}

func (s iwdStation) Scan() *dbus.Error { s.f.wait(); return nil }

func (s iwdStation) Disconnect() *dbus.Error {
	s.f.aborts <- struct{}{}
	return nil
}

// Connect ведёт себя, как iwd: сначала сохранённый пароль, и только когда он
// не подошёл, в следующий раз спрашивает у агента.
func (n iwdNetwork) Connect() *dbus.Error {
	f := n.f
	f.mu.Lock()
	pass, agent, never := f.stored, f.agent, f.never
	f.mu.Unlock()
	if pass == "slow" { // долго подключается, пока не отменят
		<-f.aborts
		f.set(func() { f.tries = append(f.tries, pass) })
		return &dbus.Error{Name: iwdName + ".Failed"} // худший случай: не Aborted
	}
	if pass == "" {
		if err := f.conn.Object(agent, agentPath).Call(ifAgent+".RequestPassphrase", 0, cafePath).Store(&pass); err != nil {
			return &dbus.Error{Name: iwdName + ".Aborted"}
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.tries = append(f.tries, pass)
	if pass != f.router {
		if !never {
			f.stored = ""
		}
		return &dbus.Error{Name: iwdName + ".Failed"}
	}
	f.stored = pass
	return nil
}

// Новый пароль у сети со старым сохранённым: первый раз iwd пробует
// сохранённый, второй — спрашивает новый. Снаружи это одно подключение.
func TestConnectNewPassword(t *testing.T) {
	f, w := newIWD(t)
	if err := w.connect(cafePath, "cafe", "newsecret"); err != nil {
		t.Fatal(err)
	}
	if got := f.tried(); len(got) != 2 || got[0] != "oldsecret" || got[1] != "newsecret" {
		t.Fatalf("tried %v", got)
	}

	// Новый неверный: спросил один раз — не повторяем.
	f, w = newIWD(t)
	f.set(func() { f.stored = "" })
	if err := w.connect(cafePath, "cafe", "wrongpass"); describe(err) != "failed" {
		t.Fatalf("%v", err)
	}
	if got := f.tried(); len(got) != 1 {
		t.Fatalf("tried %v", got)
	}

	// iwd пароль так и не спросил — сказано, что делать.
	f, w = newIWD(t)
	f.set(func() { f.never = true })
	if err := w.connect(cafePath, "cafe", "newsecret"); err != errForget {
		t.Fatalf("%v", err)
	}
	if got := f.tried(); len(got) != 2 {
		t.Fatalf("tried %v", got)
	}
}

// Отменили — второй попытки нет: иначе отмена не отменяла бы.
func TestCanceledIsNotRetried(t *testing.T) {
	f, w := newIWD(t)
	f.set(func() { f.stored = "slow" })
	done := make(chan error, 1)
	go func() { done <- w.connect(cafePath, "cafe", "newsecret") }()
	time.Sleep(50 * time.Millisecond)
	if err := w.disconnect(dev); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("still connecting")
	}
	if got := f.tried(); len(got) != 1 {
		t.Fatalf("tried %v", got)
	}
}
