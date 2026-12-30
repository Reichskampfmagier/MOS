package sheet

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"fmt"
	"html"
	"path"
	"regexp"
	"strconv"
	"strings"
)

// Части файла, которые библиотека не ведёт следом за правками: заметки к ячейкам, условия
// цвета, ссылки на ячейки, источники сводных таблиц, заголовки таблиц Excel. На экране их
// нет, но из чужого файла они пропасть или съехать не должны.

// patch — файл data, где часть name заменена на fix(name); nil — она прежняя.
func patch(data []byte, fix func(name string) func([]byte) ([]byte, error)) ([]byte, error) {
	in, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	out := zip.NewWriter(&buf)
	for _, f := range in.File {
		fn := fix(f.Name)
		if fn == nil {
			if err := out.Copy(f); err != nil {
				return nil, err
			}
			continue
		}
		r, err := f.Open()
		if err != nil {
			return nil, err
		}
		var text bytes.Buffer
		_, err = text.ReadFrom(r)
		r.Close()
		if err != nil {
			return nil, err
		}
		now, err := fn(text.Bytes())
		if err != nil {
			return nil, err
		}
		w, err := out.Create(f.Name)
		if err != nil {
			return nil, err
		}
		if _, err := w.Write(now); err != nil {
			return nil, err
		}
	}
	if err := out.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// move — что случилось с адресами. formula — новая формула со страницы home; notes и
// ref — для страницы, где вставляли или удаляли (part), page — другое имя страницы.
type move struct {
	formula func(f, home string) string
	part    string
	name    string
	shift   func(Range) (Range, bool)
	page    func(string) string
}

var (
	linkRe   = regexp.MustCompile(`(<(?:\w+:)?hyperlink\b[^>]*?\blocation=")([^"]*)(")`)
	sourceRe = regexp.MustCompile(`<(?:\w+:)?worksheetSource\b[^>]*>`)
	sheetRe  = regexp.MustCompile(`(\bsheet=")([^"]*)(")`)
	refRe    = regexp.MustCompile(`(\bref=")([^"]*)(")`)
	targetRe = regexp.MustCompile(`\bTarget="([^"]+)"`)
	noteRe   = regexp.MustCompile(`(?s)<(?:\w+:)?(?:comment|threadedComment)\s[^>]*>.*?</(?:\w+:)?(?:comment|threadedComment)>`)
	shapeRe  = regexp.MustCompile(`(?s)<v:shape\s.*?</v:shape>`)
	rowRe    = regexp.MustCompile(`(<x:Row>)\s*(\d+)\s*(</x:Row>)`)
	colRe    = regexp.MustCompile(`(<x:Column>)\s*(\d+)\s*(</x:Column>)`)
	anchorRe = regexp.MustCompile(`(<x:Anchor>)([^<]*)(</x:Anchor>)`)
	columnRe = regexp.MustCompile(`(<(?:\w+:)?tableColumn\b[^>]*?\sname=")([^"]*)(")`)
	pivotSrc = regexp.MustCompile(`^xl/pivotCache/pivotCacheDefinition\d*\.xml$`)
)

// swap — вторая группа re в s — через fn; значения — без экранирования XML.
func swap(re *regexp.Regexp, s string, fn func(string) string) string {
	return re.ReplaceAllStringFunc(s, func(m string) string {
		g := re.FindStringSubmatch(m)
		was := html.UnescapeString(g[2])
		now := fn(was)
		if now == was {
			return m
		}
		return g[1] + escape(now) + g[3]
	})
}

func escape(s string) string {
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

// follow — перенести части файла data вслед за адресами.
func (b *Book) follow(data []byte, m move) ([]byte, error) {
	homes := map[string]string{}
	for _, p := range b.pages {
		homes[p.part] = p.name
	}
	notes := map[string]bool{}
	if m.shift != nil {
		rels := path.Join(path.Dir(m.part), "_rels", path.Base(m.part)+".rels")
		_, err := patch(data, func(name string) func([]byte) ([]byte, error) {
			if name != rels {
				return nil
			}
			return func(text []byte) ([]byte, error) {
				for _, g := range targetRe.FindAllSubmatch(text, -1) {
					to := string(g[1])
					if !strings.HasPrefix(to, "/") {
						to = path.Join(path.Dir(m.part), to)
					}
					notes[strings.TrimPrefix(to, "/")] = true
				}
				return text, nil
			}
		})
		if err != nil {
			return nil, err
		}
	}
	return patch(data, func(name string) func([]byte) ([]byte, error) {
		home, isPage := homes[name]
		switch {
		case isPage:
			return func(text []byte) ([]byte, error) {
				text = rewriteTags(text, "formula", func(f string) string { return m.formula(f, home) })
				return []byte(swap(linkRe, string(text), func(f string) string { return m.formula(f, home) })), nil
			}
		case pivotSrc.MatchString(name):
			return func(text []byte) ([]byte, error) { return []byte(m.source(string(text))), nil }
		case notes[name] && strings.HasSuffix(name, ".vml"):
			return func(text []byte) ([]byte, error) { return []byte(m.shapes(string(text))), nil }
		case notes[name] && strings.Contains(strings.ToLower(name), "comment"):
			return func(text []byte) ([]byte, error) { return []byte(m.notes(string(text))), nil }
		}
		return nil
	})
}

// source — откуда берёт данные сводная таблица.
func (m move) source(s string) string {
	return sourceRe.ReplaceAllStringFunc(s, func(tag string) string {
		if m.page != nil {
			return swap(sheetRe, tag, m.page)
		}
		if g := sheetRe.FindStringSubmatch(tag); g == nil || !strings.EqualFold(html.UnescapeString(g[2]), m.name) {
			return tag
		}
		return swap(refRe, tag, func(ref string) string {
			if r, ok := parseRange(ref); ok {
				if r, ok = m.shift(r); ok {
					return r.A.String() + ":" + r.B.String()
				}
			}
			return ref
		})
	})
}

// notes — тексты заметок; у удалённой ячейки заметка уходит вместе с ней.
func (m move) notes(s string) string {
	return noteRe.ReplaceAllStringFunc(s, func(note string) string {
		head, rest, _ := strings.Cut(note, ">")
		g := refRe.FindStringSubmatch(head)
		if g == nil {
			return note
		}
		c, ok := parseRef(g[2])
		if !ok {
			return note
		}
		to, ok := m.shift(Range{c, c})
		if !ok {
			return ""
		}
		return swap(refRe, head, func(string) string { return to.A.String() }) + ">" + rest
	})
}

// shapes — окошки тех же заметок: ячейка и углы считаются с нуля.
func (m move) shapes(s string) string {
	num := func(re *regexp.Regexp, s string) (int, bool) {
		g := re.FindStringSubmatch(s)
		if g == nil {
			return 0, false
		}
		n, err := strconv.Atoi(g[2])
		return n + 1, err == nil
	}
	return shapeRe.ReplaceAllStringFunc(s, func(shape string) string {
		row, ok1 := num(rowRe, shape)
		col, ok2 := num(colRe, shape)
		if !ok1 || !ok2 {
			return shape // кнопка или рисунок, а не заметка
		}
		c := Ref{col, row}
		to, ok := m.shift(Range{c, c})
		if !ok {
			return ""
		}
		dc, dr := to.A.Col-col, to.A.Row-row
		shape = swap(rowRe, shape, func(string) string { return fmt.Sprint(to.A.Row - 1) })
		shape = swap(colRe, shape, func(string) string { return fmt.Sprint(to.A.Col - 1) })
		return swap(anchorRe, shape, func(s string) string {
			at := strings.Split(s, ",") // столбец, отступ, строка, отступ — двух углов
			if len(at) != 8 {
				return s
			}
			for i, d := range map[int]int{0: dc, 2: dr, 4: dc, 6: dr} {
				if n, err := strconv.Atoi(strings.TrimSpace(at[i])); err == nil {
					at[i] = fmt.Sprint(max(n+d, 0))
				}
			}
			return strings.Join(at, ", ")
		})
	})
}

// tableHeads — у таблицы Excel имя столбца записано ещё раз, отдельно от ячейки:
// разошлись — Excel предлагает «починить» файл. Имя следует за ячейкой; пустой и
// повторный заголовок получает имя, как в Excel.
func (b *Book) tableHeads() error {
	parts := map[string]string{}
	b.f.Pkg.Range(func(k, v any) bool {
		if name := k.(string); strings.HasPrefix(name, "xl/tables/") {
			if text, ok := v.([]byte); ok {
				parts[name] = string(text)
			}
		}
		return true
	})
	if len(parts) == 0 {
		return nil
	}
	for _, p := range b.pages {
		list, err := b.f.GetTables(p.name)
		if err != nil {
			continue // разобрать не вышло — не трогаем
		}
		for _, t := range list {
			area, ok := parseRange(t.Range)
			if !ok || t.ShowHeaderRow != nil && !*t.ShowHeaderRow {
				continue
			}
			for part, text := range parts {
				if !strings.Contains(text, `isplayName="`+escape(t.Name)+`"`) {
					continue
				}
				if len(columnRe.FindAllStringIndex(text, -1)) != area.B.Col-area.A.Col+1 {
					continue
				}
				now, err := b.heads(p, area, text)
				if err != nil {
					return err
				}
				if now != text {
					b.f.Pkg.Store(part, []byte(now))
				}
			}
		}
	}
	return nil
}

func (b *Book) heads(p *page, area Range, text string) (string, error) {
	i, failed := -1, error(nil)
	taken := map[string]bool{}
	now := swap(columnRe, text, func(was string) string {
		i++
		c := Ref{area.A.Col + i, area.A.Row}
		is := b.cell(p, c).Text
		if is == was && !b.isNumber(p, c) || strings.ContainsAny(is, "\r\n") || strings.Contains(was, "_x000") {
			taken[strings.ToLower(was)] = true
			return was
		}
		name := is
		if name == "" {
			name = fmt.Sprintf("Column%d", i+1)
		}
		for n, base := 2, name; taken[strings.ToLower(name)]; n++ {
			name = fmt.Sprint(base, n)
		}
		taken[strings.ToLower(name)] = true
		if err := b.setText(p, c, name); err != nil && failed == nil {
			failed = err
		}
		return name
	})
	return now, failed
}
