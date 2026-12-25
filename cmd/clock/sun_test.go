package main

import (
	"testing"
	"time"
)

// Киев, 24 ноября 2026: восход около 07:20, закат около 16:00 (по
// таблицам — 07:21 и 16:03). Шпицберген в декабре — полярная ночь.
func TestSunTimes(t *testing.T) {
	kyiv, err := time.LoadLocation("Europe/Kyiv")
	if err != nil {
		t.Skip("no tzdata")
	}
	rise, set, up := sunTimes(time.Date(2026, 11, 24, 12, 0, 0, 0, kyiv), latlon{50.43, 30.52})
	near := func(got time.Time, h, m int) bool {
		want := time.Date(2026, 11, 24, h, m, 0, 0, kyiv)
		d := got.Sub(want)
		return up && d > -5*time.Minute && d < 5*time.Minute
	}
	if !near(rise, 7, 21) || !near(set, 16, 3) {
		t.Fatalf("rise %v set %v", rise, set)
	}
	if _, _, up := sunTimes(time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC), latlon{78.22, 15.65}); up {
		t.Fatal("polar night has a sunrise")
	}
}

// Закат после полуночи: световой день — в конце и в начале шкалы;
// полярный день — вся шкала.
func TestLightCells(t *testing.T) {
	loc, err := time.LoadLocation("Europe/Helsinki")
	if err != nil {
		t.Skip("no tzdata")
	}
	day := time.Date(2026, 6, 10, 12, 0, 0, 0, loc)
	// Рованиеми почти на полярном круге: солнце встаёт около трёх, а
	// заходит уже после полуночи.
	p := latlon{65.7, 24.6}
	rise, set, up := sunTimes(day, p)
	if !up || dayStart(rise).Equal(dayStart(set)) {
		t.Fatalf("rise %v, set %v: want the sunset after midnight", rise, set)
	}
	c := lightCells(day, p, 2, 1)
	if !c[1] || !c[1+24] || !c[1+47] || c[1+rise.Hour()*2-1] {
		t.Fatalf("cells %v, rise %v, set %v", c, rise, set)
	}
	if n := len(lightCells(day, latlon{78.2, 15.6}, 2, 1)); n != 48 {
		t.Fatalf("polar day: %d cells of 48", n)
	}
}
