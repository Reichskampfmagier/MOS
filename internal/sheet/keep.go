package sheet

import (
	"bytes"
	"errors"
	"maps"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
)

// Книг у листа две. Одна — у окна: её видно, и набранное попадает в неё сразу. Другая —
// в фоне (keeper): она повторяет те же правки, собирается в файл и помнит отмену. Собрать
// большую книгу в файл или прочитать заново — секунда, и окно её не ждёт никогда.
//
// После перестановок (строки, столбцы, страницы, отмена) окно получает книгу, прочитанную
// заново. Клавиши, нажатые, пока её нет, выполняются по порядку, когда она придёт.

// keeper — книга в фоне: дела с ней — по очереди.
type keeper struct {
	mu    sync.Mutex
	list  []func(*doc)
	busy  bool
	doc   *doc   // трогают только дела
	data  []byte // пока правок не было, книга не читается
	depth func() int
}

func (k *keeper) add(fn func(*doc)) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.list = append(k.list, fn)
	if !k.busy {
		k.busy = true
		go k.work()
	}
}

func (k *keeper) work() {
	for {
		k.mu.Lock()
		if len(k.list) == 0 {
			k.busy = false
			k.mu.Unlock()
			return
		}
		fn := k.list[0]
		k.list = k.list[1:]
		k.mu.Unlock()
		if k.doc == nil {
			d, err := newDoc(k.data, k.depth)
			if err != nil { // окно эти же байты уже прочитало
				d = &doc{Book: &Book{data: k.data}, depth: k.depth}
			}
			k.doc, k.data = d, nil
		}
		fn(k.doc)
	}
}

// task — что сделать с книгой.
type task struct {
	do     func(*doc) error // в фоновой книге; nil — ничего
	save   bool
	reread bool              // окну нужна книга, прочитанная заново
	after  func(*Tab)        // она пришла
	failed func(*Tab, error) // не вышло; nil — слова над сеткой
}

var errNothing = errors.New("nothing to undo")

// run — одна правка в фоне. made закрыт, когда готов файл (data, view, err), seen — когда
// посчитано всё, что на экране, done — когда всё.
type run struct {
	task
	data             []byte
	view             *Book // для окна
	err              error
	book             *Book // копия, на которой считается; читать — после done
	mu               sync.Mutex
	vals             Values
	made, seen, done chan struct{}
}

// count посчитать книгу data. Без формул считать нечего.
func (r *run) count(data []byte, formulas bool, page string, see Range, stop func() bool) {
	seen := sync.OnceFunc(func() { close(r.seen) })
	if !formulas {
		seen()
		close(r.done)
		return
	}
	go func() {
		defer func() {
			_ = recover() // испорченный файл: останутся прежние значения
			seen()
			close(r.done)
		}()
		b, err := Load(data)
		if err != nil {
			return
		}
		r.book = b
		b.calculate(page, see, stop, func(page string, c Ref, v Value) {
			r.mu.Lock()
			r.vals.put(page, c, v)
			r.mu.Unlock()
		}, seen)
	}()
}

// values — что посчитано к этой минуте.
func (r *run) values() Values {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := Values{}
	for p, m := range r.vals {
		out[p] = maps.Clone(m)
	}
	return out
}

// file — файл для записи: со значениями формул, если они готовы вовремя.
func (r *run) file() []byte {
	select {
	case <-r.done:
	case <-time.After(SaveWait):
		return r.data
	}
	if r.book == nil {
		return r.data
	}
	data, err := r.book.withValues(r.data, r.values())
	if err != nil {
		return r.data
	}
	return data
}

func (b *Book) hasFormulas() bool {
	for _, p := range b.pages {
		if len(p.formulas) > 0 {
			return true
		}
	}
	return false
}

// view — книга для окна. Библиотека разбирает страницу, когда к ней обратятся впервые:
// пусть это будет здесь, в фоне, а не посреди кадра.
func view(data []byte) (*Book, error) {
	b, err := Load(data)
	if err != nil {
		return nil, err
	}
	defer func() { _ = recover() }()
	for _, p := range b.pages {
		_, _ = b.f.GetCellValue(p.name, "A1")
	}
	return b, nil
}

