package main

import (
	"cmp"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"golang.org/x/text/unicode/norm"
)

// Все файлы базы — для ссылок (links.go): дерево знает только раскрытые папки.
// Читаются одни имена, в фоне. Изменилась папка — перечитывается она одна.
//
// Прочитанный список не меняется: новый приходит целиком (filesReadMsg).

// baseFiles — видимые файлы базы. Слои — тоже файлы.
type baseFiles struct {
	dirs  map[string][]string // папка → имена файлов в ней
	names map[string][]string // имя, как в ссылке (linkKey), → пути
	all   []linkFile          // по алфавиту
}

// linkFile — файл: путь и он же для поиска (linkKey) — имя и путь без «.md».
type linkFile struct{ path, name, full string }

// filesReadMsg — файлы базы прочитаны.
type filesReadMsg struct {
	base  string
	files *baseFiles
}

// filesChangedMsg — в папках базы что-то изменилось.
type filesChangedMsg treeChangedMsg

// filesLoad — чтение списка: одно за раз, изменения ждут.
type filesLoad struct {
	busy bool
	dirs map[string]bool // что перечитать потом
}

// readFiles — перечитать папки dirs, остальные взять из old (nil — прочитать всё).
// watch слушает папку раньше, чем она читается: изменение не пропадёт.
func readFiles(base string, old *baseFiles, dirs []string, watch *treeWatch) tea.Cmd {
	return func() tea.Msg {
		f := &baseFiles{dirs: map[string][]string{}, names: map[string][]string{}}
		if old == nil {
			dirs = []string{""}
		} else {
			for d, list := range old.dirs {
				f.dirs[d] = list
			}
		}
		var read func(dir string)
		read = func(dir string) {
			watch.add(dir)
			list, err := os.ReadDir(filepath.Join(base, dir))
			if err != nil {
				f.drop(dir)
				return
			}
			files, sub := []string{}, map[string]bool{}
			for _, d := range list {
				name := d.Name()
				switch {
				case strings.HasPrefix(name, "."):
				case d.IsDir():
					sub[filepath.Join(dir, name)] = true
				default:
					files = append(files, name)
				}
			}
			f.dirs[dir] = files
			for d := range f.dirs { // папки, которых здесь больше нет
				if d != "" && parentOf(d) == dir && !sub[d] {
					f.drop(d)
				}
			}
			for d := range sub {
				if _, known := f.dirs[d]; !known {
					read(d)
				}
			}
		}
		for _, d := range dirs {
			read(d)
		}
		for d, list := range f.dirs {
			for _, n := range list {
				p := filepath.Join(d, n)
				x := linkFile{p, linkKey(tabName(n)), linkKey(linkPath(p))}
				f.all = append(f.all, x)
				f.names[x.name] = append(f.names[x.name], p)
			}
		}
		slices.SortFunc(f.all, func(a, b linkFile) int { return cmp.Compare(a.path, b.path) })
		var keep []string
		for d := range f.dirs {
			keep = append(keep, d)
		}
		watch.set(keep)
		return filesReadMsg{base, f}
	}
}

// drop — папки dir больше нет, со всем, что внутри.
func (f *baseFiles) drop(dir string) {
	for d := range f.dirs {
		if under(d, dir) {
			delete(f.dirs, d)
		}
	}
}

// loadFiles — перечитать папки dirs (пусто — всё).
func (m model) loadFiles(dirs ...string) (model, tea.Cmd) {
	if m.fileLoad.busy {
		if m.fileLoad.dirs == nil {
			m.fileLoad.dirs = map[string]bool{}
		}
		for _, d := range dirs {
			m.fileLoad.dirs[d] = true
		}
		return m, nil
	}
	m.fileLoad = filesLoad{busy: true}
	return m, readFiles(m.base, m.files, dirs, m.filesWatch)
}

