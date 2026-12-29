package disktool

import (
	"cmp"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Kind — что очищается.
type Kind string

const (
	Trash    Kind = "trash"
	Yay      Kind = "yay"
	Cache    Kind = "cache"    // кэш одной программы
	Caches   Kind = "caches"   // мелкие кэши вместе
	Packages Kind = "packages" // старые версии пакетов
	Logs     Kind = "logs"     // старые журналы
	Crashes  Kind = "crashes"  // отчёты о падениях
	Orphans  Kind = "orphans"
)

// Item — строка очистки.
type Item struct {
	Kind  Kind
	Name  string
	Size  int64
	Busy  bool     // программа работает: её кэш не трогаем
	Names []string // сироты по именам
	Paths []string // кэши: что удалить
}

// Key — чем строка отличается от других: имя кэша может совпасть с чем
// угодно, и с «orphans» тоже.
func (i Item) Key() string { return string(i.Kind) + " " + i.Name }

// Root — нужны права root.
func (i Item) Root() bool {
	return i.Kind == Packages || i.Kind == Logs || i.Kind == Crashes || i.Kind == Orphans
}

// Safe — отмечено заранее: вернётся само. Корзина — файлы человека, а
// сиротой pacman считает и пакет, которым пользуются.
func (i Item) Safe() bool { return i.Kind != Trash && i.Kind != Orphans && !i.Busy }

const (
	bigCache = 100e6 // мельче — в «other caches»
	maxCache = 6     // больше отдельных строк не показываем
)

// Ручная очистка: сколько старых версий пакетов оставить и за сколько дней
// журналы.
const (
	ManualKeep = 1
	ManualDays = 14
)

// kept — в ~/.cache, но не временное: история буфера обмена и состояние MOS.
var kept = []string{"cliphist", "mos", "superfetch", "superfetch-gpu"}

// cacheDirs — кэши программ, которые можно очистить.
func (s Sys) cacheDirs() []string {
	var out []string
	if realDir(s.Cache) {
		names, _ := readNames(s.Cache)
		for _, n := range names {
			out = append(out, filepath.Join(s.Cache, n))
		}
	}
	apps := filepath.Join(s.Home, ".var/app")
	names, _ := readNames(apps)
	for _, n := range names {
		out = append(out, filepath.Join(apps, n, "cache"))
	}
	out = slices.DeleteFunc(out, func(p string) bool { return !s.cleanable(p) })
	slices.Sort(out)
	return out
}

// cleanable — path — кэш одной программы (~/.cache/имя или кэш flatpak), а
// не что-то ещё: не ссылка, не чужой диск, не из kept.
func (s Sys) cleanable(path string) bool {
	st, ok := lstat(path)
	dir := filepath.Dir(path)
	parent, pok := lstat(dir)
	if !ok || !pok || path != filepath.Clean(path) || !isDir(parent) || parent.Dev != st.Dev || st.Mode&syscall.S_IFMT == syscall.S_IFLNK {
		return false
	}
	if dir == s.Cache {
		return !slices.Contains(kept, filepath.Base(path))
	}
	apps := filepath.Join(s.Home, ".var/app")
	return filepath.Base(path) == "cache" && filepath.Dir(dir) == apps && realDir(apps)
}

// realDir — папка, а не ссылка на неё.
func realDir(path string) bool {
	st, ok := lstat(path)
	return ok && isDir(st)
}

func (s Sys) cacheName(path string) string {
	if filepath.Dir(path) == s.Cache {
		return filepath.Base(path)
	}
	return filepath.Base(filepath.Dir(path))
}

// HomeItems — что можно очистить в /home, без пустых: корзина, yay, кэши —
// крупные по одному, мелкие вместе.
func (s Sys) HomeItems() []Item {
	open := s.openFiles()
	var out, caches []Item
	if n := s.trashSize(); n > 0 {
		out = append(out, Item{Kind: Trash, Name: "trash", Size: n})
	}
	for _, p := range s.cacheDirs() {
		it := Item{Kind: Cache, Name: s.cacheName(p), Size: Size(p), Busy: open.uses(p, s.cacheName(p)), Paths: []string{p}}
		switch {
		case it.Size == 0:
		case p == filepath.Join(s.Cache, "yay"):
			it.Kind, it.Name = Yay, "yay builds"
			out = append(out, it)
		default:
			caches = append(caches, it)
		}
	}
	slices.SortStableFunc(caches, func(a, b Item) int { return cmp.Compare(b.Size, a.Size) })
	small := Item{Kind: Caches, Name: "other caches"}
	for i, c := range caches {
		if c.Size >= bigCache && i < maxCache {
			out = append(out, c)
		} else if !c.Busy { // занятые мелкие просто остаются
			small.Size += c.Size
			small.Paths = append(small.Paths, c.Paths...)
		}
	}
	if small.Size > 0 {
		out = append(out, small)
	}
	return out
}

func (s Sys) trashSize() int64 {
	if !realDir(s.trash()) {
		return 0
	}
	if names, _ := readNames(filepath.Join(s.trash(), "files")); len(names) == 0 {
		return 0
	}
	return Size(s.trash())
}

// RootItems — что можно очистить в /, без пустых.
func (s Sys) RootItems() []Item {
	var out []Item
	add := func(k Kind, name string, size int64, names []string) {
		if size > 0 || len(names) > 0 {
			out = append(out, Item{Kind: k, Name: name, Size: size, Names: names})
		}
	}
	add(Packages, "old packages", total(s.oldPackages(ManualKeep)), nil)
	add(Logs, "old logs", total(s.oldLogs(ManualDays)), nil)
	add(Crashes, "crash reports", total(s.crashes(0)), nil)
	names, size := s.orphans()
	add(Orphans, "orphans", size, names)
	return out
}

func total(paths []string) (n int64) {
	for _, p := range paths {
		n += Size(p)
	}
	return n
}

// oldPackages — скачанные пакеты, которые уберёт paccache: старше
// установленного и keep версий до него, и все версии удалённых программ.
func (s Sys) oldPackages(keep int) []string {
	var out []string
	for _, args := range packageArgs(keep) {
		b, _ := s.Run("paccache", append([]string{"-dvvz"}, args...)...) // нечего убирать — тоже ошибка
		for _, f := range strings.FieldsFunc(string(b), func(r rune) bool { return r == 0 || r == '\n' }) {
			if strings.HasPrefix(f, "/") {
				out = append(out, f)
			}
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// packageArgs — ключи paccache: сперва старые версии, потом всё от
// удалённых программ.
func packageArgs(keep int) [][]string {
	return [][]string{{"-k" + strconv.Itoa(keep+1)}, {"-uk0"}}
}

// oldLogs — законченные файлы журнала старше days дней: их и убирает
// journalctl --vacuum-time.
func (s Sys) oldLogs(days int) []string {
	return s.olderThan(days, "/var/log/journal/*/*@*.journal*")
}

// crashes — отчёты о падениях старше days дней.
func (s Sys) crashes(days int) []string {
	return s.olderThan(days, "/var/lib/systemd/coredump/core.*")
}

func (s Sys) olderThan(days int, pattern string) []string {
	files, _ := filepath.Glob(s.path(pattern))
	old := s.Now().AddDate(0, 0, -days)
	return slices.DeleteFunc(files, func(p string) bool {
		st, ok := lstat(p)
		return !ok || st.Mode&syscall.S_IFMT != syscall.S_IFREG || time.Unix(st.Mtim.Unix()).After(old)
	})
}

// orphans — сироты и всё, что уйдёт вместе с ними, и сколько они занимают.
func (s Sys) orphans() (names []string, size int64) {
	b, _ := s.Run("pacman", "-Qtdq") // сирот нет — тоже ошибка
	list := strings.Fields(string(b))
	if len(list) == 0 {
		return nil, 0
	}
	b, err := s.Run("pacman", append([]string{"-Rns", "--print", "--print-format", "%n %s", "--"}, list...)...)
	if err != nil {
		return nil, 0
	}
	for line := range strings.Lines(string(b)) {
		if f := strings.Fields(line); len(f) == 2 {
			n, _ := strconv.ParseInt(f[1], 10, 64)
			names, size = append(names, f[0]), size+n
		}
	}
	slices.Sort(names)
	return names, size
}

// opened — что сейчас открыто у программ человека.
type opened struct {
	paths []string
	names map[string]bool // имена работающих программ
}

// openFiles читает /proc: открытые файлы, текущие папки и отображённое в
// память. Чужие процессы не видны — у них и кэш чужой.
func (s Sys) openFiles() opened {
	o := opened{names: map[string]bool{}}
	proc := s.path("/proc")
	names, _ := readNames(proc)
	self := strconv.Itoa(os.Getpid())
	add := func(p string) {
		if within(p, s.Home) {
			o.paths = append(o.paths, p)
		}
	}
	link := func(p string) {
		if to, err := os.Readlink(p); err == nil {
			add(to)
		}
	}
	for _, n := range names {
		if _, err := strconv.Atoi(n); err != nil || n == self {
			continue
		}
		dir := filepath.Join(proc, n)
		if b, err := os.ReadFile(filepath.Join(dir, "comm")); err == nil {
			o.names[strings.TrimSpace(string(b))] = true
		}
		link(filepath.Join(dir, "cwd"))
		link(filepath.Join(dir, "exe"))
		fds, _ := readNames(filepath.Join(dir, "fd"))
		for _, fd := range fds {
			link(filepath.Join(dir, "fd", fd))
		}
		maps, _ := os.ReadFile(filepath.Join(dir, "maps"))
		for line := range strings.Lines(string(maps)) {
			if i := strings.IndexByte(line, '/'); i >= 0 {
				add(strings.TrimSpace(line[i:]))
			}
		}
	}
	slices.Sort(o.paths)
	o.paths = slices.Compact(o.paths)
	return o
}

func (o opened) uses(dir, name string) bool {
	return o.names[name] || slices.ContainsFunc(o.paths, func(p string) bool { return within(p, dir) })
}
