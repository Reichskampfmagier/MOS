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
	ready time.Time // когда sway принял изменение; до этого Enter не в счёт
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
	deskMenu bool // меню рабочих столов вместо таблицы
	drow     int  // строка в нём

	status string
	isErr  bool

	be      *backend // настоящие мониторы; nil — макет
	pending int      // сколько команд ещё выполняется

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

// newLiveModel — окно с настоящими мониторами.
func newLiveModel(s monitorSet, ws desks, be *backend) model {
	m := newModel([]monitorSet{s}, 0)
	m.ws, m.be = ws, be
	return m
}

func (m *model) cur() *monitorSet { return &m.sets[m.set] }

func (m model) Init() tea.Cmd {
	if m.be == nil {
		return tea.RequestBackgroundColor
	}
	return tea.Batch(tea.RequestBackgroundColor, m.be.wait(), m.be.readBright(m.cur().Mons))
}

// run выполняет действие над мониторами; в макете — ничего.
func (m *model) run(f func() error) tea.Cmd {
	if m.be == nil {
		return nil
	}
	m.pending++
	return m.be.do(f)
}

// commit — неопасное изменение мониторов.
func (m *model) commit() tea.Cmd {
	s, ws := m.cur().clone(), m.ws
	return m.run(func() error { return put(s, ws) })
}

// commitDesks — изменились только столы.
func (m *model) commitDesks() tea.Cmd {
	s, ws := m.cur().clone(), m.ws
	return m.run(func() error { return saveDesks(s, ws) })
}

