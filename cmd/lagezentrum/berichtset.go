package main

import (
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"mos/internal/theme"
)

// Настройки журнала (bericht.go) — Ctrl+S в его тексте, только в write: меню у курсора,
// в каком виде время и чем разделены блоки. Как format, после выбора оно не
// закрывается: результат виден сразу.
//
//	┌─ bericht ─────────┐
//	│ time              │
//	│ › t ● time        │
//	│   n ○ date time   │
//	│   d ○ date        │
//	│ separator         │
//	│   g ○ gap         │
//	│   l ● line        │
//	└───────────────────┘
//
// Они лежат в свойствах самого файла и меняют только вид: в тексте всегда полные
// дата и время. Меняет их Neovim (bericht.lua) — история отмены общая с текстом.

// Вид времени и разделители — как пишутся в файле.
const (
	stampTime     = "time"
	stampDateTime = "date time"
	stampDate     = "date"

	sepGap  = "gap"
	sepLine = "line"
)

// Разделы; они же — имена свойств.
const (
	propTime = "time"
	propSep  = "separator"
)

// berichtItem — пункт меню: буква, раздел и значение.
type berichtItem struct{ key, prop, name string }

var berichtItems = []berichtItem{
	{"t", propTime, stampTime}, {"n", propTime, stampDateTime}, {"d", propTime, stampDate},
	{"g", propSep, sepGap}, {"l", propSep, sepLine},
}

// berichtFile — журнал и его настройки.
type berichtFile struct{ time, sep string }

// berichtMenu — открытое меню настроек: пункт под курсором и чей это файл.
type berichtMenu struct {
	sel  int
	path string
}

// value — что выбрано в настройке prop.
func (b *berichtFile) value(prop string) string {
	if prop == propTime {
		return b.time
	}
	return b.sep
}

// nvimPropsMsg — настройки журнала path, как они в тексте.
type nvimPropsMsg struct{ path, time, sep string }

// berichtProps — настройки пришли: файл открыли или их сменили.
func (m model) berichtProps(msg nvimPropsMsg) model {
	b := m.berichtOf(m.relFile(msg.path))
	b.time, b.sep = msg.time, msg.sep
	return m
}

// berichtOf — журнал p; ещё не открывали — с настройками по умолчанию.
func (m model) berichtOf(p string) *berichtFile {
	b := m.berichts[p]
	if b == nil {
		b = &berichtFile{time: stampTime, sep: sepLine}
		m.berichts[p] = b
	}
	return b
}

// ——— Меню ———

// canSetBericht — курсор в журнале, и его можно менять.
func (m model) canSetBericht() bool { return isBericht(m.file) && m.canInsert() }

// openBerichtMenu — Ctrl+S в журнале; ok — false: клавиша не наша.
func (m model) openBerichtMenu(msg tea.KeyPressMsg, k string) (_ model, ok bool) {
	if k != "ctrl+s" || msg.IsRepeat || m.help || m.notes.waiting > 0 || !m.canSetBericht() {
		return m, false
	}
	m.noteFinish() // набранное в ячейке таблицы остаётся
	m.bset, m.err = &berichtMenu{path: m.file}, ""
	for i, it := range berichtItems {
		if it.prop == propTime && it.name == m.berichtOf(m.file).time {
			m.bset.sel = i
		}
	}
	m.scr.clearMessages()
	return m, true
}

// checkBerichtMenu — настраивать стало нечего: другой файл, зона, режим.
func (m model) checkBerichtMenu() model {
	if m.bset != nil && (!m.canSetBericht() || m.file != m.bset.path || m.prefs.open || m.menu) {
		m.bset = nil
	}
	return m
}

// berichtMenuKey — клавиша, пока меню открыто.
func (m model) berichtMenuKey(msg tea.KeyPressMsg, k string) model {
	if m.help { // меню под помощью не видно: клавиши — не ему
		if k == "esc" || k == "backspace" {
			m.help = false
		}
		return m
	}
	n := len(berichtItems)
	switch k {
	case "ctrl+s":
		if !msg.IsRepeat {
			m.bset = nil
		}
	case "esc", "backspace":
		m.bset = nil
	case "up":
		m.bset.sel = (m.bset.sel + n - 1) % n
	case "down":
		m.bset.sel = (m.bset.sel + 1) % n
	case "enter", "f":
		return m.berichtPick(m.bset.sel)
	case "ctrl+z", "ctrl+shift+z":
		m.ed.input(map[string]string{"ctrl+z": "<C-z>", "ctrl+shift+z": "<C-S-Z>"}[k])
	default:
		for i, it := range berichtItems {
			if k == it.key {
				return m.berichtPick(i)
			}
		}
	}
	return m
}

