package main

import (
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"

	"github.com/neovim/go-client/nvim"

	"mos/internal/database"
)

// Ссылки идут за файлами: файл или папку переименовали или перенесли — каждая
// ссылка базы ведёт туда же, куда вела. Правило одно на все случаи: чем имя в
// ссылке было до переноса, тем оно и должно остаться; если теперь оно значит
// другое (или ничего), меняется имя. Подпись, заголовок и сама запись — как были.
// Отмена переноса — такой же перенос, только обратно.
//
// Ссылки бывают в тексте заметок, в свойствах всех файлов и в записях баз.
//
// Делает это сама операция дерева (doOp), как и с базами данных (follow.go).

// linkSpan — имя файла в ссылке: text[from:to].
type linkSpan struct {
	from, to int
	name     string
}

var (
	wikiRe  = regexp.MustCompile(`\[\[[^\[\]\n]+\]\]`)
	fenceRe = regexp.MustCompile("^(?:`{3,}[^`]*|~{3,}.*)$")
	leadRe  = regexp.MustCompile(`^[ \t>]*`)
	itemRe  = regexp.MustCompile(`^(?:[-*+]|\d{1,9}[.)])(?:[ \t]+|$)`)
)

// wikiLinks — ссылки заметки text с именем файла; что ссылка, а что код, — как в
// format.lua. Свойства в начале файла не в счёт.
func wikiLinks(text string) []linkSpan {
	if !strings.Contains(text, "[[") {
		return nil
	}
	var out []linkSpan
	start := propsEnd(text) // начало абзаца: код `…` за его край не выходит
	flush := func(end int) {
		if start < end {
			out = append(out, partLinks(text[start:end], start)...)
		}
		start = end
	}
	fence, quoted := "", false // внутри блока кода: чем он открыт и в цитате ли
	for at := start; at < len(text); {
		next := len(text)
		if i := strings.IndexByte(text[at:], '\n'); i >= 0 {
			next = at + i + 1
		}
		line := strings.TrimRight(text[at:next], " \t\r\n")
		lead := leadRe.FindString(line)
		body := line[len(lead):]
		if fence != "" && quoted && !strings.Contains(lead, ">") {
			fence = "" // цитата кончилась, и код в ней
		}
		if fence != "" {
			if len(body) >= len(fence) && strings.Trim(body, fence[:1]) == "" {
				fence = ""
			}
			start, at = next, next
			continue
		}
		item := body
		for {
			m := itemRe.FindString(item)
			if m == "" {
				break
			}
			item = item[len(m):]
		}
		switch {
		case fenceRe.MatchString(item):
			flush(at)
			fence = item[:len(item)-len(strings.TrimLeft(item, item[:1]))]
			quoted = strings.Contains(lead, ">")
			start = next
		case body == "" || body[0] == '#' || body[0] == '|': // заголовок и строка таблицы — сами по себе
			flush(at)
			flush(next)
		case item != body:
			flush(at)
		}
		at = next
	}
	flush(len(text))
	return out
}

// propsEnd — где кончаются свойства (--- … ---) в начале файла; их нет — 0.
func propsEnd(text string) int {
	at := 0
	for i, line := range strings.SplitAfter(text, "\n") {
		s := strings.TrimRight(line, " \t\r\n")
		if i == 0 && strings.TrimPrefix(s, "\ufeff") != "---" {
			return 0
		}
		at += len(line)
		if i > 0 && (s == "---" || s == "...") {
			return at
		}
	}
	return 0
}

