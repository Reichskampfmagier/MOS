package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

const mountsEnv = "LAGEZENTRUM_TEST_MOUNTS" // мы — во вложенном запуске, папка — здесь

// Архив закрыли — сигнал приходит каждый раз. Размонтирование настоящее, но в своём
// пространстве имён: ни sudo, ни дисков.
func TestMountsSignal(t *testing.T) {
	dir := os.Getenv(mountsEnv)
	if dir == "" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestMountsSignal$")
		cmd.Env = append(os.Environ(), mountsEnv+"="+t.TempDir(), BaseEnv+"=")
		cmd.SysProcAttr = &syscall.SysProcAttr{
			Cloneflags:  syscall.CLONE_NEWUSER | syscall.CLONE_NEWNS,
			UidMappings: []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getuid(), Size: 1}},
			GidMappings: []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getgid(), Size: 1}},
		}
		out, err := cmd.CombinedOutput()
		if strings.Contains(string(out), "SKIP-NS") || err != nil && len(out) == 0 {
			t.Skip("своего пространства имён не дали")
		}
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		return
	}
	if syscall.Mount("", "/", "", syscall.MS_REC|syscall.MS_PRIVATE, "") != nil {
		t.Fatal("SKIP-NS")
	}
	for i := range 40 {
		p := filepath.Join(dir, "архив")
		os.MkdirAll(p, 0o700)
		if err := syscall.Mount("none", p, "tmpfs", 0, ""); err != nil {
			t.Fatal("SKIP-NS", err)
		}
		f := openMounts()
		got := make(chan mountsMsg, 1)
		go func() { got <- watchMounts(f)().(mountsMsg) }()
		time.Sleep(10 * time.Millisecond)
		if err := syscall.Unmount(p, 0); err != nil {
			t.Fatal(err)
		}
		select {
		case msg := <-got:
			if msg.err != nil {
				t.Fatal(msg.err)
			}
		case <-time.After(time.Second):
			t.Fatalf("раз %d: сигнала нет", i+1)
		}
		f.Close()
	}
}

// База пропала, а сигнала нет: не прочёлся её корень — этого хватает. Опоздавшее от
// Neovim закрытую базу не трогает, и на экране — только «нет доступа».
func TestBaseGone(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	lv := newLive(t, "текст\n", 120, 30)
	run := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", run)
	disk := t.TempDir()
	if err := os.Rename(lv.m.base, filepath.Join(disk, "lagezentrum")); err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(filepath.Join(disk, "lagezentrum", MarkerDir), 0o700)
	os.MkdirAll(filepath.Join(run, "arkancrypt"), 0o700)
	link := filepath.Join(run, "arkancrypt", "mnt")
	os.Symlink(disk, link)
	lv.m.base, lv.m.open, lv.m.set.Store = arkanBase(), true, StoreArkan
	lv.m.tree = loadTree(lv.m.base)
	lv.update(readTree(lv.m.base, "")())
	save := lv.m.saveTree()
	lv.m.mounts = openMounts()
	defer lv.m.mounts.Close()

	os.Remove(link)
	os.Symlink("/dev/null/none", link)
	lv.update(readTree(lv.m.base, "")())
	lv.pump("закрыто", func(m model) bool { return !m.open && m.locked })
	if save != nil {
		lv.update(save()) // записать не успели
	}
	for _, msg := range []any{redrawMsg{}, nvimConflictMsg{path: "n.md"}, nvimSplitMsg(true), nvimStalePropsMsg{}, nvimErrMsg{os.ErrClosed}, nvimTitleMsg{"n.md", "а: б"}, nvimPropsMsg{path: "n.md"}} {
		lv.update(msg)
	}
	if lv.m.err != "" || lv.m.scr != nil || lv.m.split || len(lv.m.conflicts) > 0 {
		t.Fatalf("%q %v %v", lv.m.err, lv.m.split, lv.m.conflicts)
	}
	if s := strings.Join(lv.frameRows(), "\n"); !strings.Contains(s, NoAccess) || strings.Contains(s, "n.md") {
		t.Fatal(s)
	}
}
