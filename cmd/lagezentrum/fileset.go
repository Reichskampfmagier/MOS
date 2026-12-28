package main

import (
	"cmp"
	"maps"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"mos/internal/board"
	"mos/internal/theme"
)

// Настройки файла — Ctrl+S в тексте журнала (bericht.go) и на доске (board.go), только в
// write. У журнала — в каком виде время и чем разделены блоки, у доски — какими появляются
// новые стрелки и карточки. Меню после выбора не закрывается: результат виден сразу.
//
//	┌─ bericht ─────────┐
//	│ time              │
//	│ › t ● time        │
//	│   n ○ date time   │
//	│   d ○ date        │
//	│ separator         │
//	│   g ○ gap         │
//	│   l ● line        │
//	└───────────────────┘
//
// То же — на экране settings боковой панели.
//
// Каждая настройка — общая, на все файлы этого типа, и своя у файла: она важнее. Enter или
// буква — своя, с Shift — общая. Как у показа свойств (noteprops.go), своя, которая
// отличается от общей, — оранжевая.
//
// Общие лежат в служебной папке базы (treeSaved), свои у досок — там же, у журнала — в
// свойствах самого файла: меняет их Neovim (bericht.lua), история отмены общая с текстом.
// Настройки меняют только вид: в тексте журнала всегда полные дата и время.

// Вид времени и разделители — как пишутся в файле.
const (
	stampTime     = "time"
	stampDateTime = "date time"
	stampDate     = "date"

	sepGap  = "gap"
	sepLine = "line"
)

// Настройки — они же разделы меню; у журнала — и имена свойств.
const (
	propTime = "time"
	propSep  = "separator"

	setShape = "shape"
	setEnds  = "ends"
	setText  = "text"
)

// setItem — вариант: буква, настройка и значение.
type setItem struct{ key, prop, name string }

// setItems — настройки каждого типа файлов.
var setItems = map[kind][]setItem{
	kindText: {
		{"t", propTime, stampTime}, {"n", propTime, stampDateTime}, {"d", propTime, stampDate},
		{"g", propSep, sepGap}, {"l", propSep, sepLine},
	},
	kindBoard: {
		{"c", setShape, string(board.Curve)}, {"s", setShape, string(board.Straight)}, {"e", setShape, string(board.Elbow)},
		{"o", setEnds, string(board.One)}, {"b", setEnds, string(board.Both)}, {"n", setEnds, string(board.None)},
		{"l", setText, string(board.TextLeft)}, {"m", setText, string(board.TextCenter)},
	},
}

// setFirst — общие, пока их не меняли.
var setFirst = map[string]string{
	propTime: stampTime, propSep: sepLine,
	setShape: string(board.Curve), setEnds: string(board.One), setText: string(board.TextLeft),
}

// setsOf — настройки файла p; nil — у него их нет.
func setsOf(p string) []setItem {
	t, _ := typeOf(p)
	return setItems[t.kind]
}

// goodSet — такая настройка с таким значением бывает.
func goodSet(prop, name string) bool {
	for _, items := range setItems {
		for _, it := range items {
			if it.prop == prop && it.name == name {
				return true
			}
		}
	}
	return false
}

// berichtFile — свои настройки журнала; "" — своей нет.
type berichtFile struct{ time, sep string }

func (b *berichtFile) at(prop string) *string {
	if prop == propTime {
		return &b.time
	}
	return &b.sep
}

// nvimPropsMsg — свои настройки журнала path, как они в тексте.
type nvimPropsMsg struct{ path, time, sep string }

// berichtProps — настройки пришли: файл открыли или их сменили.
func (m model) berichtProps(msg nvimPropsMsg) model {
	m.berichts[m.relFile(msg.path)] = &berichtFile{msg.time, msg.sep}
	return m
}

// setOf — настройка prop файла p и какая она у всех.
func (m model) setOf(p, prop string) (here, all string) {
	all = cmp.Or(m.tree.sets[prop], setFirst[prop])
	return cmp.Or(m.ownSet(p, prop), all), all
}

// ownSet — своя настройка файла p; "" — её нет.
func (m model) ownSet(p, prop string) string {
	if b := m.berichts[p]; b != nil {
		return *b.at(prop)
	}
	return m.tree.ownSets[p][prop]
}