// partLinks — ссылки абзаца s, который стоит в тексте с байта off.
func partLinks(s string, off int) []linkSpan {
	found := wikiRe.FindAllStringIndex(s, -1)
	if len(found) == 0 {
		return nil
	}
	var code [][2]int
	run := func(i int) int { return len(s[i:]) - len(strings.TrimLeft(s[i:], "`")) }
	for i := 0; i < len(s); {
		switch s[i] {
		case '\\':
			i += 2
		case '`':
			n, end := run(i), -1
			for j := i + n; j < len(s); {
				if s[j] != '`' {
					j++
				} else if k := run(j); k == n {
					end = j + n
					break
				} else {
					j += k
				}
			}
			if end < 0 {
				i += n
				continue
			}
			code = append(code, [2]int{i, end})
			i = end
		default:
			i++
		}
	}
	return spansOf(s, off, slices.DeleteFunc(found, func(f []int) bool {
		return slices.ContainsFunc(code, func(c [2]int) bool { return f[0] >= c[0] && f[0] < c[1] })
	}))
}

// nameLinks — ссылки карточки s: кода в ней не бывает, она показана буквально.
func nameLinks(s string) []linkSpan { return spansOf(s, 0, wikiRe.FindAllStringIndex(s, -1)) }

// spansOf — где в ссылках found текста s имена.
func spansOf(s string, off int, found [][]int) []linkSpan {
	var out []linkSpan
	for _, f := range found {
		name := s[f[0]+2 : f[1]-2]
		if i := strings.IndexByte(name, '|'); i >= 0 {
			name = strings.TrimSuffix(name[:i], `\`) // в таблице черта — «\|»
		}
		name, _, _ = strings.Cut(name, "#")
		from := off + f[0] + 2 + len(name) - len(strings.TrimLeft(name, " \t"))
		if name = strings.TrimSpace(name); name != "" {
			out = append(out, linkSpan{from, from + len(name), name})
		}
	}
	return out
}

// linksOf — имена во всех ссылках файла p с текстом text, каждое — раз: в тексте
// заметки, в карточках доски, в свойствах, у базы данных — в значениях.
func linksOf(p, text string) []string {
	if !strings.Contains(text, "[[") {
		return nil
	}
	var names []string
	add := func(list []linkSpan) {
		for _, l := range list {
			if !slices.Contains(names, l.name) {
				names = append(names, strings.Clone(l.name))
			}
		}
	}
	look := func(s string) string { add(partLinks(s, 0)); return s }
	if isDatabase(p) {
		if db, err := database.Parse(text); err == nil {
			db.Relink(look)
		}
		return names
	}
	if head := text[:propsEnd(text)]; strings.Contains(head, "[[") {
		database.Relink(head, look)
	}
	if hasText(p) {
		add(wikiLinks(text))
	}
	if isBoard(p) {
		if _, b, err := parseBoard(text); err == nil {
			b.Relink(func(s string) string { add(nameLinks(s)); return s })
		}
	}
	return names
}

// hasText — у файла p есть текст со ссылками: это заметка или журнал.
func hasText(p string) bool { return strings.HasSuffix(strings.ToLower(p), ".md") || isBericht(p) }

// linkCache — имена в ссылках каждого файла: чтобы найти, где ссылаются на файл,
// не перечитывая всю базу. Заметка узнаётся по самому файлу, а не по имени:
// переехала — читать её снова не нужно.
type linkCache struct {
	turn  sync.Mutex // читают по одному: второму достаётся прочитанное первым
	mu    sync.Mutex
	base  string // открытая база; после закрытия имён не остаётся
	notes map[noteID][]string
}

type noteID struct {
	dev, ino    uint64
	size, mtime int64
}

var noteLinks linkCache

// reset — открыта база base ("" — закрыта).
func (c *linkCache) reset(base string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.base, c.notes = base, nil
}

// load — имена в ссылках файлов files; нечитаемые пропускаются.
func (c *linkCache) load(base string, files []string) map[string][]string {
	c.turn.Lock()
	defer c.turn.Unlock()
	c.mu.Lock()
	old := c.notes
	c.mu.Unlock()
	out, notes := map[string][]string{}, map[noteID][]string{}
	var mu sync.Mutex
	eachFile(files, func(p string) {
		full := filepath.Join(base, p)
		st, err := os.Lstat(full)
		if err != nil || !st.Mode().IsRegular() {
			return
		}
		sys := st.Sys().(*syscall.Stat_t)
		id := noteID{uint64(sys.Dev), sys.Ino, st.Size(), st.ModTime().UnixNano()}
		names, ok := old[id]
		if !ok {
			data, err := os.ReadFile(full)
			if err != nil {
				return
			}
			names = linksOf(p, string(data))
		}
		mu.Lock()
		defer mu.Unlock()
		notes[id] = names
		if len(names) > 0 {
			out[p] = names
		}
	})
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.base == base {
		c.notes = notes
	}
	return out
}

// eachFile — do для каждого файла, по нескольку сразу.
func eachFile(files []string, do func(p string)) {
	next := make(chan string)
	var wg sync.WaitGroup
	for range min(noteReaders, len(files)) {
		wg.Go(func() {
			for p := range next {
				do(p)
			}
		})
	}
	for _, p := range files {
		next <- p
	}
	close(next)
	wg.Wait()
}

// linking — все файлы, где бывают ссылки.
func (f *baseFiles) linking() []string {
	var out []string
	for _, x := range f.all {
		if t, ok := typeOf(x.path); ok && t.kind != kindPass && t.kind != kindSheet {
			out = append(out, x.path)
		}
	}
	return out
}

// followLinks — файлы переехали (moves, уже на новом месте): исправить ссылки.
// Открытые в Neovim заметки берут новое с диска; те, где остались несохранённые
// правки, не трогаются. Ответ — где исправить не вышло.
func followLinks(base string, v *nvim.Nvim, moves [][2]string) error {
	if len(moves) == 0 {
		return nil
	}
	now := listFiles(base)
	back := make([][2]string, len(moves))
	for i, mv := range moves {
		back[i] = [2]string{mv[1], mv[0]}
	}
	was := &baseFiles{names: map[string][]string{}}
	touched := map[string]bool{} // имена, которые могли стать значить другое
	for _, x := range now.all {
		old := movedPath(x.path, back)
		was.put(old)
		if old != x.path {
			touched[x.name], touched[linkKey(linkName(old))] = true, true
		}
	}
	type fix struct {
		path string
		to   map[string]string // имя в ссылке → новое
	}
	var fixes []fix
	bad := notLinked{}
	for p, names := range noteLinks.load(base, now.linking()) {
		old := movedPath(p, back)
		f := fix{p, map[string]string{}}
		lost := false
		for _, n := range names {
			last := linkKey(path.Base(n))
			if old == p && !touched[last] && !touched[strings.TrimSuffix(last, ".md")] {
				continue
			}
			target := was.find(n, old)
			if target == "" {
				continue // и раньше вела в никуда
			}
			to, ok := now.rename(n, p, target, movedPath(target, moves))
			if !ok {
				lost, bad.name = true, linkName(movedPath(target, moves))
			} else if to != n {
				f.to[n] = to
			}
		}
		if lost {
			bad.notes++
		}
		if len(f.to) > 0 {
			fixes = append(fixes, f)
		}
	}
	if len(fixes) > 0 {
		busy := unsavedNotes(base, v)
		dbFiles.Lock() // свойства заметок меняет и таблица
		defer dbFiles.Unlock()
		byPath, paths := map[string]fix{}, []string{}
		for _, f := range fixes {
			byPath[f.path] = f
			paths = append(paths, f.path)
		}
		var mu sync.Mutex
		var names []string
		eachFile(paths, func(p string) {
			err := errUnsaved
			if !busy(movedPath(p, back)) { // буферы ещё зовутся по-старому (followLua)
				var text string
				if text, err = readIn(base, p); err == nil {
					if text, err = relink(p, text, byPath[p].to); err == nil {
						err = writeIn(base, p, text)
					}
				}
			}
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				bad.notes++
				return
			}
			names = append(names, bufNames(base, p)...)
		})
		if v != nil && len(names) > 0 {
			v.ExecLua("lagezentrum_reread(..., true)", nil, names) // init.lua
		}
	}
	if bad.notes > 0 {
		return bad
	}
	return nil
}

// relink — в файле p с текстом text имена в ссылках — новые (to: прежнее → новое).
func relink(p, text string, to map[string]string) (string, error) {
	value := func(s string) string { return renamed(s, partLinks(s, 0), to) }
	if isDatabase(p) {
		db, err := database.Parse(text)
		if err != nil || !db.Relink(value) {
			return text, err
		}
		return db.Format()
	}
	if isBoard(p) {
		head, b, err := parseBoard(text)
		if err != nil { // такой файл не трогается, и свойства тоже: о нём скажут
			return text, err
		}
		if b.Relink(func(s string) string { return renamed(s, nameLinks(s), to) }) {
			body, err := b.Format()
			if err != nil {
				return text, err
			}
			text = head + body
		}
	}
	if hasText(p) {
		text = renamed(text, wikiLinks(text), to)
	}
	return database.Relink(text, value)
}

// renamed — text, где в ссылках links имена — новые.
func renamed(text string, links []linkSpan, to map[string]string) string {
	var b strings.Builder
	at := 0
	for _, l := range links {
		if n, ok := to[l.name]; ok {
			b.WriteString(text[at:l.from])
			b.WriteString(n)
			at = l.to
		}
	}
	b.WriteString(text[at:])
	return b.String()
}

// rename — как теперь написать в файле from имя name, если оно значило файл old, а
// тот стал file; ok — false: так его не назвать.
func (f *baseFiles) rename(name, from, old, file string) (string, bool) {
	bare := path.Base(name)
	if ext := path.Ext(bare); strings.EqualFold(ext, ".md") {
		bare = strings.TrimSuffix(bare, ext)
	}
	// Имя буква в букву прежнее — оно меняется, даже когда разница лишь в регистре.
	if f.find(name, from) == file && (bare != linkName(old) || bare == linkName(file)) {
		return name, true
	}
	to := f.nameTo(file)
	if strings.Contains(name, "/") && !strings.Contains(to, "/") {
		to = linkPath(file)
	}
	if strings.HasSuffix(strings.ToLower(name), ".md") && strings.HasSuffix(strings.ToLower(file), ".md") {
		to += path.Ext(file)
	}
	return to, !strings.ContainsAny(to, "[]|#\r\n") && f.find(to, from) == file
}

// unsavedNotes — у каких файлов в Neovim остались правки, которых нет на диске.
func unsavedNotes(base string, v *nvim.Nvim) func(p string) bool {
	names := []string{}
	if v != nil {
		v.ExecLua(`
local out = {}
for _, b in ipairs(vim.api.nvim_list_bufs()) do
	if vim.api.nvim_buf_is_loaded(b) and (vim.bo[b].modified or vim.b[b].lagezentrum_conflict) then
		table.insert(out, vim.api.nvim_buf_get_name(b))
	end
end
return out`, &names)
	}
	return func(p string) bool {
		return len(names) > 0 && slices.ContainsFunc(bufNames(base, p), func(n string) bool { return slices.Contains(names, n) })
	}
}

// notLinked — в стольких заметках ссылки остались прежними; name — имя, которого в
// ссылку не записать.
type notLinked struct {
	notes int
	name  string
}

func (n notLinked) Error() string {
	s := countOf(n.notes, "note") + " not updated"
	if n.name != "" {
		s = "can't link to " + n.name + ": " + s
	}
	return s
}

// listFiles — файлы базы, прочитанные сейчас.
func listFiles(base string) *baseFiles {
	f := &baseFiles{names: map[string][]string{}}
	var walk func(dir string)
	walk = func(dir string) {
		list, _ := os.ReadDir(filepath.Join(base, dir))
		for _, d := range list {
			switch p := filepath.Join(dir, d.Name()); {
			case strings.HasPrefix(d.Name(), "."):
			case d.IsDir():
				walk(p)
			case d.Type()&(fs.ModeSocket|fs.ModeNamedPipe|fs.ModeDevice) == 0:
				f.put(p)
			}
		}
	}
	walk("")
	return f
}
