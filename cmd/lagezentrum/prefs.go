package main

import (
	"fmt"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"mos/internal/theme"
)

// Окно настроек (Alt+S) — поверх всего приложения, которое под ним тускнеет
// (prefview.go). Один список: пункты, разделы над ними — подписи.
//
//   - Пункт с вариантами: Enter или F раскрывает их список, они же выбирают. Выбор
//     действует и сохраняется сразу, список остаётся; закрывает его Esc.
//   - Неопасное действие — Enter или F, сразу.
//   - Опасное (стирает или переносит) — только F: у строки встаёт вопрос, подтверждает
//     Enter. Удаление базы вместо вопроса просит набрать DeleteWord.
//
// Что стирается и считается — prefdata.go, удаление и перенос базы — basemove.go.

// DeleteWord — что набрать, чтобы удалить базу.
const DeleteWord = "execute"

// prefOpt — вариант: имя, выбран ли он и что он ставит.
type prefOpt struct {
	name string
	is   func(settings) bool
	set  func(*settings)
}

// prefAct — что делает пункт без вариантов.
type prefAct int

const (
	actNone prefAct = iota
	actTrash
	actWidths
	actReset
	actMove
	actDelete
)

// danger — действие с подтверждением.
func (a prefAct) danger() bool { return a != actNone && a != actWidths }

// pref — пункт.
type pref struct {
	name string
	opts []prefOpt
	act  prefAct
}

type prefSection struct {
	name  string
	items []pref
}

// options — варианты поля field: имя и значение, первое — по умолчанию (нулевое).
func options[T comparable](field func(*settings) *T, names []string, values []T) (out []prefOpt) {
	for i, n := range names {
		v := values[i]
		out = append(out, prefOpt{n, func(s settings) bool { return *field(&s) == v }, func(s *settings) { *field(s) = v }})
	}
	return out
}

var prefSections = []prefSection{
	{"appearance", []pref{
		{name: "theme", opts: options(func(s *settings) *string { return &s.Theme }, theme.PageThemes,
			append([]string{""}, theme.PageThemes[1:]...))},
	}},
	{"editor", []pref{
		{name: "text width", opts: options(func(s *settings) *int { return &s.TextW },
			[]string{fmt.Sprint(TextWMax), "70", "100", "full"}, []int{0, 70, 100, TextFull})},
		{name: "large headings", opts: options(func(s *settings) *bool { return &s.PlainHeads },
			[]string{"on", "off"}, []bool{false, true})},
		{name: "start mode", opts: options(func(s *settings) *string { return &s.Start },
			[]string{"last", "read", "write"}, []string{"", StartRead, StartWrite})},
	}},
	{"files", []pref{
		{name: "startup", opts: options(func(s *settings) *string { return &s.Startup },
			[]string{"last", "empty"}, []string{"", StartupEmpty})},
		{name: "undo depth", opts: options(func(s *settings) *int { return &s.UndoDepth },
			[]string{fmt.Sprint(JournalMax), "50", "500"}, []int{0, 50, 500})},
		{name: "empty trash", act: actTrash},
	}},
	{"new passwords", []pref{
		{name: "length", opts: options(func(s *settings) *int { return &s.PassLen },
			[]string{fmt.Sprint(PassLen), "16", "20", "24", "64"}, []int{0, 16, 20, 24, 64})},
		{name: "symbols", opts: options(func(s *settings) *bool { return &s.PlainPass },
			[]string{"on", "off"}, []bool{false, true})},
	}},
	{"data", []pref{
		{name: "reset panel widths", act: actWidths},
		{name: "reset settings", act: actReset},
		{name: "move data", act: actMove},
		{name: "delete data", act: actDelete},
	}},
}

// prefItems — пункты всех разделов подряд: по ним ходит курсор.
var prefItems = func() (out []pref) {
	for _, s := range prefSections {
		out = append(out, s.items...)
	}
	return out
}()

// prefs — окно настроек.
type prefs struct {
	open bool
	row  int  // пункт под курсором, номер в prefItems
	list bool // его варианты раскрыты
	opt  int  // какой под курсором

	ask    string                         // вопрос у строки; подтверждает Enter
	yes    func(m model) (model, tea.Cmd) // и что тогда
	leaves bool                           // база уходит из arkancrypt: предупредить
	word   *prefField                     // набирают DeleteWord
	path   *prefField                     // или папку, куда перенести базу

	note, err string // строка под пунктом: что вышло
	info      prefInfo
	asked     int // номер последнего подсчёта: ответ на старый не нужен
}

