package main

// Хранилище алиасов — rc-файл шелла входа (~/.bashrc или ~/.zshrc). Каждая
// правка читает файл заново и меняет в нём только своё (safefile.Update):
// то, что дописали другие, пока окно открыто, остаётся. Свои алиасы утилита
// держит в блоке-маркерах; чужие строки остаются как есть. Новый текст
// перед записью проверяет сама оболочка: сломать ~/.bashrc нельзя.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"magicos/internal/safefile"
)

// Маркеры блока: свои алиасы утилита держит между ними; блок виден
// в файле и выкидывается вручную.
const (
	blockStart = "# magicos alias: start"
	blockEnd   = "# magicos alias: end"
)

// hookLine — подключение оболочки MagicOS (функция ex и что появится потом).
// Живёт первой строкой блока; ставит её ensureHook (aliastool --ensure при
// каждом входе в сеанс). Нет файла (пакет удалён) — строка ничего не делает.
const hookLine = "[ -r /usr/share/magicos/shellrc ] && . /usr/share/magicos/shellrc"

var (
	// ErrExists — алиас с таким именем уже есть.
	ErrExists = errors.New("exists")
	// ErrLocked — строка не простая, утилита её не меняет.
	ErrLocked = errors.New("edit by hand")
	// ErrChanged — этой строки в файле больше нет: её изменили снаружи.
	ErrChanged = errors.New("file changed, try again")
)

// storePath — rc-файл шелла входа по $SHELL. У zsh он лежит в $ZDOTDIR,
// если она задана.
func storePath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	switch filepath.Base(os.Getenv("SHELL")) {
	case "bash":
		return filepath.Join(home, ".bashrc"), nil
	case "zsh":
		if dir := os.Getenv("ZDOTDIR"); dir != "" {
			home = dir
		}
		return filepath.Join(home, ".zshrc"), nil
	}
	return "", fmt.Errorf("unsupported shell: %q", os.Getenv("SHELL"))
}

// store — rc-файл: путь и строки, какими они были при последнем чтении.
type store struct {
	path  string
	lines []string
}

// loadStore читает файл. Нет файла — пустое хранилище: файл появится при
// первой правке. Ссылка в никуда — ошибка safefile.ErrDangling: файл есть,
// но сейчас недоступен (например, диск с настройками ещё не открыт).
func loadStore(path string) (*store, error) {
	s := &store{path: path}
	return s, s.load()
}

func (s *store) load() error {
	data, err := os.ReadFile(s.path)
	if errors.Is(err, fs.ErrNotExist) {
		if _, lerr := os.Lstat(s.path); lerr == nil {
			return fmt.Errorf("%s: %w", s.path, safefile.ErrDangling)
		}
	} else if err != nil {
		return err
	}
	s.lines = splitLines(data)
	return nil
}

// splitLines — строки файла; завершающий перевод строки — не строка.
func splitLines(data []byte) []string {
	if len(data) == 0 {
		return nil
	}
	return strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
}

// entries — определения алиасов в файле.
func (s *store) entries() []entry { return parseAliases(s.lines) }

// change правит свежее содержимое файла: fn получает его строки и отдаёт
// новые. Те же строки — файл не пишется. s.lines после этого — то, что в
// файле, и при ошибке тоже.
func (s *store) change(fn func(lines []string) ([]string, error)) error {
	err := safefile.Update(s.path, 0o644, func(old []byte) ([]byte, error) {
		lines := splitLines(old)
		next, err := fn(slices.Clone(lines))
		if err != nil {
			return nil, err
		}
		if slices.Equal(lines, next) {
			return old, nil
		}
		data := []byte(strings.Join(next, "\n") + "\n")
		return data, checkSyntax(s.path, old, data)
	})
	if lerr := s.load(); err == nil {
		err = lerr
	}
	return err
}

// checkTime — сколько ждать проверку файла оболочкой: обычно миллисекунды.
const checkTime = 5 * time.Second

// checkSyntax — не сломает ли правка файл: оболочка только читает новый
// текст (-n), ни одна команда из него не выполняется. Файл с ошибкой ещё до
// правки не проверить: тогда правка разрешена.
func checkSyntax(path string, old, data []byte) error {
	name := filepath.Base(path)
	msg := syntaxError(name, data)
	if msg == "" || syntaxError(name, old) != "" {
		return nil
	}
	return fmt.Errorf("would break %s · %s", name, msg)
}

