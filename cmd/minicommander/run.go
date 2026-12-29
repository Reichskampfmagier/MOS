package main

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"

	"mos/internal/notify"
	"mos/internal/theme"
)

// Фоновые операции. Одновременно идёт не больше одной: пока она идёт,
// новую начать нельзя («busy»). Ход пишет горутина операции, читает кадр —
// без сообщений: пока открыт редактор, цикл программы стоит, а операция
// продолжается.

// errCanceled — операцию отменили (C). Это не неудача: так и просили.
var errCanceled = errors.New("canceled")

// operation — идущая операция: чем занята и сколько сделано.
type operation struct {
	start  time.Time
	cancel context.CancelFunc

	mu          sync.Mutex
	what        string // copy, move, trash…
	done, total int64  // байт; total 0 — копировать нечего, процента нет
	saving      bool   // всё скопировано, ждём, пока запишется на диск
}

func (o *operation) progress(done, total int64) {
	o.mu.Lock()
	o.done, o.total = done, total
	o.mu.Unlock()
}

func (o *operation) name(what string) {
	o.mu.Lock()
	o.what = what
	o.mu.Unlock()
}

func (o *operation) save(on bool) {
	o.mu.Lock()
	o.saving = on
	o.mu.Unlock()
}

// text — чем занята операция: «copy 43%», «move, saving», «trash».
func (o *operation) text() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	switch {
	case o.saving:
		return o.what + ", saving"
	case o.total > 0:
		return fmt.Sprintf("%s %d%%", o.what, min(o.done*100/o.total, 100))
	}
	return o.what
}

// background — то, что нельзя бросить при выходе: операция и запись в
// буфер обмена. Одно на все копии модели.
type background struct {
	mu   sync.Mutex
	op   *operation
	wg   sync.WaitGroup
	clip clipQueue
}

// cancel — отменить операцию, если она идёт.
func (b *background) cancel() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.op != nil {
		b.op.cancel()
	}
}

// stop — перед выходом из программы: операция отменена и убрала за собой
// недоделанное, буфер обмена записан.
func (b *background) stop() {
	b.cancel()
	b.wg.Wait()
	b.clip.stop()
}

// applyMsg — итог фоновой работы: меняет модель. Модель меняется только в
// Update, не из горутин.
type applyMsg func(*model)

// opDoneMsg — итог операции.
type opDoneMsg struct {
	op       *operation
	apply    func(*model)
	files    int  // сколько файлов скопировано
	canceled bool // отменили
}

const (
	// progDelay — раньше этого строка операции не появляется: короткая
	// операция не дёргает высоту окна.
	progDelay = 300 * time.Millisecond
	// opFrame — шаг перерисовки, пока идёт операция.
	opFrame = 250 * time.Millisecond
	// errHold — столько причину неудачи из фона не снимает клавиша: она
	// могла прийти под руку, когда человек занят другим.
	errHold = 1500 * time.Millisecond
)

