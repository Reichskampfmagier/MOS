package database

import (
	"slices"
	"strings"
	"testing"
	"time"
)

func names(rows []Row) string {
	var out []string
	for _, r := range rows {
		out = append(out, r.Name)
	}
	return strings.Join(out, ", ")
}

func note(path, props string) Note {
	return Note{Path: path, Props: ReadProps("---\n" + props + "\n---\n")}
}

// Записи и заметки в одной таблице: источники, фильтр, уровни сортировки.
func TestRows(t *testing.T) {
	db, id := books(t)
	notes := []Note{
		note("Книги/Том 10.md", "оценка: 9\nлишнее: да\nавтор: Я"),
		note("Книги/СССР/Том 2.md", "tags: [Книга/роман]\nавтор:\n  имя: Лем"),
		note("Книги/плохая.md", "оценка: 2"),
		note("Книги/рисунок.brht", "оценка: 9"),
		note("Книги.md", "оценка: 9"),
		note("Архив/Книги/старая.md", ""),
	}
	notes[0].Changed = time.Date(2026, 1, 2, 3, 4, 0, 0, time.Local)
	see := func(want string, all int, keep ...string) []Row {
		t.Helper()
		must(t, db.check())
		rows, left := db.Rows(0, notes, keep...)
		total := left[0]
		if left[len(left)-1] != len(rows) || len(left) != 1+len(db.Steps(0)) {
			t.Fatal(left, len(rows))
		}
		if names(rows) != want || total != all {
			t.Fatalf("%s (%d), нужно %s (%d)", names(rows), total, want, all)
		}
		return rows
	}
	rows := see("Дюна, Солярис, Том 10, Том 2, старая", 5)
	if rows[0].Key() != "#"+id || rows[2].Key() != "Книги/Том 10.md" || rows[2].Values["лишнее"] != nil ||
		rows[2].Values[FileFolder].String() != "Книги" || rows[2].Values[FileChanged].String() != "2026-01-02 03:04" {
		t.Fatalf("%+v", rows)
	}
	if rows[2].Locked["автор"] || !rows[3].Locked["автор"] || rows[3].Locked["оценка"] {
		t.Fatal("какие свойства не правятся")
	}
	v := &db.Views[0]
	v.Sort = []Level{{Field: FileName}}
	see("Дюна, Солярис, старая, Том 2, Том 10", 5)
	v.Sort = []Level{{Field: "оценка", Down: true}, {Field: FileName, Down: true}}
	see("Том 10, Дюна, Том 2, старая, Солярис", 5)
	v.Sort = []Level{{Field: "оценка"}, {Field: FileFolder}, {Field: FileName}}
	see("Дюна, Том 10, старая, Том 2, Солярис", 5)
	notes = append(notes, note("Книги/чушь.md", "оценка: много\ntags: книга"))
	see("Дюна, Том 10, чушь, старая, Том 2, Солярис", 6)
	v.Sort[0].Down = true
	see("Том 10, Дюна, чушь, старая, Том 2, Солярис", 6)
	v.Sort[0].Down, notes = false, notes[:len(notes)-1]
	v.Filter = []Rule{{Field: "оценка", Op: More, Value: "8"}}
	see("Дюна, Том 10", 5)
	see("Дюна, Том 10, старая", 5, "Архив/Книги/старая.md")
	v.Filter = []Rule{{Group: None, Rules: []Rule{{Field: FileFolder, Op: In, Value: Root}}}}
	see("Дюна, Солярис", 5)
	db.Sources = nil
	see("Дюна, Солярис", 2)
}

func TestSources(t *testing.T) {
	db, _ := books(t)
	must(t, db.SetNewFiles("Книги"))
	db.Views[0].Filter = []Rule{{Field: FileFolder, Op: Not, Value: "Книги/СССР"}}
	if !db.Follow([][2]string{{"Книги", "Полка"}}) || db.Sources[0].Folder != "Полка" || db.NewFiles != "Полка" ||
		db.Views[0].Filter[0].Value != "Полка/СССР" || db.Sources[1].Folder != "Архив/Книги" {
		t.Fatalf("%+v", db)
	}
	if db.Follow([][2]string{{"Пол", "х"}}) {
		t.Fatal("чужая папка")
	}
	db.Follow([][2]string{{"Полка", "Архив/Книги"}}) // на месте источника, папки которого нет
	if len(db.Sources) != 1 || len(db.Sources[0].Rules) != 1 || db.check() != nil {
		t.Fatalf("%+v", db.Sources)
	}
	must(t, db.AddSource("б"))
	db.Follow([][2]string{{"Архив/Книги", "б"}, {"б", "в"}}) // оба переехали
	if len(db.Sources) != 2 || db.Sources[1].Folder != "в" || db.NewFiles != "б" {
		t.Fatalf("%+v", db.Sources)
	}
	if got := db.NewFolders(); len(got) != 1 || got[0] != "б" {
		t.Fatal(got)
	}
	must(t, db.RemoveSource("б"))
	must(t, db.AddSource(Root))
	if got := db.NewFolders(); db.NewFiles != "" || len(got) != 2 {
		t.Fatal(got)
	}
	if db.AddSource("в") == nil || db.AddSource("") == nil || db.AddSource("а/../б") == nil || db.SetNewFiles("нет") == nil {
		t.Fatal("негодная папка")
	}
}

