package database

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"mos/internal/totp"
)

// Kind — вид столбца: как значение проверяется, показывается и сравнивается.
type Kind string

const (
	Text   Kind = "text"
	Number Kind = "number"
	Date   Kind = "date"   // 2026-12-24, 2026-12-24 18:30 или --12-24: год неизвестен
	Check  Kind = "check"  // true или пусто/false
	Choice Kind = "choice" // один из вариантов
	Multi  Kind = "multi"  // несколько
)

// Kinds — все виды, в порядке меню.
var Kinds = []Kind{Text, Number, Date, Check, Choice, Multi}

// Value — значение ячейки ровно так, как оно записано: одна строка, у Multi —
// сколько угодно. Вид знает столбец, а не значение: сменили вид столбца —
// записанное не пропало, даже если новому виду оно не подходит.
type Value []string

// Empty — значения нет.
func (v Value) Empty() bool { return len(v) == 0 || len(v) == 1 && v[0] == "" }

// String — одной строкой.
func (v Value) String() string { return strings.Join(v, ", ") }

// MarshalJSON — одно значение строкой, несколько — списком.
func (v Value) MarshalJSON() ([]byte, error) {
	var b strings.Builder
	var err error
	if len(v) == 1 {
		err = line(&b, v[0])
	} else {
		err = line(&b, []string(v))
	}
	return []byte(b.String()), err
}

func (v *Value) UnmarshalJSON(data []byte) error {
	var s string
	if len(data) > 0 && data[0] == '"' {
		if err := json.Unmarshal(data, &s); err != nil {
			return err
		}
		*v = Value{s}
		return nil
	}
	var list []string
	if err := json.Unmarshal(data, &list); err != nil {
		return err
	}
	*v = list
	return nil
}

var (
	errNumber = errors.New("not a number")
	errDate   = errors.New("not a date")
	errCheck  = errors.New("not true or false")
)

// Read — набранное человеком — в значение вида k: «5,5» — 5.5, «24.12.1990» —
// 1990-12-24. Не подходит — ошибка.
func (k Kind) Read(input ...string) (Value, error) {
	var in Value
	for _, s := range input {
		if s = strings.TrimSpace(s); s != "" && !slices.Contains(in, s) {
			in = append(in, s)
		}
	}
	if len(in) == 0 || k == Multi {
		return in, nil
	}
	if len(in) > 1 {
		return nil, fmt.Errorf("one value for %s", k)
	}
	switch s := in[0]; k {
	case Number:
		s = strings.Replace(s, ",", ".", 1)
		if _, ok := number(s); !ok {
			return nil, errNumber
		}
		return Value{s}, nil
	case Date:
		d, ok := readDate(s)
		if !ok {
			return nil, errDate
		}
		return Value{d.String()}, nil
	case Check:
		if s != "true" && s != "false" {
			return nil, errCheck
		}
	case Totp:
		key, err := totp.Key(s)
		if err != nil {
			return nil, err
		}
		return Value{key}, nil
	}
	return in, nil
}

// Fits — записанное значение подходит виду k (в заметке могло стоять что
// угодно). Пустое подходит всегда.
func (k Kind) Fits(v Value) bool {
	if v.Empty() || k == Multi {
		return true
	}
	if len(v) > 1 {
		return false
	}
	switch k {
	case Number:
		_, ok := number(v[0])
		return ok
	case Date:
		_, ok := ParseDate(v[0])
		return ok
	case Check:
		return v[0] == "true" || v[0] == "false"
	case Totp:
		_, err := totp.Key(v[0])
		return err == nil
	}
	return true
}

// number — десятичное число; «inf», «0x1p4» и «1_000» — нет.
func number(s string) (float64, bool) {
	if s == "" || strings.Trim(s, "+-.0123456789eE") != "" {
		return 0, false
	}
	f, err := strconv.ParseFloat(s, 64)
	return f, err == nil && !math.IsInf(f, 0)
}

// Day — дата. Year 0 — год неизвестен (день рождения без года). Time —
// есть ли время.
type Day struct {
	Year         int
	Month        time.Month
	Day          int
	Time         bool
	Hour, Minute int
}

// String — как дата записывается.
func (d Day) String() string {
	s := fmt.Sprintf("%04d-%02d-%02d", d.Year, d.Month, d.Day)
	if d.Year == 0 {
		s = fmt.Sprintf("--%02d-%02d", d.Month, d.Day)
	}
	if d.Time {
		s += fmt.Sprintf(" %02d:%02d", d.Hour, d.Minute)
	}
	return s
}

