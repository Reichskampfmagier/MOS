package main

import (
	"os/exec"
	"testing"
)

// sample — вывод настоящего lsblk (util-linux 2.42) для флешки с разделом,
// снятый с поддельной папки /sys; метка и UUID вписаны.
const sample = `{"blockdevices": [{
  "name": "sdb", "path": "/dev/sdb", "size": 15360000000, "fstype": null, "label": null, "uuid": null,
  "partuuid": null, "ptuuid": "91ab", "serial": "4C53", "disk-seq": 77, "mountpoints": [], "type": "disk",
  "rm": true, "ro": false, "hotplug": true, "tran": "usb",
  "children": [{
    "name": "sdb1", "path": "/dev/sdb1", "size": 14848000000, "fstype": "vfat", "label": "a\nb\u202e", "uuid": "AB-CD",
    "partuuid": "91ab-01", "ptuuid": "91ab", "serial": null, "disk-seq": 77, "mountpoints": [null], "type": "part",
    "rm": true, "ro": false, "hotplug": true, "tran": null}]}]}`

func fakeLsblk(t *testing.T, out string, err error) {
	old := lsblk
	t.Cleanup(func() { lsblk = old })
	lsblk = func() ([]byte, error) { return []byte(out), err }
}

func TestLoadDevices(t *testing.T) {
	fakeLsblk(t, sample, nil)
	devs, err := loadDevices()
	if err != nil {
		t.Fatal(err)
	}
	wantRows(t, devs, "sdb1")
	r := buildRows(devs)[0]
	want := ident{seq: "77", serial: "4C53", table: "91ab", diskSize: 15360000000, uuid: "AB-CD", part: "91ab-01", fs: "vfat", size: 14848000000}
	if got := identOf(r.disk, r.dev); got != want {
		t.Fatalf("%+v", got)
	}
	// Чужая метка: ни переноса строки, ни знаков направления письма.
	if c := cells(r); c[3] != "a?b?" || r.dev.mounted() {
		t.Fatalf("%q", c)
	}

	fakeLsblk(t, "", &exec.ExitError{Stderr: []byte("lsblk: no /sys\nmore")})
	if _, err := loadDevices(); err == nil || err.Error() != "lsblk: no /sys" {
		t.Fatalf("%v", err)
	}
}

func TestBuildRows(t *testing.T) {
	inner := disk("sda", 1, part("sda1", "ext4"))
	inner.Removable, inner.Hotplug, inner.Tran = false, false, ptr("sata")
	wantRows(t, []device{inner})
	wantRows(t, []device{disk("sdb", 2, part("sdb1", "vfat"), part("sdb2", ""), part("sdb3", "swap"))}, "sdb1")

	// Шифрование: закрытое видно, у открытого — то, что внутри.
	wantRows(t, []device{disk("sdb", 2, part("sdb1", "crypto_LUKS"))}, "sdb1 locked")
	wantRows(t, []device{disk("sdb", 2, with(part("sdb1", "crypto_LUKS"), crypt("luks-1")))}, "luks-1")

	// Смонтировать нечего — остаётся сам диск, чтобы его извлечь.
	wantRows(t, []device{disk("sdb", 2)}, "sdb no filesystem")
	wantRows(t, []device{disk("sdb", 2, part("sdb1", ""), part("sdb2", "swap"))}, "sdb no filesystem")
	empty, rom, boot := disk("sdb", 2), disk("sr0", 3), disk("mmcblk0boot0", 4)
	empty.Size, rom.Type, boot.ReadOnly = 4096, "rom", true
	wantRows(t, []device{empty, rom, boot})
}

// Диск с системой — не съёмный, даже если ядро так считает (eMMC).
func TestSystemDisk(t *testing.T) {
	for _, at := range []string{"/", "/boot", "/efi", "/home", "/var", "[SWAP]", "/mntx", "/run/archiso/bootmnt"} {
		d := disk("mmcblk0", 1, part("mmcblk0p1", "ext4", at), part("mmcblk0p2", "ext4"))
		d.Tran = ptr("mmc")
		wantRows(t, []device{d})
		wantRows(t, []device{disk("sdb", 1, with(part("sdb1", "crypto_LUKS"), crypt("root", at)))})
	}
	for _, at := range []string{"/run/media/me/x", "/media/x", "/mnt", "/mnt/x"} {
		wantRows(t, []device{disk("sdb", 1, part("sdb1", "ext4", at))}, "sdb1")
	}
}

func TestHumanSize(t *testing.T) {
	for n, want := range map[uint64]string{0: "0B", 1023: "1023B", 1536: "1.5K", 16 << 30: "16G"} {
		if got := humanSize(n); got != want {
			t.Errorf("%d: %s, want %s", n, got, want)
		}
	}
	if s := humanSize(1 << 40); s != "1.0T" {
		t.Error(s)
	}
}