// prefField — поле ввода.
type prefField struct {
	text   []rune
	picked time.Time // каретка сразу гаснет
}

// item — пункт под курсором.
func (p *prefs) item() pref { return prefItems[p.row] }

// quiet — снять вопрос, поле и сообщения.
func (p *prefs) quiet() {
	p.ask, p.yes, p.leaves, p.word, p.path, p.note, p.err = "", nil, false, nil, nil, "", ""
	p.asked++
}

// openPrefs — открыть настройки: меню закрываются, а то, что тянут мышью, отпущено.
func (m model) openPrefs() (model, tea.Cmd) {
	m.menu, m.format.open, m.help, m.pressed, m.link = false, false, false, false, linkPress{}
	m.tree.menu, m.tree.create, m.tree.confirm, m.tree.pend = false, false, "", nil
	m.tree.press, m.tree.drag = "", false
	m.graph.press = graphPress{}
	var cmds []tea.Cmd
	if m.drag || m.dragSide {
		m.drag, m.dragSide = false, false
		cmds = append(cmds, m.save())
	}
	m.prefs = prefs{open: true, asked: m.prefs.asked + 1}
	m.ed.save() // как при уходе фокуса из редактора
	return m, tea.Batch(append(cmds, readInfo(m.base))...)
}

// prefsKey — клавиша при открытом окне.
func (m model) prefsKey(msg tea.KeyPressMsg, k string) (model, tea.Cmd) {
	p := &m.prefs
	m.now = time.Now()
	if m.move != nil { // база переезжает: можно только передумать
		if k == "esc" || k == "backspace" {
			m.move.stop()
		}
		return m, nil
	}
	if k == "alt+s" {
		p.open = false
		return m, nil
	}
	if p.word != nil || p.path != nil {
		return m.prefsField(msg, k)
	}
	if p.ask != "" {
		yes := p.yes
		if k == "f" { // повторное нажатие ничего не меняет
			return m, nil
		}
		p.quiet()
		if k == "enter" {
			return yes(m)
		}
		return m, nil // любая другая клавиша только снимает вопрос
	}
	p.quiet()
	switch k {
	case "esc", "backspace":
		if p.list {
			p.list = false
		} else {
			p.open = false
		}
	case "up", "down":
		p.step(map[string]int{"up": -1, "down": 1}[k], m.places())
	case "enter", "f":
		return m.prefDo(k == "f")
	}
	return m, nil
}

// step — курсор на строку ниже (d = 1) или выше.
func (p *prefs) step(d int, places []movePlace) {
	switch {
	case p.list:
		n := len(p.item().opts)
		if p.item().act == actMove {
			n = len(places)
		}
		p.opt = min(max(p.opt+d, 0), n-1)
	default:
		p.row = min(max(p.row+d, 0), len(prefItems)-1)
	}
}

// prefDo — Enter или F (byF) на пункте или варианте.
func (m model) prefDo(byF bool) (model, tea.Cmd) {
	p := &m.prefs
	it := p.item()
	if it.act.danger() && !byF {
		return m, nil
	}
	switch {
	case it.opts != nil && !p.list:
		p.list = true
		p.opt = max(slices.IndexFunc(it.opts, func(o prefOpt) bool { return o.is(m.set) }), 0)
	case it.opts != nil:
		set := m.set
		it.opts[p.opt].set(&set)
		return m.prefSet(set, "", byF)
	case it.act == actWidths:
		m.set.TreeW, m.set.SideW, m.set.PanelLine = 0, 0, 0
		p.note = "done"
		return m, m.save()
	case it.act == actReset:
		set := m.set
		for _, it := range prefItems {
			if it.opts != nil {
				it.opts[0].set(&set)
			}
		}
		set.TreeSort, set.TreeRev = "", false
		return m.prefSet(set, "reset?", true)
	case it.act == actTrash:
		if p.info.known && p.info.trashed == 0 {
			p.note = "already empty"
			return m, nil
		}
		m.question("empty?", func(m model) (model, tea.Cmd) { return m, m.onBase(emptyTrash) })
	case it.act == actMove && !p.list:
		p.list, p.opt = true, 0
	case it.act == actMove:
		return m.pickPlace(m.places()[p.opt])
	case it.act == actDelete:
		p.word = &prefField{picked: m.now}
		return m, m.startTick()
	}
	return m, nil
}

