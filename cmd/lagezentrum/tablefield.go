package main

import (
	"os"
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

// Правка ячейки. Поле — прямо в ней: Enter сохраняет, Esc оставляет как было,
// Tab сохраняет и переходит к соседней. Набранное не подходит столбцу — поле
// остаётся открытым, внизу ошибка словом. Ушли из ячейки мышью или сочетанием —
// набранное сохраняется.
//
// У choice и multi под ячейкой список: набранное его сужает, чего в нём нет —
// добавит «+ слово». У multi Enter ставит и снимает отметку, список остаётся.
//
// Дата вводится по частям, под ней — календарь (datefield.go).
//
// Так же вводится имя: новой записи (строка внизу) и переименованной строки.
// Править можно только в write.

// cellField — что вводится. Ячейка — по строке и столбцу, а не по номерам: пока
// набирают, строки могут переставиться.
type cellField struct {
	key    string // строка; "" — новая запись
	name   string // столбец; database.FileName — имя
	kind   database.Kind
	was    string // текст, с которого начали
	text   []rune
	pos    int
	picked time.Time
	back   string // новая запись: где был курсор
	side   bool   // поле — в боковой панели (siderow.go), а не в ячейке

	pick   bool     // список (choice, multi)
	ask    string   // список — вопрос о новом файле записи: askWhere, askType (tonote.go)
	folder string   // и уже выбранная папка
	all    []string // из чего выбирать
	sel    int

	date *dateField // ввод даты; nil — ячейка не с датой
}

// CellMax — самое длинное значение, которое набирают в ячейке.
const CellMax = 4096

// CellW — поле не уже этого: в узкой ячейке набранного не видно. Лишнее ложится
// поверх соседних.
const CellW = 24

// editing — таблица на экране, где что-то вводится; nil — нигде.
func (m model) editing() *table {
	if t := m.shownTable(); m.open && t != nil && t.field != nil {
		return t
	}
	return nil
}

// leavesCell — сочетание, которым уходят из ячейки.
func leavesCell(k string) bool {
	_, near := nearKey(k)
	return near || tabsKey(k) || k == "ctrl+q" || k == "ctrl+i" || k == "alt+s" || k == "alt+left" || k == "alt+right" || k == "alt+v"
}

// checkField — строка или столбец поля пропали снаружи: вводить некуда.
func (t *table) checkField() {
	f := t.field
	if f == nil || f.key != "" && t.rowAt(f.key) < 0 || !f.side && t.column(f.name) < 0 ||
		f.side && !slices.ContainsFunc(t.db.Columns, func(c database.Column) bool { return c.Name == f.name }) {
		t.field = nil
		return
	}
	if f.side {
		t.key = f.key
	} else if f.key != "" {
		t.key, t.col = f.key, t.column(f.name)
	}
}

// open — начать ввод.
func (m *model) openCell(t *table, f *cellField) tea.Cmd {
	m.err = ""
	f.picked = time.Now()
	f.pos = len(f.text)
	t.field = f
	return m.startTick()
}

// closeCell — конец ввода; строки, видные только из-за него, уходят.
func (t *table) closeCell() {
	f := t.field
	if f == nil {
		return
	}
	t.field, t.run = nil, nil
	if f.key == "" {
		t.picked = f.back != "" // до неё ничего не было выбрано — и теперь тоже
		t.moveTo(max(t.rowAt(f.back), 0), t.col)
	} else if len(t.db.Views[t.view].Filter) > 0 {
		t.build()
	}
}

// editKey — клавиша правки: новая запись, имя, удаление, буфер, отмена или буква
// на значении — сразу править, заменяя старое.
func (m model) editKey(t *table, msg tea.KeyPressMsg, k string) (model, tea.Cmd, bool) {
	if k == "ctrl+c" {
		if s := t.copied(); s != "" {
			m.err = ""
			return m, copyText(s), true
		}
		return m, nil, true
	}
	if !m.write() {
		return m, nil, false
	}
	var cmd tea.Cmd
	switch k {
	case "ctrl+a":
		m, cmd = m.newRow(t)
	case "ctrl+n":
		m, cmd = m.renameRow(t)
	case "x": // не буква: значение на x начинают с Enter
		if t.row < len(t.rows) {
			t.ask = "delete?"
			if t.rows[t.row].File != "" {
				t.ask = "delete file?"
			}
		}
	case "ctrl+v":
		p := t.pasteHere("")
		if p.name == database.FileName {
			return m, nil, true
		}
		cmd = pasteCell(p)
	case "ctrl+z":
		m, cmd = m.tableDo(t, tableOp{back: true})
	case "ctrl+shift+z":
		m, cmd = m.tableDo(t, tableOp{again: true})
	default:
		if t.onName() || msg.Text == "" || msg.Text == ":" || msg.Text == " " || msg.Mod&(tea.ModCtrl|tea.ModAlt) != 0 || t.fixed(t.col) {
			return m, nil, false
		}
		m, cmd = m.editCell(t, msg.Text)
	}
	return m, cmd, true
}

// newRow — внизу поле с именем новой записи.
func (m model) newRow(t *table) (model, tea.Cmd) {
	cmd := m.openCell(t, &cellField{name: database.FileName, back: t.key})
	t.ask = ""
	t.pick(len(t.rows), t.nameAt())
	return m, cmd
}

// renameRow — имя строки под курсором — в поле.
func (m model) renameRow(t *table) (model, tea.Cmd) {
	if t.row >= len(t.rows) {
		return m, nil
	}
	r := t.rows[t.row]
	cmd := m.openCell(t, &cellField{key: r.Key(), name: database.FileName, was: r.Name, text: []rune(r.Name)})
	t.checkField()
	return m, cmd
}

// fixed — столбец говорит о файле: не правится. Имя — правится.
func (t *table) fixed(col int) bool {
	name := t.fieldName(col)
	return name != database.FileName && strings.HasPrefix(name, database.FilePrefix)
}

// editCell — править значение под курсором. typed — с какой буквы начали: она
// заменяет старое.
func (m model) editCell(t *table, typed string) (model, tea.Cmd) {
	return m.editValue(t, t.fieldName(t.col), typed, false)
}

// editValue — править значение name строки под курсором: галочку — переключить, у
// choice и multi — список, у остальных — поле. side — в боковой панели.
func (m model) editValue(t *table, name, typed string, side bool) (model, tea.Cmd) {
	if !m.write() || t.row >= len(t.rows) || strings.HasPrefix(name, database.FilePrefix) {
		return m, nil
	}
	r, kind := t.rows[t.row], t.db.KindOf(name)
	if r.Locked[name] {
		m.err = errInTheNote.Error()
		return m, nil
	}
	v := r.Values[name]
	f := &cellField{key: r.Key(), name: name, kind: kind, text: []rune(typed), side: side}
	switch kind {
	case database.Check:
		if typed != "" {
			return m, nil
		}
		on := "true"
		if v.String() == on {
			on = "false"
		}
		return m.setCell(t, r.Key(), name, database.Value{on}, "")
	case database.Choice, database.Multi:
		f.pick, f.all = true, t.db.Choices(name, t.notes)
		f.sel = f.start(v)
	case database.Date:
		f.date = newDateField(v, time.Now())
		for _, r := range typed {
			if r < '0' || r > '9' {
				return m, nil // дата — только цифры
			}
			f.date.digit(int(r - '0'))
		}
		f.text = nil
	default:
		if f.was = cellText(kind, v); typed == "" {
			f.text = []rune(f.was)
		}
	}
	return m, m.openCell(t, f)
}

// cellText — значение, как его набирают и копируют.
func cellText(kind database.Kind, v database.Value) string {
	if kind == database.Date && !v.Empty() && kind.Fits(v) {
		s, _ := dateText(v[0])
		return s
	}
	return v.String()
}

// setCell — новое значение ячейки; option — новый вариант столбца.
func (m model) setCell(t *table, key, name string, v database.Value, option string) (model, tea.Cmd) {
	i := t.rowAt(key)
	if i < 0 {
		m.err = errRowGone.Error()
		return m, nil
	}
	r := t.rows[i]
	if sameValue(r.Values[name], v) && !r.Locked[name] {
		return m, nil
	}
	o := tableOp{key: key, field: name}
	if r.File != "" {
		o.note, o.prop, o.kind, o.value = r.File, name, t.db.KindOf(name), v
	}
	if option != "" || r.ID != "" {
		o.change = func(db *database.Database) error {
			if option != "" {
				if err := db.AddOption(name, option); err != nil {
					return err
				}
			}
			if r.ID == "" {
				return nil
			}
			return db.Set(r.ID, name, v...)
		}
	}
	return m.tableDo(t, o)
}

// saveCell — сохранить набранное и закрыть поле; ok — false: не подходит, поле
// осталось. Список просто закрывается: выбирают в нём Enter.
func (m model) saveCell(t *table) (model, tea.Cmd, bool) {
	f := t.field
	m.err = ""
	text := strings.TrimSpace(string(f.text))
	switch {
	case f.ask != "": // отвечает только Enter
		t.closeCell()
		return m, nil, true
	case f.date != nil:
		m, cmd := m.saveDate(t)
		return m, cmd, true
	case f.name == database.FileName:
		return m.saveName(t, text)
	case f.pick, string(f.text) == f.was:
		t.closeCell()
		return m, nil, true
	}
	v, err := f.kind.Read(string(f.text))
	if err != nil {
		m.err = err.Error()
		return m, nil, false
	}
	t.closeCell()
	m, cmd := m.setCell(t, f.key, f.name, v, "")
	return m, cmd, true
}

// saveName — имя готово: новая запись или новое имя строки. Пустое — ничего.
func (m model) saveName(t *table, name string) (model, tea.Cmd, bool) {
	f := t.field
	if name == "" || name == f.was {
		t.closeCell()
		return m, nil, true
	}
	if f.key == "" {
		t.closeCell()
		id, view := database.NewID(), t.db.Views[t.view].Name
		t.picked, t.key, t.col = true, "#"+id, t.nameAt()
		t.keep = append(t.keep, t.key)
		m, cmd := m.tableDo(t, tableOp{key: t.key, field: f.name, change: func(db *database.Database) error {
			return db.InsertRecord(id, name, db.ViewAt(view))
		}})
		return m, cmd, true
	}
	i := t.rowAt(f.key)
	if i < 0 {
		t.closeCell()
		return m, nil, true
	}
	r := t.rows[i]
	if r.File == "" {
		t.closeCell()
		m, cmd := m.tableDo(t, tableOp{key: f.key, field: f.name, change: func(db *database.Database) error { return db.SetName(r.ID, name) }})
		return m, cmd, true
	}
	name += filepath.Ext(r.File)
	err := checkName(name)
	to := filepath.Join(parentOf(r.File), name)
	if err == nil {
		if _, serr := os.Lstat(filepath.Join(m.base, to)); serr == nil {
			err = errExists
		}
	}
	if err != nil {
		m.err = err.Error()
		return m, nil, false
	}
	t.closeCell()
	m, cmd := m.tableDo(t, tableOp{key: f.key, field: f.name, file: func(base string) (treeOpMsg, []step, [][2]string, []string) {
		steps, moves, err := moveWithLayers(base, r.File, to) // как в дереве
		return treeOpMsg{err: err}, steps, moves, nil
	}})
	return m, cmd, true
}

// deleteRow — убрать строку под курсором: запись — из базы, заметку — в корзину.
func (m model) deleteRow(t *table) (model, tea.Cmd) {
	if t.row >= len(t.rows) {
		return m, nil
	}
	r := t.rows[t.row]
	o := tableOp{key: r.Key(), field: database.FileName}
	if r.ID != "" {
		o.change = func(db *database.Database) error { return db.RemoveRecord(r.ID) }
	} else {
		o.file = func(base string) (treeOpMsg, []step, [][2]string, []string) {
			steps, gone, err := trashWithLayers(base, r.File)
			return treeOpMsg{err: err}, steps, nil, gone
		}
	}
	return m.tableDo(t, o)
}

// cellKey — клавиша, пока в ячейке что-то вводится.
func (m model) cellKey(t *table, msg tea.KeyPressMsg, k string) (model, tea.Cmd) {
	f := t.field
	if t.run != nil && (k == "enter" || k == "tab") {
		return m.runKey(t, k)
	}
	if f.date != nil {
		if m, cmd, ok := m.dateKey(t, msg, k); ok { // datefield.go
			return m, cmd
		}
	}
	switch k {
	case "esc":
		m.err = ""
		t.closeCell()
		return m, nil
	case "ctrl+c":
		return m, copyText(string(f.text))
	case "ctrl+v":
		return m, pasteCell(t.pasteHere(""))
	case "ctrl+g": // новый пароль вместо набранного
		if t.newPass(f) {
			f.text = []rune(newPassword(m.set.passLen(), !m.set.PlainPass))
			f.pos, f.picked, m.err = len(f.text), time.Now(), ""
		}
		return m, nil
	case "enter":
		if f.pick {
			return m.pickItem(t)
		}
		m, cmd, _ := m.saveCell(t)
		return m, cmd
	case "tab", "shift+tab":
		return m.tabCell(t, map[string]int{"tab": 1, "shift+tab": -1}[k])
	}
	if f.edit(msg, k, t.valueOf(f)) {
		m.err = ""
	}
	return m, nil
}

// newPass — в поле f бывает пароль: Ctrl+G его придумает.
func (t *table) newPass(f *cellField) bool {
	return t.db.Pass && f.kind == database.Text && f.name != database.FileName
}

// edit — клавиша в самом поле: каретка, набор, строка списка; v — что сейчас стоит.
// Ответ — набранное менялось.
func (f *cellField) edit(msg tea.KeyPressMsg, k string, v database.Value) bool {
	switch k {
	case "home":
		f.pos, f.picked = 0, time.Now()
		return false
	case "end":
		f.pos, f.picked = len(f.text), time.Now()
		return false
	case "delete":
		if f.pos < len(f.text) {
			f.text = slices.Delete(f.text, f.pos, f.pos+1)
			f.typed(v)
		}
		return false
	case "up", "down":
		if n := len(f.items(v)); f.pick && n > 0 {
			f.sel = (f.sel + n + map[string]int{"up": -1, "down": 1}[k]) % n
		}
		return false
	}
	text, pos, ok := theme.EditCaret(msg, f.text, f.pos, CellMax)
	if !ok {
		return false
	}
	changed := string(text) != string(f.text) || len(text) != len(f.text)
	f.text, f.pos, f.picked = text, pos, time.Now()
	if changed || k == "backspace" || msg.Text != "" {
		f.typed(v)
		return true
	}
	return false
}

// insert — вставить text у каретки, одной строкой.
func (f *cellField) insert(text string, v database.Value) {
	in := []rune(strings.Join(strings.Fields(text), " "))
	f.text = slices.Insert(f.text, f.pos, in[:min(len(in), max(CellMax-len(f.text), 0))]...)
	f.pos = min(f.pos+len(in), len(f.text))
	f.typed(v)
}

// typed — набранное изменилось: в списке выбран первый подходящий.
func (f *cellField) typed(v database.Value) {
	f.picked = time.Now()
	if f.pick {
		f.sel = 0
		if len(f.text) == 0 {
			f.sel = f.start(v)
		}
	}
}

// tabCell — сохранить и перейти на d столбцов: там — сразу править. Галочка и
// сведения о файле поля не имеют: на первой курсор просто останавливается,
// вторые пропускаются. Дальше столбцов нет — курсор остаётся. Строка с новым
// значением ушла из вида (фильтр) — на её месте чужая, её не править.
func (m model) tabCell(t *table, d int) (model, tea.Cmd) {
	f := t.field
	if f.ask != "" {
		return m, nil
	}
	key := ""
	if t.row < len(t.rows) {
		key = t.rows[t.row].Key()
	}
	var saved tea.Cmd
	if f.pick && len(f.text) > 0 {
		m, saved = m.pickItem(t)
		t.closeCell()
	} else {
		mm, cmd, ok := m.saveCell(t)
		if !ok {
			return mm, nil
		}
		m, saved = mm, cmd
	}
	if t.row >= len(t.rows) || key != "" && t.rows[t.row].Key() != key {
		return m, saved
	}
	if f.side {
		m, cmd := m.tabCard(t, f.name, d) // siderow.go
		return m, tea.Batch(saved, cmd)
	}
	for c := t.col + d; c >= 0 && c < len(t.fields); c += d {
		if t.fixed(c) || t.rows[t.row].Locked[t.fields[c].Name] {
			continue
		}
		t.moveTo(t.row, c)
		if t.kinds[c] == database.Check {
			return m, saved
		}
		m, cmd := m.enterCell(t)
		return m, tea.Batch(saved, cmd)
	}
	return m, saved
}

// tablePasteMsg — вставить text в ячейку, где нажали Ctrl+V.
type tablePasteMsg struct {
	t         *table
	key, name string
	field     bool // в поле, которое тогда было открыто
	text      string
}

// pasteHere — вставка text туда, где сейчас курсор.
func (t *table) pasteHere(text string) tablePasteMsg {
	p := tablePasteMsg{t: t, key: t.key, name: t.fieldName(t.col), text: text}
	if t.field != nil {
		p.key, p.name, p.field = t.field.key, t.field.name, true
	}
	return p
}

// pasteCell — прочитать буфер обмена для вставки p.
func pasteCell(p tablePasteMsg) tea.Cmd {
	return func() tea.Msg {
		text, err := clipPaste()
		if err != nil {
			return clipErrMsg{err}
		}
		p.text = text
		return p
	}
}

// tablePaste — вставить: в поле — у каретки, иначе — вместо значения.
func (m model) tablePaste(p tablePasteMsg) (model, tea.Cmd) {
	t := p.t
	text := strings.TrimRight(strings.ReplaceAll(p.text, "\r", ""), "\n")
	if t != m.shownTable() || !t.ready || t.err != "" || !m.write() || text == "" {
		return m, nil
	}
	if f := t.field; f != nil {
		if p.field && f.key == p.key && f.name == p.name && f.date != nil {
			v, err := f.kind.Read(text)
			if err != nil {
				m.err = err.Error()
				return m, nil
			}
			m.err = ""
			f.date.set(v)
		} else if p.field && f.key == p.key && f.name == p.name {
			m.err = ""
			f.insert(text, t.valueOf(f))
		}
		return m, nil
	}
	c, i := t.column(p.name), t.rowAt(p.key)
	if p.field || c < 0 || p.name == database.FileName || i < 0 || t.fixed(c) {
		return m, nil
	}
	if t.rows[i].Locked[p.name] {
		m.err = errInTheNote.Error()
		return m, nil
	}
	in, kind := []string{strings.ReplaceAll(text, "\n", " ")}, t.kinds[c]
	if kind == database.Multi {
		in = strings.FieldsFunc(text, func(r rune) bool { return r == ',' || r == '\n' })
	}
	v, err := kind.Read(in...)
	if err != nil {
		m.err = err.Error()
		return m, nil
	}
	return m.setCell(t, p.key, p.name, v, "")
}

// copied — что скопирует Ctrl+C.
func (t *table) copied() string {
	if t.row >= len(t.rows) {
		return ""
	}
	r := t.rows[t.row]
	if t.onName() {
		return r.Name
	}
	if v := r.Values[t.fieldName(t.col)]; t.kinds[t.col] == database.Totp && !v.Empty() { // код, а не ключ
		code, _ := database.Totp.Secret(v, passNow())
		return code
	}
	return cellText(t.kinds[t.col], r.Values[t.fieldName(t.col)])
}

// ——— Список под ячейкой ———

// pickRow — строка списка: value — что выберут; add — такого ещё нет; none —
// убрать значение.
type pickRow struct {
	value         string
	on, add, none bool
}

// valueOf — что сейчас стоит в ячейке поля.
func (t *table) valueOf(f *cellField) database.Value {
	if i := t.rowAt(f.key); i >= 0 {
		return t.rows[i].Values[f.name]
	}
	return nil
}

// start — с какой строки список открывается: у choice — с нынешнего значения.
func (f *cellField) start(v database.Value) int {
	if f.kind == database.Choice && !v.Empty() {
		return max(slices.Index(f.all, v[0]), 0)
	}
	return 0
}

// items — строки списка, когда в ячейке v: подходящие набранному; ничто с ним не совпало — ещё и
// «+ набранное»; у choice со значением — «none», чтобы его убрать.
func (f *cellField) items(v database.Value) []pickRow {
	fold := func(s string) string { return strings.ReplaceAll(strings.ToLower(s), "ё", "е") }
	typed := strings.TrimSpace(string(f.text))
	exact := false
	var out []pickRow
	for _, s := range f.all {
		if strings.Contains(fold(s), fold(typed)) {
			out = append(out, pickRow{value: s, on: slices.Contains(v, s)})
			exact = exact || fold(s) == fold(typed)
		}
	}
	if typed != "" && !exact && f.ask == "" {
		out = append(out, pickRow{value: typed, add: true})
	}
	if typed == "" && f.kind == database.Choice && !v.Empty() {
		out = append(out, pickRow{none: true})
	}
	return out
}

// pickItem — Enter в списке.
func (m model) pickItem(t *table) (model, tea.Cmd) {
	f := t.field
	list := f.items(t.valueOf(f))
	if f.ask != "" && f.sel >= len(list) {
		return m, nil
	}
	if f.sel >= len(list) {
		t.closeCell()
		return m, nil
	}
	it := list[f.sel]
	if f.ask != "" {
		t.closeCell()
		if f.ask == askType {
			return m.makeNote(t, f.key, f.folder, it.value)
		}
		return m.makeNote(t, f.key, it.value, "")
	}
	option := ""
	if it.add {
		option = it.value
	}
	if f.kind == database.Choice {
		v := database.Value{it.value}
		if it.none {
			v = nil
		}
		t.closeCell()
		return m.setCell(t, f.key, f.name, v, option)
	}
	v := slices.Clone(t.valueOf(f))
	if i := slices.Index(v, it.value); i >= 0 {
		v = slices.Delete(v, i, i+1)
	} else {
		v = append(v, it.value)
	}
	if it.add {
		f.all = append(slices.Clone(f.all), it.value)
	}
	if len(f.text) > 0 { // набранное сделало своё дело: снова весь список, курсор — на выбранном
		f.text, f.pos = nil, 0
		f.sel = max(slices.Index(f.all, it.value), 0)
	}
	return m.setCell(t, f.key, f.name, v, option)
}

// PickW и PickH — самый большой список под ячейкой.
const (
	PickW = 40
	PickH = 10
)

// pickBox — список окном: где его левый верхний угол в таблице и какая строка в
// нём первая. Снизу не влезает — над ячейкой.
func (m model) pickBox(st theme.Styles, t *table, l layout) (box []string, x, y, first int) {
	cx, cy, _ := t.cellPlace(l)
	return t.field.pickBox(st, t.field.items(t.valueOf(t.field)), l, cx, cy)
}

// pickBox — то же у поля в столбце cx, строке cy места l; list — строки списка.
func (f *cellField) pickBox(st theme.Styles, list []pickRow, l layout, cx, cy int) (box []string, x, y, first int) {
	if len(list) == 0 {
		return nil, 0, 0, 0
	}
	below, above := l.h-cy-1, cy
	h := min(len(list), PickH, max(below, above)-2)
	if h < 1 {
		return nil, 0, 0, 0
	}
	first = max(min(f.sel-h/2, len(list)-h), 0)
	inner := 12
	for _, it := range list {
		inner = max(inner, min(ansi.StringWidth(safeName(it.value))+5, PickW, l.editW-2))
	}
	var lines []string
	for i := first; i < first+h; i++ {
		it, bg, fg := list[i], lipgloss.NewStyle(), st.Gray[1]
		mark := " "
		if i == f.sel {
			bg, fg, mark = bg.Background(st.Tint[theme.Inactive]), st.Gray[3], theme.GlyphCursor
		}
		state := theme.Inactive
		if it.on {
			state = theme.Active
		}
		glyph := bg.Foreground(st.Color(state)).Render(theme.Glyph(state))
		name := safeName(it.value)
		switch {
		case it.add:
			glyph = bg.Foreground(fg).Render("+")
		case f.ask != "":
			glyph = bg.Render(" ")
		case it.none:
			name = "none"
		}
		name = ansi.Truncate(name, inner-5, "…")
		name += strings.Repeat(" ", max(inner-4-ansi.StringWidth(name), 0))
		lines = append(lines, bg.Render(" ")+bg.Foreground(st.Gray[3]).Render(mark)+glyph+bg.Foreground(fg).Render(" "+name))
	}
	box = strings.Split(st.Panel(inner+2, st.FrameLine(inner), lines, st.FrameLine(inner)), "\n")
	x, y = max(min(cx, l.editW-inner-2), 0), cy+1
	if below < h+2 && above > below {
		y = cy - len(box)
	}
	return box, x, y, first
}

// fieldLayout — место, от которого считается открытое поле: таблица или боковая
// панель.
func (m model) fieldLayout(t *table) layout {
	l := m.layout()
	if t.field != nil && t.field.side {
		l.editX, l.editW = l.sideX, l.sideW
	}
	return l
}

// cellPlace — где поле в таблице или в панели: столбец, строка и ширина.
func (t *table) cellPlace(l layout) (x, y, w int) {
	if t.field.side {
		return t.card.place(t.field.name, l.editW)
	}
	y = tableHead + t.row - t.top
	for _, s := range t.spans(l.editW) {
		if s.col == t.col && t.field.date != nil {
			w := min(max(s.w, t.field.date.width()), l.editW)
			return max(min(s.x, l.editW-w), 0), y, w
		}
		if s.col == t.col {
			w := max(s.w, min(CellW, l.editW))
			w = min(max(w, ansi.StringWidth(safeName(string(t.field.text)))+3), l.editW)
			return max(min(s.x, l.editW-w), 0), y, w
		}
	}
	return 0, y, min(CellW, l.editW)
}

// cellOverlay — поле и список поверх строк таблицы; вопрос — у строки курсора.
func (m model) cellOverlay(st theme.Styles, t *table, l layout, rows []string) []string {
	if t.ask != "" && t.row < len(t.rows) {
		chip := " " + st.Chip(theme.Alert, t.ask) + " "
		w := lipgloss.Width(chip)
		x := max(min(t.spans(l.editW)[0].w, l.editW-w), 0)
		return overlay(rows, []string{chip}, x, tableHead+t.row-t.top, l.editW)
	}
	if t.field == nil || t.field.side {
		return rows
	}
	return m.fieldOverlay(st, t, l, rows)
}

// fieldOverlay — поле, а под ним — список или календарь поверх строк rows места l.
func (m model) fieldOverlay(st theme.Styles, t *table, l layout, rows []string) []string {
	x, y, w := t.cellPlace(l)
	if t.field.ask == "" || len(t.field.text) > 0 { // пока ответ не ищут, видно имя записи
		rows = overlay(rows, []string{t.field.line(st, m.now, w)}, x, y, l.editW)
	}
	if t.field.date != nil {
		if box, x, y := t.dateBox(st, l); box != nil {
			rows = overlay(rows, box, x, y, l.editW)
		}
	}
	if t.field.pick {
		if box, x, y, _ := m.pickBox(st, t, l); box != nil {
			rows = overlay(rows, box, x, y, l.editW)
		}
	}
	return rows
}

// line — поле шириной w: набранное и каретка; длинное сдвигается так, чтобы
// каретка была видна.
func (f *cellField) line(st theme.Styles, now time.Time, w int) string {
	if f.date != nil {
		return f.date.line(st, now, f.picked, w)
	}
	bg := lipgloss.NewStyle().Background(st.MarkBg[theme.Inactive])
	room := max(w-3, 1) // поля по знаку и каретка
	before, after := safeName(string(f.text[:f.pos])), safeName(string(f.text[f.pos:]))
	keep := min(ansi.StringWidth(after), room/2)
	if n := ansi.StringWidth(before); n > room-keep {
		before = ansi.TruncateLeft(before, n-(room-keep)+1, "…")
	}
	after = ansi.Truncate(after, max(room-ansi.StringWidth(before), 0), "…")
	text := bg.Foreground(st.Gray[3])
	s := text.Render(" "+before) + bg.Foreground(st.Blink(now, f.picked)).Render(theme.GlyphCaret) + text.Render(after)
	return s + bg.Render(strings.Repeat(" ", max(w-lipgloss.Width(s), 0)))
}

// clickCell — щелчок, пока идёт ввод: по строке списка — выбрать её, по самому
// полю — ничего; мимо — набранное сохраняется, и щелчок идёт дальше (done —
// false). Не подходит столбцу — поле остаётся.
func (m model) clickCell(t *table, ms tea.Mouse) (_ model, _ tea.Cmd, done bool) {
	l := m.fieldLayout(t)
	x, y := ms.X-l.editX, ms.Y-1
	if t.field.date != nil {
		if m, cmd, ok := m.dateClick(t, l, x, y); ok { // datefield.go
			return m, cmd, true
		}
	}
	if t.field.pick {
		if box, bx, by, first := m.pickBox(m.st, t, l); box != nil && x >= bx && x < bx+lipgloss.Width(box[0]) && y >= by && y < by+len(box) {
			if y > by && y < by+len(box)-1 {
				t.field.sel = first + y - by - 1
				m, cmd := m.pickItem(t)
				return m, cmd, true
			}
			return m, nil, true
		}
	}
	if fx, fy, fw := t.cellPlace(l); y == fy && x >= fx && x < fx+fw {
		return m, nil, true
	}
	m, cmd, ok := m.saveCell(t)
	return m, cmd, !ok
}

// hints — подсказки, пока идёт ввод.
func (f *cellField) hints() []theme.KeyHint {
	next := theme.KeyHint{Key: "tab", Do: "next"}
	switch {
	case f.date != nil:
		return append(f.date.hints(), theme.KeyHint{Key: "enter", Do: "save"}, theme.KeyHint{Key: "esc", Do: "cancel"}, next)
	case f.ask == askWhere:
		return []theme.KeyHint{{Key: "↑↓", Do: "move"}, {Key: "enter", Do: "create here"}, {Key: "esc", Do: "cancel"}}
	case f.ask != "":
		return []theme.KeyHint{{Key: "↑↓", Do: "move"}, {Key: "enter", Do: "create"}, {Key: "esc", Do: "cancel"}}
	case f.kind == database.Multi:
		return []theme.KeyHint{{Key: "↑↓", Do: "move"}, {Key: "enter", Do: "toggle"}, {Key: "esc", Do: "close"}, next}
	case f.pick:
		return []theme.KeyHint{{Key: "↑↓", Do: "move"}, {Key: "enter", Do: "pick"}, {Key: "esc", Do: "cancel"}, next}
	}
	return []theme.KeyHint{{Key: "enter", Do: "save"}, {Key: "esc", Do: "cancel"}, next}
}
