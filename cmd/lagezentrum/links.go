package main

import (
	_ "embed"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"mos/internal/database"
)

// Ссылки между файлами: [[имя]], [[имя|подпись]], [[имя#заголовок]] — как в
// Obsidian. Какой файл значит имя — files.go. В тексте видна подпись или имя,
// подчёркнутые; файла нет — тусклее. Под курсором в write ссылка — просто текст.
//
//   - Клик открывает её в этой вкладке, с Ctrl — в новой; в read — ещё Enter и
//     Ctrl+Enter. Файла нет — в write он создаётся рядом с этим.
//   - Ctrl+Z, пока в открытом файле ничего не правили, возвращает туда, откуда
//     пришли; созданный так файл исчезает. Сколько переходов, столько и возвратов.
//     Файл выбрали в дереве — возвращаться из него уже некуда.
//   - Набрали [[ — список файлов; то же — l в меню форматирования.

//go:embed links.lua
var linksLua string

// OfferMax — сколько файлов в списке после [[.
const OfferMax = 50

// nvimLinksMsg — на что ссылаются на экране и рядом (format.lua).
type nvimLinksMsg []string

// nvimLinkMsg — открыть ссылку target в файле path: new — в новой вкладке.
type nvimLinkMsg struct {
	path, target string
	new          bool
}

// nvimBackMsg — Ctrl+Z, а с перехода step ничего не правили; typed — в файле что-то
// набирали.
type nvimBackMsg struct {
	step  int
	typed bool
}

// nvimOfferMsg — после [[ набрано имя.
type nvimOfferMsg string

// visit — переход по ссылке из файла from в to.
type visit struct {
	step     int
	from, to string
	tab      bool // открыта новая вкладка
	made     bool // файла не было
	edits    int  // to — таблица или доска: сколько у неё было правок
}

// tellMissing — сказать Neovim, какие ссылки на экране ведут в никуда.
func (m *model) tellMissing() {
	if m.files == nil || m.ed == nil || m.nvimDown {
		return
	}
	missing := []string{}
	for _, t := range m.links {
		if name, _ := cutLink(t); name != "" && m.files.find(name, m.file) == "" {
			missing = append(missing, t)
		}
	}
	if !slices.Equal(missing, m.missing) {
		m.missing = missing
		m.ed.lua("lagezentrum_missing(...)", missing)
	}
}

// cutLink — имя и заголовок из «имя#заголовок».
func cutLink(target string) (name, head string) {
	name, head, _ = strings.Cut(target, "#")
	return strings.TrimSpace(name), head
}

// offer — файлы к набранному имени.
func (m model) offer(name string) {
	if m.files == nil || m.ed == nil || !m.write() {
		return
	}
	list := [][]string{}
	for _, p := range m.files.search(name, m.file, OfferMax) {
		list = append(list, []string{m.files.nameTo(p), safeName(parentOf(p))})
	}
	m.ed.lua("lagezentrum_offer(...)", name, list)
}

// follow — открыть ссылку.
func (m model) follow(msg nvimLinkMsg) (model, tea.Cmd) {
	from := m.relFile(msg.path)
	if !m.open || from == "" || from != m.file || m.files == nil {
		return m, nil
	}
	return m.followFrom(from, from, msg.target, msg.new)
}

// followFrom — открыть ссылку target, которая стоит в файле from; возвращаться —
// в back.
func (m model) followFrom(from, back, target string, new bool) (model, tea.Cmd) {
	m.err = ""
	v := visit{from: back, to: from}
	name, head := cutLink(target)
	if name != "" {
		v.to = m.files.find(name, from)
	}
	if v.to == "" {
		return m.makeLinked(v, from, name, new)
	}
	if _, ok := typeOf(v.to); !ok {
		m.err = safeName(path.Base(v.to)) + ": can't open"
		return m, nil
	}
	if v.to == back && head == "" {
		return m, nil
	}
	return m.goTo(v, head, new)
}

