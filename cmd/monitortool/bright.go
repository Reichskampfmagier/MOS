package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/godbus/dbus/v5"
)

// Яркость. Экран ноутбука: читается в /sys, меняет её logind — прав root не
// нужно. Внешний монитор: ddcutil говорит с ним по кабелю (DDC/CI), это
// десятые доли секунды, и умеет не каждый.

// ddcWait — сколько ждать монитор.
const ddcWait = 8 * time.Second

// dimmer — чем менять яркость монитора.
type dimmer interface {
	get() (percent int, err error)
	set(percent int) error
}

var errNoBright = errors.New("no brightness control on this monitor")

// dimmerOf — как менять яркость этого монитора; nil — никак.
func dimmerOf(output string) dimmer {
	if builtin(output) {
		if dir := backlight(output); dir != "" {
			return panelDimmer{dir}
		}
		return nil
	}
	if bus := i2cBus(output); bus != "" {
		return &ddcDimmer{bus: bus}
	}
	return nil
}

// backlight — подсветка в /sys: своя у разъёма, а если такой нет — общая.
func backlight(output string) string {
	if dir := drmDir(output); dir != "" {
		for _, p := range []string{"/*backlight*", "/backlight/*"} {
			for _, d := range glob(dir + p) {
				if _, err := os.Stat(filepath.Join(d, "max_brightness")); err == nil {
					return d
				}
			}
		}
	}
	best := ""
	for _, d := range glob("/sys/class/backlight/*") {
		t, _ := os.ReadFile(filepath.Join(d, "type"))
		if best == "" || strings.TrimSpace(string(t)) == "firmware" {
			best = d
		}
	}
	return best
}

func glob(p string) []string { l, _ := filepath.Glob(p); return l }

type panelDimmer struct{ dir string }

func (d panelDimmer) num(name string) (int, error) {
	b, err := os.ReadFile(filepath.Join(d.dir, name))
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(strings.TrimSpace(string(b)))
}

func (d panelDimmer) get() (int, error) {
	top, err := d.num("max_brightness")
	if err != nil || top <= 0 {
		return 0, errNoBright
	}
	v, err := d.num("brightness")
	return (v*100 + top/2) / top, err
}

func (d panelDimmer) set(percent int) error {
	top, err := d.num("max_brightness")
	if err != nil {
		return err
	}
	now, err := d.num("brightness")
	if err != nil {
		return err
	}
	conn, err := dbus.ConnectSystemBus()
	if err != nil {
		return err
	}
	defer conn.Close()
	return conn.Object("org.freedesktop.login1", "/org/freedesktop/login1/session/auto").
		Call("org.freedesktop.login1.Session.SetBrightness", 0, "backlight", filepath.Base(d.dir), uint32(rawBright(percent, now, top))).Err
}

// rawBright — сколько поставить подсветке. У грубой (15 ступеней) шаг в 5 %
// меньше ступени: тогда — на одну ступень в нужную сторону.
func rawBright(percent, now, top int) int {
	v := (percent*top + 50) / 100
	if was := (now*100 + top/2) / top; v == now && percent > was {
		v++
	} else if v == now && percent < was {
		v--
	}
	return min(max(v, 1), top)
}

// i2cBus — номер шины i2c у разъёма: по ней идёт DDC/CI.
func i2cBus(output string) string {
	dir := drmDir(output)
	if dir == "" {
		return ""
	}
	for _, p := range []string{"/ddc/i2c-dev/i2c-*", "/i2c-*"} {
		if l := glob(dir + p); len(l) > 0 {
			return strings.TrimPrefix(filepath.Base(l[0]), "i2c-")
		}
	}
	return ""
}

type ddcDimmer struct {
	bus string
	top int
}

func ddcutil(args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), ddcWait)
	defer cancel()
	b, err := exec.CommandContext(ctx, "ddcutil", args...).Output()
	return string(b), err
}

// parseVCP — ответ «VCP 10 C 70 100»: сейчас и самое большое.
func parseVCP(s string) (now, top int, ok bool) {
	for _, l := range strings.Split(s, "\n") {
		f := strings.Fields(l)
		if len(f) == 5 && f[0] == "VCP" && f[1] == "10" && f[2] == "C" {
			now, err1 := strconv.Atoi(f[3])
			top, err2 := strconv.Atoi(f[4])
			return now, top, err1 == nil && err2 == nil && top > 0
		}
	}
	return 0, 0, false
}

func (d *ddcDimmer) get() (int, error) {
	out, err := ddcutil("--bus", d.bus, "--brief", "getvcp", "10")
	now, top, ok := parseVCP(out)
	if err != nil || !ok {
		return 0, errNoBright
	}
	d.top = top
	return (now*100 + top/2) / top, nil
}

func (d *ddcDimmer) set(percent int) error {
	if d.top == 0 {
		if _, err := d.get(); err != nil {
			return err
		}
	}
	if _, err := ddcutil("--bus", d.bus, "--noverify", "setvcp", "10", strconv.Itoa((percent*d.top+50)/100)); err != nil {
		return errors.New("the monitor did not take the brightness")
	}
	return nil
}

// nudge — клавиши яркости: монитор, где фокус, на шаг. Пока внешний монитор
// отвечает на прошлое нажатие, новые не копятся.
func nudge(by int) error {
	outs, err := readOutputs()
	if err != nil {
		return err
	}
	for _, o := range outs {
		if !o.Focused {
			continue
		}
		dir := os.Getenv("XDG_RUNTIME_DIR")
		if dir == "" {
			dir = os.TempDir()
		}
		f, err := os.OpenFile(filepath.Join(dir, "mos-brightness.lock"), os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			return err
		}
		defer f.Close()
		if syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
			return nil
		}
		d := dimmerOf(o.Name)
		if d == nil {
			return errNoBright
		}
		v, err := d.get()
		if err != nil {
			return err
		}
		return d.set(min(max(v+by, BrightMin), 100))
	}
	return nil
}
