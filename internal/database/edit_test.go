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
	if got := strings.Join(db.Choices("статус", notes), " "); got != "прочитал хочу читаю архив бросил" {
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

// Меню таблицы: столбцы, их порядок, сортировка и виды.
func TestMenuEdits(t *testing.T) {
	db, _ := books(t)
	fields := func(i int) string {
		var out []string
		for _, f := range db.Fields(i) {
			s := f.Name
			if f.Hidden {
				s = "(" + s + ")"
			}
			out = append(out, s)
		}
		return strings.Join(out, " ")
	}
	want := func(got, want string) {
		t.Helper()
		if got != want {
			t.Errorf("%s\nнужно\n%s", got, want)
		}
		if _, err := db.Format(); err != nil {
			t.Error(err)
		}
	}
	was := db.Clone()
	want(fields(0), "file.name автор оценка статус жанр (file.folder) (file.created) (file.changed)")
	must(t, db.ShowField(0, FileFolder, true))
	must(t, db.ShowField(0, "оценка", false))
	must(t, db.MoveField(0, FileFolder, -2))
	want(fields(0), "file.name автор (оценка) file.folder статус жанр (file.created) (file.changed)")
	must(t, db.MoveField(0, "автор", 100))
	must(t, db.MoveField(0, "автор", -1))
	want(fields(0), "file.name (оценка) file.folder статус автор жанр (file.created) (file.changed)")
	must(t, db.MoveField(0, FileFolder, 1)) // через спрятанный — за один раз
	must(t, db.MoveField(0, "оценка", 2))   // а сам он стоит
	must(t, db.MoveField(0, FileFolder, -1))
	want(fields(0), "file.name (оценка) file.folder статус автор жанр (file.created) (file.changed)")
	must(t, db.SetWidth(0, FileChanged, 9)) // спрятанному — тоже
	if db.MoveField(0, "нет", 1) == nil || db.ShowField(0, "нет", true) == nil {
		t.Error("несуществующий столбец")
	}

	levels := func() string {
		s := ""
		for _, l := range db.Views[0].Sort {
			s += l.Field + map[bool]string{true: "↓ ", false: "↑ "}[l.Down]
		}
		return s
	}
	must(t, db.AddLevel(0, "оценка"))
	must(t, db.AddLevel(0, FileName))
	must(t, db.AddLevel(0, "автор"))
	must(t, db.SetLevel(0, "оценка", true))
	must(t, db.MoveLevel(0, "автор", -1))
	want(levels(), "оценка↓ автор↑ file.name↑ ")
	if db.AddLevel(0, "автор") == nil || db.AddLevel(0, "нет") == nil || db.SetLevel(0, "жанр", true) == nil {
		t.Error("негодный уровень принят")
	}
	must(t, db.RemoveLevel(0, "оценка"))
	want(levels(), "автор↑ file.name↑ ")

	_, err := db.AddView("второй", 0)
	must(t, err)
	must(t, db.ShowField(1, "жанр", false))
	if db.Views[1].Name != "второй" || strings.Contains(fields(0), "(жанр)") {
		t.Error("виды не свои:", fields(0))
	}

	must(t, db.SetKind("оценка", Choice))
	must(t, db.AddOption("оценка", "8"))
	must(t, db.AddOption("оценка", "9"))
	must(t, db.RemoveOption("оценка", "8"))
	want(strings.Join(db.Columns[1].Options, " "), "9")
	want(db.Records[0].Values["оценка"].String(), "8.5")
	if db.SetKind("оценка", "чушь") == nil {
		t.Error("вида нет")
	}
	if len(was.Views) != 1 || len(was.Views[0].Sort) != 0 || was.Columns[1].Kind != Number || len(was.Views[0].Fields) != 4 {
		t.Error("правка задела копию")
	}
}

func TestLoose(t *testing.T) {
	db, _ := books(t)
	db.Sources = []Source{{Folder: Root}}
	notes := []Note{note("а.md", "год: 1990\nдень: 2020-01-02\nесть: true\nметки: один\nпусто:\nсложное:\n  а: 1\nавтор: А"), note("б.md", "год: давно\nметки: [а, б]\nесть: false")}
	names, kinds := db.Loose(notes)
	if got := strings.Join(names, " "); got != "год день есть метки пусто сложное" {
		t.Error(got)
	}
	for name, k := range map[string]Kind{"год": Text, "день": Date, "есть": Check, "метки": Multi, "пусто": Text} {
		if kinds[name] != k {
			t.Errorf("%s: %s, нужно %s", name, kinds[name], k)
		}
	}
	if got := db.NotesWith("сложное", notes); len(got) != 1 || got[0] != "а.md" {
		t.Error(got)
	}
}

// Имя свойства меняется, остальное — байт в байт, и обратно — тоже.
func TestRenameProp(t *testing.T) {
	for _, c := range []struct{ in, from, to, want string }{
		{"---\nа: 1 # да\nб: 2\n---\nа: в тексте\n", "а", "в г", "---\nв г: 1 # да\nб: 2\n---\nа: в тексте\n"},
		{"---\r\nа:\r\n  - x\r\n---\r\n", "а", "б", "---\r\nб:\r\n  - x\r\n---\r\n"},
		{"---\nа:\n  б: 1\n---\n", "а", "в", "---\nв:\n  б: 1\n---\n"},
		{"---\nа:\n---\n", "а", "да: нет", "---\n\"да: нет\":\n---\n"},
		{"---\nа: 1\nб: 2\n---\n", "а", "б", "!"},
		{"---\nа: [1\n---\n", "а", "б", "!"},
		{"---\nа: 1\n---\n", "нет", "б", "---\nа: 1\n---\n"},
		{"текст", "а", "б", "текст"},
	} {
		got, err := RenameProp(c.in, c.from, c.to)
		if err != nil {
			if got != c.in {
				t.Error("ошибка изменила текст")
			}
			got = "!"
		}
		if got != c.want {
			t.Errorf("%q: %q, нужно %q (%v)", c.in, got, c.want, err)
		}
		if err == nil && got != c.in {
			if back, err := RenameProp(got, c.to, c.from); back != c.in {
				t.Errorf("обратно %q: %q %v", c.in, back, err)
			}
			if a, b := ReadProps(c.in).Rename(c.from, c.to).Names(), ReadProps(got).Names(); strings.Join(a, "|") != strings.Join(b, "|") {
				t.Error("на экране не то, что записано:", a, b)
			}
		}
	}
}

// Имя строки двигают, как любой столбец: место — в виде, ширина — в nameWidth.
// Вернули на первое — файл как был.
func TestMoveName(t *testing.T) {
	db, _ := books(t)
	was, _ := db.Format()
	must(t, db.SetWidth(0, FileName, 20))
	wide, _ := db.Format()
	must(t, db.MoveField(0, FileName, 2))
	if f := db.Fields(0)[2]; f.Name != FileName || f.Width != 20 || db.Views[0].Fields[2].Width != 0 {
		t.Fatal(db.Fields(0))
	}
	s, err := db.Format()
	must(t, err)
	again, err := Parse(s)
	must(t, err)
	if again.Fields(0)[2].Name != FileName {
		t.Fatal(s)
	}
	if db.ShowField(0, FileName, false) == nil {
		t.Fatal("имя спряталось")
	}
	must(t, db.MoveField(0, FileName, -2))
	if s, _ := db.Format(); s != wide || s == was {
		t.Fatal(s)
	}
}