// goTo — перейти: v.to — в этой вкладке или в новой, на заголовок head.
func (m model) goTo(v visit, head string, new bool) (model, tea.Cmd) {
	was, num, before := len(m.tabs), 0, []visit(nil)
	if i := m.curTab(); i >= 0 {
		num = m.nums[i]
		before = m.trails[num] // openFile забывает переходы вкладки
	}
	switch {
	case v.to == v.from:
	case new:
		m = m.openNew(v.to)
	default:
		m = m.openFile(v.to)
	}
	i := m.curTab()
	if m.err != "" || i < 0 || m.ed == nil { // вкладки кончились
		return m, nil
	}
	v.tab = len(m.tabs) > was
	if t := m.tables[v.to]; t != nil {
		v.edits = t.edits
	}
	if s := m.sheets[v.to]; s != nil {
		v.edits = s.Edits()
	}
	if b := m.boards[v.to]; b != nil {
		v.edits = b.edits
	}
	m.steps++
	v.step = m.steps
	if m.nums[i] != num {
		num = m.nums[i]
		before = m.trails[num]
	}
	m.trail(num, append(slices.Clone(before), v))
	m.ed.lua("lagezentrum_came(...)", v.step, head)
	m.focus = focusEditor
	return m, m.saveTree()
}

// trail — переходы вкладки с номером num, последний — в конце.
func (m *model) trail(num int, vs []visit) {
	if m.trails == nil {
		m.trails = map[int][]visit{}
	}
	if len(vs) == 0 {
		delete(m.trails, num)
		return
	}
	m.trails[num] = vs
}

// lastVisit — переход, которым открыт файл текущей вкладки; step 0 — его нет.
func (m model) lastVisit() visit {
	if i := m.curTab(); i >= 0 {
		if vs := m.trails[m.nums[i]]; len(vs) > 0 {
			return vs[len(vs)-1]
		}
	}
	return visit{}
}

// goBack — вернуться туда, откуда пришли по ссылке.
func (m model) goBack(msg nvimBackMsg) (model, tea.Cmd) {
	v := m.lastVisit()
	if v.step == 0 || v.step != msg.step || !m.open {
		return m, nil
	}
	m.err = ""
	i := m.curTab()
	num := m.nums[i]
	rest := m.trails[num][:len(m.trails[num])-1]
	if v.tab && m.pair().file == "" {
		m = m.closeTab(i)
	} else {
		m.trail(num, rest)
	}
	if v.from != v.to {
		m = m.openFile(v.from)
	}
	if slices.Contains(m.nums, num) { // openFile их забыл
		m.trail(num, rest)
	}
	m.ed.lua("lagezentrum_return(...)", v.step, m.lastVisit().step)
	m.focus = focusEditor
	cmds := []tea.Cmd{m.saveTree()}
	if v.made && !msg.typed {
		cmds = append(cmds, m.runOp(func(base string) (treeOpMsg, []step, [][2]string, []string) {
			done, err := journalUncreate(base, v.to)
			r, moves, gone := undone(done)
			r.err = err
			return r, nil, moves, gone
		}))
	}
	return m, tea.Batch(cmds...)
}

// tableBack — Ctrl+Z в таблице, открытой по ссылке, пока её не правили; ok —
// вернулись.
func (m model) tableBack(t *table) (model, tea.Cmd, bool) {
	v := m.lastVisit()
	if v.step == 0 || v.to != m.table() || v.edits != t.edits {
		return m, nil, false
	}
	m, cmd := m.goBack(nvimBackMsg{step: v.step})
	return m, cmd, true
}

// valueLink — первая ссылка в значении: «имя#заголовок»; "" — её нет.
func valueLink(v database.Value) string {
	for _, s := range v {
		if l := partLinks(s, 0); len(l) > 0 {
			end := l[0].from + strings.IndexAny(s[l[0].from:], "|]")
			return s[l[0].from:end]
		}
	}
	return ""
}

