package database

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Свойства заметки — блок YAML в начале файла, как в Obsidian:
//
//	---
//	статус: читаю
//	оценка: 8
//	жанр:
//	  - роман
//	---
//
// Понимается то, что умеет и Obsidian: значение или список значений. Всё
// сложнее (вложенное, многострочное) читается как «есть, но не понято», и такие
// свойства никогда не переписываются. При правке меняются только строки
// нужного свойства: остальной текст остаётся байт в байт.

// Props — свойства заметки по порядку.
type Props struct {
	list []prop
	err  error // блок есть, но он не разобран
}

type prop struct {
	name     string
	value    Value
	opaque   bool   // значение не понято
	list     bool   // записано списком, пусть и из одного
	comment  string // « # …» после значения
	from, to int    // строки блока [from, to)
}

var (
	errOpaque = errors.New("property is too complex to edit")
	errBlock  = errors.New("properties are not valid")
	errTaken  = errors.New("property already exists")
)

// Get — свойство name; ok — оно есть и понято.
func (p Props) Get(name string) (v Value, ok bool) {
	if i := p.index(name); i >= 0 && !p.list[i].opaque {
		return p.list[i].value, true
	}
	return nil, false
}

// IsList — значение name записано списком.
func (p Props) IsList(name string) bool {
	i := p.index(name)
	return i >= 0 && !p.list[i].opaque && p.list[i].list
}

// With — те же свойства, но у name — значение v: каким станет SetProp, пока он
// ещё не записан.
func (p Props) With(name string, v Value) Props {
	p.list = slices.Clone(p.list)
	if i := p.index(name); i >= 0 {
		p.list[i].value, p.list[i].opaque = v, false
	} else {
		p.list = append(p.list, prop{name: name, value: v})
	}
	return p
}

// Has — свойство name есть, понято оно или нет.
func (p Props) Has(name string) bool { return p.index(name) >= 0 }

// Rename — те же свойства, но from зовётся to ("" — его больше нет): какими они
// станут после RenameProp и RemoveProp.
func (p Props) Rename(from, to string) Props {
	i := p.index(from)
	if i < 0 || p.index(to) >= 0 {
		return p
	}
	p.list = slices.Clone(p.list)
	if to != "" {
		p.list[i].name = to
	} else if !p.list[i].opaque { // непонятое не удаляется
		p.list = slices.Delete(p.list, i, i+1)
	}
	return p
}

// Names — имена свойств по порядку.
func (p Props) Names() []string {
	var out []string
	for _, x := range p.list {
		out = append(out, x.name)
	}
	return out
}

// Err — почему свойства не прочитаны.
func (p Props) Err() error { return p.err }

func (p Props) index(name string) int {
	return slices.IndexFunc(p.list, func(x prop) bool { return x.name == name })
}

// ReadProps — свойства заметки с текстом text. Нет блока — пусто.
func ReadProps(text string) Props {
	lines, _, ok := block(text)
	if !ok {
		return Props{}
	}
	return parse(lines)
}

// block — строки блока свойств (без ---, с переводами строк) и где он начинается
// и кончается в тексте.
func block(text string) (lines []string, at [2]int, ok bool) {
	text0 := strings.TrimPrefix(text, "\ufeff")
	pos := len(text) - len(text0)
	first, rest, found := strings.Cut(text0, "\n")
	if !found || strings.TrimRight(first, " \t\r") != "---" {
		return nil, at, false
	}
	pos += len(first) + 1
	at[0], at[1] = pos, pos
	for rest != "" {
		l := rest
		if i := strings.IndexByte(rest, '\n'); i >= 0 {
			l = rest[:i+1]
		}
		if s := strings.TrimRight(l, " \t\r\n"); s == "---" || s == "..." {
			return lines, at, true
		}
		lines = append(lines, l)
		at[1] += len(l)
		rest = rest[len(l):]
	}
	return nil, at, false // не закрыт — это просто черта в тексте
}

