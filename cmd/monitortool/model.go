package main

import (
	"fmt"
	"slices"
	"strconv"
	"time"

	tea "charm.land/bubbletea/v2"

	"mos/internal/theme"
)

const (
	// KeepWait — сколько ждать ответа на «keep?», потом всё как было.
	KeepWait = 15 * time.Second
	// KeepGuard — столько Enter не принимается: двойное нажатие не подтвердит
	// то, чего ещё не видно.
	KeepGuard = time.Second
)

type pulseMsg time.Time

// Столбцы таблицы (cell).
const (
	colRes = iota
	colRate
	colScale
	colRot
	colBright
	nCols
)

// Строки advanced.
const (
	advVRR = iota
	advHDR
	advTen
	advTearing
)

// option — строка списка значений.
type option struct {
	text string
	note string // тускло справа: «recommended»
	now  bool   // стоит сейчас
	no   string // почему выбрать нельзя
	pick func(*model) tea.Cmd
}

// menu — список значений под строкой.
type menu struct {
	items []option
	sel   int
}

// keep — вопрос «keep?» после опасного изменения.
type keep struct {
	row   int      // у какого монитора
	was   []config // что вернуть
	since time.Time
}

type model struct {
	sets []monitorSet
	set  int
	seen map[int]bool // какие наборы уже показывали
	ws   desks

	row, col int
	menu     *menu
	keep     *keep
	move     *moving
	adv      int  // выбранная строка advanced; -1 — закрыт
	desks    bool // меню рабочих столов вместо таблицы
	drow     int  // строка в нём

	status string
	isErr  bool

	st            theme.Styles
	width, height int
	now           time.Time
	ticking       bool
	help          bool // h зажата
	releases      bool // терминал сообщает об отпускании клавиш
	quit          bool
}

func newModel(sets []monitorSet, set int) model {
	return model{
		sets: sets, set: set, seen: map[int]bool{set: true}, ws: desks{Size: blockSizes[0]}, adv: -1,
		st: theme.New(), now: time.Now(),
	}
}

func (m *model) cur() *monitorSet { return &m.sets[m.set] }

func (m model) Init() tea.Cmd { return tea.RequestBackgroundColor }

func pulse() tea.Cmd {
	return tea.Every(theme.PulseFrame, func(t time.Time) tea.Msg { return pulseMsg(t) })
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.BackgroundColorMsg:
		m.st = theme.ForBackground(msg.Color)
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
	case tea.KeyboardEnhancementsMsg:
		m.releases = msg.SupportsEventTypes()
	case pulseMsg:
		m.now = time.Time(msg)
		if m.keep != nil && m.now.Sub(m.keep.since) >= KeepWait {
			m.revert()
		}
		if m.keep == nil {
			m.ticking = false
			return m, nil
		}
		return m, pulse()
	case tea.KeyReleaseMsg:
		if m.help && m.releases && theme.Key(tea.KeyPressMsg(msg)) == "h" {
			m.help = false
		}
	case tea.KeyPressMsg:
		cmd := m.key(theme.Key(msg), msg.IsRepeat)
		return m, cmd
	}
	return m, nil
}

func (m *model) key(k string, repeat bool) tea.Cmd {
	if k == "ctrl+c" {
		return m.exit()
	}
	if k == "backspace" {
		k = "esc"
	}
	if m.keep != nil {
		return m.keepKey(k, repeat)
	}
	m.status, m.isErr = "", false
	if k == "h" {
		m.help = !m.help || m.releases // без сообщений об отпускании — переключатель
		return nil
	}
	if k == "tab" || k == "shift+tab" {
		m.plug(map[string]int{"tab": 1, "shift+tab": -1}[k])
		return nil
	}
	switch {
	case m.menu != nil:
		return m.menuKey(k)
	case m.move != nil:
		m.moveKey(k)
		return nil
	case m.desks:
		return m.deskKey(k)
	case m.adv >= 0:
		return m.advKey(k)
	}
	return m.tableKey(k)
}

// tableKey — клавиши в таблице мониторов.
func (m *model) tableKey(k string) tea.Cmd {
	s := m.cur()
	c := &s.Conf[m.row]
	switch k {
	case "esc", "q":
		return m.exit()
	case "up":
		m.walk(-1)
	case "down":
		m.walk(+1)
	case "left":
		m.col = max(m.col-1, 0)
	case "right":
		m.col = min(m.col+1, nCols-1)
	case "enter":
		if !c.On {
			m.turnOn()
			return nil
		}
		m.openMenu()
	case "x":
		if !c.On {
			return nil
		}
		if s.on() < 2 {
			m.fail("the last monitor stays on")
			return nil
		}
		return m.risky(func(c *config) { c.On = false })
	case "+", "=":
		m.bright(+BrightStep)
	case "-", "−":
		m.bright(-BrightStep)
	case "m":
		mv, ok := startMove(s.places(), m.row)
		switch {
		case !c.On:
			m.fail("this monitor is off")
		case !ok:
			m.fail("only one monitor is on")
		default:
			m.move = &mv
		}
	case "f":
		if !c.On {
			m.fail("this monitor is off")
			return nil
		}
		m.adv = 0
	case "d":
		m.desks, m.drow = true, 0
	}
	return nil
}

