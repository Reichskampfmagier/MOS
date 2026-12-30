package main

import (
	"fmt"
	"image/color"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"mos/internal/theme"
)

// Метки в строках дерева. Слева — клетка выделения, перед именем — две: уголок у
// папки или значок типа файла (icons.go), тусклее имени; у слоя перед значком — ↑
// (к файлу над ним). Сюда отпустят перетаскиваемое — на их месте «>>». Курсор и
// открытые файлы — подложкой (treeLine).
//
// Каждая метка — картинка kitty на две клетки (theme.Chevron, MoveMark,
// UpArrow, IconMark): знаки из шрифта мелкие и разной величины. Картинки
// передаются терминалу один раз на размер клетки и цвет; пока их нет или
// терминал не kitty — знаком.

// SelectW — поле слева от строк дерева: клетка выделения («▌», select.go).
const SelectW = 1

// mark — метка строки.
type mark int

const (
	markFolded mark = iota // раздел бокового меню (sideview.go)
	markUnfolded
	markShut // папка дерева
	markOpened
	markMove
	markLayer
	markNote // типы файлов (icons.go)
	markBericht
	markSuper
	markBoard
	markData
	markSheet
	markPass
	markRecord // запись базы данных (tableview.go)
	nMarks
)

// glyph — метка знаком.
func (k mark) glyph() string {
	return [nMarks]string{theme.GlyphFolded, theme.GlyphUnfolded, theme.GlyphFold, theme.GlyphUnfold, theme.GlyphMove, theme.GlyphUp,
		theme.GlyphNote, theme.GlyphBericht, theme.GlyphSuperfile, theme.GlyphBoard, theme.GlyphData, theme.GlyphSheet, theme.GlyphPass, theme.GlyphRecord}[k]
}

// draw — метка картинкой на две клетки w×h.
func (k mark) draw(w, h int, c color.Color) []byte {
	switch k {
	case markShut, markOpened:
		return theme.Chevron(w, h, c, k == markOpened)
	case markMove:
		return theme.MoveMark(w, h, c)
	case markLayer:
		return theme.UpArrow(w, h, c)
	case markNote, markBericht, markSuper, markBoard, markData, markSheet, markPass, markRecord:
		return theme.IconMark(w, h, c, icons[k])
	}
	return theme.FoldMark(w, h, c, k == markUnfolded)
}

// MarkPicID — первый номер картинок меток у терминала.
const MarkPicID = 0x1A6200

// markKey — ключ картинки метки: размер клетки, цвет, какая.
func (m model) markKey(k mark, fg color.Color) string { return fmt.Sprint("mark", m.cw, m.ch, fg, k) }

// syncMarkPics — передать терминалу картинки меток (как стрелки
// сортировки, sort.go): каждую — в цветах строк, где она бывает.
func (m model) syncMarkPics() tea.Cmd {
	if !m.open || !m.ready || m.cw <= 0 || m.ch <= 0 || m.markPics == nil {
		return nil
	}
	cw, ch := m.cw, m.ch
	var specs []theme.PicSpec
	add := func(k mark, fg color.Color) {
		specs = append(specs, theme.PicSpec{Key: m.markKey(k, fg), Cols: 2, Rows: 1,
			Draw: func() []byte { return k.draw(cw, ch, fg) }})
	}
	light := m.st.Bg // на подложке курсора — цветом фона
	for k := range markNote {
		add(k, light)
		for _, c := range m.st.Gray {
			add(k, c)
		}
		add(k, m.st.Bright)
	}
	for _, t := range fileTypes {
		add(t.mark, iconColor(&m.st, t))
		add(t.mark, light)
	}
	add(markNote, m.st.Gray[2]) // у открытой заметки
	add(markRecord, m.st.Gray[1])
	add(markRecord, light)
	return m.markPics.Sync(specs)
}

