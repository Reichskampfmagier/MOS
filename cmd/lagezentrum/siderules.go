package main

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"mos/internal/database"
)

// Разделы бокового меню filter и source.
//
//	▾ filter              какие строки видны в этом виде
//	    оценка > 7
//	  ▾ any of            группа: внутрь и наружу — Alt+↑/↓
//	      автор is Лем
//	    + add
//	▾ source              откуда база берёт заметки
//	  ▾ Книги
//	        + rule        условия источника — такие же
//	    + add
//	    ────────────────
//	    new files    ask  где создавать заметки
//
// Условие вводится по частям: поле, сравнение, значение. На диск оно ложится
// одним действием, когда введено всё; Esc по дороге ничего не меняет.

// Разделы.
const (
	sideFilter = "filter"
	sideSource = "source"
	sideRules  = "rules" // условия источника — внутри него
)

// ruleAt — где условие или группа: в источнике folder ("" — в фильтре вида) под
// номерами at; [] — сам список.
type ruleAt struct {
	folder string
	at     []int
}

func (w ruleAt) key() string {
	return "f:" + w.folder + "\x00" + strings.Trim(strings.ReplaceAll(fmt.Sprint(w.at), " ", "."), "[]")
}

// group — группа, в которой стоит условие.
func (w ruleAt) group() ruleAt { return ruleAt{w.folder, w.at[:len(w.at)-1]} }

func sourceKey(folder string) string { return "src:" + folder }

// ——— Строки ———

// ruleRows — условия list, которые лежат в группе in; pad — отступ их текста.
func (t *table) ruleRows(add func(sideRow), in ruleAt, list []database.Rule, depth, pad int, write bool) {
	for i, r := range list {
		w := ruleAt{in.folder, append(slices.Clone(in.at), i)}
		if r.Group == "" {
			add(sideRow{kind: rowRule, key: w.key(), where: w, rule: r, depth: depth, pad: pad, parts: t.ruleParts(r), dim: !r.Active()})
			continue
		}
		open := !t.side.open["!"+w.key()]
		add(sideRow{kind: rowGroup, key: w.key(), where: w, rule: r, depth: depth, pad: pad - 2, fold: true, open: open, text: groupTitle(r.Group), dim: !r.Active()})
		if !open {
			continue
		}
		t.ruleRows(add, w, r.Rules, depth+1, min(pad+2, SideWMin/2), write)
		// «+ add» внутри группы видна, только пока в неё добавляют.
		if x := t.side.input; x != nil && x.at == "+"+w.key() {
			add(sideRow{kind: rowAdd, key: x.at, name: sideRules, where: w, depth: depth + 1, pad: min(pad+2, SideWMin/2), text: "+ add", dim: true})
		}
	}
}

// sourceRows — раздел source.
func (t *table) sourceRows(add func(sideRow), write bool) {
	for _, s := range byTitle(t.db.Sources, func(s database.Source) string { return s.Folder }, nil) {
		key := sourceKey(s.Folder)
		open, value := t.side.open[key], ""
		switch {
		case t.gone[s.Folder]:
			value = "not found"
		case !open && len(s.Rules) > 0:
			value = countOf(database.CountRules(s.Rules), "rule")
		}
		add(sideRow{kind: rowSource, key: key, name: s.Folder, depth: 1, pad: 3, fold: true, open: open, text: s.Folder, value: value})
		if !open {
			continue
		}
		in := ruleAt{folder: s.Folder}
		t.ruleRows(add, in, s.Rules, 2, 7, write)
		if write {
			add(sideRow{kind: rowAdd, key: "+" + in.key(), name: sideRules, where: in, depth: 2, pad: 7, text: "+ rule", dim: true})
		}
	}
	if write {
		add(sideRow{kind: rowAdd, key: "+" + sideSource, name: sideSource, depth: 1, pad: 5, text: "+ add", dim: true})
	}
	if write || len(t.db.Sources) > 0 { // сверху — источники, ниже — новые файлы
		add(sideRow{kind: rowLine, key: "line", depth: 1, pad: 5})
	}
	add(sideRow{kind: rowNewFiles, key: "new", depth: 1, pad: 5, text: "new files", value: orAsk(t.db.NewFiles)})
	add(sideRow{kind: rowNewType, key: "type", depth: 1, pad: 5, text: "file type", value: orAsk(t.db.NewType)})
}