// send — отдать правку в фон: там она повторяется, считается и записывается.
func (t *Tab) send(c task) tea.Cmd {
	if t.doc.heavy && !c.reread {
		return nil
	}
	rev := t.rev.Add(1)
	stale := func() bool { return t.rev.Load() != rev }
	r := &run{task: c, vals: Values{}, made: make(chan struct{}), seen: make(chan struct{}), done: make(chan struct{})}
	page, see := t.page, t.seen()
	t.keep.add(func(d *doc) {
		defer close(r.made)
		if c.do != nil {
			r.err = c.do(d)
		}
		if stale() && !c.reread { // следом — правка новее: файл соберёт она
			close(r.seen)
			close(r.done)
			return
		}
		data, err := d.Bytes()
		if err == nil && c.reread && r.err == nil {
			r.view, err = view(data)
		}
		if err != nil && r.err == nil {
			r.err = err
		}
		r.data = data
		r.count(data, err == nil && !d.heavy && d.hasFormulas(), page, see, stale)
	})
	t.counting = time.Now()
	if c.save {
		t.changed = true
	}
	var cmds []tea.Cmd
	if c.reread {
		t.wait = r
		cmds = append(cmds, func() tea.Msg {
			<-r.made
			return t.reply(func(t *Tab) tea.Cmd { return tea.Batch(t.arrive(r), t.shows(r, stale)) })
		})
	} else {
		cmds = append(cmds, func() tea.Msg {
			<-r.made
			return t.reply(func(t *Tab) tea.Cmd {
				if r.err == nil || t.doc == nil {
					return nil
				}
				t.note = reason(r.err) // у окна вышло, а в фоне — нет: верен файл
				return t.send(task{reread: true, save: true})
			})
		}, t.shows(r, stale))
	}
	if c.save {
		cmds = append(cmds, t.inJob(func() func(*Tab) tea.Cmd {
			if <-r.made; stale() { // дальше в очереди — правка новее
				return func(*Tab) tea.Cmd { return nil }
			}
			if r.data == nil {
				return func(t *Tab) tea.Cmd {
					t.unsaved = reason(r.err)
					return nil
				}
			}
			clash, err := t.store(r)
			return func(t *Tab) tea.Cmd {
				if t.unsaved = ""; err != nil {
					t.unsaved = reason(err)
				} else if clash != nil {
					t.clash, t.clashSel = clash, 0
				} else if !stale() {
					t.changed = false
				}
				return nil
			}
		}))
	}
	return tea.Batch(cmds...)
}

// shows — показать посчитанное: сначала то, что на экране, потом остальное.
func (t *Tab) shows(r *run, stale func() bool) tea.Cmd {
	show := func(ready chan struct{}, last bool) tea.Cmd {
		return func() tea.Msg {
			<-ready
			if stale() {
				return nil
			}
			v := r.values()
			return t.reply(func(t *Tab) tea.Cmd {
				if stale() || t.doc == nil {
					return nil
				}
				if t.doc.take(v); last {
					t.counting = time.Time{}
					return t.widenTyped()
				}
				return nil
			})
		}
	}
	return tea.Batch(show(r.seen, false), show(r.done, true))
}

// arrive — книга после перестановки готова: показать и выполнить, что успели нажать.
func (t *Tab) arrive(r *run) tea.Cmd {
	if t.wait != r {
		return nil // уже дождались
	}
	t.wait = nil
	switch {
	case r.err != nil && r.failed != nil:
		r.failed(t, r.err)
	case errors.Is(r.err, errNothing):
	case r.err != nil:
		t.note = reason(r.err)
	default:
		r.view.keepValues(t.doc)
		t.doc = r.view
		if r.do != nil {
			t.edits++
		}
		if r.after != nil {
			r.after(t)
		}
		t.settle()
	}
	list := t.queue
	t.queue = nil
	var cmds []tea.Cmd
	for i, fn := range list {
		if t.clash != nil || t.doc == nil { // нажатое не должно ответить на вопрос
			break
		}
		if t.wait != nil {
			t.queue = append(t.queue, list[i:]...)
			break
		}
		cmds = append(cmds, fn())
	}
	return tea.Batch(cmds...)
}

