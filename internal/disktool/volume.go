package disktool

import (
	"os"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

// Volume — раздел, на котором лежит /home или /.
type Volume struct {
	Name string // «/home», «/» или «/ + /home»
	Size int64  // сколько всего, как в df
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
	if shared = sourceOf(string(b), "/") == sourceOf(string(b), s.Home); shared {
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