func orAsk(s string) string {
	if s == "" {
		return "ask"
	}
	return s
}

// newTypes — какими бывают файлы записей.
func newTypes() []string {
	var out []string
	for _, t := range database.FileTypes {
		out = append(out, t.Name)
	}
	return out
}

// countOf — «1 rule», «2 rules», ни одного — none.
func countOf(n int, what string) string {
	switch n {
	case 0:
		return "none"
	case 1:
		return "1 " + what
	}
	return fmt.Sprintf("%d %ss", n, what)
}

// sourcesTotal — итог свёрнутого раздела source.
func (t *table) sourcesTotal() string {
	if len(t.db.Sources) == 1 {
		return t.db.Sources[0].Folder
	}
	return countOf(len(t.db.Sources), "folder")
}

func groupTitle(g database.Group) string { return string(g) + " of" }

// ruleParts — условие тремя частями; чего нет — «…».
func (t *table) ruleParts(r database.Rule) [3]string {
	p := [3]string{fieldTitle(r.Field), string(r.Op), t.ruleValue(r)}
	for i := range p {
		if p[i] == "" && (i < 2 || r.Op != database.Empty && r.Op != database.Filled) {
			p[i] = "…"
		}
	}
	return p
}

// ruleValue — значение условия, как его читают.
func (t *table) ruleValue(r database.Rule) string {
	k, v := t.db.KindOf(r.Field), database.Value{r.Value}
	if k == database.Text && !strings.HasPrefix(r.Field, database.FilePrefix) && !slices.ContainsFunc(t.db.Columns, func(c database.Column) bool { return c.Name == r.Field }) {
		for _, x := range []database.Kind{database.Check, database.Number, database.Date} { // столбца нет — по самому значению
			if x.Fits(v) {
				k = x
				break
			}
		}
	}
	switch {
	case r.Value == "":
	case k == database.Check:
		return checkGlyph(r.Value)
	case k == database.Date:
		s, _ := dateText(r.Value)
		return s
	}
	return r.Value
}

// ——— Правка ———

// rulesOf — условия списка folder с экрана, свои: их можно менять.
func (t *table) rulesOf(folder string) []database.Rule {
	db := t.db.Clone()
	if folder == "" {
		return db.Views[t.view].Filter
	}
	for _, s := range db.Sources {
		if s.Folder == folder {
			return s.Rules
		}
	}
	return nil
}

// rulesDo — изменить условия списка folder.
func (m model) rulesDo(t *table, folder string, edit func([]database.Rule) ([]database.Rule, error)) (model, tea.Cmd) {
	o := tableOp{key: t.key}
	name := t.name
	if folder == "" {
		o.view, t.keep = name, nil // новый фильтр — и для только что созданных строк
	}
	o.change = func(db *database.Database) error { return db.EditRules(name, folder, edit) }
	return m.tableDo(t, o)
}

// unfoldGroups — номера групп сдвинулись: какая была свёрнута, уже не сказать.
func (s *sideState) unfoldGroups() {
	for k := range s.open {
		if strings.HasPrefix(k, "!") {
			delete(s.open, k)
		}
	}
}

// moveRule — передвинуть условие: внутрь группы и наружу — тоже.
func (m model) moveRule(t *table, r sideRow, d int) (model, tea.Cmd) {
	w := r.where
	_, to, err := database.MoveRule(t.rulesOf(w.folder), w.at, r.rule, d)
	if err != nil || slices.Equal(to, w.at) {
		return m, nil
	}
	t.side.unfoldGroups()
	t.side.cur = ruleAt{w.folder, to}.key()
	return m.rulesDo(t, w.folder, func(l []database.Rule) ([]database.Rule, error) {
		l, _, err := database.MoveRule(l, w.at, r.rule, d)
		return l, err
	})
}

func (m model) removeRule(t *table, r sideRow) (model, tea.Cmd) {
	t.side.unfoldGroups()
	return m.rulesDo(t, r.where.folder, func(l []database.Rule) ([]database.Rule, error) {
		return database.RemoveRule(l, r.where.at, r.rule)
	})
}

