package database

import (
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"
	"time"
)

// Root — вся база знаний как папка-источник.
const Root = "/"

// Source — откуда база берёт заметки: папка со всем, что внутри, и, если
// нужно, условия (все сразу).
type Source struct {
	Folder string `json:"folder"` // путь от корня или Root
	Rules  []Rule `json:"rules,omitempty"`
}

// takes — заметка n входит в базу: подходит хотя бы одному источнику.
func (db Database) takes(n Note) bool {
	return n.isNote() && slices.ContainsFunc(db.Sources, func(s Source) bool {
		return (s.Folder == Root || inside(n.folder(), s.Folder)) && match(s.Rules, lookup{n.field, db.kind})
	})
}

func checkFolder(f string) error {
	if f != Root && (f == "." || !fs.ValidPath(f)) {
		return fmt.Errorf("bad folder %q", f)
	}
	return nil
}

func (db Database) checkSources() error {
	for i, s := range db.Sources {
		if err := checkFolder(s.Folder); err != nil {
			return err
		}
		if db.source(s.Folder) != i {
			return fmt.Errorf("source %q twice", s.Folder)
		}
		if err := checkRules(s.Rules); err != nil {
			return err
		}
	}
	if db.NewFiles != "" && db.source(db.NewFiles) < 0 {
		return fmt.Errorf("new files: %q is not a source", db.NewFiles)
	}
	if db.NewType != "" {
		if _, err := extOf(db.NewType); err != nil {
			return err
		}
	}
	return nil
}

func (db Database) source(folder string) int {
	return slices.IndexFunc(db.Sources, func(s Source) bool { return s.Folder == folder })
}

// AddSource — ещё одна папка.
func (db *Database) AddSource(folder string) error {
	if err := checkFolder(folder); err != nil {
		return err
	}
	if db.source(folder) >= 0 {
		return fmt.Errorf("source %q exists", folder)
	}
	db.Sources = append(slices.Clone(db.Sources), Source{Folder: folder})
	return nil
}

// RemoveSource — убрать папку из источников; новые файлы создавались в ней —
// теперь снова спрашивать.
func (db *Database) RemoveSource(folder string) error {
	i := db.source(folder)
	if i < 0 {
		return fmt.Errorf("no source %q", folder)
	}
	db.Sources = slices.Delete(slices.Clone(db.Sources), i, i+1)
	if db.NewFiles == folder {
		db.NewFiles = ""
	}
	return nil
}

// SetNewFiles — где создавать заметки: одна из папок-источников; "" —
// спрашивать.
func (db *Database) SetNewFiles(folder string) error {
	if folder != "" && db.source(folder) < 0 {
		return fmt.Errorf("%q is not a source", folder)
	}
	db.NewFiles = folder
	return nil
}

// FileType — вид файла, который бывает строкой базы: свойства у всех — в начале,
// между «---».
type FileType struct{ Name, Ext string }

// FileTypes — какими бывают файлы записей.
var FileTypes = []FileType{{"note", ".md"}, {"board", ".board"}, {"superfile", ".super"}}

// IsNote — файл p бывает строкой базы.
func IsNote(p string) bool {
	return slices.ContainsFunc(FileTypes, func(t FileType) bool { return strings.EqualFold(path.Ext(p), t.Ext) })
}

func extOf(kind string) (string, error) {
	for _, t := range FileTypes {
		if t.Name == kind {
			return t.Ext, nil
		}
	}
	return "", fmt.Errorf("unknown file type %q", kind)
}

// SetNewType — каким файлом становится запись; "" — спрашивать.
func (db *Database) SetNewType(kind string) error {
	if kind != "" {
		if _, err := extOf(kind); err != nil {
			return err
		}
	}
	db.NewType = kind
	return nil
}

// NewFolders — в какой папке создавать заметку. Одна — спрашивать нечего,
// несколько — пусть выберет человек, ни одной — негде.
func (db Database) NewFolders() []string {
	if db.NewFiles != "" {
		return []string{db.NewFiles}
	}
	var out []string
	for _, s := range db.Sources {
		out = append(out, s.Folder)
	}
	return out
}

var (
	errNoSource = errors.New("add a source first")
	errFileName = errors.New("name does not fit a file")
	errOutside  = errors.New("note would not match the source")
)

// ToNote — каким файлом вида kind станет запись id в папке folder: путь и текст со
// свойствами. База не меняется: создав файл, программа сама убирает запись
// (RemoveRecord). Заметка, которая в базу не попала бы, — ошибка: строка
// исчезла бы из таблицы.
func (db Database) ToNote(id, folder, kind string) (file, text string, err error) {
	i, at := db.record(id), db.source(folder)
	switch {
	case i < 0:
		return "", "", fmt.Errorf("no record %q", id)
	case len(db.Sources) == 0:
		return "", "", errNoSource
	case at < 0:
		return "", "", fmt.Errorf("%q is not a source", folder)
	}
	ext, err := extOf(kind)
	if err != nil {
		return "", "", err
	}
	r := db.Records[i]
	file = r.Name + ext
	if strings.TrimSpace(r.Name) != r.Name || r.Name == "" || r.Name[0] == '.' || len(file) > 255 ||
		strings.ContainsFunc(r.Name, func(c rune) bool { return c == '/' || c < ' ' || c == 0x7f }) || !fs.ValidPath(file) {
		return "", "", errFileName
	}
	if folder != Root {
		file = path.Join(folder, file)
	}
	set := func(name string, kind Kind, v Value) {
		if err == nil && !v.Empty() {
			text, err = SetProp(text, name, kind.KindFor(v), v) // столбцу сменили вид: записанное переходит как есть
		}
	}
	for _, c := range db.Columns {
		set(c.Name, c.Kind, r.Values[c.Name])
	}
	db.fill(db.Sources[at].Rules, func(f string) Value { v, _ := ReadProps(text).Get(f); return v },
		func(f string, v Value) { set(f, db.kind(f), v) })
	if err != nil {
		return "", "", err
	}
	now := time.Now()
	if !db.takes(Note{Path: file, Props: ReadProps(text), Created: now, Changed: now}) {
		return "", "", errOutside
	}
	if text != "" {
		text += "\n" // пустая строка под свойствами: писать — на ней
	}
	return file, text, nil
}

// followSources — папки переехали. На новом месте уже числился источник,
// папки которого давно нет, — он лишний.
func (db *Database) followSources(moved func(string) string) bool {
	changed := false
	to := map[string]bool{} // куда переехали
	var stay, all []Source
	for _, s := range db.Sources {
		changed = followRules(s.Rules, moved) || changed
		if p := moved(s.Folder); p != s.Folder {
			s.Folder, to[p], changed = p, true, true
		}
		stay = append(stay, s)
	}
	for i, s := range stay {
		if db.Sources[i].Folder != s.Folder || !to[s.Folder] {
			all = append(all, s)
		}
	}
	db.Sources, db.NewFiles = all, moved(db.NewFiles)
	return changed
}
