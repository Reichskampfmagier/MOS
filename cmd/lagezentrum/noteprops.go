package main

import (
	"fmt"
	"maps"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"mos/internal/database"
	"mos/internal/theme"
)

// Свойства — экран боковой панели (notepanel.go). Сверху — базовые: они о самом файле, их
// не правят и не выключают. Под линией — дополнительные, из начала файла:
//
//	   folder    Рыбалка / Осень
//	   changed   today 13:37
//	   …
//	─────────────────────────────
//	 ● автор     Марк
//	 ○ дата      28-12-2026
//	   + add
//
// Кружок — показано ли свойство над текстом (title.go). У каждого две настройки: общая,
// по имени, на всю базу, и своя у файла — она важнее. Оранжевый кружок — своя отличается от
// общей. Обе лежат в служебной папке базы (treeSaved), в файл не пишутся: V и Shift+V
// работают и в read.
//
// У доски текста нет, и показывать над ним нечего: кружков у её свойств не бывает.
//
// Правка — propedit.go.

// noteProp — дополнительное свойство файла.
type noteProp struct {
	name   string
	value  database.Value
	list   bool // записано списком, хотя значение может быть одно
	opaque bool // не понято (вложенное и тому подобное): не правится
}

// text — значение словами.
func (p noteProp) text() string {
	if p.opaque {
		return "…"
	}
	return safeName(factValue(p.value))
}

// kind — вид поля: по значению.
func (p noteProp) kind() database.Kind {
	switch {
	case p.list:
		return database.Multi
	case p.value.Empty():
		return database.Text
	}
	return database.Guess(p.value)
}

// ownProp — свойство журнала, у которого своё место: меню Ctrl+S (fileset.go).
func ownProp(file, name string) bool {
	return isBericht(file) && (name == propTime || name == propSep)
}

// setProps — свойства файла p — raw; ok — false: их не разобрать.
func (m model) setProps(p, raw string) (ok bool) {
	f := m.factsOf(p)
	f.raw, f.props, f.bad, f.known = raw, nil, false, true
	if raw == "" {
		return true
	}
	props := database.ReadProps("---\n" + raw + "\n---\n")
	if f.bad = props.Err() != nil; f.bad {
		return false
	}
	for _, n := range props.Names() {
		if !ownProp(p, n) {
			v, known := props.Get(n)
			f.props = append(f.props, noteProp{name: n, value: v, list: props.IsList(n), opaque: !known})
		}
	}
	return true
}

// ——— Показ над текстом ———

// propShown — показано ли свойство name над текстом файла p и показано ли оно обычно.
func (m model) propShown(p, name string) (here, all bool) {
	all = m.tree.shown[name]
	if own, ok := m.tree.own[p][name]; ok {
		return own, all
	}
	return all, all
}

// setOwn — своя настройка свойства name у файла p; такая же, как общая, не нужна.
func (m model) setOwn(p, name string, on bool) {
	delete(m.tree.own[p], name)
	if on != m.tree.shown[name] {
		if m.tree.own[p] == nil {
			m.tree.own[p] = map[string]bool{}
		}
		m.tree.own[p][name] = on
	}
	if len(m.tree.own[p]) == 0 {
		delete(m.tree.own, p)
	}
}

// toggleProp — V: показать или скрыть свойство name в этом файле, с all (Shift+V) — во
// всех; своя настройка файла при этом снимается.
func (m model) toggleProp(name string, all bool) (model, tea.Cmd) {
	here, common := m.propShown(m.doc(), name)
	if all {
		if delete(m.tree.shown, name); !common {
			m.tree.shown[name] = true
		}
		m.setOwn(m.doc(), name, !common)
	} else {
		m.setOwn(m.doc(), name, !here)
	}
	m.err = ""
	m.tellShown()
	return m, m.saveTree()
}

// followOwn — файлы переехали: своё у каждого — за ним. shown — что-то из показа свойств.
func (t *treeState) followOwn(moves [][2]string) (shown bool) {
	shown = followFiles(t.own, moves)
	followFiles(t.ownSets, moves) // fileset.go
	return shown
}

// followFiles — ключи files — пути: переехавшие меняются. Что было записано на новом
// месте раньше, осталось от стёртого файла.
func followFiles[T any](files map[string]T, moves [][2]string) (any bool) {
	was := maps.Clone(files)
	for p := range was {
		if slices.ContainsFunc(moves, func(mv [2]string) bool { return under(p, mv[0]) || under(p, mv[1]) }) {
			delete(files, p)
			any = true
		}
	}
	for p, x := range was {
		if i := slices.IndexFunc(moves, func(mv [2]string) bool { return under(p, mv[0]) }); i >= 0 {
			files[moves[i][1]+p[len(moves[i][0]):]] = x
		}
	}
	return any
}

