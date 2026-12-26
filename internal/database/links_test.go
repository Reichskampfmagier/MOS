package database

import (
	"strings"
	"testing"
)

func TestRelink(t *testing.T) {
	for _, c := range []struct{ to, text, want string }{
		{"Б", "---\nа: \"[[А]]\" # [[х]]\nб: [\"[[А]]\", 'и [[А]]']\nв:\n  - см. [[А]]\n  - иное\nг: А\n---\n[[А]]\n",
			"---\nа: \"[[Б]]\" # [[х]]\nб: [\"[[Б]]\", 'и [[Б]]']\nв:\n  - см. [[Б]]\n  - иное\nг: А\n---\n[[А]]\n"},
		{`Б"в'`, "---\r\nа: \"[[А]]\"\r\nб: ['[[А]]']\r\n---\r\n", "---\r\nа: \"[[Б\\\"в']]\"\r\nб:\r\n  - \"[[Б\\\"в']]\"\r\n---\r\n"},
		{"Б: в", "---\nа: см. [[А]]\n---\n", "---\nа: \"см. [[Б: в]]\"\n---\n"},
		{"Б", "---\nа:\n  б: \"[[А]]\"\n---\n", "---\nа:\n  б: \"[[А]]\"\n---\n"}, // непонятое не трогается
		{"Б", "[[А]]\n", "[[А]]\n"},
	} {
		got, err := Relink(c.text, func(s string) string { return strings.ReplaceAll(s, "[[А]]", "[["+c.to+"]]") })
		if err != nil || got != c.want {
			t.Errorf("%v\n%s\nнужно\n%s", err, got, c.want)
		}
	}
}

func TestDatabaseRelink(t *testing.T) {
	db, id := books(t)
	must(t, db.Set(id, "автор", "[[А]]"))
	must(t, db.Set(id, "жанр", "x", "[[А]]"))
	must(t, db.AddOption("статус", "[[А]]"))
	db.Views[0].Filter = []Rule{{Group: Any, Rules: []Rule{{Field: "автор", Op: Is, Value: "[[А]]"}}}}
	change := func(s string) string { return strings.ReplaceAll(s, "[[А]]", "[[Б]]") }
	if !db.Relink(change) || db.Relink(change) {
		t.Fatal("изменилась ли")
	}
	text, err := db.Format()
	must(t, err)
	if strings.Count(text, "[[Б]]") != 4 || strings.Contains(text, "[[А]]") {
		t.Fatal(text)
	}
}
