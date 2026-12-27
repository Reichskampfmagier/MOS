package main

import (
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
)

// Граф и дерево: выбрали в графе файл или папку — дерево раскрыто до них, и там курсор.
// Папки, раскрытые так, сворачиваются, когда выбрано другое или ничего; что раскрыл
// человек, остаётся. В базу (saveTree) раскрытое графом не записывается.

// picked — путь выбранного файла или папки; "" — ничего не выбрано.
func (g *graph) picked() string {
	switch {
	case g.at >= 0:
		return g.paths[g.at]
	case g.sector >= 0:
		return g.sectors[g.sector].dir
	}
	return ""
}

// keep — в папке p что-то сделал человек: она и те, где она лежит, теперь раскрыты им.
func (g *graph) keep(p string) {
	g.bent = slices.DeleteFunc(g.bent, func(d string) bool { return under(p, d) })
}

// graphReveal — показать в дереве то, что выбрано в графе.
func (m model) graphReveal() (model, tea.Cmd) {
	t, g := &m.tree, m.graph
	if t.kids == nil || t.arch() { // в архиве файлов графа нет
		return m, nil
	}
	p := g.picked()
	var want []string // папки на пути к нему
	for d := parentOf(p); d != ""; d = parentOf(d) {
		if !strings.HasSuffix(d, LayersExt) { // слои видны под своей заметкой
			want = append(want, d)
		}
	}
	g.bent = slices.DeleteFunc(g.bent, func(d string) bool {
		if slices.Contains(want, d) {
			return false
		}
		delete(t.open, d)
		return true
	})
	var read []string
	for _, d := range want {
		if !t.open[d] {
			t.open[d] = true
			g.bent = append(g.bent, d)
			read = append(read, d)
		}
	}
	if p != "" {
		t.field, t.create, t.confirm = nil, false, "" // как щелчок по другой строке
		t.cur = p
	}
	t.build()
	t.scroll(m.layout().h)
	m.syncWatch()
	if len(read) == 0 {
		return m, nil
	}
	return m, readTree(m.base, read...)
}

// graphTreeRow — строка дерева с выбранным в графе; -1 — нет.
func (m model) graphTreeRow() int {
	p := m.graph.picked()
	if p == "" || !m.graphOn() {
		return -1
	}
	return slices.IndexFunc(m.tree.rows, func(r treeRow) bool { return r.path == p })
}
