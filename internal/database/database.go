// Package database — базы данных Lagezentrum (.database): столбцы, записи
// внутри базы, правила, по которым в неё попадают заметки, и свойства самих
// заметок.
//
// Строка базы — либо запись, которая целиком живёт в файле базы, либо
// заметка, подошедшая под правило: её значения — свойства в начале файла
// (props.go). К записи можно привязать файл (Record.File): например, к книге —
// конспект.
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
	Columns []Column
	Rule    *Rule // какие заметки попадают в базу; nil — никакие
	Records []Record
}

// Column — столбец. Name — он же имя свойства у заметок.
type Column struct {
	Name    string   `json:"name"`
	Kind    Kind     `json:"kind"`
	Options []string `json:"options,omitempty"` // варианты для Choice и Multi
}

// Record — запись внутри базы. ID не меняется никогда: по нему на запись
// ссылаются снаружи (события календаря).
type Record struct {
	ID     string           `json:"id"`
	Name   string           `json:"name"`
	File   string           `json:"file,omitempty"` // привязанный файл, путь от корня базы знаний
	Values map[string]Value `json:"values,omitempty"`
}

// Parse — разобрать файл базы. Пустой файл — пустая база (так выглядит только
// что созданная). Непонятное — ошибка, а не потеря.
func Parse(text string) (Database, error) {
	var db Database
	if strings.TrimSpace(text) == "" {
		return db, nil
	}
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
		Version int      `json:"version"`
		Columns []Column `json:"columns"`
		Rule    *Rule    `json:"rule"`
		Records []Record `json:"records"`
	}
	d := json.NewDecoder(strings.NewReader(text))
	d.DisallowUnknownFields()
	if err := d.Decode(&f); err != nil {
		return db, fmt.Errorf("not a database: %w", err)
	}
	if _, err := d.Token(); err != io.EOF {
		return db, errors.New("not a database: text after the end")
	}
	db = Database{f.Columns, f.Rule, f.Records}
	return db, db.check()
}

// check — база цела: имена столбцов и ID записей не повторяются, правило
// понятно.
func (db Database) check() error {
	seen := map[string]bool{}
	for _, c := range db.Columns {
		if err := checkName(c.Name); err != nil {
			return err
		}
		if seen[c.Name] {
			return fmt.Errorf("column %q twice", c.Name)
		}
		if !c.Kind.known() {
			return fmt.Errorf("column %q: unknown kind %q", c.Name, c.Kind)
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
	if db.Rule != nil {
		return db.Rule.check()
	}
	return nil
}

// Format — файл базы. Каждый столбец и каждая запись — своей строкой: файл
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
	if db.Rule != nil {
		b.WriteString(",\n\"rule\": ")
		if err := line(&b, db.Rule); err != nil {
			return "", err
		}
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
	out := Database{Columns: slices.Clone(db.Columns), Rule: db.Rule.clone(), Records: slices.Clone(db.Records)}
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

// AddColumn — новый столбец справа.
func (db *Database) AddColumn(c Column) error {
	if err := checkName(c.Name); err != nil {
		return err
	}
	if db.column(c.Name) >= 0 {
		return fmt.Errorf("column %q exists", c.Name)
	}
	if !c.Kind.known() {
		return fmt.Errorf("unknown kind %q", c.Kind)
	}
	db.Columns = append(slices.Clone(db.Columns), c)
	return nil
}

// RenameColumn — новое имя столбца, вместе со значениями записей. Свойства
// заметок остаются под прежним именем: это другие файлы, решает программа.
func (db *Database) RenameColumn(from, to string) error {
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
	return nil
}

// RemoveColumn — убрать столбец и его значения у записей.
func (db *Database) RemoveColumn(name string) error {
	i := db.column(name)
	if i < 0 {
		return fmt.Errorf("no column %q", name)
	}
	db.Columns = slices.Delete(slices.Clone(db.Columns), i, i+1)
	for _, r := range db.Records {
		delete(r.Values, name)
	}
	return nil
}

// AddRecord — новая запись в конце; возвращает её ID.
func (db *Database) AddRecord(name string) string {
	id := rand.Text()[:12]
	for db.record(id) >= 0 {
		id = rand.Text()[:12]
	}
	db.Records = append(slices.Clone(db.Records), Record{ID: id, Name: name})
	return id
}

// RemoveRecord — убрать запись; привязанный файл не трогает.
func (db *Database) RemoveRecord(id string) error {
	i := db.record(id)
	if i < 0 {
		return fmt.Errorf("no record %q", id)
	}
	db.Records = slices.Delete(slices.Clone(db.Records), i, i+1)
	return nil
}

// SetName и SetFile — имя записи и привязанный файл ("" — отвязать).
func (db *Database) SetName(id, name string) error {
	i := db.record(id)
	if i < 0 {
		return fmt.Errorf("no record %q", id)
	}
	db.Records[i].Name = name
	return nil
}

func (db *Database) SetFile(id, file string) error {
	i := db.record(id)
	if i < 0 {
		return fmt.Errorf("no record %q", id)
	}
	db.Records[i].File = file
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

// Follow — файлы переехали (откуда, куда; папка — со всем внутри):
// привязанные файлы и папки в правиле идут за ними. true — база изменилась.
func (db *Database) Follow(moves [][2]string) bool {
	moved := func(p string) string {
		for _, m := range moves {
			if inside(p, m[0]) {
				return m[1] + p[len(m[0]):]
			}
		}
		return p
	}
	changed := false
	for i, r := range db.Records {
		if r.File == "" {
			continue
		}
		if to := moved(r.File); to != r.File {
			db.Records[i].File, changed = to, true
		}
	}
	return db.Rule.follow(moved) || changed
}

// inside — путь p это dir или лежит в нём.
func inside(p, dir string) bool { return dir != "" && (p == dir || strings.HasPrefix(p, dir+"/")) }
