package database

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func books(t *testing.T) (Database, string) {
	db := New()
	must(t, db.AddColumn(Column{Name: "автор", Kind: Text}, 0))
	must(t, db.AddColumn(Column{Name: "оценка", Kind: Number}, 0))
	must(t, db.AddColumn(Column{Name: "статус", Kind: Choice, Options: []string{"читаю", "прочитал"}}, 0))
	must(t, db.AddColumn(Column{Name: "жанр", Kind: Multi}, 0))
	id := db.AddRecord("Дюна", 0)
	must(t, db.Set(id, "автор", "Герберт <F> & \"co\""))
	must(t, db.Set(id, "оценка", "8,5"))
	must(t, db.Set(id, "жанр", "фантастика", " роман ", "роман", ""))
	db.AddRecord("Солярис", 0)
	must(t, db.AddSource("Книги"))
	must(t, db.AddSource("Архив/Книги"))
	db.Sources[0].Rules = []Rule{{Group: Any, Rules: []Rule{{Field: "оценка", Op: AtLeast, Value: "7"}, {Field: "tags", Op: Contains, Value: "#книга"}}}}
	return db, id
}

// Записали и прочитали — та же база; запись — одна строка файла.
func TestFile(t *testing.T) {
	db, id := books(t)
	text, err := db.Format()
	must(t, err)
	if !strings.Contains(text, `<F> & \"co\"`) {
		t.Fatal("знаки не читаются глазами")
	}
	back, err := Parse(text)
	must(t, err)
	if !reflect.DeepEqual(db, back) {
		t.Fatalf("\n%#v\n%#v", db, back)
	}
	if again, _ := back.Format(); again != text {
		t.Fatal("вид файла не постоянный")
	}
	copy := db.Clone()
	must(t, copy.Set(id, "оценка", "3"))
	copy.Sources[0].Rules[0].Rules[0].Value = "1"
	must(t, copy.RenameColumn("автор", "кто", true))
	copy.Views[0].Fields[1].Width = 9
	if now, _ := db.Format(); now != text {
		t.Fatal("правка копии видна в базе")
	}
	copy = db.Clone()
	must(t, copy.Set(id, "оценка", "3"))
	other, _ := copy.Format()
	a, b, diff := strings.Split(text, "\n"), strings.Split(other, "\n"), 0
	for i := range a {
		if a[i] != b[i] {
			diff++
		}
	}
	if len(a) != len(b) || diff != 1 {
		t.Fatalf("изменилось строк: %d\n%s", diff, other)
	}
	if db, err := Parse(" \n"); err != nil || len(db.Records) != 0 {
		t.Fatal("пустой файл — пустая база")
	}
	for _, bad := range []string{
		"просто текст", "{}", `{"version":2}`, `{"version":1,"rule":{}}`, text + "x", "[]",
		`{"version":1,"columns":[{"name":"а","kind":"text"},{"name":"а","kind":"text"}]}`,
		`{"version":1,"columns":[{"name":"а","kind":"color"}]}`,
		`{"version":1,"records":[{"id":"1","name":"а"},{"id":"1","name":"б"}]}`,
		`{"version":1,"sources":[{"folder":""}]}`, `{"version":1,"sources":[{"folder":"../а"}]}`, `{"version":1,"sources":[{"folder":"/а"}]}`,
		`{"version":1,"sources":[{"folder":"а"},{"folder":"а"}]}`, `{"version":1,"newFiles":"а"}`,
		`{"version":1,"sources":[{"folder":"а","rules":[{"field":"file.size","op":"is"}]}]}`,
		`{"version":1,"sources":[{"folder":"а","rules":[{"group":"все"}]}]}`,
		`{"version":1,"views":[{"name":"а"},{"name":"а"}]}`, `{"version":1,"views":[{"name":"а","fields":[{"name":"нет"}]}]}`,
		`{"version":1,"views":[{"name":"а","sort":[{"field":"нет"}]}]}`, `{"version":1,"views":[{"name":"а","filter":[{"rules":[{}]}]}]}`,
	} {
		if _, err := Parse(bad); err == nil {
			t.Errorf("принято: %s", bad)
		}
	}
}

func TestColumns(t *testing.T) {
	db, id := books(t)
	must(t, db.RenameColumn("оценка", "балл", true))
	if v := db.Records[0].Values; v["балл"].String() != "8.5" || v["оценка"] != nil {
		t.Fatalf("%v", v)
	}
	must(t, db.RemoveColumn("жанр", true))
	if _, ok := db.Records[0].Values["жанр"]; ok || len(db.Columns) != 3 {
		t.Fatal("столбец остался")
	}
	for _, name := range []string{"", " а", "автор", "file.name", "а\nб"} {
		if db.AddColumn(Column{Name: name, Kind: Text}, 0) == nil || db.RenameColumn("балл", name, true) == nil {
			t.Errorf("принято имя %q", name)
		}
	}
	if db.Set(id, "балл", "много") == nil || db.Records[0].Values["балл"].String() != "8.5" {
		t.Fatal("негодное значение")
	}
	must(t, db.Set(id, "балл", ""))
	if _, ok := db.Records[0].Values["балл"]; ok {
		t.Fatal("пустое не стёрло")
	}
}

