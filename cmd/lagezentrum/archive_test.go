package main

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// archiveBase — база с двумя папками, слоем и заметкой в корне.
func archiveBase(t *testing.T) string {
	t.Helper()
	b := filepath.Join(t.TempDir(), "база")
	os.MkdirAll(filepath.Join(b, MarkerDir), 0o700)
	for p, text := range map[string]string{
		"Право/Иск.md": "иск", "Право/Иск.md.layers/слой.md": "слой", "Право/Рим/Закон.md": "закон", "Право/Рим/Сенат.md": "сенат", "корень.md": "корень",
	} {
		put(t, b, p, text)
	}
	return b
}

// baseTexts — все файлы: «путь=текст», архив — от «@/».
func baseTexts(t *testing.T, base string) string {
	t.Helper()
	var out []string
	filepath.WalkDir(base, func(p string, d fs.DirEntry, err error) error {
		rel, _ := filepath.Rel(base, p)
		if in := inArchive(rel); err != nil || strings.HasPrefix(rel, MarkerDir+"/") && !in && rel != ArchiveDir {
			return nil
		} else if in {
			rel = "@" + strings.TrimPrefix(rel, ArchiveDir)
		}
		if d.Type().IsRegular() {
			data, _ := os.ReadFile(p)
			out = append(out, rel+"="+string(data))
		} else if list, _ := os.ReadDir(p); d.IsDir() && len(list) == 0 && !under(rel, MarkerDir) {
			out = append(out, rel+"/")
		}
		return nil
	})
	slices.Sort(out)
	return strings.Join(out, " ")
}

// did — действие с записью в журнал, как в дереве.
func did(t *testing.T, base string) func(steps []step, err error) {
	return func(steps []step, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		if err := journalAdd(base, time.Now(), steps...); err != nil {
			t.Fatal(err)
		}
	}
}

// Файл уходит со слоями под прежний путь и возвращается; всё отменяется и повторяется.
func TestArchiveFile(t *testing.T) {
	b := archiveBase(t)
	was := baseTexts(t, b)
	did(t, b)(archiveItem(b, "Право/Иск.md"))
	away := baseTexts(t, b)
	if want := "@/Право/Иск.md.layers/слой.md=слой @/Право/Иск.md=иск"; !strings.HasPrefix(away, want) || strings.Contains(away, " Право/Иск") {
		t.Fatal(away)
	}
	a := ArchiveDir + "/Право/Иск.md"
	if s, ok := loadArchive(b).of(a + LayersExt + "/слой.md"); !ok || s.From != "Право/Иск.md.layers/слой.md" || time.Since(s.At) > time.Minute {
		t.Error(s, ok)
	}
	if _, ok := loadArchive(b).of(ArchiveDir + "/Право"); ok {
		t.Error("папку не убирали: она только показывает, где файл")
	}
	did(t, b)(restoreArchived(b, a))
	if now := baseTexts(t, b); now != was {
		t.Error(now)
	}
	if has(t, filepath.Join(b, ArchiveDir, "Право")) || len(loadArchive(b)) != 0 {
		t.Error("пустая папка осталась в архиве")
	}
	for i, want := range []string{away, was} { // отмена возврата, отмена отправки
		if _, err := journalUndo(b); err != nil || baseTexts(t, b) != want {
			t.Fatal(i, err, baseTexts(t, b))
		}
		if _, ok := loadArchive(b).of(a); ok != (i == 0) {
			t.Error("сведения", i)
		}
	}
	for i, want := range []string{away, was} {
		if _, err := journalRedo(b); err != nil || baseTexts(t, b) != want {
			t.Fatal(i, err, baseTexts(t, b))
		}
	}
}

