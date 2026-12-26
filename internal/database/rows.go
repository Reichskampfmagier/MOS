package database

import "slices"

// Row — строка таблицы: запись внутри базы (ID) либо заметка (File) — её
// значения меняются в ней самой (SetProp).
type Row struct {
	ID     string
	File   string
	Name   string
	Values map[string]Value // столбцы и сведения о файле; пустых нет
	Locked map[string]bool  // свойства заметки, которые не поняты: не показать и не править

	get  func(field string) Value
	sort []Value // значения по уровням сортировки
}

// Key — чем строка отличается от остальных: по нему её находят снова.
func (r Row) Key() string {
	if r.ID != "" {
		return "#" + r.ID
	}
	return r.File
}

// Rows — строки вида view: записи и заметки из источников, прошедшие фильтр, в
// порядке сортировки. left — сколько строк остаётся: сначала без фильтра, потом
// после каждого из условий Steps. keep — ключи строк, которые фильтр не прячет:
// только что созданная не должна исчезнуть.
func (db Database) Rows(view int, notes []Note, keep ...string) (rows []Row, left []int) {
	v, fields := db.Views[view], db.Fields(view)
	kinds := make([]Kind, len(v.Sort))
	for i, l := range v.Sort {
		kinds[i] = db.kind(l.Field)
	}
	steps := db.Steps(view)
	left = make([]int, 1+len(steps))
	add := func(r Row) {
		left[0]++
		l, kept := lookup{r.get, db.kind}, slices.Contains(keep, r.Key())
		for i, s := range steps {
			if !kept && !s.match(l) {
				return
			}
			left[i+1]++
		}
		r.Values = map[string]Value{}
		for _, f := range fields {
			if x := r.get(f.Name); !x.Empty() {
				r.Values[f.Name] = slices.Clone(x)
			}
		}
		for _, l := range v.Sort {
			r.sort = append(r.sort, r.get(l.Field))
		}
		rows = append(rows, r)
	}
	for _, r := range db.Records {
		add(Row{ID: r.ID, Name: r.Name, get: func(f string) Value {
			if f == FileName {
				return Value{r.Name}
			}
			return r.Values[f]
		}})
	}
	for _, n := range notes {
		if db.takes(n) {
			add(Row{File: n.Path, Name: n.name(), get: n.field, Locked: db.locked(n.Props)})
		}
	}
	slices.SortStableFunc(rows, func(a, b Row) int {
		for i, l := range v.Sort {
			if c := compare(kinds[i], a.sort[i], b.sort[i], l.Down); c != 0 {
				return c
			}
		}
		return 0
	})
	return rows, left
}

// Steps — условия вида, которые действуют, по порядку.
func (db Database) Steps(view int) []Rule {
	return slices.DeleteFunc(slices.Clone(db.Views[view].Filter), func(r Rule) bool { return !r.Active() })
}

// locked — какие столбцы в этой заметке не правятся.
func (db Database) locked(p Props) map[string]bool {
	var out map[string]bool
	for _, c := range db.Columns {
		if _, ok := p.Get(c.Name); p.Err() != nil || !ok && p.index(c.Name) >= 0 {
			if out == nil {
				out = map[string]bool{}
			}
			out[c.Name] = true
		}
	}
	return out
}

// compare — порядок двух значений вида k; down — от большего. Пустые — всегда
// внизу, над ними — не подходящие виду, куда бы ни шла сортировка.
func compare(k Kind, x, y Value, down bool) int {
	switch {
	case x.Empty() && y.Empty():
		return 0
	case x.Empty():
		return 1
	case y.Empty():
		return -1
	case down && k.Fits(x) == k.Fits(y):
		return k.Compare(y, x)
	}
	return k.Compare(x, y)
}