// shownArgs — что показывать над текстом — для Neovim (title.lua): место под строки
// оставляет он, до первого кадра с файлом.
func (m model) shownArgs() map[string]any {
	roots := []string{strings.TrimSuffix(m.base, "/")} // без «/» в конце: его ставит title.lua
	if real, err := realBase(m.base); err == nil {     // база в архиве — ссылка, имена у Neovim — настоящие
		roots = append(roots, strings.TrimSuffix(real, "/"))
	}
	own := map[string]map[string]bool{} // копии: отправляет их другая горутина (nvim.go)
	for p, x := range m.tree.own {
		own[p] = maps.Clone(x)
	}
	return map[string]any{"roots": roots, "all": maps.Clone(m.tree.shown), "own": own}
}

// tellShown — настройки показа сменились.
func (m model) tellShown() {
	if m.ed != nil {
		m.ed.lua("lagezentrum_shown(...)", m.shownArgs())
	}
}

// shownFacts — свойства файла p, которые видно над текстом; пустых там нет.
func (m model) shownFacts(p string) []fact {
	var out []fact
	for _, x := range m.factsOf(p).props {
		if here, _ := m.propShown(p, x.name); here && (x.opaque || !x.value.Empty()) {
			out = append(out, fact{safeName(x.name) + ":", x.text()})
		}
	}
	return out
}

// PropW — уже столбец блока над текстом не бывает, если свойств несколько. То же число —
// в title.lua.
const PropW = 24

// propBlock — блок над текстом шириной w: влезло в строку — строкой, нет — столбцами.
// Сколько в нём строк, решает title.lua (blockRows), тем же счётом.
func propBlock(st theme.Styles, list []fact, w int) []string {
	cols := min(len(list), max((w+FactGap)/(PropW+FactGap), 1))
	if cols == 0 {
		return nil
	}
	if len(list) == cols && factsW(list, FactGap-1) <= w {
		return []string{propLine(st, list, w)}
	}
	cell := (w - (cols-1)*FactGap) / cols
	var out []string
	for i, f := range list {
		s := pad(ansi.Truncate(facts(st, []fact{f}, 0), cell, "…"), cell)
		if i%cols == 0 {
			out = append(out, s)
		} else {
			out[len(out)-1] += spaces(FactGap) + s
		}
	}
	return out
}

// ——— Строки ———

const (
	propKey   = "p:" // + имя: ключ строки свойства
	basicKey  = "f:"
	propAdd   = "+" // строка «+ add»
	propsHead = "line"
)

// basicProps — базовые: имя и значение.
func (m model) basicProps(p string) []fact {
	f := m.factsOf(p)
	count := func(n int) string {
		if n < 0 {
			return "–"
		}
		return fmt.Sprint(n)
	}
	dir, changed, created, out, in := "/", "–", "–", -1, -1
	if d := path.Dir(filepath.ToSlash(p)); d != "." {
		dir = safeName(strings.ReplaceAll(strings.TrimPrefix(d, MarkerDir+"/"), "/", " / "))
	}
	if w := f.links; w != nil {
		out, in = w.out, w.in
		if !w.changed.IsZero() {
			changed = factTime(w.changed, time.Now())
		}
		if !w.created.IsZero() {
			created = factTime(w.created, time.Now())
		}
	}
	list := []fact{{"folder", dir}, {"changed", changed}, {"created", created}, {"words", count(f.words)}, {"out", count(out)}, {"in", count(in)}}
	if isBoard(p) {
		list = slices.Delete(list, 3, 4)
	}
	return list
}

// propRows — строки экрана.
func (m model) propRows() []sideRow {
	var rows []sideRow
	for _, x := range m.basicProps(m.doc()) {
		rows = append(rows, sideRow{kind: rowOption, key: basicKey + x.name, text: x.name, value: x.value, dim: true})
	}
	f := m.factsOf(m.doc())
	add := m.write() && f.known && !f.bad
	if len(f.props) > 0 || add || f.bad {
		rows = append(rows, sideRow{kind: rowLine, key: propsHead})
	}
	if f.bad {
		return append(rows, sideRow{kind: rowOption, key: "bad", text: "not valid: fix in the text", dim: true})
	}
	for i, x := range f.props {
		rows = append(rows, sideRow{kind: rowView, key: propKey + x.name, name: x.name, item: i, dots: m.board() == "", text: safeName(x.name), value: x.text(), dim: x.opaque})
	}
	if add {
		r := sideRow{kind: rowAdd, key: propAdd, text: "+ add"}
		if p := m.panel.field; p != nil && p.step > propName && p.adds() {
			r.text = "+ " + safeName(p.name)
		}
		rows = append(rows, r)
	}
	return rows
}

