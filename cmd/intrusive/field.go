package main

import (
	"errors"
	"fmt"
	"slices"
	"time"
)

// Строки настроек на вкладке. Строка — либо переключатель off/on (Enter
// переключает сразу), либо значение из одной или нескольких ячеек с числами,
// как блоки табло в clock. Вместе в одной строке их не бывает.
type rowID int

const (
	rEnabled rowID = iota

	// eye-saver.
	rWarn // first warning: столько работы — синяя рамка
	rIdle // idle reset: простой дольше — перерыв
	rLock // lock time: на сколько win+q блокирует экран

	// sleep-saver.
	rBed       // bed time: время отхода ко сну, общее с clock
	rSleepWarn // first warning: за сколько до отхода ко сну — фиолетовая рамка
	rPowermenu // forced powermenu: время суток; хранится от отхода ко сну (может быть до)
	rStrict    // strict logout: выход, который ставит закрытие меню, не отменить
	rIdleOut   // idle logout: простой после появления меню — выход
	rIdleTime  // idle time: какой простой
	rNight     // night light
	rTemp      // temperature: самая тёплая
	rWarm      // warming: начало и конец плавного перехода, как forced powermenu
	rDay       // day starts: когда температура снова обычная

	// neugier-guard.
	rArm    // arm after: простой дольше — охрана взведена
	rSilent // silent mode: без рамки
	rWait   // wait window: сколько ждать win+q
)

var rowNames = map[rowID]string{
	rEnabled: "enabled", rWarn: "first warning", rIdle: "idle reset", rLock: "lock time",
	rBed: "bed time", rSleepWarn: "first warning", rPowermenu: "forced powermenu", rNight: "night light",
	rStrict: "strict logout", rIdleOut: "idle logout", rIdleTime: "idle time",
	rTemp: "temperature", rWarm: "warming", rDay: "day starts",
	rArm: "arm after", rSilent: "silent mode", rWait: "wait window",
}

// groupsEnd — после каких строк вкладки h (номера в tabRows) линия: у
// sleep-saver — сам сон, forced powermenu с выходами, ужелтение.
func groupsEnd(h helper) []int {
	if h == sleepSaver {
		return []int{2, 6}
	}
	return nil
}

// toggleOnly — строка из одного переключателя: Enter переключает сразу.
func toggleOnly(r rowID) bool {
	switch r {
	case rEnabled, rStrict, rIdleOut, rNight, rSilent:
		return true
	}
	return false
}

// idle — строка сейчас ни на что не влияет: то, что она настраивает,
// выключено. Менять её можно, но она тусклая.
func idle(r rowID, c settings) bool {
	for h := range nHelpers {
		if r != rEnabled && r != rBed && !c.enabled(h) && slices.Contains(tabRows(h), r) { // сам помощник выключен; bed time — общее с clock
			return true
		}
	}
	switch r {
	case rIdleTime:
		return !c.SleepSaver.IdleLogout.Enabled
	case rTemp, rWarm, rDay:
		return !c.SleepSaver.Night.Enabled
	}
	return false
}

// fromBed — строка хранится отсчётом от отхода ко сну: пока он неизвестен,
// её не записать.
func fromBed(r rowID) bool { return r == rPowermenu || r == rWarm }

// tabRows — строки вкладки h сверху вниз.
func tabRows(h helper) []rowID {
	switch h {
	case eyeSaver:
		return []rowID{rEnabled, rWarn, rIdle, rLock}
	case sleepSaver:
		return []rowID{rEnabled, rBed, rSleepWarn, rPowermenu, rStrict, rIdleOut, rIdleTime, rNight, rTemp, rWarm, rDay}
	}
	return []rowID{rEnabled, rArm, rSilent, rWait}
}

// cell — ячейка строки: число.
type cell struct {
	digits   int // сколько разрядов показывать
	min, max int // пределы; меньше min поднимается при сохранении
	step     int // шаг ↑/↓; 0 — 1
	wrap     bool
	pre      string // тусклое перед ячейкой
	post     string // тусклое после (единица)
	name     string // что это — в линии вкладок, пока правится
}

// tempCellName — ячейка температуры night light: пока она выбрана, экран
// показывает температуру (предпросмотр).
const tempCellName = "warmest temperature · preview on screen"

