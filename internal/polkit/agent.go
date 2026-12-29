// Package polkit — пароль системы внутри интерфейса утилиты MOS.
package polkit

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/user"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
)

// Утилита сама становится агентом polkit (как pkttyagent --process) —
// только для своего процесса, на время одного действия (With). pkexec
// запускается в фоне без своего текстового агента (--disable-internal-agent),
// вызовы D-Bus — с разрешением спросить пароль; polkitd просит пароль у
// нашего агента, модель показывает поле у строки, а проверяет пароль
// штатный помощник polkit —
// polkit-agent-helper-1 через сокет /run/polkit/agent-helper.socket (src/
// polkitagent/polkitagentsession.c): он сам говорит с PAM и сам отвечает
// polkitd. Наш код с правами root не работает и пароль не проверяет.
//
// Пароль системы: живёт в памяти, пока его отправляют помощнику, потом
// затирается; агент отвечает только polkitd и только на действия, которые
// утилита назвала (New).

const (
	polkitName     = "org.freedesktop.PolicyKit1"
	authorityPath  = "/org/freedesktop/PolicyKit1/Authority"
	ifAuthority    = polkitName + ".Authority"
	ifAuthAgent    = polkitName + ".AuthenticationAgent"
	polkitCanceled = polkitName + ".Error.Cancelled"
)

// ErrWrongPassword — пароль не подошёл.
var ErrWrongPassword = errors.New("wrong password")

// ErrCanceled — запрос закрыт раньше ответа: polkitd передумал или агент
// остановлен (Stop).
var ErrCanceled = errors.New("canceled")

// ErrNoAnswer — polkitd не ответил вовремя.
var ErrNoAnswer = errors.New("polkit is not responding")

// HelperSocket — сокет штатного помощника polkit (тесты подменяют).
var HelperSocket = "/run/polkit/agent-helper.socket"

// Request — polkitd просит пароль системы. Модель отвечает в Reply
// (nil — отмена) и узнаёт итог попытки из Result; Done закрывается, когда
// запрос кончился — принят, отменён или polkitd передумал. Проще —
// методами Answer и Cancel: они не ждут запроса, которого уже нет.
type Request struct {
	User    string
	Message string
	Action  string // код действия, например org.freedesktop.policykit.exec
	Reply   chan []byte
	Result  chan error
	Done    chan struct{}
}

// Answer отвечает паролем и ждёт итога попытки. Запрос уже кончился —
// ErrCanceled; пароль затирается в любом случае.
func (r Request) Answer(pass []byte) error {
	select {
	case r.Reply <- pass: // агент затрёт пароль после проверки
	case <-r.Done:
		clear(pass)
		return ErrCanceled
	}
	select {
	case err := <-r.Result:
		return err
	case <-r.Done:
	}
	select { // итог мог прийти в тот же миг, что и конец запроса
	case err := <-r.Result:
		return err
	default:
		return ErrCanceled
	}
}

// Cancel — отказ: пароля не будет.
func (r Request) Cancel() {
	select {
	case r.Reply <- nil:
	case <-r.Done:
	}
}

// Identity — кто может подтвердить (unix-user или unix-group).
type Identity struct {
	Kind    string
	Details map[string]dbus.Variant
}

// Agent — агент polkit на подключении утилиты к системной шине.
type Agent struct {
	conn     *dbus.Conn
	path     dbus.ObjectPath
	actions  map[string]bool // на какие действия отвечать
	session  bool            // агент всей сессии (NewSession): на любые
	requests chan Request    // → модель

	mu       sync.Mutex
	canceled map[string]chan struct{} // cookie → отмена от polkitd

	stop     chan struct{} // агент остановлен (Stop)
	stopOnce sync.Once

	busy sync.Mutex // агент регистрируется на одно действие за раз
}

// New — агент на подключении conn к системной шине: объект path (у каждой
// утилиты свой), отвечает только на действия actions.
func New(conn *dbus.Conn, path dbus.ObjectPath, actions ...string) (*Agent, error) {
	a := &Agent{conn: conn, path: path, actions: map[string]bool{},
		requests: make(chan Request), canceled: map[string]chan struct{}{}, stop: make(chan struct{})}
	for _, x := range actions {
		a.actions[x] = true
	}
	return a, conn.Export(a, path, ifAuthAgent)
}

