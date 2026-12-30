package theme

import (
	"slices"
	"strings"
	"unicode"
)

// Поиск в меню — в любой раскладке: запрос ищется как есть и в переводе по
// положению клавиш ЙЦУКЕН ↔ QWERTY в обе стороны.

// QueryVariants — запрос как есть и в другой раскладке, строчными; без лишних
// пробелов. Пустой запрос — ни одного варианта.
func QueryVariants(q string) []string {
	q = strings.ToLower(strings.Join(strings.Fields(q), " "))
	if q == "" {
		return nil
	}
	out := []string{q}
	for _, v := range []string{swapLayout(q, LatinOf), swapLayout(q, CyrillicOf)} {
		if v != "" && !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	return out
}

// MatchQuery — подходит ли текст t: каждое слово какого-то из вариантов
// запроса есть в нём, в любом месте и без учёта регистра. Вариантов нет —
// подходит всё.
func MatchQuery(t string, variants []string) bool {
	low := strings.ToLower(t)
	return len(variants) == 0 || slices.ContainsFunc(variants, func(v string) bool {
		return !slices.ContainsFunc(strings.Fields(v), func(w string) bool { return !strings.Contains(low, w) })
	})
}

// swapLayout переводит запрос в другую раскладку таблицей to; если не
// поменялось ничего — "".
func swapLayout(q string, to func(rune) (rune, bool)) string {
	changed := false
	r := []rune(q)
	for i, c := range r {
		if t, ok := to(c); ok {
			r[i], changed = unicode.ToLower(t), true
		}
	}
	if !changed {
		return ""
	}
	return string(r)
}
