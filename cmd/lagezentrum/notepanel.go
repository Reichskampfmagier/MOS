package main

import (
	"slices"
	"time"

	tea "charm.land/bubbletea/v2"

	"mos/internal/theme"
)

// Боковая панель заметки, журнала, суперфайла и доски: справа от текста, из двух частей.
//
//	┬─ graph  properties ─┐
//	│ локальный граф      │  верх: graph, properties, settings
//	├─ outline  properties┤
//	│ оглавление          │  низ: outline, properties, settings
//	┴─────────────────────┘
//
// settings есть только у файлов со своими настройками: у журнала и доски (fileset.go).
//
// Экраны частей переключаются отдельно. Одно и то же и там и там — одна панель на всю
// высоту: названия верха остаются в верхней линии, низа — в нижней. В слишком низком
// окне видна одна часть, и названия стоят так же.
//
// Какие экраны выбраны и где линия между ними — в настройках, одно на все файлы; видна
// ли панель — отдельно у каждого типа (menu.go). Сами экраны: neargraph.go, outline.go, noteprops.go.

// Экраны.
const (
	screenGraph   = "graph"
	screenOutline = "outline"
	screenProps   = "properties"
	screenSets    = "settings"
)

const (
	NoteRoom = 60 // тексту рядом с панелью осталось бы меньше — она поверх
	HalfMin  = 5  // ниже часть не бывает: видна одна
	halfFull = 1000
	LowerMin = 3 // низу по умолчанию остаётся не меньше одной LowerMin-й высоты
)

// notePanel — панель: где курсор и что на её экранах. Одна на все файлы: открыли
// другой — списки сначала.
type notePanel struct {
	win     bool // открыто окно свойств (propwin.go)
	low     bool // курсор — в нижней части; у объединённой — где он был до неё
	drag    bool // линию между частями тянут
	path    string
	near    string // выбранный сосед на графе (neargraph.go)
	outline sideState
	props   sideState
	sets    sideState  // fileset.go
	field   *propField // открытое поле (propedit.go)
	click   time.Time  // последний щелчок по свойству: второй сразу за ним — правка
}

// panelPlace — где части: первая строка каждой (с 0) и сколько их; 0 — не видна.
// line — строка линии между ними, -1 — её нет: панель одна (one).
type panelPlace struct {
	y, h [2]int
	line int
	one  bool
}

// panelFile — у файла p бывает эта панель.
func panelFile(p string) bool {
	t, ok := typeOf(p)
	return ok && (t.kind == kindNote || t.kind == kindText || t.kind == kindSuper || t.kind == kindBoard)
}

// panelOwn — открыт файл с этой панелью: Alt+V прячет её, а не панель таблиц.
func (m model) panelOwn() bool {
	return m.open && m.table() == "" && !m.graphOn() && panelFile(m.doc())
}

// panelOn — она на месте. В двойной вкладке её нет; вкладка снова обычная — панель такая
// же, какой была.
func (m model) panelOn() bool { return m.panelOwn() && !m.split && m.pair().file == "" }

// panelNames — экраны части. В архиве графа нет: на его файлы никто не ссылается. У доски
// нет оглавления.
func (m model) panelNames(low bool) []string {
	var names []string
	switch {
	case low && m.board() == "":
		names = append(names, screenOutline)
	case !low && !m.archived():
		names = append(names, screenGraph)
	}
	names = append(names, screenProps)
	if len(setsOf(m.doc())) > 0 {
		names = append(names, screenSets)
	}
	return names
}

// panelScreen — выбранный экран части; выбранного нет — первый.
func (m model) panelScreen(low bool) string {
	names, want := m.panelNames(low), m.set.Upper
	if low {
		want = m.set.Lower
	}
	if slices.Contains(names, want) {
		return want
	}
	return names[0]
}

// panelMerged — и там и там одно: свойства или настройки.
func (m model) panelMerged() bool { return m.panelScreen(false) == m.panelScreen(true) }

