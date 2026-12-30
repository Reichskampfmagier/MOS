package main

import (
	"image/color"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"mos/internal/theme"
)

// Сортировка дерева — как S в ex: Ctrl+S открывает меню на месте дерева,
// буква пункта выбирает сразу (с Shift — в обратную сторону), Enter или
// пробел — подсвеченный пункт, Esc закрывает. После выбора меню
// закрывается. Папки всегда сверху. Имя — по алфавиту, размер и даты —
// сначала больше и новее. Выбор — в настройках: имён из базы в нём нет.

// sortItem — пункт меню: буква, подпись, ключ.
type sortItem struct{ letter, name, key string }

var sortItems = []sortItem{
	{"n", "name", ""},
	{"s", "size", "size"},
	{"c", "created", "btime"},
	{"m", "modified", "mtime"},
}

// sortDefaultAsc — порядок ключа по умолчанию: имя — по возрастанию,
// размер и даты — по убыванию.
func sortDefaultAsc(key string) bool { return key == "" }

// sortAsc — текущий порядок: по возрастанию.
func (m model) sortAsc() bool { return sortDefaultAsc(m.set.TreeSort) != m.set.TreeRev }

// sortEntries — папки сверху, внутри групп — по key; одинаковые — по
// имени.
func sortEntries(list []entry, key string, asc bool) {
	slices.SortStableFunc(list, func(a, b entry) int {
		if a.dir != b.dir {
			if a.dir {
				return -1
			}
			return 1
		}
		c := 0
		switch key {
		case "size":
			c = cmpInt(a.size, b.size)
		case "mtime":
			c = a.mtime.Compare(b.mtime)
		case "btime":
			c = a.btime.Compare(b.btime)
		default:
			c = byName(a.name, b.name)
		}
		if !asc {
			c = -c
		}
		if c != 0 {
			return c
		}
		return byName(a.name, b.name)
	})
}

// byName — по имени без учёта регистра; одинаковые без регистра — по
// байтам.
func byName(a, b string) int {
	if c := strings.Compare(strings.ToLower(a), strings.ToLower(b)); c != 0 {
		return c
	}
	return strings.Compare(a, b)
}

