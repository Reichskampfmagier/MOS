package main

import (
	"time"

	tea "charm.land/bubbletea/v2"

	"mos/internal/database"
	"mos/internal/theme"
)

// Время блока журнала (bericht.go) меняется на своём месте, слева от листа: ← в
// самом начале блока или щелчок по времени. Правила — как у даты в таблице
// (datefield.go), только части идут как в файле: год-месяц-число часы:минуты.
// Видны они всегда все: иначе запись после полуночи не исправить.
//
// Enter сохраняет, Esc и → после минут оставляют как было. Блок с новым временем
// сам встаёт на своё место — это делает bericht.lua, одним шагом отмены.

// stampEdit — время, которое сейчас меняют.
type stampEdit struct {
	date   *dateField
	picked time.Time // когда выбрана часть: мигание
	path   string    // файл
	line   int       // строка границы в тексте, с 0; -1 — над текстом её ещё нет
	was    string    // время в файле; "" — его нет
}

// nvimStampMsg — в Neovim перешли во время блока (bericht.lua).
type nvimStampMsg struct {
	path string
	line int
	was  string
}

// nvimStaleMsg — время не поставлено: блока на том месте уже нет.
type nvimStaleMsg struct{}

// nvimStalePropsMsg — то же со свойствами файла (propedit.go).
type nvimStalePropsMsg struct{}

// stampPasteMsg — буфер обмена прочитан для поля in.
type stampPasteMsg struct {
	in   *stampEdit
	text string
}

// newStampField — ввод времени was; его нет — тускло видно нынешнее, как в пустой
// ячейке с датой. Начинается с часов, а где видна только дата — с числа.
func newStampField(was, format string, now time.Time) *dateField {
	f := newDateField(database.Value{was}, now)
	f.iso = true
	if f.state == dateGhost {
		f.toNow(now)
		f.state = dateGhost
	}
	f.time, f.block = true, dateHour
	if format == stampDate {
		f.block = dateDay
	}
	return f
}

// toNow — нынешние дата и время.
func (f *dateField) toNow(now time.Time) {
	f.begin()
	f.v = [dateParts]int{now.Day(), int(now.Month()), now.Year(), now.Hour(), now.Minute()}
	f.typed = false
	f.show()
}

// stampOpen — открыть ввод.
func (m model) stampOpen(msg nvimStampMsg) (model, tea.Cmd) {
	p := m.relFile(msg.path)
	if !m.open || !m.write() || m.focus != focusEditor || p != m.file || m.menu || m.format.open || m.insert != nil || m.bset != nil || m.inConflict() {
		return m, nil
	}
	now := time.Now()
	m.stamp = &stampEdit{date: newStampField(msg.was, m.lookOf(p).format, now), picked: now, path: p, line: msg.line, was: msg.was}
	m.now, m.err = now, ""
	return m, m.startTick()
}

// checkStamp — вводить больше некуда: открыт другой файл, текст не изменить.
func (m model) checkStamp() model {
	if s := m.stamp; s != nil && (!m.open || !m.write() || m.file != s.path || m.nvimDown || m.inConflict() || m.focus != focusEditor) {
		m.stamp = nil
	}
	return m
}

// stampSave — закрыть ввод и записать время; changed — оно другое.
func (m model) stampSave() (_ model, changed bool) {
	s := m.stamp
	m.stamp = nil
	if s.date.state != dateSet {
		return m, false
	}
	to := s.date.day().String()
	if to == s.was || m.ed == nil || m.nvimDown {
		return m, false
	}
	if !m.ed.lua("lagezentrum_restamp(...)", s.line, s.was, to) {
		m.err = "nvim: " + errLost.Error()
	}
	return m, true
}

// stampKey — клавиша, пока меняют время.
func (m model) stampKey(msg tea.KeyPressMsg, k string) (model, tea.Cmd) {
	s, d := m.stamp, m.stamp.date
	switch k {
	case "esc":
		m.stamp, m.err = nil, ""
		return m, nil
	case "enter":
		d.take()
		m, _ = m.stampSave()
		return m, nil
	case "ctrl+c":
		return m, copyText(d.day().String())
	case "ctrl+v":
		return m, func() tea.Msg {
			text, err := clipPaste()
			if err != nil {
				return clipErrMsg{err}
			}
			return stampPasteMsg{s, text}
		}
	case "right":
		if d.block == dateMinute { // дальше — текст
			m.stamp = nil
			return m, nil
		}
		d.move(1)
	case "backspace":
		d.begin()
		d.erase()
	case "d":
		d.toNow(time.Now())
	case "ctrl+backspace", "alt+backspace", "t": // у блока время есть всегда
		return m, nil
	default:
		if !d.key(msg, k) {
			return m, nil
		}
	}
	m.err, s.picked = "", time.Now()
	return m, nil
}

// stampPaste — вставить время целиком; в тексте нет даты со временем — ничего.
func (m model) stampPaste(p stampPasteMsg) model {
	x := stampRe.FindStringSubmatch(p.text)
	if m.stamp == nil || m.stamp != p.in || x == nil {
		return m
	}
	m.stamp.date.set(database.Value{x[1] + " " + x[2]}) // не бывает такого дня — прежнее
	m.stamp.picked = time.Now()
	return m
}