// setRule — вместо условия строки r — to.
func (m model) setRule(t *table, r sideRow, to database.Rule) (model, tea.Cmd) {
	if r.rule.Group == to.Group && r.rule.Field == to.Field && r.rule.Op == to.Op && r.rule.Value == to.Value {
		return m, nil
	}
	return m.rulesDo(t, r.where.folder, func(l []database.Rule) ([]database.Rule, error) {
		return database.SetRule(l, r.where.at, r.rule, to)
	})
}

// newRule — ещё одно условие в группу in; курсор — на него.
func (m model) newRule(t *table, in ruleAt, r database.Rule) (model, tea.Cmd, ruleAt) {
	_, at, err := database.AddRule(t.rulesOf(in.folder), in.at, r)
	if err != nil {
		m.err = err.Error()
		return m, nil, in
	}
	w := ruleAt{in.folder, at}
	t.side.cur = w.key()
	m, cmd := m.rulesDo(t, in.folder, func(l []database.Rule) ([]database.Rule, error) {
		l, _, err := database.AddRule(l, in.at, r)
		return l, err
	})
	return m, cmd, w
}

// addRule — ввести условие в группу in.
func (m model) addRule(t *table, in ruleAt) (model, tea.Cmd) {
	if in.folder == "" {
		t.side.open[sideFilter] = true
	} else {
		t.side.open[sideSource], t.side.open[sourceKey(in.folder)] = true, true
	}
	if len(in.at) > 0 {
		delete(t.side.open, "!"+in.key())
	}
	return m.askRule(t, "+"+in.key(), in.folder, database.Rule{}, func(m model, r database.Rule) (model, tea.Cmd) {
		m, cmd, w := m.newRule(t, in, r)
		if r.Group == "" || m.err != "" {
			return m, cmd
		}
		m, next := m.addRule(t, w) // группа пустая ни к чему: сразу первое условие в ней
		return m, tea.Batch(cmd, next)
	})
}

// changeGroup — Enter на группе: all, any или none.
func (m model) changeGroup(t *table, r sideRow) (model, tea.Cmd) {
	in := &sideInput{at: r.key}
	for i, g := range groups {
		in.list = append(in.list, sideItem{name: string(g), label: groupTitle(g), state: true, on: g == r.rule.Group})
		if g == r.rule.Group {
			in.sel = i
		}
	}
	in.done = func(m model, _, pick string) (model, tea.Cmd, bool) {
		to := r.rule
		to.Group = database.Group(pick)
		m, cmd := m.setRule(t, r, to)
		return m, cmd, true
	}
	return m, m.openInput(t, in)
}

var groups = []database.Group{database.All, database.Any, database.None}

// groupItem — перед видом группы в списке полей: поле так называться не может.
const groupItem = "\x00"

// askRule — ввести условие у строки at: r — каким оно было (пустое — новое, тогда
// можно выбрать и группу). Введено всё — save.
func (m model) askRule(t *table, at, folder string, r database.Rule, save func(model, database.Rule) (model, tea.Cmd)) (model, tea.Cmd) {
	db := t.db
	fields := []string{database.FileName}
	for _, c := range db.Columns {
		fields = append(fields, c.Name)
	}
	var kinds map[string]database.Kind
	if folder != "" { // у источника — и свойства, для которых столбца нет
		db = db.Clone()
		for i := range db.Sources { // и у заметок, которых условия пока не пускают
			db.Sources[i].Rules = nil
		}
		var loose []string
		loose, kinds = db.Loose(t.notes)
		fields = append(fields, loose...)
	}
	if !t.db.Pass {
		fields = append(fields, database.FileFolder, database.FileCreated, database.FileChanged)
	}
	in := &sideInput{at: at, typing: true}
	for i, f := range fields {
		in.list = append(in.list, sideItem{name: f, label: fieldTitle(f), state: true, on: f == r.Field}) // у нового условия выбранного ещё нет: все ○
		if f == r.Field {
			in.sel, in.field.was = i, fieldTitle(f)
		}
	}
	if r.Field == "" {
		for _, g := range groups {
			in.list = append(in.list, sideItem{name: groupItem + string(g), label: groupTitle(g), state: true})
		}
	}
	in.done = func(m model, text, pick string) (model, tea.Cmd, bool) {
		if g, ok := strings.CutPrefix(pick, groupItem); ok {
			m, cmd := save(m, database.Rule{Group: database.Group(g)})
			return m, cmd, true
		}
		if pick == "" && folder != "" && !strings.HasPrefix(text, database.FilePrefix) {
			pick = text // свойство, которого ещё ни у кого нет
		}
		if pick == "" {
			m.err = "no such column"
			return m, nil, false
		}
		to := r
		to.Field = pick
		return m.askOp(t, in, db, to, db.KindIn(pick, kinds), save)
	}
	return m, m.openInput(t, in)
}

