package main

import (
	"slices"
	"strings"
	"time"
	"unicode"

	tea "charm.land/bubbletea/v2"

	"mos/internal/board"
	"mos/internal/theme"
)

// Набор текста на доске: карточка, название группы, подпись стрелки. Без Neovim: своё
// поле с кареткой, выделением и отменой; у карточки — на несколько строк. Рисует его
// кадр доски (boarddraw.go). Вышли из поля — вся правка — один шаг отмены на доске.
//
// После [[ — список файлов, как в заметке: ↑↓ и Enter, Esc закрывает только его.

const (
	BoardTextMax = 20000 // знаков в карточке
	BoardNameMax = 200   // в названии и подписи
)

// boardField — открытое поле: у чего текст (одно из card, group, arrow) и каретка.
type boardField struct {
	card  *board.Card
	group *board.Group
	arrow *board.Arrow
	made  bool         // вещи на доске ещё нет
	link  *board.Arrow // стрелка, с которой карточка появится

	text   []rune
	was    string
	pos    int // каретка
	from   int // другой конец выделения; pos — его нет
	goal   int // столбец, который держат ↑ и ↓; -1 — нет
	picked time.Time

	undo, redo []fieldStep
	run        string // чем занята последняя правка: набор слова — один шаг

	before, during boardView // вид до правки и её собственный
	turned         bool      // вид меняли ради неё

	offers []string // файлы к имени после [[
	offer  int
	shut   int // список для [[ на этом месте закрыли; -1 — нет
}

type fieldStep struct {
	text      []rune
	pos, from int
}

// oneLine — поле в одну строку: название или подпись.
func (f *boardField) oneLine() bool { return f.card == nil }

func (f *boardField) id() string {
	switch {
	case f.card != nil:
		return f.card.ID
	case f.group != nil:
		return f.group.ID
	}
	return f.arrow.ID
}

// put — набранное на доске d. Вещи там уже нет — она появится снова: набранное не
// пропадает.
func (f *boardField) put(d *board.Board) {
	text := string(f.text)
	switch {
	case f.card != nil:
		if c := d.Card(f.card.ID); c != nil && !f.made {
			c.Text = text
			d.Raise([]string{c.ID})
			return
		}
		c := *f.card
		c.Text = text
		id := d.AddCard(c)
		if f.link != nil && d.Has(f.link.From) {
			a := *f.link
			a.To = id
			d.AddArrow(a)
		}
	case f.group != nil:
		if g := d.Group(f.group.ID); g != nil && !f.made {
			g.Name = text
			return
		}
		g := *f.group
		g.Name = text
		d.AddGroup(g)
	default:
		if a := d.Arrow(f.arrow.ID); a != nil {
			a.Text = text
		}
	}
}

// boardOpen — открыть поле. Карточка и подпись правятся в обычном размере.
func (m *model) boardOpen(b *boardTab, f *boardField) tea.Cmd {
	m.err = ""
	switch {
	case f.card != nil:
		f.was = f.card.Text
	case f.group != nil:
		f.was = f.group.Name
	default:
		f.was = f.arrow.Text
	}
	f.text = []rune(f.was)
	f.pos, f.from, f.goal, f.shut = len(f.text), len(f.text), -1, -1
	f.picked, f.before = time.Now(), b.view
	b.field, b.menu, b.press, b.hover = f, nil, boardPress{}, boardHit{}
	b.touch()
	b.pick(f.id())
	if fr, ok := m.boardFrameNow(); ok {
		if f.group == nil && b.view.Zoom != 1 {
			at := fr.middle()
			if r, ok := b.fieldRect(fr, m.boardPic.art); ok {
				at = r.Mid()
			}
			b.zoomTo(fr, 1, at)
			fr.view = b.view
		}
		b.reveal(fr, m.boardPic.art)
	}
	f.during, f.turned = b.view, b.view != f.before
	return m.startTick()
}

// middle — середина картинки.
func (f boardFrame) middle() board.Vec {
	w, h := f.size()
	return board.Vec{X: w / 2, Y: h / 2}
}

// boardFinish — закрыть поле и сохранить набранное. Пустая карточка исчезает.
func (m model) boardFinish(b *boardTab) tea.Cmd {
	f := b.field
	if f == nil || b.err != "" { // файл вдруг не разобрать: набранное ждёт, пока его исправят
		return nil
	}
	f.text = []rune(strings.TrimRight(string(f.text), " \n"))
	if f.oneLine() {
		f.text = []rune(strings.TrimSpace(string(f.text)))
	}
	b.field, b.press = nil, boardPress{}
	b.touch()
	if f.turned && b.view == f.during { // сам человек вид не менял
		b.view = f.before
	}
	id, empty := f.id(), len(f.text) == 0
	switch {
	case f.card != nil && empty && f.made:
		b.prune()
		return nil
	case f.card != nil && empty:
		return m.boardAct(b, boardOp{change: func(d *board.Board) { d.Remove([]string{id}) }, field: f})
	case string(f.text) == f.was && !f.made:
		return nil
	}
	cmd := m.boardAct(b, boardOp{change: f.put, field: f})
	if b.data.Has(id) {
		b.pick(id)
	}
	return cmd
}

