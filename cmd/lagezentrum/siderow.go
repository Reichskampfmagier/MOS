package main

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"mos/internal/database"
	"mos/internal/theme"
)

// Экран row боковой панели: строка таблицы под курсором.
//
//	Имя (вдвое крупнее)
//
//	Книги                changed today 18:02
//
//	автор        Герберт
//	оценка       9
//	folder       Книги
//
//	text ─────────────────────── 139 words
//	Первый абзац…
//
//	used in ───────────────────────────── 2
//	Что читать
//
// Столбцы — все, и спрятанные, в порядке вида. Правятся они теми же полями, что в
// ячейках (tablefield.go): у поля в панели side. Текст читается в фоне, по одному
// файлу за раз: пока ходят по таблице, лишнее не читается. Кто на кого ссылается,
// считается тоже в фоне и сразу для всей базы (backLinks).
//
// Курсор стоит на свойствах и на файлах из «used in»; между ними ↑↓ листают текст.

// sideTabs — экраны панели, по порядку.
var sideTabs = []string{"row", "table"}

// cardKind — что в строке экрана.
type cardKind int

const (
	cardBlank cardKind = iota
	cardName           // крупное имя; low — нижняя половина
	cardFacts
	cardProp
	cardHead // линия с подписью
	cardText
	cardUsed // файл, который ссылается на этот
)

type cardLine struct {
	kind  cardKind
	key   string // у тех, где бывает курсор
	name  string // столбец или файл
	text  string
	value string
	chars []headChar
	low   bool
	bold  bool
	dim   bool
}

// stop — на строке бывает курсор.
func (c cardLine) stop() bool { return c.key != "" }

// cardState — экран row одной таблицы.
type cardState struct {
	lines []cardLine
	cur   string // ключ строки под курсором
	top   int
	at    [2]string // строка и столбец таблицы, для которых он собран
	click time.Time

	file  string    // файл строки и когда его меняли
	stamp time.Time // (из прочитанных заметок)
	stale bool      // таблица собрана заново: сверить
	busy  bool      // файл читается
	read  *cardRead

	body  []bodyLine // текст, разложенный по ширине
	bodyW int
	of    *cardRead
}

// cardRead — прочитанное о файле. Не меняется: новое приходит целиком.
type cardRead struct {
	path  string
	stamp time.Time
	text  string
	words int
}

// backLinks — кто ссылается на каждый файл базы. files — для какого списка файлов
// посчитано: база изменилась — он новый.
type backLinks struct {
	files *baseFiles
	in    map[string][]string
	busy  bool
}

// backMsg — ссылки посчитаны.
type backMsg struct {
	base string
	back backLinks
}

// cardMsg — файл строки таблицы t прочитан.
type cardMsg struct {
	base string
	t    *table
	read *cardRead
}

// onScreen — строка под курсором таблицы; ok — она есть.
func (t *table) onScreen() (database.Row, bool) {
	if !t.ready || t.err != "" || !t.picked || t.head || t.row >= len(t.rows) {
		return database.Row{}, false
	}
	return t.rows[t.row], true
}

// sideScreen — показать экран row или настройки таблицы.
func (m model) sideScreen(t *table, row bool) (model, tea.Cmd) {
	if t.side.row == row {
		return m, nil
	}
	t.side.close()
	t.side.row = row
	return m, m.remember(t)
}

// ——— Чтение ———

// syncCard — экран такой, как строка под курсором; её файл ещё не прочитан —
// прочитать.
func (m model) syncCard(t *table, l layout) (model, tea.Cmd) {
	c := &t.card
	r, ok := t.onScreen()
	if !ok || !l.open || !t.side.row {
		c.lines = nil
		if !ok {
			c.top, c.at = 0, [2]string{}
		}
		return m, nil
	}
	if c.stale || c.file != r.File {
		c.file, c.stale, c.stamp = r.File, false, time.Time{}
		if i := slices.IndexFunc(t.notes, func(n database.Note) bool { return n.Path == r.File }); i >= 0 {
			c.stamp = t.notes[i].Changed
		}
	}
	at := [2]string{r.Key(), t.fieldName(t.col)}
	if at[0] != c.at[0] {
		c.top = 0
	}
	c.lines = m.cardLines(t, r, l.sideW)
	if at != c.at {
		c.at = at
		if !t.onName() {
			c.cur = "p:" + at[1]
			c.show(l.h)
		}
	}
	if c.index() < 0 { // такого здесь нет — на первое
		if i := slices.IndexFunc(c.lines, cardLine.stop); i >= 0 {
			c.cur = c.lines[i].key
		}
	}
	if f := t.field; f != nil && f.side {
		c.cur = "p:" + f.name
		c.show(l.h)
	}
	c.top = max(min(c.top, len(c.lines)-l.h), 0)
	if r.File == "" || r.File == t.making {
		return m, nil
	}
	var text, back tea.Cmd
	if !c.busy && (c.read == nil || c.read.path != r.File || !c.read.stamp.Equal(c.stamp)) {
		c.busy = true
		text = readCard(m.base, t, r.File, c.stamp)
	}
	if !m.backs.busy && m.backs.files != m.files {
		m.backs.busy = true
		back = readBack(m.base, m.files)
	}
	return m, tea.Batch(text, back)
}

