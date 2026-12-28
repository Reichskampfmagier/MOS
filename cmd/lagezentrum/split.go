package main

import (
	_ "embed"
	"maps"
	"slices"
)

// Двойная вкладка — два файла рядом. Вкладка по-прежнему называется по
// первому файлу (m.tabs), второй — в m.pairs. Курсор — в одном из них: он
// и есть «открытый файл» (m.file), туда идут клавиши, :e и обычный выбор в
// дереве.
//
//   - Открыть: Ctrl+двойной клик или Ctrl+Enter в дереве — файл встаёт
//     вторым рядом с открытым. Вкладка уже двойная — заменяется второй.
//     Файл открыт в другой вкладке — переезжает: один файл — одно место.
//   - Перейти: Alt+←/→, мышь, клик по имени во вкладке.
//   - Закрыть: Ctrl+W — сначала второй, потом первый вместе с вкладкой; :q —
//     тот, где курсор. Остался один — вкладка снова обычная.
//
// В Neovim это два окна в одной сетке (split.lua); на экране сетка
// разрезается на две колонки с зазорами (layout.go, halves).

//go:embed split.lua
var splitLua string

// half — второй файл двойной вкладки; right — курсор в нём.
type half struct {
	file  string
	right bool
}

// place — куда открыть файл из дерева.
type place int

const (
	inTab    place = iota // в текущей вкладке
	inNewTab              // в новой
	inPair                // рядом с открытым
)

// nvimSplitMsg — Neovim показывает два файла (или снова один).
type nvimSplitMsg bool

// showReq — номер запроса у сообщений о файлах, которые Neovim проходит по
// пути, показывая вкладку (split.lua).
const showReq = -2

// setPair — второй файл вкладки first; h.file пустой — вкладка обычная.
func (m model) setPair(first string, h half) model {
	m.pairs = maps.Clone(m.pairs)
	if h.file == "" {
		delete(m.pairs, first)
		return m
	}
	if m.pairs == nil {
		m.pairs = map[string]half{}
	}
	m.pairs[first] = h
	return m
}

// pair — второй файл текущей вкладки; file пустой — вкладка обычная.
func (m model) pair() half {
	if i := m.curTab(); i >= 0 {
		return m.pairs[m.tabs[i]]
	}
	return half{}
}

// active — файл вкладки i, где курсор.
func (m model) active(i int) string {
	if h := m.pairs[m.tabs[i]]; h.right {
		return h.file
	}
	return m.tabs[i]
}

// halfFile — файл в половине k (0 — первая) текущей вкладки.
func (m model) halfFile(k int) string {
	i := m.curTab()
	if i < 0 {
		return ""
	}
	if k == 1 {
		return m.pairs[m.tabs[i]].file
	}
	return m.tabs[i]
}

// paneFile — файл в колонке текста k.
func (m model) paneFile(k int) string {
	if m.split {
		return m.halfFile(k)
	}
	return m.file
}

// openFiles — все открытые файлы.
func (m model) openFiles() []string {
	var out []string
	for _, f := range m.tabs {
		out = append(out, f)
		if h := m.pairs[f]; h.file != "" {
			out = append(out, h.file)
		}
	}
	return out
}

// dropFile — файла p во вкладках больше нет: обычная вкладка пропадает, у
// двойной остаётся другой файл. Редактор не трогает.
func (m model) dropFile(p string) model {
	i := m.tabAt(p)
	if i < 0 {
		return m
	}
	h := m.pairs[m.tabs[i]]
	if h.file == "" {
		return m.dropTab(i)
	}
	m = m.setPair(m.tabs[i], half{})
	if p != h.file {
		m.tabs = slices.Clone(m.tabs)
		m.tabs[i] = h.file
	}
	return m
}

// showCode — код и аргументы для Neovim: показать вкладку i.
func (m model) showCode(i int) (string, []any) {
	first, h := m.tabs[i], m.pairs[m.tabs[i]]
	path := func(p string) string {
		if p == "" || ownTab(p) { // под таблицей, графом и доской — пустой буфер
			return ""
		}
		return m.fullPath(p)
	}
	args := []any{path(first), path(h.file), h.right, h.file != ""}
	return "lagezentrum_show(...)", args
}

// openNew — открыть файл p в новой вкладке, с первым свободным номером. Уже
// открыт — переход к нему; текущая вкладка пустая — открывается в ней.
func (m model) openNew(p string) model {
	cur := m.curTab()
	if m.tabAt(p) >= 0 || cur < 0 || m.tabs[cur] == "" {
		return m.openFile(p)
	}
	for n := 1; n <= 9; n++ {
		if !slices.Contains(m.nums, n) {
			m, i := m.tabInsert(n, p)
			return m.openTab(i)
		}
	}
	m.err = "all 9 tabs are open"
	return m
}

// openPair — открыть файл p вторым рядом с открытым. Он уже на экране —
// ничего; рядом ставить не с чем — открывается один.
func (m model) openPair(p string) model {
	cur := m.curTab()
	if cur >= 0 && m.tabs[cur] != "" && !canPair(m.tabs[cur], p) { // таблица и граф рядом ни с чем не стоят
		return m.openNew(p)
	}
	if cur < 0 || m.tabs[cur] == "" {
		return m.openFile(p)
	}
	if m.tabAt(p) == cur {
		return m
	}
	m = m.dropFile(p) // из другой вкладки — сюда
	m = m.setPair(m.tabs[m.curTab()], half{p, true})
	return m.openTab(m.curTab())
}

// rightHalf — курсор во втором файле текущей вкладки.
func (m model) rightHalf() bool { return m.pair().right }

// toHalf — курсор в другую половину текущей вкладки.
func (m model) toHalf(right bool) model {
	h := m.pair()
	if h.file == "" || h.right == right || m.ed == nil || m.nvimDown {
		return m
	}
	if m.scr != nil {
		if _, ok := m.scr.cmdActive(); ok {
			return m // набирают команду
		}
	}
	i := m.curTab()
	m = m.setPair(m.tabs[i], half{h.file, right})
	m = m.ask("lagezentrum_go(...)", 1+btoi(right))
	m.file = m.active(i)
	return m
}

// hoverTo — мышь над редактором в столбце x: курсор идёт за ней в другую
// половину. entered — мышь только что пришла в редактор. Выделение при
// переходе пропало бы — с ним половина меняется только щелчком.
func (m model) hoverTo(x int, entered bool) model {
	l := m.layout()
	if !l.two {
		return m
	}
	k := l.half(x)
	if !entered && k == m.hoverHalf {
		return m
	}
	m.hoverHalf = k
	if b := m.shownBoard(); m.selected() || b != nil && b.field != nil { // набирают в карточке: увести может только щелчок
		return m
	}
	return m.toHalf(k == 1)
}

// selected — в тексте заметки есть выделение.
func (m model) selected() bool {
	if m.scr == nil || !m.note() {
		return false
	}
	w := m.scr.word()
	return w == "visual" || w == "select"
}

// note — во вкладке текст, а не таблица, граф или доска.
func (m model) note() bool {
	return m.file != "" && m.ed != nil && !m.nvimDown && !m.drawn()
}