// runOp — операция в фоне: fn работает в горутине и возвращает функцию,
// которая применит итог к модели. Окно тем временем отвечает. Без
// программы (тесты, send nil) — сразу, на месте.
func (m *model) runOp(what string, fn func(*job) func(*model)) {
	if m.send == nil {
		if apply := fn(&job{}); apply != nil {
			apply(m)
		}
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	op := &operation{start: time.Now(), cancel: cancel, what: what}
	m.op, m.now = op, op.start
	bg, send := m.bg, m.send
	bg.mu.Lock()
	bg.op = op
	bg.mu.Unlock()
	bg.wg.Add(1)
	go func() {
		j := &job{ctx: ctx, op: op}
		apply := fn(j)
		canceled := ctx.Err() != nil
		cancel()
		bg.mu.Lock()
		bg.op = nil
		bg.mu.Unlock()
		bg.wg.Done()
		send(opDoneMsg{op: op, apply: apply, files: j.files, canceled: canceled})
	}()
}

// opDone — операция кончилась: итог в модель. Просили выйти, когда она
// кончится, — выход, но только если сказать больше нечего: ошибка, вопрос и
// совпадения имён важнее. Ответ — что не вышло у этой операции.
func (m *model) opDone(msg opDoneMsg) (failure string) {
	m.op = nil
	leave := m.leave
	m.leave = stay
	if m.ask == askWait || m.ask == askCancel {
		m.dropQuestion() // спрашивали об операции, а её больше нет
		m.deaf = time.Now().Add(enterGuard)
	}
	was := m.err
	m.err = ""
	if msg.apply != nil {
		msg.apply(m)
	}
	failure = m.err
	if failure == "" && leave == stay {
		m.err = was
	}
	if m.clipDirty {
		m.clipDirty = false
		m.checkBuf()
	}
	if leave != stay && m.err == "" && m.confirm == "" && len(m.pend.collide) == 0 {
		m.leaveNow(leave)
	}
	return failure
}

// opPast — как назвать кончившуюся операцию.
var opPast = map[string]string{
	"copy": "copied", "move": "moved", "paste": "pasted", "trash": "moved to trash",
	"delete": "deleted", "restore": "restored", "undo": "undone",
}

// tellOp — сказать о конце операции уведомлением, если окно не в фокусе: об
// ошибке всегда, об удаче — если операция была долгой. Ждёт решения о
// совпадениях имён — она ещё не кончилась.
func (m model) tellOp(msg opDoneMsg, failure string) tea.Cmd {
	msg.op.mu.Lock()
	what := opPast[msg.op.what]
	msg.op.mu.Unlock()
	switch {
	case !m.blurred:
		return nil
	case failure != "":
		return func() tea.Msg { notify.Error("minicommander", failure); return nil }
	case msg.canceled || len(m.pend.collide) > 0 || time.Since(msg.op.start) < notify.Long:
		return nil
	}
	switch msg.files {
	case 0:
	case 1:
		what += " · 1 file"
	default:
		what += fmt.Sprintf(" · %d files", msg.files)
	}
	return func() tea.Msg { notify.Info("minicommander", what, ""); return nil }
}

// leaving — как выйти из программы.
type leaving int

const (
	stay      leaving = iota
	leaveQuit         // Esc, Q: терминал остаётся в своей папке
	leaveCd           // Enter: терминал переходит в папку проводника
)

// leaveOrAsk — выйти; идёт операция — вопрос «wait?»: выход после её конца.
func (m *model) leaveOrAsk(how leaving) {
	switch {
	case m.op == nil:
		m.leaveNow(how)
	case m.leave == stay:
		m.confirm, m.ask, m.askLeave = "wait?", askWait, how
	}
}

// leaveNow — выйти сейчас. Папку передать не вышло — окно остаётся и
// говорит почему.
func (m *model) leaveNow(how leaving) {
	if how == leaveCd {
		m.finish()
		return
	}
	m.quit = true
}

// busy — идёт файловая операция: новую не начинаем (словами — почему).
func (m *model) busy() bool {
	if m.op != nil {
		m.err = "busy"
		return true
	}
	return false
}

// opShown — видна ли строка операции: не сразу (progDelay), но если о ней
// спрашивают или её ждут — сразу.
func (m model) opShown() bool {
	return m.op != nil && (m.now.Sub(m.op.start) >= progDelay ||
		m.ask == askWait || m.ask == askCancel || m.leave != stay)
}

// report — причина неудачи фоновой работы: видна не меньше errHold, даже
// если человек в это время нажимает клавиши. Пусто — неудачи нет.
func (m *model) report(text string) {
	if text == "" {
		return
	}
	m.err = text
	if m.send != nil {
		m.errUntil = time.Now().Add(errHold)
	}
}

// seen — человек что-то сделал: прошлую ошибку он видел.
func (m *model) seen() {
	if !time.Now().Before(m.errUntil) {
		m.err = ""
	}
}

// fails — неудачи одной операции: первая причина и сколько их всего.
// Отмена — не неудача.
type fails struct {
	first error
	n     int
}

func (f *fails) add(err error) {
	if err == nil || errors.Is(err, errCanceled) {
		return
	}
	if f.n++; f.first == nil {
		f.first = err
	}
}

// text — «причина: имя» или «3 failed: причина: имя»; неудач нет — пусто.
func (f fails) text() string {
	switch f.n {
	case 0:
		return ""
	case 1:
		return say(f.first)
	}
	return fmt.Sprintf("%d failed: %s", f.n, say(f.first))
}

// opStyles — стили строки операции: оранжевый мигает каждые полсекунды.
func (m model) opStyles() theme.Styles { return m.st.Pulse(m.now) }
