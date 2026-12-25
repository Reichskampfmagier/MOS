// Package desktop — чтение .desktop-файлов по спецификации freedesktop
// (Desktop Entry Specification 1.5), одно на launch и defapp. Здесь только
// то, что от утилиты не зависит: какие приложения есть в системе и что в их
// файлах написано. Что из этого показывать в меню, решает утилита.
package desktop

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// NameLang — язык имён приложений: Name[ru], если есть, иначе Name.
const NameLang = "ru"

// Entry — .desktop-файл.
type Entry struct {
	ID   string            // id файла: «firefox.desktop»; из вложенной папки — путь через «-»
	Path string            // сам файл
	Keys map[string]string // раздел [Desktop Entry]: значения как в файле, без разбора
}

// Dirs — папки данных XDG по важности: $XDG_DATA_HOME, потом
// $XDG_DATA_DIRS, со значениями по умолчанию из спецификации. Относительные
// пути спецификация велит пропускать.
func Dirs() []string {
	home := os.Getenv("XDG_DATA_HOME")
	if !filepath.IsAbs(home) {
		home = ""
		if h, err := os.UserHomeDir(); err == nil {
			home = filepath.Join(h, ".local/share")
		}
	}
	list := os.Getenv("XDG_DATA_DIRS")
	if list == "" {
		list = "/usr/local/share:/usr/share"
	}
	dirs := append([]string{home}, filepath.SplitList(list)...)
	return slices.DeleteFunc(dirs, func(d string) bool { return !filepath.IsAbs(d) })
}

// Load — приложения (Type=Application) из папок applications внутри dirs,
// по алфавиту. Файл с тем же id в папке важнее перекрывает остальные, даже
// если он пустой или с Hidden=true: так пользователь убирает системное
// приложение. Hidden=true по спецификации — «удалено», таких в списке нет.
func Load(dirs []string) []Entry {
	seen := map[string]bool{}
	var out []Entry
	for _, d := range dirs {
		walk(filepath.Join(d, "applications"), "", map[string]bool{}, func(path, id string) {
			if seen[id] {
				return
			}
			seen[id] = true
			e := Entry{ID: id, Path: path}
			// Не обычный файл — например, ссылка на /dev/null: приложение убрано.
			if fi, err := os.Stat(path); err != nil || !fi.Mode().IsRegular() {
				return
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return
			}
			e.Keys = Parse(string(data))
			if e.Keys["Type"] == "Application" && !e.Is("Hidden") {
				out = append(out, e)
			}
		})
	}
	slices.SortStableFunc(out, func(a, b Entry) int {
		if c := strings.Compare(strings.ToLower(a.Name()), strings.ToLower(b.Name())); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID) // одинаковые имена — всегда в одном порядке
	})
	return out
}

// walk обходит папку dir и вложенные; ссылки на папки — тоже (stow и другие
// dotfiles). been — настоящие пути пройденного: ссылка по кругу не зациклит.
func walk(dir, prefix string, been map[string]bool, f func(path, id string)) {
	real, err := filepath.EvalSymlinks(dir)
	if err != nil || been[real] {
		return
	}
	been[real] = true
	list, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, de := range list {
		path, id := filepath.Join(dir, de.Name()), prefix+de.Name()
		isDir := de.IsDir()
		if de.Type()&os.ModeSymlink != 0 {
			fi, err := os.Stat(path)
			isDir = err == nil && fi.IsDir()
		}
		switch {
		case isDir:
			walk(path, id+"-", been, f)
		case strings.HasSuffix(id, ".desktop"):
			f(path, id)
		}
	}
}

