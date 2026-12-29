package disktool

import (
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
)

func find(items []Item, name string) (Item, bool) {
	i := slices.IndexFunc(items, func(i Item) bool { return i.Name == name })
	if i < 0 {
		return Item{}, false
	}
	return items[i], true
}

func TestHomeItems(t *testing.T) {
	s := fake(t, nil)
	put(t, s.Cache+"/yay/x/src", 40, 0)
	put(t, s.Cache+"/small/a", 40, 0)
	put(t, s.Cache+"/busy/a", 40, 0)
	put(t, s.Cache+"/named/a", 40, 0)
	put(t, s.Cache+"/cliphist/db", 40, 0)
	put(t, s.Cache+"/mos/state", 40, 0)
	put(t, s.Home+"/.var/app/org.x/cache/a", 40, 0)
	put(t, s.Home+"/.var/app/org.x/data/a", 40, 0)
	put(t, s.Home+"/keep/me", 40, 0)
	must(t, os.Symlink(s.Home+"/keep", s.Cache+"/link"))
	must(t, os.MkdirAll(s.Root+"/proc/42/fd", 0o755))
	must(t, os.Symlink(s.Cache+"/busy/a", s.Root+"/proc/42/fd/3"))
	must(t, os.WriteFile(s.Root+"/proc/42/comm", []byte("named\n"), 0o644))
	put(t, s.Data+"/Trash/files/x", 40, 0)

	items := s.HomeItems()
	if yay, ok := find(items, "yay builds"); !ok || yay.Kind != Yay || !yay.Safe() || yay.Root() {
		t.Errorf("yay %+v", yay)
	}
	if tr, ok := find(items, "trash"); !ok || tr.Safe() {
		t.Errorf("trash %+v", tr)
	}
	small, _ := find(items, "other caches")
	want := []string{s.Cache + "/small", s.Home + "/.var/app/org.x/cache"}
	if !slices.Equal(small.Paths, want) || small.Size < 80<<10 {
		t.Errorf("other caches %+v", small)
	}
	if len(items) != 3 {
		t.Errorf("%d items: %+v", len(items), items)
	}
}

func TestRootItems(t *testing.T) {
	none := errors.New("exit status 1")
	var s Sys
	s = fake(t, map[string]func([]string) (string, error){
		"paccache": func(a []string) (string, error) {
			switch strings.Join(a, " ") {
			case "-dvvz -k2":
				return "==> Candidate packages:\n" + s.Root + "/pkg/a-1.zst\x00" + s.Root + "/pkg/a-1.zst.sig\x00\n==> finished dry run", nil
			case "-dvvz -uk0":
				return "==> Candidate packages:\n" + s.Root + "/pkg/gone-1.zst\x00" + s.Root + "/pkg/a-1.zst\x00", nil
			}
			return "", none
		},
		"pacman": func(a []string) (string, error) {
			switch strings.Join(a, " ") {
			case "-Q":
				return "a 2-1\n", nil
			case "-Qtdq":
				return "go\nlib-a\n", nil
			case "-Rs --print --print-format %n %s -- go lib-a":
				return "lib-a 1000\ngo 5000\nlib-b 200\n", nil
			}
			return "", none
		},
	})
	put(t, s.Root+"/pkg/a-1.zst", 100, 0)
	put(t, s.Root+"/pkg/a-1.zst.sig", 4, 0)
	put(t, s.Root+"/pkg/gone-1.zst", 100, 0)
	put(t, s.Root+"/var/log/journal/id/system@x1.journal", 100, 20)
	put(t, s.Root+"/var/log/journal/id/system@x2.journal", 100, 2)
	put(t, s.Root+"/var/log/journal/id/system.journal", 100, 20)
	put(t, s.Root+"/var/lib/systemd/coredump/core.x.zst", 100, 0)

	items := s.RootItems()
	for name, kb := range map[string]int64{"old packages": 204, "old logs": 100, "crash reports": 100} {
		if it, ok := find(items, name); !ok || it.Size != kb<<10 || !it.Safe() || !it.Root() {
			t.Errorf("%s: %+v", name, it)
		}
	}
	if o, _ := find(items, "orphans"); o.Size != 6200 || strings.Join(o.Names, " ") != "go lib-a lib-b" || o.Safe() {
		t.Errorf("orphans %+v", o)
	}
}

