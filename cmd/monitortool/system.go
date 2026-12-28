package main

import (
	"cmp"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"time"

	"github.com/godbus/dbus/v5"

	"mos/internal/notify"
	"mos/internal/safefile"
)

// Действия над настоящими мониторами. Ими пользуются и окно, и служба, и
// клавиши sway.

// RevertUnit — таймер systemd: вернёт сохранённое, если на «keep?» не
// ответили и окна уже нет.
const RevertUnit = "mos-monitortool-revert"

// revertAfter — чуть позже, чем вернёт само окно.
const revertAfter = KeepWait + time.Second

// Переменные — для тестов.
var (
	runCmd    = func(name string, args ...string) error { return exec.Command(name, args...).Run() }
	lidClosed = readLid
)

// readLid — закрыта ли крышка, по logind; без ответа — открыта.
func readLid() bool {
	conn, err := dbus.ConnectSystemBus()
	if err != nil {
		return false
	}
	defer conn.Close()
	v, err := conn.Object("org.freedesktop.login1", "/org/freedesktop/login1").GetProperty("org.freedesktop.login1.Manager.LidClosed")
	if err != nil {
		return false
	}
	closed, _ := v.Value().(bool)
	return closed
}

// current — что в sway сейчас и что для этого набора сохранено.
func current() (live, saved monitorSet, st store, added bool, err error) {
	outs, err := readOutputs()
	if err != nil {
		return live, saved, st, false, err
	}
	if st, err = loadStore(); err != nil {
		return live, saved, st, false, err
	}
	live = fromSway(outs)
	saved, added = st.want(live)
	live.Blocks = saved.Blocks
	for i := range live.Conf { // этого sway не говорит
		live.Conf[i].Ten = saved.Conf[i].Ten
		if !live.Conf[i].On {
			c := saved.Conf[i]
			c.On = false
			live.Conf[i] = c
		}
	}
	return live, saved, st, added, nil
}

// restore ставит сохранённое для подключённых мониторов; новый набор
// запоминает. Стоит уже — sway не трогается.
func restore(closed, tell bool) error {
	live, saved, st, added, err := current()
	if err != nil {
		return err
	}
	dealt := saved.deal(st.desks())
	if _, known := st.Sets[live.key()]; !known || dealt || st.Last != live.key() {
		if err := updateStore(func(st *store) { st.put(saved) }); err != nil {
			return err
		}
	}
	s := saved.withLid(closed)
	var failed error
	if !s.sameAs(live) {
		failed = apply(s) // столы раздаются всё равно
	}
	if err := settle(s, st.desks()); err != nil || failed != nil {
		return cmp.Or(failed, err)
	}
	if tell && added && len(st.Sets) > 0 {
		notify.Info("monitortool", "New monitor", "Placed on the right. Change it: monitortool")
	}
	return nil
}

// revert — на «keep?» не ответили, и окна уже нет: вернуть то, что было до
// вопроса. Подключены другие мониторы — вернуть сохранённое для них.
func revert() error {
	live, _, st, _, err := current()
	if err != nil {
		return err
	}
	if st.Revert == nil || st.Revert.Key != live.key() {
		return restore(lidClosed(), false)
	}
	st.Sets = map[string]savedSet{live.key(): st.Revert.Set}
	was, _ := st.want(live)
	return apply(was)
}

// settle записывает набор для sway и раздаёт столы. Чей стол, sway узнаёт
// только из файла настроек, поэтому при переменах перечитывает его.
func settle(s monitorSet, d desks) error {
	p, err := homePath(SwayFile)
	if err != nil {
		return err
	}
	old, err := os.ReadFile(p)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	conf := swayConf(s, d)
	if conf != string(old) {
		if err := safefile.Write(p, []byte(conf), 0o644); err != nil {
			return err
		}
	}
	if deskPart(conf) != deskPart(string(old)) {
		if err := swaymsg("reload"); err != nil {
			return err
		}
	}
	if !d.Fixed {
		return nil
	}
	var open []swayWorkspace
	if err := swayGet("get_workspaces", &open); err != nil {
		return err
	}
	return swaymsg(s.deskMoves(d, open)...)
}

// save запоминает набор, каким его оставили в окне.
func save(s monitorSet, d desks) error {
	_, saved, _, _, err := current()
	if err != nil {
		return err
	}
	if !saved.sameMons(s) {
		return errors.New("monitors changed")
	}
	s.deal(d)
	keepSet := s.underLid(lidClosed(), saved)
	return remember(s, d, func(st *store) { st.put(keepSet) })
}

// saveDesks запоминает только столы; мониторы остаются, как сохранены.
func saveDesks(s monitorSet, d desks) error {
	s.deal(d)
	return remember(s, d, func(st *store) { st.putBlocks(s) })
}

// remember записывает сохранённое и сразу раздаёт столы.
func remember(s monitorSet, d desks, change func(*store)) error {
	err := updateStore(func(st *store) {
		change(st)
		st.Revert = nil
		st.Fixed, st.Block = d.Fixed, d.Size
	})
	if err != nil {
		return err
	}
	return settle(s, d)
}

// arm заводит таймер возврата: он сработает, даже если окно закрылось.
func arm() error {
	disarm()
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	args := []string{"--user", "--quiet", "--collect", "--unit=" + RevertUnit,
		"--on-active=" + revertAfter.String(), "--timer-property=AccuracySec=200ms"}
	for _, e := range []string{"SWAYSOCK", "HOME"} {
		args = append(args, "--setenv="+e+"="+os.Getenv(e))
	}
	if runCmd("systemd-run", append(args, exe, "--revert")...) != nil {
		return errors.New("systemd did not start the safety timer, nothing changed")
	}
	return nil
}

func disarm() { runCmd("systemctl", "--user", "--quiet", "stop", RevertUnit+".timer") }

// rescue — аварийная клавиша: все мониторы в рекомендованном режиме, в ряд.
// Сохранённое остаётся.
func rescue() error {
	disarm()
	outs, err := readOutputs()
	if err != nil {
		return err
	}
	live := fromSway(outs)
	s := newSet("", live.Mons...)
	return swaymsg(s.outputCmds()...)
}

// subscribeWait — столько swaymsg хватает, чтобы подписаться.
const subscribeWait = 200 * time.Millisecond

// settleWait — сколько ждать, пока мониторы перестанут меняться: при
// подключении sway сообщает о них несколько раз.
const settleWait = 400 * time.Millisecond

// watch — служба mos-monitors: подключили или отключили монитор — набор
// встаёт, как сохранён. Перемены в том же наборе её не касаются: их делает
// окно или сам человек.
func watch() error {
	events, stop, err := watchOutputs()
	if err != nil {
		return err
	}
	defer stop()
	// swaymsg не говорит, когда подписался: до этого события пропали бы.
	time.Sleep(subscribeWait)
	last := ""
	check := func() {
		outs, err := readOutputs()
		if err != nil { // мониторов нет вовсе: все отключены
			last = ""
			return
		}
		if k := fromSway(outs).key(); k != last {
			err := restore(lidClosed(), true)
			if err != nil { // только что подключённый монитор бывает не готов
				time.Sleep(time.Second)
				err = restore(lidClosed(), false)
			}
			if err != nil {
				notify.Error("monitortool", err.Error())
			}
			last = k
		}
	}
	check()
	for range events {
		for quiet := false; !quiet; {
			select {
			case _, ok := <-events:
				if !ok {
					return nil
				}
			case <-time.After(settleWait):
				quiet = true
			}
		}
		check()
	}
	return nil // sway закрылся: новый запустит службу заново
}