func readCard(base string, t *table, p string, stamp time.Time) tea.Cmd {
	return func() tea.Msg {
		r := &cardRead{path: p, stamp: stamp}
		if ft, ok := typeOf(p); ok && ft.kind == kindNote {
			data, _ := os.ReadFile(filepath.Join(base, p)) // не прочёлся — текста нет
			r.text = string(data[propsEnd(string(data)):])
			for _, w := range strings.Fields(r.text) {
				if strings.ContainsFunc(w, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }) {
					r.words++
				}
			}
		}
		return cardMsg{base, t, r}
	}
}

func readBack(base string, files *baseFiles) tea.Cmd {
	return func() tea.Msg {
		in := map[string][]string{}
		for q, names := range noteLinks.load(base, files.linking()) {
			for _, n := range names {
				if p := files.find(n, q); p != "" && p != q && !slices.Contains(in[p], q) {
					in[p] = append(in[p], q)
				}
			}
		}
		for _, list := range in {
			slices.SortFunc(list, database.CompareText)
		}
		return backMsg{base, backLinks{files: files, in: in}}
	}
}

// backRead — ссылки посчитаны; в прежней базе — не нужны.
func (m model) backRead(msg backMsg) model {
	m.backs.busy = false
	if m.open && msg.base == m.base {
		m.backs = msg.back
	}
	return m
}

// cardDone — файл прочитан; строка уже другая — syncCard прочтёт её.
func (m model) cardDone(msg cardMsg) model {
	msg.t.card.busy = false
	if m.open && msg.base == m.base {
		msg.t.card.read = msg.read
	}
	return m
}

// ——— Строки ———

// CardNameMax — не больше строк крупного имени.
const CardNameMax = 2

// cardName — имя строки, разложенное по ширине панели w.
func (m model) cardName(name string, w int) [][]headChar {
	chars, room := headChars(safeName(name)), max(w-2, 1)
	if m.bigHeads() {
		room = max(int(float64(room)/TitleScale), 1)
	}
	var out [][]headChar
	for _, x := range wrapHead(chars, room) {
		if len(out) == CardNameMax { // дальше — «…»
			last := slices.Clone(out[CardNameMax-1])
			for len(last) > 1 && headCols(last, 1)+1 > room {
				last = last[:len(last)-1]
			}
			out[CardNameMax-1] = append(last, headChar{text: "…", w: 1, row: -1})
			break
		}
		out = append(out, chars[x[0]:x[1]])
	}
	return out
}