// Next ждёт следующий запрос пароля системы.
func (a *Agent) Next() Request { return <-a.requests }

// Stop — утилита закрывается: отвечать больше некому. Все запросы, что
// ждут пароля, и все новые получают отказ — действие (With) кончается само.
func (a *Agent) Stop() { a.stopOnce.Do(func() { close(a.stop) }) }

// Subject — наш процесс как субъект polkit: pid и время старта (из
// /proc/self/stat, поле 22 — так его считает и polkitd).
func Subject() (any, error) {
	b, err := os.ReadFile("/proc/self/stat")
	if err != nil {
		return nil, err
	}
	i := bytes.LastIndexByte(b, ')') // имя процесса может содержать пробелы
	f := strings.Fields(string(b[i+1:]))
	if len(f) < 20 {
		return nil, errors.New("bad /proc/self/stat")
	}
	start, err := strconv.ParseUint(f[19], 10, 64) // поле 22 считая с 1; после «)» — с 3
	if err != nil {
		return nil, err
	}
	return struct {
		Kind    string
		Details map[string]dbus.Variant
	}{"unix-process", map[string]dbus.Variant{
		"pid":        dbus.MakeVariant(uint32(os.Getpid())),
		"start-time": dbus.MakeVariant(start),
		"uid":        dbus.MakeVariant(int32(os.Getuid())),
	}}, nil
}

// With — агент зарегистрирован на время run. Второе действие с паролем
// ждёт, пока закончится первое.
func (a *Agent) With(run func() error) error {
	a.busy.Lock()
	defer a.busy.Unlock()
	subj, err := Subject()
	if err != nil {
		return err
	}
	if err := a.call(polkitName, authorityPath, ifAuthority+".RegisterAuthenticationAgent", subj, "en_US.UTF-8", string(a.path)).Err; err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return ErrNoAnswer
		}
		return fmt.Errorf("polkit agent: %w", err)
	}
	defer a.call(polkitName, authorityPath, ifAuthority+".UnregisterAuthenticationAgent", subj, string(a.path))
	return run()
}

// CallLimit — сколько ждать ответа polkitd и шины (тесты подменяют):
// зависший polkitd не должен держать действие вечно.
var CallLimit = 5 * time.Second

// call — вызов D-Bus не дольше CallLimit.
func (a *Agent) call(dest string, path dbus.ObjectPath, method string, args ...any) *dbus.Call {
	ctx, cancel := context.WithTimeout(context.Background(), CallLimit)
	defer cancel()
	return a.conn.Object(dest, path).CallWithContext(ctx, method, 0, args...)
}

// fromPolkit — вызов пришёл от самого polkitd.
func (a *Agent) fromPolkit(sender dbus.Sender) bool {
	var owner string
	err := a.call("org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus.GetNameOwner", polkitName).Store(&owner)
	return err == nil && owner != "" && owner == string(sender)
}

var authCanceled = &dbus.Error{Name: polkitCanceled, Body: []any{"canceled"}}

// BeginAuthentication — polkitd просит подтвердить действие паролем.
// Отвечаем, когда пароль принят или попытку отменили.
func (a *Agent) BeginAuthentication(sender dbus.Sender, action, message, icon string,
	details map[string]string, cookie string, ids []Identity) *dbus.Error {
	if !a.fromPolkit(sender) || !a.session && !a.actions[action] {
		return authCanceled
	}
	name, ok := PickUser(ids)
	if !ok {
		return authCanceled
	}
	stop := make(chan struct{})
	a.mu.Lock()
	a.canceled[cookie] = stop
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		delete(a.canceled, cookie)
		a.mu.Unlock()
	}()

	req := Request{User: name, Message: message, Action: action, Reply: make(chan []byte), Result: make(chan error, 1), Done: make(chan struct{})}
	defer close(req.Done)
	var limit <-chan time.Time
	if !a.session { // у агента сессии запросы ждут в очереди сколько нужно
		limit = time.After(5 * time.Second)
	}
	select {
	case a.requests <- req:
	case <-stop:
		return authCanceled
	case <-a.stop:
		return authCanceled
	case <-limit: // модель не слушает — значит, не ждёт
		return authCanceled
	}
	for {
		select {
		case <-stop:
			return authCanceled
		case <-a.stop:
			return authCanceled
		case pass := <-req.Reply:
			if pass == nil {
				return authCanceled
			}
			said, err := check(name, cookie, pass)
			clear(pass)
			if a.session && err == ErrWrongPassword && len(said) > 0 {
				err = Refused(said)
			}
			req.Result <- err
			if err == nil {
				return nil
			}
		}
	}
}

