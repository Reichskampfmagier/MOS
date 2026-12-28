package main

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"mos/internal/database"
	"mos/internal/theme"
)

// Правка дополнительных свойств в боковой панели (noteprops.go) и в окне Ctrl+O
// (propwin.go). Поле — такое же, как в
// ячейке таблицы (cellField): вид — по значению. «+ add» спрашивает имя, потом вид — у
// свойства, которое есть в других заметках, он известен — и значение.
//
// Свойства доски пишет она сама (boardfile.go): Neovim её не открывает.
//
// Новое начало файла собирает database, а ставит его Neovim (bericht.lua): отмена общая с
// текстом, курсор и то, что видно, остаются на месте. В файле тем временем могло стать
// иначе — тогда он ничего не меняет и говорит об этом.

// propStep — что вводится.
type propStep int

const (
	propName  propStep = iota // имя: нового свойства или другое у прежнего
	propPick                  // вид нового
	propValue                 // значение
)

// propField — открытое поле.
type propField struct {
	cellField // name — свойство, у нового — его имя
	step      propStep
	at        string // строка свойства; "" — новое
}

func (f *propField) adds() bool { return f.at == "" }

// propKinds — виды нового свойства. Ссылка — текст со ссылкой.
var propKinds = []struct {
	name string
	kind database.Kind
}{{"text", database.Text}, {"number", database.Number}, {"date", database.Date}, {"checkbox", database.Check}, {"list", database.Multi}, {propLink, database.Text}}

const propLink = "link"

var (
	errPropComplex = errors.New("too complex: edit it in the text")
	errPropTaken   = errors.New("property already exists")
)

// ——— Свойства других заметок ———

// propBook — какие свойства есть в базе: вид каждого и что стоит в списках. Читается
// заново, когда нужно; в прочитанных файлах — только изменившееся.
type propBook struct {
	cache  noteCache
	busy   bool
	kinds  map[string]database.Kind
	values map[string][]string
}

type propBookMsg struct {
	book   *propBook
	kinds  map[string]database.Kind
	values map[string][]string
}

func (m model) readBook() tea.Cmd {
	b := m.book
	if b.busy || m.files == nil {
		return nil
	}
	b.busy = true
	base := m.base
	var files []string
	for _, f := range m.files.all {
		if database.IsNote(f.path) && !inArchive(f.path) {
			files = append(files, f.path)
		}
	}
	return func() tea.Msg {
		msg := propBookMsg{b, map[string]database.Kind{}, map[string][]string{}}
		for _, n := range b.cache.read(base, files) {
			for _, name := range n.Props.Names() {
				v, ok := n.Props.Get(name)
				if !ok || v.Empty() {
					continue
				}
				k := noteProp{value: v, list: n.Props.IsList(name)}.kind()
				if was, ok := msg.kinds[name]; ok && was != k { // где как: самый общий
					k = database.Text
					if was == database.Multi || n.Props.IsList(name) {
						k = database.Multi
					}
				}
				msg.kinds[name] = k
				if n.Props.IsList(name) {
					msg.values[name] = append(msg.values[name], v...)
				}
			}
		}
		for name, v := range msg.values {
			slices.SortFunc(v, database.CompareText)
			msg.values[name] = slices.Compact(v)
		}
		return msg
	}
}

// bookCame — прочитано: открытому списку — его варианты.
func (m model) bookCame(msg propBookMsg) model {
	msg.book.busy = false
	if msg.book != m.book {
		return m // база уже другая
	}
	m.book.kinds, m.book.values = msg.kinds, msg.values
	if f := m.panel.field; f != nil && f.step == propValue && f.pick {
		on := ""
		if list := f.items(m.fieldValue()); f.sel < len(list) {
			on = list[f.sel].value
		}
		f.all = m.listOf(f.name, f.all)
		f.sel = max(slices.IndexFunc(f.items(m.fieldValue()), func(r pickRow) bool { return r.value == on }), 0)
	}
	return m
}

// listOf — из чего выбирать в списке name: что в нём есть и что есть у других.
func (m model) listOf(name string, have []string) []string {
	all := slices.Concat(have, m.book.values[name])
	slices.SortFunc(all, database.CompareText)
	return slices.Compact(all)
}

// ——— Открыть и закрыть ———

func (m *model) openProp(f *propField) tea.Cmd {
	m.err, m.panel.props.ask = "", false
	f.picked = time.Now()
	if f.step != propValue || f.date == nil && f.pos == 0 {
		f.pos = len(f.text)
	}
	m.panel.field = f
	return m.startTick()
}