// putSet — своя настройка файла p станет name, "" — её не будет. Журнал — тот, что сейчас
// у Neovim.
func (m *model) putSet(p, prop, name string) {
	if m.ownSet(p, prop) == name {
		return
	}
	if isBericht(p) {
		if !m.ed.lua("lagezentrum_prop(...)", prop, name) {
			m.err = "nvim: " + errLost.Error()
		} else if b := m.berichts[p]; b != nil {
			*b.at(prop) = name // Neovim скажет то же; следующий выбор может быть раньше
		}
		return
	}
	own := maps.Clone(m.tree.ownSets[p])
	if own == nil {
		own = map[string]string{}
	}
	if own[prop] = name; name == "" {
		delete(own, prop)
	}
	if m.tree.ownSets[p] = own; len(own) == 0 {
		delete(m.tree.ownSets, p)
	}
}

// pickSet — выбрать it у открытого файла, с all — у всех: своя у него тогда снимается.
// Выбрали общую или ещё раз свою — своей больше нет.
func (m model) pickSet(it setItem, all bool) (model, tea.Cmd) {
	p := m.doc()
	if !m.canSet() {
		return m, nil
	}
	m.err = ""
	here, common := m.setOf(p, it.prop)
	own := it.name
	if all {
		if m.tree.sets[it.prop] = it.name; it.name == setFirst[it.prop] {
			delete(m.tree.sets, it.prop)
		}
		own = ""
	} else if it.name == here || it.name == common {
		own = ""
	}
	m.putSet(p, it.prop, own)
	return m, m.saveTree()
}

// setMark — чем отмечен вариант it: выбран ли он и не в своей ли настройке дело.
func (m model) setMark(it setItem) (on, own bool) {
	here, all := m.setOf(m.doc(), it.prop)
	return it.name == here, here != all && (it.name == here || it.name == all)
}

// followSets — файлы переехали: свои настройки — за ними.
func (t *treeState) followSets(moved func(string) string) {
	for p, x := range maps.Clone(t.ownSets) {
		if to := moved(p); to != p {
			delete(t.ownSets, p)
			t.ownSets[to] = x
		}
	}
}

// ——— Меню ———

// setMenu — открытое меню настроек: пункт под курсором, чей это файл и где меню на доске —
// от угла редактора.
type setMenu struct {
	sel  int
	path string
	x, y int
}

// canSet — настройки открытого файла можно менять.
func (m model) canSet() bool {
	if len(setsOf(m.doc())) == 0 || !m.open || !m.write() || m.layout().small {
		return false
	}
	if b := m.shownBoard(); m.board() != "" {
		return b != nil && b.ready && b.err == ""
	}
	return !m.drawn() && !m.inConflict() && m.ed != nil && !m.nvimDown
}

// canSetMenu — и меню есть где открыть: курсор в файле.
func (m model) canSetMenu() bool {
	return m.canSet() && m.focus == focusEditor && (m.board() != "" || m.canInsert())
}

// openSetMenu — Ctrl+S; ok — false: клавиша не наша.
func (m model) openSetMenu(msg tea.KeyPressMsg, k string) (_ model, ok bool) {
	if k != "ctrl+s" || msg.IsRepeat || m.help || m.notes.waiting > 0 || !m.canSetMenu() {
		return m, false
	}
	p := m.doc()
	menu := &setMenu{path: p}
	for i, it := range setsOf(p) { // курсор — на том, что выбрано
		if on, _ := m.setMark(it); on {
			menu.sel = i
			break
		}
	}
	if b := m.shownBoard(); b != nil { // под мышью
		if f, ok := m.boardFrameNow(); ok {
			_, a := m.boardSeen()
			at := b.mouseOn(f)
			menu.x, menu.y = a.x-m.layout().editX+int(at.X)/max(m.cw, 1), int(at.Y)/max(m.ch, 1)+1
		}
		b.menu = nil
	} else {
		m.noteFinish() // набранное в ячейке таблицы остаётся
	}
	if m.scr != nil {
		m.scr.clearMessages()
	}
	m.bset, m.err = menu, ""
	return m, true
}

// checkSetMenu — настраивать стало нечего: другой файл, зона, режим.
func (m model) checkSetMenu() model {
	if m.bset != nil && (!m.canSetMenu() || m.doc() != m.bset.path || m.prefs.open || m.menu) {
		m.bset = nil
	}
	return m
}