// CancelAuthentication — polkitd передумал (pkexec завершился и т. п.).
func (a *Agent) CancelAuthentication(sender dbus.Sender, cookie string) *dbus.Error {
	if !a.fromPolkit(sender) {
		return authCanceled
	}
	a.mu.Lock()
	if stop, ok := a.canceled[cookie]; ok {
		close(stop)
		delete(a.canceled, cookie)
	}
	a.mu.Unlock()
	return nil
}

// PickUser — чьим паролем подтверждать: свой, если мы среди тех, кто
// может (наш пользователь или его группа, например wheel); иначе первый
// из предложенных пользователей.
func PickUser(ids []Identity) (string, bool) {
	me, err := user.Current()
	if err != nil {
		return "", false
	}
	groups, _ := me.GroupIds()
	mine := map[string]bool{}
	for _, g := range groups {
		mine[g] = true
	}
	first := ""
	for _, id := range ids {
		switch id.Kind {
		case "unix-user":
			uid, _ := id.Details["uid"].Value().(uint32)
			if strconv.FormatUint(uint64(uid), 10) == me.Uid {
				return me.Username, true
			}
			if u, err := user.LookupId(strconv.FormatUint(uint64(uid), 10)); err == nil && first == "" {
				first = u.Username
			}
		case "unix-group":
			gid, _ := id.Details["gid"].Value().(uint32)
			if mine[strconv.FormatUint(uint64(gid), 10)] {
				return me.Username, true
			}
		}
	}
	return first, first != ""
}

// CheckPassword — проверка пароля штатным помощником polkit через сокет:
// имя, cookie, на запрос пароля — пароль; ответ SUCCESS или FAILURE.
// Помощник сам сообщает итог polkitd.
func CheckPassword(name, cookie string, pass []byte) error {
	_, err := check(name, cookie, pass)
	return err
}

// check — CheckPassword и то, что при этом сказал PAM: «вход заблокирован» и т. п.
func check(name, cookie string, pass []byte) (said []string, err error) {
	c, err := net.DialTimeout("unix", HelperSocket, 5*time.Second)
	if err != nil {
		return nil, fmt.Errorf("polkit helper: %w", err)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(30 * time.Second))
	if _, err := c.Write([]byte(name + "\n" + cookie + "\n")); err != nil {
		return nil, err
	}
	sent := false
	sc := bufio.NewScanner(c)
	for sc.Scan() {
		l := sc.Text()
		switch {
		case strings.HasPrefix(l, "PAM_PROMPT_ECHO_OFF "):
			if sent {
				return said, ErrWrongPassword // спрашивает ещё раз — первый не подошёл
			}
			sent = true
			buf := make([]byte, 0, len(pass)+1) // место сразу: копия пароля одна, и она затирается
			buf = append(append(buf, pass...), '\n')
			_, err := c.Write(buf)
			clear(buf)
			if err != nil {
				return said, err
			}
		case strings.HasPrefix(l, "PAM_PROMPT_ECHO_ON "):
			return said, errors.New("unexpected prompt") // имя уже передали — больше спрашивать нечего
		case l == "SUCCESS":
			return said, nil
		case l == "FAILURE":
			return said, ErrWrongPassword
		}
		// PAM_ERROR_MSG и PAM_TEXT_INFO — только запоминаем, итог всё равно придёт.
		for _, kind := range []string{"PAM_ERROR_MSG ", "PAM_TEXT_INFO "} {
			if text, ok := strings.CutPrefix(l, kind); ok && strings.TrimSpace(text) != "" {
				said = append(said, strings.TrimSpace(text))
			}
		}
	}
	if err := sc.Err(); err != nil {
		return said, err
	}
	return said, errors.New("polkit helper closed")
}