// panelPlace — части панели высотой h.
func (m model) panelPlace(h int) panelPlace {
	p := panelPlace{line: -1, one: true}
	switch {
	case m.panelMerged():
		p.h[0] = h
	case h < 2*HalfMin+1:
		p.h[btoi(m.panel.low)] = h
	default:
		p.one = false
		if p.line = ((h-1)*m.set.PanelLine + halfFull/2) / halfFull; m.set.PanelLine <= 0 { // линию не двигали
			p.line = min(m.squareH(), (h-1)*(LowerMin-1)/LowerMin)
		}
		p.line = max(min(p.line, h-1-HalfMin), HalfMin)
		p.h = [2]int{p.line, h - p.line - 1}
		p.y[1] = p.line + 1
	}
	return p
}

// squareH — сколько строк в квадрате шириной с панель. Размер клетки ещё неизвестен — она
// вдвое выше своей ширины.
func (m model) squareH() int {
	w, cw, ch := m.layout().sideW, m.cw, m.ch
	if cw <= 0 || ch <= 0 {
		cw, ch = 1, 2
	}
	return (w*cw + ch/2) / ch
}

// panelNow — экран, где курсор, и его место.
func (m model) panelNow() (name string, y, h int) {
	p, low := m.panelPlace(m.layout().h), m.panel.low && !m.panelMerged()
	return m.panelScreen(low), p.y[btoi(low)], p.h[btoi(low)]
}

// screenPlace — где на панели экран name; ok — он виден.
func (m model) screenPlace(name string) (y, h int, ok bool) {
	p := m.panelPlace(m.layout().h)
	for k := range 2 {
		if p.h[k] > 0 && m.panelScreen(k == 1) == name {
			return p.y[k], p.h[k], true
		}
	}
	return 0, 0, false
}

// setScreen — показать в части low экран name; курсор — там же.
func (m model) setScreen(low bool, name string) (model, tea.Cmd) {
	m.panel.low = low
	if m.panelScreen(low) == name {
		return m, nil
	}
	if low {
		m.set.Lower = name
	} else {
		m.set.Upper = name
	}
	return m, m.save()
}

// nextScreen — соседний экран части с курсором: d — вправо или влево.
func (m model) nextScreen(d int) (model, tea.Cmd) {
	names := m.panelNames(m.panel.low)
	i := slices.Index(names, m.panelScreen(m.panel.low)) + d
	return m.setScreen(m.panel.low, names[max(min(i, len(names)-1), 0)])
}

// syncPanel — открыт другой файл: списки — сначала; курсоры — на своих строках и видны.
func (m model) syncPanel() {
	m.syncWin()
	if m.panel.win {
		m.syncProps(m.winPlace().h)
		return
	}
	if !m.panelOn() {
		return
	}
	if p := m.panel; p.path != m.doc() {
		*p = notePanel{path: m.doc(), low: p.low}
	}
	if _, _, ok := m.screenPlace(screenGraph); ok {
		m.syncNearAt()
	}
	if _, h, ok := m.screenPlace(screenOutline); ok {
		m.syncOutline(h)
	}
	if _, h, ok := m.screenPlace(screenSets); ok {
		m.syncSets(h)
	}
	if _, h, ok := m.screenPlace(screenProps); ok {
		m.syncProps(h)
	} else {
		m.panel.field = nil
	}
}

// ——— Клавиши ———

// panelKey — клавиша в панели.
func (m model) panelKey(msg tea.KeyPressMsg, k string) (model, tea.Cmd) {
	name, _, h := m.panelNow()
	if name == screenProps && m.panel.props.ask {
		return m.propsKey(k, h)
	}
	switch k {
	case "esc", "backspace":
		m.err, m.focus = "", focusEditor
	case "tab", "shift+tab":
		if !m.panelMerged() {
			m.panel.low = !m.panel.low
		}
	default:
		if name == screenGraph {
			return m.nearGraphKey(k)
		}
		if name == screenOutline {
			return m.outlineKey(k, h)
		}
		if name == screenSets {
			return m.setsKey(msg, k, h)
		}
		if name == screenProps {
			return m.propsKey(k, h)
		}
	}
	return m, nil
}

