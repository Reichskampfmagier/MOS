package main

import (
	"fmt"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"mos/internal/theme"
)

// Специальная вставка — Ctrl+P в тексте, только в write: меню у курсора с датой,
// временем, датой со временем и таблицей (notetable.go): она встаёт сразу. Выбор
// остального открывает на месте меню поле с нынешним
// значением (правила — как у даты в таблице, datefield.go), вставляет Enter:
//
//	┌─ insert ─────────────────────────┐
//	│ › d date         2026-12-26      │      2026-12-26
//	│   t time         10:42           │  →  ┌─ December 2026 ─────── ‹ › ─┐
//	│   n date + time  2026-12-26 10:42│     │ Mo  Tu  We  Th  Fr  Sa  Su  │
//	│   b table        3 × 2           │
//	└──────────────────────────────────┘
//
// Пока значение не меняли, оно идёт: вставляется время нажатия Enter. Текст
// изменился снаружи — вставка закрывается: курсор уже может стоять не там.

// insertKind — что вставляют.
type insertKind int

const (
	insertDate insertKind = iota
	insertTime
	insertBoth
	insertTable
)

type insertItem struct {
	key, name string
	kind      insertKind
}

var insertItems = []insertItem{{"d", "date", insertDate}, {"t", "time", insertTime}, {"n", "date + time", insertBoth}, {"b", "table", insertTable}}

// insertion — открытая вставка: меню, а с date — поле.
type insertion struct {
	sel    int // пункт под курсором
	date   *dateField
	fixed  bool      // значение меняли: больше не идёт
	picked time.Time // когда выбрана часть: мигание
	path   string    // файл
}

// nvimInsertGoneMsg — текст изменился, пока вставка открыта (textkeys.lua); late — Enter
// уже нажали, и вставленного нет.
type nvimInsertGoneMsg struct{ late bool }

// insertNow — часы; тесты подменяют их.
var insertNow = time.Now

// shows — что показано у пункта справа: что он вставит.
func (it insertItem) shows(now time.Time) string {
	if it.kind == insertTable {
		return "3 × 2"
	}
	return it.field(now).text()
}

func (it insertItem) field(now time.Time) *dateField {
	f := &dateField{iso: true, clock: it.kind == insertTime, hover: -1, today: midnight(now.Year(), now.Month(), now.Day())}
	f.toNow(now)
	f.time, f.block = it.kind != insertDate, dateDay
	if f.clock {
		f.block = dateHour
	}
	return f
}

// text — что встанет в текст.
func (f *dateField) text() string {
	d := f.day()
	if f.clock {
		return fmt.Sprintf("%02d:%02d", d.Hour, d.Minute)
	}
	return d.String()
}

// follow — значение, которое не меняли, идёт за часами; листать календарь это не мешает.
func (in *insertion) follow(now time.Time) {
	if f := in.date; f != nil && !in.fixed {
		month := f.month
		f.toNow(now)
		f.today, f.month = midnight(now.Year(), now.Month(), now.Day()), month
	}
}

// canInsert — вставлять есть куда.
func (m model) canInsert() bool {
	return m.open && m.focus == focusEditor && m.write() && hasText(m.file) && m.table() == "" && !m.graphOn() &&
		!m.inConflict() && m.ed != nil && !m.nvimDown && m.scr != nil && !m.scr.cmdLineOn() && !m.layout().small
}

// openInsert — Ctrl+P в редакторе; ok — false: клавиша не наша.
func (m model) openInsert(k string) (_ model, _ tea.Cmd, ok bool) {
	if k != "ctrl+p" || m.scr != nil && (m.scr.cmdLineOn() || m.scr.pum != nil) { // там это — предыдущий вариант
		return m, nil, false
	}
	if !m.canInsert() {
		return m, nil, true
	}
	m.insert, m.help, m.err, m.now = &insertion{path: m.file}, false, "", time.Now()
	m.scr.clearMessages()
	m.ed.lua("lagezentrum_insert_open()")
	return m, m.startTick(), true
}

// closeInsert — закрыть, ничего не вставив.
func (m model) closeInsert() model {
	if m.insert != nil {
		m.insert = nil
		if m.ed != nil {
			m.ed.lua("lagezentrum_insert_close()")
		}
	}
	return m
}

