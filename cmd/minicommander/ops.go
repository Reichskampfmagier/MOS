package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

// RemoveAll — удалить файл или папку (насовсем; для корзины есть trash.go).
func RemoveAll(path string) error { return os.RemoveAll(path) }

// errMount — путь сам смонтированный диск или держит такой внутри.
var errMount = errors.New("mounted drive inside")

// mountsFile — список точек монтирования процесса (тесты подменяют).
var mountsFile = "/proc/self/mountinfo"

// hasMount — p или что-то внутри p — точка монтирования. Такое не
// удаляем насовсем и не убираем в корзину: os.RemoveAll зашёл бы на
// смонтированный диск и стёр его содержимое. Список не прочитался — да
// (не знаем — не рискуем). Ссылка — нет: удаляется сама ссылка.
func hasMount(p string) bool {
	if st, err := os.Lstat(p); err == nil && st.Mode()&os.ModeSymlink != 0 {
		return false
	}
	rp, err := filepath.EvalSymlinks(p) // точки монтирования записаны настоящими путями
	if err != nil {
		rp = filepath.Clean(p)
	}
	data, err := os.ReadFile(mountsFile)
	if err != nil {
		return true
	}
	for _, line := range strings.Split(string(data), "\n") {
		f := strings.Fields(line)
		if len(f) < 5 {
			continue
		}
		mp := unescapeMount(f[4]) // пятое поле mountinfo — точка монтирования
		if mp == rp || strings.HasPrefix(mp, rp+"/") {
			return true
		}
	}
	return false
}

// unescapeMount — путь из mountinfo: пробел, табуляция, перевод строки и
// обратная косая там записаны восьмеричными \040, \011, \012, \134.
func unescapeMount(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) && isOct(s[i+1]) && isOct(s[i+2]) && isOct(s[i+3]) {
			b.WriteByte((s[i+1]-'0')<<6 | (s[i+2]-'0')<<3 | (s[i+3] - '0'))
			i += 3
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func isOct(c byte) bool { return c >= '0' && c <= '7' }

// UniqueName — имя, которого ещё нет в dir: при совпадении номер перед
// расширением («f.txt» → «f 1.txt» → «f 2.txt»; папке — «photos.2024 1»;
// «.bashrc» → «.bashrc 1»; «a.tar.gz» → «a 1.tar.gz»). Папка это или
// файл — по тому, что уже лежит под этим именем. Длинное имя укорачивается,
// чтобы с номером влезть в предел ФС.
func UniqueName(dir, name string) string {
	st, err := os.Lstat(filepath.Join(dir, name))
	if err != nil {
		return name
	}
	for i := 1; ; i++ {
		cand := fitNumbered(name, i, st.IsDir(), maxName)
		if !exists(filepath.Join(dir, cand)) {
			return cand
		}
	}
}

// numberedName — имя с номером i перед расширением; 0 — само имя.
func numberedName(name string, i int, dir bool) string {
	if i == 0 {
		return name
	}
	base, ext := splitExt(name, dir)
	return fmt.Sprintf("%s %d%s", base, i, ext)
}

// fitNumbered — имя с номером i не длиннее limit байт: лишнее срезается с
// основы, номер и расширение остаются.
func fitNumbered(name string, i int, dir bool, limit int) string {
	out := numberedName(name, i, dir)
	if len(out) <= limit {
		return out
	}
	return numberedName(cutName(name, limit-(len(out)-len(name))), i, dir)
}

// compoundExts — двойные расширения архивов: номер ставится перед ними.
var compoundExts = []string{".tar.gz", ".tar.bz2", ".tar.xz", ".tar.zst", ".tar.lz", ".tar.lz4", ".tar.lzma", ".tar.br"}

// splitExt — основа и расширение имени. У папки и у скрытого файла без
// второй точки («.bashrc») расширения нет; «расширение» с пробелом
// («v1.2 final») или слишком длинное — тоже не расширение.
func splitExt(name string, dir bool) (string, string) {
	if dir {
		return name, ""
	}
	lower := strings.ToLower(name)
	for _, c := range compoundExts {
		if len(name) > len(c) && strings.HasSuffix(lower, c) {
			return name[:len(name)-len(c)], name[len(name)-len(c):]
		}
	}
	ext := filepath.Ext(name)
	if ext == "" || ext == name || strings.ContainsRune(ext, ' ') || len(ext) > 16 {
		return name, ""
	}
	return name[:len(name)-len(ext)], ext
}

// exists — файл или папка на месте.
func exists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

// IsTextFile — текст (для F: $EDITOR против xdg-open): в первых 512 байтах
// нет NUL. PDF начинается как текст, но это не текст. Не читается — false.
func IsTextFile(path string) bool {
	f, err := os.OpenFile(path, os.O_RDONLY|unix.O_NONBLOCK, 0) // канал не подвесит
	if err != nil {
		return false
	}
	defer f.Close()
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() {
		return false
	}
	buf := make([]byte, 512)
	n, _ := f.Read(buf)
	return bytes.IndexByte(buf[:n], 0) < 0 && !bytes.HasPrefix(buf[:n], []byte("%PDF-"))
}
