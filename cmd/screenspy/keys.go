package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"magicos/internal/safefile"
	"magicos/internal/screenspy"
)

// keysList — клавиши действий: своя помечена звёздочкой.
func keysList() error {
	s, err := screenspy.Load()
	if err != nil {
		return err
	}
	for _, a := range screenspy.Actions {
		mark := ""
		if _, own := s.Keys[a]; own {
			mark = " *"
		}
		fmt.Printf("%-7s %s%s\n", a, s.Key(a), mark)
	}
	return nil
}

// keySet — сменить клавишу действия (combo == "" — вернуть клавишу по
// умолчанию). Сначала клавиша меняется в работающем sway: не принял — ничего
// не сохраняется и старая клавиша возвращается. Потом — настройки и файл,
// который sway подключает при входе.
func keySet(action, combo string) error {
	a := screenspy.Action(action)
	if combo == "" {
		combo = screenspy.DefaultKeys[a]
	}
	s, err := screenspy.Load()
	if err != nil {
		return err
	}
	old := s.Key(a)
	if err := s.SetKey(a, combo); err != nil {
		return err
	}
	now := s.Key(a)
	if now != old {
		if err := applyKey(a, old, now); err != nil {
			return err
		}
	}
	s, err = screenspy.Update(func(s *screenspy.Settings) error { return s.SetKey(a, combo) })
	if err != nil {
		if now != old {
			_ = applyKey(a, now, old)
		}
		return err
	}
	path, err := keysPath()
	if err != nil {
		return err
	}
	return safefile.Write(path, []byte(screenspy.KeysConf(s)), 0o644)
}

// applyKey — сменить клавишу в работающем sway. Старой привязки может и не
// быть (пакет только поставили, sway ещё не перечитал конфиг) — это не
// ошибка. Новую sway не принял — старая возвращается.
func applyKey(a screenspy.Action, old, now string) error {
	_ = screenspy.Swaymsg(screenspy.UnbindCmd(old))
	if err := screenspy.Swaymsg(screenspy.BindCmd(a, now)); err != nil {
		_ = screenspy.Swaymsg(screenspy.BindCmd(a, old))
		return fmt.Errorf("sway did not accept %s", now)
	}
	return nil
}

// keysSync приводит файл клавиш (его подключает sway) к настройкам: файл мог
// остаться от прошлой версии, с негодной клавишей (голый Enter) или без
// --no-repeat. Зовёт правило sway при входе и перезагрузке конфига; обычно
// менять нечего. Поменялся — клавиши сразу назначаются и в работающем sway.
func keysSync() error {
	s, err := screenspy.Load()
	if err != nil {
		return err
	}
	path, err := keysPath()
	if err != nil {
		return err
	}
	b, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	old, want := string(b), screenspy.KeysConf(s)
	if old == want || (err != nil && len(s.Keys) == 0) {
		return nil
	}
	if err := safefile.Write(path, []byte(want), 0o644); err != nil {
		return err
	}
	unbind := screenspy.BoundKeys(old)
	for a := range s.Keys {
		unbind = append(unbind, screenspy.DefaultKeys[a])
	}
	for _, k := range unbind {
		_ = screenspy.Swaymsg(screenspy.UnbindCmd(k)) // такой может и не быть
	}
	var binds []string
	for _, a := range screenspy.Actions {
		binds = append(binds, screenspy.BindCmd(a, s.Key(a)))
	}
	return screenspy.Swaymsg(binds...)
}

// keysPath — файл переназначенных клавиш для sway (include).
func keysPath() (string, error) {
	home, err := os.UserHomeDir()
	return filepath.Join(home, screenspy.ConfDir, screenspy.KeysFile), err
}
