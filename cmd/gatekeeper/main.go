// gatekeeper — окно пароля, когда программе нужны права администратора.
//
// Агент polkit на всю сессию. Сам ничего не рисует: его запускает
// графический слой (Gatekeeper.qml), окно — там. Разговор — строками JSON:
//
//	агент → окно   {"type":"ask","id":1,"message":…,"action":…,"user":…,"left":2}
//	               {"type":"wrong","id":1,"left":1}     пароль неверный, ещё попытка
//	               {"type":"again","id":1,"notes":[…]}  дело не в пароле, не попытка
//	               {"type":"denied","id":1}             попытки кончились
//	               {"type":"done","id":1}               запрос кончился
//	окно → агент   {"type":"answer","id":1,"password":…}
//	               {"type":"cancel","id":1}
//
// Пароль идёт только через stdin, не аргументом. Номер запроса — чтобы пароль,
// набранный для одного запроса, не подтвердил следующий.
package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/user"
	"time"

	"github.com/godbus/dbus/v5"

	"mos/internal/polkit"
	"mos/internal/theme"
)

// tries — попыток на запрос. Третий неверный пароль подряд закрыл бы вход в
// систему на 10 минут (pam_faillock).
const tries = 2

// hold — сколько окно показывает, что попытки кончились (тесты подменяют).
var hold = 1500 * time.Millisecond

type toWindow struct {
	Type    string   `json:"type"`
	ID      int      `json:"id"`
	Message string   `json:"message,omitempty"`
	Action  string   `json:"action,omitempty"`
	User    string   `json:"user,omitempty"` // чей пароль, если не свой
	Left    int      `json:"left,omitempty"`
	Notes   []string `json:"notes,omitempty"`
}

type fromWindow struct {
	Type     string `json:"type"`
	ID       int    `json:"id"`
	Password string `json:"password"`
}

func main() {
	if len(os.Args) != 1 {
		fmt.Fprintln(os.Stderr, "gatekeeper is started by the MOS graphical layer")
		os.Exit(2)
	}
	if err := start(); err != nil {
		fmt.Fprintln(os.Stderr, "gatekeeper:", err)
		os.Exit(1)
	}
}

func start() error {
	conn, err := dbus.ConnectSystemBus()
	if err != nil {
		return err
	}
	defer conn.Close()
	agent, err := polkit.NewSession(conn, "/org/mos/gatekeeper/polkit")
	if err != nil {
		return err
	}
	lost, err := agent.Restarted()
	if err != nil {
		return err
	}
	if err := agent.Register(); err != nil {
		return err
	}
	me, err := user.Current()
	if err != nil {
		return err
	}
	return serve(agent.Next, lost, me.Username, os.Stdin, os.Stdout)
}

// serve ведёт запросы по одному, пока окно на связи и polkitd тот же;
// запустит заново графический слой.
func serve(next func() polkit.Request, lost <-chan struct{}, me string, in io.Reader, out io.Writer) error {
	requests := make(chan polkit.Request)
	go func() {
		for {
			requests <- next()
		}
	}()
	events, closed := make(chan fromWindow), make(chan struct{})
	go func() {
		defer close(closed)
		sc := bufio.NewScanner(in)
		for sc.Scan() {
			var e fromWindow
			if json.Unmarshal(sc.Bytes(), &e) == nil {
				events <- e
			}
		}
	}()
	enc := json.NewEncoder(out)
	id := 0
	for {
		var req polkit.Request
		select {
		case req = <-requests:
		case <-events: // запоздало: запрос уже кончился
			continue
		case <-closed:
			return nil
		case <-lost:
			return errors.New("polkit was restarted")
		}
		select {
		case <-req.Done: // программа передумала, пока запрос ждал очереди
			continue
		default:
		}
		id++
		ask := toWindow{Type: "ask", ID: id, Message: theme.Safe(req.Message), Action: theme.Safe(req.Action), Left: tries}
		if req.User != me {
			ask.User = theme.Safe(req.User)
		}
		if err := enc.Encode(ask); err != nil {
			return err
		}
		for left, open := tries, true; open; {
			say := toWindow{ID: id}
			select {
			case e := <-events:
				if e.ID != id {
					continue
				}
				if e.Type == "cancel" {
					req.Cancel()
					<-req.Done
					continue
				}
				if e.Type != "answer" || e.Password == "" {
					continue
				}
				err := req.Answer([]byte(e.Password))
				var refused polkit.Refused
				switch {
				case err == nil || errors.Is(err, polkit.ErrCanceled):
					<-req.Done
					continue
				case errors.As(err, &refused):
					say.Type = "again"
					for _, n := range refused {
						say.Notes = append(say.Notes, theme.Safe(n))
					}
				case errors.Is(err, polkit.ErrWrongPassword):
					if left--; left > 0 {
						say.Type, say.Left = "wrong", left
						break
					}
					req.Cancel()
					if err := enc.Encode(toWindow{Type: "denied", ID: id}); err != nil {
						return err
					}
					time.Sleep(hold)
					<-req.Done
					continue
				default:
					say.Type, say.Notes = "again", []string{theme.Safe(err.Error())}
				}
			case <-req.Done:
				say.Type, open = "done", false
			case <-closed:
				return nil
			case <-lost:
				return errors.New("polkit was restarted")
			}
			if err := enc.Encode(say); err != nil {
				return err
			}
		}
	}
}
