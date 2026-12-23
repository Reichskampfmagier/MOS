package database

import "slices"

// Row — строка таблицы. ID — запись внутри базы; "" — заметка по правилу, её
// значения меняются в ней самой (SetProp).
type Row struct {
	ID     string
	Name   string
	File   string           // заметка или привязанный к записи файл; "" — нет
	Values map[string]Value // по именам столбцов; пустых нет
}

// Rows — строки базы: сначала записи, потом заметки из notes, подошедшие под
// правило. Заметка, уже привязанная к записи, второй строкой не идёт: это одна
// и та же вещь.
func (db Database) Rows(notes []Note) []Row {
	var out []Row
	linked := map[string]bool{}
	for _, r := range db.Records {
		linked[r.File] = true
		out = append(out, Row{r.ID, r.Name, r.File, db.values(func(c string) Value { return r.Values[c] })})
	}
	if db.Rule == nil {
		return out
	}
	for _, n := range notes {
		if !linked[n.Path] && db.Rule.Match(n) {
			out = append(out, Row{"", n.name(), n.Path, db.values(n.field)})
		}
	}
	return out
}

func (db Database) values(get func(column string) Value) map[string]Value {
	out := map[string]Value{}
	for _, c := range db.Columns {
		if v := get(c.Name); !v.Empty() {
			out[c.Name] = slices.Clone(v)
		}
	}
	return out
}

// Sort — строки по столбцу column ("" — по имени); down — от большего. Пустые —
// всегда внизу, равные — в прежнем порядке.
func (db Database) Sort(rows []Row, column string, down bool) {
	kind := Text
	if i := db.column(column); i >= 0 {
		kind = db.Columns[i].Kind
	}
	slices.SortStableFunc(rows, func(a, b Row) int {
		x, y := a.Values[column], b.Values[column]
		if column == "" {
			x, y = Value{a.Name}, Value{b.Name}
		}
		switch {
		case x.Empty() && y.Empty():
			return 0
		case x.Empty():
			return 1
		case y.Empty():
			return -1
		}
		if down {
			return kind.Compare(y, x)
		}
		return kind.Compare(x, y)
	})
}
