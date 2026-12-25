package main

// Хранилище связей — ~/.config/mimeapps.list (XDG): меняется только раздел
// [Default Applications] и только строки нужного типа, остальное остаётся
// как есть. Правка идёт по свежему содержимому (safefile.Update): файл
// меняют и браузеры, и второе окно defapp.
//
// Кроме него связи бывают в других файлах: сначала система смотрит в
// ~/.config/sway-mimeapps.list, а чего нет в обоих — в /etc/xdg и в папках
// данных. defapp их показывает, но не меняет.

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"magicos/internal/desktop"
	"magicos/internal/safefile"
)

// defaultHeader — раздел с приложениями по умолчанию. Другие написания
// (например, «[Default Application]») система не читает.
const defaultHeader = "[Default Applications]"

// mimeEntry — одна связь из файла: MIME-тип → приложения через «;».
type mimeEntry struct{ key, value string }

// assoc — связь, которая действует.
type assoc struct {
	mimeEntry
	file   string // файл, из которого она взята
	own    bool   // в своём файле она тоже есть: её можно удалить
	locked bool   // файл главнее своего: из defapp связь не сменить
}

// mimeStore — файлы связей.
type mimeStore struct {
	path  string            // свой файл: только он меняется
	files []string          // все, по важности; свой — среди них
	names map[string]string // приложения, которые есть в системе
}

// systemStore — файлы этой сессии в порядке спецификации (MIME Applications
// Associations 1.0.1): в каждой папке сначала файл рабочей среды.
func systemStore() (*mimeStore, error) {
	config := os.Getenv("XDG_CONFIG_HOME")
	if !filepath.IsAbs(config) {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, err
		}
		config = filepath.Join(home, ".config")
	}
	system := os.Getenv("XDG_CONFIG_DIRS")
	if system == "" {
		system = "/etc/xdg"
	}
	dirs := append([]string{config}, filepath.SplitList(system)...)
	for _, d := range desktop.Dirs() {
		dirs = append(dirs, filepath.Join(d, "applications"))
	}
	s := &mimeStore{path: filepath.Join(config, "mimeapps.list")}
	for _, dir := range dirs {
		if !filepath.IsAbs(dir) {
			continue
		}
		for _, d := range strings.Split(os.Getenv("XDG_CURRENT_DESKTOP"), ":") {
			if d != "" && !strings.Contains(d, "/") {
				s.files = append(s.files, filepath.Join(dir, strings.ToLower(d)+"-mimeapps.list"))
			}
		}
		s.files = append(s.files, filepath.Join(dir, "mimeapps.list"))
	}
	return s, nil
}

// load — действующие связи: у каждого типа — из самого важного файла, где у
// него указано приложение, которое есть в системе (нигде нет — просто из
// самого важного). Ошибка — только о своём файле: чужие, которые не читаются, система
// тоже пропускает.
func (s *mimeStore) load() ([]assoc, error) {
	var out []assoc
	at := map[string]int{} // тип → номер в out
	locked := true         // до своего файла идут те, что главнее
	for _, f := range s.files {
		own := f == s.path
		if own {
			locked = false
		}
		data, err := os.ReadFile(f)
		if own && errors.Is(err, fs.ErrNotExist) {
			if _, lerr := os.Lstat(f); lerr == nil {
				return nil, safefile.ErrDangling // связи есть, но диск с ними не открыт
			}
		} else if own && err != nil {
			return nil, err
		}
		for _, e := range parseDefaults(string(data)) {
			a := assoc{e, f, own, locked && s.installed(e.value)}
			i, ok := at[e.key]
			switch {
			case !ok:
				at[e.key] = len(out)
				out = append(out, a)
			case !s.installed(out[i].value) && s.installed(e.value):
				a.own = own || out[i].own
				out[i] = a
			case own && !out[i].locked:
				out[i].own = true
			}
		}
	}
	return out, nil
}