// setMenuKey — клавиша, пока меню открыто.
func (m model) setMenuKey(msg tea.KeyPressMsg, k string) (model, tea.Cmd) {
	if m.help { // меню под помощью не видно: клавиши — не ему
		if k == "esc" || k == "backspace" {
			m.help = false
		}
		return m, nil
	}
	items := setsOf(m.doc())
	n := len(items)
	switch k {
	case "ctrl+s":
		if !msg.IsRepeat {
			m.bset = nil
		}
	case "esc", "backspace":
		m.bset = nil
	case "up":
		m.bset.sel = (m.bset.sel + n - 1) % n
	case "down":
		m.bset.sel = (m.bset.sel + 1) % n
	case "ctrl+z", "ctrl+shift+z":
		return m.undoSet(k), nil
	default:
		if i, all, ok := setKey(items, m.bset.sel, k); ok && !msg.IsRepeat { // держат: туда и обратно — не то
			m.bset.sel = i
			return m.pickSet(items[i], all)
		}
	}
	return m, nil
}

// undoSet — отменить или вернуть: у журнала история общая с текстом, у доски настройки —
// не в файле.
func (m model) undoSet(k string) model {
	if m.board() == "" && m.canSet() {
		m.ed.input(map[string]string{"ctrl+z": "<C-z>", "ctrl+shift+z": "<C-S-Z>"}[k])
	}
	return m
}

// setKey — какой вариант выбирает клавиша k, когда курсор на sel, и у всех ли файлов.
func setKey(items []setItem, sel int, k string) (i int, all, ok bool) {
	key, all := strings.CutPrefix(k, "shift+")
	if key == "enter" || key == "f" {
		return sel, all, true
	}
	for i, it := range items {
		if it.key == key {
			return i, all, true
		}
	}
	return 0, false, false
}

var setHints = []theme.KeyHint{{Key: "enter/f", Do: "set here"}, {Key: "shift+enter", Do: "set everywhere"}}

func (m model) setMenuHints() []theme.KeyHint {
	h := append([]theme.KeyHint{{Key: "↑↓", Do: "move"}}, setHints...)
	if m.board() == "" {
		h = append(h, theme.KeyHint{Key: "ctrl+z", Do: "undo"})
	}
	return append(h, theme.KeyHint{Key: "esc", Do: "close"})
}

// setLine — вариант it в меню и на экране settings.
func (m model) setLine(it setItem) winItem {
	on, own := m.setMark(it)
	return winItem{key: it.key, name: it.name, on: on, own: own}
}

// setBox — меню, его место от угла редактора и какой пункт в каждой его строке
// (-1 — название раздела).
func (m model) setBox(st theme.Styles, l layout) (box []string, x, y int, picks []int) {
	var items []winItem
	prop, sel := "", 0
	for i, it := range setsOf(m.doc()) {
		if it.prop != prop {
			prop = it.prop
			items, picks = append(items, winItem{name: prop, head: true}), append(picks, -1)
		}
		if i == m.bset.sel {
			sel = len(items)
		}
		items, picks = append(items, m.setLine(it)), append(picks, i)
	}
	name := "bericht"
	if m.board() != "" {
		name = "board"
	}
	box = winBox(st, name, items, sel)
	w, h := lipgloss.Width(box[0]), len(box)
	if m.board() != "" {
		return box, max(min(m.bset.x, l.editW-w), 0), max(min(m.bset.y, l.h-h), 0), picks
	}
	x, y = m.caretPlace(l, w, h)
	return box, x, y, picks
}

// setClick — щелчок: пункт выбирает, мимо меню — закрывает его.
func (m model) setClick(ms tea.Mouse) (model, tea.Cmd) {
	if m.help {
		return m, nil
	}
	l := m.layout()
	box, x, y, picks := m.setBox(m.st, l)
	mx, my := ms.X-l.editX-x, ms.Y-1-y
	if mx < 0 || mx >= lipgloss.Width(box[0]) || my < 0 || my >= len(box) {
		m.bset = nil
		return m, nil
	}
	if my >= 1 && my <= len(picks) && picks[my-1] >= 0 && ms.Button == tea.MouseLeft {
		m.bset.sel = picks[my-1]
		return m.pickSet(setsOf(m.doc())[m.bset.sel], false)
	}
	return m, nil
}

// ——— Экран settings боковой панели (notepanel.go) ———