// Parse — ключи раздела [Desktop Entry]. Комментарии, пустые строки и метка
// BOM в начале пропускаются; ключ, встретившийся дважды, — первый.
func Parse(text string) map[string]string {
	keys := map[string]string{}
	in := false
	for line := range strings.SplitSeq(strings.TrimPrefix(text, "\ufeff"), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || line[0] == '#' {
			continue
		}
		if line[0] == '[' {
			in = line == "[Desktop Entry]"
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !in || !ok {
			continue
		}
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		if _, dup := keys[k]; !dup {
			keys[k] = v
		}
	}
	return keys
}

// Is — ключ включён (true).
func (e Entry) Is(key string) bool { return e.Keys[key] == "true" }

// Text — значение ключа без экранирования.
func (e Entry) Text(key string) string { return Unescape(e.Keys[key]) }

// List — значение-список: через «;».
func (e Entry) List(key string) []string { return SplitList(e.Keys[key]) }

// Name — имя для списков: Name[NameLang] или Name; "" — имени нет.
func (e Entry) Name() string {
	if n := e.Text("Name[" + NameLang + "]"); n != "" {
		return n
	}
	return e.Text("Name")
}

// Installed — есть ли в системе программа из TryExec (полный путь или имя
// в $PATH). TryExec не указан — есть.
func (e Entry) Installed(lookPath func(string) (string, error)) bool {
	prog := e.Text("TryExec")
	if prog == "" {
		return true
	}
	if filepath.IsAbs(prog) {
		st, err := os.Stat(prog)
		return err == nil && !st.IsDir() && st.Mode()&0o111 != 0
	}
	_, err := lookPath(prog)
	return err == nil
}

// Command — команда из Exec, аргументами, без файлов и адресов. Exec пуст
// или с ошибкой — ошибка.
func (e Entry) Command() ([]string, error) {
	args, err := splitExec(e.Text("Exec"))
	if err != nil {
		return nil, err
	}
	var out []string
	for _, a := range args {
		switch a {
		case "%f", "%F", "%u", "%U", "%d", "%D", "%n", "%N", "%v", "%m":
			continue
		case "%i":
			if icon := e.Text("Icon"); icon != "" {
				out = append(out, "--icon", icon)
			}
			continue
		}
		out = append(out, e.expand(a))
	}
	if len(out) == 0 {
		return nil, errExec
	}
	return out, nil
}

// expand заменяет коды полей внутри аргумента: %c — имя, %k — сам файл, %i —
// значок, %% — знак процента; остальные (файлы, адреса, устаревшие) — пусто.
func (e Entry) expand(a string) string {
	var b strings.Builder
	for i := 0; i < len(a); i++ {
		if a[i] != '%' || i+1 == len(a) {
			b.WriteByte(a[i])
			continue
		}
		i++
		switch a[i] {
		case '%':
			b.WriteByte('%')
		case 'c':
			b.WriteString(e.Name())
		case 'k':
			b.WriteString(e.Path)
		case 'i':
			b.WriteString(e.Text("Icon"))
		}
	}
	return b.String()
}

var errExec = errors.New("bad Exec")

// splitExec делит Exec (уже без экранирования значения) на аргументы: через
// пробел; в двойных кавычках «\» экранирует ", `, $ и \. Вне кавычек «\»
// экранирует любой знак: по спецификации там его быть не должно, но Wine
// пишет пути именно так («Start\ Menu»).
func splitExec(s string) ([]string, error) {
	var args []string
	var cur strings.Builder
	inArg, quoted := false, false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '\\' && i+1 < len(s) && (!quoted || strings.IndexByte("\"`$\\", s[i+1]) >= 0):
			cur.WriteByte(s[i+1])
			inArg = true
			i++
		case c == '"':
			quoted = !quoted
			inArg = true
		case !quoted && (c == ' ' || c == '\t'):
			if inArg {
				args = append(args, cur.String())
				cur.Reset()
				inArg = false
			}
		default:
			cur.WriteByte(c)
			inArg = true
		}
	}
	if quoted {
		return nil, errExec
	}
	if inArg {
		args = append(args, cur.String())
	}
	return args, nil
}

// Unescape — экранирование значений: \s \n \t \r \\.
func Unescape(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' || i+1 == len(s) {
			b.WriteByte(s[i])
			continue
		}
		i++
		switch s[i] {
		case 's':
			b.WriteByte(' ')
		case 'n':
			b.WriteByte('\n')
		case 't':
			b.WriteByte('\t')
		case 'r':
			b.WriteByte('\r')
		case '\\':
			b.WriteByte('\\')
		default:
			b.WriteByte('\\')
			b.WriteByte(s[i])
		}
	}
	return b.String()
}

// SplitList — значение-список через «;» (Keywords, MimeType); «\;» — точка с
// запятой внутри элемента.
func SplitList(s string) []string {
	var out []string
	var cur strings.Builder
	flush := func() {
		if t := strings.TrimSpace(Unescape(cur.String())); t != "" {
			out = append(out, t)
		}
		cur.Reset()
	}
	for i := 0; i < len(s); i++ {
		switch {
		case s[i] == '\\' && i+1 < len(s) && s[i+1] == ';':
			cur.WriteByte(';')
			i++
		case s[i] == ';':
			flush()
		default:
			cur.WriteByte(s[i])
		}
	}
	flush()
	return out
}