// boardTyping — на доске набирают текст.
func (m model) boardTyping() bool {
	b := m.boardUnder()
	return b != nil && b.field != nil
}

// ——— Строки ———

// lines — строки поля, как на экране.
func (f *boardField) lines() []board.Line {
	if f.oneLine() {
		return []board.Line{{From: 0, To: len(f.text)}}
	}
	return board.Wrap(f.text, board.TextW(f.card.W))
}

// spotOf — строка и столбец знака pos.
func spotOf(text []rune, lines []board.Line, pos int) (row, col int) {
	for row = len(lines) - 1; row > 0 && lines[row].From > pos; row-- {
	}
	return row, runesW(text[lines[row].From:pos])
}

// lead — сколько знаков пусто слева от строки row: у карточки по центру.
func (f *boardField) lead(lines []board.Line, row int) int {
	if f.oneLine() {
		return 0
	}
	return f.card.Align.Lead(f.text, lines[min(max(row, 0), len(lines)-1)], board.TextW(f.card.W))
}

// posAt — знак в строке row у столбца col.
func posAt(text []rune, lines []board.Line, row, col int) int {
	row = min(max(row, 0), len(lines)-1)
	l := lines[row]
	end := l.To
	if row < len(lines)-1 && !l.Hard && end > l.From { // за последним знаком — уже следующая строка
		end--
	}
	x, i := 0, l.From
	for ; i < end; i++ {
		w := board.RuneW(text[i])
		if x+w > col {
			break
		}
		x += w
	}
	return i
}

// wordAt — конец слова в сторону d от pos.
func wordAt(text []rune, pos, d int) int {
	at := func(i int) rune {
		if d < 0 {
			return text[i-1]
		}
		return text[i]
	}
	in := func(i int) bool { return d < 0 && i > 0 || d > 0 && i < len(text) }
	word := func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' }
	i := pos
	for in(i) && unicode.IsSpace(at(i)) {
		i += d
	}
	if !in(i) {
		return i
	}
	kind := word(at(i))
	for in(i) && !unicode.IsSpace(at(i)) && word(at(i)) == kind {
		i += d
	}
	return i
}

// ——— Правка ———

func (f *boardField) limit() int {
	if f.oneLine() {
		return BoardNameMax
	}
	return BoardTextMax
}

func (f *boardField) marked() (from, to int) { return min(f.pos, f.from), max(f.pos, f.from) }

// change — text[from:to] заменить на r; run — чем занята правка: одинаковые подряд — один
// шаг отмены.
func (f *boardField) change(from, to int, r []rune, run string) bool {
	if len(r) > to-from && len(f.text)-(to-from)+len(r) > f.limit() { // длиннее из файла — укоротить можно
		return false
	}
	if run == "" || run != f.run {
		f.undo = append(f.undo, fieldStep{f.text, f.pos, f.from})
	}
	f.redo, f.run = nil, run
	f.text = slices.Concat(f.text[:from], r, f.text[to:]) // прежний текст цел: он в отмене
	f.pos = from + len(r)
	f.from = f.pos
	return true
}

// insert — r вместо выделенного.
func (f *boardField) insert(r []rune, run string) bool {
	from, to := f.marked()
	return f.change(from, to, r, run)
}

func (f *boardField) step(from, to *[]fieldStep) {
	if n := len(*from); n > 0 {
		*to = append(*to, fieldStep{f.text, f.pos, f.from})
		s := (*from)[n-1]
		*from = (*from)[:n-1]
		f.text, f.pos, f.from = s.text, s.pos, s.from
	}
	f.run = ""
}

// clean — вставленный текст: без управляющих знаков, а в поле из одной строки — и без
// переводов строк.
func (f *boardField) clean(s string) []rune {
	return cleanText(s, f.oneLine())
}

func cleanText(s string, oneLine bool) []rune {
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
	s = strings.ReplaceAll(s, "\t", "    ")
	return []rune(strings.Map(func(r rune) rune {
		switch {
		case r == '\n' && oneLine:
			return ' '
		case r != '\n' && (unicode.IsControl(r) || r == unicode.ReplacementChar):
			return -1
		}
		return r
	}, s))
}