// setRows — те же настройки списком: названия разделов — как линии, курсор на них не
// встаёт.
func (m model) setRows() []sideRow {
	var rows []sideRow
	prop := ""
	for i, it := range setsOf(m.doc()) {
		if it.prop != prop {
			prop = it.prop
			rows = append(rows, sideRow{kind: rowLine, key: prop, text: prop})
		}
		rows = append(rows, sideRow{kind: rowOption, key: it.prop + ":" + it.name, item: i})
	}
	return rows
}

func (m model) syncSets(h int) {
	s := &m.panel.sets
	if s.fit(m.setRows(), h, false); s.at == 1 { // над первой — название её раздела
		s.top = 0
	}
}

func (m model) setsKey(msg tea.KeyPressMsg, k string, h int) (model, tea.Cmd) {
	s, rows, items := &m.panel.sets, m.setRows(), setsOf(m.doc())
	i := s.index(rows)
	if s.walk(rows, i, k, max(h-1, 1)) {
		return m, nil
	}
	if k == "ctrl+z" || k == "ctrl+shift+z" {
		return m.undoSet(k), nil
	}
	if n, all, ok := setKey(items, rows[i].item, k); ok && !msg.IsRepeat && m.canSet() {
		s.moveTo(rows, slices.IndexFunc(rows, func(r sideRow) bool { return r.kind == rowOption && r.item == n }))
		return m.pickSet(items[n], all)
	}
	return m, nil
}

// setsClick — щелчок по строке i экрана.
func (m model) setsClick(i int) (model, tea.Cmd) {
	rows := m.setRows()
	if i >= len(rows) || rows[i].kind != rowOption {
		return m, nil
	}
	m.panel.sets.moveTo(rows, i)
	return m.pickSet(setsOf(m.doc())[rows[i].item], false)
}

func (m model) setsHints() []theme.KeyHint {
	h := []theme.KeyHint{{Key: "↑↓", Do: "move"}}
	if m.canSet() {
		h = append(h, setHints...)
	}
	return h
}

// setsView — экран: h строк по w знаков.
func (m model) setsView(st theme.Styles, w, h int) []string {
	rows, items, s := m.setRows(), setsOf(m.doc()), &m.panel.sets
	cur := -1
	if name, _, _ := m.panelNow(); m.focus == focusSide && name == screenSets {
		cur = s.index(rows)
	}
	var out []string
	for i := s.top; i < len(rows) && len(out) < h; i++ {
		line := winItem{name: rows[i].text, head: true}
		if rows[i].kind == rowOption {
			line = m.setLine(items[rows[i].item])
		}
		row := ansi.Truncate(winLine(st, line, i == cur), w, "…")
		if i == cur {
			row += lipgloss.NewStyle().Background(st.Tint[theme.Inactive]).Render(spaces(w - lipgloss.Width(row)))
		}
		out = append(out, row)
	}
	return out
}

// ——— Вид времени ———

// stampLook — время у колонки текста: ширина и вид; w 0 — в ней не журнал.
type stampLook struct {
	w      int
	format string
}

// lookOf — каким время хочет быть у файла p.
func (m model) lookOf(p string) stampLook {
	if !isBericht(p) {
		return stampLook{}
	}
	format, _ := m.setOf(p, propTime)
	return stampLook{map[string]int{stampTime: 5, stampDateTime: 16, stampDate: 10}[format], format}
}

// sepOf — чем разделены блоки в колонке k.
func (m model) sepOf(k int) string {
	p := m.file
	if m.split {
		p = m.halfFile(k)
	}
	sep, _ := m.setOf(p, propSep)
	return sep
}

// narrow — в тесноте: у даты со временем — только время, у даты — без года.
func (s stampLook) narrow() stampLook {
	s.w = min(s.w, StampW)
	return s
}

// fit — s там, где тексту и времени вместе достаётся room знаков.
func (s stampLook) fit(room int) stampLook {
	if room-s.tight() < StampWideMin {
		return s.narrow()
	}
	return s
}

// lead — место слева от текста с обычными зазорами, tight — в тесноте.
func (s stampLook) lead() int  { return 1 + s.w + StampGap }
func (s stampLook) tight() int { return s.w + 2 }

// text — время stamp («2026-12-26 10:42» или noStamp) шириной s.w.
func (s stampLook) text(stamp string) string {
	if len(stamp) == 16 {
		switch {
		case s.format == stampDate && s.w < 10:
			return stamp[5:10]
		case s.format == stampDate:
			return stamp[:10]
		case s.w < 16:
			return stamp[11:]
		}
		return stamp
	}
	return pad("", s.w-len(stamp)) + stamp
}