func stampHints() []theme.KeyHint {
	return []theme.KeyHint{{Key: "←→", Do: "part"}, {Key: "↑↓", Do: "change"}, {Key: "d", Do: "now"},
		{Key: "enter", Do: "save"}, {Key: "esc", Do: "cancel"}}
}

// ——— Вид ———

// gap — зазор между временем и текстом, когда слева от текста n клеток.
func (s stampLook) gap(n int) int { return max(min(StampGap, n-s.w), 0) }

// stampX — столбец экрана, с которого стоит время у колонки l; from — где
// начинается место слева от неё.
func (l layout) stampX() (x, from int) {
	from = l.editX
	if l.two && l.textX > l.sep {
		from = l.sep + 1
	}
	return max(l.textX-l.look.gap(l.textX-from)-l.look.w, from), from
}

// stampPlace — где поле, от угла редактора: минуты стоят там же, где стояли в
// тексте; слева тесно — поле ложится на начало строки.
func (m model) stampPlace(l layout) (x, y, w int, ok bool) {
	if m.stamp == nil || m.scr == nil || l.small {
		return 0, 0, 0, false
	}
	w = m.stamp.date.width()
	sx, from := l.stampX()
	x = max(sx+l.look.w+1-w, from) - l.editX
	for r, b := range m.scr.blocks(l, true) {
		if b.mine {
			return x, r, w, true
		}
	}
	return 0, 0, 0, false
}

// stampOverlay — поле и календарь поверх строк редактора.
func (m model) stampOverlay(st theme.Styles, l layout, rows []string) []string {
	x, y, w, ok := m.stampPlace(l)
	if !ok {
		return rows
	}
	f := m.stamp.date
	rows = overlay(rows, []string{f.line(st, m.now, m.stamp.picked, w)}, x, y, l.editW)
	if cx, cy, ok := calPlace(l, x, y, w); ok {
		rows = overlay(rows, f.calendar(st), cx, cy, l.editW)
	}
	return rows
}

// ——— Мышь ———

// stampAt — время под мышью: его строка и колонка, где оно стоит.
func (m model) stampAt(x, y int) (l layout, row int, ok bool) {
	l, row, _, ok = m.gridAt(x, y)
	if !ok || !m.write() || m.scr == nil || m.scr.cmdLineOn() {
		return l, row, false
	}
	sx, _ := l.stampX()
	if x < sx-1 || x > sx+l.look.w {
		return l, row, false
	}
	lines := m.scr.blocks(l, false)
	return l, row, row < len(lines) && lines[row].stamp != ""
}

// stampPick — щелчок по времени: курсор встаёт в начало его блока, и открывается
// ввод (nvimStampMsg).
func (m model) stampPick(ms tea.Mouse) bool {
	l, row, ok := m.stampAt(ms.X, ms.Y)
	return ok && m.ed != nil && m.ed.lua("lagezentrum_stamp_at(...)", row, l.gridX)
}

// stampClick — щелчок, пока меняют время. Мимо — время сохраняется, и щелчок идёт
// дальше (done — false). Но блок уехал на другое место — в тексте под мышью уже
// не то, по чему щёлкали: тогда только сохранить.
func (m model) stampClick(ms tea.Mouse) (_ model, done bool) {
	l, f := m.layout(), m.stamp.date
	if x, y, w, ok := m.stampPlace(l); ok {
		mx, my := ms.X-l.editX, ms.Y-1
		if cx, cy, ok := calPlace(l, x, y, w); ok {
			if cell, turn, in := calSpotAt(cx, cy, mx, my); in {
				if ms.Button != tea.MouseLeft {
					return m, true
				}
				if f.scroll(turn); cell >= 0 && f.choose(cell) {
					m, _ = m.stampSave()
				}
				return m, true
			}
		}
		if my == y && mx >= x && mx < x+w {
			if ms.Button == tea.MouseLeft {
				f.pick(f.partIn(mx - x))
				m.stamp.picked = time.Now()
			}
			return m, true
		}
	}
	_, _, _, text := m.gridAt(ms.X, ms.Y)
	m, changed := m.stampSave()
	return m, changed && text
}

// stampWheel — колесо: над календарём — месяцы, над частью времени — она сама.
func (m model) stampWheel(ms tea.Mouse) {
	d := map[tea.MouseButton]int{tea.MouseWheelUp: -1, tea.MouseWheelDown: 1}[ms.Button]
	l, f := m.layout(), m.stamp.date
	x, y, w, ok := m.stampPlace(l)
	if !ok || d == 0 {
		return
	}
	mx, my := ms.X-l.editX, ms.Y-1
	if cx, cy, ok := calPlace(l, x, y, w); ok {
		if _, _, in := calSpotAt(cx, cy, mx, my); in {
			f.scroll(d)
			return
		}
	}
	if my == y && mx >= x && mx < x+w {
		f.pick(f.partIn(mx - x))
		f.step(-d)
		m.stamp.picked = time.Now()
	}
}

// stampHover — число календаря под мышью.
func (m model) stampHover(ms tea.Mouse) {
	l, f := m.layout(), m.stamp.date
	f.hover = -1
	if x, y, w, ok := m.stampPlace(l); ok {
		if cx, cy, ok := calPlace(l, x, y, w); ok {
			f.hover, _, _ = calSpotAt(cx, cy, ms.X-l.editX, ms.Y-1)
		}
	}
}