// boardFieldKey — клавиша, пока набирают.
func (m model) boardFieldKey(b *boardTab, msg tea.KeyPressMsg, k string) (model, tea.Cmd) {
	f := b.field
	m.err = ""
	if len(f.offers) > 0 {
		switch k {
		case "esc":
			f.shut, _, _ = f.linkName()
			f.offers = nil
			return m, nil
		case "up", "down":
			n := len(f.offers)
			f.offer = (f.offer + map[string]int{"up": n - 1, "down": 1}[k]) % n
			return m, nil
		case "enter", "tab":
			m.takeOffer(f)
			return m, m.boardTyped(b)
		}
	}
	lines := f.lines()
	row, col := spotOf(f.text, lines, f.pos)
	goal := -1
	key := strings.TrimPrefix(k, "shift+")
	if strings.HasPrefix(k, "ctrl+shift+") {
		key = "ctrl+" + strings.TrimPrefix(k, "ctrl+shift+")
	}
	mark, to := key != k, -1
	start, end := f.marked()
	switch key {
	case "left":
		if to = max(f.pos-1, 0); start < end && !mark {
			to = start
		}
	case "right":
		if to = min(f.pos+1, len(f.text)); start < end && !mark {
			to = end
		}
	case "ctrl+left":
		to = wordAt(f.text, f.pos, -1)
	case "ctrl+right":
		to = wordAt(f.text, f.pos, 1)
	case "up", "down":
		if goal = f.goal; goal < 0 {
			goal = f.lead(lines, row) + col
		}
		switch d := map[string]int{"up": -1, "down": 1}[key]; {
		case row+d < 0:
			to = 0
		case row+d >= len(lines):
			to = len(f.text)
		default:
			to = posAt(f.text, lines, row+d, goal-f.lead(lines, row+d))
		}
	case "home":
		to = lines[row].From
	case "end":
		to = posAt(f.text, lines, row, 1<<30)
	case "ctrl+home":
		to = 0
	case "ctrl+end":
		to = len(f.text)
	}
	if to >= 0 {
		if f.pos, f.goal, f.run = to, goal, ""; !mark {
			f.from = to
		}
		return m, m.boardTyped(b)
	}
	f.goal = -1
	switch k {
	case "esc":
		return m, m.boardFinish(b)
	case "enter", "shift+enter":
		if f.oneLine() {
			return m, m.boardFinish(b)
		}
		f.insert([]rune{'\n'}, "")
	case "backspace", "delete", "shift+backspace":
		if start == end {
			if k == "delete" {
				end = min(end+1, len(f.text))
			} else {
				start = max(start-1, 0)
			}
		}
		if start < end {
			f.change(start, end, nil, k)
		}
	case "ctrl+backspace", "alt+backspace":
		if len(f.text) > 0 {
			f.change(0, len(f.text), nil, "")
		}
	case "ctrl+delete":
		f.change(f.pos, wordAt(f.text, f.pos, 1), nil, "")
	case "ctrl+a":
		f.from, f.pos, f.run = 0, len(f.text), ""
	case "ctrl+z":
		f.step(&f.undo, &f.redo)
	case "ctrl+shift+z":
		f.step(&f.redo, &f.undo)
	case "ctrl+c", "ctrl+x":
		if start == end {
			return m, nil
		}
		s := string(f.text[start:end])
		if k == "ctrl+x" {
			f.change(start, end, nil, "")
		}
		return m, tea.Batch(copyText(s), m.boardTyped(b))
	case "ctrl+v":
		return m, pasteBoard(m.boardPasteHere(b, ""))
	default:
		if msg.Text == "" || msg.Mod&(tea.ModCtrl|tea.ModAlt) != 0 {
			return m, nil
		}
		if !f.insert(f.clean(msg.Text), "type") {
			m.err = "text is too long"
		}
		if msg.Text == " " { // слово кончилось: следующее — новый шаг
			f.run = ""
		}
	}
	return m, m.boardTyped(b)
}

// boardTyped — в поле что-то изменилось: каретка горит и видна, список файлов — к новому
// имени.
func (m *model) boardTyped(b *boardTab) tea.Cmd {
	f := b.field
	if f == nil {
		return nil
	}
	m.now = time.Now()
	f.picked = m.now.Add(-theme.BlinkOff)
	b.touch()
	if fr, ok := m.boardFrameNow(); ok {
		same := b.view == f.during
		b.reveal(fr, m.boardPic.art)
		if same {
			f.turned = f.turned || b.view != f.during
			f.during = b.view
		}
	}
	at, name, ok := f.linkName()
	if !ok || at == f.shut || m.files == nil {
		if f.offers = nil; !ok {
			f.shut = -1
		}
	} else {
		f.offers, f.offer = m.files.search(name, m.boardPath(b), OfferMax), 0
	}
	return m.startTick()
}

