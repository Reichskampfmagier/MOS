package main

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"mos/internal/database"
	"mos/internal/theme"
)

// Боковое меню таблицы: справа от неё, разделы столбиком, раскрываются как папки.
// Это экран table боковой панели; другой, row, — siderow.go.
//
//	▾ views             наборы настроек: у каждого свои столбцы и сортировка
//	    ● reading
//	    + add
//	▾ sort              уровни по порядку
//	    1 rating  9 → 1
//	▾ columns           столбцы базы и сведения о файле
//	  ▸ ● rating
//	▾ totals            итоги под столбцами
//	    rating average
//
// Разделы filter и source — siderules.go.
//
// Списки, которые растут, — по алфавиту, включённые сверху: виды, спрятанные
// столбцы, варианты, источники. Свой порядок там, где он что-то значит: уровни
// сортировки, условия и показанные столбцы (в нём они стоят в таблице).
//
// Каждое изменение сразу видно в таблице, история отмены у них общая. Выбирают
// из списка под своей строкой, вводят — прямо в ней: это sideInput. Вид —
// sideview.go, место на экране — layout.go.
//
// В read меню только переключает виды и сворачивает разделы.

// Разделы.
const (
	sideViews   = "views"
	sideSort    = "sort"
	sideColumns = "columns"
	sideTotals  = "totals"
	sideOptions = "options" // варианты столбца — внутри него
)

// savedTable — что запоминается о базе данных между запусками (TreeFile).
type savedTable struct {
	View string   `json:"view,omitempty"`
	Open []string `json:"open,omitempty"` // раскрытые разделы
	Row  bool     `json:"row,omitempty"`  // в панели — экран row
}

// sideState — меню одной таблицы.
type sideState struct {
	row   bool            // открыт экран row (siderow.go), а не настройки
	open  map[string]bool // раскрытые разделы и столбцы (по ключу строки)
	cur   string          // ключ строки под курсором
	at    int             // её номер: строка пропала — курсор остаётся на этом месте
	top   int             // первая видимая строка
	ask   bool            // у строки курсора вопрос «delete?»
	input *sideInput

	led     string // столбец, раскрытый заголовком под курсором (lead)
	ledOpen bool   // раскрыл его он, а не человек
}

// newTable — таблица базы данных p: вид и раскрытые разделы — с прошлого раза.
func (m model) newTable(p string) *table {
	t := &table{side: sideState{open: map[string]bool{}}}
	s, ok := m.tree.tables[p]
	if !ok {
		s.Open = []string{sideViews, sideSort}
	}
	t.name, t.side.row = s.View, s.Row
	for _, k := range s.Open {
		t.side.open[k] = true
	}
	return t
}

// lead — курсор таблицы на заголовке: сам открывается экран table, в нём раскрыт
// раздел столбцов и этот столбец. Ушли — столбец свёрнут снова, если его раскрыл
// заголовок. Спрятанного меню это не показывает.
func (t *table) lead() {
	s, want := &t.side, ""
	if t.ready && t.err == "" && t.picked && t.head {
		want = "c:" + t.fieldName(t.col)
	}
	if want == s.led {
		return
	}
	if s.ledOpen {
		delete(s.open, s.led)
	}
	s.led, s.ledOpen = want, false
	if want != "" {
		s.row, s.ledOpen = false, !s.open[want]
		s.open[sideColumns], s.open[want] = true, true
		s.cur = want
		s.close()
	}
}

// touched — в меню что-то нажали: в таблице больше ничего не выбрано. Столбец,
// раскрытый заголовком, остаётся: в нём и нажимают.
func (t *table) touched() {
	t.side.led, t.side.ledOpen = "", false
	t.unpick()
}

// remember — запомнить вид и раскрытые разделы таблицы на экране.
func (m model) remember(t *table) tea.Cmd {
	if m.tree.tables == nil {
		return nil
	}
	s := savedTable{View: t.name, Row: t.side.row}
	for _, k := range []string{sideViews, sideFilter, sideSort, sideColumns, sideTotals, sideSource} {
		if t.side.open[k] {
			s.Open = append(s.Open, k)
		}
	}
	m.tree.tables[m.table()] = s
	return m.saveTree()
}

// close — ничего не вводится и не спрашивается.
func (s *sideState) close() { s.input, s.ask = nil, false }

// ——— Строки ———

type sideKind int

const (
	rowSection sideKind = iota
	rowView
	rowLevel
	rowColumn
	rowKind // у столбца: вид, ширина, вариант
	rowWidth
	rowPocket // виден ли в кармане passbase
	rowOption
	rowRule     // условие
	rowGroup    // группа условий
	rowSource   // папка-источник
	rowNewFiles // где создавать файлы записей
	rowNewType  // и какие
	rowUnit     // единица столбца
	rowFree     // кому свободное место
	rowTotal    // итог столбца
	rowAdd      // «+ add»; name — раздел
	rowItem     // пункт открытого списка
	rowAsk      // вопрос над ним
	rowLine     // линия: курсор её перешагивает
)

// sideColumnPad — отступ строки столбца.
const sideColumnPad = 3

// sideRow — строка меню.
type sideRow struct {
	kind  sideKind
	key   string
	name  string // вид, столбец, вариант или раздел
	col   string // столбец, внутри которого строка
	depth int    // раздел — 0, его строки — 1, строки столбца — 2
	pad   int    // отступ
	fold  bool   // раскрывается
	open  bool
	dot   theme.State // ● или ○ перед именем
	dots  bool        // он есть
	text  string
	value string // справа
	dim   bool
	item  int // номер пункта

	where ruleAt // условие или группа, куда добавляет «+ add»
	rule  database.Rule
	parts [3]string // условие по частям
}

