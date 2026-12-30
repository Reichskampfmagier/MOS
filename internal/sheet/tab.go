package sheet

import (
	"bytes"
	"errors"
	"io/fs"
	"maps"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	tea "charm.land/bubbletea/v2"

	"mos/internal/theme"
)

// Лист на экране: какая страница, где курсор, что выделено, что вводится. Место, цвета и
// клавиши даёт тот, кто его показывает.
//
// Правка меняет книгу сразу, а в фоне идут расчёт и запись: записывается файл вместе
// со значениями формул. Считается долго — запись не ждёт дольше SaveWait. Правок
// несколько подряд — пишется последняя.

// Env — что нужно листу снаружи.
type Env struct {
	Read  func() ([]byte, error) // файл с диска
	Write func([]byte) error     // записать целиком
	Job   func(func())           // выполнить в фоне, по очереди с остальными записями
	Copy  func(string) tea.Cmd   // в буфер обмена
	Paste func() (string, error) // и из него
	Depth func() int             // сколько действий помнить для отмены
}

// SaveWait — сколько запись ждёт расчёта.
const SaveWait = time.Second

// Tab — открытый лист.
type Tab struct {
	env  Env
	doc  *doc
	fail string // файл не открылся: почему

	page   string           // страница на экране
	places map[string]place // где были на остальных
	place
	w, h int // место на экране

	onPages bool   // курсор — на именах страниц
	ask     string // вопрос: «delete?»
	note    string // ошибка словами, до следующей клавиши
	field   *field
	win     *formatWin
	mix     struct {
		key  lookKey
		rows [winRows]bool
	}
	press press

	rev      atomic.Int64 // номер последней правки
	counting time.Time    // с какого времени считается; ноль — посчитано
	changed  bool         // последняя правка ещё не на диске
	unsaved  string       // запись не вышла: почему
	edits    int          // сколько было правок
	typed    Ref          // формула, ответа которой ждёт ширина столбца

	mu    sync.Mutex
	known []byte // файл, каким его видели в последний раз

	clash    []byte // файл изменила другая программа: каким он стал
	clashSel int
}

// place — место на странице.
type place struct {
	cur   Ref   // курсор
	mark  Ref   // другой угол выделенного
	whole Whole // выделены столбцы или строки целиком
	top   Ref   // первая строка и столбец на экране, не считая закреплённых
}

var start = place{cur: Ref{1, 1}, mark: Ref{1, 1}, top: Ref{1, 1}}

// New — лист, ещё не прочитанный: Load.
func New(env Env) *Tab {
	return &Tab{env: env, places: map[string]place{}, place: start}
}

// Msg — ответ фоновой работы своему листу.
type Msg struct {
	tab *Tab
	do  func(*Tab) tea.Cmd
}

// Handle — принять ответ.
func (m Msg) Handle() tea.Cmd { return m.do(m.tab) }

func (t *Tab) reply(do func(*Tab) tea.Cmd) tea.Msg { return Msg{t, do} }

// Load — прочитать файл.
func (t *Tab) Load() tea.Cmd {
	return t.inJob(func() func(*Tab) tea.Cmd {
		data, err := t.env.Read()
		var d *doc
		if err == nil {
			d, err = newDoc(data, t.env.Depth)
		}
		return func(t *Tab) tea.Cmd {
			if err != nil {
				t.fail, t.doc = reason(err), nil
				return nil
			}
			t.know(data)
			t.doc, t.fail = d, ""
			t.page = d.Pages()[0]
			return t.count(false)
		}
	})
}

// inJob — выполнить fn в очереди записей, а ответ — в окне.
func (t *Tab) inJob(fn func() func(*Tab) tea.Cmd) tea.Cmd {
	out := make(chan func(*Tab) tea.Cmd, 1)
	t.env.Job(func() { out <- fn() })
	return func() tea.Msg { return t.reply(<-out) }
}

// reason — ошибка коротко.
func reason(err error) string {
	for _, e := range []error{errDamaged, errPassword, errTooLarge} {
		if errors.Is(err, e) {
			return e.Error()
		}
	}
	if errors.Is(err, fs.ErrNotExist) {
		return "file is gone"
	}
	return theme.Safe(err.Error())
}

func (t *Tab) know(data []byte) {
	t.mu.Lock()
	t.known = data
	t.mu.Unlock()
}

func (t *Tab) isKnown(data []byte) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return bytes.Equal(data, t.known)
}

// Ready — лист прочитан и показан.
func (t *Tab) Ready() bool { return t.doc != nil }

// Clash — файл изменила другая программа, и ответа ещё нет.
func (t *Tab) Clash() bool { return t.clash != nil }

// editable — лист можно менять.
func (t *Tab) editable() bool { return t.doc != nil && !t.doc.heavy && t.clash == nil }

func (t *Tab) now() *page { return t.doc.Book.page(t.page) }

// ——— Расчёт и запись ———

// run — расчёт книги data в фоне. seen закрыт, когда посчитано всё, что на экране, done —
// когда всё.
type run struct {
	data       []byte
	book       *Book // копия, на которой считается; читать — после done
	mu         sync.Mutex
	vals       Values
	seen, done chan struct{}
}

