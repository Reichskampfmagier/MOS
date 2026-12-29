package main

import (
	"bufio"
	"encoding/json"
	"io"
	"slices"
	"testing"
	"time"

	"mos/internal/polkit"
)

// window — окно с другой стороны труб и запросы, которые «шлёт polkitd».
type window struct {
	t    *testing.T
	in   *io.PipeWriter
	out  *bufio.Scanner
	reqs chan polkit.Request
	lost chan struct{}
	end  chan error
}

func open(t *testing.T) *window {
	hold = time.Millisecond
	ir, iw := io.Pipe()
	or, ow := io.Pipe()
	w := &window{t, iw, bufio.NewScanner(or), make(chan polkit.Request), make(chan struct{}), make(chan error, 1)}
	go func() { w.end <- serve(func() polkit.Request { return <-w.reqs }, w.lost, "me", ir, ow) }()
	t.Cleanup(func() { iw.Close(); or.Close() })
	return w
}

// ask — запрос, на который good отвечает итогом проверки пароля; got — что дошло.
func (w *window) ask(user string, good func(string) error) (req polkit.Request, got *[]string) {
	got = &[]string{}
	req = polkit.Request{User: user, Message: "run\x1b[31m it", Action: "org.x", Reply: make(chan []byte), Result: make(chan error, 1), Done: make(chan struct{})}
	go func() {
		defer close(req.Done)
		w.reqs <- req
		for {
			p := <-req.Reply
			if p == nil {
				*got = append(*got, "<cancel>")
				return
			}
			*got = append(*got, string(p))
			err := good(string(p))
			req.Result <- err
			if err == nil {
				return
			}
		}
	}()
	return req, got
}

func (w *window) read(kind string) toWindow {
	w.t.Helper()
	if !w.out.Scan() {
		w.t.Fatalf("no answer, want %q", kind)
	}
	var m toWindow
	if err := json.Unmarshal(w.out.Bytes(), &m); err != nil || m.Type != kind {
		w.t.Fatalf("got %s, want %q", w.out.Text(), kind)
	}
	return m
}

func (w *window) say(kind string, id int, pass string) {
	json.NewEncoder(w.in).Encode(fromWindow{kind, id, pass})
}

func only(good string) func(string) error {
	return func(p string) error {
		if p != good {
			return polkit.ErrWrongPassword
		}
		return nil
	}
}

func TestRightAfterWrong(t *testing.T) {
	w := open(t)
	_, got := w.ask("me", only("yes"))
	m := w.read("ask")
	if m.User != "" || m.Left != 2 || m.Message != "run?[31m it" {
		t.Errorf("%+v", m)
	}
	w.say("answer", m.ID, "") // пустой пароль — не попытка
	w.say("answer", m.ID, "no")
	if r := w.read("wrong"); r.Left != 1 {
		t.Errorf("left %d", r.Left)
	}
	w.say("answer", m.ID, "yes")
	w.read("done")
	if !slices.Equal(*got, []string{"no", "yes"}) {
		t.Errorf("%q", *got)
	}
}

// Третьей проверки не бывает: она закрыла бы вход в систему.
func TestTwoTries(t *testing.T) {
	w := open(t)
	_, got := w.ask("root", only("yes"))
	m := w.read("ask")
	if m.User != "root" {
		t.Error("whose password is not told")
	}
	w.say("answer", m.ID, "a")
	w.read("wrong")
	w.say("answer", m.ID, "b")
	w.read("denied")
	w.read("done")
	if !slices.Equal(*got, []string{"a", "b", "<cancel>"}) {
		t.Errorf("%q", *got)
	}
}

// Отказ пароль не проверяет: PAM о нём не узнаёт.
func TestCancel(t *testing.T) {
	w := open(t)
	_, got := w.ask("me", only("yes"))
	w.say("cancel", w.read("ask").ID, "")
	w.read("done")
	if !slices.Equal(*got, []string{"<cancel>"}) {
		t.Errorf("%q", *got)
	}
}

// Заблокированный вход и сбой помощника — не попытки.
func TestNotATry(t *testing.T) {
	w := open(t)
	w.ask("me", func(string) error { return polkit.Refused{"The account is locked"} })
	id := w.read("ask").ID
	for range 3 {
		w.say("answer", id, "x")
		if m := w.read("again"); len(m.Notes) != 1 || m.Notes[0] != "The account is locked" {
			t.Errorf("%+v", m)
		}
	}
	w.say("cancel", id, "")
	w.read("done")
}

// Второй запрос ждёт первого, а запоздалый пароль от первого ему не достаётся.
func TestQueue(t *testing.T) {
	w := open(t)
	w.ask("me", only("one"))
	first := w.read("ask").ID
	_, got := w.ask("me", only("two"))
	w.say("answer", first, "one")
	w.read("done")
	second := w.read("ask").ID
	w.say("answer", first, "one")
	w.say("answer", second, "two")
	w.read("done")
	if first == second || !slices.Equal(*got, []string{"two"}) {
		t.Errorf("%d %d %q", first, second, *got)
	}
}

// Программа передумала: окно узнаёт об этом.
func TestGivenUp(t *testing.T) {
	w := open(t)
	req := polkit.Request{User: "me", Reply: make(chan []byte), Result: make(chan error, 1), Done: make(chan struct{})}
	w.reqs <- req
	w.read("ask")
	close(req.Done)
	w.read("done")
}

func TestEnds(t *testing.T) {
	w := open(t)
	w.in.Close()
	if err := <-w.end; err != nil {
		t.Error(err)
	}
	w = open(t)
	close(w.lost)
	if err := <-w.end; err == nil {
		t.Error("polkit restart unnoticed")
	}
}
