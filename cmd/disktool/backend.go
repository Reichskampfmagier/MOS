package main

import (
	"errors"
	"os/exec"
	"strconv"
	"strings"

	"github.com/godbus/dbus/v5"

	"mos/internal/disktool"
	"mos/internal/polkit"
)

const (
	helperPath = "/usr/lib/mos/disktool-helper"
	autoAction = "org.mos.disktool.auto"
)

// system — настоящая система.
type system struct {
	sys   disktool.Sys
	agent *polkit.Agent // нет системной шины — nil: показать место можно и без неё
}

func newSystem(sys disktool.Sys) system {
	s := system{sys: sys}
	if conn, err := dbus.ConnectSystemBus(); err == nil {
		if s.agent, err = polkit.New(conn, "/org/mos/disktool/polkit", autoAction); err != nil {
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
	home = s.sys.HomeUsage()
	var inside int64
	if v.shared {
		inside = home.Sum
	}
	return home, s.sys.RootUsage(v.root.Used, inside)
}

func (s system) items() (home, root []disktool.Item) { return s.sys.HomeItems(), s.sys.RootItems() }

func (s system) autoHome() (disktool.Auto, error) { return disktool.LoadAuto(s.sys.HomeConf()) }
func (s system) autoRoot() (disktool.Auto, error) { return disktool.LoadAuto(s.sys.RootConf()) }

func (s system) saveHome(change func(*disktool.Auto)) error {
	_, err := disktool.SaveAuto(s.sys.HomeConf(), change)
	return err
}

// saveRoot — настройку системы пишет помощник с правами root: пароль
// спросит polkit, поле для него — в окне.
func (s system) saveRoot(k autoKind, v int) error {
	if s.agent == nil {
		return errors.New("the system bus is not available")
	}
	return s.agent.With(func() error {
		out, err := exec.Command("/usr/bin/pkexec", "--disable-internal-agent", helperPath, "auto", string(k), strconv.Itoa(v)).CombinedOutput()
		return helperError(out, err)
	})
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
	return 0, errors.New("system cleaning is not built in yet")
}
