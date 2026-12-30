// Package database — базы данных Lagezentrum (.database): столбцы, записи
// внутри базы, источники, из которых в неё попадают заметки, виды и свойства
// самих заметок.
//
// Строка базы — либо запись, которая целиком живёт в файле базы, либо заметка
// из папки-источника: её значения — свойства в начале файла (props.go). Запись
// может стать заметкой (ToNote).
//
// Пакет не читает и не пишет диск: он получает текст и возвращает текст.
// Файлами занимается программа — у неё защита записи, корзина и отмена. Из
// этих же баз потом возьмёт события календарь, поэтому пакет общий.
package database

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"unicode/utf8"
)

// Version — версия вида файла. Файл новее программа не открывает: сохранив
// его, она потеряла бы то, чего не понимает.
const Version = 1

// Database — содержимое файла .database.
type Database struct {
	Columns  []Column
	Sources  []Source // откуда заметки (source.go); пусто — только записи
	NewFiles string   // папка-источник для новых файлов; "" — спрашивать
	NewType  string   // их вид (FileTypes); "" — спрашивать
	Views    []View   // хотя бы один (view.go)
	Records  []Record
	Pass     bool // база паролей (pass.go); видно по имени файла, в нём самом не записано
}

// New — пустая база.
func New() Database { return Database{Views: []View{{Name: FirstView}}} }

// Column — столбец. Name — он же имя свойства у заметок.
type Column struct {
	Name    string   `json:"name"`
	Kind    Kind     `json:"kind"`
	Options []string `json:"options,omitempty"` // варианты для Choice и Multi
	Unit    string   `json:"unit,omitempty"`    // единица для Number: «kg»

	NoPocket bool `json:"noPocket,omitempty"` // у базы паролей: в карман passbase не попадает
}

// Record — запись внутри базы. ID не меняется никогда: по нему на запись
// ссылаются снаружи (события календаря).
type Record struct {
	ID     string           `json:"id"`
	Name   string           `json:"name"`
	Values map[string]Value `json:"values,omitempty"`
}

// Parse — разобрать файл базы. Пустой файл — пустая база (так выглядит только
// что созданная). Непонятное — ошибка, а не потеря.
func Parse(text string) (Database, error) {
	if strings.TrimSpace(text) == "" {
		return New(), nil
	}
	return parseFile(text, false)
}

func parseFile(text string, pass bool) (Database, error) {
	var db Database
	var v struct {
		Version int `json:"version"`
	}
	if err := json.Unmarshal([]byte(text), &v); err != nil {
		return db, fmt.Errorf("not a database: %w", err)
	}
	if v.Version != Version {
		return db, fmt.Errorf("database version %d, supported %d", v.Version, Version)
	}
	var f struct {
		Version  int      `json:"version"`
		Columns  []Column `json:"columns"`
		Sources  []Source `json:"sources"`
		NewFiles string   `json:"newFiles"`
		NewType  string   `json:"newType"`
		Views    []View   `json:"views"`
		Records  []Record `json:"records"`
	}
	d := json.NewDecoder(strings.NewReader(text))
	d.DisallowUnknownFields()
	if err := d.Decode(&f); err != nil {
		return db, fmt.Errorf("not a database: %w", err)
	}
	if _, err := d.Token(); err != io.EOF {
		return db, errors.New("not a database: text after the end")
	}
	db = Database{f.Columns, f.Sources, f.NewFiles, f.NewType, f.Views, f.Records, pass}
	if len(db.Views) == 0 {
		db.Views = New().Views
	}
	return db, db.check()
}

