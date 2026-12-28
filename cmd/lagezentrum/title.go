package main

import (
	_ "embed"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"mos/internal/database"
	"mos/internal/theme"
)

// Название и факты над текстом заметки и журнала:
//
//	Имя файла (вдвое крупнее текста)
//
//	Папка / Папка          changed today 18:02    words 139    out 4    in 3
//	────────────────────────────────────────────────────────────────────────
//	свойство значение      свойство значение
//
// Это не строки файла: место под них оставляет Neovim (title.lua), он же говорит, что
// в какой строке (метка sp, как у заголовков, heads.go), и листает их вместе с
// текстом. Свойства в начале файла и заголовок, который повторяет имя, при этом не
// видны.

//go:embed title.lua
var titleLua string

// TitleScale — во сколько раз название крупнее текста.
const TitleScale = 2.0

// titleMark + метка строки (title.lua) — sp её первой клетки.
const (
	titleMark  = headMark + 0x20
	titleBlank = 0
	titleFacts = 1
	titleRule  = 2
	titleProps = 3
	titleName  = 16 // + номер строки названия
	titleCodes = 32
)

// titleRow — метка строки r: что в ней; ok — это строка над текстом.
func (s *screen) titleRow(r int) (code int, ok bool) {
	if r < 0 || r >= len(s.cells) || len(s.cells[r]) == 0 {
		return 0, false
	}
	code = s.attrs[s.cells[r][0].hl].sp - titleMark
	return code, code >= 0 && code < titleCodes
}

// noteName — название: имя файла без окончания (named в title.lua).
func noteName(p string) string {
	if isBericht(p) {
		return safeName(strings.TrimSuffix(filepath.Base(p), filepath.Ext(p)))
	}
	return tabName(p)
}

// noteFacts — что известно о файле.
type noteFacts struct {
	raw   string // свойства, как в файле
	props []fact
	words int // -1 — ещё не сосчитаны
	links *noteWeb

	outline []outlineItem // outline.go; nil — ещё не сосчитано
	rows    outlineCache  // его строки
}

type fact struct{ name, value string }

// nvimTitleMsg — свойства файла path (без ---): файл открыли или их сменили.
type nvimTitleMsg struct{ path, props string }

// nvimWordsMsg — сколько в нём слов.
type nvimWordsMsg struct {
	path  string
	words int
}

// factsOf — факты файла p; ещё не открывали — новые.
func (m model) factsOf(p string) *noteFacts {
	f := m.facts[p]
	if f == nil {
		f = &noteFacts{words: -1}
		m.facts[p] = f
	}
	return f
}

// titleProps — свойства пришли. Не разобрать — пусть их видно текстом.
func (m model) titleProps(msg nvimTitleMsg) (model, tea.Cmd) {
	p := m.relFile(msg.path)
	f := m.factsOf(p)
	f.raw, f.props = msg.props, nil
	if msg.props != "" {
		props := database.ReadProps("---\n" + msg.props + "\n---\n")
		if props.Err() != nil {
			if !isBericht(p) {
				m.ed.lua("lagezentrum_plain(...)", msg.path, msg.props)
			}
			return m, nil
		}
		for _, n := range props.Names() {
			v, ok := props.Get(n)
			if !ok { // вложенное и тому подобное: видно, что оно есть (целиком — по ↑)
				f.props = append(f.props, fact{safeName(n), "…"})
				continue
			}
			if v.Empty() || isBericht(p) && (n == propTime || n == propSep) {
				continue
			}
			f.props = append(f.props, fact{safeName(n), safeName(factValue(v))})
		}
	}
	if f.links == nil {
		return m, m.readWeb(p) // noteweb.go
	}
	return m, nil
}

// factValue — значение свойства словами; даты — как в таблице.
func factValue(v database.Value) string {
	if len(v) == 1 {
		if v[0] == "true" || v[0] == "false" {
			return map[string]string{"true": "yes", "false": "no"}[v[0]]
		}
		if s, ok := dateText(v[0]); ok {
			return s
		}
	}
	return v.String()
}

// titleWords — слова сосчитаны. Ссылки перечитаются, когда правка ляжет на диск
// (readWebs).
func (m model) titleWords(msg nvimWordsMsg) model {
	m.factsOf(m.relFile(msg.path)).words = msg.words
	return m
}

// factTime — когда меняли: сегодня и вчера — словом.
func factTime(t, now time.Time) string {
	day := func(t time.Time) time.Time { return time.Date(t.Year(), t.Month(), t.Day(), 12, 0, 0, 0, time.Local) }
	t = t.Local()
	switch n := int(day(now).Sub(day(t)).Hours()+1) / 24; {
	case n == 0:
		return "today " + t.Format("15:04")
	case n == 1:
		return "yesterday " + t.Format("15:04")
	case t.Year() == now.Year():
		return t.Format("02-01 15:04")
	}
	return t.Format("02-01-2006")
}