// nextInput — следующий шаг ввода: у той же строки, Esc вернёт туда же.
func (m *model) nextInput(t *table, in, next *sideInput) tea.Cmd {
	next.at = in.at
	cmd := m.openInput(t, next)
	next.back = in.back
	return cmd
}

// askOp — второй шаг: сравнение, из подходящих виду k. Подходит одно —
// спрашивать нечего.
func (m model) askOp(t *table, in *sideInput, db database.Database, r database.Rule, k database.Kind, save func(model, database.Rule) (model, tea.Cmd)) (model, tea.Cmd, bool) {
	ops := database.Ops(r.Field, k)
	next := &sideInput{prefix: fieldTitle(r.Field), sel: max(slices.Index(ops, r.Op), 0)}
	next.done = func(m model, _, pick string) (model, tea.Cmd, bool) {
		to := r
		if to.Op = database.Op(pick); to.Op == database.Empty || to.Op == database.Filled {
			to.Value = ""
			m, cmd := save(m, to)
			return m, cmd, true
		}
		return m, m.askValue(t, next, db, to, k, save), true
	}
	if len(ops) == 1 {
		next.at, next.back = in.at, in.back
		return next.done(m, "", string(ops[0]))
	}
	for _, o := range ops {
		next.list = append(next.list, sideItem{name: string(o), state: true, on: o == r.Op})
	}
	return m, m.nextInput(t, in, next), true
}

// askValue — третий шаг: значение. Где есть из чего выбирать, под полем список.
func (m *model) askValue(t *table, in *sideInput, db database.Database, r database.Rule, k database.Kind, save func(model, database.Rule) (model, tea.Cmd)) tea.Cmd {
	next := &sideInput{prefix: fieldTitle(r.Field) + " " + string(r.Op), typing: true, sel: -1}
	finish := func(m model, value string) (model, tea.Cmd, bool) {
		to := r
		to.Value = value
		m, cmd := save(m, to)
		return m, cmd, true
	}
	if !k.Fits(database.Value{r.Value}) || r.Field == database.FileFolder && r.Value != database.Root && !fs.ValidPath(r.Value) {
		r.Value = "" // осталось от другого поля
	}
	switch {
	case r.Field == database.FileFolder:
		return m.askFolder(t, in, next, r.Value, nil, finish)
	case k == database.Check:
		next.typing, next.sel = false, btoi(r.Value == "true")
		for _, v := range []string{"false", "true"} {
			next.list = append(next.list, sideItem{name: v, label: checkGlyph(v)})
		}
		next.done = func(m model, _, pick string) (model, tea.Cmd, bool) { return finish(m, pick) }
		return m.nextInput(t, in, next)
	case k == database.Number || k == database.Date:
		next.field.was = t.ruleValue(r)
		if k == database.Number {
			next.field.was = r.Value
		}
	default:
		next.field.was = r.Value
		if r.Field != database.FileName && !db.Pass { // список значений показал бы все пароли
			for _, v := range db.Choices(r.Field, t.notes) {
				next.list = append(next.list, sideItem{name: v, label: safeName(v), state: k == database.Choice || k == database.Multi, on: v == r.Value})
			}
		}
		if k == database.Choice || k == database.Multi { // выбирают, а не набирают
			next.sel = slices.IndexFunc(next.list, func(it sideItem) bool { return it.name == r.Value })
			if r.Value == "" {
				next.sel = 0
			}
		}
	}
	next.done = func(m model, text, pick string) (model, tea.Cmd, bool) {
		if pick != "" {
			return finish(m, pick)
		}
		if k == database.Number || k == database.Date {
			v, err := k.Read(text)
			if err != nil {
				m.err = err.Error()
				return m, nil, false
			}
			text = v.String()
		}
		return finish(m, text)
	}
	return m.nextInput(t, in, next)
}

// ——— Папки ———