func parse(lines []string) Props {
	var p Props
	for i := 0; i < len(lines); {
		l := strings.TrimRight(lines[i], " \t\r\n")
		if l == "" || l[0] == '#' {
			i++
			continue
		}
		name, rest, ok := splitKey(l)
		if !ok || l[0] == ' ' || l[0] == '\t' || p.index(name) >= 0 {
			return Props{err: errBlock}
		}
		x := prop{name: name, from: i, to: i + 1}
		for j := i + 1; j < len(lines); j++ { // строки, что относятся к этому свойству
			s := strings.TrimRight(lines[j], " \t\r\n")
			if s == "" {
				continue // пустая — его, только если дальше есть продолжение
			}
			if s[0] != ' ' && s[0] != '\t' && s != "-" && !strings.HasPrefix(s, "- ") {
				break
			}
			x.to = j + 1
		}
		if slices.ContainsFunc(append([]string{rest}, lines[i+1:x.to]...), unclosed) {
			return Props{err: errBlock}
		}
		if strings.Contains(strings.TrimRight(strings.Join(lines[i:x.to], ""), " \t\r\n"), "\t") {
			x.opaque = true // табуляцию YAML то допускает, то нет
		} else {
			x.read(rest, lines[i+1:x.to])
		}
		p.list = append(p.list, x)
		i = x.to
	}
	return p
}

// unclosed — в строке значения открыта кавычка или скобка, а закрыта дальше:
// где кончится такое значение, неясно.
func unclosed(s string) bool {
	s = strings.TrimSpace(s)
	if item, ok := strings.CutPrefix(s, "- "); ok {
		s = strings.TrimSpace(item)
	}
	if s == "" {
		return false
	}
	end, ok := map[byte]string{'[': "]", '{': "}", '"': `"`, '\'': "'"}[s[0]]
	if !ok {
		return false
	}
	_, _, good := inline(s)
	return !good && (len(s) == 1 || !strings.HasSuffix(s, end))
}

// splitKey — «имя: остальное».
func splitKey(l string) (name, rest string, ok bool) {
	if l[0] == '"' || l[0] == '\'' {
		s, n, good := quoted(l)
		after := strings.TrimLeft(l[min(n, len(l)):], " ")
		if !good || s == "" || !strings.HasPrefix(after, ":") || len(after) > 1 && after[1] != ' ' && after[1] != '\t' {
			return "", "", false
		}
		return s, after[1:], true
	}
	i := strings.Index(l, ": ")
	if j := strings.Index(l, ":\t"); j >= 0 && (i < 0 || j < i) {
		i = j
	}
	if i < 0 {
		if !strings.HasSuffix(l, ":") {
			return "", "", false
		}
		i = len(l) - 1
	}
	name = strings.TrimRight(l[:i], " \t")
	if !plainStart(name) || strings.Contains(name, " #") {
		return "", "", false
	}
	return name, l[i+1:], true
}

// read — значение: остаток строки с именем и строки под ней.
func (x *prop) read(rest string, more []string) {
	rest = strings.TrimLeft(rest, " \t")
	value, n, ok := inline(rest)
	if !ok {
		x.opaque = true
		return
	}
	x.value, x.comment = value, strings.TrimRight(rest[n:], " \t")
	x.list = strings.HasPrefix(rest, "[")
	if len(more) == 0 {
		return
	}
	if strings.TrimSpace(rest[:n]) != "" || x.comment != "" { // значение и ещё что-то под ним
		x.opaque = true
		return
	}
	indent := -1
	x.value, x.list = Value{}, true
	for _, l := range more {
		l = strings.TrimRight(l, " \t\r\n")
		s := strings.TrimLeft(l, " ")
		item, isItem := strings.CutPrefix(s, "- ")
		if indent < 0 {
			indent = len(l) - len(s)
		}
		if !isItem || len(l)-len(s) != indent {
			x.opaque, x.value = true, nil
			return
		}
		item = strings.TrimLeft(item, " ")
		v, n, ok := scalar(item, false)
		if !ok || strings.TrimSpace(item[n:]) != "" { // комментарий в списке не потерять
			x.opaque, x.value = true, nil
			return
		}
		if v != nil {
			x.value = append(x.value, *v)
		}
	}
}

// inline — значение в строке с именем: одно или [а, б]. n — где оно кончилось:
// дальше только комментарий.
func inline(s string) (v Value, n int, ok bool) {
	if !strings.HasPrefix(s, "[") {
		one, n, ok := scalar(s, false)
		if one != nil {
			v = Value{*one}
		}
		return v, n, ok
	}
	v = Value{}
	i := 1
	space := func() {
		for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
			i++
		}
	}
	for space(); i < len(s) && s[i] != ']'; space() {
		one, n, ok := scalar(s[i:], true)
		if !ok || one == nil {
			return nil, 0, false
		}
		v = append(v, *one)
		i += n
		space()
		if i < len(s) && s[i] == ',' {
			i++
		} else if i >= len(s) || s[i] != ']' {
			return nil, 0, false
		}
	}
	if i >= len(s) || !endsValue(s[i+1:]) {
		return nil, 0, false
	}
	return v, i + 1, true
}

