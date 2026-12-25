package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// tables — папка для таблиц типов в dir; возвращает путь globs2.
func tables(t *testing.T, dir string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, "mime"), 0o755); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(dir, "mime/globs2")
}

// testStore — свой файл в новой папке и файл рабочей среды, который главнее.
func testStore(t *testing.T) *mimeStore {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("XDG_RUNTIME_DIR", dir)
	own := filepath.Join(dir, "config/mimeapps.list")
	return &mimeStore{path: own, files: []string{filepath.Join(dir, "config/sway-mimeapps.list"), own, filepath.Join(dir, "sys/mimeapps.list")}}
}

func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func load(t *testing.T, s *mimeStore) []assoc {
	t.Helper()
	list, err := s.load()
	if err != nil {
		t.Fatal(err)
	}
	return list
}

// Нет ни файла, ни папки — связей нет; после сохранения файл создан.
func TestStoreMissing(t *testing.T) {
	s := testStore(t)
	if list := load(t, s); len(list) != 0 {
		t.Fatalf("absent file must be empty: %v", list)
	}
	if err := s.set([]string{"text/plain"}, "nano.desktop"); err != nil {
		t.Fatal(err)
	}
	if got := read(t, s.path); got != "[Default Applications]\ntext/plain=nano.desktop\n" {
		t.Fatalf("file content: %q", got)
	}
}

// Правки меняют только свои строки: другие разделы, комментарии (и
// закомментированные связи), пустые строки остаются, где были.
func TestEditDefault(t *testing.T) {
	const file = "# top\n[Default Applications]\ntext/plain=nano.desktop;\n# text/html=old.desktop\nimage/png = imv.desktop\n\n" +
		"[Added Associations]\ntext/plain=firefox.desktop\n"
	cases := []struct {
		name, key, app, from, want string
	}{
		{"replace", "image/png", "gimp.desktop", file, strings.Replace(file, "image/png = imv.desktop", "image/png=gimp.desktop;imv.desktop;", 1)},
		{"add", "text/html", "x.desktop", file, strings.Replace(file, "imv.desktop\n", "imv.desktop\ntext/html=x.desktop\n", 1)},
		{"remove", "text/plain", "", file, strings.Replace(file, "text/plain=nano.desktop;\n", "", 1)},
		{"remove absent", "text/html", "", file, file},
		{"no section", "a/b", "x.desktop", "[Added Associations]\na/b=y.desktop\n",
			"[Added Associations]\na/b=y.desktop\n\n[Default Applications]\na/b=x.desktop\n"},
		// Раздел в единственном числе система не читает: писать в него нельзя.
		{"wrong section", "a/b", "x.desktop", "[Default Application]\na/b=y.desktop\n",
			"[Default Application]\na/b=y.desktop\n\n[Default Applications]\na/b=x.desktop\n"},
		// Запасные приложения остаются за выбранным.
		{"fallbacks", "a/b", "c.desktop", "[Default Applications]\na/b=a.desktop;b.desktop;c.desktop\n",
			"[Default Applications]\na/b=c.desktop;a.desktop;b.desktop;\n"},
		// Тип записан дважды (и в двух разделах): действует последняя строка, остаётся одна.
		{"duplicate", "a/b", "c.desktop", "[Default Applications]\na/b=a.desktop\nx/y=z.desktop\n[Default Applications]\na/b=b.desktop\n",
			"[Default Applications]\nx/y=z.desktop\n[Default Applications]\na/b=c.desktop;b.desktop;a.desktop;\n"},
	}
	for _, c := range cases {
		s := testStore(t)
		os.MkdirAll(filepath.Dir(s.path), 0o755)
		writeTestFile(t, s.path, c.from)
		var err error
		if c.app == "" {
			err = s.remove(c.key)
		} else {
			err = s.set([]string{c.key}, c.app)
		}
		if got := read(t, s.path); err != nil || got != c.want {
			t.Errorf("%s (%v):\n%s\nwant:\n%s", c.name, err, got, c.want)
		}
	}
}

