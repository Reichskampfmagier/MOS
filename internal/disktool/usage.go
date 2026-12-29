package disktool

import (
	"cmp"
	"path/filepath"
	"slices"
	"strings"
)

// Row — строка сводки.
type Row struct {
	Name string
	Size int64
	Temp bool // это можно очистить: временное или корзина
}

// Usage — чем занят раздел: строки сводки, большое сверху.
type Usage struct {
	Rows  []Row
	Temp  int64 // временное
	Trash int64
	Sum   int64 // сколько всего насчитали
}

const (
	Temporary = "temporary"
	TrashName = "trash"
	Other     = "other"
	homeRows  = 8
)

// HomeUsage — чем занят дом человека: крупные папки и файлы, временное,
// корзина. used — сколько занято на разделе /home: чего не прочесть или нет
// среди строк, попадает в other (0 — считать только дом).
func (s Sys) HomeUsage(used int64) Usage {
	caches := s.cacheDirs()
	cut := append(slices.Clone(caches), s.trash())
	for _, k := range kept { // места занимают, но строкой не показываются
		cut = append(cut, filepath.Join(s.Cache, k))
	}
	n, cuts := Walk(s.Home, cut...)
	u := Usage{Sum: n.Size, Trash: cuts[s.trash()]}
	for _, c := range caches {
		u.Temp += cuts[c]
	}
	for _, size := range cuts {
		u.Sum += size
	}
	count := homeRows - 1 // и other
	for _, r := range []Row{{Temporary, u.Temp, true}, {TrashName, u.Trash, true}} {
		if r.Size >= keepSize {
			u.Rows = append(u.Rows, r)
			count--
		}
	}
	for _, k := range n.Biggest(count) {
		u.Rows = append(u.Rows, Row{Name: strings.TrimPrefix(k.Path, s.Home+"/"), Size: k.Size})
	}
	rest := max(used, u.Sum)
	for _, r := range u.Rows {
		rest -= r.Size
	}
	if rest >= keepSize {
		u.Rows = append(u.Rows, Row{Name: Other, Size: rest})
	}
	return u.sorted()
}

// RootUsage — чем занята система: used — сколько занято на разделе, home —
// сколько из этого /home, если он на том же разделе. Чего не прочесть без
// прав root, попадает в other.
func (s Sys) RootUsage(used, home int64) Usage {
	var u Usage
	size := func(dirs ...string) (n int64) {
		root := mountID(s.Root)
		for _, d := range dirs { // на своём разделе (/boot) — не место /
			if p := s.path(d); mountID(p) == root {
				n += Size(p)
			}
		}
		return n
	}
	temp := []string{"/var/cache/pacman/pkg", "/var/log/journal", "/var/lib/systemd/coredump"}
	u.Temp = size(temp...)
	programs := size("/usr", "/opt")
	for i, t := range temp {
		temp[i] = s.path(t)
	}
	system, _ := Walk(s.path("/var"), temp...)
	sys := system.Size + size("/etc", "/boot")
	other := max(used-home-u.Temp-programs-sys, 0)
	u.Sum = u.Temp + programs + sys + other
	u.Rows = []Row{{"programs", programs, false}, {Temporary, u.Temp, true}, {"system", sys, false}, {Other, other, false}}
	return u.sorted()
}

func (u Usage) sorted() Usage {
	slices.SortStableFunc(u.Rows, func(a, b Row) int { return cmp.Compare(b.Size, a.Size) })
	return u
}

// Short — путь p не длиннее w знаков: начало пути — многоточием.
func Short(p string, w int) string {
	for r := []rune(p); len(r) > w && w > 1; {
		if _, rest, ok := strings.Cut(strings.TrimPrefix(p, "…/"), "/"); ok {
			p = "…/" + rest
			if r = []rune(p); len(r) <= w {
				return p
			}
			continue
		}
		return string([]rune(filepath.Base(p))[:min(w-1, len([]rune(filepath.Base(p))))]) + "…"
	}
	return p
}