// cardLines — экран строки r шириной w.
func (m model) cardLines(t *table, r database.Row, w int) []cardLine {
	var out []cardLine
	for _, part := range m.cardName(r.Name, w) {
		if m.bigHeads() {
			out = append(out, cardLine{kind: cardName, chars: part})
		}
		out = append(out, cardLine{kind: cardName, chars: part, low: true})
	}
	c := &t.card
	facts := cardLine{kind: cardFacts, text: "record"}
	if r.File != "" {
		facts.text = ""
		if d := path.Dir(filepath.ToSlash(r.File)); d != "." {
			facts.text = safeName(strings.ReplaceAll(d, "/", " / "))
		}
		if !c.stamp.IsZero() {
			facts.value = factTime(c.stamp, time.Now())
		}
	}
	out = append(out, facts, cardLine{})
	prop := func(name string) {
		s, odd := t.show(r, name)
		if t.db.Pass && s != "" && !m.passOpen(t) {
			s, odd = PassMask, true
		}
		out = append(out, cardLine{kind: cardProp, key: "p:" + name, name: name, text: t.heading(name), value: s, dim: odd})
	}
	for _, f := range t.db.Fields(t.view) {
		if !strings.HasPrefix(f.Name, database.FilePrefix) {
			prop(f.Name)
		}
	}
	if !t.db.Pass {
		for _, f := range []string{database.FileFolder, database.FileCreated, database.FileChanged} {
			prop(f)
		}
	}
	if c.read == nil || c.read.path != r.File {
		return out // запись или ещё не прочитано
	}
	if ft, ok := typeOf(r.File); ok && ft.kind == kindNote {
		if c.of != c.read || c.bodyW != w {
			c.body, c.bodyW, c.of = bodyLines(c.read.text, w-2), w, c.read
		}
		out = append(out, cardLine{}, cardLine{kind: cardHead, text: "text", value: countOf(c.read.words, "word")})
		for _, b := range c.body {
			out = append(out, cardLine{kind: cardText, text: b.text, bold: b.head, dim: b.code})
		}
	}
	if m.backs.files != nil {
		used := m.backs.in[r.File]
		out = append(out, cardLine{}, cardLine{kind: cardHead, text: "used in", value: fmt.Sprint(len(used))})
		for _, p := range used {
			line := cardLine{kind: cardUsed, key: "u:" + p, name: p, text: noteName(p)}
			if d := parentOf(p); d != "" {
				line.value = safeName(d)
			}
			out = append(out, line)
		}
	}
	return out
}

// bodyLine — строка текста файла на экране.
type bodyLine struct {
	text       string
	head, code bool
}

var (
	bodyHeadRe = regexp.MustCompile(`^#{1,6}[ \t]+(.*?)[ \t]*#*$`)
	bodyMarkRe = regexp.MustCompile("(\\*\\*|==|~~|`|\\*)(\\S|\\S[^\n]*?\\S)(\\*\\*|==|~~|`|\\*)")
	bodyItemRe = regexp.MustCompile(`^[ \t>]*(?:(?:[-*+]|\d{1,9}[.)])[ \t]+)?`)
)

// bodyLines — текст Markdown по строкам шириной w: без знаков выделения, вместо
// ссылок — их подписи; код — как есть.
func bodyLines(text string, w int) []bodyLine {
	var out []bodyLine
	fence := ""
	text = strings.Trim(strings.ReplaceAll(text, "\r", ""), "\n")
	if strings.TrimSpace(text) == "" {
		return nil
	}
	for s := range strings.SplitSeq(text, "\n") {
		s = safeName(strings.ReplaceAll(strings.TrimRight(s, " \t"), "\t", "    "))
		body := strings.TrimLeft(s, " >")
		b := bodyLine{code: fence != ""}
		switch {
		case fence != "":
			if len(body) >= len(fence) && strings.Trim(body, fence[:1]) == "" {
				fence = ""
			}
		case fenceRe.MatchString(body):
			fence = body[:len(body)-len(strings.TrimLeft(body, body[:1]))]
			b.code = true
		default:
			if h := bodyHeadRe.FindStringSubmatch(s); h != nil {
				b.head, s = true, h[1]
			}
			lead := bodyItemRe.FindString(s)
			s = lead + plainMarks(s[len(lead):])
		}
		for part := range strings.SplitSeq(ansi.Wrap(s, max(w, 1), ""), "\n") {
			b.text = part
			out = append(out, b)
		}
	}
	return out
}

// plainMarks — строка без парных знаков выделения; одинокая * — просто звёздочка.
func plainMarks(s string) string {
	s = wikiRe.ReplaceAllStringFunc(s, func(l string) string {
		if _, label, ok := strings.Cut(l[2:len(l)-2], "|"); ok {
			return label
		}
		return l[2 : len(l)-2]
	})
	for range 3 { // одно внутри другого
		next := bodyMarkRe.ReplaceAllStringFunc(s, func(x string) string {
			p := bodyMarkRe.FindStringSubmatch(x)
			if p[1] != p[3] {
				return x
			}
			return p[2]
		})
		if next == s {
			break
		}
		s = next
	}
	return s
}

// ——— Курсор и клавиши ———

// index — строка под курсором; -1 — её нет.
func (c *cardState) index() int {
	return slices.IndexFunc(c.lines, func(x cardLine) bool { return x.stop() && x.key == c.cur })
}

