package main

import (
	"fmt"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"mos/internal/database"
	"mos/internal/theme"
)

// Ввод даты в ячейке: блоки «число-месяц-год» и, если нужно, время. Правила —
// как у времени в clock: ←/→ — соседний блок, ↑/↓ — на один по кругу, цифра
// встаёт справа и сдвигает прежние влево, больше предела — предел. Под ячейкой —
// календарь: щелчок по числу выбирает его, колесо листает месяцы.
//
// Год бывает неизвестен (день рождения без года): тогда вместо него «----», а в
// календаре — просто числа месяца.

// Блоки даты, слева направо.
const (
	dateDay = iota
	dateMonth
	dateYear
	dateHour
	dateMinute
	dateParts
)

// dateState — что будет, если сохранить.
type dateState int

const (
	dateGhost   dateState = iota // даты не было и ещё не вводили: тускло видна сегодняшняя, её берёт Enter
	dateSet                      // эта дата
	dateCleared                  // стёрта
)

type dateField struct {
	v     [dateParts]int
	time  bool // со временем
	iso   bool // части как в файле: год-месяц-число часы:минуты (berichttime.go)
	clock bool // видны только часы и минуты (insert.go)
	state dateState
	was   database.Day // что стояло; нулевая — ничего или не дата
	full  bool         // что-то стояло

	block int
	typed bool // в блок уже вводили

	today time.Time // полночь
	month time.Time // первое число месяца в календаре
	hover int       // клетка календаря под мышью; -1 — нет
}

func newDateField(v database.Value, now time.Time) *dateField {
	f := &dateField{today: midnight(now.Year(), now.Month(), now.Day()), full: !v.Empty(), hover: -1}
	f.fromToday()
	if len(v) == 1 {
		if d, ok := database.ParseDate(v[0]); ok {
			f.was = d
			f.set(v)
		}
	}
	return f
}

// midnight — день; часовой пояс у дней ни при чём.
func midnight(y int, m time.Month, d int) time.Time { return time.Date(y, m, d, 0, 0, 0, 0, time.UTC) }

// fromToday — в блоках сегодняшнее число.
func (f *dateField) fromToday() {
	f.v = [dateParts]int{f.today.Day(), int(f.today.Month()), f.today.Year()}
	f.time, f.block, f.typed = false, 0, false
	f.show()
}

// set — дата v целиком.
func (f *dateField) set(v database.Value) {
	if len(v) != 1 {
		return
	}
	if d, ok := database.ParseDate(v[0]); ok {
		f.v = [dateParts]int{d.Day, int(d.Month), d.Year, d.Hour, d.Minute}
		f.time, f.state, f.typed = d.Time, dateSet, false
		f.block = min(f.block, f.last())
		f.show()
	}
}

// last — номер последнего блока.
func (f *dateField) last() int {
	if f.time {
		return dateMinute
	}
	return dateYear
}

// order — части слева направо.
func (f *dateField) order() []int {
	if f.clock {
		return []int{dateHour, dateMinute}
	}
	if f.iso {
		return []int{dateYear, dateMonth, dateDay, dateHour, dateMinute}[:f.last()+1]
	}
	return []int{dateDay, dateMonth, dateYear, dateHour, dateMinute}[:f.last()+1]
}

// monthDays — сколько дней в месяце; год неизвестен — 29 февраля годится.
func monthDays(year, month int) int {
	if year == 0 {
		year = 2000
	}
	return midnight(year, time.Month(month)+1, 0).Day()
}

// day — дата, какой она станет: числа больше месяца не бывает.
func (f *dateField) day() database.Day {
	d := database.Day{Year: f.v[dateYear], Month: time.Month(max(f.v[dateMonth], 1))}
	if f.iso && d.Year == 0 { // у блока журнала год есть всегда
		d.Year = f.today.Year()
	}
	d.Day = min(max(f.v[dateDay], 1), monthDays(d.Year, int(d.Month)))
	if d.Year > 0 && f.time { // без года времени не бывает
		d.Time, d.Hour, d.Minute = true, f.v[dateHour], f.v[dateMinute]
	}
	return d
}

