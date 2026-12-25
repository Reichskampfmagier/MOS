package main

import (
	"math"
	"sync"
	"time"

	"magicos/internal/geo"
)

// Световой день на шкале суток: от восхода до заката. Место на Земле —
// из часового пояса системы (geo.HomeCity): у каждого пояса есть
// координаты его главного города (у Europe/Kyiv — Киев). Своих настроек
// места нет: пояс и так задан в системе.

// latlon — широта и долгота в градусах (север и восток — плюс).
type latlon struct{ lat, lon float64 }

// homePlace — место по поясу zone; ищется заново, только когда пояс
// сменился. false — у пояса нет города (UTC).
var homePlace = func() func(zone string) (latlon, bool) {
	var (
		mu   sync.Mutex
		last string
		p    latlon
		ok   bool
	)
	return func(zone string) (latlon, bool) {
		mu.Lock()
		defer mu.Unlock()
		if zone != last {
			last = zone
			p.lat, p.lon, ok = geo.HomeCity()
		}
		return p, ok
	}
}()

// sunTimes — восход и заход солнца в день day (по его часовому поясу) в
// месте p. Формулы NOAA: склонение солнца и уравнение времени по дню
// года, край диска с поправкой на преломление (90,833°). up — false, если
// солнце в этот день не восходит (полярная ночь); не заходит — сутки целиком.
func sunTimes(day time.Time, p latlon) (rise, set time.Time, up bool) {
	y, mo, d := day.Date()
	noon := time.Date(y, mo, d, 12, 0, 0, 0, day.Location())
	g := 2 * math.Pi / 365 * float64(noon.YearDay()-1)
	eqTime := 229.18 * (0.000075 + 0.001868*math.Cos(g) - 0.032077*math.Sin(g) -
		0.014615*math.Cos(2*g) - 0.040849*math.Sin(2*g)) // минуты
	decl := 0.006918 - 0.399912*math.Cos(g) + 0.070257*math.Sin(g) - 0.006758*math.Cos(2*g) +
		0.000907*math.Sin(2*g) - 0.002697*math.Cos(3*g) + 0.00148*math.Sin(3*g) // радианы
	lat := p.lat * math.Pi / 180
	cosH := math.Cos(90.833*math.Pi/180)/(math.Cos(lat)*math.Cos(decl)) - math.Tan(lat)*math.Tan(decl)
	if cosH > 1 {
		return time.Time{}, time.Time{}, false
	}
	cosH = max(cosH, -1) // не заходит: от полуночи до полуночи по солнцу
	ha := math.Acos(cosH) * 180 / math.Pi
	utc := time.Date(y, mo, d, 0, 0, 0, 0, time.UTC)
	at := func(min float64) time.Time {
		return utc.Add(time.Duration(min * float64(time.Minute))).In(day.Location())
	}
	return at(720 - 4*(p.lon+ha) - eqTime), at(720 - 4*(p.lon-ha) - eqTime), true
}

// dayCells — где на шкале суток световой день сегодня: знаки от indent
// при k знаках на час. Пусто, если он выключен или место неизвестно.
func (m model) dayCells(k, indent int) map[int]bool {
	p, ok := homePlace(m.now.Location().String())
	if !m.daylight || !ok {
		return map[int]bool{}
	}
	return lightCells(m.now, p, k, indent)
}

// lightCells — световой день now в месте p на шкале суток. Закат после
// полуночи (север летом) — два куска: конец дня и его начало.
func lightCells(now time.Time, p latlon, k, indent int) map[int]bool {
	cells := map[int]bool{}
	rise, set, up := sunTimes(now, p)
	if !up {
		return cells
	}
	pos := func(t time.Time) int { return (t.Hour()*60 + t.Minute()) * k / 60 }
	mark := func(a, b int) {
		for i := a; i < b; i++ {
			cells[indent+i] = true
		}
	}
	from, to, n := pos(rise), pos(set), 24*k
	switch {
	case set.Sub(rise) > 24*time.Hour-time.Minute: // полярный день
		mark(0, n)
	case dayStart(rise).Equal(dayStart(set)):
		mark(from, to)
	default:
		mark(from, n)
		mark(0, to)
	}
	return cells
}
