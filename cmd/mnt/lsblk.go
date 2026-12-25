package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strings"
)

// device — устройство из lsblk: диск, раздел, LUKS-контейнер и т. п.
type device struct {
	Name        string      `json:"name"`
	Path        string      `json:"path"`
	Size        uint64      `json:"size"`
	FSType      *string     `json:"fstype"`
	Label       *string     `json:"label"`
	UUID        *string     `json:"uuid"`     // файловой системы или LUKS
	PartUUID    *string     `json:"partuuid"` // раздела
	TableUUID   *string     `json:"ptuuid"`   // таблицы разделов
	Serial      *string     `json:"serial"`
	Seq         json.Number `json:"disk-seq"` // ядро даёт новый номер каждому вставленному носителю
	MountPoints []*string   `json:"mountpoints"`
	Type        string      `json:"type"`
	Removable   bool        `json:"rm"`
	ReadOnly    bool        `json:"ro"`
	Hotplug     bool        `json:"hotplug"`
	Tran        *string     `json:"tran"`
	Children    []device    `json:"children"`
}

// lsblk — вывод самой программы. Переменная — чтобы тесты не смотрели на
// настоящие диски.
// -b — размеры в байтах: так вывод не зависит от локали (1,8T против 1.8T).
var lsblk = func() ([]byte, error) {
	return exec.Command("lsblk", "-J", "-b", "-o",
		"NAME,PATH,SIZE,FSTYPE,LABEL,UUID,PARTUUID,PTUUID,SERIAL,DISK-SEQ,MOUNTPOINTS,TYPE,RM,RO,HOTPLUG,TRAN").Output()
}

// loadDevices спрашивает у системы список блочных устройств.
func loadDevices() ([]device, error) {
	out, err := lsblk()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && len(exit.Stderr) > 0 {
			return nil, errors.New(firstLine(string(exit.Stderr))) // «lsblk: …» там уже есть
		}
		return nil, fmt.Errorf("lsblk: %w", err)
	}
	var data struct {
		BlockDevices []device `json:"blockdevices"`
	}
	if err := json.Unmarshal(out, &data); err != nil {
		return nil, fmt.Errorf("lsblk: %w", err)
	}
	return data.BlockDevices, nil
}

func str(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// mounts — точки монтирования без пустых значений
// (у несмонтированных lsblk иногда отдаёт [null]).
func (d device) mounts() []string {
	var res []string
	for _, m := range d.MountPoints {
		if m != nil && *m != "" {
			res = append(res, *m)
		}
	}
	return res
}

func (d device) mounted() bool { return len(d.mounts()) > 0 }

// userPlaces — куда монтируют съёмное: сюда — udisks2 и руками. Всё
// остальное (/, /boot, /efi, /home, /var…) — части системы.
var userPlaces = []string{"/run/media", "/media", "/mnt"}

// system — устройство нужно самой системе: смонтировано не там, куда
// монтируют съёмное, или это включённый swap. Если системное что-то внутри
// (например, корень в LUKS-контейнере), системным считается и всё снаружи.
func (d device) system() bool {
	for _, m := range d.mounts() {
		if !slices.ContainsFunc(userPlaces, func(p string) bool {
			return m == p || strings.HasPrefix(m, p+"/")
		}) {
			return true
		}
	}
	return slices.ContainsFunc(d.Children, device.system)
}

// external — съёмный диск: флешка, карта памяти, внешний USB-диск.
// Решение принимает система (флаги ядра), а не список имён устройств.
// Проверяется у диска целиком, разделы наследуют.
func (d device) external() bool {
	t := str(d.Tran)
	return d.Removable || d.Hotplug || t == "usb" || t == "mmc"
}

// encrypted — типы, которые udisks2 умеет открывать и запирать.
var encrypted = map[string]bool{
	"crypto_LUKS": true,
	"BitLocker":   true,
}

// notMountable — служебные типы: на них нет файловой системы, которую можно
// смонтировать напрямую. Их содержимое (открытый LUKS, том LVM) — отдельные
// устройства.
var notMountable = map[string]bool{
	"swap":              true,
	"LVM2_member":       true,
	"linux_raid_member": true,
	"zfs_member":        true,
}

// mountable — устройство можно смонтировать (или отмонтировать):
// на нём есть обычная файловая система.
func (d device) mountable() bool {
	fs := str(d.FSType)
	return fs != "" && !notMountable[fs] && !encrypted[fs]
}

// locked — зашифровано и не открыто.
func (d device) locked() bool { return encrypted[str(d.FSType)] && len(d.Children) == 0 }

// MinBlank — диск меньше этого без файловой системы не показываем: у дисковода
// без дискеты ядро называет размер в 4 КБ.
const MinBlank = 1 << 20

// blank — на диске нечего смонтировать, но вынуть его безопасно всё равно
// надо. Привод без диска — не носитель, а пустые области «только чтение» —
// загрузочные области встроенной памяти.
func (d device) blank() bool { return d.Type != "rom" && !d.ReadOnly && d.Size >= MinBlank }

// ident — приметы устройства: по ним видно, что на том же пути (/dev/…) уже
// другая флешка или на ней другая файловая система. disk — диск целиком.
type ident struct {
	seq, serial, table, diskUUID string
	diskSize                     uint64
	uuid, part, fs               string
	size                         uint64
}

func identOf(disk, d device) ident {
	return ident{
		seq: disk.Seq.String(), serial: str(disk.Serial), table: str(disk.TableUUID),
		diskUUID: str(disk.UUID), diskSize: disk.Size,
		uuid: str(d.UUID), part: str(d.PartUUID), fs: str(d.FSType), size: d.Size,
	}
}

// humanSize — размер в коротком виде: 732M, 1.8T.
func humanSize(b uint64) string {
	const units = "BKMGTPE"
	v := float64(b)
	i := 0
	for v >= 1024 && i < len(units)-1 {
		v /= 1024
		i++
	}
	switch {
	case i == 0:
		return fmt.Sprintf("%dB", b)
	case v < 10:
		return fmt.Sprintf("%.1f%c", v, units[i])
	default:
		return fmt.Sprintf("%.0f%c", v, units[i])
	}
}