// question — вопрос у строки под курсором; yes — после Enter.
func (m *model) question(ask string, yes func(m model) (model, tea.Cmd)) {
	m.prefs.ask, m.prefs.yes = ask, yes
}

// prefSet — поставить настройки set. ask — вопрос, который задать в любом случае; "" —
// только если из корзины сотрутся файлы: отменить можно станет меньше действий. Выбрали
// такое не F, а Enter — вопроса нет, только подсказка: двойной Enter стёр бы их.
func (m model) prefSet(set settings, ask string, byF bool) (model, tea.Cmd) {
	if set.undoMax() >= m.set.undoMax() {
		if ask == "" {
			return m.apply(set)
		}
		m.question(ask, func(m model) (model, tea.Cmd) { return m.apply(set) })
		return m, nil
	}
	m.prefs.asked++
	return m, countErased(erasedMsg{base: m.base, set: set, ask: ask, byF: byF, id: m.prefs.asked})
}

// erasedMsg — сколько файлов сотрётся из корзины с настройками set.
type erasedMsg struct {
	base  string
	set   settings
	ask   string
	byF   bool
	files int
	id    int
	err   error
}

// erased — посчитали: спросить или, если терять нечего, поставить сразу.
func (m model) erased(msg erasedMsg) (model, tea.Cmd) {
	p := &m.prefs
	if !p.open || msg.id != p.asked || msg.base != m.base || m.move != nil {
		return m, nil
	}
	if msg.err != nil {
		p.err = errWord(msg.err)
		return m, nil
	}
	ask := msg.ask
	if msg.files > 0 {
		if !msg.byF {
			p.note = "erases " + countOf(msg.files, "file") + ": press f"
			return m, nil
		}
		ask = strings.TrimSpace(ask + " erase " + countOf(msg.files, "file") + "?")
	}
	if ask == "" {
		return m.apply(msg.set)
	}
	m.question(ask, func(m model) (model, tea.Cmd) { return m.apply(msg.set) })
	return m, nil
}

// apply — настройки set вступают в силу и сохраняются. Ширины и режим окна в set — те, что
// были, когда задали вопрос: берутся нынешние.
func (m model) apply(set settings) (model, tea.Cmd) {
	was := m.set
	set.TreeW, set.SideW, set.HideTree = was.TreeW, was.SideW, was.HideTree
	set.HideSide, set.HidePanel, set.HideBericht = was.HideSide, was.HidePanel, was.HideBericht
	set.HideBoard, set.HideSuper, set.HideGraph, set.SideByType = was.HideBoard, was.HideSuper, was.HideGraph, was.SideByType
	set.Upper, set.Lower, set.PanelLine = was.Upper, was.Lower, was.PanelLine
	set.Write, set.Store, set.Folder = was.Write, was.Store, was.Folder
	m.set = set
	cmds := []tea.Cmd{m.save()}
	if set.Theme != was.Theme {
		m.st = theme.ForPage(set.Theme)
		if m.ed != nil && !m.nvimDown {
			m.ed.lua(highlightLua, hlGroups(m.st)) // colors.go
		}
	}
	if set.TreeSort != was.TreeSort || set.TreeRev != was.TreeRev {
		m.sortTree() // sort.go
	}
	undoDepth.Store(int64(set.undoMax()))
	if set.undoMax() < was.undoMax() {
		cmds = append(cmds, m.onBase(trimJournal))
	}
	return m, tea.Batch(cmds...)
}

