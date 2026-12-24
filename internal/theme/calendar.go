package theme

import (
	"image/color"
	"time"
)

// Сетка месяца — одинаково во всех утилитах: неделя с понедельника, цвет числа
// говорит, какой это день.

// DayNames — дни недели, с понедельника.
var DayNames = [7]string{"Mo", "Tu", "We", "Th", "Fr", "Sa", "Su"}

// DayIndex — какой по счёту день недели, с понедельника.
func DayIndex(w time.Weekday) int { return (int(w) + 6) % 7 }

// DayColor — цвет числа дня: сегодня — самый яркий, выходные — тусклее,
// чужой месяц — совсем тёмный.
func (p Palette) DayColor(day, today time.Time, inMonth bool) color.Color {
	switch {
	case !inMonth:
		return p.Shade(p.Gray[0])
	case day.Equal(today):
		return p.Gray[3]
	case DayIndex(day.Weekday()) >= 5:
		return p.Gray[1]
	}
	return p.Gray[2]
}

// DayNameColor — цвет имени дня недели номер i: выходные — темнее.
func (p Palette) DayNameColor(i int) color.Color {
	if i >= 5 {
		return p.Shade(p.Gray[1])
	}
	return p.Gray[0]
}