// sideRows — строки меню вместе с открытым списком. В read строк «+ add» нет.
func (t *table) sideRows(write bool) []sideRow {
	if !t.ready || t.err != "" {
		return nil
	}
	var rows []sideRow
	add := func(r sideRow) {
		rows = append(rows, r)
		in := t.side.input
		if in == nil || in.at != r.key {
			return
		}
		pad := r.pad + 2 + 2*btoi(r.fold)
		if in.ask != "" {
			rows = append(rows, sideRow{kind: rowAsk, key: "?", depth: r.depth + 1, pad: pad, text: in.ask})
		}
		for i, it := range in.items() {
			rows = append(rows, sideRow{kind: rowItem, key: fmt.Sprint("?", i), item: i, depth: r.depth + 1, pad: pad, text: it.text(), dots: it.state, dot: onOff(it.on)})
		}
	}
	section := func(name, value string) bool {
		open := t.side.open[name]
		if open {
			value = ""
		}
		add(sideRow{kind: rowSection, key: name, name: name, pad: 1, fold: true, open: open, text: name, value: value})
		return open
	}
	plus := func(name, col string, depth, pad int) {
		if write {
			text := "+ add"
			if name == sideOptions {
				text = "+ option"
			}
			add(sideRow{kind: rowAdd, key: "+" + name + col, name: name, col: col, depth: depth, pad: pad, text: text, dim: true})
		}
	}
	v := t.db.Views[t.view]
	if section(sideViews, v.Name) {
		for _, x := range byTitle(t.db.Views, func(x database.View) string { return x.Name }, func(x database.View) bool { return x.Name == v.Name }) {
			add(sideRow{kind: rowView, key: "v:" + x.Name, name: x.Name, depth: 1, pad: 5, dots: true, dot: onOff(x.Name == v.Name), text: x.Name})
		}
		plus(sideViews, "", 1, 5)
	}
	if section(sideFilter, countOf(database.CountRules(v.Filter), "rule")) {
		t.ruleRows(add, ruleAt{}, v.Filter, 1, 5, write)
		if write {
			add(sideRow{kind: rowAdd, key: "+" + ruleAt{}.key(), name: sideRules, depth: 1, pad: 5, text: "+ add", dim: true})
		}
	}
	var by []string
	for _, l := range v.Sort {
		by = append(by, fieldTitle(l.Field))
	}
	if section(sideSort, orNone(strings.Join(by, ", "))) {
		for i, l := range v.Sort {
			add(sideRow{kind: rowLevel, key: "s:" + l.Field, name: l.Field, depth: 1, pad: 5, text: fmt.Sprint(i+1, " ", by[i]), value: orderLabel(t.db.KindOf(l.Field), l.Down)})
		}
		plus(sideSort, "", 1, 5)
	}
	fields := t.menuFields()
	column := func(name string, shown bool, width int) {
		key := "c:" + name
		open := t.side.open[key]
		add(sideRow{kind: rowColumn, key: key, name: name, depth: 1, pad: sideColumnPad, fold: true, open: open, dots: true, dot: onOff(shown), text: fieldTitle(name)})
		if !open {
			return
		}
		kind, own := t.db.KindOf(name), !strings.HasPrefix(name, database.FilePrefix)
		if own {
			add(sideRow{kind: rowKind, key: "k:" + name, col: name, depth: 2, pad: 7, text: "kind", value: string(kind)})
		}
		if own && kind == database.Number {
			add(sideRow{kind: rowUnit, key: "u:" + name, col: name, depth: 2, pad: 7, text: "unit", value: orNone(t.db.UnitOf(name))})
		}
		w := "auto"
		if width > 0 {
			w = strconv.Itoa(width)
		}
		add(sideRow{kind: rowWidth, key: "w:" + name, col: name, depth: 2, pad: 7, text: "width", value: w})
		if own && t.db.Pass {
			add(sideRow{kind: rowPocket, key: "p:" + name, col: name, depth: 2, pad: 7, dots: true, dot: onOff(t.db.InPocket(name)), text: "in pocket"})
		}
		if own && (kind == database.Choice || kind == database.Multi) {
			for _, c := range t.db.Columns {
				if c.Name == name {
					for _, o := range byTitle(c.Options, func(o string) string { return o }, nil) {
						add(sideRow{kind: rowOption, key: "o:" + name + "\x00" + o, name: o, col: name, depth: 2, pad: 7, text: o})
					}
				}
			}
			plus(sideOptions, name, 2, 7)
		}
	}
	if section(sideColumns, fmt.Sprintf("%d / %d", len(t.fields), len(fields))) {
		for _, f := range fields {
			column(f.Name, !f.Hidden, f.Width)
		}
		plus(sideColumns, "", 1, 5)
		add(sideRow{kind: rowFree, key: "free", name: sideColumns, depth: 1, pad: 5, text: "free space", value: freeTitle(v.Free)})
	}
	on := 0
	for i := range t.totals {
		on += btoi(t.totals[i].name != "")
	}
	if section(sideTotals, orNone(strings.TrimPrefix(strconv.Itoa(on), "0"))) {
		for i := range t.totals {
			f := t.fieldName(i)
			add(sideRow{kind: rowTotal, key: "t:" + f, col: f, depth: 1, pad: 5, text: fieldTitle(f), value: orNone(t.totals[i].name)})
		}
	}
	if !t.db.Pass && section(sideSource, t.sourcesTotal()) {
		t.sourceRows(add, write)
	}
	return rows
}

// freeTitle — кому свободное место.
func freeTitle(f database.Free) string {
	switch {
	case f.Last:
		return "last"
	case f.Field != "":
		return fieldTitle(f.Field)
	}
	return "all"
}

// byTitle — список по алфавиту, как его читают люди; сверху — те, что on (nil —
// таких нет).
func byTitle[T any](list []T, title func(T) string, on func(T) bool) []T {
	out := slices.Clone(list)
	slices.SortStableFunc(out, func(a, b T) int {
		if on != nil && on(a) != on(b) {
			return btoi(on(b)) - btoi(on(a))
		}
		return database.CompareText(title(a), title(b))
	})
	return out
}

// menuFields — столбцы вида на экране, как в меню: показанные — как стоят в
// таблице, за ними спрятанные — по алфавиту.
func (t *table) menuFields() []database.Field {
	var hidden []database.Field
	for _, f := range t.db.Fields(t.view) {
		if f.Hidden {
			hidden = append(hidden, f)
		}
	}
	return append(slices.Clone(t.fields), byTitle(hidden, func(f database.Field) string { return fieldTitle(f.Name) }, nil)...)
}

