package sheet

import (
	"slices"
	"strings"
	"time"
	"unicode"

	tea "charm.land/bubbletea/v2"

	"mos/internal/theme"
)

// Ввод в ячейке. Enter сохраняет, Esc оставляет как было, Tab сохраняет и правит
// соседнюю. Выделено несколько — Enter проходит их подряд: сверху вниз, столбец за
// столбцом.
//
// В формуле после «=», скобки, знака или запятой стрелки и мышь выбирают ячейку, с Shift —
// диапазон; можно и на другой странице.

// field — что вводится.
type field struct {
	page   string // чья это ячейка: на экране бывает другая страница
	c      Ref
	was    string
	text   []rune
	pos    int
	picked time.Time
	pick   *pick
	hint   int   // выбранная подсказка
	run    Range // правка подряд: выделенное; ноль — одна ячейка
	name   bool  // вводится имя страницы, а не ячейка
	err    string
}

// pick — выбираемый адрес: он стоит в тексте от from до to.
type pick struct {
	from, to int
	a, b     Ref
	page     string
}

// maxTyped — длиннее в ячейке не набирают.
const maxTyped = 8192

// open — править ячейку под курсором; typed — набранное сразу, оно заменяет прежнее.
func (t *Tab) open(typed string) {
	p := t.now()
	c := p.anchor(t.cur)
	if p.arrayAt(c) {
		t.note = errArray.Error()
		return
	}
	f := &field{page: t.page, c: c, was: t.doc.edit(p, c), picked: time.Now()}
	if f.text = []rune(f.was); typed != "" {
		f.text = []rune(typed)
	}
	f.pos = len(f.text)
	t.field = f
	t.follow()
}

// openName — править имя страницы.
func (t *Tab) openName() {
	f := &field{page: t.page, was: t.page, text: []rune(t.page), name: true, picked: time.Now()}
	f.pos = len(f.text)
	t.field = f
}

// save — записать набранное; ok — false: не вышло, поле открыто, рядом — почему.
func (t *Tab) save() (cmd tea.Cmd, ok bool) {
	f := t.field
	s := string(f.text)
	t.show(f.page)
	if s != f.was {
		var err error
		if f.name {
			name := strings.TrimSpace(s)
			if err = t.doc.nameError(f.page, name); err == nil {
				cmd = t.arrange(func(b *Book) error { return b.renamePage(f.page, name) }, func(t *Tab) {
					if t.page == f.page {
						was := t.place
						t.show(name)
						t.place = was
					}
				})
			}
		} else {
			cmd, err = t.edit(func(b *Book) error { return b.enter(b.page(f.page), f.c, s) })
			if t.typed = (Ref{}); err == nil && strings.HasPrefix(s, "=") {
				t.typed = f.c
			}
		}
		if err != nil {
			f.err = err.Error()
			return cmd, false
		}
	}
	t.field = nil
	return cmd, true
}

// Finish — из листа уходят: набранное сохраняется. ok — false: сохранить нельзя.
func (t *Tab) Finish() (cmd tea.Cmd, ok bool) {
	first := t.finish()
	t.win, t.ask = nil, ""
	if t.clash != nil { // пока не решено, чей файл, своей правки на диске нет
		return first, false
	}
	if t.field == nil {
		return first, true
	}
	cmd, ok = t.save()
	return tea.Batch(first, cmd), ok
}

// Typing — в листе что-то вводят.
func (t *Tab) Typing() bool { return t.field != nil }

// next — ячейка правки подряд после c.
func (t *Tab) next(run Range, c Ref) (Ref, bool) {
	p := t.now()
	for {
		if c.Row++; c.Row > run.B.Row {
			if c = (Ref{c.Col + 1, run.A.Row}); c.Col > run.B.Col {
				return c, false
			}
		}
		if p.anchor(c) == c && !p.hidRows[c.Row] && !p.hidCols[c.Col] && !p.arrayAt(c) {
			return c, true
		}
	}
}

// runRange — что править подряд: у столбца или строки целиком — только до конца данных.
func (t *Tab) runRange() Range {
	r, end := t.selected(), t.now().last()
	if t.whole == Columns {
		r.B.Row = end.Row
	} else if t.whole == Rows {
		r.B.Col = end.Col
	}
	return r
}

// openRun — правка подряд по выделенному.
func (t *Tab) openRun() {
	run := t.runRange()
	c := run.A
	if p := t.now(); p.arrayAt(c) || p.hidRows[c.Row] || p.hidCols[c.Col] {
		var ok bool
		if c, ok = t.next(run, c); !ok {
			return
		}
	}
	t.whole = Cells
	t.moveTo(c, false)
	if t.open(""); t.field != nil {
		t.field.run = run
	}
}