// walk — ↑↓. В узком терминале настройки монитора стоят столбиком, и
// стрелка идёт по ним, а потом к следующему монитору.
func (m *model) walk(dir int) {
	s := m.cur()
	if !m.narrow() {
		m.row = min(max(m.row+dir, 0), len(s.Mons)-1)
		return
	}
	next := m.row + dir
	if s.Conf[m.row].On && m.col+dir >= 0 && m.col+dir < nCols {
		m.col += dir
		return
	}
	if next < 0 || next >= len(s.Mons) {
		return
	}
	m.row, m.col = next, 0
	if dir < 0 {
		m.col = nCols - 1
	}
}

func (m *model) fail(s string) { m.status, m.isErr = s, true }

// turnOn включает выключенный монитор: он встаёт справа от остальных.
func (m *model) turnOn() {
	s := m.cur()
	was := s.places()
	s.Conf[m.row].On = true
	s.refit(was)
}

func (m *model) bright(by int) {
	s := m.cur()
	c := &s.Conf[m.row]
	switch {
	case !c.On:
		m.fail("this monitor is off")
	case !s.Mons[m.row].HasBright:
		m.fail("no brightness control on this monitor")
	default:
		c.Bright = min(max(c.Bright+by, BrightMin), 100)
	}
}

// risky — изменение, после которого экран может остаться чёрным: сразу
// действует и спрашивает «keep?». Ничего не изменилось — вопроса нет.
func (m *model) risky(change func(*config)) tea.Cmd {
	s := m.cur()
	was, at := slices.Clone(s.Conf), s.places()
	change(&s.Conf[m.row])
	if slices.Equal(was, s.Conf) {
		return nil
	}
	s.refit(at)
	m.now = time.Now()
	m.keep = &keep{row: m.row, was: was, since: m.now}
	if m.ticking {
		return nil
	}
	m.ticking = true
	return pulse()
}

func (m *model) revert() {
	m.cur().Conf, m.keep = m.keep.was, nil
	m.status = "back as it was"
}

func (m *model) keepKey(k string, repeat bool) tea.Cmd {
	switch k {
	case "enter":
		if !repeat && time.Since(m.keep.since) >= KeepGuard {
			m.keep = nil
		}
	case "esc":
		m.revert()
	}
	return nil // остальное не в счёт: случайная клавиша ничего не решает
}

// plug — другой набор мониторов, как будто подключили кабель.
func (m *model) plug(dir int) {
	n := len(m.sets)
	m.set = (m.set + dir + n) % n
	m.row, m.col, m.drow, m.menu, m.move, m.adv = 0, 0, 0, nil, nil, -1
	m.status = "known monitors: settings are back"
	if !m.seen[m.set] {
		m.seen[m.set] = true
		m.status = "new monitors: recommended settings"
	}
}

// openMenu — список значений выбранной ячейки.
func (m *model) openMenu() {
	s := m.cur()
	mon, c := s.Mons[m.row], s.Conf[m.row]
	var items []option
	add := func(text string, now, best bool, pick func(*model) tea.Cmd) {
		o := option{text: text, now: now, pick: pick}
		if best {
			o.note = "recommended"
		}
		items = append(items, o)
	}
	risky := func(change func(*config)) func(*model) tea.Cmd {
		return func(m *model) tea.Cmd { return m.risky(change) }
	}
	rec := mon.recommended()
	switch m.col {
	case colRes:
		for _, md := range mon.Modes {
			add(fmt.Sprintf("%d×%d", md.W, md.H), md.W == c.W && md.H == c.H, md.W == rec.W && md.H == rec.H, risky(func(c *config) {
				if c.W != md.W || c.H != md.H {
					c.W, c.H, c.Rate = md.W, md.H, nearestRate(md.Rates, c.Rate)
				}
			}))
		}
	case colRate:
		for i, r := range mon.rates(c.W, c.H) {
			add(rateText(r), r == c.Rate, i == 0, risky(func(c *config) { c.Rate = r }))
		}
	case colScale:
		for _, v := range scales {
			add(scaleText(v), v == c.Scale, v == rec.Scale, risky(func(c *config) { c.Scale = v }))
		}
	case colRot:
		for _, r := range rotations {
			add(rotText(r), r == c.Rot, false, risky(func(c *config) { c.Rot = r }))
		}
	case colBright:
		if !mon.HasBright {
			m.fail("no brightness control on this monitor")
			return
		}
		for v := 100; v > 0; v -= 10 {
			add(strconv.Itoa(v)+" %", v == c.Bright, false, func(m *model) tea.Cmd {
				m.cur().Conf[m.row].Bright = v
				return nil
			})
		}
	}
	m.show(items)
}

func (m *model) show(items []option) {
	m.menu = &menu{items: items, sel: max(slices.IndexFunc(items, func(o option) bool { return o.now }), 0)}
}

