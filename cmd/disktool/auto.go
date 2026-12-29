package main

import (
	"fmt"
	"slices"

	"mos/internal/disktool"
	"mos/internal/theme"
)

type autoKind = disktool.AutoKind

// autoRow — строка автоочистки: из чего выбирают.
type autoRow struct {
	name   string
	kind   autoKind
	root   bool // блок /: меняется с паролем
	values []int
}

var autoRows = []autoRow{
	{"trash", disktool.AutoTrash, false, disktool.Days},
	{"unused caches", disktool.AutoCaches, false, disktool.Days},
	{"logs", disktool.AutoLogs, true, disktool.Days},
	{"old packages", disktool.AutoPackages, true, disktool.Keeps},
	{"orphans", disktool.AutoOrphans, true, []int{0, 1}},
}

// choice — список значений, выбрано текущее.
func (r autoRow) choice(home, root disktool.Auto) *theme.Choice {
	c := &theme.Choice{Sel: max(slices.Index(r.values, r.get(home, root)), 0)}
	for _, v := range r.values {
		key := ""
		if v == 0 {
			key = "o"
		}
		c.Items = append(c.Items, theme.ChoiceItem{Key: key, Label: r.label(v)})
	}
	return c
}

func (r autoRow) get(home, root disktool.Auto) int {
	if r.root {
		return r.kind.Get(root)
	}
	return r.kind.Get(home)
}

func (r autoRow) label(v int) string {
	switch {
	case v == 0:
		return "off"
	case r.kind == disktool.AutoOrphans:
		return "on"
	case r.kind == disktool.AutoPackages:
		return fmt.Sprintf("keep %d old", v)
	}
	return fmt.Sprintf("%d days", v)
}
