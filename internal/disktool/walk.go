package disktool

import (
	"cmp"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"

	"golang.org/x/sys/unix"
)

// Node — папка или файл и сколько места он занимает на диске.
type Node struct {
	Path string
	Size int64
	Dir  bool
	Kids []Node // самое крупное внутри, большое сверху
}

const (
	keepKids = 16      // сколько вложенных помнить у папки
	keepSize = 1 << 20 // меньшее в сводку не попадёт
)

// walker считает место: жёсткие ссылки — один раз, чужие диски — нет.
type walker struct {
	dev  uint64
	mnt  uint64
	cut  map[string]bool
	slot chan struct{} // свободные работники

	mu   sync.Mutex
	seen map[uint64]bool  // файлы с несколькими именами
	cuts map[string]int64 // сколько в вырезанных папках
}

// Walk — место папки root. Папки cut считаются отдельно и в root не входят.
// Чего не прочесть — пропускается.
func Walk(root string, cut ...string) (Node, map[string]int64) {
	w := &walker{cut: map[string]bool{}, slot: make(chan struct{}, 8), seen: map[uint64]bool{}, cuts: map[string]int64{}}
	for _, c := range cut {
		w.cut[c] = true
	}
	st, ok := lstat(root)
	if !ok {
		return Node{Path: root}, w.cuts
	}
	w.dev, w.mnt = st.Dev, mountID(root)
	return w.walk(root, st), w.cuts
}

// Size — место одного файла или папки.
func Size(path string) int64 {
	n, _ := Walk(path)
	return n.Size
}

func lstat(path string) (*syscall.Stat_t, bool) {
	fi, err := os.Lstat(path)
	if err != nil {
		return nil, false
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	return st, ok
}

// mountID — на каком подключении лежит path; 0 — не узнать. Номера
// устройства мало: папка с того же диска, подключённая внутрь другой (bind),
// его не меняет.
func mountID(path string) uint64 {
	var st unix.Statx_t
	if err := unix.Statx(unix.AT_FDCWD, path, unix.AT_SYMLINK_NOFOLLOW|unix.AT_NO_AUTOMOUNT, unix.STATX_MNT_ID, &st); err != nil || st.Mask&unix.STATX_MNT_ID == 0 {
		return 0
	}
	return st.Mnt_id
}

func isDir(st *syscall.Stat_t) bool { return st.Mode&syscall.S_IFMT == syscall.S_IFDIR }

func (w *walker) walk(path string, st *syscall.Stat_t) Node {
	n := Node{Path: path, Size: st.Blocks * 512, Dir: isDir(st)}
	if !n.Dir {
		if st.Nlink > 1 {
			w.mu.Lock()
			if w.seen[st.Ino] {
				n.Size = 0
			}
			w.seen[st.Ino] = true
			w.mu.Unlock()
		}
		return n
	}
	names, _ := readNames(path)
	var mu sync.Mutex
	var wg sync.WaitGroup
	add := func(k Node) {
		mu.Lock()
		defer mu.Unlock()
		if w.cut[k.Path] {
			w.mu.Lock()
			w.cuts[k.Path] = k.Size
			w.mu.Unlock()
			return
		}
		n.Size += k.Size
		if k.Size < keepSize {
			return
		}
		n.Kids = append(n.Kids, k)
		if len(n.Kids) >= 2*keepKids {
			n.trim()
		}
	}
	for _, name := range names {
		p := filepath.Join(path, name)
		kst, ok := lstat(p)
		if !ok || kst.Dev != w.dev {
			continue
		}
		if isDir(kst) {
			if mountID(p) != w.mnt {
				continue
			}
			select {
			case w.slot <- struct{}{}:
				wg.Go(func() {
					defer func() { <-w.slot }()
					add(w.walk(p, kst))
				})
				continue
			default: // все заняты — сами
			}
		}
		add(w.walk(p, kst))
	}
	wg.Wait()
	n.trim()
	return n
}

func (n *Node) trim() {
	slices.SortFunc(n.Kids, func(a, b Node) int {
		return cmp.Or(cmp.Compare(b.Size, a.Size), strings.Compare(a.Path, b.Path))
	})
	if len(n.Kids) > keepKids {
		n.Kids = slices.Clone(n.Kids[:keepKids])
	}
}

func readNames(path string) ([]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return f.Readdirnames(-1)
}

// Biggest — count самых крупных внутри. Почти всю папку занимает одна
// вложенная — вместо папки она сама.
func (n Node) Biggest(count int) []Node {
	var out []Node
	for _, k := range n.Kids {
		for len(k.Kids) > 0 && k.Kids[0].Size*10 >= k.Size*8 {
			k = k.Kids[0]
		}
		out = append(out, k)
	}
	slices.SortStableFunc(out, func(a, b Node) int { return cmp.Compare(b.Size, a.Size) })
	return out[:min(len(out), count)]
}

// within — path лежит в dir или это он сам.
func within(path, dir string) bool {
	return path == dir || strings.HasPrefix(path, strings.TrimSuffix(dir, "/")+"/")
}