func TestViews(t *testing.T) {
	db, _ := books(t)
	i, err := db.AddView("читаю", 0)
	must(t, err)
	v := &db.Views[i]
	v.Filter = []Rule{{Field: "статус", Op: Is, Value: "читаю"}, {Group: Any, Rules: []Rule{{Field: "автор", Op: Is, Value: "Лем"}, {Field: "жанр", Op: Is, Value: "х"}}},
		{Field: "жанр", Op: Contains, Value: "роман"}, {Field: "жанр", Op: Contains, Value: "сказка"}, {Field: "автор", Op: Contains, Value: "е"}}
	v.Sort = []Level{{Field: "статус"}, {Field: "оценка"}}
	v.Fields[1].Hidden, v.Fields[2].Hidden, v.Fields[3].Hidden = true, true, true
	if len(db.Views[0].Filter) != 0 || db.Views[0].Fields[1].Hidden {
		t.Fatal("вид не отдельный")
	}
	// Новая запись сразу подходит виду — насколько это можно угадать.
	db.AddRecord("Кибериада", i)
	r := db.Records[len(db.Records)-1].Values
	if r["статус"].String() != "читаю" || r["жанр"].String() != "роман, сказка" || r["автор"] != nil {
		t.Fatalf("%v", r)
	}
	must(t, db.AddColumn(Column{Name: "год", Kind: Number}, i))
	list := func(i int) string {
		s := ""
		for _, f := range db.Fields(i) {
			if s += " " + f.Name; f.Hidden {
				s += "-"
			}
		}
		return s
	}
	if got := list(i); got != " file.name автор год оценка- статус- жанр- file.folder- file.created- file.changed-" {
		t.Fatal(got)
	}
	if got := list(0); got != " file.name автор оценка статус жанр год- file.folder- file.created- file.changed-" {
		t.Fatal(got)
	}
	db.Sources[0].Rules = []Rule{{Field: "статус", Op: Is, Value: "читаю"}}
	must(t, db.RenameColumn("статус", "чтение", false))
	v = &db.Views[i]
	if v.Filter[0].Field != "чтение" || v.Sort[0].Field != "чтение" || db.Sources[0].Rules[0].Field != "статус" || db.check() != nil {
		t.Fatalf("%+v", db)
	}
	must(t, db.RenameColumn("чтение", "статус", true))
	must(t, db.RemoveColumn("статус", true))
	must(t, db.RemoveColumn("жанр", true))
	if len(db.Sources[0].Rules) != 0 || len(v.Filter) != 2 || len(v.Filter[0].Rules) != 1 || len(v.Sort) != 1 {
		t.Fatalf("%+v", db)
	}
	_, err = db.Format()
	must(t, err)
	if _, err := db.AddView("читаю", 0); err == nil || db.RenameView(0, "читаю") == nil || db.RenameView(0, " а") == nil {
		t.Fatal("негодное имя вида")
	}
	must(t, db.RemoveView(0))
	if db.RemoveView(0) == nil {
		t.Fatal("убран последний вид")
	}
}

