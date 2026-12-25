package clock

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Пояс системы сменили — следующее же время уже в новом.
func TestZoneFollowsFile(t *testing.T) {
	const dir = "/usr/share/zoneinfo"
	for _, n := range []string{"Europe/Berlin", "Asia/Tokyo"} {
		if _, err := os.Stat(filepath.Join(dir, n)); err != nil {
			t.Skip("no tzdata")
		}
	}
	if tz, ok := os.LookupEnv("TZ"); ok {
		os.Unsetenv("TZ")
		defer os.Setenv("TZ", tz)
	}
	link := filepath.Join(t.TempDir(), "localtime")
	z := &zoneFile{path: link}
	if z.location() != time.Local {
		t.Fatal("no file: want the zone of the program")
	}
	for _, n := range []string{"Europe/Berlin", "Asia/Tokyo"} {
		os.Remove(link)
		if err := os.Symlink(filepath.Join(dir, n), link); err != nil {
			t.Fatal(err)
		}
		if got := z.location().String(); got != n {
			t.Fatalf("zone %q, want %q", got, n)
		}
	}
	// Файл пропал на миг, пока его меняют, — остаётся прежний пояс.
	os.Remove(link)
	if got := z.location().String(); got != "Asia/Tokyo" {
		t.Fatalf("file is gone: %q", got)
	}
}
