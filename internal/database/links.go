package database

import (
	"slices"
	"strings"
)

// Ссылки [[имя]] в значениях. Что в них ссылка и как её переписать, знает
// lagezentrum; здесь — где они бывают: в свойствах файла и в самой базе.

// Relink — в тексте файла каждое понятое значение свойства — такое, каким его
// вернёт change. Остальное — байт в байт; само значение переписывается целиком,
// только если на месте его не заменить (кавычки).
func Relink(text string, change func(string) string) (string, error) {
	p := ReadProps(text)
	for _, x := range p.list {
		if x.opaque {
			continue
		}
		v := each(x.value, change)
		if slices.Equal(v, x.value) {
			continue
		}
		lines, at, _ := block(text)
		now := parse(lines)
		i := now.index(x.name)
		first := strings.TrimRight(lines[now.list[i].from], " \t\r\n")
		_, rest, _ := splitKey(first)
		from := at[0] + len(strings.Join(lines[:now.list[i].from], "")) + len(first) - len(rest)
		to := at[0] + len(strings.Join(lines[:now.list[i].to], ""))
		out := text[:from] + change(text[from:to]) + text[to:]
		if !sameProps(now.With(x.name, v), ReadProps(out)) {
			kind := Text
			if len(v) > 1 || now.list[i].to-now.list[i].from > 1 || strings.HasPrefix(strings.TrimSpace(rest), "[") {
				kind = Multi
			}
			var err error
			if out, err = SetProp(text, x.name, kind, v); err != nil {
				return text, err
			}
		}
		text = out
	}
	return text, nil
}

func sameProps(a, b Props) bool {
	return b.err == nil && slices.EqualFunc(a.list, b.list, func(x, y prop) bool {
		return x.name == y.name && x.opaque == y.opaque && slices.Equal(x.value, y.value)
	})
}

func each(v Value, change func(string) string) Value {
	out := slices.Clone(v)
	for i := range out {
		out[i] = change(out[i])
	}
	return out
}

// Relink — то же в базе: значения записей, а за ними варианты столбцов и условия,
// где эти значения названы. true — база изменилась.
func (db *Database) Relink(change func(string) string) bool {
	changed := false
	set := func(s *string) {
		if to := change(*s); to != *s {
			*s, changed = to, true
		}
	}
	for i := range db.Records {
		for _, v := range db.Records[i].Values {
			for j := range v {
				set(&v[j])
			}
		}
	}
	for i := range db.Columns {
		for j := range db.Columns[i].Options {
			set(&db.Columns[i].Options[j])
		}
	}
	var rules func(list []Rule)
	rules = func(list []Rule) {
		for i := range list {
			set(&list[i].Value)
			rules(list[i].Rules)
		}
	}
	for i := range db.Views {
		rules(db.Views[i].Filter)
	}
	for i := range db.Sources {
		rules(db.Sources[i].Rules)
	}
	return changed
}