// settle — блок введён: в блоках — та дата, какой она станет.
func (f *dateField) settle() {
	d := f.day()
	f.v = [dateParts]int{d.Day, int(d.Month), d.Year, d.Hour, d.Minute}
	f.time, f.typed = d.Time, false
	f.block = min(f.block, f.last())
}

// show — в календаре месяц даты.
func (f *dateField) show() {
	d := f.day()
	year := d.Year
	if year == 0 {
		year = f.today.Year()
	}
	f.month = midnight(year, d.Month, 1)
}

// move — к блоку на d правее, без перехода по кругу.
func (f *dateField) move(d int) {
	o := f.order()
	f.pick(o[min(max(slices.Index(o, f.block)+d, 0), len(o)-1)])
}

// pick — выбрать блок. Число больше, чем в месяце, видно, пока месяц не введён:
// 31, потом 12 — не 28.
func (f *dateField) pick(block int) {
	if f.block != dateDay || f.iso { // там месяц — раньше числа
		f.settle()
	}
	f.v[dateDay] = max(f.v[dateDay], 1)
	f.block, f.typed = min(max(block, 0), f.last()), false
}

// begin — дату меняют: теперь она есть.
func (f *dateField) begin() { f.state = dateSet }

// step — значение блока на d больше, по кругу; годы — нет.
func (f *dateField) step(d int) {
	f.begin()
	f.settle()
	wrap := func(v, from, n int) int { return ((v-from+d)%n+n)%n + from }
	v := &f.v[f.block]
	switch f.block {
	case dateDay:
		*v = wrap(*v, 1, monthDays(f.v[dateYear], f.v[dateMonth]))
	case dateMonth:
		*v = wrap(*v, 1, 12)
	case dateYear:
		if *v == 0 { // года не было — от нынешнего
			*v = f.today.Year()
		} else {
			*v = min(max(*v+d, 1), 9999)
		}
	case dateHour:
		*v = wrap(*v, 0, 24)
	case dateMinute:
		*v = wrap(*v, 0, 60)
	}
	f.settle()
	f.show()
}

var dateMax = [dateParts]int{31, 12, 9999, 23, 59}

// digit — цифра: первая — вместо того, что стояло, следующие — справа от неё.
func (f *dateField) digit(d int) {
	f.begin()
	v, room := d, 100
	if f.block == dateYear {
		room = 10000
	}
	if f.typed {
		v = (f.v[f.block]*10 + d) % room
	}
	f.v[f.block], f.typed = min(v, dateMax[f.block]), true
	f.show()
}

// erase — стереть последнюю цифру блока; у года — до «----»: года нет.
func (f *dateField) erase() {
	if f.state != dateSet {
		f.clear()
		return
	}
	f.v[f.block], f.typed = f.v[f.block]/10, true
	f.show()
}

// clear — стереть дату.
func (f *dateField) clear() {
	f.fromToday()
	f.state = dateCleared
}

// now — сегодня.
func (f *dateField) now() {
	f.begin()
	f.v[dateDay], f.v[dateMonth], f.v[dateYear], f.typed = f.today.Day(), int(f.today.Month()), f.today.Year(), false
	f.show()
}

// toggleTime — добавить время или убрать.
func (f *dateField) toggleTime() {
	f.begin()
	f.settle()
	if f.time = !f.time; f.time {
		if f.v[dateYear] == 0 {
			f.v[dateYear] = f.today.Year()
		}
		f.block = dateHour
	}
	f.block = min(f.block, f.last())
	f.show()
}

// value — что сохранить; ok — false: ничего не меняли.
func (f *dateField) value() (v database.Value, ok bool) {
	switch d := f.day(); f.state {
	case dateGhost:
		return nil, false
	case dateCleared:
		return nil, f.full
	default:
		return database.Value{d.String()}, d != f.was
	}
}

// saveDate — закрыть ввод и записать дату.
func (m model) saveDate(t *table) (model, tea.Cmd) {
	f := t.field
	t.closeCell()
	if v, ok := f.date.value(); ok {
		return m.setCell(t, f.key, f.name, v, "")
	}
	return m, nil
}

