package main

import (
	"maps"
	"os"
	"slices"
	"sync/atomic"
	"time"

	tea "charm.land/bubbletea/v2"

	"mos/internal/sheet"
	"mos/internal/theme"
)

// Лист расчётов (.xlsx) во вкладке. Сам лист — в internal/sheet: файл, сетка, клавиши,
// правка. Здесь — его место в окне: вкладка, имена страниц в верхней линии, чужие
// правки файла.

// sheetTab — открытый лист. Файл переезжает — лист остаётся тем же: путь читают и
// фоновые работы.
type sheetTab struct {
	*sheet.Tab
	path  atomic.Pointer[string]
	later []tea.Cmd // отправит syncSheet
}

func isSheet(p string) bool {
	t, ok := typeOf(p)
	return ok && t.kind == kindSheet
}

// sheet — лист в текущей вкладке; "" — в ней не он.
func (m model) sheet() string {
	if i := m.curTab(); i >= 0 && isSheet(m.tabs[i]) {
		return m.tabs[i]
	}
	return ""
}

// shownSheet — лист на экране; nil — его нет.
func (m model) shownSheet() *sheetTab { return m.sheets[m.sheet()] }

// drawnSheet — то же, но виден он сам, а не подсказки.
func (m model) drawnSheet() *sheetTab {
	if s := m.shownSheet(); s != nil && !m.help && !m.layout().small {
		return s
	}
	return nil
}

func (m model) newSheet(p string) *sheetTab {
	s, base, jobs := &sheetTab{}, m.base, m.jobs
	s.path.Store(&p)
	s.Tab = sheet.New(sheet.Env{
		Read: func() ([]byte, error) {
			text, err := readIn(base, *s.path.Load())
			return []byte(text), err
		},
		Write: func(data []byte) error { return writeIn(base, *s.path.Load(), string(data)) },
		Job:   jobs.add,
		Copy:  copyText,
		Paste: func() (string, error) { return clipPaste() },
		Depth: func() int { return int(undoDepth.Load()) },
	})
	return s
}

// syncSheet — лист на экране: прочитать его, подогнать под место. Ушли с листа —
// набранное сохраняется; листы закрытых вкладок забываются.
func (m model) syncSheet() (model, tea.Cmd) {
	if !m.open {
		return m, nil
	}
	var cmds []tea.Cmd
	p := m.sheet()
	for q, s := range m.sheets {
		closed := m.tabAt(q) < 0
		if q != p && (closed || m.sheetOn == q) {
			cmd, _ := s.Finish()
			cmds = append(cmds, cmd)
		}
		if closed {
			delete(m.sheets, q)
		}
		cmds, s.later = append(cmds, s.later...), nil
	}
	was := m.sheetOn
	if m.sheetOn = p; p == "" {
		return m, tea.Batch(cmds...)
	}
	m.file, m.pos = "", [2]int{} // у Neovim под листом пустой буфер
	if m.sheets == nil {
		m.sheets = map[string]*sheetTab{}
	}
	s := m.sheets[p]
	if s == nil {
		s = m.newSheet(p)
		m.sheets[p] = s
		cmds = append(cmds, s.Load())
	} else if was != p { // пока его не было видно, файл мог измениться
		cmds = append(cmds, s.Check())
	}
	l := m.layout()
	s.Resize(l.editW, l.h)
	return m, tea.Batch(cmds...)
}

// sheetAsks — файл листа изменила другая программа, а своя правка ещё не записана: пока
// не выбрано, чью оставить, ни окно, ни вкладка не закрываются. Показать этот лист.
func (m model) sheetAsks(only string) (model, bool) {
	for p, s := range m.sheets {
		if i := m.tabAt(p); s.Clash() && i >= 0 && (only == "" || only == p) {
			m = m.openTab(i)
			m.focus = focusEditor
			return m, true
		}
	}
	return m, false
}

// sheetsCheck — в папках dirs что-то изменилось: не открытые ли листы.
func (m model) sheetsCheck(dirs []string) tea.Cmd {
	var cmds []tea.Cmd
	for p, s := range m.sheets {
		if slices.Contains(dirs, parentOf(p)) {
			cmds = append(cmds, s.Check())
		}
	}
	return tea.Batch(cmds...)
}

// sheetsFollow — файлы переехали: листы — за ними. Запись, которая не застала файл на
// месте, повторяется.
func (m model) sheetsFollow(moves [][2]string) {
	for _, p := range slices.Collect(maps.Keys(m.sheets)) {
		if to := movedPath(p, moves); to != p && to != "" {
			s := m.sheets[p]
			delete(m.sheets, p)
			m.sheets[to] = s
			s.path.Store(&to)
			s.later = append(s.later, s.Retry())
		}
	}
}

