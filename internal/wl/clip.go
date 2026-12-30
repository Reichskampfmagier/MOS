package wl

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"
)

// Clip — буфер обмена (ext-data-control-v1): прочитать, что в нём, и отдавать
// своё. Зачем не wl-copy: отдавая сами, видим каждое чтение и кто читает
// (Request.Readers), и значение можно собрать прямо в момент вставки.
type Clip struct {
	mu     sync.Mutex // запросы и всё ниже: события идут в своём потоке
	c      *conn
	mgr    uint32
	device uint32
	offers map[uint32][]string // что предлагают чужие: номер → типы
	turn   int                 // сколько раз буфер менялся
	now    uint32              // чей сейчас буфер; 0 — пуст
	source uint32              // наш источник; 0 — буфер не наш
	own    Source
	done   chan struct{}
	err    error
}

// Source — то, что отдаём. Data зовётся на каждое чтение, в своём потоке.
type Source struct {
	Types []string
	Data  func(Request) []byte
	Sent  func(Request, error) // чтение кончилось; ошибка — на том конце уже никого; может быть nil
	Lost  func()               // буфер занял кто-то другой; не зовётся, когда заменяем сами
}

// Request — одно чтение буфера.
type Request struct {
	Type    string
	Readers []int // процессы, которые ждут на другом конце; пусто — не видно
}

// Item — содержимое буфера одного типа.
type Item struct {
	Type string
	Data []byte
}

// ErrNoClip — композитор не даёт управлять буфером обмена.
var ErrNoClip = errors.New("wayland: no clipboard control")

const (
	clipManager = "ext_data_control_manager_v1"
	sendWait    = 5 * time.Second // дольше читателя не ждём
)

// OpenClip подключается к буферу обмена.
func OpenClip() (*Clip, error) {
	c, err := dial()
	if err != nil {
		return nil, err
	}
	p := &Clip{c: c, offers: map[uint32][]string{}, done: make(chan struct{})}
	// Источники сменяются с каждой вставкой. Обработчик прежнего нужен, пока
	// композитор не подтвердит, что его больше нет (delete_id): чтение, которое
	// уже в пути, приносит дескриптор, и кто-то должен его забрать.
	c.handle(1, func(op uint16, ms *msg) {
		if op == 1 {
			c.handle(ms.uint(), nil)
		}
	})
	var reg, seat uint32
	reg = c.newID(func(op uint16, ms *msg) {
		if op != 0 { // global
			return
		}
		name, iface := ms.uint(), ms.string()
		switch {
		case iface == "wl_seat" && seat == 0:
			seat = c.newID(nil)
			c.send(reg, 0, name, iface, uint32(1), seat)
		case iface == clipManager && p.mgr == 0:
			p.mgr = c.newID(nil)
			c.send(reg, 0, name, iface, uint32(1), p.mgr)
		}
	})
	c.send(1, 1, reg) // get_registry
	if err = p.roundtrip(); err == nil && (seat == 0 || p.mgr == 0) {
		err = ErrNoClip
	}
	if err == nil {
		p.device = c.newID(p.deviceEvent)
		c.send(p.mgr, 1, p.device, seat)
		err = p.roundtrip() // узнать, что в буфере сейчас
	}
	if err != nil {
		c.c.Close()
		return nil, err
	}
	go func() {
		for p.err == nil {
			p.err = c.read()
		}
		close(p.done)
	}()
	return p, nil
}

// roundtrip — дождаться ответа на всё отправленное; только до потока чтения.
func (p *Clip) roundtrip() error {
	ready := false
	id := p.c.newID(func(uint16, *msg) { ready = true })
	p.c.send(1, 0, id) // sync
	if err := p.c.flush(); err != nil {
		return err
	}
	for !ready {
		if err := p.c.read(); err != nil {
			return err
		}
	}
	return nil
}

func (p *Clip) deviceEvent(op uint16, ms *msg) {
	p.mu.Lock()
	defer p.mu.Unlock()
	switch op {
	case 0: // data_offer: за ним придут его типы
		id := ms.uint()
		p.offers[id] = []string{}
		p.c.handle(id, func(op uint16, ms *msg) {
			p.mu.Lock()
			defer p.mu.Unlock()
			if _, ok := p.offers[id]; ok && op == 0 {
				p.offers[id] = append(p.offers[id], ms.string())
			}
		})
	case 1: // selection
		p.now = ms.uint()
		p.turn++
		p.drop(p.now)
	case 3: // primary_selection — выделение мышью, оно не наше
		if id := ms.uint(); id != 0 && id != p.now {
			p.forget(id)
		}
	}
	p.c.flush()
}

// drop — забыть предложения, кроме keep.
func (p *Clip) drop(keep uint32) {
	for id := range p.offers {
		if id != keep {
			p.forget(id)
		}
	}
}

func (p *Clip) forget(id uint32) {
	delete(p.offers, id)
	p.c.handle(id, nil)
	p.c.send(id, 1) // destroy
}

// Done закрывается, когда соединение с композитором пропало.
func (p *Clip) Done() <-chan struct{} { return p.done }

// Close отдаёт буфер и закрывает соединение.
func (p *Clip) Close() error { return p.c.c.Close() }

// Types — какие типы сейчас в буфере.
func (p *Clip) Types() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.offers[p.now])
}

// Turn — номер содержимого буфера: сменилось — другой.
func (p *Clip) Turn() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.turn
}

