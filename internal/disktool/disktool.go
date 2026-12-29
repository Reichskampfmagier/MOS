// Package disktool — место на /home и /: чем занято, что можно очистить и
// предупреждение, когда место кончается. Окно и команды — cmd/disktool.
//
// По ссылкам не ходим и на другие диски не заходим: смонтированная внутри
// папка не считается.
package disktool

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"mos/internal/power"
)

// Sys — где лежат файлы и как звать чужие программы: в тестах — временные
// папки и подставные программы.
type Sys struct {
	Root  string                                            // корень системы: «/»
	Home  string                                            // дом человека
	Cache string                                            // кэши программ: ~/.cache
	Data  string                                            // ~/.local/share: в нём корзина
	Run   func(name string, args ...string) ([]byte, error) // спросить
	Do    func(name string, args ...string) error           // изменить: ждём, сколько нужно
	Busy  func() bool                                       // pacman работает
	Now   func() time.Time
	Reads func(dir string) bool // диск под dir помнит, когда файлы читали (не noatime)
}

// runLimit — дольше ответа чужой программы не ждём: зависла. Меняющие
// команды не обрываем: брошенный посреди работы pacman ломает систему.
const runLimit = time.Minute

// System — настоящая система без дома человека: для помощника с правами
// root, у службы systemd нет и HOME. Чужие программы — только из /usr/bin и на
// английском: их вывод читает код.
func System() Sys {
	command := func(ctx context.Context, name string, args []string) *exec.Cmd {
		c := exec.CommandContext(ctx, "/usr/bin/"+name, args...)
		c.Env = append(os.Environ(), "LC_ALL=C", "LANGUAGE=", "PATH=/usr/bin")
		return c
	}
	s := Sys{Root: "/", Now: time.Now, Busy: power.PacmanBusy, Reads: recordsReads}
	s.Run = func(name string, args ...string) ([]byte, error) {
		ctx, cancel := context.WithTimeout(context.Background(), runLimit)
		defer cancel()
		c := command(ctx, name, args)
		c.WaitDelay = time.Second
		return c.Output()
	}
	s.Do = func(name string, args ...string) error {
		out, err := command(context.Background(), name, args).CombinedOutput()
		if err != nil {
			return fmt.Errorf("%s: %s", name, cmp.Or(lastLine(out), err.Error()))
		}
		return nil
	}
	return s
}

// Real — настоящая система и дом того, кто запустил.
func Real() (Sys, error) {
	s := System()
	var err error
	if s.Home, err = os.UserHomeDir(); err != nil {
		return s, err
	}
	if s.Home, err = filepath.EvalSymlinks(s.Home); err != nil {
		return s, err
	}
	s.Cache = xdg("XDG_CACHE_HOME", s.Home, ".cache")
	s.Data = xdg("XDG_DATA_HOME", s.Home, ".local/share")
	return s, nil
}

// lastLine — последняя строка вывода: в ней причина.
func lastLine(out []byte) string {
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}

// xdg — папка из переменной name; чужая (не внутри дома) не годится.
func xdg(name, home, def string) string {
	if d := filepath.Clean(os.Getenv(name)); filepath.IsAbs(d) && within(d, home) && d != home {
		return d
	}
	return filepath.Join(home, def)
}

// path — путь внутри системы.
func (s Sys) path(p string) string { return filepath.Join(s.Root, p) }

func (s Sys) trash() string { return filepath.Join(s.Data, "Trash") }