// fieldValue — что стоит в свойстве открытого поля.
func (m model) fieldValue() database.Value {
	if i := m.propAt(m.panel.field.name); i >= 0 {
		return m.factsOf(m.doc()).props[i].value
	}
	return nil
}

// editProp — править значение свойства name; галочка переключается сразу.
func (m model) editProp(name string) (model, tea.Cmd) {
	i := m.propAt(name)
	if i < 0 || !m.write() {
		return m, nil
	}
	x := m.factsOf(m.doc()).props[i]
	if x.opaque {
		m.err = errPropComplex.Error()
		return m, nil
	}
	kind := x.kind()
	if k, ok := m.book.kinds[name]; ok && x.value.Empty() {
		kind = k
	}
	if kind == database.Check {
		on := "true"
		if x.value.String() == on {
			on = "false"
		}
		m.setProp(name, kind, database.Value{on})
		return m, nil
	}
	return m.openValue(&propField{at: name, cellField: cellField{name: name, kind: kind}}, x.value)
}

// openValue — поле значения: сейчас там v.
func (m model) openValue(f *propField, v database.Value) (model, tea.Cmd) {
	f.step, f.text, f.pos = propValue, nil, 0
	var read tea.Cmd
	switch f.kind {
	case database.Multi:
		f.pick, f.all = true, m.listOf(f.name, v)
		read = m.readBook()
	case database.Date:
		f.date = newDateField(v, time.Now())
	default:
		f.was = v.String()
		f.text = []rune(f.was)
	}
	return m, tea.Batch(m.openProp(f), read)
}

// addProp — «+ add»: имя нового.
func (m model) addProp() (model, tea.Cmd) {
	if f := m.factsOf(m.doc()); !m.write() || !f.known || f.bad {
		return m, nil
	}
	return m, tea.Batch(m.openProp(&propField{step: propName}), m.readBook())
}

// renameProp — Ctrl+N.
func (m model) renameProp(name string) (model, tea.Cmd) {
	if !m.write() || m.propAt(name) < 0 {
		return m, nil
	}
	return m, m.openProp(&propField{step: propName, at: name, cellField: cellField{was: name, text: []rune(name)}})
}

// ——— Запись ———

// writeProps — начало файла станет таким, как его вернёт change; ok — false: не вышло,
// внизу — почему.
func (m *model) writeProps(change func(text string) (string, error)) bool {
	if m.board() != "" {
		return m.boardProps(change) // boardfile.go
	}
	f := m.factsOf(m.doc())
	if m.ed == nil || m.nvimDown || !m.write() {
		return false
	}
	text := ""
	if f.raw != "" {
		text = "---\n" + f.raw + "\n---\n"
	}
	out, err := change(text)
	if err != nil {
		m.err = err.Error()
		return false
	}
	raw := rawProps(out)
	lines := []string{}
	if strings.TrimSpace(raw) != "" { // не осталось ничего — нет и пустых ---
		lines = strings.Split("---\n"+raw+"\n---", "\n")
	} else {
		raw = ""
	}
	if !m.ed.lua("lagezentrum_props(...)", filepath.Base(m.doc()), f.raw, lines) {
		m.err = "nvim: " + errLost.Error()
		return false
	}
	m.err = ""
	m.setProps(m.doc(), raw) // Neovim скажет то же; следующая правка может быть раньше
	return true
}

// rawProps — свойства из начала файла head — без ---.
func rawProps(head string) string {
	return strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(head, "---\n"), "---\n"), "\n---\n")
}

func (m *model) setProp(name string, kind database.Kind, v database.Value) bool {
	return m.writeProps(func(text string) (string, error) { return database.SetProp(text, name, kind, v) })
}

// removeProp — убрать свойство; что показывать, помнится: удаление можно отменить.
func (m model) removeProp(name string) (model, tea.Cmd) {
	m.writeProps(func(text string) (string, error) { return database.RemoveProp(text, name) })
	return m, nil
}

