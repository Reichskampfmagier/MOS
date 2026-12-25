package main

import (
	"slices"

	tea "charm.land/bubbletea/v2"

	"magicos/internal/database"
)

// Столбец таблицы тянут за заголовок. Он сразу встаёт туда, где мышь, соседи
// расступаются; тот же порядок виден в боковом меню. Отпустили — место
// записывается в вид одним действием, Esc возвращает как было. Имя всегда первое.
//
// В боковом меню показанный столбец тянут за его строку, и выглядит это как в
// дереве: место показывает линия, а переезжает столбец, когда отпустили. Щелчок по ней
// срабатывает, когда кнопку отпустили: до этого не ясно, щелчок ли это.

// colPull — столбец, который тянут.
type colPull struct {
	field string
	from  int // каким по счёту он был и каким стоит сейчас
	at    int
	moved bool // уже сдвигали: пока нет, это просто щелчок
	side  bool // тянут в боковом меню: at меняется, только когда отпустят
	x, y  int  // мышь
}

// pullAt — столбец, за заголовок которого взялась мышь; 0 — ни за какой. Как и
// ширину, порядок меняют только в write.
func (m model) pullAt(x, y int) int {
	t, l := m.drawnTable(), m.layout()
	if t == nil || l.small || l.inSide(x) || m.menu || !m.set.Write || y != 1 || x < l.editX || x >= l.editX+l.editW {
		return 0
	}
	for _, s := range t.spans(l.editW) {
		if x >= l.editX+s.x && x < l.editX+s.x+s.w {
			return s.col
		}
	}
	return 0
}

// pullColumn — взялись за столбец col.
func (t *table) pullColumn(col int) {
	t.ask = ""
	t.pull = &colPull{field: t.fields[col-1].Name, from: col, at: col}
}

// pullTo — мышь в столбце x окна: тянут туда. Сосед пропускает, когда после
// обмена мышь останется над тем, что тянут, — иначе они менялись бы местами на
// каждое движение.
func (m model) pullTo(t *table, x int) {
	l, p := m.layout(), t.pull
	x -= l.editX
	name := t.spans(l.editW)[0].w + 1
	start := name
	for c := 1 + t.left; c < p.at; c++ {
		start += t.widths[c] + 3
	}
	w := t.widths[p.at] + 2
	for p.at < len(t.fields) && x > start+w {
		next := t.widths[p.at+1] + 3
		if x < start+next {
			break
		}
		t.shift(p.at, p.at+1)
		start += next
	}
	for p.at > 1+t.left && x < start {
		prev := start - t.widths[p.at-1] - 3
		if x >= prev+w {
			break
		}
		t.shift(p.at, p.at-1)
		start = prev
	}
	switch { // у края — туда, что спрятано прокруткой: по столбцу за движение
	case x < name && p.at == 1+t.left && t.left > 0:
		t.shift(p.at, p.at-1)
	case x >= l.editW-1 && p.at < len(t.fields):
		t.shift(p.at, p.at+1)
	}
}

// sidePullTo — мышь тянет строку столбца в меню. Как в дереве: пока не отпустили,
// всё стоит, а «>>» и линия показывают, куда столбец ляжет (treemarks.go).
func (m model) sidePullTo(t *table, ms tea.Mouse) {
	h, p := m.layout().h, t.pull
	p.moved = p.moved || ms.Y != p.y || !m.layout().inSide(ms.X)
	p.x, p.y = ms.X, ms.Y
	switch rows := len(t.sideRows(true)); { // у края меню прокручивается: по строке за движение
	case !p.moved:
	case ms.Y <= 1 && t.side.top > 0:
		t.side.top--
	case ms.Y >= h && t.side.top+h < rows:
		t.side.top++
	}
}