// finish — дождаться книги: дальше без неё нельзя.
func (t *Tab) finish() tea.Cmd {
	var cmds []tea.Cmd
	for t.wait != nil {
		<-t.wait.made
		cmds = append(cmds, t.arrive(t.wait))
	}
	return tea.Batch(cmds...)
}

// later — отложить fn, пока книги нет; false — ждать нечего.
func (t *Tab) later(fn func() tea.Cmd) bool {
	if t.wait == nil {
		return false
	}
	t.queue = append(t.queue, fn)
	return true
}

// mine — клавиша листа, а не всего окна.
func mine(k string) bool {
	if !strings.HasPrefix(k, "ctrl+") {
		return !strings.HasPrefix(k, "alt+")
	}
	switch strings.TrimPrefix(strings.TrimPrefix(k, "ctrl+"), "shift+") {
	case "a", "b", "c", "n", "v", "x", "z", "home", "end", "up", "down", "left", "right", "alt+up", "alt+down", "backspace":
		return true
	}
	return false
}

// edit — правка ячеек: сразу на экран, в фоне — то же с файлом. fn выполняется дважды,
// у окна и в фоне: наружу она ничего не пишет.
func (t *Tab) edit(fn func(b *Book) error) (tea.Cmd, error) {
	first := t.finish()
	page, sel, b := t.page, t.selected(), t.doc
	b.data = []byte{}
	if err := b.try(fn); err != nil {
		if b.data == nil { // успела измениться наполовину
			first = tea.Batch(first, t.send(task{reread: true, save: t.changed}), t.finish())
		}
		return first, err
	}
	t.edits++
	t.settle()
	// Ширина бывает и по посчитанному, а его знает только окно.
	widths := maps.Clone(b.page(page).widths)
	return tea.Batch(first, t.send(task{save: true, do: func(d *doc) error {
		return d.do(page, sel, func(b *Book) error {
			if err := fn(b); err != nil {
				return err
			}
			return b.sameWidths(page, widths)
		})
	}})), nil
}

func (b *Book) sameWidths(page string, widths map[int]float64) error {
	p := b.page(page)
	for col, w := range widths {
		if p.widths[col] != w {
			if err := b.setWidth(p, col, w); err != nil {
				return err
			}
		}
	}
	return nil
}

// arrange — перестановка fn: строки, столбцы, страницы. after — когда её стало видно.
func (t *Tab) arrange(fn func(b *Book) error, after func(*Tab)) tea.Cmd {
	first := t.finish()
	page, sel := t.page, t.selected()
	return tea.Batch(first, t.send(task{save: true, reread: true, after: after,
		do: func(d *doc) error { return d.do(page, sel, fn) }}))
}

// widenTyped — ответ только что набранной формулы не влез: столбец — по нему.
func (t *Tab) widenTyped() tea.Cmd {
	c, p := t.typed, t.now()
	if t.typed = (Ref{}); c == (Ref{}) || t.clash != nil || t.wait != nil {
		return nil
	}
	was := p.widths[c.Col]
	if err := t.doc.widen(p, c); err != nil || p.widths[c.Col] == was {
		return nil
	}
	page, now := t.page, p.widths[c.Col]
	return t.send(task{save: true, do: func(d *doc) error { return d.setWidth(d.page(page), c.Col, now) }})
}

// store — записать книгу, если файл на диске — тот, что видели; иначе — отдать его.
func (t *Tab) store(r *run) (clash []byte, err error) {
	now, err := t.env.Read()
	if err != nil {
		return nil, err
	}
	if !t.isKnown(now) {
		return now, nil
	}
	t.mu.Lock()
	same := t.stored != nil && bytes.Equal(t.stored, r.data)
	t.mu.Unlock()
	if same { // отменять было нечего
		return nil, nil
	}
	data := r.file()
	if err := t.env.Write(data); err != nil {
		return nil, err
	}
	t.mu.Lock()
	t.known, t.stored = data, r.data
	t.mu.Unlock()
	return nil, nil
}