// saveProp — сохранить набранное и закрыть поле; ok — false: не подходит, поле осталось.
func (m model) saveProp() (_ model, _ tea.Cmd, ok bool) {
	f := m.panel.field
	m.err = ""
	name := strings.TrimSpace(string(f.text))
	switch {
	case f.step == propPick, f.pick:
		m.panel.field = nil
		return m, nil, true
	case f.step == propName:
		if name == "" || f.adds() || name == f.at { // имя нового без значения — ещё не свойство
			m.panel.field = nil
			return m, nil, true
		}
		return m.saveNewName(name)
	case f.date != nil:
		if v, changed := f.date.value(); changed && !m.setProp(f.name, f.kind, v) {
			return m, nil, false
		}
		m.panel.field = nil
		m.panel.props.cur = propKey + f.name
		return m, nil, true
	}
	text, kind := strings.TrimSpace(string(f.text)), f.kind
	if text == "[[]]" {
		text = ""
	}
	if !f.adds() && string(f.text) == f.was {
		m.panel.field = nil
		return m, nil, true
	}
	v, err := kind.Read(text)
	if err != nil && !f.adds() { // было число, стало слово
		kind = database.Text
		v, err = kind.Read(text)
	}
	if err != nil {
		m.err = err.Error()
		return m, nil, false
	}
	if !m.setProp(f.name, kind, v) {
		return m, nil, false
	}
	m.panel.field = nil
	m.panel.props.cur = propKey + f.name
	return m, nil, true
}

// checkPropName — name не занято; у журнала заняты и его настройки.
func (m model) checkPropName(name string) error {
	if m.propAt(name) >= 0 || ownProp(m.doc(), name) {
		return errPropTaken
	}
	return nil
}

// saveNewName — свойство поля зовётся name: показано оно так же, как прежде.
func (m model) saveNewName(name string) (model, tea.Cmd, bool) {
	from := m.panel.field.at
	if err := m.checkPropName(name); err != nil {
		m.err = err.Error()
		return m, nil, false
	}
	here, _ := m.propShown(m.doc(), from)
	if !m.writeProps(func(text string) (string, error) { return database.RenameProp(text, from, name) }) {
		return m, nil, false
	}
	m.panel.field = nil
	m.panel.props.cur = propKey + name
	m.setOwn(m.doc(), from, m.tree.shown[from])
	m.setOwn(m.doc(), name, here)
	m.tellShown()
	return m, m.saveTree(), true
}

// nameDone — имя нового свойства готово: дальше вид или, если он известен, значение.
func (m model) nameDone() (model, tea.Cmd) {
	f := m.panel.field
	name := strings.TrimSpace(string(f.text))
	if name == "" {
		m.panel.field = nil
		return m, nil
	}
	err := m.checkPropName(name)
	if err == nil {
		_, err = database.SetProp("", name, database.Text, nil) // годится ли такое имя
	}
	if err != nil {
		m.err = err.Error()
		return m, nil
	}
	f = &propField{cellField: cellField{name: name}}
	if k, ok := m.book.kinds[name]; ok {
		return m.kindDone(f, k, false)
	}
	f.step, f.pick, f.ask = propPick, true, "kind"
	for _, k := range propKinds {
		f.all = append(f.all, k.name)
	}
	return m, m.openProp(f)
}

// kindDone — вид нового свойства поля f выбран.
func (m model) kindDone(f *propField, kind database.Kind, link bool) (model, tea.Cmd) {
	f = &propField{cellField: cellField{name: f.name, kind: kind}}
	if kind == database.Check {
		m.panel.field = nil
		if m.setProp(f.name, kind, database.Value{"false"}) {
			m.panel.props.cur = propKey + f.name
		}
		return m, nil
	}
	m, cmd := m.openValue(f, nil)
	if link {
		f.text, f.pos = []rune("[[]]"), 2
	}
	return m, cmd
}

// pickProp — Enter в списке: вид нового свойства или пункт значения-списка.
func (m model) pickProp() (model, tea.Cmd) {
	f := m.panel.field
	list := f.items(m.fieldValue())
	if f.sel >= len(list) {
		if f.step == propValue {
			m.panel.field = nil
		}
		return m, nil
	}
	it := list[f.sel]
	if f.step == propPick {
		for _, k := range propKinds {
			if k.name == it.value {
				return m.kindDone(f, k.kind, k.name == propLink)
			}
		}
		return m, nil
	}
	v := slices.Clone(m.fieldValue())
	if i := slices.Index(v, it.value); i >= 0 {
		v = slices.Delete(v, i, i+1)
	} else {
		v = append(v, it.value)
	}
	if it.add {
		f.all = m.listOf(f.name, append(slices.Clone(f.all), it.value))
	}
	if len(f.text) > 0 {
		f.text, f.pos = nil, 0
		f.sel = max(slices.Index(f.all, it.value), 0)
	}
	if m.setProp(f.name, f.kind, v) && f.adds() { // теперь оно есть: дальше правится
		f.at = f.name
	}
	return m, nil
}

