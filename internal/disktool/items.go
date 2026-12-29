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

	"golang.org/x/sys/unix"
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

// bigCache — кэши мельче — вместе, в «other caches».
const bigCache = 100e6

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
	if !ok || !pok || path != filepath.Clean(path) || !isDir(parent) || mountID(path) != mountID(s.Home) || st.Mode&syscall.S_IFMT == syscall.S_IFLNK {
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
	for _, c := range caches {
		if c.Size >= bigCache {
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
	if !s.hasTrash() {
		return 0
	}
	if names, _ := readNames(filepath.Join(s.trash(), "files")); len(names) == 0 {
		return 0
	}
	return Size(s.trash())
}

// hasTrash — корзина есть, и она на том же диске, что и дом.
func (s Sys) hasTrash() bool {
	return realDir(s.trash()) && mountID(s.trash()) == mountID(s.Home)
}

// RootItems — что можно очистить в /, без пустых.
func (s Sys) RootItems() []Item {
	var out []Item
	add := func(k Kind, name string, size int64, names []string) {
		if size > 0 || len(names) > 0 {
			out = append(out, Item{Kind: k, Name: name, Size: size, Names: names})
		}
	}
	packages, _ := s.oldPackages(ManualKeep)
	add(Packages, "old packages", total(packages), nil)
	logs, _ := s.oldLogs(ManualDays)
	add(Logs, "old logs", total(logs), nil)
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

// oldPackages — скачанные пакеты, которые уберёт paccache с ключами args:
// старше установленного и keep версий до него, и все версии удалённых
// программ. paccache считает установленной самую новую из скачанных; если
// это не так (версию откатили), пакет не трогаем вовсе (-i).
func (s Sys) oldPackages(keep int) (files []string, args [][]string) {
	args = packageArgs(keep)
	files = s.paccacheDry(args)
	b, _ := s.Run("pacman", "-Q")
	var hold []string
	for line := range strings.Lines(string(b)) {
		f := strings.Fields(line)
		if len(f) == 2 && slices.ContainsFunc(files, func(p string) bool {
			return strings.HasPrefix(filepath.Base(p), f[0]+"-"+f[1]+"-")
		}) {
			hold = append(hold, f[0])
		}
	}
	if len(hold) > 0 {
		for i := range args {
			args[i] = append(args[i], "-i", strings.Join(hold, ","))
		}
		files = s.paccacheDry(args)
	}
	return files, args
}

// paccacheDry — что уберёт paccache с такими ключами.
func (s Sys) paccacheDry(sets [][]string) []string {
	var out []string
	for _, args := range sets {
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

// oldLogs — законченные файлы журнала, в которых всё старше days дней, и
// возраст, с которым их уберёт journalctl --vacuum-time. Он судит о файле по
// первой записи, поэтому возраст — такой, чтобы не задеть ни один файл, в
// котором есть и записи свежее.
func (s Sys) oldLogs(days int) (files []string, age time.Duration) {
	all, _ := filepath.Glob(s.path("/var/log/journal/*/*@*.journal*"))
	now := s.Now()
	limit := now.AddDate(0, 0, -days)
	age = now.Sub(limit)
	for _, p := range all {
		if st, ok := lstat(p); ok && !time.Unix(st.Mtim.Unix()).Before(limit) {
			age = max(age, now.Sub(firstEntry(p))+time.Minute)
		}
	}
	for _, p := range all {
		if firstEntry(p).Before(now.Add(-age)) {
			files = append(files, p)
		}
	}
	return files, age
}

// firstEntry — первая запись файла журнала, как её считает journalctl:
// время из имени (…-<время>.journal, <время>-….journal~) или самое раннее
// время самого файла.
func firstEntry(path string) time.Time {
	var st unix.Statx_t
	if unix.Statx(unix.AT_FDCWD, path, unix.AT_SYMLINK_NOFOLLOW, unix.STATX_BASIC_STATS|unix.STATX_BTIME, &st) != nil {
		return time.Unix(0, 0) // нет файла — и беречь нечего
	}
	first := time.Unix(st.Mtime.Sec, 0)
	early := func(t time.Time) {
		if t.Before(first) {
			first = t
		}
	}
	early(time.Unix(st.Atime.Sec, 0))
	early(time.Unix(st.Ctime.Sec, 0))
	if st.Mask&unix.STATX_BTIME != 0 {
		early(time.Unix(st.Btime.Sec, 0))
	}
	_, tail, _ := strings.Cut(filepath.Base(path), "@")
	stamp, _, _ := strings.Cut(tail, "-")
	if name, ok := strings.CutSuffix(tail, ".journal"); ok {
		stamp = name[strings.LastIndexByte(name, '-')+1:]
	}
	if us, err := strconv.ParseInt(stamp, 16, 64); err == nil {
		early(time.UnixMicro(us))
	}
	return first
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
	b, err := s.Run("pacman", append([]string{"-Rs", "--print", "--print-format", "%n %s", "--"}, list...)...)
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

// commLen — длиннее система имя процесса не хранит.
const commLen = 15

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
	return o.names[name[:min(len(name), commLen)]] || slices.ContainsFunc(o.paths, func(p string) bool { return within(p, dir) })
}