// check — база цела: имена столбцов и ID записей не повторяются, источники и
// виды понятны.
func (db Database) check() error {
	seen := map[string]bool{}
	for _, c := range db.Columns {
		if err := checkName(c.Name); err != nil {
			return err
		}
		if seen[c.Name] {
			return fmt.Errorf("column %q twice", c.Name)
		}
		if !slices.Contains(db.Kinds(), c.Kind) {
			return fmt.Errorf("column %q: unknown kind %q", c.Name, c.Kind)
		}
		if err := checkUnit(c.Unit); err != nil {
			return err
		}
		seen[c.Name] = true
	}
	ids := map[string]bool{}
	for _, r := range db.Records {
		if r.ID == "" || ids[r.ID] {
			return fmt.Errorf("record %q: id %q is empty or used twice", r.Name, r.ID)
		}
		ids[r.ID] = true
	}
	if err := db.checkSources(); err != nil {
		return err
	}
	if db.Pass {
		if err := db.checkPass(); err != nil {
			return err
		}
	}
	return db.checkViews()
}

// Format — файл базы. Каждый столбец, вид и каждая запись — своей строкой: файл
// читается глазами, а изменение одной записи — это изменение одной строки.
func (db Database) Format() (string, error) {
	if err := db.check(); err != nil {
		return "", err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "{\n\"version\": %d,\n\"columns\": ", Version)
	if err := lines(&b, db.Columns); err != nil {
		return "", err
	}
	b.WriteString(",\n\"sources\": ")
	if err := lines(&b, db.Sources); err != nil {
		return "", err
	}
	if db.NewFiles != "" {
		b.WriteString(",\n\"newFiles\": ")
		if err := line(&b, db.NewFiles); err != nil {
			return "", err
		}
	}
	if db.NewType != "" {
		b.WriteString(",\n\"newType\": ")
		if err := line(&b, db.NewType); err != nil {
			return "", err
		}
	}
	b.WriteString(",\n\"views\": ")
	if err := lines(&b, db.Views); err != nil {
		return "", err
	}
	b.WriteString(",\n\"records\": ")
	if err := lines(&b, db.Records); err != nil {
		return "", err
	}
	b.WriteString("\n}\n")
	return b.String(), nil
}

func lines[T any](b *strings.Builder, list []T) error {
	b.WriteString("[")
	for i, x := range list {
		if i > 0 {
			b.WriteString(",")
		}
		b.WriteString("\n  ")
		if err := line(b, x); err != nil {
			return err
		}
	}
	if len(list) > 0 {
		b.WriteString("\n")
	}
	b.WriteString("]")
	return nil
}

// line — x в одну строку; знаки <, > и & — как есть.
func line(b *strings.Builder, x any) error {
	var buf bytes.Buffer
	e := json.NewEncoder(&buf)
	e.SetEscapeHTML(false)
	if err := e.Encode(x); err != nil {
		return err
	}
	b.WriteString(strings.TrimSuffix(buf.String(), "\n"))
	return nil
}

// Clone — независимая копия: правки одной не видны в другой (отмена).
func (db Database) Clone() Database {
	out := db
	out.Columns, out.Records = slices.Clone(db.Columns), slices.Clone(db.Records)
	out.Sources, out.Views = slices.Clone(db.Sources), slices.Clone(db.Views)
	for i := range out.Sources {
		out.Sources[i].Rules = cloneRules(out.Sources[i].Rules)
	}
	for i := range out.Views {
		out.Views[i] = out.Views[i].clone()
	}
	for i := range out.Columns {
		out.Columns[i].Options = slices.Clone(out.Columns[i].Options)
	}
	for i := range out.Records {
		out.Records[i].Values = cloneValues(out.Records[i].Values)
	}
	return out
}

func cloneValues(in map[string]Value) map[string]Value {
	out := maps.Clone(in)
	for k, v := range out {
		out[k] = slices.Clone(v)
	}
	return out
}

// column — номер столбца name; -1 — нет.
func (db Database) column(name string) int {
	return slices.IndexFunc(db.Columns, func(c Column) bool { return c.Name == name })
}

// record — номер записи id; -1 — нет.
func (db Database) record(id string) int {
	return slices.IndexFunc(db.Records, func(r Record) bool { return r.ID == id })
}