// berichtPick — выбрать пункт i; меню остаётся.
func (m model) berichtPick(i int) model {
	it := berichtItems[i]
	m.bset.sel, m.err = i, ""
	if m.berichtOf(m.file).value(it.prop) == it.name {
		return m
	}
	if !m.ed.lua("lagezentrum_prop(...)", it.prop, it.name) {
		m.err = "nvim: " + errLost.Error()
	}
	return m
}

func berichtMenuHints() []theme.KeyHint {
	return []theme.KeyHint{{Key: "↑↓", Do: "move"}, {Key: "enter/f", Do: "pick"}, {Key: "ctrl+z", Do: "undo"}, {Key: "esc", Do: "close"}}
}

// berichtBox — меню, его место от угла редактора и какой пункт в каждой его строке
// (-1 — название раздела).
func (m model) berichtBox(st theme.Styles, l layout) (box []string, x, y int, picks []int) {
	b := m.berichtOf(m.file)
	var items []winItem
	prop, sel := "", 0
	for i, it := range berichtItems {
		if it.prop != prop {
			prop = it.prop
			items, picks = append(items, winItem{name: prop, head: true}), append(picks, -1)
		}
		if i == m.bset.sel {
			sel = len(items)
		}
		items, picks = append(items, winItem{key: it.key, name: it.name, on: b.value(prop) == it.name}), append(picks, i)
	}
	box = winBox(st, "bericht", items, sel)
	x, y = m.caretPlace(l, lipgloss.Width(box[0]), len(box))
	return box, x, y, picks
}

// berichtClick — щелчок: пункт выбирает, мимо меню — закрывает его.
func (m model) berichtClick(ms tea.Mouse) model {
	if m.help {
		return m
	}
	l := m.layout()
	box, x, y, picks := m.berichtBox(m.st, l)
	mx, my := ms.X-l.editX-x, ms.Y-1-y
	if mx < 0 || mx >= lipgloss.Width(box[0]) || my < 0 || my >= len(box) {
		m.bset = nil
		return m
	}
	if my >= 1 && my <= len(picks) && picks[my-1] >= 0 && ms.Button == tea.MouseLeft {
		return m.berichtPick(picks[my-1])
	}
	return m
}

// ——— Вид времени ———

// stampLook — время у колонки текста: ширина и вид; w 0 — в ней не журнал.
type stampLook struct {
	w      int
	format string
}

// lookOf — каким время хочет быть у файла p.
func (m model) lookOf(p string) stampLook {
	if !isBericht(p) {
		return stampLook{}
	}
	format := stampTime
	if b := m.berichts[p]; b != nil {
		format = b.time
	}
	return stampLook{map[string]int{stampTime: 5, stampDateTime: 16, stampDate: 10}[format], format}
}

// sepOf — чем разделены блоки в колонке k.
func (m model) sepOf(k int) string {
	p := m.file
	if m.split {
		p = m.halfFile(k)
	}
	if b := m.berichts[p]; b != nil {
		return b.sep
	}
	return sepLine
}

// narrow — в тесноте: у даты со временем — только время, у даты — без года.
func (s stampLook) narrow() stampLook {
	s.w = min(s.w, StampW)
	return s
}

// fit — s там, где тексту и времени вместе достаётся room знаков.
func (s stampLook) fit(room int) stampLook {
	if room-s.tight() < StampWideMin {
		return s.narrow()
	}
	return s
}

// lead — место слева от текста с обычными зазорами, tight — в тесноте.
func (s stampLook) lead() int  { return 1 + s.w + StampGap }
func (s stampLook) tight() int { return s.w + 2 }

// text — время stamp («2026-12-26 10:42» или noStamp) шириной s.w.
func (s stampLook) text(stamp string) string {
	if len(stamp) == 16 {
		switch {
		case s.format == stampDate && s.w < 10:
			return stamp[5:10]
		case s.format == stampDate:
			return stamp[:10]
		case s.w < 16:
			return stamp[11:]
		}
		return stamp
	}
	return pad("", s.w-len(stamp)) + stamp
}
