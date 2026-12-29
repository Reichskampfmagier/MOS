// Package disktool — место на /home и /: чем занято, что можно очистить и
// предупреждение, когда место кончается. Окно и команды — cmd/disktool.
//
// По ссылкам не ходим и на другие диски не заходим: смонтированная внутри
// папка не считается.
package disktool

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

// Sys — где лежат файлы и как звать чужие программы: в тестах — временные
// папки и подставные программы.
type Sys struct {
	Root  string // корень системы: «/»
	Home  string // дом человека
	Cache string // кэши программ: ~/.cache
	Data  string // ~/.local/share: в нём корзина
	Run   func(name string, args ...string) ([]byte, error)
	Now   func() time.Time
}

// runLimit — дольше чужую программу не ждём: зависла.
const runLimit = 10 * time.Minute

// Real — настоящая система. Чужие программы — только из /usr/bin и на
// английском: их вывод читает код.
func Real() (Sys, error) {
	s := Sys{Root: "/", Now: time.Now, Run: func(name string, args ...string) ([]byte, error) {
		ctx, cancel := context.WithTimeout(context.Background(), runLimit)
		defer cancel()
		c := exec.CommandContext(ctx, "/usr/bin/"+name, args...)
		c.Env = append(os.Environ(), "LC_ALL=C", "LANGUAGE=", "PATH=/usr/bin")
		c.WaitDelay = time.Second
		return c.Output()
	}}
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