func onOff(on bool) theme.State {
	if on {
		return theme.Active
	}
	return theme.Inactive
}

func orNone(s string) string {
	if s == "" {
		return "none"
	}
	return s
}

// orderLabel — куда идёт сортировка по значениям вида k.
func orderLabel(k database.Kind, down bool) string {
	a, b := "a", "z"
	switch k {
	case database.Number:
		a, b = "1", "9"
	case database.Date:
		a, b = "old", "new"
	case database.Check:
		a, b = theme.Glyph(theme.Inactive), theme.Glyph(theme.Active)
	}
	if down {
		a, b = b, a
	}
	return a + " → " + b
}

// index — строка под курсором; её больше нет — та, что на её месте.
func (s *sideState) index(rows []sideRow) int {
	if i := slices.IndexFunc(rows, func(r sideRow) bool { return r.key == s.cur }); i >= 0 {
		return i
	}
	return max(min(s.at, len(rows)-1), 0)
}

// moveTo — курсор на строку i (в пределах); на линию он не встаёт — идёт дальше
// туда же. За линией всегда есть строка; первой бывает только название раздела
// (fileset.go).
func (s *sideState) moveTo(rows []sideRow, i int) {
	if len(rows) > 0 {
		i = max(min(i, len(rows)-1), 0)
		if rows[i].kind == rowLine {
			if i > s.at || i == 0 {
				i++
			} else {
				i--
			}
		}
		s.at = i
		s.cur = rows[s.at].key
	}
}

// fit — курсор на своей строке и виден в меню высотой h; пока вводят — видна
// строка ввода, а в списке — выбранный пункт. Строку тянут (pulled) — меню
// прокручивают мимо неё.
func (s *sideState) fit(rows []sideRow, h int, pulled bool) {
	s.moveTo(rows, s.index(rows))
	if pulled {
		s.top = max(min(s.top, len(rows)-h), 0)
		return
	}
	from, to := s.at, s.at
	if in := s.input; in != nil {
		from = max(slices.IndexFunc(rows, func(r sideRow) bool { return r.key == in.at }), 0)
		to = from + btoi(in.ask != "") + max(in.sel, 0) + 1
		to = min(to, len(rows)-1)
		if to-from >= h {
			from = to
		}
	} else if s.led != "" && s.led == s.cur { // столбец раскрыл заголовок: видно и что внутри
		for to+1 < len(rows) && rows[to+1].depth > rows[s.at].depth && to-from+1 < h {
			to++
		}
	}
	s.top = max(min(s.top, from, len(rows)-h), to-h+1, 0)
}

// checkSide — строка, у которой вводят или спрашивают, пропала — ввод закрыть.
func (t *table) checkSide() {
	s := &t.side
	if s.input == nil && !s.ask {
		return
	}
	rows := t.sideRows(true)
	has := func(key string) bool { return slices.ContainsFunc(rows, func(r sideRow) bool { return r.key == key }) }
	if s.input != nil && !has(s.input.at) || s.ask && !has(s.cur) {
		s.close()
	}
}

// ——— Клавиши ———

// walk — клавиша, которая двигает курсор со строки i; page — страница. ok — false:
// не такая.
func (s *sideState) walk(rows []sideRow, i int, k string, page int) bool {
	to, ok := map[string]int{"up": i - 1, "down": i + 1, "ctrl+up": i - TreeJump, "ctrl+down": i + TreeJump,
		"shift+up": 0, "home": 0, "shift+down": len(rows) - 1, "end": len(rows) - 1, "pgup": i - page, "pgdown": i + page}[k]
	if ok {
		s.moveTo(rows, to)
	}
	return ok
}

// parent — строка, внутри которой строка i; раздел — он сам.
func (s *sideState) parent(rows []sideRow, i int) int {
	depth := rows[i].depth
	for i > 0 && rows[i].depth >= depth && depth > 0 {
		i--
	}
	return i
}

// sideKey — клавиша в меню.
func (m model) sideKey(t *table, k string) (model, tea.Cmd) {
	s := &t.side
	if k == "esc" || k == "backspace" {
		if s.ask {
			s.ask = false
		} else {
			m.focus = focusEditor
		}
		return m, nil
	}
	rows := t.sideRows(m.write())
	if len(rows) == 0 {
		return m, nil
	}
	t.touched()
	i := s.index(rows)
	r := rows[i]
	if s.ask {
		if k == "x" {
			return m, nil // повторное нажатие ничего не меняет
		}
		s.ask = false
		if k == "enter" {
			return m.sideDelete(t, r)
		}
		return m, nil // любая другая клавиша только снимает вопрос
	}
	if s.walk(rows, i, k, max(m.layout().h-1, 1)) {
		return m, nil
	}
	switch k {
	case "left":
		if r.fold && r.open {
			return m.sideFold(t, r.key, false)
		}
		s.moveTo(rows, s.parent(rows, i))
	case "right":
		if r.fold && !r.open {
			return m.sideFold(t, r.key, true)
		}
	case "enter":
		return m.sideEnter(t, r)
	}
	if !m.write() {
		return m, nil
	}
	switch k {
	case "ctrl+a":
		return m.sideAdd(t, r)
	case "ctrl+n":
		return m.sideRename(t, r)
	case "x":
		return m.sideAsk(t, r)
	case "alt+up":
		return m.sideMove(t, r, -1)
	case "alt+down":
		return m.sideMove(t, r, 1)
	case "ctrl+z":
		return m.tableDo(t, tableOp{back: true})
	case "ctrl+shift+z":
		return m.tableDo(t, tableOp{again: true})
	}
	return m, nil
}

// sideFold — раскрыть строку или свернуть.
func (m model) sideFold(t *table, key string, open bool) (model, tea.Cmd) {
	if strings.HasPrefix(key, "f:") { // группа условий: раскрыта, пока не свернули
		t.side.open["!"+key] = !open
		return m, nil
	}
	t.side.open[key] = open
	return m, m.remember(t)
}

