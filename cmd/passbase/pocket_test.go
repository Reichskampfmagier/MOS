package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"mos/internal/database"
	"mos/internal/wl"
)

// board — буфер обмена в памяти и время, которое идёт по команде.
type board struct {
	items  []wl.Item // чужое
	src    *wl.Source
	at     time.Duration
	later  []func()
	reads  int
	turn   int
	during func() // что случилось, пока буфер читали
}

func (b *board) Types() (out []string) {
	for _, i := range b.items {
		out = append(out, i.Type)
	}
	return
}
func (b *board) Read(types []string, _ time.Duration) (out []wl.Item) {
	b.reads++
	if f := b.during; f != nil {
		b.during = nil
		defer f()
	}
	for _, i := range b.items {
		if slices.Contains(types, i.Type) {
			out = append(out, i)
		}
	}
	return
}
func (b *board) Turn() int { return b.turn }
func (b *board) Own(s wl.Source) error {
	b.items, b.src = nil, &s
	if len(s.Types) == 0 {
		b.src = nil
	}
	return nil
}

// copied — человек скопировал s в другой программе.
func (b *board) copied(s string) {
	b.turn++
	old := b.src
	b.src, b.items = nil, []wl.Item{{Type: "text/plain", Data: []byte(s)}}
	if old != nil {
		old.Lost()
	}
}

// from — программа pid читает буфер; err — не дождалась.
func (b *board) from(pid int, err error) string {
	if b.src == nil {
		if len(b.items) > 0 {
			return string(b.items[0].Data)
		}
		return ""
	}
	r := wl.Request{Type: "text/plain", Readers: []int{pid}}
	if pid == 0 {
		r.Readers = nil
	}
	data := b.src.Data(r)
	if b.src.Sent != nil {
		b.src.Sent(r, err)
	}
	return string(data)
}

func (b *board) settle() {
	l := b.later
	b.later = nil
	for _, f := range l {
		f()
	}
}

const watcherPid = 7

func filled(t *testing.T) (*pocket, *board) {
	t.Helper()
	b := &board{items: []wl.Item{{Type: "text/plain", Data: []byte("старое")}}}
	p := newPocket(b)
	p.clock = func() time.Duration { return b.at }
	p.now = func() time.Time { return time.Unix(59, 0).Add(b.at) }
	p.after = func(_ time.Duration, f func()) { b.later = append(b.later, f) }
	p.watch = func(pid int) bool { return pid == watcherPid }
	if _, err := p.put(entry{ID: "1", Name: "mail", Values: []value{
		{"login", database.Text, database.Value{"ivan"}},
		{"code", database.Totp, database.Value{"GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ"}},
	}}); err != nil {
		t.Fatal(err)
	}
	return p, b
}

func pick(t *testing.T, p *pocket, n int) {
	t.Helper()
	if err := p.pick("1", n); err != nil {
		t.Fatal(err)
	}
}

func want(t *testing.T, got, want string) {
	t.Helper()
	if got != want {
		t.Errorf("%q, нужно %q", got, want)
	}
}

func TestPasteOnce(t *testing.T) {
	p, b := filled(t)
	pick(t, p, 0)
	want(t, b.from(watcherPid, nil), "")            // служба истории — не вставка
	want(t, b.from(0, errors.New("EPIPE")), "ivan") // ушла, не прочитав, — тоже
	want(t, b.from(1, nil), "ivan")
	want(t, b.from(2, nil), "")     // другой программе — уже нет
	want(t, b.from(1, nil), "ivan") // той же за ту же вставку — второй раз
	b.settle()
	want(t, b.from(1, nil), "старое")
	pick(t, p, 0) // прежнее отдаём уже мы, перечитывать его незачем
	want(t, b.from(1, nil), "ivan")
	b.settle()
	want(t, b.from(1, nil), "старое")
	if b.reads != 1 {
		t.Error("прочитано раз", b.reads)
	}
}

// Скопировали новое, пока читали прежнее: вернётся новое.
func TestCopiedMeanwhile(t *testing.T) {
	p, b := filled(t)
	b.during = func() { b.copied("новое") }
	pick(t, p, 0)
	want(t, b.from(1, nil), "ivan")
	b.settle()
	want(t, b.from(1, nil), "новое")
}