// Набранное приводится к виду столбца.
func TestRead(t *testing.T) {
	for _, c := range []struct {
		k        Kind
		in, want string
	}{
		{Number, "5,5", "5.5"}, {Number, "-3", "-3"}, {Number, "1,000,5", "!"}, {Number, "inf", "!"}, {Number, "0x10", "!"},
		{Date, "24.12.1990", "1990-12-24"}, {Date, "4.2.1990 8:05", "1990-02-04 08:05"}, {Date, "29.02", "--02-29"}, {Date, "24.12.", "--12-24"},
		{Date, "24-12-1990", "1990-12-24"}, {Date, "4-2-1990 8:05", "1990-02-04 08:05"}, {Date, "29-02", "--02-29"},
		{Date, "2026-12-24", "2026-12-24"}, {Date, "2026-12-24T18:30:00", "2026-12-24 18:30"}, {Date, "--12-24", "--12-24"},
		{Date, "30.02.2026", "!"}, {Date, "29.02.2025", "!"}, {Date, "--02-30", "!"}, {Date, "завтра", "!"},
		{Check, "true", "true"}, {Check, "да", "!"}, {Text, " а ", "а"}, {Choice, "новый", "новый"},
	} {
		v, err := c.k.Read(c.in)
		got := v.String()
		if err != nil {
			got = "!"
		}
		if got != c.want {
			t.Errorf("%s %q: %q, нужно %q", c.k, c.in, got, c.want)
		}
		if err == nil && !c.k.Fits(v) {
			t.Errorf("%s: своё же %q не подходит", c.k, v)
		}
	}
}

func TestMatch(t *testing.T) {
	n := Note{Path: "а/б/Ёлка.md", Created: time.Date(2026, 5, 2, 18, 30, 0, 0, time.Local),
		Props: ReadProps("---\nчисло: 10\nдень: 2026-05-02\nсписок: [один, два]\nодин: [Привет мир]\nпусто:\nтекст: Привет мир\n---\n")}
	db := New()
	must(t, db.AddColumn(Column{Name: "один", Kind: Multi}, 0))
	is := func(list ...Rule) bool { must(t, checkRules(list)); return match(list, lookup{n.field, db.kind}) }
	for _, c := range []struct {
		field string
		op    Op
		value string
		want  bool
	}{
		{FileName, Is, "елка", true}, {FileFolder, In, "а", true}, {FileFolder, In, Root, true}, {FileFolder, In, "а/б", true}, {FileFolder, In, "а/", false}, {FileFolder, Is, "а", false},
		{"число", More, "9", true}, {"число", More, "текст", false}, {"число", Is, "10.0", true}, {"число", Less, "2026-01-01", false},
		{"день", Less, "2026-10-01", true}, {"день", AtLeast, "2026-05-02", true},
		{"список", Contains, "Два", true}, {"список", Contains, "дв", false}, {"список", Lacks, "три", true}, {"список", More, "1", false},
		{"пусто", Empty, "", true}, {"нет", Empty, "", true}, {"нет", Not, "x", true}, {"нет", Less, "5", false}, {"текст", Filled, "", true},
		{"текст", Contains, "МИР", true}, {"один", Contains, "мир", false}, {"один", Contains, "привет мир", true},
		{FileCreated, Is, "2026-05-02", true}, {FileCreated, AtMost, "2026-05-02", true}, {FileCreated, More, "2026-05-02 12:00", true},
		{FileChanged, Empty, "", true}, {"нет", Is, "false", true}, {"число", Is, "false", false},
	} {
		if is(Rule{Field: c.field, Op: c.op, Value: c.value}) != c.want {
			t.Errorf("%s %s %q: не %v", c.field, c.op, c.value, c.want)
		}
	}
	yes, no, draft := Rule{Field: "число", Op: Is, Value: "10"}, Rule{Field: "число", Op: Is, Value: "9"}, Rule{Field: "число", Op: Is}
	group := func(g Group, r ...Rule) Rule { return Rule{Group: g, Rules: r} }
	for i, c := range []struct {
		r    Rule
		want bool
	}{
		{group(All, yes, no), false}, {group(Any, no, yes), true}, {group(Any, no), false}, {group(None, no), true}, {group(None, no, yes), false},
		{group(Any), true}, {group(None), true}, {draft, true}, {group(Any, draft), true}, {group(Any, draft, no), false}, {group(None, draft), true},
		{group(All, group(None, no), group(Any, group(All, yes))), true},
	} {
		if is(c.r) != c.want {
			t.Errorf("группа %d: не %v", i, c.want)
		}
	}
}