// sideEnter — главное действие строки.
func (m model) sideEnter(t *table, r sideRow) (model, tea.Cmd) {
	switch r.kind {
	case rowSection, rowSource:
		return m.sideFold(t, r.key, !r.open)
	case rowView:
		return m.showView(t, r.name)
	}
	if !m.write() {
		if r.fold {
			return m.sideFold(t, r.key, !r.open)
		}
		return m, nil
	}
	switch r.kind {
	case rowRule:
		return m.askRule(t, r.key, r.where.folder, r.rule, func(m model, to database.Rule) (model, tea.Cmd) { return m.setRule(t, r, to) })
	case rowGroup:
		return m.changeGroup(t, r)
	case rowNewFiles:
		return m.changeNew(t, r, t.db.NewFiles, t.sources(), (*database.Database).SetNewFiles)
	case rowNewType:
		return m.changeNew(t, r, t.db.NewType, newTypes(), (*database.Database).SetNewType)
	case rowLevel:
		down := false
		for _, l := range t.db.Views[t.view].Sort {
			down = down || l.Field == r.name && !l.Down
		}
		return m.viewDo(t, func(db *database.Database, i int) error { return db.SetLevel(i, r.name, down) })
	case rowColumn:
		if r.name == database.FileName {
			return m, nil // имя видно всегда
		}
		show := r.dot != theme.Active
		return m.viewDo(t, func(db *database.Database, i int) error { return db.ShowField(i, r.name, show) })
	case rowKind:
		return m.sideKinds(t, r)
	case rowWidth:
		return m.sideWidth(t, r)
	case rowPocket:
		return m.baseDo(t, func(db *database.Database) error { return db.SetPocket(r.col, r.dot != theme.Active) })
	case rowUnit:
		return m.sideUnit(t, r)
	case rowFree:
		return m.sideFree(t, r)
	case rowTotal:
		return m.sideTotal(t, r)
	case rowAdd:
		return m.sideAdd(t, r)
	}
	return m, nil
}

// sideUnit — единица столбца; пусто — без неё.
func (m model) sideUnit(t *table, r sideRow) (model, tea.Cmd) {
	was := t.db.UnitOf(r.col)
	in := &sideInput{at: r.key, prefix: r.text, typing: true, field: cellField{was: was}, sel: -1}
	in.done = func(m model, text, _ string) (model, tea.Cmd, bool) {
		if text == was {
			return m, nil, true
		}
		m, cmd := m.baseDo(t, func(db *database.Database) error { return db.SetUnit(r.col, text) })
		return m, cmd, true
	}
	return m, m.openInput(t, in)
}

// sideTotal — выбрать итог столбца.
func (m model) sideTotal(t *table, r sideRow) (model, tea.Cmd) {
	now := t.db.TotalAt(t.view, r.col)
	in := &sideInput{at: r.key}
	for i, x := range append([]database.Total{""}, database.TotalsOf(t.db.KindOf(r.col))...) {
		if x == now {
			in.sel = i
		}
		in.list = append(in.list, sideItem{name: string(x), label: orNone(string(x)), state: true, on: x == now})
	}
	in.done = func(m model, _, pick string) (model, tea.Cmd, bool) {
		if pick == string(now) {
			return m, nil, true
		}
		m, cmd := m.viewDo(t, func(db *database.Database, i int) error { return db.SetTotal(i, r.col, database.Total(pick)) })
		return m, cmd, true
	}
	return m, m.openInput(t, in)
}

// sideFree — выбрать, кому свободное место: всем, последнему столбцу или одному из
// видимых.
func (m model) sideFree(t *table, r sideRow) (model, tea.Cmd) {
	now := t.db.Views[t.view].Free
	free := []database.Free{{}, {Last: true}}
	for _, f := range t.fields {
		free = append(free, database.Free{Field: f.Name})
	}
	in := &sideInput{at: r.key}
	for i, f := range free {
		if f == now {
			in.sel = i
		}
		in.list = append(in.list, sideItem{name: strconv.Itoa(i), label: freeTitle(f), state: true, on: f == now})
	}
	in.done = func(m model, _, pick string) (model, tea.Cmd, bool) {
		i, err := strconv.Atoi(pick)
		if err != nil || free[i] == now {
			return m, nil, true
		}
		m, cmd := m.viewDo(t, func(db *database.Database, v int) error { return db.SetFree(v, free[i]) })
		return m, cmd, true
	}
	return m, m.openInput(t, in)
}

// showView — таблица показывает другой вид. Созданные строки, что ему не
// подходят, больше не видны.
func (m model) showView(t *table, name string) (model, tea.Cmd) {
	if name == t.name {
		return m, nil
	}
	m.err = ""
	t.name, t.keep = name, nil
	t.build()
	return m, m.remember(t)
}

// viewDo — изменить вид на экране.
func (m model) viewDo(t *table, change func(db *database.Database, i int) error) (model, tea.Cmd) {
	name := t.name
	return m.tableDo(t, tableOp{key: t.key, view: name, change: func(db *database.Database) error {
		i, err := db.FindView(name)
		if err != nil {
			return err
		}
		return change(db, i)
	}})
}

// baseDo — изменить общее для всех видов.
func (m model) baseDo(t *table, change func(db *database.Database) error) (model, tea.Cmd) {
	return m.tableDo(t, tableOp{key: t.key, change: change})
}

// try — выйдет ли такая правка; нет — ошибка внизу.
func (m *model) try(t *table, change func(db *database.Database) error) bool {
	db := t.db.Clone()
	if err := change(&db); err != nil {
		m.err = safeName(err.Error())
		return false
	}
	return true
}

// moves — у строки свой порядок, её двигает Alt+↑/↓. Остальные стоят по алфавиту.
func (r sideRow) moves() bool {
	switch r.kind {
	case rowLevel, rowRule, rowGroup:
		return true
	case rowColumn:
		return r.dot == theme.Active
	}
	return false
}

// adds — в раздел строки можно добавить. Итоги — у столбцов, что уже есть.
func (r sideRow) adds() bool {
	return r.kind != rowTotal && (r.kind != rowSection || r.name != sideTotals)
}

