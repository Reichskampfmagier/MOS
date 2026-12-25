package main

// disks.go — занятое место на дисках: разделы из /proc/self/mountinfo и
// statfs каждого.

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"

	"magicos/internal/theme"
)

// disks — по строке на раздел: disk(/), disk(/home)… Подпись, числа и доля
// для шкалы идут вместе. Диск не отвечает — вместо чисел «—».
func disks() []entry {
	var out []entry
	for _, m := range parseMounts(readFile("/proc/self/mountinfo")) {
		if e, ok := diskEntry(m.target); ok {
			out = append(out, e)
		}
	}
	return out
}

func diskEntry(target string) (entry, bool) {
	e := entry{key: "disk(" + theme.Safe(target) + ")", val: dash, pct: noMeter}
	st, err := statfsIn(statLimit, target)
	if errors.Is(err, errSlow) {
		return e, true
	}
	if err != nil || st.Blocks == 0 {
		return e, false
	}
	total := st.Blocks * uint64(st.Frsize)
	used := total - st.Bfree*uint64(st.Frsize)
	e.val = fmt.Sprintf("%s / %s", humanSize(used), humanSize(total))
	e.pct = int((st.Blocks - st.Bfree) * 100 / st.Blocks)
	return e, true
}

// statLimit — сколько ждать ответа одного диска.
const statLimit = 200 * time.Millisecond

var errSlow = errors.New("disk does not answer")

// statfs — переменная для тестов: зависший диск не подставить.
var statfs = unix.Statfs

// statWaits — точки монтирования, от которых ответа ещё нет.
var statWaits sync.Map

// statfsIn — statfs с пределом времени. Прервать сам вызов нельзя: он ждёт
// в фоне, и пока не вернулся, второй раз к этой точке не идём.
func statfsIn(limit time.Duration, target string) (unix.Statfs_t, error) {
	type answer struct {
		st  unix.Statfs_t
		err error
	}
	if _, waits := statWaits.LoadOrStore(target, true); waits {
		return unix.Statfs_t{}, errSlow
	}
	ch := make(chan answer, 1)
	ask := statfs
	go func() {
		var a answer
		a.err = ask(target, &a.st)
		statWaits.Delete(target)
		ch <- a
	}()
	select {
	case a := <-ch:
		return a.st, a.err
	case <-time.After(limit):
		return unix.Statfs_t{}, errSlow
	}
}

// mount — смонтированный раздел: номер устройства файловой системы
// («8:2»), какая её папка смонтирована и куда.
type mount struct{ dev, root, target string }

// parseMounts — разделы из mountinfo: только с устройством /dev/..., без
// виртуальных. Одна файловая система — одна строка, сколько бы раз она ни
// была смонтирована: у подтомов btrfs и bind-монтирований номер устройства
// общий и место тоже общее. Порядок — как в файле: обычно от корня.
func parseMounts(data string) []mount {
	type line struct {
		mount
		source string
	}
	var all []line
	top := map[string]int{} // точка → последнее монтирование: оно закрывает прежние
	for l := range strings.SplitSeq(data, "\n") {
		// «28 1 8:2 / /home rw … - ext4 /dev/sda2 rw»: число полей до « - »
		// разное. Делим только по пробелу: остальные знаки могут быть в имени.
		head, tail, ok := strings.Cut(l, " - ")
		f, src := strings.Split(head, " "), strings.Split(tail, " ")
		if !ok || len(f) < 5 || len(src) < 2 {
			continue
		}
		m := line{mount{dev: f[2], root: unescapeMount(f[3]), target: unescapeMount(f[4])}, unescapeMount(src[1])}
		top[m.target] = len(all)
		all = append(all, m)
	}
	var out []mount
	at := map[string]int{} // устройство → место в out
	for i, m := range all {
		if top[m.target] != i || !strings.HasPrefix(m.source, "/dev/") || virtualDisk(filepath.Base(m.source)) {
			continue
		}
		// ESP (/boot/efi) — служебный раздел загрузчика, не место,
		// которое занимает пользователь (решение автора).
		if m.target == "/boot/efi" {
			continue
		}
		j, seen := at[m.dev]
		if !seen {
			at[m.dev] = len(out)
			out = append(out, m.mount)
		} else if betterName(m.mount, out[j]) {
			out[j] = m.mount
		}
	}
	return out
}

// betterName — точка a называет файловую систему лучше, чем b: корень
// системы, потом точка, где она смонтирована целиком, потом короткий путь.
func betterName(a, b mount) bool {
	if (a.target == "/") != (b.target == "/") {
		return a.target == "/"
	}
	if (a.root == "/") != (b.root == "/") {
		return a.root == "/"
	}
	return len(a.target) < len(b.target)
}

// unescapeMount — путь из mountinfo: пробел, табуляция, перевод строки и
// обратная косая там записаны восьмеричными \040, \011, \012, \134.
func unescapeMount(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	oct := func(c byte) bool { return c >= '0' && c <= '7' }
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) && oct(s[i+1]) && oct(s[i+2]) && oct(s[i+3]) {
			b.WriteByte((s[i+1]-'0')<<6 | (s[i+2]-'0')<<3 | (s[i+3] - '0'))
			i += 3
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}