// fieldKey — клавиша, пока вводят.
func (t *Tab) fieldKey(msg tea.KeyPressMsg, k string) tea.Cmd {
	f := t.field
	list := f.hints()
	f.err = ""
	switch k {
	case "esc":
		t.field = nil
		t.show(f.page)
		t.follow()
		return nil
	case "enter":
		if len(list) > 0 {
			f.accept(list)
			return nil
		}
		cmd, ok := t.save()
		if ok && f.run != (Range{}) {
			if c, more := t.next(f.run, f.c); more {
				t.moveTo(c, false)
				if t.open(""); t.field != nil {
					t.field.run = f.run
				}
			}
		}
		return cmd
	case "tab", "shift+tab":
		if f.name {
			return nil
		}
		if len(list) > 0 {
			f.accept(list)
			return nil
		}
		cmd, ok := t.save()
		if !ok {
			return nil
		}
		d := 1
		if k == "shift+tab" {
			d = -1
		}
		if to := t.now().moved(t.cur, d, 0); to != t.cur {
			t.moveTo(to, false)
			t.open("")
		}
		return cmd
	case "ctrl+v":
		return t.askPaste()
	}
	if dc, dr, more, ok := arrow(k); ok {
		switch {
		case f.canPick():
			t.pickMove(dc, dr, more)
			return nil
		case len(list) > 0 && dr != 0:
			n := len(list)
			f.hint = (min(f.hint, n-1) + dr/max(dr, -dr) + n) % n
			return nil
		case dr != 0:
			return nil
		}
	}
	text, pos, ok := theme.EditCaret(msg, f.text, f.pos, maxTyped)
	if ok {
		f.text, f.pos, f.picked, f.pick, f.hint = text, pos, time.Now(), nil, 0
	}
	return nil
}

// arrow — стрелка: куда и на сколько; more — с Shift.
func arrow(k string) (dc, dr int, more, ok bool) {
	n := 1
	k, more = strings.CutPrefix(strings.Replace(k, "ctrl+shift+", "shift+ctrl+", 1), "shift+")
	if rest, jump := strings.CutPrefix(k, "ctrl+"); jump {
		k, n = rest, Step
	}
	switch k {
	case "up":
		return 0, -n, more, true
	case "down":
		return 0, n, more, true
	case "left":
		return -n, 0, more, true
	case "right":
		return n, 0, more, true
	}
	return 0, 0, false, false
}

// ——— Выбор адреса ———

// formula — вводится формула.
func (f *field) formula() bool { return !f.name && len(f.text) > 0 && f.text[0] == '=' }

// canPick — у каретки ждут адрес: стрелки его выбирают.
func (f *field) canPick() bool {
	if !f.formula() || f.pos == 0 {
		return false
	}
	if f.pick != nil {
		return f.pos == f.pick.to
	}
	if f.pos < len(f.text) && (wordRune(f.text[f.pos]) || f.text[f.pos] == '$') {
		return false
	}
	before := f.text[:f.pos]
	if n := strings.Count(string(before), `"`); n%2 != 0 { // внутри текста
		return false
	}
	i := len(before) - 1
	for i > 0 && before[i] == ' ' {
		i--
	}
	return strings.ContainsRune("=(,+-*/^&<>:", before[i])
}

// pickMove — стрелка, пока ждут адрес.
func (t *Tab) pickMove(dc, dr int, more bool) {
	f, p := t.field, t.now()
	at, from := t.cur, t.cur
	if t.page == f.page {
		at, from = f.c, f.c
	}
	if f.pick != nil && f.pick.page == t.page {
		at, from = f.pick.b, f.pick.a
	}
	to := p.moved(at, dc, dr)
	if !more || f.pick == nil {
		from = to
	}
	t.pickAt(from, to)
}

// pickAt — вписать адрес от a до b.
func (t *Tab) pickAt(a, b Ref) {
	f := t.field
	if f.pick == nil {
		f.pick = &pick{from: f.pos, to: f.pos}
	}
	k := f.pick
	s := span(a, b).String()
	if t.page != f.page {
		s = quotePage(t.page) + "!" + s
	}
	f.text = slices.Concat(f.text[:k.from], []rune(s), f.text[k.to:])
	k.a, k.b, k.page, k.to = a, b, t.page, k.from+len([]rune(s))
	f.pos, f.picked = k.to, time.Now()
	t.reveal(b)
}

// ——— Подсказки функций ———

// hintFn — функция и что ей нужно.
type hintFn struct{ name, args string }

var hintFns = []hintFn{{"SUM", "range"}, {"AVERAGE", "range"}, {"MIN", "range"}, {"MAX", "range"}, {"COUNT", "range"},
	{"IF", "condition, then, else"}, {"ROUND", "number, decimals"}, {"SUMIF", "range, condition, sum range"},
	{"COUNTIF", "range, condition"}, {"TODAY", ""}}

