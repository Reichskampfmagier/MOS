package database

import (
	"strings"
	"testing"
)

// Правка из таблицы: новая запись с готовым номером, варианты, ширина.
func TestEdit(t *testing.T) {
	db, id := books(t)
	if db.InsertRecord(id, "Дубль", 0) == nil || db.InsertRecord("", "Пусто", 0) == nil {
		t.Error("занятый или пустой номер принят")
	}
	was := db.Clone()
	db.Views[0].Filter = []Rule{{Field: "статус", Op: Is, Value: "читаю"}}
	must(t, db.InsertRecord("новый", "Мы", 0))
	if r := db.Records[len(db.Records)-1]; r.ID != "новый" || r.Values["статус"].String() != "читаю" {
		t.Error(r)
	}

	must(t, db.Set(id, "статус", "бросил"))
	must(t, db.AddOption("статус", "хочу"))
	must(t, db.AddOption("статус", "хочу"))
	notes := []Note{note("Книги/а.md", "статус: архив\nоценка: 9"), note("Другое/б.md", "статус: чужое\nоценка: 9")}
	if got := strings.Join(db.Choices("статус", notes), " "); got != "читаю прочитал хочу архив бросил" {
		t.Error("варианты:", got)
	}
	if db.AddOption("нет", "x") == nil {
		t.Error("вариант у несуществующего столбца")
	}

	must(t, db.SetWidth(0, FileName, 30))
	must(t, db.SetWidth(0, "автор", 20))
	if db.SetWidth(0, "нет", 20) == nil {
		t.Error("ширина у несуществующего столбца")
	}
	text, err := db.Format()
	must(t, err)
	again, err := Parse(text)
	must(t, err)
	w := 0
	for _, f := range again.Fields(0) {
		if f.Name == "автор" {
			w = f.Width
		}
	}
	if again.Views[0].NameWidth != 30 || w != 20 {
		t.Error("ширина не записалась:", text)
	}
	if len(was.Records) != 2 || len(was.Columns[2].Options) != 2 || was.Views[0].NameWidth != 0 {
		t.Error("правка задела копию")
	}
	if db.ViewAt("нет такого") != 0 {
		t.Error("пропавший вид — не первый")
	}
}

// With показывает ровно то, что запишет SetProp.
func TestWith(t *testing.T) {
	text := "---\nа: 1\nсложное:\n  б: 2\n---\nтекст\n"
	for _, c := range []struct {
		name string
		kind Kind
		v    Value
	}{{"а", Number, Value{"2"}}, {"а", Number, nil}, {"новое", Multi, Value{"x", "y, z"}}, {"новое", Text, Value{"да: нет"}}, {"а", Number, Value{"слово"}}, {"а", Date, Value{"--12-24"}}} {
		old := ReadProps(text)
		want, _ := old.With(c.name, c.v).Get(c.name)
		out, err := SetProp(text, c.name, c.kind.KindFor(c.v), c.v)
		must(t, err)
		got, _ := ReadProps(out).Get(c.name)
		if got.String() != want.String() {
			t.Errorf("%s: показано %q, записано %q", c.name, want, got)
		}
		if v, _ := old.Get("а"); v.String() != "1" {
			t.Error("With изменил исходное")
		}
	}
}
