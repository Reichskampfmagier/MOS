package database

import (
	"reflect"
	"strings"
	"testing"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func books(t *testing.T) (Database, string) {
	var db Database
	must(t, db.AddColumn(Column{Name: "автор", Kind: Text}))
	must(t, db.AddColumn(Column{Name: "оценка", Kind: Number}))
	must(t, db.AddColumn(Column{Name: "статус", Kind: Choice, Options: []string{"читаю", "прочитал"}}))
	must(t, db.AddColumn(Column{Name: "жанр", Kind: Multi}))
	id := db.AddRecord("Дюна")
	must(t, db.Set(id, "автор", "Герберт <F> & \"co\""))
	must(t, db.Set(id, "оценка", "8,5"))
	must(t, db.Set(id, "жанр", "фантастика", " роман ", "роман", ""))
	db.AddRecord("Солярис")
	db.Rule = &Rule{All: []Rule{{Field: FileFolder, Op: In, Value: "Книги"}, {Any: []Rule{{Field: "оценка", Op: AtLeast, Value: "7"}, {Field: "tags", Op: Contains, Value: "#книга"}}}}}
	return db, id
}

// Записали и прочитали — та же база; запись — одна строка файла.
func TestFile(t *testing.T) {
	db, id := books(t)
	text, err := db.Format()
	must(t, err)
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
	copy.Rule.All[1].Any[0].Value = "1"
	if now, _ := db.Format(); now != text {
		t.Fatal("правка копии видна в базе")
	}
	other, _ := func() (string, error) { copy.Rule = db.Rule; return copy.Format() }()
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
		"просто текст", "{}", `{"version":2}`, `{"version":1,"views":[]}`, text + "x", "[]",
		`{"version":1,"columns":[{"name":"а","kind":"text"},{"name":"а","kind":"text"}]}`,
		`{"version":1,"columns":[{"name":"а","kind":"color"}]}`,
		`{"version":1,"records":[{"id":"1","name":"а"},{"id":"1","name":"б"}]}`,
		`{"version":1,"rule":{}}`, `{"version":1,"rule":{"field":"file.size","op":"is"}}`,
	} {
		if _, err := Parse(bad); err == nil {
			t.Errorf("принято: %s", bad)
		}
	}
}

func TestColumns(t *testing.T) {
	db, id := books(t)
	must(t, db.RenameColumn("оценка", "балл"))
	if v := db.Records[0].Values; v["балл"].String() != "8.5" || v["оценка"] != nil {
		t.Fatalf("%v", v)
	}
	must(t, db.RemoveColumn("жанр"))
	if _, ok := db.Records[0].Values["жанр"]; ok || len(db.Columns) != 3 {
		t.Fatal("столбец остался")
	}
	for _, name := range []string{"", " а", "автор", "file.name", "а\nб"} {
		if db.AddColumn(Column{Name: name, Kind: Text}) == nil || db.RenameColumn("балл", name) == nil {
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

// Записи и заметки в одной таблице; привязанная заметка — не второй раз.
func TestRows(t *testing.T) {
	db, id := books(t)
	notes := []Note{
		{"Книги/Том 10.md", ReadProps("---\nоценка: 9\nлишнее: да\n---\n")},
		{"Книги/СССР/Том 2.md", ReadProps("---\ntags: [Книга/роман]\n---\n")},
		{"Книги/плохая.md", ReadProps("---\nоценка: 2\n---\n")},
		{"Книги.md", ReadProps("---\nоценка: 9\n---\n")},
		{"Книги/без.md", ReadProps("")},
		{"Книги/конспект.md", ReadProps("---\nоценка: 10\n---\n")},
	}
	must(t, db.SetFile(id, "Книги/конспект.md"))
	names := func(rows []Row) string {
		var out []string
		for _, r := range rows {
			out = append(out, r.Name)
		}
		return strings.Join(out, ", ")
	}
	rows := db.Rows(notes)
	if got := names(rows); got != "Дюна, Солярис, Том 10, Том 2" {
		t.Fatal(got)
	}
	if rows[0].ID != id || rows[2].ID != "" || rows[2].File != "Книги/Том 10.md" || rows[2].Values["лишнее"] != nil || rows[2].Values["оценка"].String() != "9" {
		t.Fatalf("%+v", rows)
	}
	db.Sort(rows, "", false)
	if got := names(rows); got != "Дюна, Солярис, Том 2, Том 10" {
		t.Fatal(got)
	}
	db.Sort(rows, "оценка", true)
	if got := names(rows); got != "Том 10, Дюна, Солярис, Том 2" {
		t.Fatal(got)
	}
	db.Sort(rows, "оценка", false)
	if got := names(rows); got != "Дюна, Том 10, Солярис, Том 2" {
		t.Fatal(got)
	}
	if !db.Follow([][2]string{{"Книги", "Архив/Книги"}}) || db.Records[0].File != "Архив/Книги/конспект.md" || db.Rule.All[0].Value != "Архив/Книги" {
		t.Fatalf("%+v %+v", db.Records[0], db.Rule)
	}
	if db.Follow([][2]string{{"Архив/Кни", "х"}}) {
		t.Fatal("чужая папка")
	}
	db.Rule = nil
	if n := len(db.Rows(notes)); n != 2 {
		t.Fatalf("без правила строк %d", n)
	}
}

func TestMatch(t *testing.T) {
	n := Note{"а/б/Ёлка.md", ReadProps("---\nчисло: 10\nдень: 2026-05-02\nсписок: [один, два]\nпусто:\nтекст: Привет мир\n---\n")}
	for _, c := range []struct {
		field string
		op    Op
		value string
		want  bool
	}{
		{FileName, Is, "елка", true}, {FileExt, Is, "md", true}, {FileFolder, In, "а", true}, {FileFolder, In, "", true}, {FileFolder, Is, "а", false},
		{"число", More, "9", true}, {"число", More, "текст", false}, {"число", Is, "10.0", true}, {"число", Less, "2026-01-01", false},
		{"день", Less, "2026-10-01", true}, {"день", AtLeast, "2026-05-02", true},
		{"список", Contains, "Два", true}, {"список", Contains, "дв", false}, {"список", Lacks, "три", true}, {"список", More, "1", false},
		{"пусто", Empty, "", true}, {"нет", Empty, "", true}, {"нет", Not, "x", true}, {"нет", Less, "5", false}, {"текст", Filled, "", true},
		{"текст", Contains, "МИР", true},
	} {
		r := Rule{Field: c.field, Op: c.op, Value: c.value}
		must(t, r.check())
		if r.Match(n) != c.want {
			t.Errorf("%s %s %q: не %v", c.field, c.op, c.value, c.want)
		}
	}
}