// checkName — годится ли имя столбца. «file.» занято сведениями о файле
// (rule.go).
func checkName(name string) error {
	switch {
	case strings.TrimSpace(name) == "":
		return errors.New("empty column name")
	case strings.TrimSpace(name) != name:
		return fmt.Errorf("column %q: space at the edge", name)
	case strings.HasPrefix(name, FilePrefix):
		return fmt.Errorf("column %q: %q is reserved", name, FilePrefix)
	case !utf8.ValidString(name):
		return errors.New("broken column name")
	case strings.ContainsFunc(name, func(r rune) bool { return r < ' ' || r == 0x7f }):
		return fmt.Errorf("column %q: control character", name)
	}
	return nil
}

// Все правки ниже меняют саму базу; прежнюю для отмены даёт Clone.

// AddColumn — новый столбец: в виде view — последним из показанных, в
// остальных спрятан.
func (db *Database) AddColumn(c Column, view int) error {
	if err := checkName(c.Name); err != nil {
		return err
	}
	if db.column(c.Name) >= 0 {
		return fmt.Errorf("column %q exists", c.Name)
	}
	if !slices.Contains(db.Kinds(), c.Kind) {
		return fmt.Errorf("unknown kind %q", c.Kind)
	}
	db.Columns = append(slices.Clone(db.Columns), c)
	v := &db.Views[view]
	at := len(v.Fields)
	for at > 0 && v.Fields[at-1].Hidden {
		at--
	}
	v.Fields = slices.Insert(slices.Clone(v.Fields), at, Field{Name: c.Name})
	return nil
}

// RenameColumn — новое имя столбца, вместе со значениями записей и видами.
// Свойства в самих заметках меняет программа; notes — она их меняет, тогда и
// условия источников говорят уже о новом имени.
func (db *Database) RenameColumn(from, to string, notes bool) error {
	i := db.column(from)
	if i < 0 {
		return fmt.Errorf("no column %q", from)
	}
	if from == to {
		return nil
	}
	if err := checkName(to); err != nil {
		return err
	}
	if db.column(to) >= 0 {
		return fmt.Errorf("column %q exists", to)
	}
	for _, r := range db.Records { // значение без столбца под новым именем не затирать
		if _, ok := r.Values[to]; ok {
			return fmt.Errorf("record %q already has %q", r.Name, to)
		}
	}
	db.Columns[i].Name = to
	for _, r := range db.Records {
		if v, ok := r.Values[from]; ok {
			delete(r.Values, from)
			r.Values[to] = v
		}
	}
	db.renamed(from, to, notes)
	return nil
}

// renamed — столбец from в видах и условиях теперь зовётся to; "" — его нет.
func (db *Database) renamed(from, to string, notes bool) {
	for i := range db.Views {
		v := &db.Views[i]
		v.Filter = renameRules(v.Filter, from, to)
		for j := range v.Fields {
			if v.Fields[j].Name == from {
				v.Fields[j].Name = to
			}
		}
		for j := range v.Sort {
			if v.Sort[j].Field == from {
				v.Sort[j].Field = to
			}
		}
		if v.Free.Field == from { // столбца нет — снова всем
			v.Free.Field = to
		}
		if x, ok := v.Totals[from]; ok {
			if delete(v.Totals, from); to != "" {
				v.Totals[to] = x
			}
		}
		v.Fields = slices.DeleteFunc(v.Fields, func(f Field) bool { return f.Name == "" })
		v.Sort = slices.DeleteFunc(v.Sort, func(l Level) bool { return l.Field == "" })
	}
	for i := range db.Sources {
		if notes {
			db.Sources[i].Rules = renameRules(db.Sources[i].Rules, from, to)
		}
	}
}

// RemoveColumn — убрать столбец, его значения у записей, сортировку и условия
// по нему; notes — как у RenameColumn.
func (db *Database) RemoveColumn(name string, notes bool) error {
	i := db.column(name)
	if i < 0 {
		return fmt.Errorf("no column %q", name)
	}
	db.Columns = slices.Delete(slices.Clone(db.Columns), i, i+1)
	for _, r := range db.Records {
		delete(r.Values, name)
	}
	db.renamed(name, "", notes)
	return nil
}

// NewID — номер для новой записи.
func NewID() string { return rand.Text()[:12] }

