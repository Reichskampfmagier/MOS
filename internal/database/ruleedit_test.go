package database

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// flat — список условий строкой: a b any(c d).
func flat(list []Rule) string {
	var out []string
	for _, r := range list {
		if r.Group != "" {
			out = append(out, string(r.Group)+"("+flat(r.Rules)+")")
		} else {
			out = append(out, r.Field)
		}
	}
	return strings.Join(out, " ")
}

func at(list []Rule, path []int) Rule {
	r := Rule{Rules: list}
	for _, i := range path {
		r = r.Rules[i]
	}
	return r
}

func rf(name string) Rule { return Rule{Field: name, Op: Is, Value: "1"} }

func TestMoveRule(t *testing.T) {
	list := []Rule{rf("a"), {Group: Any, Rules: []Rule{rf("b"), {Group: None}}}, rf("c")}
	// Сверху донизу и обратно — через каждое место на экране.
	down := []string{"any(a b none()) c", "any(b a none()) c", "any(b none(a)) c", "any(b none() a) c", "any(b none()) a c", "any(b none()) c a", "any(b none()) c a"}
	path := []int{0}
	var err error
	for i, want := range down {
		if list, path, err = MoveRule(cloneRules(list), path, rf("a"), 1); err != nil || flat(list) != want || at(list, path).Field != "a" {
			t.Fatal(i, flat(list), path, err)
		}
	}
	for i := len(down) - 3; i >= -1; i-- {
		want := "a any(b none()) c"
		if i >= 0 {
			want = down[i]
		}
		if list, path, err = MoveRule(cloneRules(list), path, rf("a"), -1); err != nil || flat(list) != want || at(list, path).Field != "a" {
			t.Fatal(i, flat(list), want, path, err)
		}
	}
	if list, path, err = MoveRule(list, path, rf("a"), -1); err != nil || !slices.Equal(path, []int{0}) {
		t.Fatal(flat(list), path, err)
	}
}

func TestEditRules(t *testing.T) {
	db := New()
	if err := db.AddSource("Книги"); err != nil {
		t.Fatal(err)
	}
	was := db.Clone()
	add := func(folder string, group []int, r Rule) []int {
		t.Helper()
		var p []int
		if err := db.EditRules(FirstView, folder, func(l []Rule) (out []Rule, err error) { out, p, err = AddRule(l, group, r); return out, err }); err != nil {
			t.Fatal(err)
		}
		return p
	}
	add("", nil, rf("a"))
	g := add("", nil, Rule{Group: Any})
	if p := add("", g, rf("b")); fmt.Sprint(p) != "[1 0]" {
		t.Fatal(p)
	}
	add("Книги", nil, Rule{Field: "c"})
	if flat(db.Views[0].Filter) != "a any(b)" || flat(db.Sources[0].Rules) != "c" || CountRules(db.Views[0].Filter) != 2 || CountRules(db.Sources[0].Rules) != 0 {
		t.Fatal(db)
	}
	if len(was.Views[0].Filter)+len(was.Sources[0].Rules) != 0 {
		t.Fatal("изменился клон")
	}
	filter := func(edit func([]Rule) ([]Rule, error)) error { return db.EditRules(FirstView, "", edit) }
	// На этом месте уже другое правило.
	for _, err := range []error{
		filter(func(l []Rule) ([]Rule, error) { return RemoveRule(l, []int{0}, rf("b")) }),
		filter(func(l []Rule) ([]Rule, error) { return SetRule(l, []int{0, 0}, rf("b"), rf("x")) }),
		filter(func(l []Rule) ([]Rule, error) { return RemoveRule(l, []int{5}, rf("a")) }),
		filter(func(l []Rule) ([]Rule, error) { l, _, err := AddRule(l, []int{0}, rf("x")); return l, err }),
		filter(func(l []Rule) ([]Rule, error) { return SetRule(l, []int{0}, rf("a"), Rule{Field: "a", Op: "?"}) }),
		db.EditRules("нет", "", nil), db.EditRules("", "нет", nil),
	} {
		if err == nil || flat(db.Views[0].Filter) != "a any(b)" {
			t.Fatal(err, flat(db.Views[0].Filter))
		}
	}
	if err := filter(func(l []Rule) ([]Rule, error) { return SetRule(l, []int{1, 0}, rf("b"), rf("x")) }); err != nil || flat(db.Views[0].Filter) != "a any(x)" {
		t.Fatal(err)
	}
	if err := filter(func(l []Rule) ([]Rule, error) {
		return RemoveRule(l, []int{1}, Rule{Group: Any, Rules: []Rule{rf("x")}})
	}); err != nil || flat(db.Views[0].Filter) != "a" {
		t.Fatal(err)
	}
	text, err := db.Format()
	if err != nil {
		t.Fatal(err)
	}
	if again, err := Parse(text); err != nil || flat(again.Views[0].Filter) != "a" || flat(again.Sources[0].Rules) != "c" {
		t.Fatal(err, text)
	}
}

func TestSetSource(t *testing.T) {
	db := New()
	db.AddSource("a")
	db.AddSource("b")
	db.Sources[0].Rules = []Rule{rf("x")}
	db.NewFiles = "a"
	if db.SetSource("a", "b") == nil || db.SetSource("a", "../x") == nil || db.SetSource("нет", "c") == nil {
		t.Fatal(db.Sources)
	}
	if err := db.SetSource("a", Root); err != nil || db.Sources[0].Folder != Root || db.NewFiles != Root || len(db.Sources[0].Rules) != 1 {
		t.Fatal(err, db)
	}
	if err := db.MoveSource(Root, 1); err != nil || db.Sources[1].Folder != Root || db.check() != nil {
		t.Fatal(err, db)
	}
}