// sideMove — передвинуть строку среди соседних.
func (m model) sideMove(t *table, r sideRow, d int) (model, tea.Cmd) {
	if !r.moves() {
		return m, nil
	}
	switch r.kind {
	case rowLevel:
		return m.viewDo(t, func(db *database.Database, i int) error { return db.MoveLevel(i, r.name, d) })
	case rowColumn:
		return m.viewDo(t, func(db *database.Database, i int) error { return db.MoveField(i, r.name, d) })
	}
	return m.moveRule(t, r, d)
}

// sideAsk — X: вопрос у строки. Столбец, у которого есть свойства в заметках,
// спрашивает и о них.
func (m model) sideAsk(t *table, r sideRow) (model, tea.Cmd) {
	m.err = ""
	switch {
	case r.kind == rowView && len(t.db.Views) == 1:
		m.err = "the only view"
	case r.kind == rowView, r.kind == rowLevel, r.kind == rowOption, r.kind == rowRule, r.kind == rowGroup, r.kind == rowSource:
		t.side.ask = true
	case r.kind == rowColumn && !strings.HasPrefix(r.name, database.FilePrefix):
		notes := t.db.NotesWith(r.name, t.notes)
		if len(notes) == 0 {
			t.side.ask = true
			break
		}
		t.side.input = askNotes("delete", r.key, notes, func(m model, in []string) (model, tea.Cmd) {
			return m.columnDo(t, r.name, "", in)
		})
		t.side.input.sel = 0 // спросили не по Enter: он подтверждает
	}
	return m, nil
}

// sideDelete — вопрос подтвердили.
func (m model) sideDelete(t *table, r sideRow) (model, tea.Cmd) {
	switch r.kind {
	case rowView:
		o := tableOp{key: t.key, view: r.name, change: func(db *database.Database) error {
			i, err := db.FindView(r.name)
			if err != nil {
				return err
			}
			return db.RemoveView(i)
		}}
		m, cmd := m.tableDo(t, o)
		return m, tea.Batch(cmd, m.remember(t))
	case rowLevel:
		return m.viewDo(t, func(db *database.Database, i int) error { return db.RemoveLevel(i, r.name) })
	case rowRule, rowGroup:
		return m.removeRule(t, r)
	case rowSource:
		return m.baseDo(t, func(db *database.Database) error { return db.RemoveSource(r.name) })
	case rowOption:
		return m.baseDo(t, func(db *database.Database) error { return db.RemoveOption(r.col, r.name) })
	case rowColumn:
		return m.columnDo(t, r.name, "", nil)
	}
	return m, nil
}

// columnDo — столбец from теперь зовётся to, "" — удалён; то же — со свойством в
// заметках notes.
func (m model) columnDo(t *table, from, to string, notes []string) (model, tea.Cmd) {
	if to != "" {
		t.side.open["c:"+to] = t.side.open["c:"+from]
		t.side.cur = "c:" + to
	}
	return m.tableDo(t, tableOp{key: t.key, notes: notes, from: from, to: to, kind: t.db.KindOf(from), change: func(db *database.Database) error {
		if to == "" {
			return db.RemoveColumn(from, len(notes) > 0)
		}
		return db.RenameColumn(from, to, len(notes) > 0)
	}})
}

// ——— Ввод ———

// sideItem — пункт списка.
type sideItem struct {
	letter string // срабатывает сразу
	name   string // что выбрано
	label  string // как показать; "" — name
	state  bool   // с ● или ○
	on     bool
}

func (it sideItem) text() string {
	s := it.label
	if s == "" {
		s = it.name
	}
	if it.letter != "" {
		s = it.letter + " " + s
	}
	return s
}

// sideInput — что вводят у строки at: текст, пункт списка или и то и другое —
// тогда набранное сужает список.
type sideInput struct {
	at     string
	ask    string // вопрос над списком
	prefix string // что в строке уже введено
	typing bool   // есть поле
	field  cellField
	list   []sideItem
	sel    int    // -1 — не выбрано: Enter берёт набранное
	back   string // где был курсор: Esc вернёт

	folders func(list []string) // пришли папки базы знаний: в список

	// done — Enter; false — не подошло, ввод остаётся открытым.
	done func(m model, text, pick string) (model, tea.Cmd, bool)
}

// items — пункты, подходящие набранному.
func (in *sideInput) items() []sideItem {
	typed := strings.TrimSpace(string(in.field.text))
	if !in.typing || typed == "" || typed == in.field.was {
		return in.list
	}
	var out []sideItem
	for _, it := range in.list {
		if strings.Contains(strings.ToLower(it.text()), strings.ToLower(typed)) {
			out = append(out, it)
		}
	}
	return out
}

// openInput — начать ввод.
func (m *model) openInput(t *table, in *sideInput) tea.Cmd {
	m.err = ""
	in.field.text = []rune(in.field.was)
	in.field.pos, in.field.picked = len(in.field.text), time.Now()
	in.back = t.side.cur
	t.side.cur, t.side.input = in.at, in
	return m.startTick()
}

// sideInput — таблица, в меню которой что-то вводят; nil — нет.
func (m model) sideInput() *table {
	if t := m.shownTable(); m.open && m.focus == focusSide && t != nil && t.side.input != nil {
		return t
	}
	return nil
}

// sideInputKey — клавиша, пока вводят. Остальные сочетания ждут.
func (m model) sideInputKey(t *table, msg tea.KeyPressMsg, k string) (model, tea.Cmd) {
	in := t.side.input
	items := in.items()
	switch k {
	case "esc":
		m.err = ""
		t.side.cur = in.back
		t.side.close()
		return m, nil
	case "up", "down":
		if n := len(items); n > 0 {
			if in.sel += map[string]int{"up": -1, "down": 1}[k]; in.sel >= n {
				in.sel = 0
			} else if in.sel < 0 {
				in.sel = n - 1
			}
		}
		return m, nil
	case "enter":
		if msg.IsRepeat || in.ask != "" && in.sel < 0 { // вопрос после Enter ещё одним не подтвердить
			return m, nil
		}
		return m.sideDone(t, in, in.sel)
	}
	if !in.typing {
		if k == "backspace" {
			t.side.cur = in.back
			t.side.close()
			return m, nil
		}
		for i, it := range items {
			if it.letter != "" && it.letter == k {
				return m.sideDone(t, in, i)
			}
		}
		return m, nil
	}
	f := &in.field
	switch k {
	case "home":
		f.pos, f.picked = 0, time.Now()
	case "end":
		f.pos, f.picked = len(f.text), time.Now()
	case "ctrl+c":
		return m, copyText(string(f.text))
	case "ctrl+v":
		return m, func() tea.Msg {
			text, err := clipPaste()
			if err != nil {
				return clipErrMsg{err}
			}
			return sidePasteMsg{in, text}
		}
	default:
		if text, pos, ok := theme.EditCaret(msg, f.text, f.pos, CellMax); ok {
			if string(text) != string(f.text) {
				m.err = ""
				in.typed(text)
			}
			f.pos, f.picked = pos, time.Now()
		}
	}
	return m, nil
}

