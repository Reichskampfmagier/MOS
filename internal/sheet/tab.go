package sheet

import (
	"bytes"
	"errors"
	"io/fs"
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
// Правка видна сразу, а в фоне идут расчёт и запись (keep.go): записывается файл вместе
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
	env   Env
	doc   *Book            // что видно
	keep  *keeper          // и что пишется (keep.go)
	wait  *run             // перестановка, которой ждёт окно
	queue []func() tea.Cmd // нажатое за это время
	fail  string           // файл не открылся: почему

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

	mu     sync.Mutex
	known  []byte // файл, каким его видели в последний раз
	stored []byte // он же до того, как в него вписаны ответы формул

	clash    []byte // файл изменила другая программа: каким он стал
	clashSel int
}

// place — место на странице.
type place struct {
	cur   Ref   // курсор
	mark  Ref   // другой угол выделенного
	whole Whole // выделены столбцы или строки целиком
	none  bool  // ничего не выбрано (Esc); cur — где курсор был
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
		var d *Book
		if err == nil {
			d, err = view(data)
		}
		return func(t *Tab) tea.Cmd {
			if err != nil {
				t.fail, t.doc = reason(err), nil
				return nil
			}
			t.know(data)
			t.doc, t.fail = d, ""
			t.keep = &keeper{data: data, depth: t.env.Depth}
			t.page = d.Pages()[0]
			return t.read(data)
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
	t.known, t.stored = data, data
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

func (t *Tab) now() *page { return t.doc.page(t.page) }

// ——— Расчёт и запись ———

// Edits — сколько правок было с открытия.
func (t *Tab) Edits() int { return t.edits }

// read — посчитать только что прочитанный файл. Править его, может быть, и не будут:
// фоновая книга для этого не нужна.
func (t *Tab) read(data []byte) tea.Cmd {
	if t.doc.heavy || !t.doc.hasFormulas() {
		return nil
	}
	rev := t.rev.Add(1)
	stale := func() bool { return t.rev.Load() != rev }
	r := &run{vals: Values{}, seen: make(chan struct{}), done: make(chan struct{})}
	r.count(data, true, t.page, t.seen(), stale)
	t.counting = time.Now()
	return t.shows(r, stale)
}

// Retry — записать правку, которая ещё не на диске: файл переехал.
func (t *Tab) Retry() tea.Cmd {
	if !t.changed || t.doc == nil || t.clash != nil {
		return nil
	}
	return t.send(task{save: true})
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
	first := t.finish()
	at := slices.Index(t.doc.Pages(), t.page)
	var v version
	return tea.Batch(first, t.send(task{save: true, reread: true,
		do: func(d *doc) error {
			was, ok, err := d.back(again)
			if v = was; err == nil && !ok {
				err = errNothing
			}
			return err
		},
		after: func(t *Tab) {
			t.edits--                                                    // отмена — не правка
			if names := t.doc.Pages(); !slices.Contains(names, v.page) { // её же и переименовали
				v.page = names[min(max(at, 0), len(names)-1)]
			}
			t.show(v.page)
			if v.sel != (Range{}) {
				t.whole, t.mark, t.cur, t.none = Cells, v.sel.A, v.sel.A, false
				if v.sel.B.Row < MaxRows && v.sel.B.Col < MaxCols {
					t.cur, t.mark = v.sel.A, v.sel.B
				}
			}
		}}))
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
	first := t.finish()
	page, sel := t.page, t.selected() // в новом файле такой страницы может не быть
	t.know(data)
	t.changed, t.unsaved, t.ask, t.win = false, "", "", nil
	return tea.Batch(first, t.send(task{reread: true,
		do: func(d *doc) error { return d.replace(data, page, sel) },
		failed: func(t *Tab, err error) {
			t.fail, t.doc, t.field, t.win = reason(err), nil, nil, nil
		}}))
}

// resolve — ответ на вопрос: взять файл с диска или записать свой поверх.
func (t *Tab) resolve(theirs bool) tea.Cmd {
	data := t.clash
	if t.clash = nil; theirs {
		t.field = nil
		return t.reload(data)
	}
	t.know(data)
	t.mu.Lock()
	t.stored = nil // записать, даже если с прошлой записи ничего не менялось
	t.mu.Unlock()
	return t.send(task{save: true})
}