// ——— Клавиши ———

// propFieldKey — клавиша, пока поле открыто.
func (m model) propFieldKey(msg tea.KeyPressMsg, k string) (model, tea.Cmd) {
	f := m.panel.field
	switch k {
	case "esc":
		m.err, m.panel.field = "", nil
		return m, nil
	case "tab", "shift+tab":
		return m.tabProp(map[string]int{"tab": 1, "shift+tab": -1}[k])
	case "ctrl+v":
		return m, func() tea.Msg {
			text, err := clipPaste()
			if err != nil {
				return clipErrMsg{err}
			}
			return propPasteMsg{f, text}
		}
	case "enter":
		switch {
		case msg.IsRepeat: // клавишу держат: открыть и сразу сохранить — не то
			return m, nil
		case f.pick:
			return m.pickProp()
		case f.step == propName && f.adds():
			return m.nameDone()
		case f.date != nil:
			f.date.take()
		}
		m, cmd, _ := m.saveProp()
		return m, cmd
	}
	if f.date != nil {
		cmd := f.date.field(msg, k)
		m.err, f.picked = "", time.Now()
		return m, cmd
	}
	if f.edit(msg, k, m.fieldValue()) {
		m.err = ""
	}
	if k == "ctrl+c" {
		return m, copyText(string(f.text))
	}
	return m, nil
}

// field — клавиша в поле даты, кроме общих для всех полей.
func (f *dateField) field(msg tea.KeyPressMsg, k string) tea.Cmd {
	switch k {
	case "ctrl+c":
		if f.state != dateCleared {
			s, _ := dateText(f.day().String())
			return copyText(s)
		}
	case "backspace":
		f.erase()
	case "ctrl+backspace", "alt+backspace":
		f.clear()
	case "d":
		f.now()
	case "t":
		f.toggleTime()
	default:
		f.key(msg, k)
	}
	return nil
}

// tabProp — сохранить и править соседнее свойство; галочка поля не имеет: на ней курсор
// останавливается.
func (m model) tabProp(d int) (model, tea.Cmd) {
	f := m.panel.field
	if f.step == propPick || f.step == propName && f.adds() {
		return m, nil
	}
	var cmd tea.Cmd
	if f.pick && len(f.text) > 0 {
		m, cmd = m.pickProp()
	}
	m, saved, ok := m.saveProp()
	cmd = tea.Batch(cmd, saved)
	if !ok {
		return m, cmd
	}
	props := m.factsOf(m.doc()).props
	i := m.propAt(strings.TrimPrefix(m.panel.props.cur, propKey))
	for i += d; i >= 0 && i < len(props); i += d {
		if props[i].opaque || props[i].kind() == database.Check { // у галочки поля нет
			continue
		}
		m.panel.props.cur = propKey + props[i].name
		m, next := m.editProp(props[i].name)
		return m, tea.Batch(cmd, next)
	}
	return m, cmd
}

// propPasteMsg — вставить text в поле f, где нажали Ctrl+V.
type propPasteMsg struct {
	f    *propField
	text string
}

func (m model) propPaste(msg propPasteMsg) model {
	f := m.panel.field
	if f == nil || f != msg.f {
		return m
	}
	m.err = ""
	if f.date != nil {
		v, err := f.kind.Read(strings.TrimSpace(msg.text))
		if err != nil {
			m.err = err.Error()
			return m
		}
		f.date.set(v)
		return m
	}
	f.insert(msg.text, m.fieldValue())
	return m
}

