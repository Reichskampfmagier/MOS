package disktool

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"mos/internal/safefile"
)

// Auto — автоочистка: 0 — выключено. Блок /home — в ~/.config/mos, блок / —
// в /etc/mos: его меняет помощник с правами root.
type Auto struct {
	Trash    int  `json:"trash,omitempty"`  // дней в корзине
	Caches   int  `json:"caches,omitempty"` // дней без обращений
	Logs     int  `json:"logs,omitempty"`   // дней журналам и отчётам
	Packages int  `json:"packages,omitempty"`
	Orphans  bool `json:"orphans,omitempty"`
}

// Days и Keeps — из чего выбирают.
var (
	Days  = []int{0, 14, 30, 60}
	Keeps = []int{0, 1, 2, 3}
)

// RootConf — настройки блока /.
const RootConf = "/etc/mos/disktool.json"

func (s Sys) HomeConf() string { return filepath.Join(s.Home, ".config/mos/disktool.json") }

func (s Sys) RootConf() string { return s.path(RootConf) }

// check — в файле только то, что можно выбрать: правка руками не должна
// удалить лишнего.
func (a Auto) check() error {
	for _, d := range []int{a.Trash, a.Caches, a.Logs} {
		if !slices.Contains(Days, d) {
			return fmt.Errorf("auto-clean: %d days is not one of 14, 30, 60", d)
		}
	}
	if !slices.Contains(Keeps, a.Packages) {
		return fmt.Errorf("auto-clean: keeping %d versions is not one of 1, 2, 3", a.Packages)
	}
	return nil
}

func parseAuto(b []byte) (a Auto, err error) {
	if len(bytes.TrimSpace(b)) == 0 {
		return a, nil
	}
	if err = json.Unmarshal(b, &a); err == nil {
		err = a.check()
	}
	if err != nil {
		return Auto{}, fmt.Errorf("disktool.json: %w", err)
	}
	return a, nil
}

// LoadAuto — настройки из файла; файла нет — всё выключено.
func LoadAuto(path string) (Auto, error) {
	b, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return Auto{}, err
	}
	return parseAuto(b)
}

// SaveAuto меняет настройки по свежему файлу.
func SaveAuto(path string, change func(*Auto)) (a Auto, err error) {
	err = safefile.Update(path, 0o644, func(old []byte) ([]byte, error) {
		if a, err = parseAuto(old); err != nil {
			return nil, err
		}
		change(&a)
		if err := a.check(); err != nil {
			return nil, err
		}
		b, err := json.MarshalIndent(a, "", "\t")
		return append(b, '\n'), err
	})
	return a, err
}

// AutoKind — строка автоочистки; так же она зовётся в командах помощника.
type AutoKind string

const (
	AutoTrash    AutoKind = "trash"
	AutoCaches   AutoKind = "caches"
	AutoLogs     AutoKind = "logs"
	AutoPackages AutoKind = "packages"
	AutoOrphans  AutoKind = "orphans"
)

// Get — значение строки k; у сирот 1 — включено.
func (k AutoKind) Get(a Auto) int {
	switch k {
	case AutoTrash:
		return a.Trash
	case AutoCaches:
		return a.Caches
	case AutoLogs:
		return a.Logs
	case AutoPackages:
		return a.Packages
	}
	if a.Orphans {
		return 1
	}
	return 0
}

// Set — новое значение строки k.
func (k AutoKind) Set(a *Auto, v int) {
	switch k {
	case AutoTrash:
		a.Trash = v
	case AutoCaches:
		a.Caches = v
	case AutoLogs:
		a.Logs = v
	case AutoPackages:
		a.Packages = v
	case AutoOrphans:
		a.Orphans = v != 0
	}
}