// endsValue — после значения только пробелы и комментарий.
func endsValue(s string) bool {
	t := strings.TrimLeft(s, " \t")
	return t == "" || t[0] == '#' && t != s
}

// scalar — одно значение в начале s; nil — пусто (null). flow — внутри [ ].
func scalar(s string, flow bool) (v *string, n int, ok bool) {
	if s == "" || s[0] == '#' {
		return nil, 0, true
	}
	if s[0] == '"' || s[0] == '\'' {
		q, n, ok := quoted(s)
		if !ok || !flow && !endsValue(s[n:]) {
			return nil, 0, false
		}
		return &q, n, true
	}
	end := len(s)
	if i := strings.Index(s, " #"); i >= 0 {
		end = i
	}
	if i := strings.Index(s, "\t#"); i >= 0 && i < end {
		end = i
	}
	if flow {
		if i := strings.IndexAny(s[:end], ",[]{}"); i >= 0 {
			end = i
		}
	}
	t := strings.TrimRight(s[:end], " \t")
	if !plainStart(t) || strings.Contains(t, ": ") || strings.Contains(t, ":\t") || strings.HasSuffix(t, ":") {
		return nil, 0, false
	}
	if flow && (t[0] == '?' || t[0] == ':' || strings.HasSuffix(t, "?")) {
		return nil, 0, false // внутри [ ] разные разборщики понимают это по-разному
	}
	if isNull(t) {
		return nil, len(t), true
	}
	return &t, len(t), true
}

func isNull(s string) bool { return s == "~" || s == "null" || s == "Null" || s == "NULL" }

// plainStart — s может быть значением без кавычек.
func plainStart(s string) bool {
	if s == "" || strings.ContainsRune("[]{},#&*!|>'\"%@`", rune(s[0])) {
		return false
	}
	return !strings.ContainsRune("-?:", rune(s[0])) || len(s) > 1 && s[1] != ' ' && s[1] != '\t'
}

// quoted — строка в кавычках в начале s; n — сколько байт она заняла.
func quoted(s string) (out string, n int, ok bool) {
	var b strings.Builder
	if s[0] == '\'' {
		for i := 1; i < len(s); i++ {
			if s[i] != '\'' {
				b.WriteByte(s[i])
			} else if i+1 < len(s) && s[i+1] == '\'' {
				b.WriteByte('\'')
				i++
			} else {
				return b.String(), i + 1, true
			}
		}
		return "", 0, false
	}
	for i := 1; i < len(s); i++ {
		switch s[i] {
		case '"':
			return b.String(), i + 1, true
		case '\\':
			i++
			if i >= len(s) {
				return "", 0, false
			}
			switch c := s[i]; c {
			case '"', '\\', '/':
				b.WriteByte(c)
			case 'n':
				b.WriteByte('\n')
			case 't':
				b.WriteByte('\t')
			case 'r':
				b.WriteByte('\r')
			case 'x', 'u':
				size := map[byte]int{'x': 2, 'u': 4}[c]
				if i+size >= len(s) {
					return "", 0, false
				}
				r, err := strconv.ParseUint(s[i+1:i+1+size], 16, 32)
				if err != nil || !utf8.ValidRune(rune(r)) {
					return "", 0, false
				}
				b.WriteRune(rune(r))
				i += size
			default:
				return "", 0, false
			}
		default:
			b.WriteByte(s[i])
		}
	}
	return "", 0, false
}

// SetProp — текст заметки, где свойство name вида kind равно v; пустое v — имя
// остаётся, значения нет. Блока нет — появляется. Непонятое не
// переписывается: ошибка, текст прежний.
func SetProp(text, name string, kind Kind, v Value) (string, error) {
	if err := checkName(name); err != nil {
		return text, err
	}
	if slices.ContainsFunc(v, func(s string) bool { return !utf8.ValidString(s) }) {
		return text, errors.New("broken text")
	}
	if !kind.Fits(v) {
		return text, fmt.Errorf("%q is not a %s", v, kind)
	}
	return edit(text, name, func(p Props, i int, nl string) (string, error) {
		s := writeText(name) + ":"
		switch {
		case v.Empty():
		case kind == Multi:
			for _, x := range v {
				s += nl + "  - " + writeText(x)
			}
		case kind == Text || kind == Choice:
			s += " " + writeText(v[0])
		default: // число, дата, true — без кавычек
			s += " " + v[0]
		}
		if i >= 0 && p.list[i].comment != "" {
			if !v.Empty() && kind == Multi {
				return "", errOpaque // комментарию нет места
			}
			s += " " + strings.TrimLeft(p.list[i].comment, " \t")
		}
		return s + nl, nil
	})
}

