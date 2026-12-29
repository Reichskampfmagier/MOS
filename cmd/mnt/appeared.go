package main

import (
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/sys/unix"

	"mos/internal/notify"
)

// appeared — съёмный диск name (имя ядра) вставили или он изменился: о новом
// сказать; F в окне herald открывает mnt. Диск уже вынули или он пуст —
// молча. Списка виденных ещё нет (пакет только что поставили) — новых нет.
func appeared(name string) error {
	return withSeen(func(devs []device, known []string) []string {
		if known == nil {
			return seqs(devs)
		}
		for _, d := range devs {
			if d.Name == name && d.Type == "disk" && d.Size > 0 && !slices.Contains(known, seqOf(d)) {
				notify.Open("mnt", "mos-mnt", driveName(d)+" · "+driveSize(d.Size))
				known = append(known, seqOf(d))
			}
		}
		return known
	})
}

// seen — всё, что подключено сейчас, — не новость.
func seen() error {
	return withSeen(func(devs []device, _ []string) []string { return seqs(devs) })
}

// seqOf — какой носитель вставлен: ядро даёт каждому новый номер.
func seqOf(d device) string { return d.Name + ":" + d.Seq.String() }

func seqs(devs []device) []string {
	var out []string
	for _, d := range devs {
		out = append(out, seqOf(d))
	}
	return out
}

// withSeen — change меняет список виденных носителей (до выхода из системы:
// $XDG_RUNTIME_DIR/mos-disks); nil — списка ещё нет. По одному: диски
// вставляют и по два сразу.
func withSeen(change func(devs []device, known []string) []string) error {
	f, err := os.OpenFile(filepath.Join(os.Getenv("XDG_RUNTIME_DIR"), "mos-disks"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX); err != nil {
		return err
	}
	b, err := io.ReadAll(f)
	if err != nil {
		return err
	}
	devs, err := loadDevices()
	if err != nil {
		return err
	}
	text := strings.Join(change(devs, known(b)), "\n") + "\n"
	if err := f.Truncate(0); err != nil {
		return err
	}
	_, err = f.WriteAt([]byte(text), 0)
	return err
}

func driveName(d device) string {
	if str(d.Tran) == "mmc" {
		return "SD card"
	}
	return "USB drive"
}

// driveSize — размер, как на упаковке: десятичный, «32 GB».
func driveSize(b uint64) string {
	for _, u := range []struct {
		size float64
		name string
	}{{1e12, "TB"}, {1e9, "GB"}} {
		if v := float64(b) / u.size; v >= 1 {
			if r := math.Round(v*10) / 10; v < 10 && r != math.Trunc(r) {
				return fmt.Sprintf("%.1f %s", r, u.name)
			}
			return fmt.Sprintf("%.0f %s", v, u.name)
		}
	}
	return fmt.Sprintf("%.0f MB", math.Max(float64(b)/1e6, 1))
}

// known — виденные носители; пустой файл — списка ещё нет.
func known(b []byte) []string {
	if len(b) == 0 {
		return nil
	}
	return append([]string{}, strings.Fields(string(b))...)
}