// dateKey — клавиша при вводе даты; ok — false: общая для всех полей.
func (m model) dateKey(t *table, msg tea.KeyPressMsg, k string) (model, tea.Cmd, bool) {
	f, d := t.field, t.field.date
	switch k {
	case "esc", "tab", "shift+tab", "ctrl+v":
		return m, nil, false
	case "enter":
		d.take()
		m, cmd, _ := m.saveCell(t)
		return m, cmd, true
	case "ctrl+c":
		if d.state == dateCleared {
			return m, nil, true
		}
		s, _ := dateText(d.day().String())
		return m, copyText(s), true
	case "backspace":
		d.erase()
	case "ctrl+backspace", "alt+backspace":
		d.clear()
	case "d":
		d.now()
	case "t":
		d.toggleTime()
	default:
		if !d.key(msg, k) {
			return m, nil, true // прочее дате не нужно
		}
	}
	m.err, f.picked = "", time.Now()
	return m, nil, true
}

// key — клавиша, которая ходит по частям и меняет их; ok — false: не такая.
func (f *dateField) key(msg tea.KeyPressMsg, k string) bool {
	o := f.order()
	switch k {
	case "left":
		f.move(-1)
	case "right", ".", ",", "/", "-", ":", "space":
		f.move(1)
	case "home":
		f.pick(o[0])
	case "end":
		f.pick(o[len(o)-1])
	case "up":
		f.step(1)
	case "down":
		f.step(-1)
	default:
		n := msg.Text
		switch {
		case len(n) == 1 && n[0] >= '0' && n[0] <= '9':
			f.digit(int(n[0] - '0'))
		case len(n) == 1 && strings.Contains(".,/-: ", n):
			f.move(1)
		default:
			return false
		}
	}
	return true
}

// take — Enter: сегодняшнюю, видную тускло, берут.
func (f *dateField) take() {
	if f.state == dateGhost {
		f.begin()
	}
}

// ——— Вид ———

// width — место под блоки с полями по знаку.
func (f *dateField) width() int {
	if f.clock {
		return 7
	}
	if f.time {
		return 18
	}
	return 12
}

// dateAt — с какого знака поля начинается блок и сколько в нём знаков.
var dateAt = [dateParts][2]int{{1, 2}, {4, 2}, {7, 4}, {12, 2}, {15, 2}}

// stampAt — то же у времени блока журнала.
var stampAt = [dateParts][2]int{{9, 2}, {6, 2}, {1, 4}, {12, 2}, {15, 2}}

// at — место части i в поле.
func (f *dateField) at(i int) (x, n int) {
	if f.clock {
		return 1 + 3*(i-dateHour), 2
	}
	if f.iso {
		return stampAt[i][0], stampAt[i][1]
	}
	return dateAt[i][0], dateAt[i][1]
}

// partIn — часть у знака x поля.
func (f *dateField) partIn(x int) int {
	o := f.order()
	part := o[0]
	for _, i := range o {
		if from, _ := f.at(i); x >= from {
			part = i
		}
	}
	return part
}

// line — поле шириной w: выбранный блок — на фоне ярче и мигает.
func (f *dateField) line(st theme.Styles, now, picked time.Time, w int) string {
	bg := lipgloss.NewStyle().Background(st.MarkBg[theme.Inactive])
	fg := st.Gray[2]
	if f.state == dateGhost {
		fg = st.Gray[1]
	}
	s := bg.Render(" ")
	o, seps := f.order(), []string{"-", "-", " ", ":"}
	if f.clock {
		seps = seps[3:]
	}
	for k, i := range o {
		_, n := f.at(i)
		text := fmt.Sprintf("%0*d", n, f.v[i])
		if f.state == dateCleared || i == dateYear && f.v[i] == 0 {
			text = strings.Repeat("-", n)
		}
		b := bg.Foreground(fg)
		if i == f.block {
			b = b.Background(st.ButtonBgOn[theme.Inactive]).Foreground(st.Blink(now, picked))
		}
		s += b.Render(text)
		if k < len(o)-1 {
			s += bg.Foreground(st.Gray[1]).Render(seps[k])
		}
	}
	return s + bg.Render(strings.Repeat(" ", max(w-lipgloss.Width(s), 0)))
}