func cmpInt(a, b int64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// sortKey — клавиша при открытом меню сортировки.
func (m model) sortKey(k string) (model, tea.Cmd) {
	t := &m.tree
	switch k {
	case "esc", "backspace":
		t.menu = false
		return m, nil
	case "up":
		t.sel = max(t.sel-1, 0)
		return m, nil
	case "down":
		t.sel = min(t.sel+1, len(sortItems)-1)
		return m, nil
	case "enter", "space", "shift+enter", "shift+space":
		return m.setSort(sortItems[t.sel].key, strings.HasPrefix(k, "shift+"))
	}
	for _, it := range sortItems {
		switch k {
		case it.letter:
			return m.setSort(it.key, false)
		case "shift+" + it.letter:
			return m.setSort(it.key, true)
		}
	}
	return m, nil
}

// setSort — сортировать по key (rev — обратно порядку по умолчанию),
// закрыть меню, запомнить. Курсор остаётся на своём файле.
func (m model) setSort(key string, rev bool) (model, tea.Cmd) {
	m.tree.menu = false
	m.set.TreeSort, m.set.TreeRev = key, rev
	m.sortTree()
	return m, m.save()
}

// sortTree — дерево — по порядку из настроек.
func (m *model) sortTree() {
	for _, list := range m.tree.kids {
		sortEntries(list, m.set.TreeSort, m.sortAsc())
	}
	m.tree.build()
	m.tree.scroll(m.layout().h)
}

// sortBox — меню сортировки окном, как в map: текущий ключ — ●.
func (m model) sortBox(st theme.Styles) []string {
	items := make([]winItem, len(sortItems))
	for i, it := range sortItems {
		items[i] = winItem{key: it.letter, name: it.name, on: it.key == m.set.TreeSort}
	}
	return winBox(st, "sort", items, m.tree.sel)
}

// sortHints — подсказки при открытом меню сортировки.
func (m model) sortHints() []theme.KeyHint {
	h := []theme.KeyHint{{Key: "esc", Do: "close"}, {Key: "space", Do: "pick"}}
	for _, it := range sortItems {
		h = append(h, theme.KeyHint{Key: it.letter, Do: it.name})
	}
	return append(h, theme.KeyHint{Key: "shift", Do: "reverse"})
}

// treeTitle — верхняя линия над деревом: «files» слева, сортировка справа
// — серым, как прочие подписи рамки (в ex оранжевая: там она важнее): ключ
// («A-z», size, created, modified) и стрелка
// направления.
func (m model) treeTitle(st theme.Styles, w int) string {
	name := "A-z"
	for _, it := range sortItems[1:] {
		if it.key == m.set.TreeSort {
			name = it.name
		}
	}
	ind := st.Row.Render(name+" ") + m.sortArrow(st)
	iw := ansi.StringWidth(ind)
	names, spans := m.treeNames(st, w) // archiveview.go
	left := fillLine(st, names, w)
	if spans[len(spans)-1].x1+iw+3 > w {
		return left // узко: только подпись
	}
	head := ansi.Truncate(left, w-iw-3, "") // пробел, индикатор, пробел, «─»
	return head + " " + ind + " " + st.FrameLine(1)
}

// Стрелка сортировки — картинкой kitty на одну клетку, как в ex
// (theme.Arrow): знаки стрелок из шрифта мелкие или пустые внутри.
// Вместе с ними — стыки линий (tableview.go).
// Картинки обеих стрелок передаются терминалу один раз на размер клетки;
// пока картинки нет или терминал не kitty — знак GlyphDesc/GlyphAsc.

// SortPicID — первый номер картинок стрелок у терминала (логотип —
// LogoID).
const SortPicID = 0x1A6100

// sortPicKey — ключ картинки стрелки: размер клетки, цвет и направление.
func (m model) sortPicKey(st *theme.Styles, down bool) string {
	r := '↑'
	if down {
		r = '↓'
	}
	return m.arrowKey(st.Row.GetForeground(), r)
}

// syncSortPics — передать терминалу картинки стрелок, которых у него ещё
// нет. Только когда терминал ответил (как логотип, logo.go): к этому
// времени программа уже в полноэкранном режиме, а картинки обычного
// экрана kitty в нём не показывает.
func (m model) syncSortPics() tea.Cmd {
	if !m.open || !m.ready || m.cw <= 0 || m.ch <= 0 || m.sortPics == nil {
		return nil
	}
	cw, ch := m.cw, m.ch
	var specs []theme.PicSpec
	st := &m.st
	c := st.Row.GetForeground()
	for _, c := range []color.Color{c, st.Cursor.GetForeground(), st.Header.GetForeground()} {
		for _, r := range hintArrows { // в подписях, ряду клавиш (hintrow.go)
			specs = append(specs, theme.PicSpec{Key: m.arrowKey(c, r), Cols: 1, Rows: 1,
				Draw: func() []byte { return theme.Arrow(cw, ch, c, r) }})
		}
	}
	if t := m.shownTable(); t != nil { // стрелки у столбца таблицы (tableview.go)
		specs = append(specs, theme.PicSpec{Key: m.sortPairKey(st), Cols: sortMarkW, Rows: 1,
			Draw: func() []byte { return theme.SortPair(cw, ch, c) }})
	}
	line := m.st.Line
	for _, lit := range []bool{true, false} { // яркие — заранее: линию или границу начнут тянуть, и ждать их некогда
		if !lit && m.shownTable() == nil && m.shownSheet() == nil && len(m.notes.all) == 0 {
			break
		}
		bar := tableSep(m.st, lit).GetForeground()
		for _, j := range tableJoints {
			specs = append(specs, theme.PicSpec{Key: m.jointKey(j, lit), Cols: 1, Rows: 1,
				Draw: func() []byte { return theme.LineCross(cw, ch, line, bar, j != "┬", j != "┴") }})
		}
	}
	return m.sortPics.Sync(specs)
}

// sortArrow — стрелка направления: картинкой, если она уже у терминала,
// иначе жирным знаком.
func (m model) sortArrow(st theme.Styles) string {
	down := !m.sortAsc()
	if m.cw > 0 && m.sortPics != nil && m.sortPics.Sent(m.sortPicKey(&st, down)) {
		return theme.PlaceholderRow(m.sortPics.ID(m.sortPicKey(&st, down)), 0, 1)
	}
	g := theme.GlyphDesc
	if !down {
		g = theme.GlyphAsc
	}
	return st.Row.Bold(true).Render(g)
}
