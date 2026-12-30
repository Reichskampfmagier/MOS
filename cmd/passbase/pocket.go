package main

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"

	"mos/internal/database"
	"mos/internal/wl"
)

const (
	// PocketFor — сколько строка лежит в кармане.
	PocketFor = 15 * time.Minute
	// PasteFor — сколько выбранный столбец ждёт вставки.
	PasteFor = time.Minute
	// RingMost — больше столбцов в круг не помещается.
	RingMost = 8
	// againFor — за одну вставку программа может прочитать буфер дважды.
	againFor = 250 * time.Millisecond
	// oldWait — сколько ждать прежнее содержимое буфера.
	oldWait = time.Second
	// secretHint — «это пароль»: такое историю буфера не интересует (cliphist).
	secretHint = "x-kde-passwordManagerHint"
)

var textTypes = []string{"text/plain;charset=utf-8", "text/plain", "UTF8_STRING", "STRING", "TEXT"}

// entry — строка базы паролей: снимок, который лежит в кармане. Пустых
// столбцов в нём нет, имя — отдельно.
type entry struct {
	ID     string  `json:"id"`
	Name   string  `json:"name"`
	Values []value `json:"values"`
}

type value struct {
	Column string         `json:"column"`
	Kind   database.Kind  `json:"kind"`
	Value  database.Value `json:"value"`
}

// held — что в кармане, без самих значений: это видят окно и круг.
type held struct {
	ID      string    `json:"id"` // "" — пусто
	Name    string    `json:"name"`
	Until   time.Time `json:"until"`
	Columns []string  `json:"columns"`
}

var (
	errEmpty  = errors.New("pocket is empty")
	errColumn = errors.New("no such column")
	errOver   = errors.New("pocket is closing")
)

// clipboard — буфер обмена (wl.Clip).
type clipboard interface {
	Types() []string
	Turn() int
	Read(types []string, wait time.Duration) []wl.Item
	Own(wl.Source) error
}

// pocket — карман: одна строка на 15 минут и вставка одного её столбца. Живёт
// в своём процессе (hold.go).
//
// Вставка — это буфер обмена, который отдаём мы: значение получает первая
// программа, которая его прочитала, и буфер возвращается к прежнему. Чтение
// служб, которые следят за буфером (история clip), вставкой не считается:
// им — пусто.
type pocket struct {
	clip  clipboard
	clock func() time.Duration            // идёт и во сне
	now   func() time.Time                // время, по которому код
	after func(d time.Duration, f func()) // позже, в своём потоке
	watch func(pid int) bool              // процесс — служба, которая следит за буфером
	woke  func()                          // что-то изменилось: hold.go решает, жить ли дальше

	mu    sync.Mutex
	row   *entry
	until time.Duration
	paste *paste
	over  bool      // процесс выходит
	old   []wl.Item // прежнее содержимое буфера, пока буфер наш
	ours  bool      // буфер наш: ждёт вставки или отдаёт прежнее
}

// paste — выбранный столбец, пока его не вставили.
type paste struct {
	value
	until time.Duration
	text  string // что отдали; у totp считается при первом чтении
	taken bool
	by    []int // кто взял: ему же — и второй раз
}

func newPocket(c clipboard) *pocket {
	return &pocket{clip: c, clock: bootClock, now: time.Now, watch: watcher, woke: func() {},
		after: func(d time.Duration, f func()) { time.AfterFunc(d, f) }}
}

// bootClock — время от запуска компьютера вместе со сном.
func bootClock() time.Duration {
	var t unix.Timespec
	unix.ClockGettime(unix.CLOCK_BOOTTIME, &t)
	return time.Duration(t.Nano())
}

// put — строка e в карман: вместо прежней, срок заново. То, что ждало
// вставки, было из прежней строки — его больше нет.
func (p *pocket) put(e entry) (held, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	switch {
	case p.over:
		return held{}, errOver
	case e.ID == "":
		return held{}, errEmpty
	}
	p.giveBack()
	p.row, p.until = &e, p.clock()+PocketFor
	p.woke()
	return p.show(), nil
}

// clear — опустошить карман и забрать то, что ждёт вставки.
func (p *pocket) clear() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.row = nil
	p.giveBack()
	p.woke()
}

// expire — сроки: кармана и вставки. Карман опустел, а столбец уже выбран —
// он дождётся своей минуты.
func (p *pocket) expire() {
	t := p.clock()
	if p.row != nil && t >= p.until {
		p.row = nil
		p.woke()
	}
	if p.paste != nil && t >= p.paste.until {
		p.giveBack()
		p.woke()
	}
}

func (p *pocket) held() held {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.expire()
	return p.show()
}

func (p *pocket) show() held {
	if p.row == nil {
		return held{}
	}
	h := held{ID: p.row.ID, Name: p.row.Name, Until: time.Now().Add(p.until - p.clock())}
	for _, v := range p.row.Values {
		h.Columns = append(h.Columns, v.Column)
	}
	return h
}

// finish — ждать нечего: карман пуст, буфер не наш. После этого карман ничего
// не принимает: процесс выходит.
func (p *pocket) finish() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.expire()
	p.over = p.row == nil && !p.ours
	return p.over
}

