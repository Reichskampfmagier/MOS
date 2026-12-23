package database

import (
	"slices"
	"strings"
	"testing"
)

const sample = `---
# про книгу
статус: читаю
оценка: 8  # из десяти
"с: двоеточием": 'it''s'
жанр:
  - роман
  - "[[Ссылка]]"
теги: [а, "б, в", 'г']
пусто:
ноль: null
время: 18:30
сложное:
  a: 1
ссылка: [[Дюна]]
описание: |
  строка
  ещё

последнее: https://a.b/c#d
---
Текст
---
оценка: не свойство
`

func TestReadProps(t *testing.T) {
	p := ReadProps(sample)
	must(t, p.Err())
	for name, want := range map[string]Value{
		"статус": {"читаю"}, "оценка": {"8"}, "с: двоеточием": {"it's"}, "жанр": {"роман", "[[Ссылка]]"},
		"теги": {"а", "б, в", "г"}, "пусто": nil, "ноль": nil, "время": {"18:30"}, "последнее": {"https://a.b/c#d"},
	} {
		if v, ok := p.Get(name); !ok || !slices.Equal(v, want) {
			t.Errorf("%s: %q %v", name, v, ok)
		}
	}
	for _, name := range []string{"сложное", "ссылка", "описание"} {
		if _, ok := p.Get(name); ok || !slices.Contains(p.Names(), name) {
			t.Errorf("%s: понято", name)
		}
		if out, err := SetProp(sample, name, Text, Value{"x"}); err == nil || out != sample {
			t.Errorf("%s: переписано", name)
		}
	}
	for _, none := range []string{"", "текст", "---\nне закрыто: 1\n", " ---\nа: 1\n---\n", "---"} {
		if p := ReadProps(none); p.Err() != nil || len(p.Names()) != 0 {
			t.Errorf("%q: %v", none, p)
		}
	}
	for _, bad := range []string{"---\nпросто текст\n---\n", "---\nа: 1\nа: 2\n---\n", "---\n- а\n---\n",
		"---\nв: \"\nг: 1\"\n---\n", "---\nв:\n# к\n  - г: 1\n---\n", "---\nв: [1,\nг: 2]\n---\n"} {
		if out, err := SetProp(bad, "б", Text, Value{"1"}); err == nil || out != bad {
			t.Errorf("испорчено: %q", out)
		}
	}
}

// Меняются только строки свойства.
func TestSetProp(t *testing.T) {
	for _, c := range []struct {
		name     string
		kind     Kind
		v        Value
		old, new string
	}{
		{"оценка", Number, Value{"9"}, "оценка: 8  # из десяти", "оценка: 9 # из десяти"},
		{"статус", Choice, Value{"да: нет"}, "статус: читаю", `статус: "да: нет"`},
		{"статус", Text, Value{"true"}, "статус: читаю", `статус: "true"`},
		{"статус", Text, nil, "статус: читаю", "статус:"},
		{"жанр", Multi, Value{"драма"}, "  - роман\n  - \"[[Ссылка]]\"\n", "  - драма\n"},
		{"новое", Check, Value{"true"}, "https://a.b/c#d\n", "https://a.b/c#d\nновое: true\n"},
	} {
		out, err := SetProp(sample, c.name, c.kind, c.v)
		must(t, err)
		if want := strings.Replace(sample, c.old, c.new, 1); out != want {
			t.Errorf("%s:\n%s", c.name, out)
		}
	}
	out, err := RemoveProp(sample, "жанр")
	must(t, err)
	if out != strings.Replace(sample, "жанр:\n  - роман\n  - \"[[Ссылка]]\"\n", "", 1) {
		t.Error(out)
	}
	for text, want := range map[string]string{
		"":                       "---\nа: 1\n---\n",
		"Текст\r\nещё":           "---\r\nа: 1\r\n---\r\nТекст\r\nещё",
		"---\nчерта":             "---\nа: 1\n---\n---\nчерта",
		"---\r\nб: 2\r\n---\r\n": "---\r\nб: 2\r\nа: 1\r\n---\r\n",
		"\ufeffТ":                "\ufeff---\nа: 1\n---\nТ",
		"---\n---\nТ":            "---\nа: 1\n---\nТ",
	} {
		if out, err := SetProp(text, "а", Number, Value{"1"}); err != nil || out != want {
			t.Errorf("%q → %q %v", text, out, err)
		}
	}
	if out, err := RemoveProp("Т", "а"); err != nil || out != "Т" {
		t.Error(out, err)
	}
	if _, err := SetProp("", "а", Number, Value{"x"}); err == nil {
		t.Error("не число")
	}
}

// Любой текст и любое значение: записанное читается тем же, остальное цело.
func FuzzSetProp(f *testing.F) {
	f.Add(sample, "оценка", "9", "а")
	f.Add("---\nа:\n- б\n\n- в\nг: 1\n---", "а", "- x", "# y")
	f.Fuzz(func(t *testing.T, text, name, a, b string) {
		for _, c := range []struct {
			k Kind
			v Value
		}{{Text, Value{a}}, {Multi, Value{a, b}}, {Multi, nil}} {
			out, err := SetProp(text, name, c.k, c.v)
			if err != nil {
				if out != text {
					t.Fatal("ошибка, а текст другой")
				}
				continue
			}
			v, ok := ReadProps(out).Get(name)
			if !ok || v.Empty() != c.v.Empty() || !v.Empty() && !slices.Equal(v, c.v) {
				t.Fatalf("%q → %q\n%s", c.v, v, out)
			}
			if again, err := SetProp(out, name, c.k, c.v); err != nil || again != out {
				t.Fatalf("второй раз иначе: %v\n%q\n%q", err, out, again)
			}
		}
	})
}