func TestParseDefaults(t *testing.T) {
	got := parseDefaults("[Default Application]\na/a=x\n[Default Applications]\n#b/b=x\n # c/c=x\nd/d = 1\n=x\nd/d=2;3\n[Other]\ne/e=x\n")
	if !slices.Equal(got, []mimeEntry{{"d/d", "2;3"}}) {
		t.Errorf("%+v", got)
	}
}

// Файл — ссылка (dotfiles): она остаётся; ссылка в никуда — ошибка, и на её
// место ничего не пишется.
func TestStoreLink(t *testing.T) {
	s := testStore(t)
	dir := filepath.Dir(s.path)
	os.MkdirAll(dir, 0o755)
	target := filepath.Join(dir, "dotfile")
	if err := os.Symlink(target, s.path); err != nil {
		t.Fatal(err)
	}
	if _, err := s.load(); err == nil {
		t.Error("broken link: no error on load")
	}
	if err := s.set([]string{"a/b"}, "x.desktop"); err == nil {
		t.Error("broken link: no error on save")
	}
	writeTestFile(t, target, "")
	if err := s.set([]string{"a/b"}, "x.desktop"); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Lstat(s.path); fi.Mode()&os.ModeSymlink == 0 || !strings.Contains(read(t, target), "a/b=x.desktop") {
		t.Error("the link must stay, the target must change")
	}
}

// У каждого типа действует самый важный файл, где он есть.
func TestStorePriority(t *testing.T) {
	s := testStore(t)
	s.names = map[string]string{"0.desktop": "0", "1.desktop": "1", "2.desktop": "2"}
	for i, f := range s.files {
		os.MkdirAll(filepath.Dir(f), 0o755)
		text := "[Default Applications]\n"
		for j, k := range []string{"a/desktop", "a/own", "a/system"} {
			if j >= i {
				text += k + "=" + []string{"0", "1", "2"}[i] + ".desktop\n"
			}
		}
		if i == 0 {
			text = "[Default Applications]\na/desktop=0.desktop\n"
		}
		writeTestFile(t, f, text)
	}
	want := []assoc{
		{mimeEntry{"a/desktop", "0.desktop"}, s.files[0], false, true},
		{mimeEntry{"a/own", "1.desktop"}, s.files[1], true, false},
		{mimeEntry{"a/system", "1.desktop"}, s.files[1], true, false},
	}
	if got := load(t, s); !slices.Equal(got, want) {
		t.Errorf("%+v", got)
	}
	writeTestFile(t, s.path, "")
	if got := load(t, s); len(got) != 2 || got[1].file != s.files[2] || got[1].own || got[1].locked {
		t.Errorf("system file: %+v", got)
	}
	// Приложения из главного файла в системе нет — действует следующий.
	writeTestFile(t, s.path, "[Default Applications]\na/desktop=1.desktop\na/system=gone.desktop\n")
	delete(s.names, "0.desktop")
	want = []assoc{
		{mimeEntry{"a/desktop", "1.desktop"}, s.files[1], true, false},
		{mimeEntry{"a/system", "2.desktop"}, s.files[2], true, false}, // своя, без приложения, тоже есть: её можно удалить
	}
	if got := load(t, s); !slices.Equal(got, want) {
		t.Errorf("not installed: %+v", got)
	}
}

func TestSystemStore(t *testing.T) {
	t.Setenv("HOME", "/h")
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("XDG_CONFIG_DIRS", "")
	t.Setenv("XDG_DATA_HOME", "/d")
	t.Setenv("XDG_DATA_DIRS", "/s")
	t.Setenv("XDG_CURRENT_DESKTOP", "sway:X")
	s, err := systemStore()
	if err != nil || s.path != "/h/.config/mimeapps.list" {
		t.Fatalf("%v %q", err, s.path)
	}
	var want []string
	for _, d := range []string{"/h/.config", "/etc/xdg", "/d/applications", "/s/applications"} {
		want = append(want, d+"/sway-mimeapps.list", d+"/x-mimeapps.list", d+"/mimeapps.list")
	}
	if !slices.Equal(s.files, want) {
		t.Errorf("%q", s.files)
	}
}

