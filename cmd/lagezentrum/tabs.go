package main

import (
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"mos/internal/theme"
)

// Вкладки — места под файлы в верхней линии рамки над редактором, не
// больше девяти. У вкладки есть файл (путь от корня базы) или она пустая.
// Одна вкладка — текущая (m.tab): её файл показывает редактор.
//
//   - Выбрали файл (в дереве, :e) — он открывается в текущей вкладке, на
//     месте её файла. Уже открыт в другой вкладке — переход на неё: один
//     файл — одна вкладка.
//   - У вкладки свой постоянный номер 1…9 (цифра-степень перед именем):
//     закрыли вкладку — номера остальных не меняются. Ctrl+1…Ctrl+9 —
//     переход на вкладку с этим номером; такой нет — новая пустая вкладка
//     с этим номером (на своём месте по порядку номеров), она и становится
//     текущей. Клик по вкладке — переход; Ctrl+Alt+←/→ — соседняя. Пустая
//     вкладка живёт, только пока она текущая: перешли на другую, ничего в
//     ней не открыв, — она пропадает.
//   - Alt+двойной клик или Alt+Enter в дереве — файл в новой вкладке; с
//     Ctrl — вторым рядом с открытым: двойная вкладка (split.go).
//   - Ctrl+W, средняя кнопка мыши по вкладке, :q — закрыть вкладку.
//     Правки уже сохранены автосохранением; закрылась текущая — текущей
//     становится соседняя (справа, у крайней правой — слева).
//
// Файл живёт в Neovim буфером и остаётся им, когда вкладка переходит на
// другой файл: курсор и прокрутку каждого файла хранит Neovim, вернулись к
// файлу — всё на месте. Пустая вкладка — пустой буфер Neovim («no file»).
//
// Не влезают все — имена укорачиваются (не короче TabNameMin), дальше
// видны только вкладки вокруг текущей.

// TabNameMin — короче имя вкладки не становится, когда места мало.
const TabNameMin = 6

// tabsKey — сочетание вкладок: работает при любом фокусе.
func tabsKey(k string) bool {
	return k == "ctrl+w" || k == "ctrl+y" || len(k) == len("ctrl+1") && strings.HasPrefix(k, "ctrl+") && k[5] >= '1' && k[5] <= '9'
}

// nearKey — сочетание, которое ходит внутри зоны: в редакторе, таблице и графе — к
// соседней вкладке, в панели таблицы — к другому её экрану. d — куда: -1 — левее.
func nearKey(k string) (d int, ok bool) {
	switch k {
	case "ctrl+alt+left":
		return -1, true
	case "ctrl+alt+right":
		return 1, true
	}
	return 0, false
}

// nearTab — на вкладку левее или правее; дальше края — никуда.
func (m model) nearTab(d int) model {
	if i := m.curTab() + d; len(m.tabs) > 0 && i >= 0 && i < len(m.tabs) {
		return m.openTab(i)
	}
	return m
}

// tabName — подпись вкладки: имя файла, заметка — без «.md»; пустая — «—».
func tabName(p string) string {
	if p == "" {
		return "—"
	}
	if p == graphTab {
		return "graph"
	}
	n := filepath.Base(p)
	if strings.HasSuffix(strings.ToLower(n), ".md") {
		n = n[:len(n)-len(".md")]
	}
	return safeName(n)
}

// tabAt — номер вкладки файла p (у двойной — любого из двух); -1 — нет.
func (m model) tabAt(p string) int {
	for i, t := range m.tabs {
		if p != "" && (t == p || m.pairs[t].file == p) {
			return i
		}
	}
	return -1
}

// curTab — номер текущей вкладки; -1 — вкладок нет.
func (m model) curTab() int {
	if len(m.tabs) == 0 {
		return -1
	}
	return min(max(m.tab, 0), len(m.tabs)-1)
}