// askFolder — поле next с подбором по папкам базы знаний, кроме skip. in — шаг до
// него, nil — это первый.
func (m *model) askFolder(t *table, in, next *sideInput, was string, skip []string, done func(m model, folder string) (model, tea.Cmd, bool)) tea.Cmd {
	next.typing, next.sel, next.field.was = true, 0, was
	next.done = func(m model, _, pick string) (model, tea.Cmd, bool) {
		if pick == "" {
			m.err = "no such folder"
			return m, nil, false
		}
		return done(m, pick)
	}
	next.folders = func(list []string) {
		next.list = nil
		for _, f := range list {
			if !slices.Contains(skip, f) {
				next.list = append(next.list, sideItem{name: f, label: safeName(f), state: true, on: f == was})
			}
		}
		if string(next.field.text) == was {
			next.sel = max(slices.IndexFunc(next.list, func(it sideItem) bool { return it.name == was }), 0)
		} else {
			next.typed(next.field.text)
		}
	}
	base := m.base
	read := func() tea.Msg { return sideFoldersMsg{next, readFolders(base)} }
	if in != nil {
		return tea.Batch(m.nextInput(t, in, next), read)
	}
	return tea.Batch(m.openInput(t, next), read)
}

// sideFoldersMsg — папки базы знаний для списка поля in.
type sideFoldersMsg struct {
	in   *sideInput
	list []string
}

// readFolders — все папки базы: корень, потом по порядку. Скрытых и слоёв нет.
func readFolders(base string) []string {
	out := []string{database.Root}
	walkFolders(base, func(dir string, _ []fs.DirEntry) {
		if dir != "" {
			out = append(out, dir)
		}
	})
	return out
}

// walkFolders — обойти папки базы ("" — корень), кроме скрытых и слоёв.
func walkFolders(base string, visit func(dir string, list []fs.DirEntry)) {
	var walk func(dir string)
	walk = func(dir string) {
		list, err := os.ReadDir(filepath.Join(base, dir))
		if err != nil {
			return
		}
		visit(dir, list)
		for _, d := range list {
			if d.IsDir() && !strings.HasPrefix(d.Name(), ".") && !strings.HasSuffix(d.Name(), LayersExt) {
				walk(filepath.Join(dir, d.Name()))
			}
		}
	}
	walk("")
}

// addSource — ещё одна папка-источник.
func (m model) addSource(t *table) (model, tea.Cmd) {
	t.side.open[sideSource] = true
	return m, m.askFolder(t, nil, &sideInput{at: "+" + sideSource}, "", t.sources(), func(m model, folder string) (model, tea.Cmd, bool) {
		t.side.cur = sourceKey(folder)
		m, cmd := m.baseDo(t, func(db *database.Database) error { return db.AddSource(folder) })
		return m, cmd, true
	})
}

// sources — папки-источники по алфавиту.
func (t *table) sources() []string {
	var out []string
	for _, s := range t.db.Sources {
		out = append(out, s.Folder)
	}
	slices.SortStableFunc(out, database.CompareText)
	return out
}

// changeSource — Ctrl+N на источнике: другая папка, условия те же.
func (m model) changeSource(t *table, r sideRow) (model, tea.Cmd) {
	from := r.name
	skip := slices.DeleteFunc(t.sources(), func(f string) bool { return f == from })
	return m, m.askFolder(t, nil, &sideInput{at: r.key}, from, skip, func(m model, to string) (model, tea.Cmd, bool) {
		if to == from {
			return m, nil, true
		}
		t.side.cur, t.side.open[sourceKey(to)] = sourceKey(to), t.side.open[r.key]
		m, cmd := m.baseDo(t, func(db *database.Database) error { return db.SetSource(from, to) })
		return m, cmd, true
	})
}

// changeNew — где (или какими) создавать файлы записей: одно из list или
// спрашивать; now — что стоит сейчас.
func (m model) changeNew(t *table, r sideRow, now string, list []string, set func(*database.Database, string) error) (model, tea.Cmd) {
	in := &sideInput{at: r.key}
	for i, f := range append([]string{""}, list...) {
		on := f == now
		in.list = append(in.list, sideItem{name: f, label: safeName(orAsk(f)), state: true, on: on})
		if on {
			in.sel = i
		}
	}
	in.done = func(m model, _, pick string) (model, tea.Cmd, bool) {
		if pick == now {
			return m, nil, true
		}
		m, cmd := m.baseDo(t, func(db *database.Database) error { return set(db, pick) })
		return m, cmd, true
	}
	return m, m.openInput(t, in)
}
