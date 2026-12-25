package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"magicos/internal/clock"
	"magicos/internal/safefile"
)

// Состояние служба держит в файле ~/.local/state/magicos/clock.json
// ($XDG_STATE_HOME, если задан): это не настройки, а то, что служба
// помнит между запусками.

// statePath — где лежит файл состояния.
func statePath() (string, error) {
	dir := os.Getenv("XDG_STATE_HOME")
	if !filepath.IsAbs(dir) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(home, ".local", "state")
	}
	return filepath.Join(dir, "magicos", "clock.json"), nil
}

// load читает сохранённое состояние. Файла ещё нет — пустое состояние.
// Негодная запись пропускается, остальные остаются; damage — что было не
// так (тогда файл надо отложить: setAside).
func load(path string) (st clock.State, damage, err error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return st, nil, nil
	}
	if err != nil {
		return st, nil, err
	}
	st, damage = decode(data)
	return st, damage, nil
}

// decode разбирает файл по одной записи: ошибка в одной не должна стоить
// всех будильников.
func decode(data []byte) (st clock.State, damage error) {
	var raw struct {
		Version, Volume, Sleep, Daylight, Compact json.RawMessage
		Timers, Alarms, Stopwatches, Events       json.RawMessage
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return st, err
	}
	st.Volume = -1 // нет или испорчена — обычная, а не тишина
	damage = errors.Join(
		one(raw.Version, &st.Version), one(raw.Volume, &st.Volume), one(raw.Sleep, &st.Sleep),
		one(raw.Daylight, &st.Daylight), one(raw.Compact, &st.Compact),
		each(raw.Timers, &st.Timers), each(raw.Alarms, &st.Alarms),
		each(raw.Stopwatches, &st.Stopwatches), each(raw.Events, &st.Events),
	)
	if st.Version > clock.StateVersion {
		damage = errors.Join(damage, fmt.Errorf("version %d is newer than %d", st.Version, clock.StateVersion))
	}
	return st, damage
}

// one — одно значение; негодное не трогает to.
func one[T any](raw json.RawMessage, to *T) error {
	if raw == nil {
		return nil
	}
	var v T
	if err := json.Unmarshal(raw, &v); err != nil {
		return err
	}
	*to = v
	return nil
}

// each — список по одной записи; негодные пропускаются.
func each[T any](raw json.RawMessage, to *[]T) error {
	var list []json.RawMessage
	damage := one(raw, &list)
	for _, r := range list {
		var v T
		if err := one(r, &v); err != nil {
			damage = errors.Join(damage, err)
			continue
		}
		*to = append(*to, v)
	}
	return damage
}

// setAside откладывает испорченный файл рядом, с датой в имени: следующая
// запись его не затрёт, а прежние отложенные остаются. Возвращает имя.
func setAside(path string) (string, error) {
	bad := path + ".bad-" + time.Now().Format("20060102-150405")
	if err := os.Rename(path, bad); err != nil {
		return "", fmt.Errorf("cannot move the damaged state aside: %w", err)
	}
	return filepath.Base(bad), nil
}

// save записывает состояние целиком (safefile: файл всегда либо старый,
// либо новый, даже если питание пропадёт посреди записи).
func save(path string, st clock.State) error {
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return safefile.Write(path, append(data, '\n'), 0o600)
}

// saveTrouble — почему не записалось, коротко: «not saved: no space left
// on device», без путей.
func saveTrouble(err error) string {
	if err == nil {
		return ""
	}
	var errno syscall.Errno
	if errors.As(err, &errno) {
		err = errno
	}
	return "not saved: " + err.Error()
}