// installed — есть ли в системе хоть одно приложение из значения связи.
func (s *mimeStore) installed(value string) bool {
	return slices.ContainsFunc(splitApps(value), func(id string) bool { return s.names[id] != "" })
}

// set — открывать типы keys приложением app.
func (s *mimeStore) set(keys []string, app string) error {
	return s.update(func(lines []string) []string {
		for _, k := range keys {
			lines = editDefault(lines, k, app)
		}
		return lines
	})
}

// remove убирает связь типа key из своего файла.
func (s *mimeStore) remove(key string) error {
	return s.update(func(lines []string) []string { return editDefault(lines, key, "") })
}

func (s *mimeStore) update(fn func(lines []string) []string) error {
	return safefile.Update(s.path, 0o644, func(old []byte) ([]byte, error) {
		var lines []string
		if text := strings.TrimSuffix(string(old), "\n"); text != "" {
			lines = strings.Split(text, "\n")
		}
		lines = fn(lines)
		if len(lines) == 0 {
			return old, nil
		}
		return []byte(strings.Join(lines, "\n") + "\n"), nil
	})
}

// cutEntry — связь в строке файла; комментарий — не связь.
func cutEntry(line string) (e mimeEntry, ok bool) {
	line = strings.TrimSpace(line)
	k, v, ok := strings.Cut(line, "=")
	if k = strings.TrimSpace(k); !ok || k == "" || line[0] == '#' {
		return mimeEntry{}, false
	}
	return mimeEntry{k, strings.TrimSpace(v)}, true
}

// parseDefaults — связи из текста файла. Тип записан дважды — действует
// последняя строка, как в самой системе (GLib).
func parseDefaults(text string) []mimeEntry {
	var out []mimeEntry
	in := false
	for line := range strings.SplitSeq(text, "\n") {
		if t := strings.TrimSpace(line); strings.HasPrefix(t, "[") {
			in = t == defaultHeader
			continue
		}
		e, ok := cutEntry(line)
		if !in || !ok {
			continue
		}
		if i := slices.IndexFunc(out, func(x mimeEntry) bool { return x.key == e.key }); i >= 0 {
			out[i] = e
			continue
		}
		out = append(out, e)
	}
	return out
}

// editDefault ставит приложение app первым у типа key; прежние остаются за
// ним запасными: система берёт их, если первое удалят. Строка у типа в итоге
// одна. app "" — убрать связь.
func editDefault(lines []string, key, app string) []string {
	var out []string
	var apps []string // прежние приложения: действующая (последняя) строка — первой
	at, end := -1, -1 // где стояла строка типа и где кончается раздел
	in := false
	for _, line := range lines {
		t := strings.TrimSpace(line)
		head := strings.HasPrefix(t, "[")
		if head {
			in = t == defaultHeader
		} else if e, ok := cutEntry(line); in && ok && e.key == key {
			apps = append(splitApps(e.value), apps...)
			at = len(out)
			continue
		}
		out = append(out, line)
		if in && t != "" {
			end = len(out)
		}
	}
	if app == "" {
		return out
	}
	value := app
	been := map[string]bool{app: true}
	for _, a := range apps {
		if !been[a] {
			been[a] = true
			value += ";" + a
		}
	}
	if len(been) > 1 {
		value += ";"
	}
	line := key + "=" + value
	switch {
	case at >= 0:
		return slices.Insert(out, at, line)
	case end >= 0:
		return slices.Insert(out, end, line)
	}
	if len(out) > 0 && strings.TrimSpace(out[len(out)-1]) != "" {
		out = append(out, "")
	}
	return append(out, defaultHeader, line)
}

// splitApps — id приложений из значения связи.
func splitApps(value string) []string {
	var out []string
	for _, a := range strings.Split(value, ";") {
		if a = strings.TrimSpace(a); a != "" {
			out = append(out, a)
		}
	}
	return out
}