// drawTitle — название и факты файла p на своих местах среди строк rows колонки l.
func (m model) drawTitle(st theme.Styles, l layout, p string, rows []string) {
	s := m.scr.part(l)
	var chars []headChar
	var lines [][2]int
	big := false
	for r := range rows {
		code, ok := s.titleRow(r)
		if !ok {
			continue
		}
		text := ""
		switch {
		case code >= titleName:
			if chars == nil {
				chars = headChars(noteName(p))
				big = m.bigHeads()
				lines = wrapHead(chars, l.textW)
				if big {
					lines = wrapHead(chars, int(float64(l.textW)/TitleScale))
				}
			}
			i, low := code-titleName, 0
			if big {
				i, low = i/2, i%2
			}
			if i >= len(lines) {
				break
			}
			part := chars[lines[i][0]:lines[i][1]]
			if id, ready := m.headPic(TitleScale, part); big && ready {
				text = theme.PlaceholderRow(id, low, headCols(part, TitleScale))
			} else if !big || low == 1 {
				text = lipgloss.NewStyle().Foreground(st.Title).Bold(true).Render(headText2(part))
			}
		case code == titleFacts:
			text = m.factLine(st, p, l.textW)
		case code == titleRule:
			text = lipgloss.NewStyle().Foreground(st.Rule).Render(strings.Repeat("─", l.textW))
		case code == titleProps:
			text = propLine(st, m.factsOf(p).props, l.textW)
		}
		rows[r] = pad(text, l.textW)
	}
}

// headText2 — знаки строкой.
func headText2(chars []headChar) string {
	var b strings.Builder
	for _, c := range chars {
		b.WriteString(c.text)
	}
	return b.String()
}

// factLine — слева папка, справа факты; тесно — факты убираются с конца, потом
// укорачивается папка.
func (m model) factLine(st theme.Styles, p string, w int) string {
	f := m.factsOf(p)
	count := func(n int) string {
		if n < 0 {
			return "–"
		}
		return fmt.Sprint(n)
	}
	changed, out, in := "–", -1, -1
	if f.links != nil {
		out, in = f.links.out, f.links.in
		if !f.links.changed.IsZero() {
			changed = factTime(f.links.changed, time.Now())
		}
	}
	list := []fact{{"changed:", changed}, {"words:", count(f.words)}, {"out:", count(out)}, {"in:", count(in)}}
	dir := ""
	if d := path.Dir(filepath.ToSlash(p)); d != "." {
		dir = safeName(strings.ReplaceAll(strings.TrimPrefix(d, MarkerDir+"/"), "/", " / "))
	}
	dirW := ansi.StringWidth(dir)
	for len(list) > 0 && factsW(list, FactGap)+btoi(dir != "")*(min(dirW, FactDirMin)+FactGap) > w {
		list = list[:len(list)-1]
	}
	right := facts(st, list, FactGap)
	rw := lipgloss.Width(right)
	dir = ansi.Truncate(dir, max(w-rw-btoi(rw > 0)*FactGap, 0), "…")
	return st.Row.Render(dir) + spaces(w-ansi.StringWidth(dir)-rw) + right
}

// Между фактами — FactGap клеток. Папке в тесноте остаётся не меньше FactDirMin.
const (
	FactGap    = 4
	FactDirMin = 12
)

func factsW(list []fact, gap int) int {
	n := -gap
	for _, f := range list {
		n += gap + ansi.StringWidth(f.name) + 1 + ansi.StringWidth(f.value)
	}
	return max(n, 0)
}

// facts — «имя значение» подряд, через gap клеток.
func facts(st theme.Styles, list []fact, gap int) string {
	var b strings.Builder
	for i, f := range list {
		if i > 0 {
			b.WriteString(spaces(gap))
		}
		b.WriteString(st.Header.Render(f.name+" ") + st.Row.Render(f.value))
	}
	return b.String()
}

// propLine — свойства строкой шириной w: сколько влезло, последнее — у правого края,
// если до него недалеко.
func propLine(st theme.Styles, list []fact, w int) string {
	for i, f := range list { // одно длинное не прячет остальные
		if n := w * 3 / 5; ansi.StringWidth(f.value) > n {
			list = append([]fact(nil), list...)
			list[i].value = ansi.Truncate(f.value, n, "…")
		}
	}
	for len(list) > 1 && factsW(list, FactGap-1) > w {
		list = list[:len(list)-1]
	}
	free := w - factsW(list, 0)
	if n := len(list) - 1; n < 2 || free/n > 2*FactGap {
		return ansi.Truncate(facts(st, list, FactGap), w, "…")
	}
	var b strings.Builder
	for i := range list { // зазоры поровну
		if i > 0 {
			gap := free / (len(list) - i)
			free -= gap
			b.WriteString(spaces(gap))
		}
		b.WriteString(facts(st, list[i:i+1], 0))
	}
	return b.String()
}

// noteChanged — когда файл p меняли.
func noteChanged(base, p string) time.Time {
	st, err := os.Lstat(filepath.Join(base, p))
	if err != nil {
		return time.Time{}
	}
	return st.ModTime()
}

var markRe = regexp.MustCompile("\\*\\*|__|==|~~|`|\\*")

// plainText — текст Markdown без его знаков: раздел в нижней линии.
func plainText(s string) string {
	s = wikiRe.ReplaceAllStringFunc(s, func(l string) string {
		l = l[2 : len(l)-2]
		if _, label, ok := strings.Cut(l, "|"); ok {
			return label
		}
		if name, _ := cutLink(l); name != "" {
			return name
		}
		return strings.TrimLeft(l, "#")
	})
	return strings.Join(strings.Fields(markRe.ReplaceAllString(s, "")), " ")
}
