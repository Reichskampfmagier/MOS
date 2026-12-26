package main

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"magicos/internal/desktop"
)

func noLook(string) (string, error) { return "", errors.New("not found") }

func parse(t *testing.T, text string, e env) (app, bool) {
	t.Helper()
	if e.LookPath == nil {
		e.LookPath = noLook
	}
	return menuApp(desktop.Entry{ID: "org.x.Foo.desktop", Path: "/x/foo.desktop", Keys: desktop.Parse(text)}, e)
}

func TestParseEntry(t *testing.T) {
	a, ok := parse(t, `# comment
[Desktop Entry]
Type=Application
Name=Firefox
Name[ru]=Фаерфокс
Name[de]=Feuerfuchs
GenericName=Web Browser
GenericName[ru]=Веб-браузер
Keywords=Internet;WWW;
Keywords[ru]=интернет;сеть\;веб;
Exec=/usr/lib/firefox/firefox %u
Terminal=false
StartupWMClass=firefox
X-MagicOS-Mode=bogus

[Desktop Action new-window]
Name=New Window
Exec=/usr/lib/firefox/firefox --new-window %u
`, env{})
	if !ok {
		t.Fatal("not shown")
	}
	if a.Name != "Фаерфокс" {
		t.Errorf("Name = %q, want Name[ru]", a.Name)
	}
	if !slices.Equal(a.Exec, []string{"/usr/lib/firefox/firefox"}) {
		t.Errorf("Exec = %q", a.Exec)
	}
	if a.WMClass != "firefox" || a.Terminal || a.Mode != ModeApp {
		t.Errorf("WMClass %q Terminal %v Mode %q", a.WMClass, a.Terminal, a.Mode)
	}
	for _, w := range []string{"Firefox", "Фаерфокс", "Feuerfuchs", "Web Browser", "Веб-браузер", "Internet", "WWW", "интернет", "сеть;веб"} {
		if !slices.Contains(a.Search, w) {
			t.Errorf("Search %q lacks %q", a.Search, w)
		}
	}
	if slices.Contains(a.Search, "New Window") {
		t.Error("actions group must not leak into the entry")
	}
}

// Path — рабочая папка программы.
func TestParseEntryPath(t *testing.T) {
	a, ok := parse(t, "[Desktop Entry]\nName=Foo\nExec=foo\nPath=/opt/My\\sGame\n", env{})
	if !ok || a.Dir != "/opt/My Game" {
		t.Errorf("Dir = %q", a.Dir)
	}
}

// Приложение без Exec, которое запускает D-Bus, тоже видно.
func TestParseEntryDBus(t *testing.T) {
	a, ok := parse(t, "[Desktop Entry]\nName=Foo\nDBusActivatable=true\n", env{})
	if !ok || !slices.Equal(a.Exec, []string{"gapplication", "launch", "org.x.Foo"}) {
		t.Errorf("%v %q", ok, a.Exec)
	}
}

func TestParseEntryNameFallback(t *testing.T) {
	a, ok := parse(t, "[Desktop Entry]\nType=Application\nName=Foo\nExec=foo\nX-MagicOS-Mode=full\n", env{})
	if !ok || a.Name != "Foo" || a.Mode != ModeFull {
		t.Fatalf("%v %+v", ok, a)
	}
}

// Высота строки — только число с px или %: другое до kitty не доходит.
func TestParseEntryCellHeight(t *testing.T) {
	for in, want := range map[string]string{"3px": "3px", "10%": "10%", "3": "", "": "", "3px\\nshell=x": "", "-o x": ""} {
		if a, ok := parse(t, "[Desktop Entry]\nType=Application\nName=Foo\nExec=foo\nTerminal=true\nX-MagicOS-CellHeight="+in+"\n", env{}); !ok || a.CellH != want {
			t.Errorf("%q: %v %q", in, ok, a.CellH)
		}
	}
}

func TestParseEntrySkips(t *testing.T) {
	base := "[Desktop Entry]\nName=Foo\nExec=foo\n"
	cases := map[string]string{
		"nodisplay":  base + "Type=Application\nNoDisplay=true\n",
		"onlyshowin": base + "Type=Application\nOnlyShowIn=GNOME;KDE;\n",
		"notshowin":  base + "Type=Application\nNotShowIn=sway;\n",
		"tryexec":    base + "Type=Application\nTryExec=no-such-program\n",
		"tryexecabs": base + "Type=Application\nTryExec=/no/such/program\n",
		"no exec":    "[Desktop Entry]\nType=Application\nName=Foo\n",
		"bad quotes": "[Desktop Entry]\nType=Application\nName=Foo\nExec=\"foo\n",
		"no name":    "[Desktop Entry]\nType=Application\nExec=foo\n",
	}
	for name, text := range cases {
		if _, ok := parse(t, text, env{Desktops: []string{"sway"}}); ok {
			t.Errorf("%s: shown, want skipped", name)
		}
	}
	// В своей среде OnlyShowIn показывает; TryExec, который есть, — тоже.
	found := func(string) (string, error) { return "/usr/bin/foo", nil }
	if _, ok := parse(t, base+"Type=Application\nOnlyShowIn=GNOME;sway;\nTryExec=foo\n",
		env{Desktops: []string{"sway"}, LookPath: found}); !ok {
		t.Error("OnlyShowIn=sway in sway: skipped, want shown")
	}
}

// Список — из всех папок, без спрятанных из меню.
func TestLoadApps(t *testing.T) {
	dir := t.TempDir()
	write := func(path, text string) {
		p := filepath.Join(dir, path)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	entry := func(name string) string { return "[Desktop Entry]\nType=Application\nName=" + name + "\nExec=x\n" }
	write("home/applications/a.desktop", entry("User A"))
	write("home/applications/b.desktop", entry("B")+"NoDisplay=true\n")
	write("sys/applications/a.desktop", entry("System A"))
	write("sys/applications/b.desktop", entry("System B"))
	write("sys/applications/kde/d.desktop", entry("D"))

	var got []string
	for _, a := range loadApps(env{Dirs: []string{dir + "/home", dir + "/sys"}, LookPath: noLook}) {
		got = append(got, a.ID+"="+a.Name)
	}
	if want := []string{"kde-d.desktop=D", "a.desktop=User A"}; !slices.Equal(got, want) {
		t.Errorf("apps = %q, want %q", got, want)
	}
}