// prefsField — клавиша в поле ввода.
func (m model) prefsField(msg tea.KeyPressMsg, k string) (model, tea.Cmd) {
	p := &m.prefs
	f, limit := p.path, PathMax
	if p.word != nil { // слово набирают в любой раскладке, по клавишам
		f, limit, msg = p.word, len(DeleteWord), tea.KeyPressMsg(baseKey(tea.Key(msg)))
	}
	switch {
	case k == "esc":
		p.quiet()
	case k == "enter" && p.word != nil:
		if strings.EqualFold(string(f.text), DeleteWord) {
			p.quiet()
			return m.startDelete() // basemove.go
		}
		p.err = "wrong word"
	case k == "enter":
		path, err := expandPath(string(f.text))
		if err != nil {
			p.err = errWord(err)
			break
		}
		return m.askMove(path, StoreFolder)
	case k == "tab" && p.path != nil:
		f.text, p.err = []rune(complete(string(f.text))), ""
	default:
		if text, ok := theme.EditText(msg, f.text, limit); ok {
			f.text, p.err = text, ""
		}
	}
	return m, m.startTick()
}

// prefsPaste — вставка в поле пути.
func (m model) prefsPaste(text string) model {
	if f := m.prefs.path; f != nil && m.move == nil {
		if out, _, ok := theme.PasteText(text, f.text, len(f.text), PathMax); ok {
			f.text, m.prefs.err = out, ""
		}
	}
	return m
}

// movePlace — куда можно перенести базу.
type movePlace struct {
	name, path, store string
	shut              bool // архив arkancrypt закрыт
	other             bool // папку набирают
}

// places — места, кроме нынешнего.
func (m model) places() (out []movePlace) {
	if m.base != arkanBase() {
		out = append(out, movePlace{name: "arkancrypt archive", path: arkanBase(), store: StoreArkan, shut: !m.arkanOK})
	}
	if d := defaultBase(); m.base != d {
		out = append(out, movePlace{name: DefaultFolder, path: d, store: StoreFolder})
	}
	return append(out, movePlace{name: "other folder…", store: StoreFolder, other: true})
}

// pickPlace — выбрано место pl.
func (m model) pickPlace(pl movePlace) (model, tea.Cmd) {
	p := &m.prefs
	switch {
	case pl.shut:
		p.err = NoAccess
		return m, nil
	case pl.other:
		p.path = &prefField{text: []rune("~/"), picked: m.now}
		return m, m.startTick()
	}
	return m.askMove(pl.path, pl.store)
}

// askMove — «move?»: база переедет в path.
func (m model) askMove(path, store string) (model, tea.Cmd) {
	if err := checkTarget(m.base, path); err != nil {
		m.prefs.err = errWord(err)
		return m, nil
	}
	m.prefs.path, m.prefs.err = nil, ""
	m.prefs.leaves = m.base == arkanBase() && store != StoreArkan
	m.question("move?", func(m model) (model, tea.Cmd) { return m.startMove(path, store) })
	return m, nil
}

// prefsHints — подсказки окна.
func (m model) prefsHints() []theme.KeyHint {
	p := &m.prefs
	esc := theme.KeyHint{Key: "esc", Do: "close"}
	switch {
	case m.move != nil && m.move.sure():
		return nil
	case m.move != nil:
		return []theme.KeyHint{{Key: "esc", Do: "cancel"}}
	case p.word != nil:
		return []theme.KeyHint{{Key: "enter", Do: "delete"}, {Key: "esc", Do: "cancel"}}
	case p.path != nil:
		return []theme.KeyHint{{Key: "enter", Do: "ok"}, {Key: "tab", Do: "complete"}, {Key: "esc", Do: "cancel"}}
	case p.ask != "":
		return []theme.KeyHint{{Key: "enter", Do: "yes"}, {Key: "esc", Do: "no"}}
	case p.list && p.item().act == actMove:
		return []theme.KeyHint{{Key: "↑↓", Do: "move"}, {Key: "f", Do: "pick"}, {Key: "esc", Do: "close list"}}
	case p.list:
		return []theme.KeyHint{{Key: "↑↓", Do: "move"}, {Key: "enter/f", Do: "pick"}, {Key: "esc", Do: "close list"}}
	}
	do := theme.KeyHint{Key: "enter/f", Do: "change"}
	switch it := p.item(); {
	case it.act.danger():
		do = theme.KeyHint{Key: "f", Do: it.name}
	case it.act != actNone:
		do.Do = it.name
	}
	return []theme.KeyHint{{Key: "↑↓", Do: "move"}, do, esc}
}