func (m model) panelHints() (h []theme.KeyHint, own bool) {
	name, _, _ := m.panelNow()
	if name == screenGraph && m.panel.near != "" {
		h = append(h, nearHints()...)
	} else if name == screenOutline && len(m.outlineRows()) > 0 {
		h = append(h, theme.KeyHint{Key: "↑↓", Do: "move"}, theme.KeyHint{Key: "enter", Do: "go to"})
	} else if name == screenSets {
		h = append(h, m.setsHints()...)
	} else if name == screenProps {
		if h, own = m.propsHints(); own {
			return h, true
		}
	}
	if !m.panelMerged() {
		h = append(h, theme.KeyHint{Key: "tab", Do: map[bool]string{false: "lower", true: "upper"}[m.panel.low]})
	}
	return append(h, theme.KeyHint{Key: "ctrl+alt+←→", Do: "screen"}, theme.KeyHint{Key: "esc", Do: "text"}), false
}

// ——— Мышь ———

// panelNameAt — название экрана под мышью: какой части и какое.
func (m model) panelNameAt(x, y int) (low bool, name string, ok bool) {
	l := m.layout()
	if !m.panelOn() || !l.open || m.menu || m.help || x < l.sideX {
		return false, "", false
	}
	p := m.panelPlace(l.h)
	switch {
	case y == 0:
	case p.one && y == l.h+1, !p.one && y == p.line+1:
		low = true
	default:
		return false, "", false
	}
	_, spans := nameRow(m.st, m.panelNames(low), "", false)
	name, ok = nameAt(spans, x-l.sideX)
	return low, name, ok
}

// panelClick — щелчок по панели.
func (m model) panelClick(ms tea.Mouse) (model, tea.Cmd) {
	if low, name, ok := m.panelNameAt(ms.X, ms.Y); ok {
		return m.setScreen(low, name)
	}
	if p := m.panelPlace(m.layout().h); !p.one && ms.Y == p.line+1 {
		m.panel.drag = true
		return m, nil
	}
	m.panelEnter(ms.Y)
	name, i := m.panelRowAt(ms.X, ms.Y)
	if name == screenProps {
		return m.propClick(ms, i)
	}
	if name == screenSets {
		return m.setsClick(i)
	}
	if name == screenGraph {
		return m.nearOpen(m.nearUnder(ms.X, i), ms.Mod.Contains(tea.ModCtrl))
	}
	if name == screenOutline {
		if rows := m.outlineRows(); i < len(rows) {
			m.panel.outline.moveTo(rows, i)
			return m.outlineGo(rows[i])
		}
	}
	return m, nil
}

// screenUnder — экран под мышью.
func (m model) screenUnder(x, y int) string {
	name, _ := m.panelRowAt(x, y)
	return name
}

// panelRowAt — экран под мышью и строка его списка; name "" — мимо.
func (m model) panelRowAt(x, y int) (name string, row int) {
	l := m.layout()
	if !m.panelOn() || !l.open || m.menu || m.help || x < l.sideX || x >= l.sideX+l.sideW {
		return "", 0
	}
	p := m.panelPlace(l.h)
	for k := range 2 {
		if at := y - 1 - p.y[k]; at >= 0 && at < p.h[k] {
			name = m.panelScreen(k == 1)
			if s := m.panel.list(name); s != nil {
				at += s.top
			}
			return name, at
		}
	}
	return "", 0
}

// list — список экрана name; nil — там не список.
func (p *notePanel) list(name string) *sideState {
	if name == screenOutline {
		return &p.outline
	}
	if name == screenProps {
		return &p.props
	}
	if name == screenSets {
		return &p.sets
	}
	return nil
}