// AddRecord — новая запись в конце; возвращает её ID.
func (db *Database) AddRecord(name string, view int) string {
	id := NewID()
	for db.InsertRecord(id, name, view) != nil {
		id = NewID()
	}
	return id
}

// InsertRecord — новая запись id в конце. Чего требует фильтр вида view словами
// «равно», заполняется сразу.
func (db *Database) InsertRecord(id, name string, view int) error {
	if id == "" || db.record(id) >= 0 {
		return fmt.Errorf("record id %q is empty or taken", id)
	}
	db.Records = append(slices.Clone(db.Records), Record{ID: id, Name: name})
	i := len(db.Records) - 1
	db.fill(db.Views[view].Filter, func(f string) Value { return db.Records[i].Values[f] }, func(f string, v Value) {
		if db.column(f) >= 0 {
			_ = db.Set(id, f, v...) // не подходит виду — останется пустым
		}
	})
	return nil
}

// fill — заполнить у новой строки то, чего правила требуют словами «равно»
// (у списка — «содержит»). Уже заполненное не меняется, список дополняется.
func (db Database) fill(rules []Rule, get func(string) Value, set func(string, Value)) {
	for _, r := range presets(rules) {
		v, list := get(r.Field), db.kind(r.Field) == Multi
		switch {
		case r.Op == Contains && !list: // часть текста — ещё не значение
		case list && !slices.Contains(v, r.Value) && (r.Op == Contains || v.Empty()):
			set(r.Field, append(slices.Clone(v), r.Value))
		case !list && v.Empty():
			set(r.Field, Value{r.Value})
		}
	}
}

// KindOf — вид поля name: столбца или сведений о файле.
func (db Database) KindOf(name string) Kind { return db.kind(name) }

// kind — вид поля: столбца или сведений о файле; чужое свойство — текст.
func (db Database) kind(field string) Kind {
	if i := db.column(field); i >= 0 {
		return db.Columns[i].Kind
	}
	switch field {
	case FileCreated, FileChanged:
		return Date
	case "tags":
		return Multi
	}
	return Text
}

// RemoveRecord — убрать запись.
func (db *Database) RemoveRecord(id string) error {
	i := db.record(id)
	if i < 0 {
		return fmt.Errorf("no record %q", id)
	}
	db.Records = slices.Delete(slices.Clone(db.Records), i, i+1)
	return nil
}

// SetName — имя записи.
func (db *Database) SetName(id, name string) error {
	i := db.record(id)
	if i < 0 {
		return fmt.Errorf("no record %q", id)
	}
	db.Records[i].Name = name
	return nil
}

// Set — ячейка записи: набранное input приводится к виду столбца. Не
// подходит — ошибка, прежнее значение цело. Пустое — значения нет.
func (db *Database) Set(id, column string, input ...string) error {
	i, c := db.record(id), db.column(column)
	if i < 0 {
		return fmt.Errorf("no record %q", id)
	}
	if c < 0 {
		return fmt.Errorf("no column %q", column)
	}
	v, err := db.Columns[c].Kind.Read(input...)
	if err != nil {
		return err
	}
	if v.Empty() {
		delete(db.Records[i].Values, column)
		return nil
	}
	if db.Records[i].Values == nil {
		db.Records[i].Values = map[string]Value{}
	}
	db.Records[i].Values[column] = v
	return nil
}

// AddOption — ещё один вариант столбца; уже есть — ничего.
func (db *Database) AddOption(column, option string) error {
	i := db.column(column)
	if i < 0 {
		return fmt.Errorf("no column %q", column)
	}
	if !slices.Contains(db.Columns[i].Options, option) {
		db.Columns = slices.Clone(db.Columns)
		db.Columns[i].Options = append(slices.Clone(db.Columns[i].Options), option)
	}
	return nil
}

// RemoveOption — убрать вариант; где он уже стоит — остаётся.
func (db *Database) RemoveOption(column, option string) error {
	i := db.column(column)
	if i < 0 {
		return fmt.Errorf("no column %q", column)
	}
	db.Columns = slices.Clone(db.Columns)
	db.Columns[i].Options = slices.DeleteFunc(slices.Clone(db.Columns[i].Options), func(s string) bool { return s == option })
	return nil
}