// Перевод через системные таблицы: порядок в globs2, веса, запас mime.types.
func TestMimeMap(t *testing.T) {
	dir := t.TempDir()
	g := tables(t, dir)
	mt := filepath.Join(dir, "mime.types")
	writeTestFile(t, g,
		"# comment\n"+
			"80:text/html:*.html\n"+
			"80:text/html:*.htm\n"+
			"50:text/plain:*.txt\n"+
			"50:text/plain:*.asc\n"+
			"50:image/jpeg:*.jfif\n"+
			"50:image/jpeg:*.jpg\n"+
			"10:text/low:*.dup\n"+
			"50:text/high:*.dup\n"+
			"50:image/png:*.png\n"+
			"50:text/x-c++src:*.C:cs\n50:text/x-c++src:*.C\n"+
			"50:text/x-csrc:*.c:cs\n50:text/x-csrc:*.c\n"+
			"50:text/x-genie:*.gs:cs\n50:text/x-genie:*.gs\n")
	writeTestFile(t, filepath.Join(dir, "mime/types"), "inode/directory\napplication/vnd.x.macroEnabled.12\n")
	writeTestFile(t, mt, "# comment\ntext/x-addon  js\napplication/x-fallback  fbk1 fbk2\nimage/jpeg jpg jpeg jfif\n")
	mm := loadMimeMap([]string{dir, "/no/such/dir"}, mt)
	mm.addKnown([]appInfo{{mimes: []string{"x-scheme-handler/magnet", "application/x-own"}}})

	for key, want := range map[string]string{
		"text/html":              "html", // первое расширение в порядке таблицы
		"text/plain":             "txt",
		"text/low":               "dup",
		"text/x-addon":           "js", // из mime.types
		"application/x-fallback": "fbk1",
		"image/jpeg":             "jpg",                   // порядок mime.types, а не globs2 (там первым шёл jfif)
		"x-scheme-handler/http":  "x-scheme-handler/http", // нет расширения — сам ключ
		"text/x-csrc":            "c",                     // без пометки «:cs»
		"text/x-genie":           "gs",
	} {
		if got := mm.toType(key); got != want {
			t.Errorf("toType(%q) = %q, want %q", key, got, want)
		}
	}
	http, https := "x-scheme-handler/http", "x-scheme-handler/https"
	for in, want := range map[string][]string{
		"txt":                               {"text/plain"},
		" .HTML ":                           {"text/html"}, // точка, регистр и пробелы — неважно
		"dup":                               {"text/high"}, // решает вес
		"js":                                {"text/x-addon"},
		"fbk2":                              {"application/x-fallback"},
		"c":                                 {"text/x-csrc"}, // «:cs» — регистр важен
		"C":                                 {"text/x-c++src"},
		"GS":                                {"text/x-genie"},
		"Text/Plain":                        {"text/plain"}, // строка с «/» — MIME-тип
		"application/vnd.x.macroenabled.12": {"application/vnd.x.macroEnabled.12"},
		"inode/directory":                   {"inode/directory"},
		"application/x-own":                 {"application/x-own"}, // тип назвало приложение
		"http":                              {http},
		"https":                             {https},
		"HTTPS://":                          {https},
		"mailto:":                           {"x-scheme-handler/mailto"},
		"magnet":                            {"x-scheme-handler/magnet"},
		"x-scheme-handler/tg":               {"x-scheme-handler/tg"},
		"Browser":                           {http, https, "text/html"},

		// Такого типа нет.
		"": nil, "mkvv": nil, "image/*": nil, "[x/y": nil, "a=b": nil, "#txt": nil, "text/none": nil, "x-scheme-handler/": nil, "x-scheme-handler/a b": nil,
	} {
		if got := mm.toMime(in); !slices.Equal(got, want) {
			t.Errorf("toMime(%q) = %q, want %q", in, got, want)
		}
	}
}