// KindFor — вид, под которым значение v записывается как есть: k, а если оно
// ему не подходит — текст или список.
func (k Kind) KindFor(v Value) Kind {
	switch {
	case k.Fits(v):
		return k
	case len(v) > 1:
		return Multi
	}
	return Text
}

// RenameProp — текст заметки, где свойство from зовётся to. Значение, даже
// непонятое, остаётся байт в байт. Свойства нет — текст прежний.
func RenameProp(text, from, to string) (string, error) {
	lines, at, _ := block(text)
	p := parse(lines)
	i := p.index(from)
	switch {
	case p.err != nil:
		return text, p.err
	case i < 0 || from == to:
		return text, nil
	case p.index(to) >= 0:
		return text, errTaken
	}
	x := p.list[i]
	l := lines[x.from]
	cut := strings.TrimRight(l, " \t\r\n")
	_, rest, _ := splitKey(cut)
	start := at[0] + len(strings.Join(lines[:x.from], ""))
	out := text[:start] + writeText(to) + ":" + rest + l[len(cut):] + text[start+len(l):]
	q := ReadProps(out)
	if q.err != nil {
		return text, q.err
	}
	want := p.Rename(from, to)
	if !slices.EqualFunc(want.list, q.list, func(a, b prop) bool {
		return a.name == b.name && a.opaque == b.opaque && slices.Equal(a.value, b.value)
	}) {
		return text, errBlock
	}
	return out, nil
}

// RemoveProp — текст заметки без свойства name.
func RemoveProp(text, name string) (string, error) {
	return edit(text, name, func(Props, int, string) (string, error) { return "", nil })
}

// edit — заменить строки свойства name тем, что вернёт write. Результат
// перечитывается: остальные свойства обязаны остаться какими были.
func edit(text, name string, write func(p Props, i int, nl string) (string, error)) (string, error) {
	nl := "\n"
	if i := strings.IndexByte(text, '\n'); i > 0 && text[i-1] == '\r' {
		nl = "\r\n"
	}
	lines, at, ok := block(text)
	p := parse(lines)
	if p.err != nil {
		return text, p.err
	}
	i := p.index(name)
	if i >= 0 && p.list[i].opaque {
		return text, errOpaque
	}
	s, err := write(p, i, nl)
	if err != nil || s == "" && i < 0 {
		return text, err
	}
	var out string
	switch {
	case !ok:
		bom := text[:len(text)-len(strings.TrimPrefix(text, "\ufeff"))]
		out = bom + "---" + nl + s + "---" + nl + text[len(bom):]
	case i < 0:
		out = text[:at[1]] + s + text[at[1]:]
	default:
		from := at[0] + len(strings.Join(lines[:p.list[i].from], ""))
		to := at[0] + len(strings.Join(lines[:p.list[i].to], ""))
		out = text[:from] + s + text[to:]
	}
	q := ReadProps(out)
	if q.err != nil {
		return text, q.err
	}
	keep := func(p Props) []prop {
		var list []prop
		for _, x := range p.list {
			if x.name != name {
				list = append(list, x)
			}
		}
		return list
	}
	if !slices.EqualFunc(keep(p), keep(q), func(a, b prop) bool {
		return a.name == b.name && a.opaque == b.opaque && slices.Equal(a.value, b.value)
	}) {
		return text, errBlock
	}
	return out, nil
}

// writeText — текст для YAML: без кавычек, только если его и любой другой
// разборщик прочитает как тот же самый текст.
func writeText(s string) string {
	plain := s != "" && s == strings.TrimSpace(s)
	for i, r := range s {
		if !unicode.IsLetter(r) && (i == 0 || !unicode.IsDigit(r) && !strings.ContainsRune(" _-./()+", r)) {
			plain = false
		}
	}
	switch strings.ToLower(s) {
	case "true", "false", "yes", "no", "on", "off", "y", "n", "null":
		plain = false
	}
	if plain {
		return s
	}
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch {
		case r == '"' || r == '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\t':
			b.WriteString(`\t`)
		case r < ' ' || r >= 0x7f && r < 0xa0 || r == 0x2028 || r == 0x2029 || r == 0xfeff:
			fmt.Fprintf(&b, `\u%04x`, r)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}