func TestPickAgain(t *testing.T) {
	p, b := filled(t)
	pick(t, p, 0)
	pick(t, p, 1) // передумал
	b.at = 40 * time.Second
	want(t, b.from(1, nil), "969429") // код — на время вставки, а не выбора
	b.settle()
	want(t, b.from(1, nil), "старое")
}

func TestPasteTimes(t *testing.T) {
	p, b := filled(t)
	pick(t, p, 0)
	b.at = PasteFor - time.Second
	p.held()
	if b.src == nil || p.paste == nil {
		t.Fatal("убрано раньше минуты")
	}
	b.at = PasteFor
	p.held()
	want(t, b.from(1, nil), "старое")

	pick(t, p, 0)
	b.copied("новое")
	want(t, b.from(1, nil), "новое")
	p.held()
	want(t, b.from(1, nil), "новое")
	pick(t, p, 0)
	want(t, b.from(1, nil), "ivan")
	b.settle()
	want(t, b.from(1, nil), "новое")
}

func TestPocketTimes(t *testing.T) {
	p, b := filled(t)
	b.at = PocketFor - time.Second
	if h := p.held(); h.Name != "mail" || !slices.Equal(h.Columns, []string{"login", "code"}) {
		t.Fatal(h)
	}
	p.put(*p.row) // та же строка — срок заново
	b.at = PocketFor + time.Minute
	if p.held().ID == "" {
		t.Fatal("срок не начался заново")
	}
	b.at = 3 * PocketFor
	if p.held().ID != "" || p.pick("1", 0) != errEmpty {
		t.Error("карман полон после срока")
	}
	if !p.finish() {
		t.Error("пустой карман держит процесс")
	}
	if _, err := p.put(entry{ID: "2"}); err != errOver {
		t.Error("уходящий процесс взял строку:", err)
	}
}

// Прежний буфер отдаём мы: пока он нужен, выходить нельзя.
func TestFinish(t *testing.T) {
	p, b := filled(t)
	pick(t, p, 0)
	p.clear()
	want(t, b.from(1, nil), "старое")
	if p.finish() {
		t.Error("вышел с чужим буфером")
	}
	b.copied("новое")
	if !p.finish() {
		t.Error("не вышел")
	}
}

func TestPickWrong(t *testing.T) {
	p, b := filled(t)
	if p.pick("2", 0) == nil || p.pick("1", 2) == nil || p.pick("1", -1) == nil {
		t.Error("выбран столбец, которого нет")
	}
	p.put(entry{ID: "1", Values: []value{{"code", database.Totp, database.Value{"не ключ"}}}})
	if p.pick("1", 0) == nil || b.src != nil {
		t.Error("выбран код без ключа")
	}
}

func TestWanted(t *testing.T) {
	got := wanted([]string{"image/bmp", "text/html", "image/png", "image/jpeg", "text/html"})
	if strings.Join(got, " ") != "text/html image/png" {
		t.Error(got)
	}
}

func TestWatcher(t *testing.T) {
	if watcher(os.Getpid()) || watcher(-1) {
		t.Error("обычная программа")
	}
	// Читает sleep, которого запустила программа name — как cat у wl-paste.
	for _, c := range []struct {
		name string
		args []string
		want bool
	}{{"wl-paste", nil, false}, {"wl-paste", []string{"--watch"}, true}, {"/usr/bin/clip", nil, true}} {
		cmd := exec.Command("sh", "-c", "sleep 5 & echo $!; wait", "sh")
		cmd.Args = append([]string{c.name, "-c", "sleep 5 & echo $!; wait"}, c.args...)
		out, _ := cmd.StdoutPipe()
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		var kid int
		fmt.Fscan(out, &kid)
		if got := watcher(kid); got != c.want {
			t.Errorf("%s %v: %v", c.name, c.args, got)
		}
		syscall.Kill(kid, syscall.SIGKILL)
		cmd.Wait()
	}
}