// Имя занято — второй получает номер, а возвращается под прежним.
func TestArchiveNames(t *testing.T) {
	b := archiveBase(t)
	did(t, b)(archiveItem(b, "Право/Иск.md"))
	put(t, b, "Право/Иск.md", "второй")
	put(t, b, "Право/Иск.md.layers/слой.md", "второй слой")
	did(t, b)(archiveItem(b, "Право/Иск.md"))
	if s := baseTexts(t, b); !strings.Contains(s, "@/Право/Иск 2.md=второй") || !strings.Contains(s, "@/Право/Иск 2.md.layers/слой.md=второй слой") || !strings.Contains(s, "@/Право/Иск.md=иск") {
		t.Fatal(s)
	}
	did(t, b)(restoreArchived(b, ArchiveDir+"/Право/Иск 2.md"))
	did(t, b)(restoreArchived(b, ArchiveDir+"/Право/Иск.md"))
	if s := baseTexts(t, b); strings.Contains(s, "@") || !strings.Contains(s, "Право/Иск.md=второй") || !strings.Contains(s, "Право/Иск 2.md=иск") || !strings.Contains(s, "Право/Иск 2.md.layers/слой.md=слой") {
		t.Error(s)
	}
}

// Папка сливается с такой же — и в архиве, и при возврате; чужое не трогает.
func TestArchiveFolder(t *testing.T) {
	b := archiveBase(t)
	was := baseTexts(t, b)
	did(t, b)(archiveItem(b, "Право/Рим/Закон.md"))
	did(t, b)(archiveItem(b, "Право"))
	if s := baseTexts(t, b); strings.Contains(s, " Право") || !strings.Contains(s, "@/Право/Рим/Закон.md=закон") || !strings.Contains(s, "@/Право/Рим/Сенат.md=сенат") {
		t.Fatal(s)
	}
	if has(t, filepath.Join(b, "Право")) {
		t.Error("папка осталась в базе")
	}
	put(t, b, "Право/Рим/Новый.md", "новый")
	did(t, b)(restoreArchived(b, ArchiveDir+"/Право"))
	if s := baseTexts(t, b); s != strings.Replace(was, "Право/Рим/Сенат", "Право/Рим/Новый.md=новый Право/Рим/Сенат", 1) {
		t.Error(s)
	}
	for range 3 {
		if _, err := journalUndo(b); err != nil {
			t.Fatal(err)
		}
	}
	if s := baseTexts(t, b); s != strings.Replace(was, "Право/Рим/Сенат", "Право/Рим/Новый.md=новый Право/Рим/Сенат", 1) {
		t.Error("отмена", s)
	}
}

// Удалённое насовсем уходит и из журнала: Ctrl+Z отменяет то, что было до него.
func TestDeleteForever(t *testing.T) {
	b := archiveBase(t)
	if err := createIn(b, "Другая", true); err != nil {
		t.Fatal(err)
	}
	did(t, b)([]step{{Op: opCreate, To: "Другая", Dir: true}}, nil)
	steps, _, err := moveWithLayers(b, "Право/Иск.md", "Право/Жалоба.md")
	did(t, b)(steps, err)
	did(t, b)(archiveItem(b, "Право/Жалоба.md"))
	did(t, b)(archiveItem(b, "корень.md"))
	if _, err := deleteForever(b, ArchiveDir+"/Право"); err != nil {
		t.Fatal(err)
	}
	if s := baseTexts(t, b); strings.Contains(s, "Жалоба") || !strings.Contains(s, "@/корень.md") || !strings.Contains(s, "Право/Рим") {
		t.Fatal(s)
	}
	for i := range 2 { // возвращается корень.md, потом пропадает пустая «Другая»
		if _, err := journalUndo(b); err != nil {
			t.Fatal(i, err)
		}
	}
	if s := baseTexts(t, b); has(t, filepath.Join(b, "Другая")) || !strings.Contains(s, " корень.md=") || strings.Contains(s, "@") {
		t.Error(s)
	}
	if _, err := journalUndo(b); err != errNothingToUndo {
		t.Error(err)
	}
}