// pick — столбец n строки id ждёт вставки.
func (p *pocket) pick(id string, n int) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.expire()
	switch {
	case p.row == nil:
		return errEmpty
	case p.row.ID != id || n < 0 || n >= len(p.row.Values): // круг показывал прежнюю строку
		return errColumn
	}
	v := p.row.Values[n]
	if _, err := v.Kind.Secret(v.Value, p.now()); err != nil {
		return errors.New(v.Column + ": " + err.Error())
	}
	if !p.ours { // иначе прежнее уже у нас
		for range 3 {
			turn := p.clip.Turn()
			if p.old = p.clip.Read(wanted(p.clip.Types()), oldWait); p.clip.Turn() == turn {
				break
			}
		} // иначе, пока читали, скопировали новое: прежнее — уже оно
	}
	s := &paste{value: v, until: p.clock() + PasteFor}
	p.paste = s
	return p.own(wl.Source{
		Types: append(slices.Clone(textTypes), secretHint),
		Data:  func(r wl.Request) []byte { return p.give(s, r) },
		Sent:  func(r wl.Request, err error) { p.sent(s, r, err) },
	})
}

// own — занять буфер; буфер займёт кто-то ещё — прежнее больше не нужно.
func (p *pocket) own(s wl.Source) error {
	at := p.paste
	s.Lost = func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		if p.paste == at { // не прошлый наш источник
			p.paste, p.old, p.ours = nil, nil, false
			p.woke()
		}
	}
	p.ours = len(s.Types) > 0
	err := p.clip.Own(s)
	if err != nil {
		p.paste, p.old, p.ours = nil, nil, false
	}
	return err
}

// give — что ответить на чтение r. Значение получает только первый читатель.
func (p *pocket) give(s *paste, r wl.Request) []byte {
	if r.Type == secretHint {
		return []byte("secret")
	}
	if slices.ContainsFunc(r.Readers, p.watch) {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.expire()
	if p.paste != s || s.taken && !same(s.by, r.Readers) {
		return nil
	}
	if !s.taken {
		text, err := s.Kind.Secret(s.Value, p.now())
		if err != nil {
			return nil
		}
		s.text, s.taken, s.by = text, true, r.Readers
	}
	return []byte(s.text)
}

// sent — чтение кончилось. Значение ушло — буфер возвращается к прежнему, но
// не сразу: та же программа может прочитать ещё раз. Не дождались на том конце
// — не вставка: так уходит служба истории, увидев, что это пароль.
func (p *pocket) sent(s *paste, r wl.Request, err error) {
	if r.Type == secretHint || slices.ContainsFunc(r.Readers, p.watch) {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.paste != s || !s.taken || !same(s.by, r.Readers) {
		return
	}
	if err != nil {
		s.taken, s.by = false, nil
		return
	}
	p.after(againFor, func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		if p.paste == s {
			p.giveBack()
			p.woke()
		}
	})
}

// giveBack — выбранного в буфере больше нет, там снова прежнее. Отдаём его мы:
// программа, у которой оно было, уже забыла о нём.
func (p *pocket) giveBack() {
	if p.paste == nil {
		return
	}
	p.paste = nil
	s := wl.Source{}
	for _, x := range p.old {
		s.Types = append(s.Types, x.Type)
	}
	old := p.old
	s.Data = func(r wl.Request) []byte {
		for _, x := range old {
			if x.Type == r.Type {
				return x.Data
			}
		}
		return nil
	}
	p.own(s)
}

// wanted — что из прежнего содержимого сохранить: всё, но картинку — в одном
// виде, их программы предлагают десятками.
func wanted(types []string) []string {
	var out []string
	image := ""
	for _, t := range types {
		switch {
		case !strings.HasPrefix(t, "image/"):
			if !slices.Contains(out, t) {
				out = append(out, t)
			}
		case image == "" || t == "image/png":
			image = t
		}
	}
	if image != "" {
		out = append(out, image)
	}
	return out
}

func same(a, b []int) bool { return slices.Equal(a, b) }

// watcher — чтение процесса pid не вставка: он или тот, кто его запустил, следит
// за буфером (wl-paste --watch) или показывает его (окно истории, clip).
func watcher(pid int) bool {
	for range 3 { // cat ← wl-paste ← clip
		if pid <= 1 {
			return false
		}
		if watching(pid) {
			return true
		}
		pid = parent(pid)
	}
	return false
}

func watching(pid int) bool {
	b, _ := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/cmdline")
	args := strings.Split(string(b), "\x00")
	switch filepath.Base(args[0]) {
	case "clip":
		return true
	case "wl-paste":
		return slices.ContainsFunc(args[1:], func(s string) bool { return s == "-w" || s == "--watch" })
	}
	return false
}

func parent(pid int) int {
	b, _ := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	_, rest, _ := strings.Cut(string(b[strings.LastIndexByte(string(b), ')')+1:]), " ")
	f := strings.Fields(rest)
	if len(f) < 2 {
		return 0
	}
	n, _ := strconv.Atoi(f[1])
	return n
}
