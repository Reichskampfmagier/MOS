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
	count map[string]int      // папка → сколько файлов в ней, со вложенными папками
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
		f := &baseFiles{dirs: map[string][]string{}, names: map[string][]string{}, count: map[string]int{}}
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
				f.put(filepath.Join(d, n))
			}
			for up := d; up != ""; up = parentOf(up) {
				f.count[up] += len(list)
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

// put — ещё один файл.
func (f *baseFiles) put(p string) {
	x := linkFile{p, linkKey(linkName(p)), linkKey(linkPath(p))}
	f.all = append(f.all, x)
	f.names[x.name] = append(f.names[x.name], p)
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
	var warm tea.Cmd
	if m.files == nil { // первый раз: прочитать и ссылки, чтобы перенос потом не ждал (linkfollow.go)
		base, notes := m.base, msg.files.linking()
		warm = func() tea.Msg { noteLinks.load(base, notes); return nil }
	}
	m.files, m.fileLoad.busy = msg.files, false
	m.graph.stale = true // и ссылки могли измениться
	m.tellMissing()
	if webs := m.readWebs(); webs != nil { // читает и все ссылки базы
		warm = webs
	}
	if len(m.fileLoad.dirs) == 0 {
		return m, warm
	}
	var dirs []string
	for d := range m.fileLoad.dirs {
		dirs = append(dirs, d)
	}
	m, cmd := m.loadFiles(dirs...)
	return m, tea.Batch(warm, cmd)
}

// linkKey — имя для сравнения: без разницы в регистре и в записи букв («й» бывает
// одним знаком и двумя).
func linkKey(s string) string { return strings.ToLower(norm.NFC.String(strings.TrimSpace(s))) }

// linkName — имя файла без «.md», как оно пишется в ссылке.
func linkName(p string) string {
	n := path.Base(p)
	if strings.HasSuffix(strings.ToLower(n), ".md") {
		n = n[:len(n)-len(".md")]
	}
	return n
}

// linkPath — то же с папками.
func linkPath(p string) string { return path.Join(path.Dir(p), linkName(p)) }

// find — файл, на который указывает имя name в файле from: «Имя» или «Папка/Имя»
// (папки — от корня или хвост пути; «/Имя» — ровно в корне), «.md» можно не писать. Таких несколько —
// тот, что в папке from, потом тот, что ближе к корню. "" — нет.
func (f *baseFiles) find(name, from string) string {
	if f == nil || name == "" {
		return ""
	}
	root := strings.HasPrefix(strings.TrimSpace(name), "/")
	want := linkKey(strings.Trim(strings.TrimSpace(name), "/"))
	short := strings.TrimSuffix(want, ".md")
	list := f.names[path.Base(short)]
	if len(list) == 0 && short != want {
		list = f.names[path.Base(want)]
	}
	best := ""
	for _, p := range list {
		if full := linkKey(linkPath(p)); full == short { // путь целиком
			if root || strings.Contains(short, "/") {
				return p
			}
		} else if root || strings.Contains(short, "/") && !strings.HasSuffix(full, "/"+short) {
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
// папкой, в корне — «/Имя».
func (f *baseFiles) nameTo(p string) string {
	switch {
	case len(f.names[linkKey(linkName(p))]) < 2:
		return linkName(p)
	case parentOf(p) == "":
		return "/" + linkName(p)
	}
	return linkPath(p)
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
