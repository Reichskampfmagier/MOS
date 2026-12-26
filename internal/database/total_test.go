package database

import (
	"strings"
	"testing"
)

func TestTotals(t *testing.T) {
	db := New()
	for _, c := range []Column{{Name: "n", Kind: Number}, {Name: "d", Kind: Date}, {Name: "c", Kind: Check}, {Name: "t", Kind: Text}} {
		must(t, db.AddColumn(c, 0))
	}
	for i, v := range [][4]string{{"9", "1990-12-24", "true", "а"}, {"9", "2001-01-02", "false", ""}, {"8", "", "true", "б"}, {"", "", "", ""}} {
		id := db.AddRecord(string(rune('a'+i)), 0)
		for j, c := range db.Columns {
			must(t, db.Set(id, c.Name, v[j]))
		}
	}
	db.Records[3].Values = map[string]Value{"n": {"много"}, "d": {"вчера"}} // не подходит — не в счёт
	is := func(x Total, field, want string) {
		t.Helper()
		rows, _ := db.Rows(0, nil)
		if got := db.TotalOf(x, field, rows); got != want {
			t.Fatalf("%s %s: %q, нужно %q", x, field, got, want)
		}
	}
	is(Count, FileName, "4")
	is(Count, "n", "3")
	is(Sum, "n", "26")
	is(Average, "n", "8.7")
	is(Min, "n", "8")
	is(Max, "n", "9")
	is(Count, "d", "2")
	is(Earliest, "d", "1990-12-24")
	is(Latest, "d", "2001-01-02")
	is(Count, "c", "2")
	is(Count, "t", "2")
	must(t, db.Set(db.Records[2].ID, "n", "0.1"))
	must(t, db.Set(db.Records[1].ID, "n", "0.2"))
	must(t, db.Set(db.Records[0].ID, "n", ""))
	is(Sum, "n", "0.3") // без хвоста двоичной дроби
	is(Average, "n", "0.15")
	db.Views[0].Filter = []Rule{{Field: "n", Op: More, Value: "100"}}
	is(Average, "n", "")
	is(Count, "n", "0")
}

// Итог и единица — в файле, идут за столбцом; другой вид, которому итог не
// подходит, его убирает.
func TestTotalsKeep(t *testing.T) {
	db, _ := books(t)
	must(t, db.SetTotal(0, "оценка", Average))
	must(t, db.SetTotal(0, FileName, Count))
	must(t, db.SetUnit("оценка", "kg"))
	if db.SetTotal(0, "автор", Sum) == nil || db.SetTotal(0, "нет", Count) == nil || db.SetUnit("нет", "kg") == nil || db.SetUnit("оценка", "a\nb") == nil {
		t.Fatal("годится негодное")
	}
	copy := db.Clone()
	must(t, copy.RenameColumn("оценка", "балл", false))
	text, err := copy.Format()
	must(t, err)
	if !strings.Contains(text, `"totals":{"file.name":"count","балл":"average"}`) || !strings.Contains(text, `"unit":"kg"`) {
		t.Fatal(text)
	}
	back, err := Parse(text)
	must(t, err)
	if back.TotalAt(0, "балл") != Average || back.UnitOf("балл") != "kg" {
		t.Fatal(back.Views[0].Totals)
	}
	if db.TotalAt(0, "оценка") != Average {
		t.Fatal("правка копии видна в базе")
	}
	must(t, copy.SetKind("балл", Date))
	if len(copy.Views[0].Totals) != 1 || copy.UnitOf("балл") != "" {
		t.Fatal(copy.Views[0].Totals)
	}
	must(t, copy.RemoveColumn("балл", false))
	must(t, copy.SetTotal(0, FileName, ""))
	if text, _ = copy.Format(); strings.Contains(text, "totals") {
		t.Fatal(text)
	}
	if _, err := Parse(`{"version":1,"views":[{"name":"all","totals":{"file.name":"median"}}]}`); err == nil {
		t.Fatal("неизвестный итог")
	}
}