// checkInsert — вставлять стало некуда: другой файл, зона, режим.
func (m model) checkInsert() model {
	if m.insert != nil && (!m.canInsert() || m.file != m.insert.path || m.prefs.open) {
		return m.closeInsert()
	}
	return m
}

// insertKey — клавиша, пока вставка открыта.
func (m model) insertKey(msg tea.KeyPressMsg, k string) (model, tea.Cmd) {
	in := m.insert
	if m.help { // вставка под помощью не видна: клавиши — не ей
		if k == "esc" || k == "backspace" {
			m.help = false
		}
		return m, nil
	}
	if msg.IsRepeat && (k == "enter" || k == "ctrl+p") { // клавишу держат: открыть и сразу вставить — не то
		return m, nil
	}
	if k == "ctrl+p" {
		return m.closeInsert(), nil
	}
	if in.date != nil {
		return m.insertDateKey(msg, k), nil
	}
	n := len(insertItems)
	switch k {
	case "esc", "backspace":
		return m.closeInsert(), nil
	case "up":
		in.sel = (in.sel + n - 1) % n
	case "down":
		in.sel = (in.sel + 1) % n
	case "enter", "f":
		return m.insertPick(in.sel), nil
	default:
		for i, it := range insertItems {
			if k == it.key {
				return m.insertPick(i), nil
			}
		}
	}
	return m, nil
}

// insertPick — выбран пункт i: таблица встаёт сразу, у остального открывается поле.
func (m model) insertPick(i int) model {
	if insertItems[i].kind != insertTable {
		m.insert.pick(i)
		return m
	}
	m.insert = nil
	if !m.ed.lua("lagezentrum_table_new(...)", m.notes.wait()) {
		m.notes.waiting = 0 // ответа не будет
		m.err = "nvim: " + errLost.Error()
	}
	return m
}

// pick — открыть поле пункта i.
func (in *insertion) pick(i int) {
	in.sel, in.fixed, in.picked = i, false, time.Now()
	in.date = insertItems[i].field(insertNow())
}

// insertDateKey — клавиша в поле.
func (m model) insertDateKey(msg tea.KeyPressMsg, k string) model {
	in, f := m.insert, m.insert.date
	was := f.text()
	switch k {
	case "esc":
		in.date = nil
		return m
	case "enter":
		in.follow(insertNow())
		m.insert = nil
		if !m.ed.lua("lagezentrum_insert(...)", f.text()) {
			m.err = "nvim: " + errLost.Error()
		}
		return m
	case "d":
		in.fixed = false
		in.follow(insertNow())
		f.show()
		in.picked = time.Now()
		return m
	case "backspace":
		f.erase()
	case "ctrl+backspace", "alt+backspace": // пустым значение не бывает
		return m
	default:
		if !f.key(msg, k) {
			return m
		}
	}
	in.fixed = in.fixed || f.typed || f.text() != was
	in.picked = time.Now()
	return m
}

func (m model) insertHints() []theme.KeyHint {
	if m.insert.date == nil {
		return []theme.KeyHint{{Key: "↑↓", Do: "move"}, {Key: "enter/f", Do: "pick"}, {Key: "esc", Do: "close"}}
	}
	return []theme.KeyHint{{Key: "←→", Do: "part"}, {Key: "↑↓", Do: "change"}, {Key: "d", Do: "now"},
		{Key: "enter", Do: "insert"}, {Key: "esc", Do: "back"}}
}

// ——— Вид ———

// insertBox — меню и его место, от угла редактора.
func (m model) insertBox(st theme.Styles, l layout) (box []string, x, y int) {
	items := make([]winItem, len(insertItems))
	for i, it := range insertItems {
		items[i] = winItem{key: it.key, name: pad(it.name, 13) + it.shows(insertNow()), plain: true}
	}
	box = winBox(st, "insert", items, m.insert.sel)
	x, y = m.caretPlace(l, lipgloss.Width(box[0]), len(box))
	return box, x, y
}