// tabFile — Neovim показывает файл p после запроса вкладок req: он в своей
// вкладке (переход на неё) или в текущей. Сообщение о старом запросе
// (Neovim ещё не дошёл до последнего) вкладки не трогает: иначе быстрые
// переходы путались бы. "" — пустой буфер: вкладки как были. win — в какой
// половине двойной вкладки (0 — вкладка обычная, -1 — там, где надо).
func (m model) tabFile(p string, req, win int) model {
	if p == "" || req != m.req {
		return m
	}
	if i := m.tabAt(p); i >= 0 {
		m, m.tab = m.leaveEmpty(i)
		want := 0
		if h := m.pair(); h.file != "" {
			h.right = p == h.file
			want = 1 + btoi(h.right)
			m = m.setPair(m.tabs[m.tab], h)
		}
		if win >= 0 && win != want { // :e открыл файл не на его месте
			return m.openTab(m.tab)
		}
		return m
	}
	return m.replace(p, win == 2 || win < 1 && m.rightHalf())
}

// replace — файл p вместо того, что в текущей вкладке (в двойной — в её
// половине right). Вкладок нет — в новой.
func (m model) replace(p string, right bool) model {
	if len(m.tabs) == 0 {
		m.tabs, m.nums, m.tab = []string{p}, []int{1}, 0
		return m
	}
	m.tab = m.curTab()
	h := m.pair()
	if h.file != "" && right {
		m.trail(m.nums[m.tab], nil)
		return m.setPair(m.tabs[m.tab], half{p, true})
	}
	m = m.setPair(m.tabs[m.tab], half{})
	m.tabs = slices.Clone(m.tabs)
	m.tabs[m.tab] = p
	m.trail(m.nums[m.tab], nil) // links.go
	return m.setPair(p, half{file: h.file})
}

// openFile — открыть файл p (от корня базы): уже открыт — переход на его
// вкладку, иначе — в текущей вкладке, где курсор.
func (m model) openFile(p string) model {
	if m.ed == nil || m.nvimDown {
		return m
	}
	i := m.tabAt(p)
	if i < 0 && m.pair().file != "" && !canPair(p, m.halfFile(btoi(!m.rightHalf()))) {
		return m.openNew(p) // в половину двойной вкладки таблица и граф не встают
	}
	if i < 0 {
		m = m.replace(p, m.rightHalf())
		return m.openTab(m.tab)
	}
	if h := m.pairs[m.tabs[i]]; h.file != "" {
		m = m.setPair(m.tabs[i], half{h.file, p == h.file})
	}
	return m.openTab(i)
}

// ask — запрос вкладок к Neovim: со своим номером (tabFile). После него —
// позиция курсора: вернувшись к файлу, Neovim ставит курсор на прежнее
// место уже после BufEnter, и CursorMoved тогда бывает не приходит.
func (m model) ask(code string, args ...any) model {
	m.req++
	m.ed.lua(fmt.Sprintf("vim.g.lagezentrum_req = %d\nvim.g.lagezentrum_step = %d\n(function(...)\n%s\nend)(...)\n", m.req, m.lastVisit().step, code)+
		"vim.rpcnotify(0, 'lagezentrum', 'cursor', vim.fn.line('.'), vim.fn.charcol('.'))", args...)
	return m
}

// openTab — перейти на вкладку i: её файл (или два) в редакторе, пустая —
// пустой буфер.
func (m model) openTab(i int) model {
	if i < 0 || i >= len(m.tabs) || m.ed == nil || m.nvimDown {
		return m
	}
	m, m.tab = m.leaveEmpty(i)
	code, args := m.showCode(m.tab)
	return m.ask(code, args...)
}

// leaveEmpty — уходим с текущей вкладки на вкладку to: текущая пустая —
// она пропадает. Возвращает, каким номером to стала.
func (m model) leaveEmpty(to int) (model, int) {
	cur := m.curTab()
	if cur < 0 || cur == to || m.tabs[cur] != "" {
		return m, to
	}
	m = m.tabRemove(cur)
	if to > cur {
		to--
	}
	return m, to
}

// tabRemove — убрать вкладку i из списка (с её номером).
func (m model) tabRemove(i int) model {
	m = m.setPair(m.tabs[i], half{})
	m.trail(m.nums[i], nil)
	m.tabs = slices.Delete(slices.Clone(m.tabs), i, i+1)
	m.nums = slices.Delete(slices.Clone(m.nums), i, i+1)
	return m
}