func (m *model) menuKey(k string) tea.Cmd {
	switch k {
	case "up":
		m.menu.sel = max(m.menu.sel-1, 0)
	case "down":
		m.menu.sel = min(m.menu.sel+1, len(m.menu.items)-1)
	case "enter":
		o := m.menu.items[m.menu.sel]
		if o.no != "" {
			m.fail(o.no)
			return nil
		}
		m.menu = nil
		return o.pick(m)
	case "esc", "q":
		m.menu = nil
	}
	return nil
}

func (m *model) moveKey(k string) {
	dirs := map[string]side{"left": left, "right": right, "up": up, "down": down}
	if d, ok := dirs[k]; ok {
		n := m.move.step(d)
		m.move = &n
		return
	}
	if len(k) > 6 && k[:6] == "shift+" {
		if d, ok := dirs[k[6:]]; ok {
			n := m.move.slide(d)
			m.move = &n
			return
		}
	}
	switch k {
	case "enter":
		m.cur().setPlaces(m.move.now)
		m.move = nil
	case "esc", "q":
		m.move = nil
	}
}

// advItem — строка advanced.
type advItem struct {
	id   int
	name string
	note string
	on   bool
}

// advItems — только то, что монитор умеет.
func (m *model) advItems() []advItem {
	mon, c := m.cur().Mons[m.row], m.cur().Conf[m.row]
	var out []advItem
	if mon.HasVRR {
		out = append(out, advItem{advVRR, "vrr", "refresh follows the game", c.VRR})
	}
	if mon.HasHDR {
		out = append(out, advItem{advHDR, "hdr", "more colors and brightness", c.HDR})
	}
	ten := advItem{advTen, "10 bit", "smoother gradients", c.Ten || c.HDR}
	if c.HDR {
		ten.note = "always on with hdr"
	}
	return append(out, ten, advItem{advTearing, "tearing", "less delay in fullscreen games, frames may tear", c.Tearing})
}

func (m *model) advKey(k string) tea.Cmd {
	items := m.advItems()
	it := items[m.adv]
	set := func(on bool) tea.Cmd {
		if on == it.on {
			return nil
		}
		c := &m.cur().Conf[m.row]
		switch it.id {
		case advVRR:
			c.VRR = on
		case advHDR:
			return m.risky(func(c *config) { c.HDR = on })
		case advTen:
			if c.HDR {
				m.fail("hdr needs 10 bit")
				return nil
			}
			c.Ten = on
		case advTearing:
			c.Tearing = on
		}
		return nil
	}
	switch k {
	case "up":
		m.adv = max(m.adv-1, 0)
	case "down":
		m.adv = min(m.adv+1, len(items)-1)
	case "left", "right":
		return set(k == "right")
	case "enter":
		return set(!it.on)
	case "esc", "f", "q":
		m.adv = -1
	}
	return nil
}

// Строки меню рабочих столов: режим, у фиксированных — размер блока и
// мониторы слева направо.
const (
	deskMode = iota
	deskSize
	deskMons
)

func (m *model) deskRows() int {
	if !m.ws.Fixed {
		return 1
	}
	return deskMons + m.cur().on()
}

func (m *model) deskKey(k string) tea.Cmd {
	switch k {
	case "esc", "d":
		m.desks = false
	case "q":
		return m.exit()
	case "up":
		m.drow = max(m.drow-1, 0)
	case "down":
		m.drow = min(m.drow+1, m.deskRows()-1)
	case "left", "right", "enter":
		switch m.drow {
		case deskMode:
			m.ws.Fixed = k == "right" || k == "enter" && !m.ws.Fixed
		case deskSize:
			i := slices.Index(blockSizes, m.ws.Size)
			switch k {
			case "left":
				i = max(i-1, 0)
			case "right":
				i = min(i+1, len(blockSizes)-1)
			default:
				i = (i + 1) % len(blockSizes)
			}
			if n := blocks(blockSizes[i]); n < m.cur().on() {
				if k == "enter" {
					m.ws.Size = blockSizes[0] // по кругу мимо недоступного
					return nil
				}
				m.fail(fmt.Sprintf("blocks of %d: %d monitors at most", blockSizes[i], n))
				return nil
			}
			m.ws.Size = blockSizes[i]
		default:
			if k == "enter" {
				m.openBlocks(m.cur().places().order()[m.drow-deskMons])
			}
		}
	}
	return nil
}

// openBlocks — выбрать блок столов для монитора i.
func (m *model) openBlocks(i int) {
	s := m.cur()
	size, share := m.ws.sizeFor(s.on()), s.share(m.ws)
	var items []option
	for b := range blocks(size) {
		o := option{text: fmt.Sprintf("%-6s %s", desksText(size, b), keysText(size, b)), now: share[i] == b}
		for j, jb := range share {
			if jb == b && j != i {
				o.note = "swap with " + s.Mons[j].Name
			}
		}
		o.pick = func(m *model) tea.Cmd {
			m.cur().give(m.ws, i, b)
			return nil
		}
		items = append(items, o)
	}
	m.show(items)
}

// exit — без ответа на «keep?» всё возвращается.
func (m *model) exit() tea.Cmd {
	if m.keep != nil {
		m.revert()
	}
	m.quit = true
	return tea.Quit
}
