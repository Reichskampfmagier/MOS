package database

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// View — вид базы: свой набор столбцов, фильтр и сортировка.
type View struct {
	Name   string  `json:"name"`
	Fields []Field `json:"fields,omitempty"` // столбцы по порядку, и спрятанные: место помнится; кого нет — ещё не показывали (Database.Fields)
	Sort   []Level `json:"sort,omitempty"`
	Filter []Rule  `json:"filter,omitempty"` // условия, все сразу

	NameWidth int  `json:"nameWidth,omitempty"` // ширина столбца с именем; 0 — по содержимому
	Free      Free `json:"free,omitzero"`

	Totals map[string]Total `json:"totals,omitempty"` // итог под столбцом (total.go)
}

// Free — кому в виде достаётся свободное место: никто не назван — поровну всем
// столбцам, чью ширину не выбирали; Last — последнему; Field — ему одному.
type Free struct {
	Last  bool   `json:"last,omitempty"`
	Field string `json:"field,omitempty"` // столбец, сведения о файле или FileName
}

// Field — столбец в виде: имя столбца базы либо сведения о файле (FileFolder,
// FileCreated, FileChanged). Имени строки (FileName) здесь нет, пока оно первое:
// подвинули — его место записано, а ширина всё равно в NameWidth.
type Field struct {
	Name   string `json:"name"`
	Hidden bool   `json:"hidden,omitempty"`
	Width  int    `json:"width,omitempty"` // 0 — по содержимому
}

// Level — уровень сортировки; по имени строки — FileName.
type Level struct {
	Field string `json:"field"`
	Down  bool   `json:"down,omitempty"`
}

// FirstView — имя вида у новой базы.
const FirstView = "all"

// fileFields — сведения о файле, которые бывают столбцами.
var fileFields = []string{FileFolder, FileCreated, FileChanged}

func (v View) clone() View {
	v.Fields, v.Sort, v.Filter = slices.Clone(v.Fields), slices.Clone(v.Sort), cloneRules(v.Filter)
	v.Totals = maps.Clone(v.Totals)
	return v
}

func (db Database) view(name string) int {
	return slices.IndexFunc(db.Views, func(v View) bool { return v.Name == name })
}

func checkViewName(name string) error {
	if name == "" || strings.TrimSpace(name) != name || strings.ContainsFunc(name, func(r rune) bool { return r < ' ' || r == 0x7f }) {
		return fmt.Errorf("bad view name %q", name)
	}
	return nil
}

func (db Database) checkViews() error {
	if len(db.Views) == 0 {
		return errors.New("no views")
	}
	for i, v := range db.Views {
		if err := checkViewName(v.Name); err != nil {
			return err
		}
		if db.view(v.Name) != i {
			return fmt.Errorf("view %q twice", v.Name)
		}
		if v.NameWidth < 0 {
			return fmt.Errorf("view %q: bad width", v.Name)
		}
		seen := map[string]bool{}
		for _, f := range v.Fields {
			if !db.known(f.Name) || f.Name == FileName && f.Hidden || seen[f.Name] || f.Width < 0 {
				return fmt.Errorf("view %q: bad column %q", v.Name, f.Name)
			}
			seen[f.Name] = true
		}
		if f := v.Free; f.Last && f.Field != "" || f.Field != "" && !db.known(f.Field) {
			return fmt.Errorf("view %q: bad free space", v.Name)
		}
		for f, x := range v.Totals {
			if !db.known(f) || !x.known() {
				return fmt.Errorf("view %q: bad total %q of %q", v.Name, x, f)
			}
		}
		clear(seen)
		for _, l := range v.Sort {
			if !db.known(l.Field) || seen[l.Field] {
				return fmt.Errorf("view %q: bad sort by %q", v.Name, l.Field)
			}
			seen[l.Field] = true
		}
		if err := checkRules(v.Filter); err != nil {
			return err
		}
	}
	return nil
}

// known — есть такое поле: столбец, имя строки или сведения о файле.
func (db Database) known(field string) bool {
	return field == FileName || slices.Contains(fileFields, field) || db.column(field) >= 0
}

// Fields — все столбцы вида i по порядку, вместе с именем строки и спрятанными:
// те, о которых вид ещё не знает, — в конце.
func (db Database) Fields(i int) []Field {
	v := db.Views[i]
	out := slices.Clone(v.Fields)
	name := slices.IndexFunc(out, isName)
	if name < 0 {
		name, out = 0, slices.Insert(out, 0, Field{Name: FileName})
	}
	out[name].Width = v.NameWidth
	add := func(name string) {
		if !slices.ContainsFunc(out, func(f Field) bool { return f.Name == name }) {
			out = append(out, Field{Name: name, Hidden: true})
		}
	}
	for _, c := range db.Columns {
		add(c.Name)
	}
	if !db.Pass {
		for _, name := range fileFields {
			add(name)
		}
	}
	return out
}

func isName(f Field) bool { return f.Name == FileName }

// ViewAt — номер вида name; его уже нет — первый.
func (db Database) ViewAt(name string) int { return max(db.view(name), 0) }

// SetWidth — ширина столбца field (или имени, FileName) в виде i; 0 — по
// содержимому.
func (db *Database) SetWidth(i int, field string, w int) error {
	if field == FileName {
		db.Views = slices.Clone(db.Views)
		db.Views[i].NameWidth = w
		return nil
	}
	return db.setField(i, field, func(f *Field) { f.Width = w })
}

// SetFree — кому в виде i свободное место.
func (db *Database) SetFree(i int, f Free) error {
	if f.Field != "" && !db.known(f.Field) {
		return fmt.Errorf("no column %q", f.Field)
	}
	db.Views = slices.Clone(db.Views)
	db.Views[i].Free = f
	return nil
}