// typed — новый текст в поле: в списке снова ничего не выбрано, а где брать можно
// только из него — выбран тот, что набран целиком, или первый.
func (in *sideInput) typed(text []rune) {
	in.field.text = text
	if in.sel >= 0 {
		typed := strings.TrimSpace(string(text))
		in.sel = max(slices.IndexFunc(in.items(), func(it sideItem) bool { return strings.EqualFold(it.text(), typed) }), 0)
	}
}

// sideDone — выбрано: пункт i либо, если он -1, набранное.
func (m model) sideDone(t *table, in *sideInput, i int) (model, tea.Cmd) {
	pick := ""
	if items := in.items(); i >= 0 && i < len(items) {
		pick = items[i].name
	}
	m.err = ""
	m, cmd, ok := in.done(m, strings.TrimSpace(string(in.field.text)), pick)
	if ok && t.side.input == in { // иначе открыт уже следующий шаг
		t.side.close()
	}
	return m, tea.Batch(cmd, m.startTick())
}

// sideFolders — папки прочитаны: в список поля, если оно ещё открыто.
func (m model) sideFolders(msg sideFoldersMsg) model {
	if t := m.shownTable(); t != nil && t.side.input == msg.in {
		msg.in.folders(msg.list)
	}
	return m
}

// sidePasteMsg — вставить text в поле in.
type sidePasteMsg struct {
	in   *sideInput
	text string
}

func (m model) sidePaste(p sidePasteMsg) (model, tea.Cmd) {
	t := m.shownTable()
	if t == nil || p.in == nil || t.side.input != p.in || !p.in.typing {
		return m, nil
	}
	f := &p.in.field
	add := []rune(strings.Join(strings.Fields(p.text), " "))
	add = add[:min(len(add), max(CellMax-len(f.text), 0))]
	p.in.typed(slices.Insert(slices.Clone(f.text), f.pos, add...))
	f.pos, f.picked = f.pos+len(add), time.Now()
	m.err = ""
	return m, nil
}

// askNotes — вопрос «rename in 12 notes?»: и там тоже или только в базе.
func askNotes(what, at string, notes []string, do func(m model, notes []string) (model, tea.Cmd)) *sideInput {
	word := "notes"
	if len(notes) == 1 {
		word = "note"
	}
	return &sideInput{at: at, back: at, ask: fmt.Sprintf("%s in %d %s?", what, len(notes), word), sel: -1,
		list: []sideItem{{letter: "y", name: "yes"}, {letter: "o", name: "only here"}},
		done: func(m model, _, pick string) (model, tea.Cmd, bool) {
			if pick != "yes" {
				notes = nil
			}
			m, cmd := do(m, notes)
			return m, cmd, true
		}}
}

// sideRename — Ctrl+N: имя вида или столбца — прямо в строке.
func (m model) sideRename(t *table, r sideRow) (model, tea.Cmd) {
	in := &sideInput{at: r.key, typing: true, field: cellField{was: r.name}, sel: -1}
	switch {
	case r.kind == rowSource:
		return m.changeSource(t, r)
	case r.kind == rowView:
		in.done = func(m model, name, _ string) (model, tea.Cmd, bool) {
			if name == "" || name == r.name {
				return m, nil, true
			}
			rename := func(db *database.Database) error {
				i, err := db.FindView(r.name)
				if err != nil {
					return err
				}
				return db.RenameView(i, name)
			}
			if !m.try(t, rename) {
				return m, nil, false
			}
			t.side.cur = "v:" + name
			if t.name == r.name {
				t.name = name
			}
			m, cmd := m.tableDo(t, tableOp{key: t.key, change: rename})
			return m, tea.Batch(cmd, m.remember(t)), true
		}
	case r.kind == rowColumn && !strings.HasPrefix(r.name, database.FilePrefix):
		in.done = func(m model, name, _ string) (model, tea.Cmd, bool) {
			if name == "" || name == r.name {
				return m, nil, true
			}
			if !m.try(t, func(db *database.Database) error { return db.RenameColumn(r.name, name, false) }) {
				return m, nil, false
			}
			notes := t.db.NotesWith(r.name, t.notes)
			if len(notes) == 0 {
				m, cmd := m.columnDo(t, r.name, name, nil)
				return m, cmd, true
			}
			t.side.input = askNotes("rename", r.key, notes, func(m model, in []string) (model, tea.Cmd) {
				return m.columnDo(t, r.name, name, in)
			})
			return m, nil, true
		}
	default:
		return m, nil
	}
	return m, m.openInput(t, in)
}

// sideWidth — ширина столбца числом; пусто — по содержимому.
func (m model) sideWidth(t *table, r sideRow) (model, tea.Cmd) {
	was := r.value
	if was == "auto" {
		was = ""
	}
	in := &sideInput{at: r.key, prefix: r.text, typing: true, field: cellField{was: was}, sel: -1}
	in.done = func(m model, text, _ string) (model, tea.Cmd, bool) {
		w := 0
		if text != "" && text != "auto" {
			var err error
			if w, err = strconv.Atoi(text); err != nil || w < ColMin || w > ColMax {
				m.err = fmt.Sprintf("%d to %d", ColMin, ColMax)
				return m, nil, false
			}
		}
		if text == was {
			return m, nil, true
		}
		m, cmd := m.viewDo(t, func(db *database.Database, i int) error { return db.SetWidth(i, r.col, w) })
		return m, cmd, true
	}
	return m, m.openInput(t, in)
}