// insertPlace — где поле, шириной w, и календарь (cal — он есть): под строкой с
// курсором, не влезли — над ней, в низком окне календарь — как получится.
func (m model) insertPlace(l layout) (x, y, w, cx, cy int, cal bool) {
	f := m.insert.date
	w = f.width()
	if f.clock {
		x, y = m.caretPlace(l, w, 1)
		return x, y, w, 0, 0, false
	}
	x, y = m.caretPlace(l, max(w, calW), 1+calH)
	switch row := m.scr.row; {
	case row+1+1+calH <= l.h:
		return x, y, w, x, y + 1, calW <= l.editW
	case row >= 1+calH:
		return x, row - 1, w, x, row - 1 - calH, calW <= l.editW
	}
	x, y = m.caretPlace(l, w, 1)
	cx, cy, cal = calPlace(l, x, y, w)
	return x, y, w, cx, cy, cal
}

// insertOverlay — меню или поле поверх строк редактора.
func (m model) insertOverlay(st theme.Styles, l layout, rows []string) []string {
	in := m.insert
	if in.date == nil {
		box, x, y := m.insertBox(st, l)
		return overlay(rows, box, x, y, l.editW)
	}
	x, y, w, cx, cy, cal := m.insertPlace(l)
	if cal {
		rows = overlay(rows, in.date.calendar(st), cx, cy, l.editW)
	}
	return overlay(rows, []string{in.date.line(st, m.now, in.picked, w)}, x, y, l.editW)
}

// ——— Мышь ———

// insertSpot — что под мышью в открытом поле: часть (-1 — нет), клетка календаря (-1 —
// нет), куда листает стрелка; hit — попали в поле или календарь.
func (m model) insertSpot(ms tea.Mouse) (part, cell, turn int, hit bool) {
	l := m.layout()
	mx, my := ms.X-l.editX, ms.Y-1
	x, y, w, cx, cy, cal := m.insertPlace(l)
	if my == y && mx >= x && mx < x+w {
		return m.insert.date.partIn(mx - x), -1, 0, true
	}
	if cal {
		cell, turn, hit = calSpotAt(cx, cy, mx, my)
		return -1, cell, turn, hit
	}
	return -1, -1, 0, false
}

// insertClick — щелчок: пункт открывает поле, число или часть — выбирает, мимо —
// закрывает; в текст ничего не вставляет.
func (m model) insertClick(ms tea.Mouse) model {
	in := m.insert
	if m.help {
		return m
	}
	if in.date == nil {
		l := m.layout()
		box, x, y := m.insertBox(m.st, l)
		mx, my := ms.X-l.editX-x, ms.Y-1-y
		if mx < 0 || mx >= lipgloss.Width(box[0]) || my < 0 || my >= len(box) {
			return m.closeInsert()
		}
		if my >= 1 && my <= len(insertItems) && ms.Button == tea.MouseLeft {
			return m.insertPick(my - 1)
		}
		return m
	}
	part, cell, turn, hit := m.insertSpot(ms)
	switch {
	case !hit:
		return m.closeInsert()
	case ms.Button != tea.MouseLeft:
	case part >= 0:
		in.date.pick(part)
		in.picked = time.Now()
	case cell >= 0:
		if in.date.choose(cell) {
			in.fixed, in.date.typed = true, false
			in.date.show()
		}
	default:
		in.date.scroll(turn)
	}
	return m
}

// insertWheel — колесо: над календарём — месяцы, над частью — она сама.
func (m model) insertWheel(ms tea.Mouse) {
	d := map[tea.MouseButton]int{tea.MouseWheelUp: -1, tea.MouseWheelDown: 1}[ms.Button]
	in := m.insert
	if in.date == nil || d == 0 || m.help {
		return
	}
	switch part, _, _, hit := m.insertSpot(ms); {
	case part >= 0:
		in.date.pick(part)
		in.date.step(-d)
		in.fixed, in.picked = true, time.Now()
	case hit:
		in.date.scroll(d)
	}
}

// insertHover — число календаря под мышью.
func (m model) insertHover(ms tea.Mouse) {
	if f := m.insert.date; f != nil {
		_, f.hover, _, _ = m.insertSpot(ms)
	}
}