// propsKey — клавиша на экране высотой h, поля нет.
func (m model) propsKey(k string, h int) (model, tea.Cmd) {
	s, rows := &m.panel.props, m.propRows()
	r := rows[s.index(rows)]
	if s.ask {
		if k == "x" { // повторное нажатие ничего не меняет
			return m, nil
		}
		if s.ask = false; k == "enter" {
			return m.removeProp(r.name)
		}
		return m, nil
	}
	if s.walk(rows, s.index(rows), k, max(h-1, 1)) {
		return m, nil
	}
	switch k {
	case "ctrl+z", "ctrl+shift+z":
		if b := m.shownBoard(); b != nil {
			m.err = ""
			return m, m.boardAct(b, boardOp{back: k == "ctrl+z", again: k != "ctrl+z"})
		}
		if m.write() && m.ed != nil {
			m.err = ""
			m.ed.input(map[string]string{"ctrl+z": "<C-z>", "ctrl+shift+z": "<C-S-Z>"}[k])
		}
		return m, nil
	case "ctrl+a":
		return m.addProp()
	}
	switch r.kind {
	case rowAdd:
		if k == "enter" || k == "f" {
			return m.addProp()
		}
	case rowView:
		switch k {
		case "enter", "f":
			return m.editProp(r.name)
		case "ctrl+enter":
			return m.openPropLink(r.name)
		case "ctrl+n":
			return m.renameProp(r.name)
		case "x":
			if !m.write() {
				break
			}
			if m.factsOf(m.doc()).props[r.item].opaque {
				m.err = errPropComplex.Error()
				break
			}
			m.err, s.ask = "", true
		case "v", "shift+v":
			if m.board() != "" {
				break
			}
			return m.toggleProp(r.name, k == "shift+v")
		}
	}
	return m, nil
}

// openPropLink — открыть первую ссылку значения, в новой вкладке — как в таблице.
func (m model) openPropLink(name string) (model, tea.Cmd) {
	i := m.propAt(name)
	if i < 0 || m.files == nil || m.ed == nil || m.nvimDown {
		return m, nil
	}
	target := valueLink(m.factsOf(m.doc()).props[i].value)
	if target == "" {
		return m, nil
	}
	return m.followFrom(m.doc(), m.doc(), target, true) // links.go
}

func (m model) propsHints() (h []theme.KeyHint, own bool) {
	if f := m.panel.field; f != nil {
		switch {
		case f.step == propPick:
			return []theme.KeyHint{{Key: "↑↓", Do: "move"}, {Key: "enter", Do: "pick"}, {Key: "esc", Do: "cancel"}}, true
		case f.step == propName && f.adds():
			return []theme.KeyHint{{Key: "enter", Do: "next"}, {Key: "esc", Do: "cancel"}}, true
		}
		return f.hints(), true
	}
	s, rows := &m.panel.props, m.propRows()
	if s.ask {
		return []theme.KeyHint{{Key: "enter", Do: "delete"}, {Key: "esc", Do: "cancel"}}, true
	}
	h = []theme.KeyHint{{Key: "↑↓", Do: "move"}}
	switch r := rows[s.index(rows)]; r.kind {
	case rowAdd:
		h = append(h, theme.KeyHint{Key: "enter/f", Do: "add"})
	case rowView:
		x := m.factsOf(m.doc()).props[r.item]
		if m.write() && !x.opaque {
			h = append(h, theme.KeyHint{Key: "enter/f", Do: "edit"})
		}
		if r.dots {
			h = append(h, theme.KeyHint{Key: "v", Do: "show here"}, theme.KeyHint{Key: "shift+v", Do: "show everywhere"})
		}
		if valueLink(x.value) != "" {
			h = append(h, theme.KeyHint{Key: "ctrl+enter", Do: "open"})
		}
		if m.write() {
			h = append(h, theme.KeyHint{Key: "ctrl+n", Do: "rename"})
			if !x.opaque {
				h = append(h, theme.KeyHint{Key: "x", Do: "delete"})
			}
		}
	}
	return h, false
}

// ——— Поле на экране ———

// propPlace — где поле: столбец — от края места l, строка — от верха окна Lagezentrum под
// рамкой; и ширина.
func (m model) propPlace(l layout) (x, y, w int) {
	rows, s := m.propRows(), &m.panel.props
	top, _, _ := m.screenPlace(screenProps)
	if m.panel.win {
		top = m.winPlace().y
	}
	x, y = 2, top+s.index(rows)-s.top
	if f := m.panel.field; f.step == propValue {
		x = propValueX(rows, l.editW)
	} else if f.step == propPick {
		x += 2
	}
	return x, y, max(l.editW-x, 1)
}

// propLayout — место поля: вся панель, список и календарь ложатся и на другую часть. У
// окна свойств — его столбцы во всю высоту.
func (m model) propLayout() layout {
	l := m.layout()
	if m.panel.win {
		p := m.winPlace()
		l.editX, l.editW = l.editX+p.x, p.w
		return l
	}
	l.editX, l.editW = l.sideX, l.sideW
	return l
}