// kindItems — виды столбца списком; now — нынешний.
func (t *table) kindItems(now database.Kind) (list []sideItem, sel int) {
	for i, k := range t.db.Kinds() {
		if k == now {
			sel = i
		}
		list = append(list, sideItem{name: string(k), state: true, on: k == now})
	}
	return list, sel
}

// sideKinds — выбрать вид столбца.
func (m model) sideKinds(t *table, r sideRow) (model, tea.Cmd) {
	now := t.db.KindOf(r.col)
	list, sel := t.kindItems(now)
	return m, m.openInput(t, &sideInput{at: r.key, list: list, sel: sel, done: func(m model, _, pick string) (model, tea.Cmd, bool) {
		if pick == string(now) {
			return m, nil, true
		}
		m, cmd := m.baseDo(t, func(db *database.Database) error { return db.SetKind(r.col, database.Kind(pick)) })
		return m, cmd, true
	}})
}

// sideAdd — Ctrl+A или «+ add»: ещё один вид, уровень, столбец или вариант — в
// раздел строки r.
func (m model) sideAdd(t *table, r sideRow) (model, tea.Cmd) {
	where, col := sideColumns, ""
	switch {
	case !r.adds():
		return m, nil
	case r.kind == rowRule:
		return m.addRule(t, r.where.group())
	case r.kind == rowGroup, r.kind == rowAdd && r.name == sideRules:
		return m.addRule(t, r.where)
	case r.kind == rowSection && r.name == sideFilter:
		return m.addRule(t, ruleAt{})
	case r.kind == rowSource, r.kind == rowNewFiles, r.kind == rowNewType, r.name == sideSource && (r.kind == rowSection || r.kind == rowAdd):
		return m.addSource(t)
	}
	switch r.kind {
	case rowSection:
		where = r.name
	case rowView:
		where = sideViews
	case rowLevel:
		where = sideSort
	case rowOption:
		where, col = sideOptions, r.col
	case rowAdd:
		where, col = r.name, r.col
	}
	if where != sideOptions {
		t.side.open[where] = true
	}
	in := &sideInput{at: "+" + where + col, typing: true, sel: -1}
	switch where {
	case sideViews:
		in.done = func(m model, name, _ string) (model, tea.Cmd, bool) {
			from := t.name
			add := func(db *database.Database) error {
				i, err := db.FindView(from)
				if err == nil {
					_, err = db.AddView(name, i)
				}
				return err
			}
			if name == "" {
				return m, nil, true
			}
			if !m.try(t, add) {
				return m, nil, false
			}
			m, cmd := m.tableDo(t, tableOp{key: t.key, view: from, change: add})
			t.side.cur = "v:" + name
			m, saved := m.showView(t, name)
			return m, tea.Batch(cmd, saved), true
		}
	case sideSort:
		for _, f := range t.menuFields() {
			if !slices.ContainsFunc(t.db.Views[t.view].Sort, func(l database.Level) bool { return l.Field == f.Name }) {
				in.list = append(in.list, sideItem{name: f.Name, label: fieldTitle(f.Name)})
			}
		}
		if len(in.list) == 0 {
			m.err = "sorted by every column"
			return m, nil
		}
		in.sel = 0
		in.done = func(m model, _, field string) (model, tea.Cmd, bool) {
			if field == "" {
				m.err = "no such column"
				return m, nil, false
			}
			t.side.cur = "s:" + field
			m, cmd := m.viewDo(t, func(db *database.Database, i int) error { return db.AddLevel(i, field) })
			return m, cmd, true
		}
	case sideOptions:
		in.done = func(m model, name, _ string) (model, tea.Cmd, bool) {
			if name == "" {
				return m, nil, true
			}
			m, cmd := m.baseDo(t, func(db *database.Database) error { return db.AddOption(col, name) })
			return m, cmd, true
		}
	case sideColumns:
		m.addColumn(t, in)
	}
	return m, m.openInput(t, in)
}

// addColumn — новый столбец: имя — новое или свойство, которое у заметок уже
// есть, — и вид.
func (m model) addColumn(t *table, in *sideInput) {
	loose, kinds := t.db.Loose(t.notes)
	for _, p := range loose {
		in.list = append(in.list, sideItem{name: p, label: safeName(p)})
	}
	in.done = func(m model, name, pick string) (model, tea.Cmd, bool) {
		if pick != "" {
			name = pick
		}
		if name == "" {
			return m, nil, true
		}
		add := func(k database.Kind) func(db *database.Database, i int) error {
			return func(db *database.Database, i int) error {
				return db.AddColumn(database.Column{Name: name, Kind: k}, i)
			}
		}
		if !m.try(t, func(db *database.Database) error { return add(database.Text)(db, 0) }) {
			return m, nil, false
		}
		kind := database.Text
		if k, ok := kinds[name]; ok {
			kind = k
		}
		list, sel := t.kindItems("")
		sel = max(slices.Index(t.db.Kinds(), kind), sel)
		t.side.input = &sideInput{at: in.at, back: in.back, ask: safeName(name), list: list, sel: sel, done: func(m model, _, pick string) (model, tea.Cmd, bool) {
			t.side.cur = "c:" + name
			m, cmd := m.viewDo(t, add(database.Kind(pick)))
			return m, cmd, true
		}}
		return m, nil, true
	}
}

// ——— Мышь ———

// sideAt — строка меню под мышью.
func (m model) sideAt(t *table, x, y int) (r sideRow, i int, ok bool) {
	l := m.layout()
	if !l.open || m.menu || m.help || x < l.sideX || x >= l.sideX+l.sideW || y < 1 || y > l.h {
		return r, 0, false
	}
	rows := t.sideRows(m.write())
	if i = t.side.top + y - 1; i >= len(rows) {
		return r, 0, false
	}
	return rows[i], i, true
}

