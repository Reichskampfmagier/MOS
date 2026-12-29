package disktool

import (
	"os"
	"slices"
	"strings"
	"testing"
)

// fakeRoot — система с подставными paccache, journalctl и pacman: они
// удаляют файлы временной папки и записывают вызовы.
func fakeRoot(t *testing.T) (s Sys, calls *[]string) {
	calls = &[]string{}
	ask := func(name string, answers map[string]string, change func(args string)) func([]string) (string, error) {
		return func(a []string) (string, error) {
			args := strings.Join(a, " ")
			if out, ok := answers[args]; ok {
				return out, nil
			}
			*calls = append(*calls, name+" "+args)
			change(args)
			return "", nil
		}
	}
	root := ""
	at := func(p string) string { return root + p }
	answers := map[string]string{}
	s = fake(t, map[string]func([]string) (string, error){
		"paccache": ask("paccache", answers, func(a string) {
			if a == "-r -k2" {
				must(t, os.Remove(at("/pkg/a-1.zst")))
			}
		}),
		"journalctl": ask("journalctl", nil, func(string) { must(t, os.Remove(at("/var/log/journal/id/system@1.journal"))) }),
		"pacman": ask("pacman", map[string]string{"-Qtdq": "go\n", "-Rns --print --print-format %n %s -- go": "go 5000\nlib-b 200\n"},
			func(string) {}),
	})
	root = s.Root
	answers["-dvvz -k2"], answers["-dvvz -uk0"] = at("/pkg/a-1.zst")+"\x00", ""
	put(t, at("/pkg/a-1.zst"), 100, 0)
	put(t, at("/var/log/journal/id/system@1.journal"), 100, 20)
	put(t, at("/var/log/journal/id/system@2.journal"), 100, 2)
	put(t, at("/var/lib/systemd/coredump/core.old.zst"), 100, 20)
	put(t, at("/var/lib/systemd/coredump/core.new.zst"), 100, 2)
	return s, calls
}

func TestAutoRoot(t *testing.T) {
	s, calls := fakeRoot(t)
	if n, err := s.AutoRoot(Auto{}); n != 0 || err != nil || len(*calls) != 0 {
		t.Errorf("everything off: %d %v %v", n, err, *calls)
	}
	n, err := s.AutoRoot(Auto{Logs: 14, Packages: 1, Orphans: true})
	if err != nil || n != 300<<10+5200 {
		t.Errorf("freed %d, %v", n, err)
	}
	want := []string{"journalctl --quiet --vacuum-time=14d", "paccache -r -k2", "paccache -r -uk0", "pacman -Rns --noconfirm -- go lib-b"}
	if !slices.Equal(*calls, want) {
		t.Errorf("calls %q", *calls)
	}
	if there(s.Root+"/var/lib/systemd/coredump/core.old.zst") || !there(s.Root+"/var/lib/systemd/coredump/core.new.zst") {
		t.Error("wrong crash report removed")
	}
}

func TestOrphansGuard(t *testing.T) {
	s, calls := fakeRoot(t)
	if _, err := s.CleanOrphans(Digest([]string{"go"})); err == nil {
		t.Error("removed a list nobody saw")
	}
	s.Busy = func() bool { return true }
	if _, err := s.CleanOrphans(""); err == nil {
		t.Error("orphans while pacman is running")
	}
	if _, err := s.CleanPackages(1); err == nil {
		t.Error("packages while pacman is running")
	}
	if len(*calls) != 0 {
		t.Errorf("calls %q", *calls)
	}
	s.Busy = func() bool { return false }
	if n, err := s.CleanOrphans(Digest([]string{"go", "lib-b"})); n != 5200 || err != nil {
		t.Errorf("%d %v", n, err)
	}
}

func TestAutoHome(t *testing.T) {
	s := fake(t, nil)
	old := noon.AddDate(0, 0, -31)
	put(t, s.Cache+"/old/a", 40, 31)
	put(t, s.Cache+"/fresh/a", 40, 31)
	put(t, s.Cache+"/fresh/b", 1, 2)
	put(t, s.Cache+"/cliphist/db", 40, 31)
	for _, d := range []string{"/old", "/fresh", "/cliphist"} {
		must(t, os.Chtimes(s.Cache+d, old, old))
	}
	trash := func(name, date string) {
		put(t, s.Data+"/Trash/files/"+name, 40, 0)
		p := s.Data + "/Trash/info/" + name + ".trashinfo"
		put(t, p, 0, 0)
		must(t, os.WriteFile(p, []byte("[Trash Info]\nPath=/x\nDeletionDate="+date+"\n"), 0o644))
	}
	trash("old", "2026-11-20T10:00:00")
	trash("fresh", "2026-12-20T10:00:00")
	trash("odd", "who knows")

	if n, err := s.AutoHome(Auto{}); n != 0 || err != nil {
		t.Errorf("everything off: %d %v", n, err)
	}
	if n, err := s.AutoHome(Auto{Trash: 30, Caches: 30}); err != nil || n < 80<<10 {
		t.Errorf("freed %d %v", n, err)
	}
	for p, want := range map[string]bool{
		s.Cache + "/old": false, s.Cache + "/fresh/a": true, s.Cache + "/cliphist/db": true,
		s.Data + "/Trash/files/old": false, s.Data + "/Trash/info/old.trashinfo": false,
		s.Data + "/Trash/files/fresh": true, s.Data + "/Trash/files/odd": true,
	} {
		if there(p) != want {
			t.Errorf("%s: there %v", p, !want)
		}
	}
}
