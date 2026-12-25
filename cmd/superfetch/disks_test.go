package main

import (
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// TestParseMounts — разделы из mountinfo: имена с пробелами, подтома btrfs,
// bind-монтирования, закрытые точки.
func TestParseMounts(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   []string
		want string
	}{
		{"обычные разделы", []string{
			"25 28 0:24 / /sys rw - sysfs sys rw",
			"28 1 8:2 / / rw,relatime shared:1 - ext4 /dev/sda2 rw",
			"61 28 8:3 / /home rw,relatime shared:183 master:2 - ext4 /dev/sda3 rw",
			"62 28 8:1 / /boot/efi rw - vfat /dev/sda1 rw",
			"63 28 7:0 / /snap rw - squashfs /dev/loop0 ro",
		}, "/|/home"},
		{"пробел, табуляция, перевод строки, косая", []string{
			`70 28 8:17 / /run/media/u/My\040Stick rw - vfat /dev/sdb1 rw`,
			`71 28 8:18 / /mnt/a\011b\012c\134d rw - vfat /dev/sdb2 rw`,
			"72 28 8:19 / /mnt/a\u00a0b rw - vfat /dev/sdb3 rw", // неразрывный пробел ядро не прячет
		}, "/run/media/u/My Stick|/mnt/a\tb\nc\\d|/mnt/a\u00a0b"},
		{"подтома btrfs — один раздел, назван корнем", []string{
			"30 28 0:30 /@home /home rw - btrfs /dev/nvme0n1p2 rw,subvol=/@home",
			"28 1 0:30 /@ / rw - btrfs /dev/nvme0n1p2 rw,subvol=/@",
			"31 28 0:30 /@log /var/log rw - btrfs /dev/nvme0n1p2 rw,subvol=/@log",
			"32 28 0:44 / /mnt rw - btrfs /dev/sdb1 rw",
		}, "/|/mnt"},
		{"bind — тот же раздел, назван целым", []string{
			"28 1 8:2 / / rw - ext4 /dev/sda2 rw",
			"60 28 8:3 /srv /s rw - ext4 /dev/sda3 rw",
			"61 28 8:3 / /home rw - ext4 /dev/sda3 rw",
		}, "/|/home"},
		{"точку закрыл другой диск", []string{
			"28 1 8:2 / / rw - ext4 /dev/sda2 rw",
			"60 28 8:17 / /mnt rw - vfat /dev/sdb1 rw",
			"61 60 8:33 / /mnt rw - vfat /dev/sdc1 rw",
			"62 28 8:49 / /media rw - vfat /dev/sdd1 rw",
			"63 62 0:50 / /media rw - tmpfs tmpfs rw",
		}, "/|/mnt"},
		{"обрывки", []string{"", "28 1 8:2", "28 1 8:2 / / rw ext4 /dev/sda2", " - "}, ""},
	} {
		var got []string
		for _, m := range parseMounts(strings.Join(tc.in, "\n")) {
			got = append(got, m.target)
		}
		if s := strings.Join(got, "|"); s != tc.want {
			t.Errorf("%s: %q, надо %q", tc.name, s, tc.want)
		}
	}
}

// TestDiskHangs — диск не отвечает: строка остаётся с «—», остальных он не
// держит, и второй раз к нему не идут, пока не ответит.
func TestDiskHangs(t *testing.T) {
	defer func(f func(string, *unix.Statfs_t) error) { statfs = f }(statfs)
	calls := make(chan string, 10)
	release := make(chan bool)
	statfs = func(path string, st *unix.Statfs_t) error {
		calls <- path
		if path == "/hung" {
			<-release
		}
		st.Blocks, st.Bfree, st.Frsize = 100, 25, 1<<20
		return nil
	}
	start := time.Now()
	for range 5 {
		if e, ok := diskEntry("/hung"); !ok || e.val != dash || e.pct != noMeter {
			t.Fatalf("зависший диск: %+v, %v", e, ok)
		}
	}
	if d := time.Since(start); d > 3*statLimit {
		t.Errorf("пять опросов зависшего диска — %v", d)
	}
	if n := len(calls); n != 1 {
		t.Errorf("к зависшему диску ходили %d раз", n)
	}
	if e, ok := diskEntry("/ok"); !ok || e.key != "disk(/ok)" || e.val != "75M / 100M" || e.pct != 75 {
		t.Errorf("живой диск: %+v, %v", e, ok)
	}
	close(release)
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		if e, _ := diskEntry("/hung"); e.pct == 75 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("диск ответил, а строка не вернулась")
		}
	}
}