// tabInsert — новая вкладка номером n с файлом p на своём месте по порядку
// номеров. Возвращает, какая она по счёту. Текущая остаётся текущей.
func (m model) tabInsert(n int, p string) (model, int) {
	i := 0
	for i < len(m.nums) && m.nums[i] < n {
		i++
	}
	if len(m.tabs) > 0 && i <= m.curTab() {
		m.tab = m.curTab() + 1 // текущая сдвинулась вправо
	}
	m.tabs = slices.Insert(slices.Clone(m.tabs), i, p)
	m.nums = slices.Insert(slices.Clone(m.nums), i, n)
	return m, i
}

// fullPath — полный путь файла вкладки.
func (m model) fullPath(p string) string {
	if filepath.IsAbs(p) {
		return p
	}
	return filepath.Join(m.base, p)
}

// dropTab — убрать вкладку i; была текущей — текущей становится та, что
// встала на её место (у крайней правой — слева). Редактор не трогает.
func (m model) dropTab(i int) model {
	if i < 0 || i >= len(m.tabs) {
		return m
	}
	cur := m.curTab()
	m = m.tabRemove(i)
	if i < cur {
		cur--
	}
	m.tab = min(cur, len(m.tabs)-1)
	return m
}

// closeTab — закрыть вкладку i. Её файл Neovim сохраняет и закрывает;
// закрылась текущая — редактор показывает новую текущую. У двойной
// закрывается только второй файл.
func (m model) closeTab(i int) model {
	if i < 0 || i >= len(m.tabs) || m.ed == nil || m.nvimDown {
		return m
	}
	if p := m.tabs[i]; isSheet(p) {
		if m, ok := m.sheetAsks(p); ok { // sheettab.go
			return m
		}
	}
	wasCur := i == m.curTab()
	if h := m.pairs[m.tabs[i]]; h.file != "" {
		m = m.setPair(m.tabs[i], half{}).forget(h.file)
		if wasCur {
			m = m.openTab(i)
		}
		return m.ask(closeTabLua, m.fullPath(h.file), "", false)
	}
	file := m.tabs[i]
	if file == graphTab {
		m.graph.moved = false // в следующий раз — весь граф, и ничего не выбрано
		m, _ = m.graphPick(-1, -1)
	}
	m = m.dropTab(i).forget(file) // закрыли — своя версия записана (closeTabLua)
	next := ""                    // что показать вместо закрытого файла, "" — пустой буфер
	if wasCur && len(m.tabs) > 0 && m.textFile(m.tab) != "" {
		next = m.fullPath(m.textFile(m.tab))
	}
	if file != "" {
		m = m.ask(closeTabLua, m.fullPath(file), next, wasCur)
	}
	if wasCur && next != "" && (file == "" || m.pair().file != "") {
		m = m.openTab(m.tab)
	}
	return m
}

// closedFile — Neovim закрыл файл (:q): его вкладка закрывается, текущая —
// соседняя. У двойной остаётся другой файл.
func (m model) closedFile(p string) model {
	i := m.tabAt(p)
	if i < 0 {
		return m
	}
	wasCur := i == m.curTab()
	m = m.dropFile(p)
	switch {
	case !wasCur || m.ed == nil || m.nvimDown:
	case len(m.tabs) > 0:
		m = m.openTab(m.tab)
	default: // :qa закрыл всё, а соседнюю вкладку уже просили показать
		m = m.ask("lagezentrum_show(...)", "", "", false, false)
	}
	return m
}