func startRun(data []byte, page string, see Range, stop func() bool) *run {
	r := &run{data: data, vals: Values{}, seen: make(chan struct{}), done: make(chan struct{})}
	seen := sync.OnceFunc(func() { close(r.seen) })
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
	return r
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

// count — посчитать книгу, а с save — и записать.
func (t *Tab) count(save bool) tea.Cmd {
	rev := t.rev.Add(1)
	if t.doc.heavy {
		return nil
	}
	data, err := t.doc.Bytes()
	if err != nil {
		t.unsaved = reason(err)
		return nil
	}
	stale := func() bool { return t.rev.Load() != rev }
	r := startRun(data, t.page, t.seen(), stale)
	t.counting = time.Now()
	show := func(ready chan struct{}, last bool) tea.Cmd {
		return func() tea.Msg {
			<-ready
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
	cmds := []tea.Cmd{show(r.seen, false), show(r.done, true)}
	if save {
		t.changed = true
		cmds = append(cmds, t.inJob(func() func(*Tab) tea.Cmd {
			if stale() { // дальше в очереди — правка новее
				return func(*Tab) tea.Cmd { return nil }
			}
			clash, err := t.store(r.file())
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

// widenTyped — ответ только что набранной формулы не влез: столбец — по нему.
func (t *Tab) widenTyped() tea.Cmd {
	c, p := t.typed, t.now()
	if t.typed = (Ref{}); c == (Ref{}) || t.clash != nil {
		return nil
	}
	was := p.widths[c.Col]
	if err := t.doc.widen(p, c); err != nil || p.widths[c.Col] == was {
		return nil
	}
	return t.count(true)
}

// store — записать data, если файл на диске — тот, что видели; иначе — отдать его.
func (t *Tab) store(data []byte) (clash []byte, err error) {
	now, err := t.env.Read()
	if err != nil {
		return nil, err
	}
	if !t.isKnown(now) {
		return now, nil
	}
	if err := t.env.Write(data); err != nil {
		return nil, err
	}
	t.know(data)
	return nil, nil
}

// edit — правка: сразу на экран, в фоне — расчёт и запись.
func (t *Tab) edit(fn func(b *Book) error) (tea.Cmd, error) {
	if err := t.doc.do(t.page, t.selected(), fn); err != nil {
		return nil, err
	}
	t.edits++
	t.settle()
	return t.count(true), nil
}

// Edits — сколько правок было с открытия.
func (t *Tab) Edits() int { return t.edits }

// Retry — записать правку, которая ещё не на диске: файл переехал.
func (t *Tab) Retry() tea.Cmd {
	if !t.changed || t.doc == nil || t.clash != nil {
		return nil
	}
	return t.count(true)
}

// try — то же, а ошибка — словами над сеткой.
func (t *Tab) try(fn func(b *Book) error) tea.Cmd {
	cmd, err := t.edit(fn)
	if err != nil {
		t.note = err.Error()
	}
	return cmd
}

// back — отменить или вернуть; туда же и курсор.
func (t *Tab) back(again bool) tea.Cmd {
	at := slices.Index(t.doc.Pages(), t.page)
	v, ok, err := t.doc.back(again)
	if err != nil {
		t.note = reason(err)
	}
	if !ok || err != nil {
		return nil
	}
	if names := t.doc.Pages(); !slices.Contains(names, v.page) { // её же и переименовали
		v.page = names[min(max(at, 0), len(names)-1)]
	}
	t.show(v.page)
	if v.sel != (Range{}) {
		t.whole, t.mark, t.cur = Cells, v.sel.A, v.sel.A
		if v.sel.B.Row < MaxRows && v.sel.B.Col < MaxCols {
			t.cur, t.mark = v.sel.A, v.sel.B
		}
	}
	t.settle()
	return t.count(true)
}

// settle — после правки или отмены: страницы могло не стать.
func (t *Tab) settle() {
	names := t.doc.Pages()
	if !slices.Contains(names, t.page) {
		t.page = ""
		t.show(names[0])
	}
	t.follow()
}

// ——— Чужие правки ———

// Check — файл на диске могли изменить: своих правок нет — показать новое, иначе —
// спросить.
func (t *Tab) Check() tea.Cmd {
	return t.inJob(func() func(*Tab) tea.Cmd {
		data, err := t.env.Read()
		if err != nil || t.isKnown(data) {
			return func(*Tab) tea.Cmd { return nil }
		}
		return func(t *Tab) tea.Cmd {
			switch {
			case t.isKnown(data): // успели записать
			case t.doc == nil:
				return t.Load()
			case t.changed || t.field != nil:
				t.clash, t.clashSel = data, 0
			default:
				return t.reload(data)
			}
			return nil
		}
	})
}

// reload — показать чужой файл; свой можно вернуть отменой.
func (t *Tab) reload(data []byte) tea.Cmd {
	page, sel := t.page, t.selected() // в новом файле такой страницы может не быть
	was, err := t.doc.Bytes()
	if err == nil {
		err = t.doc.load(data)
	}
	if err != nil {
		t.fail, t.doc, t.field, t.win = reason(err), nil, nil, nil
		t.know(data)
		return nil
	}
	t.know(data)
	t.doc.undo = append(t.doc.undo, version{was, page, sel})
	t.doc.redo = nil
	t.doc.trim()
	t.changed, t.unsaved, t.ask, t.win = false, "", "", nil
	t.settle()
	return t.count(false)
}

// resolve — ответ на вопрос: взять файл с диска или записать свой поверх.
func (t *Tab) resolve(theirs bool) tea.Cmd {
	data := t.clash
	if t.clash = nil; theirs {
		t.field = nil
		return t.reload(data)
	}
	t.know(data)
	return t.count(true)
}