// listRows — его строки.
func (m model) listRows(name string) []sideRow {
	if name == screenOutline {
		return m.outlineRows()
	}
	if name == screenProps {
		return m.propRows()
	}
	if name == screenSets {
		return m.setRows()
	}
	return nil
}

// panelWheel — колесо листает список под мышью; курсор остаётся в видимом.
func (m model) panelWheel(ms tea.Mouse) {
	name, _ := m.panelRowAt(ms.X, ms.Y)
	_, h, _ := m.screenPlace(name)
	m.listWheel(ms, name, h)
}

// listWheel — то же у списка name высотой h.
func (m model) listWheel(ms tea.Mouse, name string, h int) {
	s := m.panel.list(name)
	if s == nil || s.ask || ms.Button != tea.MouseWheelUp && ms.Button != tea.MouseWheelDown {
		return
	}
	rows := m.listRows(name)
	s.top = max(min(s.top+3-6*btoi(ms.Button == tea.MouseWheelUp), len(rows)-h), 0)
	s.moveTo(rows, max(min(s.index(rows), s.top+h-1), s.top))
}

// panelEnter — мышь в строке y экрана: курсор — в той части, что под ней.
func (m model) panelEnter(y int) {
	if p := m.panelPlace(m.layout().h); !p.one && y != p.line+1 {
		m.panel.low = y > p.line+1
	}
}

// panelDrag — линию между частями тянут в строку y экрана.
func (m *model) panelDrag(y int) {
	h := m.layout().h
	at := max(min(y-1, h-1-HalfMin), HalfMin)
	m.set.PanelLine = (at*halfFull + (h-1)/2) / max(h-1, 1)
}

// panelHover — мышь над панелью.
func (m model) panelHover(x, y int) {
	if m.focus != focusSide || !m.panelOn() || y == m.mouseY && m.panel.list(m.screenUnder(x, y)) != nil {
		return
	}
	m.panelEnter(y)
	name, i := m.panelRowAt(x, y)
	if name == screenGraph {
		if p := m.nearUnder(x, i); p != "" {
			m.panel.near = p
		}
	}
	if m.panel.list(name) != nil {
		if s, rows := m.panel.list(name), m.listRows(name); i < len(rows) && !s.ask {
			s.moveTo(rows, i)
		}
	}
}

// ——— Вид ———

// panelTitle — названия экранов части low — линия рамки шириной w.
func (m model) panelTitle(st theme.Styles, low bool, w int) string {
	open, on := m.panelScreen(low), m.focus == focusSide && m.panel.low == low
	if p := m.panelPlace(m.layout().h); p.one && !m.panelMerged() && m.panel.low != low {
		open = "" // этой части сейчас не видно
	}
	s, _ := nameRow(st, m.panelNames(low), open, on)
	return fillLine(st, s, w)
}

// panelRows — панель: l.h строк по l.sideW знаков.
func (m model) panelRows(st theme.Styles, l layout) []string {
	p := m.panelPlace(l.h)
	var out []string
	for k := range 2 {
		if k == 1 && !p.one {
			out = append(out, m.panelTitle(st, true, l.sideW))
		}
		if p.h[k] > 0 {
			out = append(out, fitRows(m.screenRows(st, m.panelScreen(k == 1), l.sideW, p.h[k]), l.sideW, p.h[k])...)
		}
	}
	if m.panel.field != nil && !m.panel.win {
		return m.propOverlay(st, out, 0, l.sideW)
	}
	return out
}

// screenRows — экран name: h строк по w знаков.
func (m model) screenRows(st theme.Styles, name string, w, h int) []string {
	switch name {
	case screenGraph:
		return m.nearRows(st, w, h)
	case screenOutline:
		return m.outlineView(st, w, h)
	case screenSets:
		return m.setsView(st, w, h)
	}
	return m.propsView(st, w, h, false)
}