// tabsFollow — файлы переехали (moves) или пропали (gone) после операции в
// дереве: вкладка идёт за своим файлом (и за папкой, где он лежит), вкладка
// пропавшего закрывается. Буферы Neovim уже переименованы и закрыты
// (followLua); закрылась текущая — показать новую текущую.
func (m model) tabsFollow(moves [][2]string, gone []string) model {
	moved := func(f string) string {
		for _, mv := range moves {
			if f != "" && under(f, mv[0]) {
				return mv[1] + f[len(mv[0]):]
			}
		}
		return f
	}
	m.tabs = slices.Clone(m.tabs)
	pairs := map[string]half{}
	for i, f := range m.tabs {
		m.tabs[i] = moved(f)
		if h := m.pairs[f]; h.file != "" && canPair(m.tabs[i], moved(h.file)) {
			pairs[m.tabs[i]] = half{moved(h.file), h.right}
		}
		if t := m.tables[f]; t != nil && m.tabs[i] != f {
			delete(m.tables, f)
			m.tables[m.tabs[i]] = t
		}
	}
	m.pairs = pairs
	for p, b := range maps.Clone(m.berichts) {
		if to := moved(p); to != p {
			delete(m.berichts, p)
			m.berichts[to] = b
		}
	}
	for p, x := range maps.Clone(m.tree.tables) {
		if to := moved(p); to != p {
			delete(m.tree.tables, p)
			m.tree.tables[to] = x
		}
	}
	for _, t := range m.tables {
		if t.follow(moves); t.ready && t.err == "" && len(moves) > 0 {
			t.build()
		}
		m.jobs.add(func() { t.log.follow(moves) })
	}
	for p := range m.conflicts {
		for _, mv := range moves {
			if under(p, mv[0]) {
				m = m.forget(p)
				m.conflicts = maps.Clone(m.conflicts)
				m.conflicts[mv[1]+p[len(mv[0]):]] = true
				break
			}
		}
		for _, g := range gone {
			if under(p, g) {
				m = m.forget(p)
			}
		}
	}
	m.bornFollow(moves, gone)   // born.go
	m.trailsFollow(moves, gone) // links.go
	m.graph.follow(moves)       // graph.go
	m.boardsFollow(moves)       // board.go
	m.sheetsFollow(moves)       // sheettab.go
	closedCur := false
	for _, f := range m.openFiles() {
		if f != "" && slices.ContainsFunc(gone, func(p string) bool { return under(f, p) }) {
			closedCur = closedCur || m.tabAt(f) == m.curTab()
			m = m.dropFile(f)
		}
	}
	if closedCur && len(m.tabs) > 0 {
		m = m.openTab(m.tab)
	}
	return m
}

// tabKey — сочетание вкладок.
func (m model) tabKey(k string) (model, tea.Cmd) {
	if k == "ctrl+w" {
		return m.closeTab(m.curTab()), nil
	}
	if k == "ctrl+y" {
		return m.openGraph(), nil // graph.go
	}
	n := int(k[5] - '0')
	i := slices.Index(m.nums, n)
	if i < 0 { // такой нет — новая пустая на своём месте по порядку номеров
		if m.ed == nil || m.nvimDown {
			return m, nil
		}
		m, i = m.tabInsert(n, "")
	}
	m = m.openTab(i)
	m.focus = focusEditor
	return m, nil
}

// closeTabLua — закрыть файл (полный путь); был показан (cur) — показать
// next ("" — пустой буфер). Несохранённые правки сначала сохраняются; не
// сохранились — файл остаётся открытым, ошибка в нижней линии (E37).
const closeTabLua = `
local path, next, cur = ...
local want = vim.fn.resolve(path)
for _, b in ipairs(vim.api.nvim_list_bufs()) do
	local name = vim.api.nvim_buf_get_name(b)
	if name ~= '' and vim.fn.resolve(name) == want then
		if vim.bo[b].modified then
			pcall(vim.api.nvim_buf_call, b, function() vim.cmd('silent write') end)
		end
		if vim.bo[b].modified then
			vim.api.nvim_echo({{'E37: No write since last change'}}, true, {err = true})
			return
		end
		if b == vim.api.nvim_get_current_buf() then
			local ok = next ~= '' and pcall(vim.cmd.edit, vim.fn.fnameescape(next))
			if not ok then
				vim.cmd('enew')
				vim.bo.bufhidden = 'wipe'
			end
		end
		vim.api.nvim_buf_delete(b, {force = true})
		return
	end
end
-- Буфера нет (Neovim перезапускали) — показать next.
if cur and next ~= '' then pcall(vim.cmd.edit, vim.fn.fnameescape(next)) end`