// filesRead — список прочитан: какие ссылки ведут в никуда, могло измениться.
func (m model) filesRead(msg filesReadMsg) (model, tea.Cmd) {
	if !m.open || msg.base != m.base {
		return m, nil
	}
	m.files, m.fileLoad.busy = msg.files, false
	m.tellMissing()
	if len(m.fileLoad.dirs) == 0 {
		return m, nil
	}
	var dirs []string
	for d := range m.fileLoad.dirs {
		dirs = append(dirs, d)
	}
	return m.loadFiles(dirs...)
}

// linkKey — имя для сравнения: без разницы в регистре и в записи букв («й» бывает
// одним знаком и двумя).
func linkKey(s string) string { return strings.ToLower(norm.NFC.String(strings.TrimSpace(s))) }

// linkPath — путь файла без «.md», как он пишется в ссылке.
func linkPath(p string) string { return path.Join(path.Dir(p), tabName(p)) }

// find — файл, на который указывает имя name в файле from: «Имя» или «Папка/Имя»
// (папки — от корня или хвост пути), «.md» можно не писать. Таких несколько —
// тот, что в папке from, потом тот, что ближе к корню. "" — нет.
func (f *baseFiles) find(name, from string) string {
	if f == nil || name == "" {
		return ""
	}
	want := linkKey(strings.Trim(name, "/"))
	short := strings.TrimSuffix(want, ".md")
	list := f.names[path.Base(short)]
	if len(list) == 0 && short != want {
		list = f.names[path.Base(want)]
	}
	best := ""
	for _, p := range list {
		if full := linkKey(linkPath(p)); full == short { // путь целиком
			if strings.Contains(short, "/") {
				return p
			}
		} else if strings.Contains(short, "/") && !strings.HasSuffix(full, "/"+short) {
			continue
		}
		if best == "" || nearer(p, best, parentOf(from)) < 0 {
			best = p
		}
	}
	return best
}

func nearer(a, b, dir string) int {
	return cmp.Or(btoi(parentOf(b) == dir)-btoi(parentOf(a) == dir), strings.Count(a, "/")-strings.Count(b, "/"), cmp.Compare(a, b))
}

// nameTo — как назвать файл p в ссылке: одним именем, а если таких несколько — с
// папкой.
func (f *baseFiles) nameTo(p string) string {
	if len(f.names[linkKey(tabName(p))]) > 1 && parentOf(p) != "" {
		return linkPath(p)
	}
	return tabName(p)
}

// search — до max файлов, подходящих к набранному query: сначала те, чьё имя с
// него начинается, потом — слово в имени, потом — где угодно в имени и в пути.
func (f *baseFiles) search(query, from string, max int) []string {
	if f == nil {
		return nil
	}
	type hit struct {
		linkFile
		rank int
	}
	var hits []hit
	q := linkKey(query)
	for _, x := range f.all {
		// Скобки, черта и решётка в ссылке — её знаки: такое имя в неё не вписать.
		if _, ok := typeOf(x.path); !ok || x.path == from || strings.ContainsAny(x.name, "[]|#") {
			continue
		}
		rank := 0
		switch i := strings.Index(x.name, q); {
		case i == 0:
		case i > 0 && wordStart(x.name, i):
			rank = 1
		case i > 0:
			rank = 2
		case strings.Contains(x.full, q):
			rank = 3
		default:
			continue
		}
		hits = append(hits, hit{x, rank})
	}
	slices.SortStableFunc(hits, func(a, b hit) int { return cmp.Or(a.rank-b.rank, cmp.Compare(a.name, b.name)) })
	var out []string
	for _, h := range hits[:min(len(hits), max)] {
		out = append(out, h.path)
	}
	return out
}

// wordStart — с байта i начинается слово.
func wordStart(s string, i int) bool {
	last := ' '
	for _, r := range s[:i] {
		last = r
	}
	return !unicode.IsLetter(last) && !unicode.IsDigit(last)
}
