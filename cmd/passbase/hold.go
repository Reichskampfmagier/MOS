package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"mos/internal/sdnotify"
	"mos/internal/wl"
)

// Карман держит свой процесс — служба пользователя mos-passbase (passbase
// --hold): окно и круг живут секунды, а карман — 15 минут, и буфер обмена
// отдаёт тот, кто его занял. Запускает её окно, когда кладёт строку; кончается
// она сама, когда карман пуст и буфер не наш, или вместе с сеансом. Говорят с
// ней через сокет, доступный только пользователю: строка JSON туда, строка
// обратно.

// Unit — служба.
const Unit = "mos-passbase.service"

// startWait — столько только что запущенная служба ждёт первой просьбы.
const startWait = 10 * time.Second

// request — просьба к карману.
type request struct {
	Do  string `json:"do"` // put, pick, show, clear
	Row *entry `json:"row,omitempty"`
	ID  string `json:"id,omitempty"`
	N   int    `json:"n,omitempty"`
}

type answer struct {
	Held held   `json:"held"`
	Err  string `json:"error,omitempty"`
}

func socketPath() (string, error) {
	dir := os.Getenv("XDG_RUNTIME_DIR")
	if dir == "" {
		return "", errors.New("XDG_RUNTIME_DIR not set")
	}
	return filepath.Join(dir, "mos-passbase.sock"), nil
}

// hold — работа службы.
func hold() error {
	path, err := socketPath()
	if err != nil {
		return err
	}
	if c, err := net.Dial("unix", path); err == nil {
		c.Close()
		return errors.New("already running")
	}
	clip, err := wl.OpenClip()
	if err != nil {
		return err
	}
	defer clip.Close()
	os.Remove(path) // остался от упавшей
	l, err := listen(path)
	if err != nil {
		return err
	}
	defer l.Close()
	sdnotify.Send("READY=1")
	p := newPocket(clip)
	wake := make(chan struct{}, 1)
	p.woke = func() {
		select {
		case wake <- struct{}{}:
		default:
		}
	}
	go accept(p, l)
	live(p, wake, clip.Done())
	return nil
}

// listen — сокет, доступный только пользователю.
func listen(path string) (net.Listener, error) {
	defer unix.Umask(unix.Umask(0o177))
	return net.Listen("unix", path)
}

func accept(p *pocket, l net.Listener) {
	for {
		c, err := l.Accept()
		if err != nil {
			return
		}
		go talk(p, c)
	}
}

// live — пока есть что держать. Сроки — раз в секунду: таймер стоял бы, пока
// компьютер спит.
func live(p *pocket, wake, gone <-chan struct{}) {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	start := time.Now()
	for busy := false; ; {
		select {
		case <-gone: // сеанс кончился
			return
		case <-wake:
			busy = true
		case <-t.C:
			busy = busy || time.Since(start) > startWait
		}
		if busy && p.finish() {
			return
		}
		if p.waiting() {
			t.Reset(time.Second)
		} else if busy { // только отдаём прежний буфер: разбудит Lost
			t.Stop()
		}
	}
}

// waiting — идёт какой-то срок.
func (p *pocket) waiting() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.row != nil || p.paste != nil
}

func talk(p *pocket, c net.Conn) {
	defer c.Close()
	c.SetDeadline(time.Now().Add(5 * time.Second))
	var r request
	if json.NewDecoder(bufio.NewReader(c)).Decode(&r) != nil {
		return
	}
	if a := p.answer(r); a.Err != errOver.Error() { // выходим — без ответа: спросят у следующей
		json.NewEncoder(c).Encode(a)
	}
}

func (p *pocket) answer(r request) (a answer) {
	var err error
	switch {
	case r.Do == "put" && r.Row != nil:
		a.Held, err = p.put(*r.Row)
	case r.Do == "pick":
		err = p.pick(r.ID, r.N)
	case r.Do == "clear":
		p.clear()
	case r.Do == "show":
		a.Held = p.held()
	default:
		err = errors.New("unknown request")
	}
	if err != nil {
		a.Err = err.Error()
	}
	return a
}

var (
	errNoHold = errors.New("not running") // службы нет — карман пуст
	startUnit = func() error {
		out, err := exec.Command("systemctl", "--user", "start", Unit).CombinedOutput()
		if s := strings.TrimSpace(string(out)); err != nil && s != "" {
			return errors.New(s)
		}
		return err
	}
)

// ask — спросить службу, которая уже работает.
func ask(r request) (held, error) {
	path, err := socketPath()
	if err != nil {
		return held{}, err
	}
	c, err := net.Dial("unix", path)
	if err != nil {
		return held{}, errNoHold
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(5 * time.Second))
	var a answer
	if json.NewEncoder(c).Encode(r) != nil || json.NewDecoder(c).Decode(&a) != nil {
		return held{}, errNoHold // как раз выходила
	}
	if a.Err != "" {
		return a.Held, errors.New(a.Err)
	}
	return a.Held, nil
}

// putRow кладёт строку в карман и, если надо, запускает службу.
func putRow(e entry) error {
	for range 3 {
		if _, err := ask(request{Do: "put", Row: &e}); !errors.Is(err, errNoHold) {
			return err
		}
		if err := startUnit(); err != nil {
			return err
		}
	}
	return errNoHold
}

// showHeld — что в кармане.
func showHeld() (held, error) { return emptyOK(ask(request{Do: "show"})) }

// clearPocket — опустошить карман.
func clearPocket() error {
	_, err := emptyOK(ask(request{Do: "clear"}))
	return err
}

func emptyOK(h held, err error) (held, error) {
	if errors.Is(err, errNoHold) {
		return held{}, nil
	}
	return h, err
}
