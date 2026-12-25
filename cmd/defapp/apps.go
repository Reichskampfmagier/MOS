package main

// Приложения — .desktop-файлы (internal/desktop). В список выбора берём все
// приложения, которые есть в системе: спрятанные из меню (NoDisplay) тоже
// видны — выбрать приложение нужно уметь с первого раза.

import (
	"os/exec"
	"slices"
	"strings"

	"magicos/internal/desktop"
)

// appInfo — приложение для списка выбора. mimes — типы, которые оно само
// называет своими (MimeType).
type appInfo struct {
	ID, Name string
	mimes    []string
}

// appList — список выбора по алфавиту и имена приложений по id.
type appList struct {
	apps  []appInfo
	names map[string]string
}

func loadAppList(dirs []string) appList {
	l := appList{names: map[string]string{}}
	for _, d := range desktop.Load(dirs) {
		if !d.Installed(exec.LookPath) {
			continue
		}
		name := d.Name()
		if name == "" {
			name = d.ID
		}
		l.names[d.ID] = name
		l.apps = append(l.apps, appInfo{ID: d.ID, Name: name, mimes: d.List("MimeType")})
	}
	return l
}

// handles — какие из типов keys приложение называет своими, числом. Любой
// текст открывают и те, кто открывает text/plain.
func (a appInfo) handles(keys []string) int {
	n := 0
	for _, k := range keys {
		if slices.ContainsFunc(a.mimes, func(m string) bool {
			return strings.EqualFold(m, k) || m == "text/plain" && strings.HasPrefix(k, "text/")
		}) {
			n++
		}
	}
	return n
}
