package database

import (
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
)

// FilePrefix — поля правила, которые говорят о файле, а не о свойствах.
const FilePrefix = "file."

const (
	FileName   = FilePrefix + "name"   // имя без окончания
	FileFolder = FilePrefix + "folder" // папка от корня, "" — корень
	FileExt    = FilePrefix + "ext"    // окончание без точки
)

// Op — что проверяет правило.
type Op string

const (
	Is       Op = "is"
	Not      Op = "not"
	Contains Op = "contains" // часть текста; у списка (Multi) — один из него целиком
	Lacks    Op = "lacks"
	Less     Op = "<"
	AtMost   Op = "<="
	More     Op = ">"
	AtLeast  Op = ">="
	Empty    Op = "empty"
	Filled   Op = "filled"
	In       Op = "in" // папка со всем, что внутри; только FileFolder
)

// Rule — либо одна проверка (Field, Op, Value), либо группа: All — все сразу,
// Any — хотя бы одна.
type Rule struct {
	All []Rule `json:"all,omitempty"`
	Any []Rule `json:"any,omitempty"`

	Field string `json:"field,omitempty"`
	Op    Op     `json:"op,omitempty"`
	Value string `json:"value,omitempty"`
}

// check — правило понятно. Пустая группа — ошибка: «все заметки» по недосмотру
// хуже, чем ни одной.
func (r *Rule) check() error {
	parts := 0
	for _, on := range []bool{len(r.All) > 0, len(r.Any) > 0, r.Field != "" || r.Op != "" || r.Value != ""} {
		if on {
			parts++
		}
	}
	if parts != 1 {
		return errors.New("rule: one of all, any or field is needed")
	}
	for _, list := range [][]Rule{r.All, r.Any} {
		for i := range list {
			if err := list[i].check(); err != nil {
				return err
			}
		}
	}
	if len(r.All)+len(r.Any) > 0 {
		return nil
	}
	if r.Field == "" {
		return errors.New("rule: no field")
	}
	if strings.HasPrefix(r.Field, FilePrefix) && r.Field != FileName && r.Field != FileFolder && r.Field != FileExt {
		return fmt.Errorf("rule: unknown field %q", r.Field)
	}
	switch r.Op {
	case Is, Not, Contains, Lacks, Less, AtMost, More, AtLeast, Empty, Filled:
	case In:
		if r.Field != FileFolder {
			return fmt.Errorf("rule: %q is for %s only", In, FileFolder)
		}
	default:
		return fmt.Errorf("rule: unknown check %q", r.Op)
	}
	return nil
}

func (r *Rule) clone() *Rule {
	if r == nil {
		return nil
	}
	out := *r
	out.All, out.Any = slices.Clone(r.All), slices.Clone(r.Any)
	for _, list := range [][]Rule{out.All, out.Any} {
		for i := range list {
			list[i] = *list[i].clone()
		}
	}
	return &out
}

// follow — папки правила переехали.
func (r *Rule) follow(moved func(string) string) bool {
	if r == nil {
		return false
	}
	changed := false
	for _, list := range [][]Rule{r.All, r.Any} {
		for i := range list {
			changed = list[i].follow(moved) || changed
		}
	}
	if r.Field == FileFolder && (r.Op == In || r.Op == Is || r.Op == Not) && r.Value != "" {
		if to := moved(r.Value); to != r.Value {
			r.Value, changed = to, true
		}
	}
	return changed
}

// Match — заметка подходит под правило.
func (r Rule) Match(n Note) bool {
	if len(r.All) > 0 {
		return !slices.ContainsFunc(r.All, func(x Rule) bool { return !x.Match(n) })
	}
	if len(r.Any) > 0 {
		return slices.ContainsFunc(r.Any, func(x Rule) bool { return x.Match(n) })
	}
	v := n.field(r.Field)
	switch r.Op {
	case Empty:
		return v.Empty()
	case Filled:
		return !v.Empty()
	case In:
		return r.Value == "" || inside(n.folder(), r.Value)
	case Is:
		return r.is(v)
	case Not:
		return !r.is(v)
	case Contains:
		return r.contains(v)
	case Lacks:
		return !r.contains(v)
	}
	if len(v) != 1 || v.Empty() { // сравнивать нечего
		return false
	}
	// Вид — по самим значениям: у свойства заметки столбца может и не быть.
	// Число с текстом и дата с числом не сравниваются.
	want := Value{r.Value}
	kind := Text
	for _, k := range []Kind{Number, Date} {
		if k.Fits(v) != k.Fits(want) {
			return false
		}
		if k.Fits(v) {
			kind = k
			break
		}
	}
	c := kind.Compare(v, want)
	switch r.Op {
	case Less:
		return c < 0
	case AtMost:
		return c <= 0
	case More:
		return c > 0
	case AtLeast:
		return c >= 0
	}
	return false
}

// is — значение ровно такое, без учёта регистра; числа — по величине (8 и 8.0).
func (r Rule) is(v Value) bool {
	if r.Value == "" {
		return v.Empty()
	}
	if len(v) != 1 {
		return false
	}
	x, ok := number(v[0])
	y, ok2 := number(r.Value)
	return ok && ok2 && x == y || fold(v[0]) == fold(r.Value)
}

func (r Rule) contains(v Value) bool {
	want := fold(r.Value)
	if r.Field == "tags" { // метка #книга — и #книга/роман; решётка не важна
		want = strings.TrimPrefix(want, "#")
		return slices.ContainsFunc(v, func(s string) bool { return inside(strings.TrimPrefix(fold(s), "#"), want) })
	}
	if len(v) > 1 {
		return slices.ContainsFunc(v, func(s string) bool { return fold(s) == want })
	}
	return len(v) == 1 && strings.Contains(fold(v[0]), want)
}

// Note — заметка, какой её видит правило: путь от корня и свойства.
type Note struct {
	Path  string
	Props Props
}

func (n Note) folder() string {
	if d := path.Dir(n.Path); d != "." {
		return d
	}
	return ""
}

func (n Note) name() string {
	return strings.TrimSuffix(path.Base(n.Path), path.Ext(n.Path))
}

func (n Note) field(f string) Value {
	switch f {
	case FileName:
		return Value{n.name()}
	case FileFolder:
		return Value{n.folder()}
	case FileExt:
		return Value{strings.TrimPrefix(path.Ext(n.Path), ".")}
	}
	v, _ := n.Props.Get(f)
	return v
}
