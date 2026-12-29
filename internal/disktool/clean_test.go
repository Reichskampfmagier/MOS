package disktool

import (
	"os"
	"testing"
)

func there(path string) bool { _, err := os.Lstat(path); return err == nil }

// Всё — во временной папке теста (fake): настоящий дом не участвует.
func TestCleanHome(t *testing.T) {
	s := fake(t, nil)
	put(t, s.Cache+"/yay/x/src", 40, 0)
	put(t, s.Cache+"/small/a", 40, 0)
	put(t, s.Cache+"/busy/a", 40, 0)
	put(t, s.Cache+"/mos/state", 40, 0)
	put(t, s.Home+"/keep/me", 40, 0)
	put(t, s.Data+"/Trash/files/old", 40, 0)
	put(t, s.Data+"/Trash/info/old.trashinfo", 1, 0)
	must(t, os.Symlink(s.Home+"/keep", s.Cache+"/small/link"))
	must(t, os.Chmod(s.Cache+"/yay/x", 0o500))
	for _, it := range s.HomeItems() {
		if n, err := s.CleanHome(it); err != nil || n < 40<<10 {
			t.Errorf("%s: %d %v", it.Name, n, err)
		}
	}
	must(t, os.MkdirAll(s.Root+"/proc/7", 0o755))
	must(t, os.WriteFile(s.Root+"/proc/7/comm", []byte("busy\n"), 0o644))
	put(t, s.Cache+"/busy/a", 40, 0)
	if _, err := s.CleanHome(Item{Kind: Cache, Paths: []string{s.Cache + "/busy"}}); err == nil {
		t.Error("cleaned the cache of a running program")
	}
	bad := []string{s.Home + "/keep", s.Home, s.Cache, s.Cache + "/mos", s.Cache + "/busy/../../keep", "/"}
	if n, _ := s.CleanHome(Item{Kind: Caches, Paths: bad}); n != 0 {
		t.Errorf("freed %d outside caches", n)
	}
	for p, want := range map[string]bool{
		s.Cache + "/yay": false, s.Cache + "/small": false, s.Data + "/Trash/files/old": false, s.Data + "/Trash/info/old.trashinfo": false,
		s.Home + "/keep/me": true, s.Cache + "/mos/state": true, s.Cache + "/busy/a": true, s.Data + "/Trash/files": true,
	} {
		if there(p) != want {
			t.Errorf("%s: there %v", p, !want)
		}
	}
}
