package main

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"magicos/internal/layouts"
	"magicos/internal/safefile"
)

// Список раскладок переживает сеанс в файле настроек sway: его подключает
// /etc/sway/config.d/50-magicos-layout.conf (include), поэтому при входе
// sway ставит раскладки сам. Свой конфиг sway пользователя не трогаем.
// Путь — именно ~/.config: так он записан в include, а XDG_CONFIG_HOME
// sway при чтении конфига может и не знать.

// ConfDir — каталог настроек MagicOS в домашнем каталоге.
const ConfDir = layouts.ConfDir

// Файлы утилиты в ConfDir.
const (
	LayoutFile  = layouts.LayoutFile // раскладки — в синтаксисе sway
	RadialFile  = "layout-radial"    // «on» или «off»: смена раскладки круговым меню
	InfieldFile = "layout-infield"   // «on» или «off»: подпись раскладки прямо в поле (--indicator)
)

func confPath(name string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ConfDir, name), nil
}

// layoutConf — содержимое файла раскладок (общее с установщиком).
func layoutConf(ls []layout, radial bool) string { return layouts.SwayConf(ls, radial) }

// winSpace — что делает win+space (layouts.WinSpace).
func winSpace(radial bool) []string { return layouts.WinSpace(radial) }

// unbindRelease — убрать сигнал отпускания (когда меню выключают).
const unbindRelease = "unbindsym --release Mod4+space"

// parseLayoutConf — коды и варианты из файла раскладок (своего же формата).
func parseLayoutConf(s string) (names, vars []string) {
	for _, l := range strings.Split(s, "\n") {
		f := strings.Fields(l)
		if len(f) != 2 {
			continue
		}
		v := strings.Split(strings.Trim(f[1], `"`), ",")
		switch f[0] {
		case "xkb_layout":
			names = v
		case "xkb_variant":
			vars = v
		}
	}
	return names, vars
}

// loadLayouts — сохранённый список раскладок. ok=false — файла ещё нет
// (тогда список берётся у sway).
func loadLayouts(cat []layout) (ls []layout, ok bool, err error) {
	p, err := confPath(LayoutFile)
	if err != nil {
		return nil, false, err
	}
	b, err := os.ReadFile(p)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	names, vars := parseLayoutConf(string(b))
	for i, n := range names {
		if n == "" {
			continue
		}
		v := ""
		if i < len(vars) {
			v = vars[i]
		}
		l, found := layouts.ByID(cat, n, v)
		if !found {
			l = layout{Layout: n, Variant: v, Short: n} // нет в каталоге — хотя бы код
			l.Desc = l.ID()
		}
		ls = append(ls, l)
	}
	return ls, len(ls) > 0, nil
}

// unknown — код раскладки, которую sway назвал, а в каталоге её нет (своя,
// из ~/.config/xkb): настоящего кода sway не сообщает. Такую ни в sway, ни в
// файл отправлять нельзя.
const unknown = "?"

// errUnknown — в списке раскладка без кода.
var errUnknown = errors.New("unknown layout, remove it first")

// known — у всех ли раскладок списка есть код.
func known(ls []layout) bool {
	return !slices.ContainsFunc(ls, func(l layout) bool { return l.Layout == unknown })
}

// fromSway — список раскладок по именам, которые сообщил sway.
func fromSway(cat []layout, names []string) []layout {
	var ls []layout
	for _, n := range names {
		if l, ok := layouts.ByDesc(cat, n); ok {
			ls = append(ls, l)
		} else {
			ls = append(ls, layout{Layout: unknown, Desc: n})
		}
	}
	return ls
}

// saveLayouts записывает список раскладок и что делает win+space.
func saveLayouts(ls []layout, radial bool) error {
	if !known(ls) {
		return errUnknown
	}
	p, err := confPath(LayoutFile)
	if err != nil {
		return err
	}
	return safefile.Write(p, []byte(layoutConf(ls, radial)), 0o644)
}

// loadFlag — включена ли настройка из файла name (ConfDir): «on» или
// «off», по умолчанию — off.
func loadFlag(name string) bool {
	p, err := confPath(name)
	if err != nil {
		return false
	}
	b, _ := os.ReadFile(p)
	return strings.TrimSpace(string(b)) == "on"
}

func saveFlag(name string, on bool) error {
	p, err := confPath(name)
	if err != nil {
		return err
	}
	v := "off\n"
	if on {
		v = "on\n"
	}
	return safefile.Write(p, []byte(v), 0o644)
}
