package main

import (
	"fmt"

	"mos/internal/disktool"
)

type autoKind = disktool.AutoKind

// autoRow — строка автоочистки: из чего выбирают.
type autoRow struct {
	name   string
	kind   autoKind
	root   bool // блок /: меняется с паролем
	values []int
	tail   string // подпись после значений
}

var autoRows = []autoRow{
	{"trash", disktool.AutoTrash, false, disktool.Days, "days"},
	{"unused caches", disktool.AutoCaches, false, disktool.Days, "days"},
	{"logs", disktool.AutoLogs, true, disktool.Days, "days"},
	{"old packages", disktool.AutoPackages, true, disktool.Keeps, "old versions stay"},
	{"orphans", disktool.AutoOrphans, true, []int{0, 1}, ""},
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
	}
	return fmt.Sprint(v)
}