// seen — строка под курсором, если она видна в панели высотой h.
func (c *cardState) seen(h int) (cardLine, bool) {
	i := c.index()
	if i < c.top || i >= c.top+h {
		return cardLine{}, false
	}
	return c.lines[i], true
}

// show — прокрутить к курсору.
func (c *cardState) show(h int) {
	if i := c.index(); i >= 0 {
		c.top = max(min(c.top, i), i-h+1)
	}
}

// step — курсор на соседнюю строку, где он бывает: d — вниз или вверх. До неё ещё
// далеко — экран листается.
func (c *cardState) step(d, h int) {
	i := c.index()
	if _, ok := c.seen(h); !ok { // курсор за краем: от края
		if i = c.top - 1; d < 0 {
			i = c.top + h
		}
	}
	to := -1
	for j := i + d; j >= 0 && j < len(c.lines); j += d {
		if c.lines[j].stop() {
			to = j
			break
		}
	}
	if to < c.top || to >= c.top+h {
		c.scroll(d, h)
	}
	if to >= c.top && to < c.top+h {
		c.cur = c.lines[to].key
	}
}

// scroll — листать на d строк.
func (c *cardState) scroll(d, h int) { c.top = max(min(c.top+d, len(c.lines)-h), 0) }

// cardKey — клавиша на экране row.
func (m model) cardKey(t *table, msg tea.KeyPressMsg, k string) (model, tea.Cmd) {
	if t.field != nil {
		return m.cellKey(t, msg, k) // tablefield.go
	}
	c, h := &t.card, m.layout().h
	line, seen := c.seen(h)
	switch k {
	case "esc", "backspace":
		m.err, m.focus = "", focusEditor
	case "up":
		c.step(-1, h)
	case "down":
		c.step(1, h)
	case "ctrl+up":
		for range TreeJump {
			c.step(-1, h)
		}
	case "ctrl+down":
		for range TreeJump {
			c.step(1, h)
		}
	case "pgup":
		c.scroll(1-h, h)
	case "pgdown":
		c.scroll(h-1, h)
	case "home", "shift+up", "end", "shift+down":
		d := len(c.lines)
		if k == "home" || k == "shift+up" {
			d = -d
		}
		c.scroll(d, h)
		for range c.lines { // к крайней из видных
			c.step(d/max(len(c.lines), 1), h)
		}
	case "enter":
		if seen && line.kind == cardProp {
			return m.editValue(t, line.name, "", true)
		}
	case "ctrl+enter":
		if seen {
			return m.cardOpen(t, line)
		}
	case "ctrl+z":
		if m.write() {
			return m.tableDo(t, tableOp{back: true})
		}
	case "ctrl+shift+z":
		if m.write() {
			return m.tableDo(t, tableOp{again: true})
		}
	}
	return m, nil
}

// cardOpen — открыть в новой вкладке файл из «used in» или ссылку в свойстве.
func (m model) cardOpen(t *table, line cardLine) (model, tea.Cmd) {
	if line.kind == cardProp {
		return m.openLink(t, line.name) // links.go
	}
	if line.kind != cardUsed || m.ed == nil || m.nvimDown {
		return m, nil
	}
	m.err = ""
	m = m.openNew(line.name)
	m.focus = focusEditor
	return m, m.saveTree()
}

// tabCard — Tab в поле панели: к соседнему свойству, как tabCell.
func (m model) tabCard(t *table, name string, d int) (model, tea.Cmd) {
	c := &t.card
	i := slices.IndexFunc(c.lines, func(x cardLine) bool { return x.kind == cardProp && x.name == name })
	for i += d; i >= 0 && i < len(c.lines) && c.lines[i].kind == cardProp; i += d {
		f := c.lines[i].name
		if strings.HasPrefix(f, database.FilePrefix) || t.rows[t.row].Locked[f] {
			continue
		}
		c.cur = c.lines[i].key
		c.show(m.layout().h)
		if t.db.KindOf(f) == database.Check {
			return m, nil
		}
		return m.editValue(t, f, "", true)
	}
	return m, nil
}

// ——— Мышь ———

// cardAt — строка экрана под мышью, если на ней бывает курсор.
func (m model) cardAt(t *table, x, y int) (cardLine, bool) {
	l := m.layout()
	i := t.card.top + y - 1
	if !l.open || m.menu || m.help || x < l.sideX || x >= l.sideX+l.sideW || y < 1 || y > l.h || i >= len(t.card.lines) || !t.card.lines[i].stop() {
		return cardLine{}, false
	}
	return t.card.lines[i], true
}

