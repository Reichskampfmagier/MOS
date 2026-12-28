package main

import (
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"mos/internal/theme"
)

// Окно свойств — Ctrl+O: те же строки и та же правка, что на экране properties боковой
// панели (noteprops.go, propedit.go), поверх редактора в его правом нижнем углу. Есть и
// там, где панели нет: она спрятана, окно узкое, двойная вкладка — тогда в углу той
// половины, где курсор.
//
//	│ текст          ┌─ properties ───┤
//	│                │ folder   /     │
//	│                │ ────────────── │
//	│                │ ○ автор  Марк  │
//	└────────────────┴────────────────┴──
//
// Снизу и справа его держит рамка, поэтому своих линий там нет. Высота — по числу строк.
// Фокус при этом остаётся у редактора, а клавиши и мышь — у окна.

// winPlace — где окно, от угла редактора: первый столбец и строка его списка и их размер;
// edge — слева от списка есть линия. Над списком — линия с названием.
type winPlace struct {
	x, y, w, h int
	edge       bool
}

func (m model) winPlace() winPlace {
	l := m.layout()
	from, to := 0, l.editW
	if l.two {
		sep := l.sep - l.editX
		if from = sep + 1; m.doc() == m.paneFile(0) {
			from, to = 0, sep
		}
	}
	p := winPlace{x: from, w: to - from, h: max(min(len(m.propRows()), l.h-1), 1)}
	if to-from > SideWDef {
		p.x, p.w, p.edge = to-SideWDef, SideWDef, true
	}
	p.y = l.h - p.h
	return p
}

// propsOn — курсор — в свойствах: в окне или на экране панели.
func (m model) propsOn() bool {
	if m.panel.win {
		return true
	}
	name, _, _ := m.panelNow()
	return m.focus == focusSide && name == screenProps
}

// winLeaves — Ctrl+O открывает или закрывает окно, и начатое в поле сохраняется.
func (m model) winLeaves(msg tea.KeyPressMsg, k string) bool {
	return k == "ctrl+o" && !msg.IsRepeat && !m.help && m.panelOwn()
}

// openWin — Ctrl+O; ok — false: клавиша не наша.
func (m model) openWin(msg tea.KeyPressMsg, k string) (_ model, ok bool) {
	if k != "ctrl+o" || m.scr != nil && m.scr.cmdLineOn() {
		return m, false
	}
	if msg.IsRepeat || m.help || !m.panelOwn() || m.inConflict() || m.layout().small || m.tree.field != nil || m.tree.create || m.tree.menu {
		return m, true
	}
	m.noteFinish() // набранное в ячейке таблицы остаётся
	if m.panel.path != m.doc() {
		*m.panel = notePanel{path: m.doc(), low: m.panel.low}
	}
	m.panel.win, m.panel.props.ask = true, false
	m.focus, m.err, m.tree.confirm = focusEditor, "", ""
	if b := m.shownBoard(); b != nil {
		b.menu, b.hover = nil, boardHit{}
		b.touch()
	}
	if m.scr != nil {
		m.scr.clearMessages()
	}
	return m, true
}

func (p *notePanel) closeWin() { p.win, p.field, p.props.ask = false, nil, false }

// syncWin — показывать стало нечего: другой файл, зона, меню.
func (m model) syncWin() {
	if p := m.panel; p.win && (p.path != m.doc() || !m.panelOwn() || m.focus != focusEditor || m.prefs.open || m.menu || m.inConflict() || m.layout().small) {
		p.closeWin()
	}
}

// winKey — клавиша, пока окно открыто, а поля в нём нет.
func (m model) winKey(msg tea.KeyPressMsg, k string) (model, tea.Cmd) {
	if m.help { // под помощью его не видно
		if k == "esc" || k == "backspace" {
			m.help = false
		}
		return m, nil
	}
	if !m.panel.props.ask {
		switch k {
		case "ctrl+o":
			if !msg.IsRepeat {
				m.panel.closeWin()
			}
			return m, nil
		case "esc", "backspace":
			m.err = ""
			m.panel.closeWin()
			return m, nil
		}
	}
	return m.propsKey(k, m.winPlace().h)
}

func (m model) winHints() []theme.KeyHint {
	h, own := m.propsHints()
	if own {
		return h
	}
	return append(h, theme.KeyHint{Key: "esc", Do: "close"})
}

// ——— Мышь ———

// winAt — строка списка под мышью; in — мышь в окне, и row -1 — на его линиях.
func (m model) winAt(x, y int) (row int, in bool) {
	p := m.winPlace()
	x, y = x-m.layout().editX-p.x, y-1-p.y
	if x < -btoi(p.edge) || x >= p.w || y < -1 || y >= p.h {
		return -1, false
	}
	if x < 0 || y < 0 {
		return -1, true
	}
	return y + m.panel.props.top, true
}

// winClick — щелчок: мимо окна — закрывает его.
func (m model) winClick(ms tea.Mouse) (model, tea.Cmd) {
	if m.help {
		return m, nil
	}
	row, in := m.winAt(ms.X, ms.Y)
	switch {
	case !in:
		m.panel.closeWin()
	case row >= 0:
		return m.propClick(ms, row)
	}
	return m, nil
}

func (m model) winHover(ms tea.Mouse) {
	s, rows := &m.panel.props, m.propRows()
	if row, _ := m.winAt(ms.X, ms.Y); row >= 0 && row < len(rows) && !s.ask {
		s.moveTo(rows, row)
	}
}

func (m model) winWheel(ms tea.Mouse) {
	if _, in := m.winAt(ms.X, ms.Y); in {
		m.listWheel(ms, screenProps, m.winPlace().h)
	}
}

// ——— Вид ———

// winOverlay — окно и открытое в нём поле поверх строк редактора.
func (m model) winOverlay(st theme.Styles, l layout, rows []string) []string {
	p := m.winPlace()
	name, _ := nameRow(st, []string{screenProps}, screenProps, true)
	box := append([]string{fillLine(st, name, p.w)}, fitRows(m.propsView(st, p.w, p.h, true), p.w, p.h)...)
	x := p.x
	if p.edge {
		x--
		for i := range box {
			c := "│"
			if i == 0 {
				c = "┌"
			}
			box[i] = joint(st, c) + box[i]
		}
	}
	if l.two && p.x+p.w < l.editW { // справа — линия между половинами
		box[0] += joint(st, "┤")
	}
	rows = overlay(rows, box, x, p.y-1, l.editW)
	if m.panel.field != nil {
		rows = m.propOverlay(st, rows, p.x, l.editW)
	}
	return rows
}

// winJoints — стыки окна с рамкой: нижняя линия редактора (без углов) и строка, где в неё
// упирается верх окна, — слева и справа; -1 — с этой стороны не рамка.
func (m model) winJoints(st theme.Styles, l layout, bottom string) (_ string, left, right int) {
	p := m.winPlace()
	left, right = -1, -1
	if p.x == 0 {
		left = p.y - 1
	}
	if p.x+p.w == l.editW {
		right = p.y - 1
	}
	if p.edge {
		at := p.x - 1
		if l.tree {
			at += l.treeW + 1
		}
		bottom = lineJoint(st, bottom, "┴", at)
	}
	return bottom, left, right
}

// edgeJoint — вертикальная линия рамки bar, в которую слева упирается верх окна.
func edgeJoint(st theme.Styles, bar string) string {
	if ansi.Strip(bar) == "├" {
		return joint(st, "┼")
	}
	return joint(st, "┤")
}