// openLink — открыть первую ссылку в значении name строки под курсором, в новой
// вкладке. Стоит она в файле строки, у записи — в самой базе.
func (m model) openLink(t *table, name string) (model, tea.Cmd) {
	r, ok := t.onScreen()
	target := valueLink(r.Values[name])
	if !ok || target == "" || m.files == nil || m.ed == nil || m.nvimDown {
		return m, nil
	}
	from := r.File
	if from == "" {
		from = m.table()
	}
	return m.followFrom(from, m.table(), target, true)
}

// makeLinked — файла по ссылке нет: создать. Место — папка файла from, где стоит
// ссылка, или та, что названа в ней.
func (m model) makeLinked(v visit, from, name string, new bool) (model, tea.Cmd) {
	if !m.write() {
		m.err = "no such note"
		return m, nil
	}
	dir := parentOf(from)
	if strings.HasSuffix(dir, LayersExt) { // ссылка в слое — не новый слой, а файл рядом с родителем
		dir = parentOf(dir)
	}
	root := strings.HasPrefix(name, "/")
	name = strings.Trim(name, "/")
	if d := parentOf(name); d != "" || root {
		dir = d
	}
	file := path.Base(name)
	if _, ok := typeOf(file); !ok {
		file += ".md"
	}
	v.to = filepath.Join(dir, file)
	switch err := checkName(file); {
	case err != nil:
		m.err = err.Error()
		return m, nil
	case m.files.dirs[dir] == nil:
		m.err = "no folder " + safeName(dir)
		return m, nil
	}
	v.made = true
	return m, m.runOp(func(base string) (treeOpMsg, []step, [][2]string, []string) {
		if err := createIn(base, v.to, false); err != nil {
			return treeOpMsg{err: err}, nil, nil, nil
		}
		return treeOpMsg{cursor: v.to, made: []string{v.to}, link: &v, newTab: new}, []step{{Op: opCreate, To: v.to}}, nil, nil
	})
}

// trailsFollow — файлы переехали или пропали: возвращаться — на новое место, в
// пропавший — некуда.
func (m model) trailsFollow(moves [][2]string, gone []string) {
	for num, vs := range m.trails {
		var out []visit
		for _, v := range vs {
			if slices.ContainsFunc(gone, func(g string) bool { return under(v.from, g) }) {
				continue
			}
			v.from, v.to = movedPath(v.from, moves), movedPath(v.to, moves)
			out = append(out, v)
		}
		m.trail(num, out)
	}
}

// linkPress — нажатие на ссылку. Откроет её отпущенная кнопка; потянули —
// выделение, как обычно. Второй щелчок двойного — уже по открытому файлу: он ни к
// чему.
type linkPress struct {
	on   bool
	ms   tea.Mouse
	last time.Time // когда ссылку открыли
	x, y int       // и где
}

// overLink — в клетке (row, col) колонки l ссылка: подчёркнуты только они.
func (m model) overLink(l layout, row, col int) bool {
	if m.scr == nil {
		return false
	}
	row, col = m.gridCell(l, row, col)
	s := m.scr.part(l)
	if row < 0 || row >= len(s.cells) || col < 0 || col >= len(s.cells[row]) {
		return false
	}
	return s.attrs[s.cells[row][col].hl].underline
}

// followClick — кнопку отпустили на ссылке: открыть. Какая она, знает Neovim.
func (m model) followClick(l layout) model {
	ms := m.link.ms
	m.link = linkPress{last: time.Now(), x: ms.X, y: ms.Y}
	new := ms.Mod.Contains(tea.ModCtrl)
	ms.Mod = 0
	m.ed.lua("lagezentrum_hold()")
	m.toNvimMouse(l, "left", "press", ms, ms.Y-1, ms.X-l.textX)
	m.ed.lua("lagezentrum_follow(...)", new)
	return m
}