// Ячейки-кирпичики.
func hours(pre, name string) cell {
	return cell{digits: 2, max: 23, wrap: true, pre: pre, post: "h", name: name}
}
func mins(name string) cell {
	return cell{digits: 2, max: 59, wrap: true, pre: " ", post: "m", name: name}
}
func secs(name string) cell {
	return cell{digits: 2, max: 59, wrap: true, pre: " ", post: "s", name: name}
}

// clockCells — время суток «23:30».
func clockCells(pre, name string) []cell {
	return []cell{
		{digits: 2, max: 23, wrap: true, pre: pre, name: name},
		{digits: 2, max: 59, wrap: true, pre: ":", name: name},
	}
}

// layout — ячейки строки r и тусклая подпись после них.
func layout(r rowID) (cells []cell, tail string) {
	switch r {
	case rWarn:
		return []cell{hours("", "work time before the blue frame"), mins("work time before the blue frame")}, ""
	case rIdle:
		n := "idle time that counts as a break"
		return []cell{{digits: 2, max: 59, wrap: true, post: "m", name: n}, secs(n)}, ""
	case rLock:
		n := "how long win+q locks the screen"
		return []cell{{digits: 2, max: 59, wrap: true, post: "m", name: n}, secs(n)}, ""
	case rBed:
		return clockCells("", "bed time, shared with clock"), "  shared with clock"
	case rSleepWarn:
		n := "purple frame this long before bed"
		return []cell{hours("", n), mins(n)}, " before bed"
	case rPowermenu:
		return clockCells("", "the menu opens, moves with bed time"), ""
	case rArm:
		n := "idle this long — the guard is armed"
		return []cell{hours("", n), mins(n)}, " idle"
	case rWait:
		n := "this long to press win+q, then logout"
		return []cell{{digits: 2, max: 59, wrap: true, post: "m", name: n}, secs(n)}, " to press win+q"
	case rIdleTime:
		n := "idle this long after the menu — logout"
		return []cell{hours("", n), mins(n)}, " idle"
	case rTemp:
		return []cell{{digits: 4, min: 1000, max: 6500, step: 100, post: "K", name: tempCellName}}, ""
	case rWarm:
		return append(clockCells("", "starts warming, moves with bed time"), clockCells(" → ", "fully warm, moves with bed time")...), ""
	case rDay:
		return clockCells("", "normal temperature again"), ""
	}
	return nil, ""
}

const day = 24 * 3600

// clockAt — время суток (часы, минуты) в off секундах от отхода ко сну bed.
func clockAt(bed, off int) []int {
	m := (((bed*60+off)%day + day) % day) / 60
	return []int{m / 60, m % 60}
}

// offsetOf — обратно: ближайшее к отходу ко сну bed время v, до него или
// после. Время не меняли — и отсчёт was прежний.
func offsetOf(bed int, v []int, was int) int {
	if slices.Equal(v, clockAt(bed, was)) {
		return was
	}
	off := ((v[0]*3600+v[1]*60-bed*60)%day + day) % day
	if off > day/2 {
		off -= day
	}
	return off
}

// bedTail — отсчёт словами: «5m after bed time».
func bedTail(off int) string {
	word := "after"
	if off < 0 {
		word, off = "before", -off
	}
	h, m := off/3600, off%3600/60
	switch {
	case h == 0 && m == 0:
		return "at bed time"
	case h == 0:
		return fmt.Sprintf("%dm %s bed time", m, word)
	case m == 0:
		return fmt.Sprintf("%dh %s bed time", h, word)
	}
	return fmt.Sprintf("%dh %02dm %s bed time", h, m, word)
}

func hm(sec int) (int, int) { return min(sec/3600, 23), sec % 3600 / 60 }

// values — значения ячеек строки r сейчас.
func values(r rowID, s snapshot) []int {
	c := s.conf
	switch r {
	case rWarn:
		h, m := hm(c.EyeSaver.WarnAfter)
		return []int{h, m}
	case rIdle:
		return []int{min(c.EyeSaver.IdleReset/60, 59), c.EyeSaver.IdleReset % 60}
	case rLock:
		return []int{min(c.EyeSaver.LockFor/60, 59), c.EyeSaver.LockFor % 60}
	case rBed:
		return []int{s.bed / 60, s.bed % 60}
	case rSleepWarn:
		h, m := hm(c.SleepSaver.WarnBefore)
		return []int{h, m}
	case rPowermenu:
		return clockAt(s.bed, c.SleepSaver.PowermenuAt)
	case rArm:
		h, m := hm(c.NeugierGuard.ArmAfter)
		return []int{h, m}
	case rWait:
		return []int{min(c.NeugierGuard.Wait/60, 59), c.NeugierGuard.Wait % 60}
	case rIdleTime:
		h, m := hm(c.SleepSaver.IdleLogout.After)
		return []int{h, m}
	case rTemp:
		return []int{c.SleepSaver.Night.Temp}
	case rWarm:
		n := c.SleepSaver.Night
		return append(clockAt(s.bed, n.Start), clockAt(s.bed, n.Full)...)
	case rDay:
		return []int{c.SleepSaver.Night.Day / 60, c.SleepSaver.Night.Day % 60}
	}
	return nil
}