// Мимо базы и архива — отказ; не вышло — всё на месте.
func TestArchiveRefuses(t *testing.T) {
	b, out := opsBase(t)
	for _, p := range []string{"..", "../x", MarkerDir, ArchiveDir, ArchiveDir + "/заметка.md", "наружу/чужой.md", "нет.md", ""} {
		if _, err := archiveItem(b, p); err == nil {
			t.Error("в архив", p)
		}
	}
	did(t, b)(archiveItem(b, "заметка.md"))
	for _, p := range []string{"Папка", ArchiveDir, ArchiveDir + "/../journal.json", ArchiveDir + "/нет.md"} {
		if _, err := restoreArchived(b, p); err == nil {
			t.Error("вернуть", p)
		}
		if _, err := deleteForever(b, p); err == nil {
			t.Error("удалить", p)
		}
	}
	did(t, b)(archiveItem(b, "наружу")) // сама ссылка — часть базы
	if _, err := deleteForever(b, ArchiveDir+"/наружу"); err != nil || !has(t, filepath.Join(out, "чужой.md")) {
		t.Error("удалилось то, куда ведёт ссылка", err)
	}
	put(t, b, "а.passbase", "1")
	did(t, b)(archiveItem(b, "а.passbase"))
	put(t, b, "б.passbase", "2")
	was := baseTexts(t, b)
	if _, err := restoreArchived(b, ArchiveDir+"/а.passbase"); err == nil || baseTexts(t, b) != was {
		t.Error("вторая база паролей", err, baseTexts(t, b))
	}
	os.WriteFile(filepath.Join(b, ArchiveFile), []byte("не json"), 0o600)
	os.Remove(filepath.Join(b, "б.passbase"))
	if _, err := restoreArchived(b, ArchiveDir+"/а.passbase"); err != nil || !has(t, filepath.Join(b, "а.passbase")) {
		t.Error("без сведений — туда же, где лежит в архиве", err)
	}
}

// Отмена не упирается в удалённое насовсем и в созданное при возврате: сколько действий
// ни отменяй, всё живое возвращается на место.
func TestArchiveUndoFree(t *testing.T) {
	archive := func(p string) func(b string) ([]step, error) {
		return func(b string) ([]step, error) { return archiveItem(b, p) }
	}
	restore := func(p string) func(b string) ([]step, error) {
		return func(b string) ([]step, error) { return restoreArchived(b, ArchiveDir+"/"+p) }
	}
	forever := func(p string) func(b string) ([]step, error) {
		return func(b string) ([]step, error) { _, err := deleteForever(b, ArchiveDir+"/"+p); return nil, err }
	}
	move := func(from, to string) func(b string) ([]step, error) {
		return func(b string) ([]step, error) { s, _, err := moveWithLayers(b, from, to); return s, err }
	}
	mkdir := func(p string) func(b string) ([]step, error) {
		return func(b string) ([]step, error) { return []step{{Op: opCreate, To: p, Dir: true}}, createIn(b, p, true) }
	}
	for name, c := range map[string]struct {
		files string
		do    []func(b string) ([]step, error)
		want  string
	}{
		"последний файл папки":    {"D/a.md к.md", []func(string) ([]step, error){archive("к.md"), archive("D"), forever("D/a.md")}, "к.md"},
		"последний слой":          {"a.md a.md.layers/l.md", []func(string) ([]step, error){archive("a.md"), forever("a.md.layers/l.md")}, "a.md"},
		"файл унесли раньше":      {"D/a.md D/b.md к.md", []func(string) ([]step, error){archive("к.md"), move("D/a.md", "a.md"), archive("D"), forever("D")}, "D/a.md к.md"},
		"и принесли раньше":       {"a.md D/b.md", []func(string) ([]step, error){move("a.md", "D/a.md"), move("D/a.md", "c.md"), archive("D"), forever("D")}, "a.md"},
		"один из папки":           {"D/a.md D/b.md", []func(string) ([]step, error){archive("D"), restore("D/a.md")}, "D/a.md D/b.md"},
		"папка из нескольких":     {"D/E/a.md D/E/b.md", []func(string) ([]step, error){archive("D/E/a.md"), archive("D"), restore("D/E/a.md"), restore("D")}, "D/E/a.md D/E/b.md"},
		"созданная папка":         {"к.md", []func(string) ([]step, error){mkdir("D"), move("к.md", "D/к.md"), archive("D/к.md"), archive("D"), forever("D")}, ""},
		"пустая папка сливается":  {"D/a.md", []func(string) ([]step, error){mkdir("D/E"), archive("D/a.md"), archive("D")}, "D/a.md"},
		"слой, потом сам файл":    {"a.md a.md.layers/l.md a.md.layers/m.md", []func(string) ([]step, error){archive("a.md.layers/l.md"), archive("a.md"), restore("a.md.layers/l.md"), restore("a.md")}, "a.md.layers/l.md a.md.layers/m.md a.md"},
		"слой, файл без слоёв":    {"a.md a.md.layers/l.md", []func(string) ([]step, error){archive("a.md.layers/l.md"), archive("a.md"), restore("a.md.layers/l.md"), restore("a.md")}, "a.md.layers/l.md a.md"},
		"переименовали и удалили": {"a.md к.md", []func(string) ([]step, error){move("a.md", "б.md"), move("к.md", "a.md"), archive("б.md"), forever("б.md")}, "к.md"},
	} {
		b := filepath.Join(t.TempDir(), "база")
		os.MkdirAll(filepath.Join(b, MarkerDir), 0o700)
		for _, p := range strings.Fields(c.files) {
			put(t, b, p, "x")
		}
		n := 0
		for i, f := range c.do {
			steps, err := f(b)
			if err != nil {
				t.Fatal(name, i, err)
			}
			if len(steps) > 0 {
				did(t, b)(steps, nil)
				n++
			}
		}
		if s := baseTexts(t, b); strings.Contains(s, " 2") {
			t.Error(name, "лишний номер", s)
		}
		err := error(nil)
		for i := 0; err == nil && i <= n; i++ {
			_, err = journalUndo(b)
		}
		if err != errNothingToUndo {
			t.Error(name, err)
		}
		if s := strings.ReplaceAll(baseTexts(t, b), "=x", ""); s != c.want {
			t.Errorf("%s: %q, нужно %q", name, s, c.want)
		}
	}
}