// sideClick — щелчок в меню: как Enter; по треугольнику столбца или группы —
// раскрыть.
func (m model) sideClick(ms tea.Mouse) (model, tea.Cmd) {
	t := m.shownTable()
	if t == nil {
		return m, nil
	}
	if name, ok := m.sideTabAt(t, ms.X, ms.Y); ok {
		return m.sideScreen(t, name == sideTabs[0])
	}
	if t.side.row {
		return m.cardClick(t, ms)
	}
	t.side.ask = false
	r, i, ok := m.sideAt(t, ms.X, ms.Y)
	if !ok || r.kind == rowLine {
		return m, nil
	}
	t.touched()
	t.side.moveTo(t.sideRows(m.write()), i)
	if x := ms.X - m.layout().sideX - r.pad; (r.kind == rowColumn || r.kind == rowGroup) && x >= 0 && x < 2 {
		return m.sideFold(t, r.key, !r.open)
	}
	if m.write() && r.kind == rowColumn && r.moves() { // может, его потянут (tablepull.go)
		t.pullColumn(t.column(r.name))
		t.pull.side, t.pull.x, t.pull.y = true, ms.X, ms.Y
		return m, nil
	}
	return m.sideEnter(t, r)
}

// sideInputClick — щелчок, пока вводят: по пункту — выбрать, по остальному меню —
// ничего; done — false: мимо меню.
func (m model) sideInputClick(t *table, ms tea.Mouse) (model, tea.Cmd, bool) {
	if !m.layout().inSide(ms.X) {
		return m, nil, false
	}
	if r, _, ok := m.sideAt(t, ms.X, ms.Y); ok && r.kind == rowItem {
		m, cmd := m.sideDone(t, t.side.input, r.item)
		return m, cmd, true
	}
	return m, nil, true
}

// sideHover — мышь над меню: курсор на строке под ней.
func (m model) sideHover(x, y int) {
	t := m.shownTable()
	if m.focus != focusSide || t == nil || t.side.ask || y == m.mouseY {
		return
	}
	if t.side.row {
		if line, ok := m.cardAt(t, x, y); ok {
			t.card.cur = line.key
		}
		return
	}
	if r, i, ok := m.sideAt(t, x, y); ok && r.kind != rowLine {
		t.side.moveTo(t.sideRows(m.write()), i)
	}
}

// sideInputHover — мышь над открытым списком: выбран пункт под ней.
func (m model) sideInputHover(t *table, ms tea.Mouse) {
	if r, _, ok := m.sideAt(t, ms.X, ms.Y); ok && r.kind == rowItem {
		t.side.input.sel = r.item
	}
}

// sideWheel — колесо листает меню; курсор остаётся в видимом.
func (m model) sideWheel(t *table, up bool) {
	if t.side.row {
		t.card.scroll(3-6*btoi(up), m.layout().h)
		return
	}
	s, rows, h := &t.side, t.sideRows(m.write()), m.layout().h
	if s.input != nil || s.ask {
		return
	}
	if s.top += 3; up {
		s.top -= 6
	}
	s.top = max(min(s.top, len(rows)-h), 0)
	if t.pull != nil {
		return // курсор — на столбце, который тянут
	}
	s.moveTo(rows, max(min(s.index(rows), s.top+h-1), s.top))
}

// ——— Подсказки ———

// sideHints — подсказки меню; own — только они.
func (m model) sideHints(t *table) (h []theme.KeyHint, own bool) {
	if t.side.row {
		return m.cardHints(t)
	}
	s := &t.side
	switch in := s.input; {
	case t.pull != nil:
		return []theme.KeyHint{{Key: "esc", Do: "cancel"}}, true
	case in != nil && in.ask != "" && in.list[0].letter != "":
		for _, it := range in.list {
			h = append(h, theme.KeyHint{Key: it.letter, Do: it.name})
		}
		return append(h, theme.KeyHint{Key: "esc", Do: "cancel"}), true
	case in != nil:
		if len(in.list) > 0 {
			h = append(h, theme.KeyHint{Key: "↑↓", Do: "move"})
		}
		do := "save"
		if !in.typing || in.sel >= 0 {
			do = "pick"
		}
		return append(h, theme.KeyHint{Key: "enter", Do: do}, theme.KeyHint{Key: "esc", Do: "cancel"}), true
	case s.ask:
		return []theme.KeyHint{{Key: "enter", Do: "delete"}, {Key: "esc", Do: "cancel"}}, true
	}
	h = []theme.KeyHint{{Key: "↑↓", Do: "move"}, {Key: "←→", Do: "fold"}}
	rows := t.sideRows(m.write())
	if len(rows) == 0 {
		return nil, false
	}
	h = append(h, theme.KeyHint{Key: "ctrl+alt+←→", Do: "screen"})
	r := rows[s.index(rows)]
	do := map[sideKind]string{rowSection: "fold", rowView: "show", rowLevel: "reverse", rowColumn: "show/hide", rowKind: "change", rowWidth: "change", rowPocket: "show/hide", rowRule: "change", rowGroup: "change", rowSource: "fold", rowNewFiles: "change", rowNewType: "change", rowFree: "change", rowUnit: "change", rowTotal: "change", rowAdd: "add"}[r.kind]
	if do != "" && (m.write() || r.kind <= rowView || r.kind == rowSource) {
		h = append(h, theme.KeyHint{Key: "enter", Do: do})
	}
	if m.write() {
		if r.adds() {
			h = append(h, theme.KeyHint{Key: "ctrl+a", Do: "add"})
		}
		own := !strings.HasPrefix(r.name, database.FilePrefix)
		if r.kind == rowView || r.kind == rowColumn && own {
			h = append(h, theme.KeyHint{Key: "ctrl+n", Do: "rename"})
		} else if r.kind == rowSource {
			h = append(h, theme.KeyHint{Key: "ctrl+n", Do: "change"})
		}
		if r.kind == rowView || r.kind == rowLevel || r.kind == rowOption || r.kind == rowColumn || r.kind == rowRule || r.kind == rowGroup || r.kind == rowSource {
			if own || r.kind == rowLevel {
				h = append(h, theme.KeyHint{Key: "x", Do: "delete"})
			}
		}
		if r.moves() {
			h = append(h, theme.KeyHint{Key: "alt+↑↓", Do: "reorder"})
		}
		h = append(h, theme.KeyHint{Key: "ctrl+z", Do: "undo"})
	}
	return append(h, theme.KeyHint{Key: "esc", Do: "back"}), false
}