// Read — содержимое буфера типов types, в том же порядке. Кто не ответил за
// wait, того нет; типы читаются разом, чтобы медленный не отнял срок у других.
func (p *Clip) Read(types []string, wait time.Duration) []Item {
	got := make([]*Item, len(types))
	until := time.Now().Add(wait)
	var all sync.WaitGroup
	for i, t := range types {
		all.Go(func() {
			if data, err := p.read(t, until); err == nil {
				got[i] = &Item{t, data}
			}
		})
	}
	all.Wait()
	var out []Item
	for _, x := range got {
		if x != nil {
			out = append(out, *x)
		}
	}
	return out
}

// clipLimit — больше не читаем: столько в буфере держат разве что по ошибке.
const clipLimit = 64 << 20

var errLong = errors.New("clipboard is too large")

func (p *Clip) read(t string, until time.Time) ([]byte, error) {
	var ends [2]int
	if err := unix.Pipe2(ends[:], unix.O_CLOEXEC); err != nil {
		return nil, err
	}
	unix.SetNonblock(ends[0], true)
	r := os.NewFile(uintptr(ends[0]), "clipboard")
	defer r.Close()
	p.mu.Lock()
	err := errors.New("clipboard is empty")
	if p.now != 0 {
		p.c.send(p.now, 0, t, fd(ends[1])) // receive
		err = p.c.flush()
	}
	p.mu.Unlock()
	unix.Close(ends[1])
	if err != nil {
		return nil, err
	}
	r.SetReadDeadline(until)
	var b bytes.Buffer
	buf := make([]byte, 64<<10)
	for {
		n, err := r.Read(buf)
		b.Write(buf[:n])
		switch {
		case b.Len() > clipLimit:
			return nil, errLong
		case n == 0 && errors.Is(err, io.EOF):
			return b.Bytes(), nil
		case err != nil:
			return nil, err
		}
	}
}

// Own — занять буфер: теперь он отдаёт s. Без типов — буфер пуст.
func (p *Clip) Own(s Source) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	old := p.source
	p.source, p.own = 0, Source{}
	if len(s.Types) > 0 {
		var id uint32
		id = p.c.newID(func(op uint16, ms *msg) { p.sourceEvent(id, op, ms) })
		p.c.send(p.mgr, 0, id) // create_data_source
		for _, t := range s.Types {
			p.c.send(id, 0, t) // offer
		}
		p.source, p.own = id, s
	}
	p.c.send(p.device, 0, p.source) // set_selection
	if old != 0 {
		p.c.send(old, 1) // destroy
	}
	return p.c.flush()
}

func (p *Clip) sourceEvent(id uint32, op uint16, ms *msg) {
	p.mu.Lock()
	own, mine := p.own, p.source == id
	if op == 1 && mine { // cancelled
		p.source, p.own = 0, Source{}
		p.c.send(id, 1)
		p.c.flush()
	}
	p.mu.Unlock()
	switch op {
	case 0: // send
		t, f := ms.string(), ms.fd()
		if f < 0 {
			return
		}
		if !mine {
			unix.Close(f)
			return
		}
		go serve(own, t, f)
	case 1:
		if mine && own.Lost != nil {
			own.Lost()
		}
	}
}

func serve(s Source, t string, f int) {
	unix.CloseOnExec(f)
	unix.SetNonblock(f, true)
	w := os.NewFile(uintptr(f), "clipboard")
	defer w.Close()
	r := Request{Type: t, Readers: readers(f)}
	data := s.Data(r)
	w.SetWriteDeadline(time.Now().Add(sendWait))
	_, err := w.Write(data)
	if s.Sent != nil {
		s.Sent(r, err)
	}
}

// readers — у каких процессов другой конец трубы f открыт на чтение.
func readers(f int) []int {
	var st unix.Stat_t
	if unix.Fstat(f, &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFIFO {
		return nil
	}
	want := "pipe:[" + strconv.FormatUint(st.Ino, 10) + "]"
	for range 8 {
		if out := holders(want); len(out) > 0 {
			return out
		}
		p := []unix.PollFd{{Fd: int32(f)}}
		if unix.Poll(p, 0); p[0].Revents&unix.POLLERR != 0 {
			return nil // читать уже некому
		}
		time.Sleep(2 * time.Millisecond) // конец трубы как раз переходил к новому процессу
	}
	return nil
}

// holders — у каких процессов труба want открыта на чтение прямо сейчас.
func holders(want string) []int {
	procs, _ := filepath.Glob("/proc/[0-9]*")
	var out []int
	for _, p := range procs {
		list, err := os.ReadDir(p + "/fd")
		if err != nil {
			continue // чужой процесс
		}
		for _, x := range list {
			if l, _ := os.Readlink(p + "/fd/" + x.Name()); l == want && readable(p+"/fdinfo/"+x.Name()) {
				if pid, err := strconv.Atoi(filepath.Base(p)); err == nil {
					out = append(out, pid)
				}
				break
			}
		}
	}
	return out
}

// readable — дескриптор открыт на чтение (flags в /proc/…/fdinfo).
func readable(info string) bool {
	b, _ := os.ReadFile(info)
	for l := range strings.Lines(string(b)) {
		if v, ok := strings.CutPrefix(l, "flags:"); ok {
			n, err := strconv.ParseUint(strings.TrimSpace(v), 8, 64)
			return err == nil && n&unix.O_ACCMODE != unix.O_WRONLY
		}
	}
	return false
}
