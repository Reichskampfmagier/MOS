package disktool

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"

	"mos/internal/diskpic"
)

// Volume — раздел, на котором лежит /home или /.
type Volume struct {
	Name string // «/home», «/» или «/ + /home»
	Kind diskpic.Kind
	Size int64 // сколько всего, как в df
	Used int64
	Free int64 // сколько достанется человеку: часть ext4 держит для root
}

// Volumes — разделы /home и /. shared — это один и тот же (btrfs, /home
// папкой внутри /): тогда home и root одинаковы.
func (s Sys) Volumes() (home, root Volume, shared bool, err error) {
	b, err := os.ReadFile(s.path("/proc/self/mountinfo"))
	if err != nil {
		return
	}
	if root, err = volume("/", s.Root); err != nil {
		return
	}
	if home, err = volume("/home", s.Home); err != nil {
		return
	}
	rootDev, homeDev := sourceOf(string(b), "/"), sourceOf(string(b), s.Home)
	root.Kind, home.Kind = s.kindOf(rootDev), s.kindOf(homeDev)
	if shared = rootDev == homeDev; shared {
		root.Name = "/ + /home"
		home = root
	}
	return
}

func volume(name, path string) (Volume, error) {
	var st unix.Statfs_t
	if err := unix.Statfs(path, &st); err != nil {
		return Volume{}, err
	}
	b := int64(st.Frsize)
	return Volume{Name: name, Size: int64(st.Blocks) * b, Used: int64(st.Blocks-st.Bfree) * b, Free: int64(st.Bavail) * b}, nil
}

// sourceOf — устройство раздела, на котором лежит path, по
// /proc/self/mountinfo. У подтомов btrfs оно одно на всех.
func sourceOf(mounts, path string) string {
	best, src := -1, ""
	for line := range strings.Lines(mounts) {
		left, right, ok := strings.Cut(line, " - ")
		f, r := strings.Fields(left), strings.Fields(right)
		if !ok || len(f) < 5 || len(r) < 2 {
			continue
		}
		at := unescape(f[4])
		// Равные — смонтированное позже лежит сверху.
		if within(path, at) && len(at) >= best {
			best, src = len(at), unescape(r[1])
		}
	}
	return src
}

// unescape — пробел и подобное в mountinfo записаны как \040.
func unescape(p string) string {
	var b strings.Builder
	for i := 0; i < len(p); i++ {
		if p[i] == '\\' && i+3 < len(p) {
			if n, err := strconv.ParseUint(p[i+1:i+4], 8, 8); err == nil {
				b.WriteByte(byte(n))
				i += 3
				continue
			}
		}
		b.WriteByte(p[i])
	}
	return b.String()
}

// kindOf — тип диска, на котором лежит устройство dev: сквозь шифрование и
// разделы. Не узнать — ssd.
func (s Sys) kindOf(dev string) diskpic.Kind {
	if real, err := filepath.EvalSymlinks(s.path(dev)); err == nil {
		dev = real
	}
	name := filepath.Base(dev)
	for range 8 { // dm поверх dm — не бесконечно
		low, _ := filepath.Glob(s.path("/sys/class/block/" + name + "/slaves/*"))
		if len(low) == 0 {
			break
		}
		name = filepath.Base(low[0])
	}
	if strings.HasPrefix(name, "nvme") {
		return diskpic.NVMe
	}
	at, err := filepath.EvalSymlinks(s.path("/sys/class/block/" + name))
	if err != nil {
		return diskpic.SSD
	}
	for _, d := range []string{at, filepath.Dir(at)} { // раздел или сам диск
		if b, err := os.ReadFile(filepath.Join(d, "queue/rotational")); err == nil {
			if strings.TrimSpace(string(b)) == "1" {
				return diskpic.HDD
			}
			break
		}
	}
	return diskpic.SSD
}