// syntaxError — ошибка разбора файла name с текстом data его оболочкой;
// пусто — её нет или проверить нечем (оболочка не установлена).
func syntaxError(name string, data []byte) string {
	shell, args := "bash", []string{"--norc", "--noprofile", "-n", "/dev/stdin"}
	if name == ".zshrc" {
		shell, args = "zsh", []string{"-f", "-n", "/dev/stdin"}
	}
	ctx, cancel := context.WithTimeout(context.Background(), checkTime)
	defer cancel()
	cmd := exec.CommandContext(ctx, shell, args...)
	cmd.Env = []string{"LC_ALL=C"} // без BASH_ENV и подобного: лишнего оболочка не читает
	cmd.Stdin = bytes.NewReader(data)
	var out bytes.Buffer
	cmd.Stderr = &out
	var exit *exec.ExitError
	if err := cmd.Run(); !errors.As(err, &exit) {
		return ""
	}
	msg, _, _ := strings.Cut(out.String(), "\n")
	msg = strings.TrimSpace(strings.TrimPrefix(msg, "/dev/stdin:"))
	if msg == "" {
		msg = "syntax error"
	}
	return msg
}

// findBlock — первый блок маркеров: индексы start и end в lines.
func findBlock(lines []string) (start, end int, ok bool) {
	for i, ln := range lines {
		if strings.TrimSpace(ln) != blockStart {
			continue
		}
		for j := i + 1; j < len(lines); j++ {
			if strings.TrimSpace(lines[j]) == blockEnd {
				return i, j, true
			}
		}
		return -1, -1, false // start без end — блока нет
	}
	return -1, -1, false
}

// add — новый алиас: дубль имени отклоняется (ErrExists); блок есть —
// строка встаёт перед end-маркером, блока нет — три строки в конец файла.
func (s *store) add(name, value string) error {
	return s.change(func(lines []string) ([]string, error) {
		for _, e := range parseAliases(lines) {
			if e.name == name {
				return nil, ErrExists
			}
		}
		ln := "alias " + name + "=" + quoteValue(value)
		if _, end, ok := findBlock(lines); ok {
			return slices.Insert(lines, end, ln), nil
		}
		return append(lines, blockStart, ln, blockEnd), nil
	})
}

// hooked — стоит ли в блоке hookLine.
func hooked(lines []string) bool {
	start, end, ok := findBlock(lines)
	return ok && slices.ContainsFunc(lines[start+1:end], func(ln string) bool {
		return strings.TrimSpace(ln) == hookLine
	})
}

// ensureHook ставит в блок hookLine: блок есть — первой строкой в нём,
// блока нет — блок из одной этой строки в конец файла. Уже стоит — файл не
// трогается, и на это хватает одного чтения.
func (s *store) ensureHook() error {
	if hooked(s.lines) {
		return nil
	}
	return s.change(func(lines []string) ([]string, error) {
		if hooked(lines) {
			return lines, nil
		}
		if start, _, ok := findBlock(lines); ok {
			return slices.Insert(lines, start+1, hookLine), nil
		}
		return append(lines, blockStart, hookLine, blockEnd), nil
	})
}

// find — индекс строки алиаса e в свежем файле: выше него могли добавить
// или убрать строки. Такой строки нет или непонятно, которая из одинаковых, —
// ErrChanged.
func find(lines []string, e entry) (int, error) {
	at, n := -1, 0
	for _, x := range parseAliases(lines) {
		if x.raw != e.raw || x.locked != e.locked {
			continue
		}
		at = x.line - 1
		n++
		if x.line == e.line {
			n = 1
			break
		}
	}
	switch {
	case e.locked:
		return -1, ErrLocked
	case n != 1:
		return -1, ErrChanged
	}
	return at, nil
}

// set — заменить команду алиаса на его строке; отступ и имя остаются. Та же
// команда — файл не трогается, даже если в нём она записана иначе.
func (s *store) set(e entry, value string) error {
	if value == e.value && !e.locked {
		return nil
	}
	return s.change(func(lines []string) ([]string, error) {
		i, err := find(lines, e)
		if err != nil {
			return nil, err
		}
		lines[i] = aliasRe.FindStringSubmatch(lines[i])[1] + quoteValue(value)
		return lines, nil
	})
}

// remove — убрать строку алиаса; если это был последний алиас блока,
// блок уходит вместе с маркерами.
func (s *store) remove(e entry) error {
	return s.change(func(lines []string) ([]string, error) {
		i, err := find(lines, e)
		if err != nil {
			return nil, err
		}
		start, end, ok := findBlock(lines)
		lines = slices.Delete(lines, i, i+1)
		if ok && start == i-1 && end == i+1 {
			lines = slices.Delete(lines, start, start+2) // оба маркера
		}
		return lines, nil
	})
}
