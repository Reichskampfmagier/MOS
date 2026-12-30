package database

import (
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"time"
)

// FilePrefix — поля правила, которые говорят о файле, а не о свойствах.
const FilePrefix = "file."

const (
	FileName    = FilePrefix + "name"   // имя без окончания
	FileFolder  = FilePrefix + "folder" // папка от корня, "" — корень
	FileCreated = FilePrefix + "created"
	FileChanged = FilePrefix + "changed"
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

// Rule — либо одна проверка (Field, Op, Value), либо группа (Group, Rules).
// Недописанное — проверка без поля или значения, группа без годных проверок —
// хранится, но не действует: его как раз набирают.
type Rule struct {
	Group Group  `json:"group,omitempty"`
	Rules []Rule `json:"rules,omitempty"`

	Field string `json:"field,omitempty"`
	Op    Op     `json:"op,omitempty"`
	Value string `json:"value,omitempty"`
}

// Group — как соединены проверки группы.
type Group string

const (
	All  Group = "all"  // все сразу
	Any  Group = "any"  // хотя бы одна
	None Group = "none" // ни одной
)

// Ops — проверки, у которых есть смысл для поля вида k, в порядке меню.
func Ops(field string, k Kind) []Op {
	if field == FileFolder {
		return []Op{In, Is, Not}
	}
	switch k {
	case Number:
		return []Op{Is, Not, More, AtLeast, Less, AtMost, Empty, Filled}
	case Date:
		return []Op{Is, More, AtLeast, Less, AtMost, Empty, Filled}
	case Check:
		return []Op{Is}
	case Totp:
		return []Op{Empty, Filled}
	case Choice:
		return []Op{Is, Not, Empty, Filled}
	case Multi:
		return []Op{Contains, Lacks, Empty, Filled}
	}
	return []Op{Is, Not, Contains, Lacks, Empty, Filled}
}

// Active — действует ли правило: дописано ли оно.
func (r Rule) Active() bool {
	if r.Group != "" {
		return slices.ContainsFunc(r.Rules, Rule.Active)
	}
	return r.Field != "" && r.Op != "" && (r.Value != "" || r.Op == Empty || r.Op == Filled)
}

func checkRules(list []Rule) error {
	for _, r := range list {
		if err := r.check(); err != nil {
			return err
		}
	}
	return nil
}

// check — правило понятно; недописанное — не ошибка.
func (r Rule) check() error {
	switch r.Group {
	case All, Any, None:
		if r.Field != "" || r.Op != "" || r.Value != "" {
			return errors.New("rule: both a group and a check")
		}
		return checkRules(r.Rules)
	case "":
	default:
		return fmt.Errorf("rule: unknown group %q", r.Group)
	}
	if len(r.Rules) > 0 {
		return errors.New("rule: rules without a group")
	}
	if strings.HasPrefix(r.Field, FilePrefix) && r.Field != FileName && !slices.Contains(fileFields, r.Field) {
		return fmt.Errorf("rule: unknown field %q", r.Field)
	}
	switch r.Op {
	case "", Is, Not, Contains, Lacks, Less, AtMost, More, AtLeast, Empty, Filled:
	case In:
		if r.Field != FileFolder {
			return fmt.Errorf("rule: %q is for %s only", In, FileFolder)
		}
	default:
		return fmt.Errorf("rule: unknown check %q", r.Op)
	}
	return nil
}

func cloneRules(list []Rule) []Rule {
	out := slices.Clone(list)
	for i := range out {
		out[i].Rules = cloneRules(out[i].Rules)
	}
	return out
}

// followRules — папки в правилах переехали.
func followRules(list []Rule, moved func(string) string) bool {
	changed := false
	for i := range list {
		r := &list[i]
		changed = followRules(r.Rules, moved) || changed
		if r.Field == FileFolder && r.Value != "" {
			if to := moved(r.Value); to != r.Value {
				r.Value, changed = to, true
			}
		}
	}
	return changed
}

// renameRules — поле сменило имя; to == "" — поля больше нет, проверки по нему
// уходят.
func renameRules(list []Rule, from, to string) []Rule {
	out := list[:0:0]
	for _, r := range list {
		r.Rules = renameRules(r.Rules, from, to)
		if r.Group == "" && r.Field == from {
			if to == "" {
				continue
			}
			r.Field = to
		}
		out = append(out, r)
	}
	return out
}

// presets — проверки «равно», которые обязаны выполняться: у новой строки эти
// значения заполняются сами.
func presets(list []Rule) []Rule {
	var out []Rule
	for _, r := range list {
		switch {
		case r.Group == All || r.Group == Any && len(r.Rules) == 1:
			out = append(out, presets(r.Rules)...)
		case r.Group == "" && r.Active() && (r.Op == Is || r.Op == Contains) && !strings.HasPrefix(r.Field, FilePrefix):
			out = append(out, r)
		}
	}
	return out
}

// lookup — строка, какой её видят правила: значение поля и его вид.
type lookup struct {
	get  func(field string) Value
	kind func(field string) Kind
}

// match — выполняются все правила списка.
func match(list []Rule, l lookup) bool {
	return !slices.ContainsFunc(list, func(r Rule) bool { return r.Active() && !r.match(l) })
}

func (r Rule) match(l lookup) bool {
	yes := func(x Rule) bool { return x.Active() && x.match(l) }
	switch r.Group {
	case All:
		return match(r.Rules, l)
	case Any:
		return slices.ContainsFunc(r.Rules, yes)
	case None:
		return !slices.ContainsFunc(r.Rules, yes)
	}
	v := l.get(r.Field)
	switch r.Op {
	case Empty:
		return v.Empty()
	case Filled:
		return !v.Empty()
	case In:
		return !v.Empty() && (r.Value == Root || inside(v[0], r.Value))
	case Is:
		return r.is(v)
	case Not:
		return !r.is(v)
	case Contains:
		return r.contains(v, l.kind(r.Field) == Multi)
	case Lacks:
		return !r.contains(v, l.kind(r.Field) == Multi)
	}
	if len(v) != 1 || v.Empty() { // сравнивать нечего
		return false
	}
	v = r.day(v)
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

// day — правило называет день, а у значения есть и время: сравнивать только
// дни.
func (r Rule) day(v Value) Value {
	want, ok := ParseDate(r.Value)
	d, ok2 := ParseDate(v[0])
	if !ok || !ok2 || want.Time || !d.Time {
		return v
	}
	d.Time = false
	return Value{d.String()}
}

// is — значение ровно такое, без учёта регистра; числа — по величине (8 и 8.0).
func (r Rule) is(v Value) bool {
	if v.Empty() {
		return r.Value == "false" // галочка, которую не ставили
	}
	if len(v) != 1 {
		return false
	}
	v = r.day(v)
	x, ok := number(v[0])
	y, ok2 := number(r.Value)
	return ok && ok2 && x == y || fold(v[0]) == fold(r.Value)
}

// contains — у текста — часть, у списка — один из него целиком.
func (r Rule) contains(v Value, list bool) bool {
	want := fold(r.Value)
	if r.Field == "tags" { // метка #книга — и #книга/роман; решётка не важна
		want = strings.TrimPrefix(want, "#")
		return slices.ContainsFunc(v, func(s string) bool { return inside(strings.TrimPrefix(fold(s), "#"), want) })
	}
	if list || len(v) > 1 {
		return slices.ContainsFunc(v, func(s string) bool { return fold(s) == want })
	}
	return len(v) == 1 && strings.Contains(fold(v[0]), want)
}

// Note — заметка: путь от корня, свойства, когда создана и изменена.
type Note struct {
	Path             string
	Props            Props
	Created, Changed time.Time
}

func (n Note) isNote() bool { return IsNote(n.Path) }

func (n Note) folder() string {
	if d := path.Dir(n.Path); d != "." {
		return d
	}
	return Root
}

func (n Note) name() string {
	return strings.TrimSuffix(path.Base(n.Path), path.Ext(n.Path))
}

func (n Note) field(f string) Value {
	at := func(t time.Time) Value {
		if t.IsZero() {
			return nil
		}
		return Value{Day{t.Year(), t.Month(), t.Day(), true, t.Hour(), t.Minute()}.String()}
	}
	switch f {
	case FileName:
		return Value{n.name()}
	case FileFolder:
		return Value{n.folder()}
	case FileCreated:
		return at(n.Created)
	case FileChanged:
		return at(n.Changed)
	}
	v, _ := n.Props.Get(f)
	return v
}
