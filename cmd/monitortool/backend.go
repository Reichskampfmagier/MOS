package main

import (
	"errors"
	"slices"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
)

// backend — связь окна с настоящими мониторами. Команды идут по одной и по
// порядку, окно их не ждёт. В макете его нет.
type backend struct {
	jobs   chan func()
	events <-chan struct{}

	dims  map[string]dimmer // по ID монитора
	mu    sync.Mutex
	want  map[string]int // какую яркость поставить; только последняя
	busy  map[string]bool
	light sync.WaitGroup
}

type (
	// doneMsg — команда выполнена.
	doneMsg struct{ err error }
	// triedMsg — опасное изменение применилось или нет.
	triedMsg struct{ err error }
	// liveMsg — что в sway сейчас.
	liveMsg struct {
		set monitorSet
		ws  desks
		err error
	}
	// eventMsg — sway сообщил о мониторах.
	eventMsg struct{}
	// brightMsg — яркость монитора прочитана.
	brightMsg struct {
		id      string
		percent int
	}
	// brightErrMsg — монитор не принял яркость.
	brightErrMsg struct{ err error }
)

func newBackend(events <-chan struct{}) *backend {
	b := &backend{jobs: make(chan func(), 64), events: events, dims: map[string]dimmer{}, want: map[string]int{}, busy: map[string]bool{}}
	go func() {
		for f := range b.jobs {
			f()
		}
	}()
	return b
}

// do ставит действие в очередь сразу; команда ждёт, чем оно кончилось.
func (b *backend) do(f func() error) tea.Cmd {
	res := make(chan error, 1)
	b.jobs <- func() { res <- f() }
	return func() tea.Msg { return doneMsg{<-res} }
}

// try — то же для опасного изменения: его ответ ждёт вопрос «keep?».
func (b *backend) try(was, now monitorSet) tea.Cmd {
	res := make(chan error, 1)
	b.jobs <- func() { res <- try(was, now) }
	return func() tea.Msg { return triedMsg{<-res} }
}

// read — прочитать sway, после всего, что уже в очереди.
func (b *backend) read() tea.Cmd {
	res := make(chan liveMsg, 1)
	b.jobs <- func() {
		live, _, st, _, err := current()
		res <- liveMsg{live, st.desks(), err}
	}
	return func() tea.Msg { return <-res }
}

// wait — ждать следующего события sway.
func (b *backend) wait() tea.Cmd {
	if b.events == nil {
		return nil
	}
	return func() tea.Msg {
		if _, ok := <-b.events; !ok {
			return nil
		}
		return eventMsg{}
	}
}

// forgetBright забывает мониторы, которых больше нет: подключат снова —
// яркость прочитается заново.
func (b *backend) forgetBright(mons []monitor) {
	for id := range b.dims {
		if !slices.ContainsFunc(mons, func(m monitor) bool { return m.ID == id }) {
			delete(b.dims, id)
		}
	}
}

// readBright узнаёт яркость мониторов, у которых она ещё не известна.
func (b *backend) readBright(mons []monitor) tea.Cmd {
	var cmds []tea.Cmd
	for _, mon := range mons {
		if _, asked := b.dims[mon.ID]; asked {
			continue
		}
		d := dimmerOf(mon.Output)
		b.dims[mon.ID] = d
		if d == nil {
			continue
		}
		cmds = append(cmds, func() tea.Msg {
			v, err := d.get()
			if err != nil {
				return nil
			}
			return brightMsg{mon.ID, v}
		})
	}
	return tea.Batch(cmds...)
}

// setBright ставит яркость. Монитор отвечает медленно, поэтому пока он
// занят, запоминается только последнее значение.
func (b *backend) setBright(id string, percent int) tea.Cmd {
	d := b.dims[id]
	if d == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.want[id] = percent
	if b.busy[id] {
		return nil
	}
	b.busy[id] = true
	b.light.Add(1)
	res := make(chan error, 1)
	go func() {
		defer b.light.Done()
		var err error
		for {
			b.mu.Lock()
			v, more := b.want[id]
			delete(b.want, id)
			if !more {
				b.busy[id] = false
				b.mu.Unlock()
				res <- err
				return
			}
			b.mu.Unlock()
			err = d.set(v)
		}
	}()
	return func() tea.Msg {
		if err := <-res; err != nil {
			return brightErrMsg{err}
		}
		return nil
	}
}

// apply ставит набор и проверяет, что он и правда встал: на режим, который
// монитор или видеокарта не приняли, sway всё равно отвечает «успешно».
func apply(s monitorSet) error {
	if err := swaymsg(s.outputCmds()...); err != nil {
		return err
	}
	for wait := 50 * time.Millisecond; ; wait *= 2 {
		outs, err := readOutputs()
		if err != nil {
			return err
		}
		live := fromSway(outs)
		switch {
		case !live.sameMons(s):
			return errors.New("monitors changed")
		case s.tookBy(live):
			return nil
		case wait > time.Second:
			return errors.New("the monitor did not take this setting")
		}
		time.Sleep(wait)
	}
}

// tookBy — принял ли sway то, от чего зависит картинка.
func (s monitorSet) tookBy(live monitorSet) bool {
	for i, c := range s.Conf {
		l := live.Conf[i]
		if c.On != l.On || c.On && (c.W != l.W || c.H != l.H || c.Rate != l.Rate || c.Scale != l.Scale || c.Rot != l.Rot || c.HDR != l.HDR || c.VRR != l.VRR) {
			return false
		}
	}
	return true
}

// try — опасное изменение: прежнее запоминается отдельно от сохранённого,
// заводится таймер возврата, и только потом sway получает новое. Не вышло —
// всё как было.
func try(was, now monitorSet) error {
	if err := updateStore(func(st *store) { st.Revert = &revertTo{was.key(), was.saved()} }); err != nil {
		return err
	}
	if err := arm(); err != nil {
		return err
	}
	if err := apply(now); err != nil {
		undo(was)
		return err
	}
	return nil
}

// undo возвращает прежнее. Не встало — пусть попробует ещё и таймер.
func undo(was monitorSet) error {
	if err := apply(was); err != nil {
		return err
	}
	disarm()
	return nil
}

// put — неопасное изменение: сразу в sway и в сохранённое.
func put(s monitorSet, d desks) error {
	if err := apply(s); err != nil {
		restore(lidClosed(), false) // не встало — как было; ошибка важнее та, первая
		return err
	}
	return save(s, d)
}

// clone — снимок набора: окно меняет свой дальше, пока sway занят прежним.
func (s monitorSet) clone() monitorSet {
	s.Conf = slices.Clone(s.Conf)
	return s // Mons и Blocks не правятся на месте
}