// wordLua — стереть слово назад: Ctrl+Backspace (Ctrl+W забрали вкладки).
const wordLua = `
vim.keymap.set({'i', 'c'}, '<C-BS>', '<C-w>')
`

// tabSpan — где вкладка в линии: столбцы [x0, x1) от начала линии; у двойной
// с mid начинается второй файл.
type tabSpan struct{ i, x0, x1, mid int }

// tabsPart — вкладки открытых файлов в линии шириной w и где каждая (вместе с
// видами таблицы — tabsLine, viewtabs.go). Вкладок нет — прочерк.
func (m model) tabsPart(st theme.Styles, w int) (string, []tabSpan) {
	cur := m.curTab()
	if len(m.tabs) == 0 || m.scr == nil {
		return fillLine(st, st.Tabs([]theme.Tab{{Name: "—"}}, 0, w), w), nil
	}
	tab := func(i, room int) theme.Tab {
		t := theme.Tab{Name: ansi.Truncate(tabName(m.tabs[i]), room, "…")}
		t.Key = theme.Superscript(m.nums[i])
		h := m.pairs[m.tabs[i]]
		if h.file != "" {
			t.Pair, t.Right = ansi.Truncate(tabName(h.file), room, "…"), h.right
		}
		if m.conflicts[m.tabs[i]] || m.conflicts[h.file] {
			t.State = theme.Paused // changed on disk (conflict.go)
		}
		return t
	}
	// width — ширина вкладок from..to с именами не длиннее room: «─» перед
	// каждой и хотя бы один «─» после.
	width := func(from, to, room int) int {
		n := 1
		for i := from; i <= to; i++ {
			n += 1 + lipgloss.Width(st.TabRow([]theme.Tab{tab(i, room)}, -1))
		}
		return n
	}
	from, to, room := 0, len(m.tabs)-1, w
	for room > TabNameMin && width(from, to, room) > w {
		room--
	}
	for width(from, to, room) > w && from < to { // всё равно не влезают — убирать дальние от текущей
		if cur < 0 || cur-from > to-cur {
			from++
		} else {
			to--
		}
	}
	var b strings.Builder
	var spans []tabSpan
	// Имя первой вкладки — над первой буквой текста, номер — левее (axis, hintrow.go).
	x := m.axis(m.layout()) - 2 - ansi.StringWidth(tab(from, room).Key)
	x = max(min(x, w-width(from, to, room)), 0)
	b.WriteString(st.FrameLine(x))
	for i := from; i <= to; i++ {
		t := tab(i, room)
		s := st.TabRow([]theme.Tab{t}, map[bool]int{true: 0, false: -1}[i == cur])
		b.WriteString(st.FrameLine(1))
		x++
		span := tabSpan{i, x, x + lipgloss.Width(s), x + lipgloss.Width(s)}
		if t.Pair != "" {
			span.mid = x + 1 + lipgloss.Width(t.Key+t.Name) + lipgloss.Width(theme.TabPair)/2
		}
		spans = append(spans, span)
		b.WriteString(s)
		x += lipgloss.Width(s)
	}
	return fillLine(st, b.String()+st.FrameLine(max(w-x, 0)), w), spans
}

// tabClick — клик по верхней линии над редактором (x — столбец от начала
// вкладок): левая кнопка — перейти (у двойной — в тот файл, по чьему имени
// щёлкнули), средняя — закрыть.
func (m model) tabClick(ms tea.Mouse, x int) (model, bool) {
	_, spans := m.tabsLine(m.st, m.layout().editW)
	for _, s := range spans {
		if x >= s.x0 && x < s.x1 {
			if ms.Button == tea.MouseMiddle {
				return m.closeTab(s.i), true
			}
			if h := m.pairs[m.tabs[s.i]]; h.file != "" {
				m = m.setPair(m.tabs[s.i], half{h.file, x >= s.mid})
			}
			m = m.openTab(s.i)
			m.focus = focusEditor
			return m, true
		}
	}
	return m, false
}