// sidePlace — каким по счёту станет столбец, если отпустить его сейчас, и над
// какой строкой меню он ляжет. Выше показанных столбцов — первым, ниже —
// последним; мимо меню и на своём месте — никуда.
func (m model) sidePlace(t *table) (to, gap int, ok bool) {
	p, l := t.pull, m.layout()
	if p == nil || !p.side || !l.inSide(p.x) {
		return 0, 0, false
	}
	at := t.side.top + max(min(p.y, l.h), 1) - 1
	rows := t.sideRows(true)
	for c := 1; c <= len(t.fields); c++ {
		top := slices.IndexFunc(rows, func(r sideRow) bool { return r.key == "c:"+t.fields[c-1].Name })
		if top < 0 {
			return 0, 0, false // раздел свёрнут
		}
		end := top + 1 // раскрытый — вместе со своими строками
		for end < len(rows) && rows[end].depth > 1 {
			end++
		}
		if to = c; c < p.from {
			gap = top
		} else {
			gap = end
		}
		if at < end {
			break
		}
	}
	return to, gap, to != p.from
}

// sideRelease — столбец в меню отпустили; мышь со строки не уходила — это щелчок.
func (m model) sideRelease(t *table) (model, tea.Cmd) {
	p := t.pull
	if !p.moved {
		t.pull = nil
		rows := t.sideRows(true)
		if i := slices.IndexFunc(rows, func(r sideRow) bool { return r.key == "c:"+p.field }); i >= 0 {
			return m.sideEnter(t, rows[i])
		}
		return m, nil
	}
	if to, _, ok := m.sidePlace(t); ok {
		p.at = to
	}
	return m.dropColumn(t)
}

// shift — столбец from на экране встаёт на место to; курсор остаётся в своём.
func (t *table) shift(from, to int) {
	if from == to {
		return
	}
	t.fields = placed(t.fields, from-1, to-1)
	t.kinds = placed(t.kinds, from-1, to-1)
	t.widths = placed(t.widths, from, to)
	switch {
	case t.col == from:
		t.col = to
	case from < t.col && t.col <= to:
		t.col--
	case to <= t.col && t.col < from:
		t.col++
	}
	if t.pull != nil {
		t.pull.at, t.pull.moved = to, true
	}
}

// placed — список, где элемент from стоит на месте to.
func placed[T any](list []T, from, to int) []T {
	x := list[from]
	return slices.Insert(slices.Delete(slices.Clone(list), from, from+1), to, x)
}

// keepPull — таблицу собрали заново, пока столбец тянут: он там же, где был под
// мышью. Столбца больше нет — тянуть нечего.
func (t *table) keepPull() {
	p := t.pull
	if p == nil {
		return
	}
	i := t.column(p.field)
	if i < 1 {
		t.pull = nil
		return
	}
	p.from = i
	if p.moved && !p.side {
		t.shift(i, min(p.at, len(t.fields)))
	} else {
		p.at = i
	}
}

// pulled — столбец, который сдвигают; 0 — никакой.
func (t *table) pulled() int {
	if t.pull != nil && t.pull.moved && !t.pull.side {
		return t.pull.at
	}
	return 0
}

// stopPull — столбец отпустили без записи: всё как было.
func (t *table) stopPull() {
	t.pull = nil
	t.build()
}

// pullUp — кнопку отпустили.
func (m model) pullUp(t *table) (model, tea.Cmd) {
	if t.pull.side {
		return m.sideRelease(t)
	}
	return m.dropColumn(t)
}

// dropColumn — столбец отпустили: место записывается в вид.
func (m model) dropColumn(t *table) (model, tea.Cmd) {
	p := t.pull
	t.pull = nil
	if p.at == p.from {
		return m, nil
	}
	if t.picked && !p.side && !slices.ContainsFunc(t.spans(m.layout().editW), func(s tableSpan) bool { return s.col == t.col }) {
		t.col = p.at // курсор остался за краем: таблица прокрутилась бы обратно к нему
	}
	view, d := t.name, p.at-p.from
	return m.tableDo(t, tableOp{key: t.key, field: p.field, view: view, change: func(db *database.Database) error {
		return db.MoveField(db.ViewAt(view), p.field, d)
	}})
}