// ParseDate — дата в том виде, в каком она записана; между датой и временем —
// пробел или T (так пишет Obsidian), секунды отбрасываются.
func ParseDate(s string) (Day, bool) {
	if rest, ok := strings.CutPrefix(s, "--"); ok { // 2000 — високосный: 29 февраля годится
		t, err := time.Parse("2006-01-02", "2000-"+rest)
		return Day{Month: t.Month(), Day: t.Day()}, err == nil
	}
	if t, err := time.Parse("2006-01-02", s); err == nil {
		return Day{Year: t.Year(), Month: t.Month(), Day: t.Day()}, t.Year() > 0
	}
	s = strings.Replace(s, "T", " ", 1)
	for _, l := range []string{"2006-01-02 15:04", "2006-01-02 15:04:05"} {
		if t, err := time.Parse(l, s); err == nil {
			return Day{t.Year(), t.Month(), t.Day(), true, t.Hour(), t.Minute()}, t.Year() > 0
		}
	}
	return Day{}, false
}

// readDate — дата, как её набирают: ещё и 24-12-1990, 24-12-1990 18:30 и
// 24-12 — без года; вместо дефисов бывают и точки.
func readDate(s string) (Day, bool) {
	if d, ok := ParseDate(s); ok {
		return d, true
	}
	s = strings.ReplaceAll(s, "-", ".")
	if t, err := time.Parse("2.1.2006", strings.TrimSuffix(s, ".")+".2000"); err == nil && strings.Count(strings.TrimSuffix(s, "."), ".") == 1 {
		return Day{Month: t.Month(), Day: t.Day()}, true
	}
	if t, err := time.Parse("2.1.2006", s); err == nil {
		return Day{Year: t.Year(), Month: t.Month(), Day: t.Day()}, t.Year() > 0
	}
	if t, err := time.Parse("2.1.2006 15:04", s); err == nil {
		return Day{t.Year(), t.Month(), t.Day(), true, t.Hour(), t.Minute()}, t.Year() > 0
	}
	return Day{}, false
}

func (d Day) compare(e Day) int {
	return cmp.Or(cmp.Compare(d.Year, e.Year), cmp.Compare(d.Month, e.Month), cmp.Compare(d.Day, e.Day),
		cmp.Compare(d.Hour, e.Hour), cmp.Compare(d.Minute, e.Minute))
}

// Compare — порядок непустых значений столбца вида k. Неподходящие виду —
// после подходящих, между собой — как текст.
func (k Kind) Compare(a, b Value) int {
	if fa, fb := k.Fits(a), k.Fits(b); fa != fb {
		if fa {
			return -1
		}
		return 1
	} else if fa && !a.Empty() && !b.Empty() {
		switch k {
		case Number:
			x, _ := number(a[0])
			y, _ := number(b[0])
			return cmp.Compare(x, y)
		case Date:
			x, _ := ParseDate(a[0])
			y, _ := ParseDate(b[0])
			return x.compare(y)
		}
	}
	return CompareText(a.String(), b.String())
}

// fold — для сравнения без учёта регистра; ё — как е.
func fold(s string) string { return strings.ReplaceAll(strings.ToLower(s), "ё", "е") }

// CompareText — как сортируют люди: без регистра, числа внутри — по величине
// («том 2» раньше «том 10»).
func CompareText(a, b string) int {
	x, y := []rune(fold(a)), []rune(fold(b))
	for len(x) > 0 && len(y) > 0 {
		if digit(x[0]) && digit(y[0]) {
			m, n := digits(x), digits(y)
			p, q := strings.TrimLeft(string(x[:m]), "0"), strings.TrimLeft(string(y[:n]), "0")
			if c := cmp.Or(cmp.Compare(len(p), len(q)), strings.Compare(p, q)); c != 0 {
				return c
			}
			x, y = x[m:], y[n:]
			continue
		}
		if x[0] != y[0] {
			return cmp.Compare(x[0], y[0])
		}
		x, y = x[1:], y[1:]
	}
	return cmp.Or(cmp.Compare(len(x), len(y)), strings.Compare(a, b))
}

func digit(r rune) bool { return r <= unicode.MaxASCII && unicode.IsDigit(r) }

func digits(r []rune) int {
	n := 0
	for n < len(r) && digit(r[n]) {
		n++
	}
	return n
}