// ——— Клавиши ———

// sheetKey — клавиша листа; ok — остальным она не достаётся.
func (m model) sheetKey(msg tea.KeyPressMsg, k string) (model, tea.Cmd, bool) {
	s := m.shownSheet()
	if s == nil || !s.Ready() {
		return m, nil, tableOff(k)
	}
	if k == "ctrl+z" && !s.Typing() {
		if v := m.lastVisit(); v.step != 0 && v.to == m.sheet() && v.edits == s.Edits() { // пришли по ссылке и ничего не правили
			m, cmd := m.goBack(nvimBackMsg{step: v.step}) // links.go
			return m, cmd, true
		}
	}
	m.err = ""
	cmd, ok := s.Key(msg, k, m.write())
	return m, cmd, ok || k == "esc" || k == "backspace" || tableOff(k)
}

// ——— Мышь ———

// pageAt — страница, по имени которой щёлкнули в верхней линии.
func (m model) pageAt(x, y int) (string, bool) {
	l := m.layout()
	if y != 0 || m.menu || m.drawnSheet() == nil {
		return "", false
	}
	_, _, spans := m.topParts(m.st, l.editW)
	return spanAt(spans, x-l.editX)
}

// sheetPlace — клетка листа под мышью; ok — она над ним.
func (m model) sheetPlace(ms tea.Mouse) (x, y int, ok bool) {
	l := m.layout()
	x, y = ms.X-l.editX, ms.Y-1
	return x, y, m.drawnSheet() != nil && !m.menu && x >= 0 && x < l.editW && y >= 0 && y < l.h
}

// sheetClick — левая кнопка; done — щелчок достался листу.
func (m model) sheetClick(ms tea.Mouse) (mm model, cmd tea.Cmd, done bool) {
	s := m.drawnSheet()
	if s == nil {
		return m, nil, false
	}
	if name, ok := m.pageAt(ms.X, ms.Y); ok {
		m.focus, m.hover = focusEditor, focusEditor
		return m, s.ShowPage(name), true
	}
	if x, y, ok := m.sheetPlace(ms); ok {
		m.focus, m.hover = focusEditor, focusEditor
		return m, s.Click(x, y, ms.Mod, m.write()), true
	}
	cmd, ok := s.Finish()
	return m, cmd, !ok // не сохранить — щелчок мимо ничего не делает
}

// ——— Вид ———

func (m model) sheetRows(st theme.Styles, l layout) []string {
	s := m.shownSheet()
	if s == nil {
		return fitRows(nil, l.editW, l.h)
	}
	s.Resize(l.editW, l.h)
	rows := s.View(sheet.Look{St: st, Now: time.Now(), Focus: m.focus == focusEditor,
		Joint: func(j string, lit bool) string { return m.tableJoint(st, j, lit) }})
	if s.Clash() {
		rows = overlay(rows, winBox(st, "changed on disk", conflictItems, s.ClashSel()), 1, 0, l.editW)
	}
	return rows
}

// sheetItems — подписи нижней линии.
func (m model) sheetItems(st theme.Styles) []string {
	item := func(s string) string { return " " + s + " " }
	left := []string{item(st.Row.Render(safeName(tabName(m.sheet()))))}
	if m.archived() {
		left = append(left, item(st.Row.Render("archive")))
	}
	if s := m.shownSheet(); s != nil && s.Ready() {
		left = append(left, item(st.Row.Render(modeName(m.write()))))
		for _, x := range s.Status(sheet.Look{St: st, Now: time.Now()}) {
			left = append(left, item(x))
		}
	}
	return left
}

// sheetJoints — линии листа в рамке: какие строки — линии и где столбцы внизу.
func (s *sheetTab) sheetJoints(x int) (rules []int, at []sepAt) {
	if !s.Ready() {
		return nil, nil
	}
	for _, c := range s.Seps() {
		at = append(at, sepAt{x: c.X + x, lit: c.Lit, strong: c.Strong})
	}
	return s.Rules(), at
}

// sheetPages — имена страниц для верхней линии, не шире room.
func (s *sheetTab) sheetPages(st theme.Styles, room int) (string, []viewSpan) {
	names, cur, on := s.Pages()
	if len(names) == 0 {
		return "", nil
	}
	style := st.Selected.Background(st.MarkBg[theme.Inactive])
	if on { // курсор на именах — инверсия
		style = st.List.Cursor
	}
	return namesLine(st, names, cur, style, room)
}

// blankSheet — в файле p пустой лист, каким его создают.
func blankSheet(p string) bool {
	st, err := os.Stat(p)
	if err != nil || !isSheet(p) || st.Size() > 1<<16 {
		return false
	}
	data, err := os.ReadFile(p)
	return err == nil && sheet.IsBlank(data)
}
