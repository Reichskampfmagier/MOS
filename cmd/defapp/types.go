package main

// Перевод между тем, что видно на экране (расширение, «https», «browser»), и
// ключами файла — MIME-типами.

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// schemePrefix — тип «ссылки такого вида»: x-scheme-handler/https.
const schemePrefix = "x-scheme-handler/"

// browserKeys — что ставит слово «browser»: ссылки и страницы сразу.
var browserKeys = []string{schemePrefix + "http", schemePrefix + "https", "text/html"}

var (
	mimeRe   = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9!$&^_.+-]*/[a-zA-Z0-9][a-zA-Z0-9!$&^_.+-]*$`)
	schemeRe = regexp.MustCompile(`^[a-z][a-z0-9+.-]*$`)
)

// mimeMap — системные таблицы типов: mime/globs2 (основная, с весами) и
// mime/types в папках данных, /etc/mime.types. Ввод (расширение → MIME)
// берётся из globs2; показ (MIME → расширение) — из mime.types: порядок его
// расширений общепринятый (image/jpeg: jpg, jpeg, jpe, jfif), а в globs2
// порядок алфавитный — первое там расширение бывает случайным (jfif). Чего в
// mime.types нет — первое из globs2.
type mimeMap struct {
	extToMime map[string]string
	mimeToExt map[string]string
	known     map[string]string // все известные типы: строчными → как в таблице
}

// loadMimeMap читает таблицы: dirs — папки данных по важности, types —
// файл mime.types.
func loadMimeMap(dirs []string, types string) mimeMap {
	mm := mimeMap{extToMime: map[string]string{}, mimeToExt: map[string]string{}, known: map[string]string{}}
	know := func(mime string) {
		if k := strings.ToLower(mime); mm.known[k] == "" {
			mm.known[k] = mime
		}
	}
	weight := map[string]int{}     // расширение → вес из globs2
	globExt := map[string]string{} // mime → первое расширение из globs2 (для показа)
	for _, dir := range dirs {
		// globs2: «вес:mime:*.ext» и, бывает, «:cs» в конце — регистр важен
		// (*.C — C++, *.c — C). За такой строкой идёт та же без пометки, для
		// старых программ: она не нужна.
		exact := ""
		for line := range lines(filepath.Join(dir, "mime/globs2")) {
			parts := strings.Split(line, ":")
			if len(parts) < 3 || parts[1] == "" {
				continue
			}
			w, err := strconv.Atoi(parts[0])
			if err != nil {
				continue
			}
			know(parts[1])
			ext, ok := strings.CutPrefix(parts[2], "*.")
			if !ok || ext == "" || strings.ContainsAny(ext, "*?[\\") {
				continue
			}
			glob := parts[1] + ":" + ext
			if len(parts) > 3 && parts[3] == "cs" {
				exact = glob
			} else if glob == exact {
				continue
			} else {
				ext = strings.ToLower(ext)
			}
			if old, ok := weight[ext]; !ok || w > old {
				weight[ext] = w
				mm.extToMime[ext] = parts[1]
			}
			if _, ok := globExt[parts[1]]; !ok {
				globExt[parts[1]] = ext // запас для показа, если mime.types молчит
			}
		}
		// types: все типы, в том числе без расширений (inode/directory).
		for line := range lines(filepath.Join(dir, "mime/types")) {
			if mimeRe.MatchString(line) {
				know(line)
			}
		}
	}
	// mime.types: «mime ext1 ext2 …» — первое расширение и есть
	// общепринятое; остальное — запас для extToMime, чего в globs2 нет.
	for line := range lines(types) {
		f := strings.Fields(line)
		if len(f) == 0 || !mimeRe.MatchString(f[0]) {
			continue
		}
		know(f[0])
		first := ""
		for _, e := range f[1:] {
			if e = strings.ToLower(strings.TrimPrefix(e, ".")); e == "" {
				continue
			}
			if _, ok := mm.extToMime[e]; !ok {
				mm.extToMime[e] = f[0]
			}
			if first == "" {
				first = e
			}
		}
		if first != "" {
			mm.mimeToExt[f[0]] = first
		}
	}
	for mime, ext := range globExt { // чего в mime.types нет — показываем первым из globs2
		if _, ok := mm.mimeToExt[mime]; !ok {
			mm.mimeToExt[mime] = ext
		}
	}
	return mm
}

// lines — строки файла; файла нет — ни одной.
func lines(path string) func(yield func(string) bool) {
	data, _ := os.ReadFile(path)
	return strings.SplitSeq(string(data), "\n")
}

// addKnown добавляет типы, которые называют своими приложения.
func (mm mimeMap) addKnown(apps []appInfo) {
	for _, a := range apps {
		for _, t := range a.mimes {
			if k := strings.ToLower(t); mm.known[k] == "" && mimeRe.MatchString(t) {
				mm.known[k] = t
			}
		}
	}
}

// toType — как показывать ключ из файла: если для этого MIME в таблицах
// есть расширение — показываем его, иначе сам ключ (x-scheme-handler/…).
func (mm mimeMap) toType(key string) string {
	if e, ok := mm.mimeToExt[key]; ok {
		return e
	}
	return key
}

// toMime — ключи для введённого в поле добавления; nil — такого типа нет, и
// связь с ним ничего бы не делала. Понимает «browser», расширение (с точкой
// и без), MIME-тип и вид ссылок: «https», «mailto:», «tg://».
func (mm mimeMap) toMime(s string) []string {
	s = strings.TrimSpace(s)
	low := strings.ToLower(s)
	switch low {
	case "browser":
		return browserKeys
	case "http", "https", "mailto":
		return []string{schemePrefix + low}
	}
	if scheme, ok := strings.CutSuffix(strings.TrimSuffix(low, "//"), ":"); ok {
		low = schemePrefix + scheme
	}
	if scheme, ok := strings.CutPrefix(low, schemePrefix); ok {
		if schemeRe.MatchString(scheme) {
			return []string{low}
		}
		return nil
	}
	if strings.Contains(low, "/") {
		if m := mm.known[low]; m != "" {
			return []string{m}
		}
		return nil
	}
	for _, ext := range []string{strings.TrimPrefix(s, "."), strings.TrimPrefix(low, ".")} {
		if m := mm.extToMime[ext]; m != "" { // сначала как ввели: «C» и «c» — разные
			return []string{m}
		}
	}
	if m := mm.known[schemePrefix+low]; m != "" { // ссылки, которые открывает какое-то приложение
		return []string{m}
	}
	return nil
}