// propOverlay — поле со списком или календарём поверх строк rows шириной wide; его место
// начинается в них со столбца dx.
func (m model) propOverlay(st theme.Styles, rows []string, dx, wide int) []string {
	f, l := m.panel.field, m.propLayout()
	x, y, w := m.propPlace(l)
	if f.step != propPick || len(f.text) > 0 {
		rows = overlay(rows, []string{f.line(st, m.now, w)}, dx+x, y, wide)
	}
	if f.date != nil {
		if cx, cy, ok := m.propCal(l); ok {
			rows = overlay(rows, f.date.calendar(st), dx+cx, cy, wide)
		}
	}
	if f.pick {
		if box, x, y, _ := f.pickBox(st, f.items(m.fieldValue()), l, x, y); box != nil {
			rows = overlay(rows, box, dx+x, y, wide)
		}
	}
	return rows
}

// propFieldClick — щелчок, пока поле открыто; done — false: мимо, набранное сохранено, и
// щелчок идёт дальше.
func (m model) propFieldClick(ms tea.Mouse) (_ model, _ tea.Cmd, done bool) {
	f, l := m.panel.field, m.propLayout()
	x, y := ms.X-l.editX, ms.Y-1
	fx, fy, fw := m.propPlace(l)
	if f.date != nil {
		if cx, cy, ok := m.propCal(l); ok {
			if cell, turn, in := calSpotAt(cx, cy, x, y); in {
				if f.date.scroll(turn); cell >= 0 && f.date.choose(cell) {
					m, cmd, _ := m.saveProp()
					return m, cmd, true
				}
				return m, nil, true
			}
		}
	}
	if f.pick {
		if box, bx, by, first := f.pickBox(m.st, f.items(m.fieldValue()), l, fx, fy); box != nil && x >= bx && x < bx+lipgloss.Width(box[0]) && y >= by && y < by+len(box) {
			if y > by && y < by+len(box)-1 {
				f.sel = first + y - by - 1
				m, cmd := m.pickProp()
				return m, cmd, true
			}
			return m, nil, true
		}
	}
	if y == fy && x >= fx && x < fx+fw {
		if f.date != nil {
			f.date.pick(f.date.partIn(x - fx))
			f.picked = time.Now()
		}
		return m, nil, true
	}
	m, cmd, ok := m.saveProp()
	return m, cmd, !ok
}

// propFieldHover и propFieldWheel — мышь над календарём: число под ней и месяцы.
func (m model) propFieldHover(ms tea.Mouse) {
	if d := m.panel.field.date; d != nil {
		l := m.propLayout()
		d.hover = -1
		if cx, cy, ok := m.propCal(l); ok {
			d.hover, _, _ = calSpotAt(cx, cy, ms.X-l.editX, ms.Y-1)
		}
	}
}

func (m model) propFieldWheel(ms tea.Mouse) {
	f, d := m.panel.field, map[tea.MouseButton]int{tea.MouseWheelUp: -1, tea.MouseWheelDown: 1}[ms.Button]
	if f.date == nil || d == 0 {
		return
	}
	l := m.propLayout()
	if cx, cy, ok := m.propCal(l); ok {
		if _, _, in := calSpotAt(cx, cy, ms.X-l.editX, ms.Y-1); in {
			f.date.scroll(d)
		}
	}
}

// propCal — угол календаря открытого поля.
func (m model) propCal(l layout) (x, y int, ok bool) {
	fx, fy, fw := m.propPlace(l)
	return calPlace(l, fx, fy, fw)
}

// propClick — щелчок по строке i: по кружку — как V, по «+ add» — оно, с Ctrl — ссылка,
// второй по той же — правка.
func (m model) propClick(ms tea.Mouse, i int) (model, tea.Cmd) {
	s, rows := &m.panel.props, m.propRows()
	if i >= len(rows) || rows[i].kind == rowLine {
		return m, nil
	}
	r := rows[i]
	again := s.cur == r.key && time.Since(m.panel.click) <= DoubleClick
	s.moveTo(rows, i)
	s.ask, m.panel.click = false, time.Now()
	x := ms.X - m.propLayout().editX
	switch {
	case r.kind == rowAdd:
		return m.addProp()
	case r.kind != rowView:
	case x < 3 && r.dots:
		m.panel.click = time.Time{}
		return m.toggleProp(r.name, false)
	case ms.Mod.Contains(tea.ModCtrl):
		return m.openPropLink(r.name)
	case again:
		m.panel.click = time.Time{}
		return m.editProp(r.name)
	}
	return m, nil
}
