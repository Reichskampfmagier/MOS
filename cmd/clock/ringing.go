package main

import (
	"slices"
	"time"

	"magicos/internal/clock"
)

// Сработавшее и не погашенное: таймер (alert), будильник и событие
// календаря (ringing). Его вкладка мигает красным.

// screenRinging — сработало ли что-нибудь на экране s.
func (m model) screenRinging(s screen) bool {
	switch s {
	case scrTimer:
		return m.timersPulsing()
	case scrAlarm:
		return m.alarmsPulsing()
	case scrCalendar:
		return eventsRinging(m.events)
	}
	return false
}

// anyRinging — сработало ли что-нибудь хоть где-то.
func (m model) anyRinging() bool { return len(m.ringing()) > 0 }

// fired — одно сработавшее: на каком экране, какое и (у будильника с
// днями) следующий срок — по нему видно, что он зазвонил ещё раз.
type fired struct {
	scr screen
	id  uint32
	at  int64
}

// ringing — всё сработавшее: таймеры, будильники, события.
func (m model) ringing() []fired {
	var l []fired
	for _, t := range m.timers {
		if t.Status == clock.Alert {
			l = append(l, fired{scr: scrTimer, id: t.ID})
		}
	}
	for _, a := range m.alarms {
		if a.Status == clock.Ringing {
			l = append(l, fired{scrAlarm, a.ID, a.At})
		}
	}
	for _, e := range m.events {
		if e.Status == clock.Ringing {
			l = append(l, fired{scr: scrCalendar, id: e.ID})
		}
	}
	return l
}

// DeafFor — сколько после перехода к сработавшему окно не слушает клавиши:
// оно выскакивает посреди набора в другом окне, и Enter, нажатый не ему,
// погасил бы будильник.
const DeafFor = time.Second

// goRinging — перейти к первому сработавшему, которого не было в old: на
// его экран и выбрать его. У события — список всех событий (Shift+D), где
// Enter его гасит. false — нового нет.
func (m *model) goRinging(old []fired) bool {
	for _, f := range m.ringing() {
		if slices.Contains(old, f) {
			continue
		}
		m.confirm, m.confirmDel, m.confirmAsk = question{}, nil, "" // вопрос был о другом
		m.set.on, m.help = false, false
		m.scr = f.scr
		switch f.scr {
		case scrTimer:
			m.sel = f.id
		case scrAlarm:
			m.alarmSel = f.id
		case scrCalendar:
			m.eventSel, m.cal.list = f.id, listAll
		}
		m.deaf = time.Now().Add(DeafFor)
		return true
	}
	return false
}