// Чужое не попадает: только ~/.cache/имя и кэши flatpak.
func TestCleanable(t *testing.T) {
	s := fake(t, nil)
	put(t, s.Home+"/docs/a", 4, 0)
	put(t, s.Cache+"/app/a", 4, 0)
	put(t, s.Cache+"/mos/a", 4, 0)
	put(t, s.Home+"/.var/app/x/cache/a", 4, 0)
	put(t, s.Home+"/.var/app/x/data/a", 4, 0)
	must(t, os.Symlink(s.Home+"/docs", s.Cache+"/link"))
	for p, want := range map[string]bool{
		s.Cache + "/app": true, s.Home + "/.var/app/x/cache": true,
		s.Cache: false, s.Home: false, "/": false, "": false, s.Home + "/docs": false,
		s.Cache + "/mos": false, s.Cache + "/link": false, s.Cache + "/app/a": false,
		s.Cache + "/app/../../docs": false, s.Home + "/.var/app/x/data": false, s.Cache + "/absent": false,
	} {
		if s.cleanable(p) != want {
			t.Errorf("%q: %v", p, !want)
		}
	}
}

func TestUsage(t *testing.T) {
	s := fake(t, nil)
	put(t, s.Home+"/Videos/a", 5000, 0)
	put(t, s.Cache+"/app/a", 9000, 0)
	put(t, s.Cache+"/mos/a", 1500, 0)
	put(t, s.Data+"/Trash/files/a", 2000, 0)
	put(t, s.Root+"/usr/bin/a", 3000, 0)
	put(t, s.Root+"/var/lib/a", 1000, 0)
	put(t, s.Root+"/var/cache/pacman/pkg/a", 2000, 0)
	names := func(u Usage) (out []string) {
		for _, r := range u.Rows {
			out = append(out, r.Name)
		}
		return out
	}
	if g := strings.Join(names(s.HomeUsage(0)), " "); g != "temporary Videos/a trash other" {
		t.Errorf("home: %s", g)
	}
	if g := strings.Join(names(s.RootUsage(30000<<10, 10000<<10)), " "); g != "other programs temporary system" {
		t.Errorf("root: %s", g)
	}
}

func TestWatch(t *testing.T) {
	state := t.TempDir() + "/mos/disktool.json"
	step := func(free, size int64, want string) {
		t.Helper()
		w, err := Watch(state, []Volume{{Name: "/home", Size: size, Free: free}})
		must(t, err)
		got := ""
		if len(w) == 1 {
			got = w[0].Text
			if (w[0].Level == Critical) != (free < 5e9) {
				t.Errorf("level %d", w[0].Level)
			}
		}
		if got != want {
			t.Errorf("free %d: %q, want %q", free, got, want)
		}
	}
	step(100e9, 1000e9, "")
	step(12e9, 1000e9, "/home · 12 GB left")
	step(11e9, 1000e9, "") // уже говорили
	step(4e9, 1000e9, "/home · 4.0 GB left")
	step(5.5e9, 1000e9, "") // у самого порога
	step(4e9, 1000e9, "")
	step(21e9, 1000e9, "")
	step(4e9, 1000e9, "/home · 4.0 GB left")
	step(500e9, 1000e9, "")
	step(12e9, 1000e9, "/home · 12 GB left")
}

func TestAutoConf(t *testing.T) {
	p := t.TempDir() + "/mos/disktool.json"
	if a, err := LoadAuto(p); err != nil || a != (Auto{}) {
		t.Errorf("no file: %+v %v", a, err)
	}
	_, err := SaveAuto(p, func(a *Auto) { a.Trash = 30 })
	must(t, err)
	if a, err := LoadAuto(p); err != nil || a.Trash != 30 {
		t.Errorf("%+v %v", a, err)
	}
	if _, err := SaveAuto(p, func(a *Auto) { a.Caches = 1 }); err == nil {
		t.Error("1 day accepted")
	}
	must(t, os.WriteFile(p, []byte(`{"packages":9}`), 0o644))
	if a, err := LoadAuto(p); err == nil || a != (Auto{}) {
		t.Errorf("9 versions accepted: %+v", a)
	}
}