// markCells — метка k в стиле строки s, две клетки: картинкой, если она уже
// у терминала (фон строки — под ней), иначе знаком.
func (m model) markCells(k mark, s lipgloss.Style) string {
	key := m.markKey(k, s.GetForeground())
	if m.cw <= 0 || m.markPics == nil || !m.markPics.Sent(key) {
		g := k.glyph()
		return s.Render(g + strings.Repeat(" ", max(2-ansi.StringWidth(g), 0)))
	}
	ph := theme.PlaceholderRow(m.markPics.ID(key), 0, 2)
	if bg := s.GetBackground(); bg != nil {
		if _, none := bg.(lipgloss.NoColor); !none {
			return ansi.Style{}.BackgroundColor(bg).Styled(ph)
		}
	}
	return ph
}

// treeMarks — метки строки r в стиле s: поле слева, отступ и место перед
// именем. fold — цвет уголка и стрелки.
func (m model) treeMarks(r treeRow, s lipgloss.Style, fold color.Color, icon func(fileType) color.Color) string {
	sel := s.Render(strings.Repeat(" ", SelectW))
	if m.tree.marked[r.path] {
		sel = s.Foreground(m.st.List.SelectMark.GetForeground()).Render(theme.GlyphSelect)
	}
	before := s.Render("  ")
	fs := s.Foreground(fold)
	d := m.dropTo()
	switch t, ok := typeOf(r.e.name); {
	case d.kind == dropInto && d.path == r.path:
		before = m.markCells(markMove, s)
	case r.e.dir && m.tree.open[r.path]:
		before = m.markCells(markOpened, fs)
	case r.e.dir:
		before = m.markCells(markShut, fs)
	case ok:
		before = m.markCells(t.mark, s.Foreground(icon(t)))
	}
	if !r.e.dir {
		before += s.Render(" ")
	}
	if r.layer {
		before = m.markCells(markLayer, fs) + before
	}
	return sel + s.Render(strings.Repeat("  ", r.depth)) + before
}

// marksW — ширина treeMarks: где начинается имя строки r.
func marksW(r treeRow) int {
	return SelectW + 2*r.depth + 2 + btoi(!r.e.dir) + 2*btoi(r.layer)
}

// iconColor — цвет значка типа t.
func iconColor(st *theme.Styles, t fileType) color.Color {
	switch t.kind {
	case kindText:
		return st.IconBericht
	case kindSuper:
		return st.IconSuper
	case kindBoard:
		return st.IconBoard
	case kindData:
		return st.IconData
	case kindSheet:
		return st.IconSheet
	case kindPass:
		return st.IconPass
	}
	return st.IconNote
}

// isOpen — файл строки r открыт в какой-нибудь вкладке.
func (m model) isOpen(r treeRow) bool { return !r.e.dir && m.tabAt(r.path) >= 0 }

// Перемещение мышью. Над папкой (или с Alt над файлом — вложить слоем) «>>»
// стоит у неё самой, на месте уголка; над файлом и ниже строк — между строками: «>>»
// в поле слева и белая линия до края дерева, с отступом папки, куда
// ляжет файл. Линия — картинка поверх кадра, серединой на границе строк; без
// картинок — подчёркнутая строка над границей. Так же тянут столбец в боковом
// меню таблицы (sidePlace).

type dropKind int

const (
	dropNone dropKind = iota
	dropInto          // в папку или слоем в файл path
	dropGap           // между строками gap-1 и gap
)

// dropPlace — куда сейчас отпустят перетаскиваемое.
type dropPlace struct {
	kind  dropKind
	path  string
	gap   int
	depth int // отступ линии
}