// cardClick — щелчок: курсор; второй — как Enter, с Ctrl — как Ctrl+Enter.
func (m model) cardClick(t *table, ms tea.Mouse) (model, tea.Cmd) {
	c := &t.card
	line, ok := m.cardAt(t, ms.X, ms.Y)
	if !ok {
		return m, nil
	}
	again := c.cur == line.key && time.Since(c.click) <= DoubleClick
	c.cur, c.click = line.key, time.Now()
	switch {
	case ms.Mod.Contains(tea.ModCtrl):
		c.click = time.Time{}
		return m.cardOpen(t, line)
	case again && line.kind == cardProp:
		c.click = time.Time{}
		return m.editValue(t, line.name, "", true)
	}
	return m, nil
}

// ——— Вид ———

// sideTitle — подписи экранов в верхней линии и где каждая.
func (m model) sideTitle(st theme.Styles, t *table, w int) (string, []viewSpan) {
	open := sideTabs[1]
	if t.side.row {
		open = sideTabs[0]
	}
	s, spans := nameRow(st, sideTabs, open, m.focus == focusSide)
	return fillLine(st, s, w), spans
}

// nameRow — подписи в верхней линии и где каждая. Открытая — на подложке, а с фокусом —
// тёмным по светлому.
func nameRow(st theme.Styles, names []string, open string, focus bool) (string, []viewSpan) {
	s, x := st.FrameLine(1), 1
	var spans []viewSpan
	for _, name := range names {
		on := lipgloss.NewStyle().Foreground(st.Gray[1])
		if name == open {
			if on = st.Selected.Background(st.MarkBg[theme.Inactive]); focus {
				on = lipgloss.NewStyle().Foreground(st.Bg).Background(st.Inverse)
			}
		}
		s += on.Render(" " + name + " ")
		spans = append(spans, viewSpan{name, x, x + len(name) + 2})
		x += len(name) + 2
	}
	return s, spans
}

// nameAt — подпись в столбце x.
func nameAt(spans []viewSpan, x int) (string, bool) {
	for _, s := range spans {
		if x >= s.x0 && x < s.x1 {
			return s.name, true
		}
	}
	return "", false
}

// sideTabAt — экран, по подписи которого щёлкнули.
func (m model) sideTabAt(t *table, x, y int) (string, bool) {
	l := m.layout()
	if y != 0 || !l.open || m.menu || m.help {
		return "", false
	}
	_, spans := m.sideTitle(m.st, t, l.sideW)
	return nameAt(spans, x-l.sideX)
}

// CardKeyMin — уже имена свойств не сжимаются.
const CardKeyMin = 8

// keyW — ширина имён свойств в панели шириной w.
func (c *cardState) keyW(w int) int {
	n := 0
	for _, x := range c.lines {
		if x.kind == cardProp {
			n = max(n, ansi.StringWidth(x.text))
		}
	}
	return min(n, max(w*2/5, CardKeyMin))
}

// place — где поле в панели шириной w: столбец, строка и ширина.
func (c *cardState) place(name string, w int) (x, y, fw int) {
	i := slices.IndexFunc(c.lines, func(l cardLine) bool { return l.kind == cardProp && l.name == name })
	x = c.keyW(w) + 2
	return x, i - c.top, max(w-x, 1)
}

// cardRows — экран: l.h строк по l.sideW знаков.
func (m model) cardRows(st theme.Styles, t *table, l layout) []string {
	c, w := &t.card, l.sideW
	cur, mark, kw := "", "", c.keyW(w)
	if m.focus == focusSide && t.field == nil {
		cur = c.cur
	}
	if !t.onName() {
		mark = "p:" + t.fieldName(t.col)
	}
	var out []string
	for i := c.top; i < len(c.lines) && len(out) < l.h; i++ {
		x := c.lines[i]
		out = append(out, m.cardRow(st, x, w, kw, x.stop() && x.key == cur, x.stop() && x.key == mark))
	}
	out = fitRows(out, w, l.h)
	if t.field != nil && t.field.side {
		out = m.fieldOverlay(st, t, m.fieldLayout(t), out)
	}
	return out
}