// propNameW — ширина имён в панели шириной w.
func propNameW(rows []sideRow, w int) int {
	n := 0
	for _, r := range rows {
		if r.kind != rowLine && r.key != "bad" {
			n = max(n, ansi.StringWidth(r.text))
		}
	}
	return min(n, max(w*2/5, CardKeyMin))
}

// propValueX — с какого знака начинаются значения: курсор, кружок, имя.
func propValueX(rows []sideRow, w int) int { return 3 + propNameW(rows, w) + 2 }

// syncProps — экран высотой h: курсор виден, поле — на своей строке. Свойство пропало или
// править стало нельзя — поля больше нет.
func (m model) syncProps(h int) {
	s := &m.panel.props
	if f := m.panel.field; f != nil {
		if !m.write() || m.factsOf(m.doc()).bad || !f.adds() && m.propAt(f.at) < 0 {
			m.panel.field = nil
		} else if s.cur = propAdd; !f.adds() {
			s.cur = propKey + f.at
		}
	}
	rows := m.propRows()
	if !m.factsOf(m.doc()).known {
		s.top = 0
		return
	}
	if s.cur == "" || !m.propsOn() && strings.HasPrefix(s.cur, basicKey) { // курсор — на первом, что можно менять
		if i := slices.IndexFunc(rows, func(r sideRow) bool { return r.kind == rowView || r.kind == rowAdd }); i >= 0 {
			s.moveTo(rows, i)
		}
	}
	if s.ask && (!m.write() || rows[s.index(rows)].key != s.cur) {
		s.ask = false
	}
	s.fit(rows, h, false)
}

// propAt — номер свойства name у открытого файла; -1 — такого нет.
func (m model) propAt(name string) int {
	return slices.IndexFunc(m.factsOf(m.doc()).props, func(x noteProp) bool { return x.name == name })
}

// ——— Вид ———

// propsView — экран: h строк по w знаков; win — в окне (propwin.go): пока оно открыто,
// курсор только там.
func (m model) propsView(st theme.Styles, w, h int, win bool) []string {
	rows, s := m.propRows(), &m.panel.props
	cur := -1
	if m.propsOn() && win == m.panel.win && m.panel.field == nil {
		cur = s.index(rows)
	}
	var out []string
	for i := s.top; i < len(rows) && len(out) < h; i++ {
		out = append(out, m.propRow(st, rows[i], w, propNameW(rows, w), i == cur))
	}
	return out
}

func (m model) propRow(st theme.Styles, r sideRow, w, nw int, cursor bool) string {
	if r.kind == rowLine {
		return lipgloss.NewStyle().Foreground(st.Rule).Render(strings.Repeat("─", w))
	}
	bg, mark := lipgloss.NewStyle(), " "
	if cursor {
		bg, mark = m.cursorStyle(st), theme.GlyphCursor
	}
	fg := func(s lipgloss.Style) lipgloss.Style { // под курсором всё яркое
		if cursor {
			return bg
		}
		return bg.Foreground(s.GetForeground())
	}
	b, vs := bg.Render(mark), st.Row
	if r.dim {
		vs = st.Dim
	}
	if r.dots {
		c, glyph := m.propDot(r.name)
		b += bg.Foreground(st.Color(c)).Render(glyph) + bg.Render(" ")
	} else {
		b += bg.Render("  ")
	}
	switch {
	case r.kind == rowAdd || r.key == "bad":
		b += fg(st.Dim).Render(ansi.Truncate(r.text, w-4, "…"))
	case cursor && m.panel.props.ask:
		b += fg(st.Header).Render(ansi.Truncate(r.text, max(w-14, 1), "…")+" ") + st.Chip(theme.Alert, "delete?")
	default:
		key := ansi.Truncate(r.text, nw, "…")
		b += fg(st.Header).Render(key+spaces(nw-ansi.StringWidth(key)+2)) + fg(vs).Render(ansi.Truncate(r.value, max(w-nw-6, 0), "…"))
	}
	return b + bg.Render(spaces(max(w-lipgloss.Width(b), 0)))
}

// propDot — кружок свойства: цвет и глиф. Своя настройка отличается от общей — оранжевый.
func (m model) propDot(name string) (theme.State, string) {
	here, all := m.propShown(m.doc(), name)
	state := theme.Inactive
	if here {
		state = theme.Active
	}
	glyph := theme.Glyph(state)
	if here != all {
		state = theme.Paused
	}
	return state, glyph
}