// dropTo — место под мышью. Ниже нажатой строки линия идёт под файлом
// (вместе с его слоями), выше — над ним.
func (m model) dropTo() dropPlace {
	t := &m.tree
	switch {
	case !t.drag || t.drop < -1 || t.drop >= len(t.rows):
		return dropPlace{}
	case t.drop < 0:
		if t.alt {
			return dropPlace{}
		}
		return dropPlace{kind: dropGap, gap: len(t.rows)}
	}
	i := t.drop
	r := t.rows[i]
	if t.isDragged(r.path) {
		return dropPlace{} // на своём месте
	}
	if t.alt {
		if parent, ok := m.nestAt(t.dragged(), i); ok {
			return dropPlace{kind: dropInto, path: parent}
		}
		return dropPlace{}
	}
	if r.e.dir {
		return dropPlace{kind: dropInto, path: r.path}
	}
	below := true // тащат вниз
	for _, a := range t.rows[i:] {
		if a.path == t.press {
			below = false
		}
	}
	for i > 0 && t.rows[i].layer { // слои — вместе со своим файлом
		i--
	}
	d := dropPlace{kind: dropGap, gap: i, depth: t.rows[i].depth}
	if below {
		for d.gap++; d.gap < len(t.rows) && t.rows[d.gap].layer; d.gap++ {
		}
	}
	return d
}

// DropPicID — номер картинки линии перемещения у терминала.
const DropPicID = 0x1A6300

// dropSpot — где на экране линия: граница под строкой row терминала, от
// столбца col, cells клеток; сама линия — с клетки from. Нулевое — нет.
type dropSpot struct{ row, col, cells, from, cw, ch int }

// dropLine — линия у терминала. Она печатается в обход кадра, командами в
// фоне, а они могут прийти не по порядку, поэтому в пути — не больше одной
// (busy); мышь за это время ушла — следом уходит новая. Общая у копий
// модели (как theme.Pics).
type dropLine struct {
	shown, sent dropSpot
	busy        bool
}

type dropPayload struct {
	owner *dropLine
	data  string
}

func (p dropPayload) String() string { return p.data }

// graphics — картинки в строках уже показываются: линия — тоже картинкой.
func (m model) graphics() bool {
	return m.cw > 0 && m.ch > 0 && m.markPics != nil && m.markPics.Sent(m.markKey(markMove, m.st.Gray[3]))
}

// dropSpot — где сейчас быть линии.
func (m model) dropSpot() dropSpot {
	d, l := m.dropTo(), m.layout()
	if t := m.shownTable(); t != nil && t.pull != nil { // столбец в боковом меню (tablepull.go)
		_, gap, ok := m.sidePlace(t)
		if !ok || !m.graphics() || !l.open || m.menu || m.help {
			return dropSpot{}
		}
		return dropSpot{row: max(min(gap-t.side.top, l.h), 0), col: l.sideX, cells: l.sideW, from: sideColumnPad, cw: m.cw, ch: m.ch}
	}
	if d.kind != dropGap || !m.graphics() || !l.tree || m.menu || m.help {
		return dropSpot{}
	}
	// Первая строка дерева — в строке 1 терминала: граница над строкой gap
	// — под строкой терминала gap-top.
	row := max(min(d.gap-m.tree.top, l.h), 0)
	return dropSpot{row: row, col: 1 + SelectW, cells: l.treeW - SelectW, from: min(2+2*d.depth, l.treeW-SelectW-1), cw: m.cw, ch: m.ch}
}

// syncDrop — показать линию там, где ей быть, или убрать.
func (m model) syncDrop() tea.Cmd {
	p := m.dropPic
	if p == nil || p.busy {
		return nil
	}
	want := m.dropSpot()
	if want == p.shown {
		return nil
	}
	p.busy, p.sent = true, want
	c := m.st.Selected.GetForeground()
	return func() tea.Msg {
		data := theme.DeleteImage(DropPicID)
		if want.cells > 0 {
			data = theme.ImageBetween(theme.Spot{Col: want.col, Row: want.row}, DropPicID,
				theme.DropLine(want.cw, want.ch, want.cells, want.from, c), want.ch/2)
		}
		return tea.Raw(dropPayload{p, data})()
	}
}

// delivered — линия ушла в терминал.
func (p *dropLine) delivered(msg tea.RawMsg) {
	if pl, ok := msg.Msg.(dropPayload); ok && pl.owner == p {
		p.shown, p.busy = p.sent, false
	}
}

// forget — убрать линию из терминала (при выходе).
func (p *dropLine) forget() string {
	if p == nil || (p.shown == dropSpot{} && !p.busy) {
		return ""
	}
	return theme.DeleteImage(DropPicID)
}