// typedWord — слово перед кареткой, если на его месте может стоять функция.
func (f *field) typedWord() string {
	if !f.formula() || f.pick != nil || f.pos < len(f.text) && (wordRune(f.text[f.pos]) || f.text[f.pos] == '(') {
		return ""
	}
	i := f.pos
	for i > 1 && unicode.IsLetter(f.text[i-1]) {
		i--
	}
	if i == f.pos || !strings.ContainsRune("=(,+-*/^&<> ", f.text[i-1]) || strings.Count(string(f.text[:i]), `"`)%2 != 0 {
		return ""
	}
	return strings.ToUpper(string(f.text[i:f.pos]))
}

// hints — функции, которые начинаются с набранного.
func (f *field) hints() []hintFn {
	w := f.typedWord()
	if w == "" {
		return nil
	}
	var out []hintFn
	for _, h := range hintFns {
		if strings.HasPrefix(h.name, w) {
			out = append(out, h)
		}
	}
	return out
}

// accept — вписать выбранную функцию со скобкой.
func (f *field) accept(list []hintFn) {
	h := list[min(f.hint, len(list)-1)]
	from := f.pos - len([]rune(f.typedWord()))
	s := h.name + "("
	if h.args == "" {
		s += ")"
	}
	f.text = slices.Concat(f.text[:from], []rune(s), f.text[f.pos:])
	f.pos, f.picked, f.hint = from+len(s), time.Now(), 0
}

// about — что нужно функции, в скобках которой каретка.
func (f *field) about() string {
	if !f.formula() {
		return ""
	}
	name := strings.ToUpper(inside(string(f.text[:f.pos]), len(string(f.text[:f.pos]))))
	for _, h := range hintFns {
		if h.name == name && h.args != "" {
			return h.name + "(" + h.args + ")"
		}
	}
	return ""
}

// ——— Буфер обмена ———

// copied — что скопировано из листа последним: общий для всех листов, как и сам буфер.
var copied *clip

// copy — выделенное в буфер обмена; cut — и очистить.
func (t *Tab) copy(cut bool) tea.Cmd {
	k, ok := t.doc.copyCells(t.now(), t.selected(), cut)
	if !ok {
		t.note = "too many cells to copy"
		return nil
	}
	cmd := t.env.Copy(k.Text)
	if cut {
		r, page := t.selected(), t.page
		wiped, err := t.edit(func(b *Book) error { return b.wipe(b.page(page), r) })
		if err != nil {
			t.note = err.Error()
			return nil
		}
		cmd = tea.Batch(cmd, wiped)
	}
	copied = k
	return cmd
}

// askPaste — прочитать буфер обмена и вставить туда, где сейчас курсор.
func (t *Tab) askPaste() tea.Cmd {
	f, page, r := t.field, t.page, t.selected()
	return func() tea.Msg {
		text, err := t.env.Paste()
		return t.reply(func(t *Tab) tea.Cmd {
			switch {
			case err != nil:
				t.note = "paste: " + theme.Safe(err.Error())
			case t.doc == nil || t.field != f || t.page != page || f == nil && t.selected() != r: // успели уйти
			default:
				return t.Paste(text)
			}
			return nil
		})
	}
}

// Paste — вставить text: в поле, если вводят, иначе — ячейками.
func (t *Tab) Paste(text string) tea.Cmd {
	if text == "" || t.doc == nil {
		return nil
	}
	if f := t.field; f != nil {
		now, pos, ok := theme.PasteText(text, f.text, f.pos, maxTyped)
		if !ok {
			t.note = "not pasted: too long"
			return nil
		}
		f.text, f.pos, f.picked, f.pick = now, pos, time.Now(), nil
		return nil
	}
	if !t.editable() || t.onPages || t.none {
		return nil
	}
	k, own := copied, copied != nil && strings.TrimRight(strings.ReplaceAll(text, "\r\n", "\n"), "\n") == strings.TrimRight(copied.Text, "\n")
	if !own {
		k = foreign(text)
	}
	r := t.selected()
	if t.whole != Cells { // одна ячейка заполнила бы весь столбец до края листа
		end := t.now().last()
		r.B = Ref{min(r.B.Col, max(end.Col, r.A.Col)), min(r.B.Row, max(end.Row, r.A.Row))}
	}
	var to Range
	page, shown := t.page, t.doc
	cmd, err := t.edit(func(b *Book) error {
		at, err := b.paste(b.page(page), r, k, own)
		if b == shown {
			to = at
		}
		return err
	})
	if err != nil {
		t.note = err.Error()
	} else {
		t.whole, t.cur, t.mark = Cells, to.A, to.B
		t.follow()
	}
	return cmd
}
