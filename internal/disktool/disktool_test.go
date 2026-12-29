package disktool

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mos/internal/diskpic"
)

var noon = time.Date(2026, 12, 29, 12, 0, 0, 0, time.Local)

// fake — система во временной папке; программы — из progs.
func fake(t *testing.T, progs map[string]func(args []string) (string, error)) Sys {
	t.Helper()
	root := t.TempDir()
	home := filepath.Join(root, "home/me")
	s := Sys{Root: root, Home: home, Cache: filepath.Join(home, ".cache"), Data: filepath.Join(home, ".local/share"),
		Now: func() time.Time { return noon },
		Run: func(name string, args ...string) ([]byte, error) {
			f, ok := progs[name]
			if !ok {
				t.Errorf("unexpected program %s %v", name, args)
				return nil, errors.New("no program")
			}
			out, err := f(args)
			return []byte(out), err
		}}
	for _, d := range []string{home, root + "/proc"} {
		must(t, os.MkdirAll(d, 0o755))
	}
	return s
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// put — файл в kb КБ, который трогали days дней назад.
func put(t *testing.T, path string, kb, days int) {
	t.Helper()
	must(t, os.MkdirAll(filepath.Dir(path), 0o755))
	must(t, os.WriteFile(path, make([]byte, kb<<10), 0o644))
	at := noon.AddDate(0, 0, -days)
	must(t, os.Chtimes(path, at, at))
}

func TestBiggest(t *testing.T) {
	d := t.TempDir()
	put(t, d+"/Videos/Recordings/a.mp4", 3000, 0)
	put(t, d+"/Videos/Recordings/b.mp4", 3000, 0)
	put(t, d+"/Videos/note.txt", 4, 0)
	put(t, d+"/film.mkv", 5000, 0)
	put(t, d+"/Projects/a/x", 1200, 0)
	put(t, d+"/Projects/b/x", 1200, 0)
	put(t, d+"/.cache/big", 9000, 0)
	must(t, os.Link(d+"/film.mkv", d+"/same.mkv")) // второе имя места не занимает
	must(t, os.Symlink("/usr", d+"/usr"))

	n, cut := Walk(d, d+"/.cache")
	var got []string
	for _, k := range n.Biggest(8) {
		got = append(got, strings.Replace(strings.TrimPrefix(k.Path, d+"/"), "same", "film", 1))
	}
	if g := strings.Join(got, " "); g != "Videos/Recordings film.mkv Projects" {
		t.Errorf("got %s", g)
	}
	if n.Size < 13400<<10 || n.Size > 13600<<10 {
		t.Errorf("size %d", n.Size)
	}
	if c := cut[d+"/.cache"]; c < 9000<<10 || c > 9100<<10 {
		t.Errorf("cache %d", c)
	}
}

func TestVolumes(t *testing.T) {
	const ext4 = `28 1 8:2 / / rw shared:1 - ext4 /dev/mapper/root rw
61 28 259:3 / /home rw shared:2 - ext4 /dev/nvme0n1p3 rw
90 61 0:49 / /home/me/mnt rw - virtiofs x rw
`
	const btrfs = `28 1 0:25 /@ / rw shared:1 - btrfs /dev/sda2 rw,subvol=/@
61 28 0:26 /@home /home rw shared:2 - btrfs /dev/sda2 rw,subvol=/@home
`
	s := fake(t, nil)
	for _, d := range []string{"/proc/self", "/sys/class/block/root/slaves/sda2", "/sys/devices/sda/sda2", "/sys/devices/sda/queue"} {
		must(t, os.MkdirAll(s.Root+d, 0o755))
	}
	must(t, os.WriteFile(s.Root+"/sys/devices/sda/queue/rotational", []byte("1\n"), 0o644))
	must(t, os.Symlink(s.Root+"/sys/devices/sda/sda2", s.Root+"/sys/class/block/sda2"))
	if got := sourceOf(ext4, "/home/me"); got != "/dev/nvme0n1p3" {
		t.Errorf("home on %s", got)
	}
	if k := s.kindOf("/dev/mapper/root"); k != diskpic.HDD {
		t.Errorf("root kind %s", k)
	}
	if k := s.kindOf("/dev/nvme0n1p3"); k != diskpic.NVMe {
		t.Errorf("home kind %s", k)
	}
	must(t, os.WriteFile(s.Root+"/proc/self/mountinfo", []byte(btrfs), 0o644))
	home, root, shared, err := s.Volumes()
	if err != nil || !shared || home != root || root.Name != "/ + /home" || root.Free <= 0 {
		t.Errorf("%+v %+v %v %v", home, root, shared, err)
	}
}
