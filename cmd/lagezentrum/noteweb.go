package main

import (
	"os"
	"path/filepath"
	"slices"
	"time"

	tea "charm.land/bubbletea/v2"
)

// Связи одной заметки: на сколько файлов ссылается она («out» над текстом, title.go) и
// сколько заметок — на неё («in»). Читается в фоне, из общего списка ссылок
// (linkfollow.go).

// noteWeb — связи заметки. Прочитанное не меняется: новое приходит целиком.
type noteWeb struct {
	changed time.Time // когда меняли её файл
	created time.Time // и когда он появился
	out, in int

	near  []nearFile // сами файлы, по алфавиту (neargraph.go)
	edges [][2]int   // и связи между ними
}

// webMsg — связи файла p прочитаны.
type webMsg struct {
	base, path string
	web        *noteWeb
}

// readWeb — прочитать связи файла p; список файлов базы ещё не прочитан — ничего.
func (m model) readWeb(p string) tea.Cmd {
	if m.files == nil || p == "" || !m.open {
		return nil
	}
	base, files := m.base, m.files
	return func() tea.Msg {
		var e entry
		statEntry(filepath.Join(base, p), &e)
		web := &noteWeb{changed: e.mtime, created: e.btime}
		mine, _ := os.ReadFile(filepath.Join(base, p)) // не прочёлся — ссылок нет
		out := map[string]bool{}
		for _, n := range linksOf(p, string(mine)) {
			if to := files.find(n, p); to != "" && to != p {
				out[to] = true
			}
		}
		web.out = len(out)
		links := map[string][]string{}
		for q, names := range noteLinks.load(base, files.linking()) {
			for _, n := range names {
				if to := files.find(n, q); to != "" && to != q && !slices.Contains(links[q], to) {
					links[q] = append(links[q], to)
				}
			}
		}
		web.near, web.edges = nearOf(p, out, links)
		for _, x := range web.near {
			web.in += btoi(x.in)
		}
		return webMsg{base, p, web}
	}
}

// webRead — связи пришли.
func (m model) webRead(msg webMsg) model {
	if m.open && msg.base == m.base {
		m.factsOf(msg.path).links = msg.web
	}
	return m
}

// readWebs — перечитать связи открытых файлов: база изменилась.
func (m model) readWebs() tea.Cmd {
	var cmds []tea.Cmd
	for k := range 1 + btoi(m.split) {
		p := m.doc()
		if m.split {
			p = m.halfFile(k)
		}
		if m.facts[p] != nil {
			cmds = append(cmds, m.readWeb(p))
		}
	}
	return tea.Batch(cmds...)
}

// noteChanged — когда файл p меняли.
func noteChanged(base, p string) time.Time {
	st, err := os.Lstat(filepath.Join(base, p))
	if err != nil {
		return time.Time{}
	}
	return st.ModTime()
}