// live — sway сообщил, что у него сейчас. Другие мониторы — всё начинается
// заново; те же — окно показывает правду, если ничего не выбирают.
func (m *model) live(msg liveMsg) tea.Cmd {
	if msg.err != nil {
		m.fail(msg.err.Error())
		return nil
	}
	old, next := m.cur(), msg.set
	for i, mon := range next.Mons {
		for j, was := range old.Mons {
			if mon.ID == was.ID {
				next.Mons[i].HasBright, next.Conf[i].Bright = was.HasBright, old.Conf[j].Bright
			}
		}
	}
	if next.key() != old.key() {
		m.sets[0] = next
		m.row, m.col, m.drow, m.menu, m.move, m.keep, m.adv = 0, 0, 0, nil, nil, nil, -1
		m.ws, m.status, m.isErr = msg.ws, "monitors changed", false
		// Таймер возврата, если он заведён, остаётся: монитор мог отключиться
		// как раз от нового режима.
		m.be.forgetBright(next.Mons)
		return m.be.readBright(next.Mons)
	}
	if m.pending == 0 && m.keep == nil && m.menu == nil && m.move == nil {
		m.sets[0], m.ws = next, msg.ws
		if m.adv >= 0 {
			if !m.cur().Conf[m.row].On {
				m.adv = -1
			} else {
				m.adv = min(m.adv, len(m.advItems())-1)
			}
		}
		m.drow = min(m.drow, m.deskRows()-1)
	}
	return nil
}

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
			m.ticking = false
			cmd := m.revert()
			return m, cmd
		}
		if m.keep == nil {
			m.ticking = false
			return m, nil
		}
		return m, pulse()
	case doneMsg:
		m.pending--
		if msg.err != nil {
			m.fail(msg.err.Error())
		}
		cmd := m.be.read()
		return m, cmd
	case triedMsg:
		m.pending--
		switch {
		case msg.err != nil:
			if m.keep != nil { // не применилось — и спрашивать не о чем
				m.cur().Conf, m.keep = m.keep.was, nil
			}
			m.fail(msg.err.Error())
		case m.keep != nil:
			m.keep.ready = time.Now()
		}
		cmd := m.be.read()
		return m, cmd
	case eventMsg:
		cmd := tea.Batch(m.be.wait(), m.be.read())
		return m, cmd
	case liveMsg:
		cmd := m.live(msg)
		return m, cmd
	case brightMsg:
		for i, mon := range m.cur().Mons {
			if mon.ID == msg.id {
				m.cur().Mons[i].HasBright, m.cur().Conf[i].Bright = true, msg.percent
			}
		}
	case brightErrMsg:
		m.fail(msg.err.Error())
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
	if m.be == nil && (k == "tab" || k == "shift+tab") {
		m.plug(map[string]int{"tab": 1, "shift+tab": -1}[k])
		return nil
	}
	switch {
	case m.menu != nil:
		return m.menuKey(k)
	case m.move != nil:
		return m.moveKey(k)
	case m.deskMenu:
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
			return m.commit()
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
		return m.bright(c.Bright + BrightStep)
	case "-", "−":
		return m.bright(c.Bright - BrightStep)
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
		m.deskMenu, m.drow = true, 0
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

func (m *model) bright(v int) tea.Cmd {
	s := m.cur()
	c := &s.Conf[m.row]
	switch {
	case !c.On:
		m.fail("this monitor is off")
	case !s.Mons[m.row].HasBright:
		m.fail("no brightness control on this monitor")
	default:
		c.Bright = min(max(v, BrightMin), 100)
		if m.be != nil {
			return m.be.setBright(s.Mons[m.row].ID, c.Bright)
		}
	}
	return nil
}

// risky — изменение, после которого экран может остаться чёрным: сразу
// действует и спрашивает «keep?». Ничего не изменилось — вопроса нет.
func (m *model) risky(change func(*config)) tea.Cmd {
	s := m.cur()
	before, at := s.clone(), s.places()
	was := before.Conf
	change(&s.Conf[m.row])
	if slices.Equal(was, s.Conf) {
		return nil
	}
	s.refit(at)
	m.now = time.Now()
	m.keep = &keep{row: m.row, was: was, since: m.now}
	after := s.clone()
	var cmd tea.Cmd
	if m.be == nil {
		m.keep.ready = m.now
	} else {
		m.pending++
		cmd = m.be.try(before, after)
	}
	if m.ticking {
		return cmd
	}
	m.ticking = true
	return tea.Batch(cmd, pulse())
}

func (m *model) revert() tea.Cmd {
	m.cur().Conf, m.keep = m.keep.was, nil
	m.status, m.isErr = "back as it was", false
	was := m.cur().clone()
	return m.run(func() error { return undo(was) })
}

func (m *model) keepKey(k string, repeat bool) tea.Cmd {
	switch k {
	case "enter":
		if !repeat && !m.keep.ready.IsZero() && time.Since(m.keep.ready) >= KeepGuard {
			m.keep = nil
			s, ws := m.cur().clone(), m.ws
			return m.run(func() error { disarm(); return save(s, ws) })
		}
	case "esc":
		return m.revert()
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
			add(rateText(r), r == c.Rate, i == 0 && c.W == rec.W && c.H == rec.H, risky(func(c *config) { c.Rate = r }))
		}
	case colScale:
		all := scales
		if !slices.Contains(all, c.Scale) { // свой масштаб из настроек sway
			all = append(slices.Clone(all), c.Scale)
			slices.Sort(all)
		}
		for _, v := range all {
			add(scaleText(v), v == c.Scale, v == rec.Scale, risky(func(c *config) { c.Scale = v }))
		}
	case colRot:
		for _, r := range rotations {
			add(rotText(r), r == c.Rot && !c.Flip, false, risky(func(c *config) { c.Rot, c.Flip = r, false }))
		}
	case colBright:
		if !mon.HasBright {
			m.fail("no brightness control on this monitor")
			return
		}
		for v := 100; v > 0; v -= 10 {
			add(strconv.Itoa(v)+" %", v == c.Bright, false, func(m *model) tea.Cmd {
				return m.bright(v)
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

func (m *model) moveKey(k string) tea.Cmd {
	dirs := map[string]side{"left": left, "right": right, "up": up, "down": down}
	if d, ok := dirs[k]; ok {
		n := m.move.step(d)
		m.move = &n
		return nil
	}
	if len(k) > 6 && k[:6] == "shift+" {
		if d, ok := dirs[k[6:]]; ok {
			n := m.move.slide(d)
			m.move = &n
			return nil
		}
	}
	switch k {
	case "enter":
		m.cur().setPlaces(m.move.now)
		m.move = nil
		return m.commit()
	case "esc", "q":
		m.move = nil
	}
	return nil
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
		return m.commit()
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
		m.deskMenu = false
	case "q":
		return m.exit()
	case "up":
		m.drow = max(m.drow-1, 0)
	case "down":
		m.drow = min(m.drow+1, m.deskRows()-1)
	case "left", "right", "enter":
		switch m.drow {
		case deskMode:
			fixed := k == "right" || k == "enter" && !m.ws.Fixed
			if fixed == m.ws.Fixed {
				return nil
			}
			m.ws.Fixed = fixed
			return m.commitDesks()
		case deskSize:
			if k == "enter" {
				m.openSizes()
			}
		default:
			if k == "enter" {
				m.openBlocks(m.cur().places().order()[m.drow-deskMons])
			}
		}
	}
	return nil
}

// openSizes — выбрать размер блока. Мониторов больше, чем блоков, —
// такой размер не выбрать.
func (m *model) openSizes() {
	var items []option
	for _, size := range blockSizes {
		o := option{text: strconv.Itoa(size), now: size == m.ws.Size, pick: func(m *model) tea.Cmd {
			if m.ws.Size == size {
				return nil
			}
			m.ws.Size = size
			return m.commitDesks()
		}}
		if n := blocks(size); n < m.cur().on() {
			o.note = fmt.Sprintf("%d monitors at most", n)
			o.no = fmt.Sprintf("blocks of %d: %d monitors at most", size, n)
		}
		items = append(items, o)
	}
	m.show(items)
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
			return m.commitDesks()
		}
		items = append(items, o)
	}
	m.show(items)
}

// exit — без ответа на «keep?» всё возвращается. Окно закрывается, когда
// sway выполнил всё, что ему отправили.
func (m *model) exit() tea.Cmd {
	m.quit = true
	var last tea.Cmd
	if m.keep != nil {
		last = m.revert()
	}
	if m.be == nil {
		return tea.Quit
	}
	if last == nil {
		last = m.run(func() error { return nil })
	}
	return tea.Sequence(last, func() tea.Msg { m.be.light.Wait(); return tea.QuitMsg{} })
}
