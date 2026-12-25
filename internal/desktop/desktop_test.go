package desktop

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func entry(text string) Entry { return Entry{Path: "/x/foo.desktop", Keys: Parse(text)} }

func TestParse(t *testing.T) {
	e := entry(`# comment
[Desktop Entry]
Type=Application
Name = Firefox
Name[ru]=Фаерфокс
Name=Second
Keywords[ru]=интернет;сеть\;веб;

[Desktop Action new-window]
Name=New Window
Icon=action
`)
	if e.Name() != "Фаерфокс" || e.Text("Name") != "Firefox" {
		t.Errorf("Name = %q, %q", e.Name(), e.Text("Name"))
	}
	if e.Text("Icon") != "" {
		t.Error("actions group must not leak into the entry")
	}
	if got := e.List("Keywords[ru]"); !slices.Equal(got, []string{"интернет", "сеть;веб"}) {
		t.Errorf("list = %q", got)
	}
}

// Метка BOM в начале файла не прячет первый раздел.
func TestParseBOM(t *testing.T) {
	if e := entry("\ufeff[Desktop Entry]\r\nName=Foo\r\n"); e.Name() != "Foo" {
		t.Errorf("Name = %q", e.Name())
	}
}

func TestInstalled(t *testing.T) {
	none := func(string) (string, error) { return "", errors.New("not found") }
	found := func(string) (string, error) { return "/usr/bin/foo", nil }
	if !entry("[Desktop Entry]\n").Installed(none) {
		t.Error("no TryExec — installed")
	}
	e := entry("[Desktop Entry]\nTryExec=foo\n")
	if e.Installed(none) || !e.Installed(found) {
		t.Error("TryExec by name")
	}
	if entry("[Desktop Entry]\nTryExec=/no/such/program\n").Installed(found) {
		t.Error("TryExec by path")
	}
}

func TestCommand(t *testing.T) {
	cases := []struct {
		in   string // как в файле
		want []string
	}{
		{`foo %F`, []string{"foo"}},
		{`foo  --a   %U`, []string{"foo", "--a"}},
		{`"/opt/My App/run" --x`, []string{"/opt/My App/run", "--x"}},
		{`sh -c "echo \\"hi\\" \\$HOME \\\\ \\` + "`x\\\\`" + `"`, []string{"sh", "-c", "echo \"hi\" $HOME \\ `x`"}},
		{`foo %i --name=%c 100%%`, []string{"foo", "--icon", "foo-icon", "--name=Foo", "100%"}},
		{`foo --file=%k`, []string{"foo", "--file=/x/foo.desktop"}},
		{`foo --url=%u ""`, []string{"foo", "--url=", ""}},
		// Ярлыки Wine: пробел и черта экранированы без кавычек.
		{`env WINEPREFIX="/home/u/.wine" wine C:\\\\ProgramData\\\\Start\\ Menu\\\\App.lnk`,
			[]string{"env", "WINEPREFIX=/home/u/.wine", "wine", `C:\ProgramData\Start Menu\App.lnk`}},
		{`foo \\ bar`, []string{"foo", " bar"}},
	}
	for _, c := range cases {
		e := entry("[Desktop Entry]\nName=Foo\nIcon=foo-icon\nExec=" + c.in + "\n")
		got, err := e.Command()
		if err != nil || !slices.Equal(got, c.want) {
			t.Errorf("%s = %q, %v; want %q", c.in, got, err, c.want)
		}
	}
	for _, bad := range []string{"", `"foo`, "%u"} {
		if got, err := entry("[Desktop Entry]\nExec=" + bad + "\n").Command(); err == nil {
			t.Errorf("Exec %q = %q, want an error", bad, got)
		}
	}
}

func TestUnescape(t *testing.T) {
	if got := Unescape(`a\sb\\c\nd\q`); got != "a b\\c\nd\\q" {
		t.Errorf("Unescape = %q", got)
	}
}

func app(name string) string { return "[Desktop Entry]\nType=Application\nName=" + name + "\nExec=x\n" }

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func link(t *testing.T, to, path string) {
	t.Helper()
	if err := os.Symlink(to, path); err != nil {
		t.Fatal(err)
	}
}

func ids(list []Entry) []string {
	var out []string
	for _, e := range list {
		out = append(out, e.ID+"="+e.Name())
	}
	return out
}

// Пользовательский файл перекрывает системный с тем же id, даже скрытый или
// пустой; id файла во вложенной папке — путь через «-».
func TestLoad(t *testing.T) {
	dir := t.TempDir()
	home, sys := filepath.Join(dir, "home"), filepath.Join(dir, "sys")
	write(t, home+"/applications/a.desktop", app("User A"))
	write(t, home+"/applications/b.desktop", app("B")+"Hidden=true\n")
	link(t, "/dev/null", home+"/applications/n.desktop")
	write(t, sys+"/applications/a.desktop", app("System A"))
	write(t, sys+"/applications/b.desktop", app("System B"))
	write(t, sys+"/applications/n.desktop", app("System N"))
	write(t, sys+"/applications/c.desktop", app("c"))
	write(t, sys+"/applications/wine/Programs/d.desktop", app("D")+"NoDisplay=true\n")
	write(t, sys+"/applications/l.desktop", "[Desktop Entry]\nType=Link\nName=L\n")
	write(t, sys+"/applications/notes.txt", app("not a desktop file"))

	want := []string{"c.desktop=c", "wine-Programs-d.desktop=D", "a.desktop=User A"}
	if got := ids(Load([]string{home, sys, dir + "/none"})); !slices.Equal(got, want) {
		t.Errorf("%q, want %q", got, want)
	}
}

// Папка-ссылка (stow) читается, вложенная — тоже; ссылка по кругу не
// зацикливает.
func TestLoadLinkedDirs(t *testing.T) {
	dir := t.TempDir()
	write(t, dir+"/dot/apps/a.desktop", app("A"))
	write(t, dir+"/dot/sub/b.desktop", app("B"))
	link(t, dir+"/dot/sub", dir+"/dot/apps/wine")
	link(t, dir+"/dot/apps", dir+"/dot/sub/loop")
	os.MkdirAll(dir+"/home", 0o755)
	link(t, dir+"/dot/apps", dir+"/home/applications")
	want := []string{"a.desktop=A", "wine-b.desktop=B"}
	if got := ids(Load([]string{dir + "/home"})); !slices.Equal(got, want) {
		t.Errorf("%q, want %q", got, want)
	}
}

func TestDirs(t *testing.T) {
	t.Setenv("HOME", "/h")
	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("XDG_DATA_DIRS", "")
	if got := Dirs(); !slices.Equal(got, []string{"/h/.local/share", "/usr/local/share", "/usr/share"}) {
		t.Errorf("default = %q", got)
	}
	t.Setenv("XDG_DATA_HOME", "/d")
	t.Setenv("XDG_DATA_DIRS", "/a::rel:/b")
	if got := Dirs(); !slices.Equal(got, []string{"/d", "/a", "/b"}) {
		t.Errorf("set = %q", got)
	}
}