var (
	errZero      = errors.New("can't be zero")
	errSameAsUp  = errors.New("same as wake up")
	errAfterUp   = errors.New("must be before wake up")
	errStartFull = errors.New("must start before it ends")
)

// apply кладёт значения v строки r в настройки c; для bed time —
// возвращает новое время отхода ко сну (минуты), его хранит clock. at —
// отход ко сну сейчас, wake — подъём: forced powermenu — до него.
func apply(r rowID, v []int, c *settings, at, wake int) (bed int, err error) {
	bed = -1
	pos := func(sec int, p *int) error {
		if sec <= 0 {
			return errZero
		}
		*p = sec
		return nil
	}
	switch r {
	case rWarn:
		err = pos(v[0]*3600+v[1]*60, &c.EyeSaver.WarnAfter)
	case rIdle:
		err = pos(v[0]*60+v[1], &c.EyeSaver.IdleReset)
	case rLock:
		err = pos(v[0]*60+v[1], &c.EyeSaver.LockFor)
	case rBed:
		bed = v[0]*60 + v[1]
	case rSleepWarn:
		err = pos(v[0]*3600+v[1]*60, &c.SleepSaver.WarnBefore)
	case rPowermenu:
		off := offsetOf(at, v, c.SleepSaver.PowermenuAt)
		if night := (wake - at + 24*60) % (24 * 60) * 60; off >= night {
			return bed, errAfterUp // меню не появилось бы никогда
		}
		c.SleepSaver.PowermenuAt = off
	case rArm:
		err = pos(v[0]*3600+v[1]*60, &c.NeugierGuard.ArmAfter)
	case rWait:
		err = pos(v[0]*60+v[1], &c.NeugierGuard.Wait)
	case rIdleTime:
		err = pos(v[0]*3600+v[1]*60, &c.SleepSaver.IdleLogout.After)
	case rTemp:
		cells, _ := layout(r)
		c.SleepSaver.Night.Temp = max(v[0], cells[0].min)
	case rWarm:
		n := &c.SleepSaver.Night
		start, full := offsetOf(at, v[:2], n.Start), offsetOf(at, v[2:], n.Full)
		if start >= full {
			return bed, errStartFull
		}
		n.Start, n.Full = start, full
	case rDay:
		c.SleepSaver.Night.Day = v[0]*60 + v[1]
	}
	return bed, err
}

// field — строка, которую правят. ←/→ — ячейка, ↑/↓ — значение (по кругу,
// у температуры — до предела), цифры — как на табло в clock: первая встаёт
// в правый разряд, следующая сдвигает её влево; больше предела — предел.
// Enter — сохранить, Esc — отменить.
type field struct {
	row    rowID
	v      []int
	cell   int
	typed  bool
	picked time.Time // когда выбрали ячейку: она коротко гаснет (theme.Blink)
}

func newField(r rowID, v []int) *field {
	return &field{row: r, v: append([]int(nil), v...), picked: time.Now()}
}

func (f *field) cur() cell {
	cells, _ := layout(f.row)
	return cells[f.cell]
}

func (f *field) move(d int) {
	cells, _ := layout(f.row)
	c := min(max(f.cell+d, 0), len(cells)-1)
	if c != f.cell {
		f.picked = time.Now()
	}
	f.cell, f.typed = c, false
}

func (f *field) step(d int) {
	f.typed = false
	c := f.cur()
	st := max(c.step, 1)
	v := f.v[f.cell] + d*st
	if c.wrap {
		n := c.max + 1
		v = (v%n + n) % n
	} else {
		v = min(max(v, c.min), c.max)
	}
	f.v[f.cell] = v
}

func (f *field) digit(d int) {
	c := f.cur()
	v := d
	if f.typed {
		p := 1
		for range c.digits {
			p *= 10
		}
		v = (f.v[f.cell]*10 + d) % p
	}
	f.v[f.cell] = min(v, c.max)
	f.typed = true
}