// linkName — имя, которое набирают после [[; at — где оно начинается.
func (f *boardField) linkName() (at int, name string, ok bool) {
	if f.oneLine() || f.pos != f.from {
		return -1, "", false
	}
	for i := f.pos - 1; i > 0; i-- {
		switch r := f.text[i]; {
		case r == '[' && f.text[i-1] == '[':
			return i + 1, string(f.text[i+1 : f.pos]), true
		case strings.ContainsRune("[]|#\n", r):
			return -1, "", false
		}
	}
	return -1, "", false
}

// takeOffer — выбранное имя — в текст.
func (m model) takeOffer(f *boardField) {
	at, _, ok := f.linkName()
	if !ok {
		return
	}
	name := []rune(m.files.nameTo(f.offers[f.offer]))
	rest := string(f.text[f.pos:min(f.pos+2, len(f.text))])
	if rest != "]]" {
		name = append(name, ']', ']')
	}
	f.change(at, f.pos, name, "")
	if rest == "]]" {
		f.pos += 2
		f.from = f.pos
	}
	f.offers = nil
}

// ——— Место на экране ———

// fieldRect — где на картинке то, что правят.
func (b *boardTab) fieldRect(f boardFrame, names *graphNames) (board.Rect, bool) {
	d, x := b.now(), b.field
	switch {
	case x.card != nil:
		for i, c := range d.Cards {
			if c.ID == x.id() || x.made && i == len(d.Cards)-1 {
				return f.rect(b.rects[i]), true
			}
		}
	case x.group != nil:
		g := *x.group
		g.Name = string(x.text)
		r, _ := f.nameField(g, names)
		return r, true
	default:
		if a := d.Arrow(x.arrow.ID); a != nil {
			if path, ok := f.arrowPath(d, *a); ok {
				r, _ := f.labelField(*a, path, names)
				return r, true
			}
		}
	}
	return board.Rect{}, false
}

// caretRect — где каретка на картинке.
func (b *boardTab) caretRect(f boardFrame, names *graphNames) (board.Rect, bool) {
	r, ok := b.fieldRect(f, names)
	x := b.field
	if !ok {
		return r, false
	}
	cw, ch := f.scale()
	left, top := r.X+board.Pad*cw, r.Y+0.5*ch
	if x.oneLine() {
		cw = names.charW(int(r.H + 0.5))
		left, top, ch = r.X, r.Y, r.H
	}
	lines := x.lines()
	row, col := spotOf(x.text, lines, x.pos)
	return board.Rect{X: left + float64(x.lead(lines, row)+col)*cw, Y: top + float64(row)*ch, W: 1, H: ch}, true
}

// reveal — сдвинуть поле, чтобы то, что правят, было видно: целиком, а не влезает — каретка.
func (b *boardTab) reveal(f boardFrame, names *graphNames) {
	w, h := f.size()
	x, y := f.scale()
	edge := board.Vec{X: 2 * float64(f.cw), Y: float64(f.ch)}
	into := func(r board.Rect, ok bool) {
		if !ok || r.W > w-2*edge.X || r.H > h-2*edge.Y {
			return
		}
		dx := max(edge.X-r.X, 0) + min(w-edge.X-r.X-r.W, 0)
		dy := max(edge.Y-r.Y, 0) + min(h-edge.Y-r.Y-r.H, 0)
		b.view.X -= dx / x
		b.view.Y -= dy / y
		f.view = b.view
	}
	into(b.fieldRect(f, names))
	into(b.caretRect(f, names))
}

// fieldAt — знак поля под точкой картинки p; ok — точка в самом поле.
func (b *boardTab) fieldAt(f boardFrame, names *graphNames, p board.Vec) (pos int, ok bool) {
	r, ok := b.fieldRect(f, names)
	if !ok {
		return 0, false
	}
	x := b.field
	cw, ch := f.scale()
	left, top := r.X+board.Pad*cw, r.Y+0.5*ch
	if x.oneLine() {
		cw = names.charW(int(r.H + 0.5))
		left, top, ch = r.X, r.Y, r.H
	}
	lines := x.lines()
	row := int((p.Y - top) / ch)
	if p.Y < top {
		row = 0
	}
	return posAt(x.text, lines, row, max(int((p.X-left)/cw+0.5)-x.lead(lines, row), 0)), r.Grow(float64(f.cw)/2, float64(f.ch)/4).Has(p)
}