// SetKind — другой вид столбца. Записанное не меняется, даже если новому виду
// не подходит; итоги, что не подходят, убираются.
func (db *Database) SetKind(column string, k Kind) error {
	i := db.column(column)
	switch {
	case i < 0:
		return fmt.Errorf("no column %q", column)
	case !slices.Contains(db.Kinds(), k):
		return fmt.Errorf("unknown kind %q", k)
	}
	db.Columns = slices.Clone(db.Columns)
	db.Columns[i].Kind = k
	for j, v := range db.Views {
		if v.Totals[column] != "" && db.TotalAt(j, column) == "" {
			_ = db.SetTotal(j, column, "")
		}
	}
	return nil
}

// NotesWith — заметки базы, у которых есть свойство name.
func (db Database) NotesWith(name string, notes []Note) []string {
	var out []string
	for _, n := range notes {
		if n.Props.Has(name) && db.takes(n) {
			out = append(out, n.Path)
		}
	}
	return out
}

// Loose — свойства заметок и значения записей, для которых столбца нет, и какой
// вид им подошёл бы.
func (db Database) Loose(notes []Note) ([]string, map[string]Kind) {
	kinds := map[string]Kind{}
	add := func(name string, v Value) {
		if db.column(name) >= 0 || checkName(name) != nil {
			return
		}
		k, seen := kinds[name]
		switch {
		case v.Empty():
			if !seen {
				kinds[name] = "" // пока не ясно
			}
		case !seen || k == "":
			kinds[name] = Guess(v)
		case !k.Fits(v) || k != Multi && len(v) > 1:
			if kinds[name] = Text; len(v) > 1 {
				kinds[name] = Multi
			}
		}
	}
	for _, r := range db.Records {
		for name, v := range r.Values {
			add(name, v)
		}
	}
	for _, n := range notes {
		if db.takes(n) {
			for _, x := range n.Props.list {
				add(x.name, x.value)
			}
		}
	}
	var out []string
	for name, k := range kinds {
		if k == "" {
			kinds[name] = Text
		}
		out = append(out, name)
	}
	slices.SortFunc(out, CompareText)
	return out, kinds
}

// Guess — вид, похожий на значение v.
func Guess(v Value) Kind {
	if len(v) > 1 {
		return Multi
	}
	for _, k := range []Kind{Check, Number, Date} {
		if k.Fits(v) {
			return k
		}
	}
	return Text
}

// Choices — из чего выбирать в столбце: его варианты, за ними — что уже стоит у
// записей и заметок; те и другие — по алфавиту.
func (db Database) Choices(column string, notes []Note) []string {
	var out, used []string
	if i := db.column(column); i >= 0 {
		out = slices.Clone(db.Columns[i].Options)
		slices.SortStableFunc(out, CompareText)
	}
	seen := map[string]bool{"": true}
	for _, s := range out {
		seen[s] = true
	}
	add := func(v Value) {
		for _, s := range v {
			if !seen[s] {
				seen[s] = true
				used = append(used, s)
			}
		}
	}
	for _, r := range db.Records {
		add(r.Values[column])
	}
	for _, n := range notes {
		if db.takes(n) {
			add(n.field(column))
		}
	}
	slices.SortFunc(used, CompareText)
	return append(out, used...)
}

// Follow — файлы переехали (откуда, куда; папка — со всем внутри): источники,
// папка новых файлов и папки в условиях идут за ними. true — база изменилась.
func (db *Database) Follow(moves [][2]string) bool {
	moved := func(p string) string {
		for _, m := range moves {
			if inside(p, m[0]) {
				return m[1] + p[len(m[0]):]
			}
		}
		return p
	}
	changed := db.followSources(moved)
	for i := range db.Views {
		changed = followRules(db.Views[i].Filter, moved) || changed
	}
	return changed
}

// inside — путь p это dir или лежит в нём.
func inside(p, dir string) bool { return dir != "" && (p == dir || strings.HasPrefix(p, dir+"/")) }
