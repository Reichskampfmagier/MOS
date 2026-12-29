package main

import (
	"bytes"
	"errors"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/godbus/dbus/v5"

	"mos/internal/disktool"
	"mos/internal/polkit"
)

const (
	helperPath = "/usr/lib/mos/disktool-helper"

	autoAction  = "org.mos.disktool.auto"
	cleanAction = "org.mos.disktool.clean"
)

// system — настоящая система.
type system struct {
	sys   disktool.Sys
	agent *polkit.Agent // нет системной шины — nil: показать место можно и без неё
}

func newSystem(sys disktool.Sys) system {
	s := system{sys: sys}
	if conn, err := dbus.ConnectSystemBus(); err == nil {
		if s.agent, err = polkit.New(conn, "/org/mos/disktool/polkit", autoAction, cleanAction); err != nil {
			s.agent = nil
		}
	}
	return s
}

func (s system) volumes() (volumes, error) {
	h, r, shared, err := s.sys.Volumes()
	return volumes{h, r, shared}, err
}

func (s system) usage(v volumes) (home, root disktool.Usage) {
	used, inside := v.home.Used, int64(0)
	if v.shared { // занятое на разделе — не только дом
		used = 0
	}
	home = s.sys.HomeUsage(used)
	if v.shared {
		inside = home.Sum
	}
	return home, s.sys.RootUsage(v.root.Used, inside)
}

func (s system) items() (home, root []disktool.Item) { return s.sys.HomeItems(), s.sys.RootItems() }

func (s system) autoHome() (disktool.Auto, error) { return disktool.LoadAuto(s.sys.HomeConf()) }
func (s system) autoRoot() (disktool.Auto, error) { return disktool.LoadAuto(s.sys.RootConf()) }
func (s system) reads() bool                      { return s.sys.Reads(s.sys.Cache) }

func (s system) saveHome(change func(*disktool.Auto)) error {
	_, err := disktool.SaveAuto(s.sys.HomeConf(), change)
	return err
}

// saveRoot — настройку системы пишет помощник.
func (s system) saveRoot(k autoKind, v int) error {
	_, err := s.helper("auto", string(k), strconv.Itoa(v))
	return err
}

// helper запускает помощника с правами root: пароль спросит polkit, поле
// для него — в окне.
func (s system) helper(args ...string) (out string, err error) {
	if s.agent == nil {
		return "", errors.New("the system bus is not available")
	}
	err = s.agent.With(func() error {
		var stdout, stderr bytes.Buffer
		c := exec.Command("/usr/bin/pkexec", append([]string{"--disable-internal-agent", helperPath}, args...)...)
		c.Stdout, c.Stderr = &stdout, &stderr
		// Своя группа: ctrl+c в терминале не оборвёт pacman посреди работы.
		c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		err := c.Run()
		out = stdout.String()
		return helperError(stderr.Bytes(), err)
	})
	return out, err
}

// helperError — чем кончился помощник. 126 — от пароля отказались, 127 —
// polkit не разрешил.
func helperError(out []byte, err error) error {
	var exit *exec.ExitError
	switch text := strings.TrimSpace(string(out)); {
	case err == nil:
		return nil
	case errors.As(err, &exit) && exit.ExitCode() == 126:
		return errCanceled
	case errors.As(err, &exit) && exit.ExitCode() == 127:
		return errors.New("not allowed")
	case text != "":
		return errors.New(text)
	}
	return err
}

func (s system) nextAuth() polkit.Request {
	if s.agent == nil {
		select {}
	}
	return s.agent.Next()
}

// clean очищает шаг: строку /home — сама программа, системное — помощник.
func (s system) clean(items []disktool.Item) (int64, error) {
	if !items[0].Root() {
		return s.sys.CleanHome(items[0])
	}
	out, err := s.helper(cleanArgs(items)...)
	if err != nil {
		return 0, err
	}
	return cleanResult(out)
}

func cleanArgs(items []disktool.Item) []string {
	args := []string{"clean"}
	for _, it := range items {
		a := string(it.Kind)
		if it.Kind == disktool.Orphans {
			a += "=" + disktool.Digest(it.Names)
		}
		args = append(args, a)
	}
	return args
}

// cleanResult — ответ помощника: сколько освободили и что не удалось.
func cleanResult(out string) (freed int64, err error) {
	var bad []string
	for line := range strings.Lines(out) {
		f := strings.SplitN(strings.TrimSuffix(line, "\n"), "\t", 3)
		if len(f) != 3 {
			continue
		}
		n, _ := strconv.ParseInt(f[1], 10, 64)
		freed += n
		if f[2] != "" && !slices.Contains(bad, f[2]) {
			bad = append(bad, f[2])
		}
	}
	if len(bad) > 0 {
		err = errors.New(strings.Join(bad, "; "))
	}
	return freed, err
}