// Сведения об архиве не записались — файл остаётся на месте.
func TestArchiveUnsaved(t *testing.T) {
	b := archiveBase(t)
	was := baseTexts(t, b)
	os.MkdirAll(filepath.Join(b, ArchiveFile, "x"), 0o700)
	if steps, err := archiveItem(b, "Право"); err == nil || len(steps) != 0 || baseTexts(t, b) != was {
		t.Error(steps, err, baseTexts(t, b))
	}
}

// Папка, которую отмена создала заново вместо удалённой насовсем, уходит, когда
// пустеет, — и при отмене, и при повторе; занятая остаётся.
func TestUndoMadeFolder(t *testing.T) {
	b := filepath.Join(t.TempDir(), "база")
	os.MkdirAll(filepath.Join(b, MarkerDir), 0o700)
	put(t, b, "a.md", "x")
	put(t, b, "D/E/b.md", "x")
	for _, mv := range [][2]string{{"a.md", "D/E/a.md"}, {"D/E/a.md", "c.md"}} {
		steps, _, err := moveWithLayers(b, mv[0], mv[1])
		did(t, b)(steps, err)
	}
	did(t, b)(archiveItem(b, "D"))
	if _, err := deleteForever(b, ArchiveDir+"/D"); err != nil {
		t.Fatal(err)
	}
	for i, c := range []struct {
		do   func(string) ([]step, error)
		want string
	}{
		{journalUndo, "D/E/a.md=x"}, {journalUndo, "a.md=x"},
		{journalRedo, "D/E/a.md=x"}, {journalRedo, "c.md=x"},
		{journalUndo, "D/E/a.md=x"}, {journalUndo, "a.md=x"},
		{journalRedo, "D/E/a.md=x"},
	} {
		if _, err := c.do(b); err != nil || baseTexts(t, b) != c.want {
			t.Fatal(i, err, baseTexts(t, b), "нужно", c.want)
		}
	}
	put(t, b, "D/мой.md", "y")
	if _, err := journalUndo(b); err != nil || baseTexts(t, b) != "D/мой.md=y a.md=x" {
		t.Error(err, baseTexts(t, b))
	}
}