func (f *dateField) hints() []theme.KeyHint {
	do := "add time"
	if f.time {
		do = "no time"
	}
	return []theme.KeyHint{{Key: "←→", Do: "part"}, {Key: "↑↓", Do: "change"}, {Key: "d", Do: "today"}, {Key: "t", Do: do},
		{Key: "ctrl+backspace", Do: "clear"}}
}

// ——— Календарь ———

// Клетка числа — 4 знака; недель всегда шесть, чтобы окно под мышью не меняло
// высоту от месяца к месяцу.
const (
	calCellW = 4
	calWeeks = 6
	calInner = 7 * calCellW
	calW     = calInner + 2
	calH     = calWeeks + 3 // рамка и дни недели
)

// cell — день в клетке i и из этого ли он месяца; год неизвестен — дней недели
// нет, первое число — в первой клетке, соседних месяцев не видно (ok — false).
func (f *dateField) cell(i int) (day time.Time, in, ok bool) {
	if f.v[dateYear] == 0 {
		return f.month.AddDate(0, 0, i), true, i < monthDays(0, int(f.month.Month()))
	}
	day = f.month.AddDate(0, 0, i-theme.DayIndex(f.month.Weekday()))
	return day, day.Month() == f.month.Month(), day.Year() > 0 && day.Year() <= 9999
}

// number — число в клетке i: 29 февраля есть и там, где год неизвестен.
func (f *dateField) number(i int) (month time.Month, day int, ok bool) {
	d, _, ok := f.cell(i)
	if f.v[dateYear] == 0 {
		return f.month.Month(), i + 1, ok
	}
	return d.Month(), d.Day(), ok
}

// scroll — календарь на d месяцев дальше; дата прежняя.
func (f *dateField) scroll(d int) {
	if to := f.month.AddDate(0, d, 0); to.Year() > 0 && to.Year() <= 9999 {
		f.month = to
	}
}

// choose — число из клетки i.
func (f *dateField) choose(i int) bool {
	month, day, ok := f.number(i)
	if !ok {
		return false
	}
	d, _, _ := f.cell(i)
	f.begin()
	f.v[dateDay], f.v[dateMonth] = day, int(month)
	if f.v[dateYear] != 0 {
		f.v[dateYear] = d.Year()
	}
	return true
}

// datePlace — левый верхний угол календаря в таблице: под ячейкой, не влезает —
// над ней, а в низком окне — сбоку. Нет места совсем — ok false.
func (t *table) datePlace(l layout) (x, y int, ok bool) {
	cx, cy, cw := t.cellPlace(l)
	return calPlace(l, cx, cy, cw)
}

// calPlace — то же у поля шириной cw в столбце cx, строке cy.
func calPlace(l layout, cx, cy, cw int) (x, y int, ok bool) {
	if calW > l.editW || calH > l.h {
		return 0, 0, false
	}
	x = min(cx, l.editW-calW)
	switch {
	case cy+1+calH <= l.h:
		return x, cy + 1, true
	case cy >= calH:
		return x, cy - calH, true
	case cx+cw+calW <= l.editW:
		return cx + cw, l.h - calH, true
	case cx >= calW:
		return cx - calW, l.h - calH, true
	}
	return 0, 0, false
}

// dateBox — календарь окном:
//
//	┌─ December 2026 ─────── ‹ › ─┐
//	│ Mo  Tu  We  Th  Fr  Sa  Su  │
//	│ 30   1   2   3   4   5   6  │
//
// Выбранное число — на фоне ярче, сегодняшнее — жирное, под мышью — на тусклом.
func (t *table) dateBox(st theme.Styles, l layout) (box []string, x, y int) {
	x, y, ok := t.datePlace(l)
	if !ok {
		return nil, 0, 0
	}
	return t.field.date.calendar(st), x, y
}

