// Package lagebase — где лежит база lagezentrum: это знают сам lagezentrum и
// passbase, который берёт из неё пароли.
package lagebase

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"mos/internal/database"
)

const (
	// Env — путь к тестовой папке вместо места из настроек: для разработки и
	// тестов (в помощи не упоминается).
	Env = "LAGEZENTRUM_BASE"
	// MarkerDir — служебная папка Lagezentrum в базе. По ней видно, что база
	// есть: удалили данные — её нет, и снова экран первого входа.
	MarkerDir = ".lagezentrum"
	// ConfFile — файл настроек, от домашней папки.
	ConfFile = ".config/mos/lagezentrum.json"
	// DefaultFolder — папка по умолчанию для базы вне архива, от домашней.
	DefaultFolder = "Lagezentrum"
	// NoAccess — архив недоступен (закрыт, не создан — отсюда не видно).
	NoAccess = "no access to archive"
)

// Где может жить база (Settings.Store).
const (
	StoreArkan  = "arkancrypt"
	StoreFolder = "folder"
)

// Settings — та часть настроек lagezentrum, где записано место базы. Store:
// StoreArkan — в архиве arkancrypt, StoreFolder — в папке Folder (полный
// путь), "" — ещё не выбрано.
type Settings struct {
	Store  string `json:"store,omitempty"`
	Folder string `json:"folder,omitempty"`
}

// Place — где база. Locked — по настройкам она в архиве, а он недоступен.
type Place struct {
	Path, Store   string
	Found, Locked bool
}

// Load — место базы из настроек lagezentrum.
func Load() (Settings, error) {
	var s Settings
	home, err := os.UserHomeDir()
	if err != nil {
		return s, err
	}
	data, err := os.ReadFile(filepath.Join(home, ConfFile))
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err == nil {
		err = json.Unmarshal(data, &s)
	}
	return s, err
}

// Arkan — папка базы в архиве arkancrypt: ссылка, которую ведёт arkancrypt;
// пока архив закрыт, никуда не ведёт.
func Arkan() string {
	return filepath.Join(os.Getenv("XDG_RUNTIME_DIR"), "arkancrypt", "mnt", "lagezentrum")
}

// Default — папка по умолчанию для базы вне архива.
func Default() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, DefaultFolder)
}

// Locate — где база. Два способа найти её: настройки и скан (архив и папка по
// умолчанию). База одна, и у архива приоритет: база в архиве открывается, что
// бы ни было записано в настройках. Архив по настройкам нужен, а недоступен —
// ждём его, а не сканируем дальше. Тестовая папка test (Env) — только она.
func (s Settings) Locate(test string) Place {
	if test != "" {
		return Place{test, StoreFolder, IsBase(test), false}
	}
	if a := Arkan(); IsBase(a) {
		return Place{a, StoreArkan, true, false}
	}
	if s.Store == StoreArkan && !IsDir(Arkan()) {
		return Place{"", StoreArkan, false, true}
	}
	if s.Store == StoreFolder && IsBase(s.Folder) {
		return Place{s.Folder, StoreFolder, true, false}
	}
	if d := Default(); IsBase(d) {
		return Place{d, StoreFolder, true, false}
	}
	return Place{}
}

// IsDir — путь ведёт в папку.
func IsDir(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.IsDir()
}

// IsFile — путь ведёт в файл.
func IsFile(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.Mode().IsRegular()
}

// IsBase — в папке база Lagezentrum: есть служебная папка.
func IsBase(path string) bool { return path != "" && IsDir(filepath.Join(path, MarkerDir)) }

// FindPass — база паролей в root — папке или самом файле: путь от root (у
// файла — его имя); "" — нет. Служебная папка (корзина) не в счёт.
func FindPass(root string) string {
	found := ""
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return nil // нечитаемое пропускаем
		case d.IsDir():
			if p != root && d.Name() == MarkerDir {
				return fs.SkipDir
			}
		case database.IsPass(d.Name()):
			found = filepath.Base(p)
			if rel, err := filepath.Rel(root, p); err == nil && rel != "." {
				found = rel
			}
			return fs.SkipAll
		}
		return nil
	})
	return found
}