// setField — изменить столбец field вида i. Вид, который о столбце ещё не знал,
// теперь знает, и стоит он последним; о других незнакомых вид не узнаёт — их
// место тоже будет в конце, когда их покажут.
func (db *Database) setField(i int, field string, change func(*Field)) error {
	if !slices.ContainsFunc(db.Fields(i), func(f Field) bool { return f.Name == field }) {
		return fmt.Errorf("no column %q", field)
	}
	list := slices.Clone(db.Views[i].Fields)
	j := slices.IndexFunc(list, func(f Field) bool { return f.Name == field })
	if j < 0 {
		j, list = len(list), append(list, Field{Name: field, Hidden: true})
	}
	change(&list[j])
	db.Views = slices.Clone(db.Views)
	db.Views[i].Fields = list
	return nil
}

// ShowField — показать столбец в виде i или спрятать. Показанный впервые —
// последний, а тот, что уже был виден, — на своём прежнем месте. Имя строки не
// прячется: без него её не открыть.
func (db *Database) ShowField(i int, field string, show bool) error {
	if field == FileName {
		return errors.New("name is always shown")
	}
	return db.setField(i, field, func(f *Field) { f.Hidden = !show })
}

// MoveField — передвинуть столбец в виде i на d мест среди показанных; край — на
// месте. Спрятанные не в счёт, сам спрятанный не двигается.
func (db *Database) MoveField(i int, field string, d int) error {
	list := db.Fields(i)
	var shown []int
	at := -1
	for j, f := range list {
		if f.Name == field {
			at = len(shown)
			if f.Hidden {
				return nil
			}
		}
		if !f.Hidden {
			shown = append(shown, j)
		}
	}
	if at < 0 {
		return errGone
	}
	to := min(max(at+d, 0), len(shown)-1)
	if err := move(list, func(f Field) bool { return f.Name == field }, shown[to]-shown[at]); err != nil {
		return err
	}
	known := db.Views[i].Fields // остальные — в конце и спрятаны
	n := len(known)
	if !slices.ContainsFunc(known, isName) {
		n++
	}
	list = list[:n]
	if list[0].Name == FileName { // первое — как у вида, где его не двигали
		list = list[1:]
	} else {
		list[slices.IndexFunc(list, isName)].Width = 0 // она в NameWidth
	}
	db.Views = slices.Clone(db.Views)
	db.Views[i].Fields = list
	return nil
}

// move — передвинуть элемент списка на d мест, не дальше края.
func move[T any](list []T, is func(T) bool, d int) error {
	i := slices.IndexFunc(list, is)
	if i < 0 {
		return errGone
	}
	x, to := list[i], min(max(i+d, 0), len(list)-1)
	copy(list[i:], list[i+1:])
	copy(list[to+1:], list[to:len(list)-1])
	list[to] = x
	return nil
}

var errGone = errors.New("it is gone")

// sorted — сортировка вида i, которую можно менять.
func (db *Database) sorted(i int) *[]Level {
	db.Views = slices.Clone(db.Views)
	db.Views[i].Sort = slices.Clone(db.Views[i].Sort)
	return &db.Views[i].Sort
}

// AddLevel — ещё один уровень сортировки, последним.
func (db *Database) AddLevel(i int, field string) error {
	if field != FileName && !slices.ContainsFunc(db.Fields(i), func(f Field) bool { return f.Name == field }) {
		return fmt.Errorf("no column %q", field)
	}
	s := db.sorted(i)
	if slices.ContainsFunc(*s, func(l Level) bool { return l.Field == field }) {
		return fmt.Errorf("already sorted by %q", field)
	}
	*s = append(*s, Level{Field: field})
	return nil
}

// SetLevel — направление уровня.
func (db *Database) SetLevel(i int, field string, down bool) error {
	for j, l := range *db.sorted(i) {
		if l.Field == field {
			db.Views[i].Sort[j].Down = down
			return nil
		}
	}
	return errGone
}

// RemoveLevel — больше не сортировать по field.
func (db *Database) RemoveLevel(i int, field string) error {
	s := db.sorted(i)
	*s = slices.DeleteFunc(*s, func(l Level) bool { return l.Field == field })
	return nil
}

// MoveLevel — передвинуть уровень.
func (db *Database) MoveLevel(i int, field string, d int) error {
	return move(*db.sorted(i), func(l Level) bool { return l.Field == field }, d)
}

// FindView — номер вида name.
func (db Database) FindView(name string) (int, error) {
	if i := db.view(name); i >= 0 {
		return i, nil
	}
	return 0, fmt.Errorf("no view %q", name)
}

// AddView — новый вид в конце, копия вида from; возвращает его номер.
func (db *Database) AddView(name string, from int) (int, error) {
	if err := checkViewName(name); err != nil {
		return 0, err
	}
	if db.view(name) >= 0 {
		return 0, fmt.Errorf("view %q exists", name)
	}
	v := db.Views[from].clone()
	v.Name = name
	db.Views = append(slices.Clone(db.Views), v)
	return len(db.Views) - 1, nil
}

// RenameView — другое имя вида.
func (db *Database) RenameView(i int, name string) error {
	if err := checkViewName(name); err != nil {
		return err
	}
	if j := db.view(name); j >= 0 && j != i {
		return fmt.Errorf("view %q exists", name)
	}
	db.Views[i].Name = name
	return nil
}

// RemoveView — убрать вид; последний остаётся.
func (db *Database) RemoveView(i int) error {
	if len(db.Views) == 1 {
		return errors.New("the only view")
	}
	db.Views = slices.Delete(slices.Clone(db.Views), i, i+1)
	return nil
}