func (f *dateField) calendar(st theme.Styles) []string {
	known := f.v[dateYear] != 0
	title := f.month.Format("January 2006")
	if !known {
		title = f.month.Format("January")
	}
	top := st.Tabs([]theme.Tab{{Name: title}}, -1, calInner-6) + st.Hint.Render(" ‹ › ") + st.FrameLine(1)
	var names strings.Builder
	for i, n := range theme.DayNames {
		if !known {
			n = "  "
		}
		names.WriteString(lipgloss.NewStyle().Foreground(st.DayNameColor(i)).Render(" " + n + " "))
	}
	lines := []string{names.String()}
	on := f.day()
	for w := range calWeeks {
		var b strings.Builder
		for i := w * 7; i < w*7+7; i++ {
			d, in, _ := f.cell(i)
			month, day, ok := f.number(i)
			if !ok {
				b.WriteString(strings.Repeat(" ", calCellW))
				continue
			}
			s := lipgloss.NewStyle().Foreground(st.Gray[2])
			if known {
				s = s.Foreground(st.DayColor(d, f.today, in)).Bold(d.Equal(f.today))
			}
			switch {
			case f.state == dateSet && month == on.Month && day == on.Day && (!known || d.Year() == on.Year):
				s = s.Background(st.ButtonBgOn[theme.Inactive]).Foreground(st.Gray[3])
			case i == f.hover:
				s = s.Background(st.Tint[theme.Inactive]).Foreground(st.Gray[3])
			}
			b.WriteString(s.Render(fmt.Sprintf(" %2d ", day)))
		}
		lines = append(lines, b.String())
	}
	return strings.Split(st.Panel(calW, top, lines, st.FrameLine(calInner)), "\n")
}

// ——— Мышь ———

// calSpot — что в календаре под мышью (x, y — от угла таблицы): клетка числа или
// -1, на сколько месяцев листает стрелка и попала ли мышь в окно вообще.
func (t *table) calSpot(l layout, x, y int) (cell, turn int, in bool) {
	bx, by, ok := t.datePlace(l)
	if !ok {
		return -1, 0, false
	}
	return calSpotAt(bx, by, x, y)
}

// calSpotAt — то же, когда угол календаря — bx, by.
func calSpotAt(bx, by, x, y int) (cell, turn int, in bool) {
	x, y = x-bx-1, y-by // от внутреннего края
	if x < -1 || x > calInner || y < 0 || y >= calH {
		return -1, 0, false
	}
	switch {
	case y == 0 && x >= calInner-6 && x < calInner-4:
		return -1, -1, true
	case y == 0 && x >= calInner-4 && x < calInner-1:
		return -1, 1, true
	case y >= 2 && y < 2+calWeeks && x >= 0 && x < calInner:
		return (y-2)*7 + x/calCellW, 0, true
	}
	return -1, 0, true
}

// partAt — блок даты под мышью.
func (t *table) partAt(l layout, x, y int) (int, bool) {
	fx, fy, fw := t.cellPlace(l)
	if y != fy || x < fx || x >= fx+fw {
		return 0, false
	}
	return t.field.date.partIn(x - fx), true
}

// dateClick — щелчок: число — выбрать и сохранить, стрелка — соседний месяц, блок
// поля — вводить его; ok — false: мимо.
func (m model) dateClick(t *table, l layout, x, y int) (model, tea.Cmd, bool) {
	f := t.field.date
	if cell, turn, ok := t.calSpot(l, x, y); ok {
		if f.scroll(turn); cell >= 0 && f.choose(cell) {
			m.err = ""
			m, cmd, _ := m.saveCell(t)
			return m, cmd, true
		}
		return m, nil, true
	}
	if part, ok := t.partAt(l, x, y); ok {
		f.pick(part)
		t.field.picked = time.Now()
		return m, nil, true
	}
	return m, nil, false
}

// dateWheel — колесо: над календарём — месяцы, над блоком поля — он сам.
func (m model) dateWheel(t *table, ms tea.Mouse) {
	d := map[tea.MouseButton]int{tea.MouseWheelUp: -1, tea.MouseWheelDown: 1}[ms.Button]
	l, f := m.fieldLayout(t), t.field.date
	if _, _, ok := t.calSpot(l, ms.X-l.editX, ms.Y-1); ok {
		f.scroll(d)
	} else if part, ok := t.partAt(l, ms.X-l.editX, ms.Y-1); ok && d != 0 {
		f.pick(part)
		f.step(-d)
		t.field.picked = time.Now()
	}
}

// dateHover — число под мышью.
func (m model) dateHover(t *table, ms tea.Mouse) {
	if f := t.field.date; f != nil {
		l := m.fieldLayout(t)
		f.hover, _, _ = t.calSpot(l, ms.X-l.editX, ms.Y-1)
	}
}
