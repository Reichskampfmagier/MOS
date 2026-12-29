package main

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	tea "charm.land/bubbletea/v2"
)

// Запуск приложения — через systemd: «systemd-run --user --scope», юнит
// app-<id>-<случайное>.scope по спецификации XDG для systemd. Приложение
// живёт в своём юните и не зависит от окна лаунчера.

// launchedMsg — приложение id запущено (err == nil) или не запустилось.
type launchedMsg struct {
	id  string
	err error
}

// launch запускает приложение a в фоне: новый экземпляр.
func launch(a app) tea.Cmd {
	return func() tea.Msg { return launchedMsg{a.ID, start(a)} }
}

// startWait — сколько ждать systemd-run. Обычно это сотые доли секунды.
const startWait = 5 * time.Second

// quiet — вставка между systemd-run и приложением: вывод ошибок приложения —
// в никуда. Поэтому канал ошибок systemd-run закрывается ровно тогда, когда
// приложение запущено. Аргументы оболочка не разбирает ("$@").
var quiet = []string{"sh", "-c", `exec "$@" 2>/dev/null`, "sh"}

// start запускает приложение и ждёт не его, а только systemd-run: юнит создан
// или вот почему нет.
func start(a app) error {
	argv := command(a)
	dir := a.Dir
	if dir == "" {
		dir, _ = os.UserHomeDir()
	}
	prog := argv[0]
	if strings.Contains(prog, "/") && !filepath.IsAbs(prog) {
		prog = filepath.Join(dir, prog) // «./run.sh» — от рабочей папки
	}
	if _, err := exec.LookPath(prog); err != nil {
		return fmt.Errorf("no %s", argv[0])
	}
	unit, err := unitName(a.ID)
	if err != nil {
		return err
	}
	args := []string{"--user", "--scope", "--quiet", "--unit=" + unit, "--description=" + a.label(), "--"}
	cmd := exec.Command("systemd-run", slices.Concat(args, quiet, argv)...)
	cmd.Env = cleanEnv(os.Environ())
	cmd.Dir = dir
	// Своя сессия: приложение не получит сигнал, когда закроется
	// терминал лаунчера. Ввод и вывод — в никуда (nil), а не в окно
	// лаунчера.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	r, w, err := os.Pipe()
	if err != nil {
		return err
	}
	defer r.Close()
	cmd.Stderr = w
	err = cmd.Start()
	w.Close()
	if err != nil {
		return err
	}
	r.SetReadDeadline(time.Now().Add(startWait))
	msg, err := io.ReadAll(io.LimitReader(r, 4096))
	if errors.Is(err, os.ErrDeadlineExceeded) {
		cmd.Process.Kill()
		cmd.Wait()
		return errors.New("systemd-run · no answer")
	}
	// systemd-run --scope сам становится приложением: ждём его в фоне, чтобы
	// не осталось зомби.
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	text := strings.TrimSpace(string(msg))
	if text == "" {
		return nil
	}
	// Что-то написано: либо отказ, и тогда systemd-run уже кончается, либо
	// предупреждение, а приложение работает.
	select {
	case err := <-done:
		if err != nil {
			return errors.New(text)
		}
	case <-time.After(time.Second):
	}
	return nil
}

// command — что запускать: Exec, а для Terminal=true — Exec в окне kitty.
// У такого окна app_id — id приложения: так лаунчер узнаёт его среди
// других окон kitty (windowsOf). CellH — высота строки, только у этого окна.
func command(a app) []string {
	if a.Terminal {
		argv := []string{"kitty", "--class", strings.TrimSuffix(a.ID, ".desktop")}
		if a.CellH != "" {
			argv = append(argv, "-o", "modify_font=cell_height "+a.CellH)
		}
		return append(argv, a.Exec...)
	}
	return a.Exec
}

// unitNameMax — длиннее имён юнитов systemd не принимает.
const unitNameMax = 255

// unitName — имя юнита: app-<id файла без .desktop, экранированный как
// systemd-escape>-<случайное>.scope. Длинный id обрезается (каждая русская
// буква — 8 знаков): имя и так своё благодаря случайной части.
func unitName(id string) (string, error) {
	var rnd [8]byte
	if _, err := rand.Read(rnd[:]); err != nil {
		return "", err
	}
	const prefix = "app-"
	suffix := "-" + hex.EncodeToString(rnd[:]) + ".scope"
	name := []rune(strings.TrimSuffix(id, ".desktop"))
	for len(prefix)+len(escapeUnit(string(name)))+len(suffix) > unitNameMax {
		name = name[:len(name)-1]
	}
	return prefix + escapeUnit(string(name)) + suffix, nil
}

// escapeUnit экранирует строку для имени юнита, как systemd-escape:
// латиница, цифры, «:», «_» и «.» (не первой) остаются, остальное —
// \xNN по байтам. «-» тоже экранируется: в имени юнита это разделитель.
func escapeUnit(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		ok := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' ||
			c == ':' || c == '_' || (c == '.' && i > 0)
		if ok {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, `\x%02x`, c)
		}
	}
	return b.String()
}

// cleanEnv — окружение для приложения без следов окна лаунчера и его службы:
// иначе приложение решит, что оно внутри этого терминала (kitty, TERM) или
// что systemd запустил его как службу (журнал, слежение за памятью), и
// подхватит настройку памяти графического слоя (MALLOC_CONF, mos-shell.service).
func cleanEnv(env []string) []string {
	var out []string
	for _, kv := range env {
		k, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(k, "KITTY_") {
			continue
		}
		switch k {
		case "TERM", "COLORTERM", "TERMINFO", "WINDOWID",
			"INVOCATION_ID", "JOURNAL_STREAM", "SYSTEMD_EXEC_PID", "MANAGERPID", "MANAGERPIDFDID",
			"MEMORY_PRESSURE_WATCH", "MEMORY_PRESSURE_WRITE", "NOTIFY_SOCKET", "MALLOC_CONF":
			continue
		}
		out = append(out, kv)
	}
	return out
}
