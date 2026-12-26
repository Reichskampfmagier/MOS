package database

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
)

// Итоги: что показать под столбцом вида. Считаются по видимым строкам; значения,
// которые виду столбца не подходят, не в счёт.

// Total — какой итог.
type Total string

const (
	Count    Total = "count" // сколько заполнено, у галочки — сколько отмечено
	Sum      Total = "sum"
	Average  Total = "average"
	Min      Total = "min"
	Max      Total = "max"
	Earliest Total = "earliest"
	Latest   Total = "latest"
)

// TotalsOf — итоги, у которых есть смысл для вида k, в порядке меню.
func TotalsOf(k Kind) []Total {
	switch k {
	case Number:
		return []Total{Count, Sum, Average, Min, Max}
	case Date:
		return []Total{Count, Earliest, Latest}
	}
	return []Total{Count}
}

func (x Total) known() bool {
	return slices.Contains([]Total{Count, Sum, Average, Min, Max, Earliest, Latest}, x)
}

// TotalAt — итог поля field (столбца или FileName) в виде i; "" — нет или не
// подходит столбцу.
func (db Database) TotalAt(i int, field string) Total {
	if x := db.Views[i].Totals[field]; slices.Contains(TotalsOf(db.kind(field)), x) {
		return x
	}
	return ""
}

// SetTotal — итог поля field в виде i; "" — убрать.
func (db *Database) SetTotal(i int, field string, x Total) error {
	if !db.known(field) {
		return fmt.Errorf("no column %q", field)
	}
	if x != "" && !slices.Contains(TotalsOf(db.kind(field)), x) {
		return fmt.Errorf("%q does not fit column %q", x, field)
	}
	db.Views = slices.Clone(db.Views)
	v := db.Views[i].clone()
	if delete(v.Totals, field); x != "" {
		if v.Totals == nil {
			v.Totals = map[string]Total{}
		}
		v.Totals[field] = x
	}
	db.Views[i] = v
	return nil
}

// SetUnit — единица числового столбца; "" — без неё.
func (db *Database) SetUnit(column, unit string) error {
	i := db.column(column)
	if i < 0 {
		return fmt.Errorf("no column %q", column)
	}
	if err := checkUnit(unit); err != nil {
		return err
	}
	db.Columns = slices.Clone(db.Columns)
	db.Columns[i].Unit = unit
	return nil
}

func checkUnit(s string) error {
	if strings.TrimSpace(s) != s || strings.ContainsFunc(s, func(r rune) bool { return r < ' ' || r == 0x7f }) {
		return fmt.Errorf("bad unit %q", s)
	}
	return nil
}

// UnitOf — единица поля; у нечислового её нет.
func (db Database) UnitOf(field string) string {
	if i := db.column(field); i >= 0 && db.Columns[i].Kind == Number {
		return db.Columns[i].Unit
	}
	return ""
}

// TotalOf — итог x поля field по строкам rows: число или дата, как они
// записываются; считать не из чего — "". У среднего на знак после точки больше,
// чем у самих чисел.
func (db Database) TotalOf(x Total, field string, rows []Row) string {
	k := db.kind(field)
	n, digits, sum := 0, 0, 0.0
	var best Value
	for _, r := range rows {
		v := r.Values[field]
		if field == FileName {
			v = Value{r.Name}
		}
		if v.Empty() || !k.Fits(v) || k == Check && v[0] != "true" {
			continue
		}
		n++
		switch x {
		case Sum, Average:
			f, _ := number(v[0])
			sum += f
			if _, after, ok := strings.Cut(strconv.FormatFloat(f, 'f', -1, 64), "."); ok {
				digits = max(digits, len(after))
			}
		case Min, Earliest:
			if best == nil || k.Compare(v, best) < 0 {
				best = v
			}
		case Max, Latest:
			if best == nil || k.Compare(v, best) > 0 {
				best = v
			}
		}
	}
	switch {
	case x == Count:
		return strconv.Itoa(n)
	case n == 0:
		return ""
	case x == Average:
		return plain(sum/float64(n), digits+1)
	case x == Sum:
		return plain(sum, digits)
	}
	return best.String()
}

// plain — число без лишних нулей, не больше digits знаков после точки.
func plain(f float64, digits int) string {
	if math.IsInf(f, 0) {
		return ""
	}
	s := strconv.FormatFloat(f, 'f', digits, 64)
	if strings.Contains(s, ".") {
		s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	}
	if s == "-0" {
		return "0"
	}
	return s
}