// cardRow — строка экрана; on — под курсором, marked — свойство столбца таблицы.
func (m model) cardRow(st theme.Styles, x cardLine, w, kw int, on, marked bool) string {
	bg := lipgloss.NewStyle()
	lead := " "
	if marked {
		bg = bg.Background(st.Tint[theme.Inactive])
	}
	if on {
		bg, lead = m.cursorStyle(st), theme.GlyphCursor
	}
	fg := func(s lipgloss.Style) lipgloss.Style { // под курсором всё яркое
		if on {
			return bg
		}
		return bg.Foreground(s.GetForeground())
	}
	room := max(w-2, 0)
	switch x.kind {
	case cardName:
		if !m.bigHeads() {
			return " " + lipgloss.NewStyle().Foreground(st.Title).Bold(true).Render(headText2(x.chars))
		}
		if id, ok := m.headPic(TitleScale, x.chars); ok {
			return " " + theme.PlaceholderRow(id, btoi(x.low), headCols(x.chars, TitleScale))
		}
		if x.low { // картинка ещё в пути
			return " " + lipgloss.NewStyle().Foreground(st.Title).Bold(true).Render(headText2(x.chars))
		}
	case cardFacts:
		right := ""
		if x.value != "" && ansi.StringWidth(x.value)+8 <= room {
			right = st.Header.Render("changed ") + st.Row.Render(x.value)
		}
		rw := lipgloss.Width(right)
		dir := ansi.Truncate(x.text, max(room-rw-2*btoi(rw > 0), 0), "…")
		return " " + st.Dim.Render(dir) + spaces(room-ansi.StringWidth(dir)-rw) + right
	case cardProp:
		key := ansi.Truncate(x.text, kw, "…")
		val := ansi.Truncate(x.value, max(w-kw-4, 0), "…")
		vs := st.Row
		if x.dim {
			vs = st.Dim
		}
		s := bg.Render(lead) + fg(st.Header).Render(key+spaces(kw-ansi.StringWidth(key)+2)) + fg(vs).Render(val)
		return s + bg.Render(spaces(w-lipgloss.Width(s)))
	case cardHead:
		n := room - ansi.StringWidth(x.text) - ansi.StringWidth(x.value) - 2
		return " " + st.Header.Render(x.text) + " " + joint(st, strings.Repeat("─", max(n, 0))) + " " + st.Dim.Render(x.value)
	case cardText:
		s := st.Row
		switch {
		case x.bold:
			s = lipgloss.NewStyle().Foreground(st.Title).Bold(true)
		case x.dim:
			s = st.Dim
		}
		return " " + s.Render(x.text)
	case cardUsed:
		s := fg(st.List.File)
		b := s.Render(lead)
		if ft, ok := typeOf(x.name); ok {
			is := s
			if !on {
				is = s.Foreground(iconColor(&st, ft))
			}
			b += m.markCells(ft.mark, is) + s.Render(" ")
		}
		used := lipgloss.Width(b)
		name := ansi.Truncate(x.text, max(w-used-1, 0), "…")
		dir := ""
		if left := w - used - ansi.StringWidth(name) - 3; left >= CardKeyMin {
			dir = ansi.Truncate(x.value, left, "…")
		}
		return b + s.Render(name+spaces(w-used-ansi.StringWidth(name)-ansi.StringWidth(dir)-1)) + fg(st.Dim).Render(dir) + s.Render(" ")
	}
	return ""
}

// cardHints — подсказки экрана; own — только они.
func (m model) cardHints(t *table) (h []theme.KeyHint, own bool) {
	if t.field != nil {
		return t.field.hints(), true
	}
	if len(t.card.lines) > 0 {
		h = append(h, theme.KeyHint{Key: "↑↓", Do: "move"})
	}
	switch line, ok := t.card.seen(m.layout().h); {
	case !ok:
	case line.kind == cardUsed:
		h = append(h, theme.KeyHint{Key: "ctrl+enter", Do: "open"})
	default:
		if m.write() && !strings.HasPrefix(line.name, database.FilePrefix) {
			h = append(h, theme.KeyHint{Key: "enter", Do: "edit"})
		}
		if r, ok := t.onScreen(); ok && valueLink(r.Values[line.name]) != "" {
			h = append(h, theme.KeyHint{Key: "ctrl+enter", Do: "open"})
		}
	}
	h = append(h, theme.KeyHint{Key: "ctrl+alt+←→", Do: "screen"})
	if m.write() {
		h = append(h, theme.KeyHint{Key: "ctrl+z", Do: "undo"}, theme.KeyHint{Key: "ctrl+shift+z", Do: "redo"})
	}
	return append(h, theme.KeyHint{Key: "esc", Do: "back"}), false
}