// Запись становится заметкой: все значения — в свойствах, строка та же.
func TestToNote(t *testing.T) {
	db, id := books(t)
	must(t, db.Set(id, "статус", "true"))
	db.Records[0].Values["оценка"] = Value{"много"} // столбцу сменили вид
	db.Sources[0].Rules = []Rule{{Field: "тип", Op: Is, Value: "книга"}, {Field: "tags", Op: Contains, Value: "полка"}}
	before, _ := db.Rows(0, nil)
	file, text, err := db.ToNote(id, "Книги", "note")
	must(t, err)
	if file != "Книги/Дюна.md" {
		t.Fatal(file)
	}
	must(t, db.RemoveRecord(id))
	after, _ := db.Rows(0, []Note{{Path: file, Props: ReadProps(text)}})
	if names(after) != "Солярис, Дюна" {
		t.Fatalf("%s\n%s", names(after), text)
	}
	for k, v := range before[0].Values {
		if after[1].Values[k].String() != v.String() {
			t.Errorf("%s: %q, было %q", k, after[1].Values[k], v)
		}
	}
	if v, _ := ReadProps(text).Get("тип"); v.String() != "книга" {
		t.Fatal(text)
	}

	id = db.AddRecord("а", 0)
	if file, text, err = db.ToNote(id, "Архив/Книги", "note"); err != nil || file != "Архив/Книги/а.md" || text != "" {
		t.Fatal(file, text, err)
	}
	for _, name := range []string{"", "а/б", ".а", "..", "а\nб", " а", strings.Repeat("я", 130)} {
		must(t, db.SetName(id, name))
		if _, _, err := db.ToNote(id, "Книги", "note"); err != errFileName {
			t.Errorf("%q: %v", name, err)
		}
	}
	must(t, db.SetName(id, "а"))
	db.Sources[0].Rules = append(db.Sources[0].Rules, Rule{Field: "оценка", Op: More, Value: "5"})
	if _, _, err := db.ToNote(id, "Книги", "note"); err != errOutside {
		t.Fatal(err)
	}
	if _, _, err := db.ToNote(id, "Другая", "note"); err == nil {
		t.Fatal("не источник")
	}
	db.Sources = nil
	if _, _, err := db.ToNote(id, "Книги", "note"); err != errNoSource {
		t.Fatal(err)
	}
	db.Sources = []Source{{Folder: Root}}
	for _, k := range FileTypes {
		must(t, db.SetNewType(k.Name))
		s, err := db.Format()
		must(t, err)
		back, err := Parse(s)
		must(t, err)
		if file, _, err := back.ToNote(id, Root, back.NewType); err != nil || file != "а"+k.Ext || !IsNote(file) {
			t.Fatal(file, err)
		}
	}
	if db.SetNewType("passbase") == nil || db.SetNewType("") != nil || IsNote("а.database") {
		t.Fatal("вид файла")
	}
	if _, _, err := db.ToNote(id, Root, ""); err == nil {
		t.Fatal("вид не выбран")
	}
	if _, err := Parse(`{"version":1,"newType":"нет"}`); err == nil {
		t.Fatal("неизвестный вид")
	}
	if file, _, err := db.ToNote(id, Root, "note"); err != nil || file != "а.md" {
		t.Fatal(file, err)
	}
}

func BenchmarkRows(b *testing.B) {
	db := New()
	_ = db.AddColumn(Column{Name: "оценка", Kind: Number}, 0)
	db.Sources = []Source{{Folder: Root}}
	db.Views[0].Sort = []Level{{Field: "оценка"}, {Field: FileName}}
	var notes []Note
	for i := range 10000 {
		n := note("а/заметка "+strings.Repeat("х", i%7)+".md", "оценка: "+string(rune('0'+i%10)))
		notes = append(notes, n)
	}
	for b.Loop() {
		db.Rows(0, notes)
	}
}

// Свободное место: записано в виде, идёт за столбцом, а без него — снова всем.
func TestFree(t *testing.T) {
	db, _ := books(t)
	text, err := db.Format()
	must(t, err)
	if strings.Contains(text, "free") {
		t.Fatal(text)
	}
	must(t, db.SetFree(0, Free{Field: "автор"}))
	must(t, db.RenameColumn("автор", "кто", false))
	text, err = db.Format()
	must(t, err)
	if !strings.Contains(text, `"free":{"field":"кто"}`) {
		t.Fatal(text)
	}
	back, err := Parse(text)
	must(t, err)
	if back.Views[0].Free.Field != "кто" {
		t.Fatal(back.Views[0].Free)
	}
	must(t, db.RemoveColumn("кто", false))
	if db.Views[0].Free != (Free{}) {
		t.Fatal(db.Views[0].Free)
	}
	must(t, db.SetFree(0, Free{Last: true}))
	must(t, db.SetFree(0, Free{Field: FileName}))
	if db.SetFree(0, Free{Field: "нет"}) == nil {
		t.Fatal("нет такого столбца")
	}
	if _, err := Parse(`{"version":1,"views":[{"name":"all","free":{"field":"нет"}}]}`); err == nil {
		t.Fatal("непонятное место")
	}
}

// Сколько строк осталось после каждого условия; недописанные не в счёт.
func TestSteps(t *testing.T) {
	db := New()
	must(t, db.AddColumn(Column{Name: "n", Kind: Number}, 0))
	for i := range 10 {
		must(t, db.Set(db.AddRecord(string(rune('a'+i)), 0), "n", string(rune('0'+i))))
	}
	db.Views[0].Filter = []Rule{{Field: "n", Op: More, Value: "3"}, {Field: "n", Op: Is}, {Group: Any, Rules: []Rule{{Field: "n", Op: Is, Value: "5"}, {Field: "n", Op: Is, Value: "7"}}}}
	rows, left := db.Rows(0, nil)
	if len(rows) != 2 || !slices.Equal(left, []int{10, 6, 2}) {
		t.Fatal(len(rows), left)
	}
	_, left = db.Rows(0, nil, "#"+db.Records[0].ID) // только что созданная видна мимо условий
	if !slices.Equal(left, []int{10, 7, 3}) {
		t.Fatal(left)
	}
}
