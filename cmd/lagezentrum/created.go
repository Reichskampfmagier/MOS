package main

import (
	"strconv"
	"time"

	"golang.org/x/sys/unix"
)

// Дата создания файла. Файл записывается целиком: рядом появляется новый и
// встаёт на место прежнего (init.lua, tableedit.go) — у нового своя дата, и
// прежняя пропала бы при первом же сохранении. Поэтому она переходит в пометку
// самого файла (xattr): наносекунды с 1970 года. Пометка остаётся при нём,
// когда его переносят и переименовывают.

// CreatedMark — имя пометки.
const CreatedMark = "user.lagezentrum.created"

// createdMark — дата из пометки файла p; нуль — её нет.
func createdMark(p string) time.Time {
	var buf [32]byte
	n, err := unix.Lgetxattr(p, CreatedMark, buf[:])
	if err != nil {
		return time.Time{}
	}
	at, err := strconv.ParseInt(string(buf[:n]), 10, 64)
	if err != nil || at <= 0 {
		return time.Time{}
	}
	return time.Unix(0, at)
}

// keepCreated — новый файл to встанет на место from: дата создания — та же.
// from нет или диск пометок не умеет — ничего: из-за даты правка не пропадает.
func keepCreated(from, to string) {
	var e entry
	if statEntry(from, &e); !e.btime.IsZero() {
		unix.Setxattr(to, CreatedMark, []byte(strconv.FormatInt(e.btime.UnixNano(), 10)), 0)
	}
}
