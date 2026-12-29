package main

import (
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"mos/internal/theme"
)

// tab — вкладка окна.
type tab int

const (
	tabOut tab = iota
	tabIn
	tabApps
	tabCard
	nTabs
)

// Списки под линией вкладок: у output и input — только devices, у apps —
// playback и recording, у card — cards и profiles (профили карты, выбранной
// в cards). Переключает Tab.
const (
	subDevices   = 0
	subPlayback  = 0
	subRecording = 1
	subCards     = 0
	subProfiles  = 1
)

// menuKind — что выбирают в меню.
type menuKind int

const (
	menuDevice  menuKind = iota // устройство: по умолчанию (строчная) или куда перевести поток (apps)
	menuPort                    // порт устройства (F)
	menuProfile                 // профиль карты (Enter в списке cards)
	menuRestore                 // что помнить о приложениях (F на apps): не закрывается после выбора
)

// menu — открытое меню. Буква или цифра пункта срабатывает сразу.
// Меню помнит сам пункт, а не номер строки: пока оно открыто, список может
// измениться.
type menu struct {
	kind   menuKind
	sel    string   // выбранный пункт (menuItem.id)
	nums   []string // какой пункт под какой цифрой: при открытом меню цифры не меняются
	out    bool     // menuDevice: выходы или входы
	stream string   // menuDevice из apps: ключ потока; «» — выбрать устройство по умолчанию
	dev    string   // menuPort: имя устройства
	card   string   // menuProfile: имя карты
}

type (
	snapMsg struct {
		s   snapshot
		err error
		gen int // номер действия, после которого снимок запрошен
	}
	changedMsg struct{}
	failMsg    struct{ err error }
	restoreMsg struct {
		r   restoreSetting
		err error
	}
	pulseMsg time.Time
	retryMsg struct{} // звук не прочитался — попробовать снова
)

const (
	// LoadRetry — через сколько снова читать звук, если не вышло.
	LoadRetry = 2 * time.Second
	// LostGuard — сколько не слушать клавиши, когда вещь под курсором
	// пропала: они предназначались ей, а не соседней.
	LostGuard = 500 * time.Millisecond
	// HeldGuard — и ещё столько после каждой пропущенной: клавишу держат.
	HeldGuard = 150 * time.Millisecond
)

type model struct {
	b backend

	snap    snapshot
	loaded  bool
	loadErr string // не читается звук вообще
	actErr  string // последняя команда не прошла
	loading bool   // снимок в пути
	retry   bool   // ждём LoadRetry
	dirty   bool   // пока он шёл, что-то ещё поменялось
	actGen  int    // сколько действий сделано: снимок, запрошенный раньше последнего, устарел

	window bool // своё окно (--window)

	tab tab
	sub [nTabs]int
	// cur и sel — строка под курсором в каждом списке и её ключ (имя
	// устройства, карты, номер потока): курсор держится за вещь, когда
	// порядок меняется.
	cur [nTabs][2]int
	sel [nTabs][2]string
	row int // строчный вид: 0 — out, 1 — in

	menu     *menu
	ask      string    // ключ потока с вопросом «reset to 100 %?»
	balance  bool      // правим баланс (B)
	balRef   []uint32  // громкость до правки баланса
	balAt    time.Time // когда начали: от этого — мигание отметки
	monitors bool      // показывать мониторы выходов среди входов (V)

	// shape — последняя ненулевая громкость каналов: из нуля возвращаемся с
	// тем же балансом.
	shape map[string][]uint32

	lostAt     time.Time // когда вещь под курсором пропала
	guardUntil time.Time // до этого клавиши не слушаем (LostGuard)
	pressAt    time.Time // последнее принятое нажатие, не повтор

	restore    restoreSetting
	restoreOK  bool
	restoreErr string

	help     bool
	releases bool

	width, height int
	st            theme.Styles
	now           time.Time
	ticking       bool
	quit          bool

	startMeter func(src string, gen int) *meter // запустить индикатор уровня; nil — без него (тесты)

	mtr     *meter
	mgen    int
	mfailed string // источник, на котором индикатор не запустился
	lvl     level

	cache *frameCache // последний кадр (View)
}

func newModel(b backend) model {
	return model{b: b, st: theme.New(), lvl: silent(), cache: &frameCache{}, loading: true} // первый снимок просит Init
}

func (m model) Init() tea.Cmd {
	cmds := []tea.Cmd{tea.RequestBackgroundColor, m.load(), m.waitChange(), m.waitFail()}
	if m.window {
		cmds = append(cmds, m.loadRestore()) // строка restore на вкладке apps
	}
	return tea.Batch(cmds...)
}

func (m model) load() tea.Cmd {
	b, gen := m.b, m.actGen
	return func() tea.Msg {
		s, err := b.load()
		return snapMsg{s, err, gen}
	}
}

func (m model) waitChange() tea.Cmd {
	b := m.b
	return func() tea.Msg {
		if !b.changed() {
			return nil
		}
		return changedMsg{}
	}
}

func (m model) waitFail() tea.Cmd {
	b := m.b
	return func() tea.Msg { return failMsg{b.failed()} }
}

func (m model) loadRestore() tea.Cmd {
	b := m.b
	return func() tea.Msg {
		r, err := b.restore()
		return restoreMsg{r, err}
	}
}

// reload — перечитать снимок; если он уже в пути — ещё раз после него.
func (m *model) reload() tea.Cmd {
	if m.loading {
		m.dirty = true
		return nil
	}
	m.loading = true
	return m.load()
}

// do — команда системе. Снимок тут же правится так, как будет после неё,
// чтобы клавиши, нажатые подряд, считались от нового значения.
func (m *model) do(a action) {
	m.actGen++
	m.actErr = ""
	m.b.send(a)
}

// ── выбор ─────────────────────────────────────────────────────────────

// devices — устройства в списке вкладки (выходы или входы).
func (m model) devices(out bool) []device {
	if out {
		return m.snap.sinks
	}
	return m.snap.inputs(m.monitors)
}

func (m model) streams() []stream {
	if m.sub[tabApps] == subRecording {
		return m.snap.record
	}
	return m.snap.playback
}

// keys — ключи строк текущего списка окна.
func (m model) keysOf(t tab, sub int) []string {
	var keys []string
	switch {
	case t == tabApps:
		list := m.snap.playback
		if sub == subRecording {
			list = m.snap.record
		}
		for _, s := range list {
			keys = append(keys, s.key())
		}
	case t == tabCard && sub == subCards:
		for _, c := range m.snap.cards {
			keys = append(keys, c.name)
		}
	case t == tabCard:
		if c, ok := m.snap.card(m.sel[tabCard][subCards]); ok {
			for _, p := range c.profiles {
				keys = append(keys, p.name)
			}
		}
	case sub == subDevices:
		for _, d := range m.devices(t == tabOut) {
			keys = append(keys, d.name)
		}
	}
	return keys
}

// follow — курсор каждого списка — на свою вещь (порядок мог смениться).
// Её нет: у устройств — на то, что по умолчанию, в остальных списках — на ту
// же позицию.
func (m *model) follow() {
	for t := range nTabs {
		for sub := range 2 {
			keys := m.keysOf(t, sub)
			c := slices.Index(keys, m.sel[t][sub])
			if c < 0 && (t == tabOut || t == tabIn) && sub == subDevices {
				c = m.defaultRow(t == tabOut, keys)
			} else if c < 0 {
				c = max(min(m.cur[t][sub], len(keys)-1), 0)
			}
			m.cur[t][sub], m.sel[t][sub] = c, ""
			if c >= 0 && c < len(keys) {
				m.sel[t][sub] = keys[c]
			}
		}
	}
}

// defaultRow — строка устройства по умолчанию среди keys. Его в списке нет
// (вход по умолчанию — монитор) — первая. -1 — никакая: по умолчанию ещё
// записано то, что пропало, новое WirePlumber назовёт через миг.
func (m model) defaultRow(out bool, keys []string) int {
	name := m.snap.defSrc
	if out {
		name = m.snap.defSink
	}
	if i := slices.Index(keys, name); i >= 0 {
		return i
	}
	if _, ok := m.snap.device(out, name); !ok && name != "" && m.loaded {
		return -1
	}
	return 0
}

// target — к чему относятся клавиши: имя устройства или ключ строки.
func (m model) target() string {
	if m.window && !m.deviceTab() {
		return m.sel[m.tab][m.sub[m.tab]]
	}
	d, _ := m.shownDevice()
	return d.name
}

// lost — вещь, которую правили, пропала: вопрос, меню и правка баланса
// закрываются, а клавиши, нажатые для неё, соседней не достаются.
func (m *model) lost() {
	m.ask, m.balance = "", false
	m.lostAt = time.Now()
	m.guardUntil = m.lostAt.Add(LostGuard)
}

// blocked — нажатие предназначалось пропавшей вещи (lost): оно пришло сразу
// после или это повтор клавиши, которую нажали ещё до того.
func (m *model) blocked(msg tea.KeyPressMsg) bool {
	now := time.Now()
	if now.Before(m.guardUntil) || (msg.IsRepeat && m.pressAt.Before(m.lostAt)) {
		if g := now.Add(HeldGuard); g.After(m.guardUntil) {
			m.guardUntil = g
		}
		return true
	}
	if !msg.IsRepeat {
		m.pressAt = now
	}
	return false
}

func (m *model) moveCursor(d int) {
	t, sub := m.tab, m.sub[m.tab]
	keys := m.keysOf(t, sub)
	if len(keys) == 0 {
		return
	}
	c := min(max(m.cur[t][sub]+d, 0), len(keys)-1)
	m.cur[t][sub], m.sel[t][sub] = c, keys[c]
	m.ask = ""
	if t == tabCard && sub == subCards {
		m.profileToActive()
	}
}

// profileToActive — курсор списка profiles — на активный профиль карты.
func (m *model) profileToActive() {
	if c, ok := m.snap.card(m.sel[tabCard][subCards]); ok {
		m.sel[tabCard][subProfiles] = c.active
		m.follow()
	}
}

// deviceTab — вкладка про устройство: output или input.
func (m model) deviceTab() bool { return m.tab == tabOut || m.tab == tabIn }

// shownDevice — устройство, о котором вкладка output или input говорит
// сверху и которое меняют клавиши: под курсором в списке devices, иначе —
// по умолчанию. В строчном виде — по умолчанию на выбранной строке.
func (m model) shownDevice() (device, bool) {
	if !m.window {
		return m.snap.defaultDevice(m.row == 0)
	}
	out := m.tab == tabOut
	if !m.deviceTab() {
		return device{}, false
	}
	if m.sub[m.tab] == subDevices {
		if d, ok := m.snap.device(out, m.sel[m.tab][subDevices]); ok {
			return d, true
		}
	}
	return m.snap.defaultDevice(out)
}

// shownStream — поток под курсором на вкладке apps.
func (m model) shownStream() (stream, bool) {
	if !m.window || m.tab != tabApps {
		return stream{}, false
	}
	for _, s := range m.streams() {
		if s.key() == m.sel[tabApps][m.sub[tabApps]] {
			return s, true
		}
	}
	return stream{}, false
}

// shownCard — карта под курсором в списке cards (вкладка card).
func (m model) shownCard() (card, bool) {
	if !m.window || m.tab != tabCard {
		return card{}, false
	}
	return m.snap.card(m.sel[tabCard][subCards])
}

// shownProfile — профиль под курсором в списке profiles.
func (m model) shownProfile() (card, profile, bool) {
	c, ok := m.shownCard()
	if !ok || m.sub[tabCard] != subProfiles {
		return card{}, profile{}, false
	}
	for _, p := range c.profiles {
		if p.name == m.sel[tabCard][subProfiles] {
			return c, p, true
		}
	}
	return card{}, profile{}, false
}

// ── правка снимка после команды ───────────────────────────────────────

// shapeKey — ключ громкости в model.shape.
func (d device) shapeKey() string { return devKindWord(d.out) + " " + d.name }
func (s stream) shapeKey() string { return streamKindWord(s.out) + " " + s.key() }

// remember — запомнить соотношение каналов, пока оно есть: у нулевой
// громкости его нет.
func (m *model) remember() {
	shape := map[string][]uint32{}
	add := func(key string, vol []uint32) {
		if vol = m.shaped(key, vol); peakVol(vol) > 0 {
			shape[key] = vol
		}
	}
	for _, list := range [][]device{m.snap.sinks, m.snap.sources} {
		for _, d := range list {
			add(d.shapeKey(), d.vol)
		}
	}
	for _, list := range [][]stream{m.snap.playback, m.snap.record} {
		for _, s := range list {
			add(s.shapeKey(), s.vol)
		}
	}
	m.shape = shape
}

// shaped — громкость, у которой видно соотношение каналов: сама vol, а у
// нулевой — последняя ненулевая.
func (m model) shaped(key string, vol []uint32) []uint32 {
	if old := m.shape[key]; peakVol(vol) == 0 && len(old) == len(vol) {
		return old
	}
	return vol
}

func (m *model) patchDevice(d device) {
	list := &m.snap.sources
	if d.out {
		list = &m.snap.sinks
	}
	for i := range *list {
		if (*list)[i].name == d.name {
			(*list)[i] = d
		}
	}
	m.remember()
}

func (m *model) patchStream(s stream) {
	list := &m.snap.record
	if s.out {
		list = &m.snap.playback
	}
	for i := range *list {
		if (*list)[i].index == s.index {
			(*list)[i] = s
		}
	}
	m.remember()
}

// ── Update ────────────────────────────────────────────────────────────

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if _, ok := msg.(meterMsg); !ok {
		m.cache = &frameCache{} // показание индикатора меняет в кадре только его самого
	}
	mm, cmd := m.update(msg)
	m = mm.(model)
	if m.quit {
		m.mtr.stop()
		return m, cmd
	}
	// Сначала команды (они меняют m), потом сама m.
	cmds := tea.Batch(cmd, m.syncMeter(), m.tick())
	return m, cmds
}

func (m model) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.BackgroundColorMsg:
		m.st = theme.ForBackground(msg.Color)

	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height

	case tea.KeyboardEnhancementsMsg:
		m.releases = msg.SupportsEventTypes()

	case snapMsg:
		m.loading = false
		var cmds []tea.Cmd
		switch {
		case msg.err != nil:
			m.loadErr = msg.err.Error()
			if m.menu != nil || m.ask != "" || m.balance {
				m.menu = nil
				m.lost()
			}
			if !m.retry {
				m.retry = true
				cmds = append(cmds, tea.Tick(LoadRetry, func(time.Time) tea.Msg { return retryMsg{} }))
			}
		case msg.gen < m.actGen:
			m.dirty = true // запрошен до последней команды — в нём старое
		default:
			m.apply(msg.s)
		}
		if m.dirty {
			m.dirty = false
			cmds = append(cmds, m.reload())
		}
		return m, tea.Batch(cmds...)

	case changedMsg:
		return m, tea.Batch(m.reload(), m.waitChange())

	case retryMsg:
		m.retry = false
		if m.loadErr != "" {
			return m, m.reload()
		}

	case failMsg:
		if msg.err == nil {
			return m, nil // связь закрыта
		}
		m.actErr = msg.err.Error()
		cmds := []tea.Cmd{m.reload(), m.waitFail()}
		if m.window {
			cmds = append(cmds, m.loadRestore()) // могла не пройти и эта настройка
		}
		return m, tea.Batch(cmds...)

	case restoreMsg:
		m.restore, m.restoreOK = msg.r, msg.err == nil
		m.restoreErr = ""
		if msg.err != nil {
			m.restoreErr = msg.err.Error()
		}

	case meterMsg:
		if m.mtr != nil && msg.gen == m.mgen {
			m.lvl = m.lvl.add(msg.p, time.Now())
			return m, m.mtr.wait()
		}

	case meterDoneMsg:
		if m.mtr != nil && msg.gen == m.mgen {
			src := m.mtr.src
			m.mfailed, m.mtr, m.lvl = src, nil, silent()
			return m, tea.Tick(MeterRetry, func(time.Time) tea.Msg { return meterRetryMsg{src} })
		}

	case meterRetryMsg:
		if m.mfailed == msg.src {
			m.mfailed = "" // syncMeter запустит его снова
		}

	case pulseMsg:
		m.now = time.Time(msg)
		if !m.animating() {
			m.ticking = false
			return m, nil
		}
		return m, blinkTick()

	case tea.KeyReleaseMsg:
		if m.help && m.releases && theme.Key(tea.KeyPressMsg(msg)) == "h" {
			m.help = false
		}

	case tea.KeyPressMsg:
		return m.key(msg)
	}
	return m, nil
}

// apply — новый снимок s.
func (m *model) apply(s snapshot) {
	first, before := !m.loaded, m.target()
	m.snap, m.loadErr = s, ""
	if first {
		m.sel[tabOut][subDevices] = s.defSink
		m.sel[tabIn][subDevices] = s.defSrc
	}
	m.follow()
	m.loaded = true
	if first {
		m.profileToActive()
	}
	m.remember()
	m.syncMenu()
	if m.ask != "" && m.ask != m.sel[tabApps][m.sub[tabApps]] {
		m.ask = ""
	}
	if !first && before != "" && m.target() != before {
		m.lost()
	}
	if m.balance {
		if _, ok := m.balanceTarget(); !ok {
			m.balance = false
		}
	}
}

// syncMenu — меню после нового снимка: новые пункты получают следующие
// цифры; пропал выбранный пункт или сама вещь — меню закрывается.
func (m *model) syncMenu() {
	if m.menu == nil {
		return
	}
	items := m.menuItems()
	if menuIndex(items, m.menu.sel) < 0 {
		m.menu = nil
		m.lost()
		return
	}
	m.menu.number(items)
}

func blinkTick() tea.Cmd {
	return tea.Every(theme.PulseFrame, func(t time.Time) tea.Msg { return pulseMsg(t) })
}

// animating — нужен ли таймер мигания: мигает только отметка баланса,
// пока его правят.
func (m model) animating() bool { return m.balance }

func (m *model) tick() tea.Cmd {
	if m.ticking || !m.animating() {
		return nil
	}
	m.ticking, m.now = true, time.Now()
	return blinkTick()
}

// ── индикатор уровня ──────────────────────────────────────────────────

// meterSource — откуда сейчас нужен индикатор уровня; «» — ниоткуда.
func (m model) meterSource() string {
	if m.startMeter == nil || !m.window || !m.loaded || !m.deviceTab() {
		return ""
	}
	d, ok := m.shownDevice()
	if !ok || d.mute || d.unplugged() {
		return ""
	}
	if d.out {
		if len(m.snap.streamsOn(d)) == 0 {
			return "" // тишина: незачем будить устройство
		}
		return d.monitor
	}
	return d.name
}

// syncMeter — запустить, сменить или остановить parec под нужный источник.
func (m *model) syncMeter() tea.Cmd {
	want := m.meterSource()
	if m.mtr != nil && m.mtr.src == want {
		return nil
	}
	if m.mtr != nil {
		m.mtr.stop()
		m.mtr, m.lvl = nil, silent()
	}
	if want == "" || want == m.mfailed {
		if want != m.mfailed {
			m.mfailed = ""
		}
		return nil
	}
	m.mgen++
	m.mtr = m.startMeter(want, m.mgen)
	return m.mtr.wait()
}

// ── клавиши ───────────────────────────────────────────────────────────

func (m model) key(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	k := theme.Key(msg)
	if k == "ctrl+c" {
		return m.exit()
	}
	if m.blocked(msg) {
		return m, nil
	}
	if k == "backspace" {
		k = "esc" // полей ввода нет: Backspace — то же, что Esc
	}
	if m.ask != "" {
		return m.askKey(k)
	}
	if m.balance {
		return m.balanceKey(k)
	}
	if m.menu != nil {
		return m.menuKey(k)
	}
	if k == "q" || k == "esc" {
		return m.exit()
	}
	if k == "h" {
		m.help = !m.help || m.releases // без сообщений об отпускании — переключатель
		return m, nil
	}
	if !m.loaded || m.loadErr != "" {
		return m, nil // сервер молчит: на экране старое, менять нечего
	}
	m.actErr = ""
	switch {
	case isUp(k):
		return m.volumeKey(+VolumeStep, msg.IsRepeat)
	case isDown(k):
		return m.volumeKey(-VolumeStep, msg.IsRepeat)
	case k == "m":
		return m.muteKey()
	}
	if !m.window {
		return m.inlineKey(k)
	}
	return m.windowKey(k)
}

// isUp и isDown — клавиши громкости: + (с Shift и без — это одна клавиша),
// −, и они же на цифровом блоке.
func isUp(k string) bool {
	return k == "+" || k == "=" || k == "shift+=" || k == "shift++" || k == "kp+" || k == "kpplus"
}

func isDown(k string) bool {
	return k == "-" || k == "_" || k == "shift+-" || k == "kp-" || k == "kpminus"
}

func (m model) inlineKey(k string) (tea.Model, tea.Cmd) {
	switch k {
	case "up", "k":
		m.row = 0
	case "down", "j":
		m.row = 1
	case "enter", "f":
		m.openMenu(menu{kind: menuDevice, out: m.row == 0})
	}
	return m, nil
}

func (m model) windowKey(k string) (tea.Model, tea.Cmd) {
	switch k {
	case "1", "2", "3", "4":
		m.tab = tab(k[0] - '1')
		m.ask = ""
	case "left":
		m.tab = (m.tab + nTabs - 1) % nTabs
		m.ask = ""
	case "right":
		m.tab = (m.tab + 1) % nTabs
		m.ask = ""
	case "tab":
		if m.tab == tabApps || m.tab == tabCard {
			m.sub[m.tab] = 1 - m.sub[m.tab]
			m.ask = ""
		}
		if m.tab == tabCard && m.sub[tabCard] == subProfiles {
			m.profileToActive()
		}
	case "up", "k":
		m.moveCursor(-1)
	case "down", "j":
		m.moveCursor(+1)
	case "enter":
		return m.enterKey()
	case "b":
		if t, ok := m.balanceTarget(); ok {
			m.balance, m.balAt, m.balRef = true, time.Now(), t.vol
		}
	case "f":
		return m.settingsKey()
	case "v":
		if m.tab == tabIn {
			m.monitors = !m.monitors
			m.follow()
		}
	case "r":
		if s, ok := m.shownStream(); ok {
			m.ask = s.key()
		}
	}
	return m, nil
}

// enterKey — Enter в окне: устройство — по умолчанию, карта — меню
// профилей, профиль — сразу включить, поток — меню «куда».
func (m model) enterKey() (tea.Model, tea.Cmd) {
	switch {
	case m.tab == tabApps:
		if s, ok := m.shownStream(); ok {
			m.openMenu(menu{kind: menuDevice, out: s.out, stream: s.key()})
		}
	case m.tab == tabCard && m.sub[tabCard] == subCards:
		if c, ok := m.shownCard(); ok {
			m.openMenu(menu{kind: menuProfile, card: c.name})
		}
	case m.tab == tabCard:
		if c, p, ok := m.shownProfile(); ok {
			m.switchProfile(c, p.name)
		}
	default:
		if d, ok := m.shownDevice(); ok && !m.snap.isDefault(d) {
			m.do(setDefault(d))
			if d.out {
				m.snap.defSink = d.name
			} else {
				m.snap.defSrc = d.name
			}
		}
	}
	return m, nil
}

// settingsKey — F: у устройства — меню портов (если их больше одного), у
// приложений — что WirePlumber помнит о них.
func (m model) settingsKey() (tea.Model, tea.Cmd) {
	if m.tab == tabApps {
		m.openMenu(menu{kind: menuRestore})
		return m, m.loadRestore()
	}
	if m.tab == tabCard && m.sub[tabCard] == subCards { // список профилей — и по Enter, и по F
		return m.enterKey()
	}
	if !m.deviceTab() {
		return m, nil
	}
	if d, ok := m.shownDevice(); ok && len(d.ports) > 1 {
		m.openMenu(menu{kind: menuPort, dev: d.name})
	}
	return m, nil
}

// volumeKey — громкость того, что показано, на шаг вверх или вниз. held —
// клавишу держат: тогда громкость растёт только до 100 %, выше — отдельным
// нажатием на каждый шаг.
func (m model) volumeKey(d int, held bool) (tea.Model, tea.Cmd) {
	next := func(key string, vol []uint32) ([]uint32, bool) {
		p := percent(vol)
		if held && d > 0 && p >= 100 {
			return vol, false
		}
		return withPercent(m.shaped(key, vol), step(p, d)), true
	}
	if s, ok := m.shownStream(); ok {
		if s.vol, ok = next(s.shapeKey(), s.vol); ok {
			m.do(setStreamVolume(s, s.vol))
			m.patchStream(s)
		}
		return m, nil
	}
	if m.window && !m.deviceTab() {
		return m, nil
	}
	if dev, ok := m.shownDevice(); ok {
		if dev.vol, ok = next(dev.shapeKey(), dev.vol); ok {
			m.do(setDevVolume(dev, dev.vol))
			m.patchDevice(dev)
		}
	}
	return m, nil
}

func (m model) muteKey() (tea.Model, tea.Cmd) {
	if s, ok := m.shownStream(); ok {
		s.mute = !s.mute
		m.do(setStreamMute(s, s.mute))
		m.patchStream(s)
		return m, nil
	}
	if m.window && !m.deviceTab() {
		return m, nil
	}
	if d, ok := m.shownDevice(); ok {
		d.mute = !d.mute
		m.do(setDevMute(d, d.mute))
		m.patchDevice(d)
	}
	return m, nil
}

// balanced — то, чей баланс правят: ключ в shape, громкость (у нулевой —
// прежняя, см. shaped) и каналы.
type balanced struct {
	key   string
	vol   []uint32
	chans []string
}

func (m model) balanceTarget() (balanced, bool) {
	if s, ok := m.shownStream(); ok {
		return balanced{s.shapeKey(), m.shaped(s.shapeKey(), s.vol), s.channels}, hasBalance(s.channels)
	}
	if !m.window || !m.deviceTab() {
		return balanced{}, false
	}
	d, ok := m.shownDevice()
	return balanced{d.shapeKey(), m.shaped(d.shapeKey(), d.vol), d.channels},
		ok && d.out && hasBalance(d.channels) // у входов баланса не показываем
}

// balanceKey — правка баланса: ←→ (и +−) двигают, C — в центр, Enter,
// Esc и B — готово. Каждый шаг сразу уходит системе.
func (m model) balanceKey(k string) (tea.Model, tea.Cmd) {
	var to func(b float64) float64
	switch {
	case k == "left" || isDown(k):
		to = func(b float64) float64 { return b - BalanceStep }
	case k == "right" || isUp(k):
		to = func(b float64) float64 { return b + BalanceStep }
	case k == "c":
		to = func(float64) float64 { return 0 }
	case k == "enter" || k == "esc" || k == "b" || k == "q":
		m.balance = false
		return m, nil
	case k == "h":
		m.help = !m.help || m.releases
		return m, nil
	default:
		return m, nil
	}
	t, ok := m.balanceTarget()
	if !ok {
		return m, nil
	}
	b := math.Round(to(balance(t.vol, t.chans))/BalanceStep) * BalanceStep
	vol := withBalance(t.vol, m.balRef, t.chans, b)
	if s, ok := m.shownStream(); ok {
		if peakVol(s.vol) == 0 {
			m.shape[t.key] = vol // звука нет и не будет: баланс — на потом
			return m, nil
		}
		s.vol = vol
		m.do(setStreamVolume(s, s.vol))
		m.patchStream(s)
		return m, nil
	}
	if d, ok := m.shownDevice(); ok {
		if peakVol(d.vol) == 0 {
			m.shape[t.key] = vol
			return m, nil
		}
		d.vol = vol
		m.do(setDevVolume(d, d.vol))
		m.patchDevice(d)
	}
	return m, nil
}

// askKey — вопрос «reset to 100 %?» у потока: Enter — сбросить громкость, звук и
// привязку к устройству, любая другая клавиша — только снять вопрос.
func (m model) askKey(k string) (tea.Model, tea.Cmd) {
	key := m.ask
	m.ask = ""
	if k != "enter" {
		return m, nil
	}
	s, ok := m.shownStream()
	if !ok || s.key() != key {
		return m, nil
	}
	s.vol, s.mute = withPercent(make([]uint32, len(s.vol)), 100), false
	m.do(setStreamVolume(s, s.vol))
	m.do(setStreamMute(s, false))
	if m.snap.pinnedStream(s) {
		m.do(unpin(s, "target.object"))
		m.do(unpin(s, "target.node"))
		delete(m.snap.pinned, s.node())
	}
	m.patchStream(s)
	return m, nil
}

// exit — выйти: строчный вид стирается, окно закрывается.
func (m model) exit() (tea.Model, tea.Cmd) {
	m.quit = true
	return m, tea.Quit
}

// ── меню ──────────────────────────────────────────────────────────────

// followItem — пункт «follow default» в меню «move to».
const followItem = "@default"

// menuItem — пункт меню: что это (имя устройства, порта, профиля), клавиша,
// глиф, подпись, пояснение справа.
type menuItem struct {
	id    string
	key   string // «1»…«9» или буква; «» — только стрелками
	state theme.State
	dim   bool
	label string
	note  string
	cur   bool // выбранное сейчас
}

// menuItems — пункты открытого меню.
func (m model) menuItems() []menuItem {
	if m.menu == nil {
		return nil
	}
	var items []menuItem
	num := func(id string) string {
		if i := slices.Index(m.menu.nums, id); i >= 0 && i < 9 {
			return strconv.Itoa(i + 1)
		}
		return ""
	}
	switch m.menu.kind {
	case menuDevice:
		cur := ""
		if m.menu.stream != "" {
			s, ok := m.findStream(m.menu.stream)
			if !ok {
				return nil
			}
			if d, ok := m.snap.deviceAt(s.out, s.dev); ok {
				cur = d.name
			}
			it := menuItem{id: followItem, key: "0", label: "follow default", state: theme.Inactive}
			if m.snap.routeWord(s) == "follows default" {
				it.state, it.cur = theme.Active, true
			}
			if d, ok := m.snap.defaultDevice(s.out); ok {
				it.note = devName(d)
			}
			items = append(items, it)
		} else if d, ok := m.snap.defaultDevice(m.menu.out); ok {
			cur = d.name
		}
		for _, d := range m.menuDevices(m.menu.out) {
			it := m.deviceItem(num(d.name), d, cur)
			if it.cur && m.menu.stream != "" && !items[0].cur { // поток переведён сюда сам, не вслед за default
				it.note = "current"
			}
			items = append(items, it)
		}
	case menuPort:
		d, ok := m.snap.device(m.tab == tabOut, m.menu.dev)
		if !ok {
			return nil
		}
		for _, p := range d.ports {
			it := menuItem{id: p.name, key: num(p.name), label: strings.ToLower(p.desc), state: theme.Inactive, cur: p.name == d.port}
			if it.cur {
				it.state = theme.Active
			}
			if p.avail == availNo {
				it.dim, it.note = true, "unplugged"
			}
			items = append(items, it)
		}
	case menuProfile:
		c, ok := m.snap.card(m.menu.card)
		if !ok {
			return nil
		}
		for _, p := range c.profiles {
			it := menuItem{id: p.name, key: num(p.name), label: p.desc, state: theme.Inactive, cur: p.name == c.active}
			if it.cur {
				it.state = theme.Active
			}
			if !p.avail {
				it.dim, it.note = true, "unavailable"
			}
			items = append(items, it)
		}
	case menuRestore:
		item := func(key, label string, on bool, note string) menuItem {
			it := menuItem{id: key, key: key, label: label, note: "off", state: theme.Inactive}
			if on {
				it.note, it.state = "on", theme.Active
			}
			if !m.restoreOK {
				it.note, it.dim = "—", true
			}
			it.note += " · " + note
			return it
		}
		items = append(items,
			item("v", "volume", m.restore.props, "volume and mute kept per app"),
			item("o", "output", m.restore.target, "output device kept per app"))
	}
	return items
}

// menuDevices — устройства в меню выбора: выходы или входы без мониторов.
func (m model) menuDevices(out bool) []device {
	if out {
		return m.snap.sinks
	}
	return m.snap.inputs(false)
}

func (m model) deviceItem(key string, d device, cur string) menuItem {
	return menuItem{id: d.name, key: key, state: m.snap.devState(d), dim: d.unplugged(), label: fullName(d),
		note: m.snap.stateWord(d), cur: d.name == cur}
}

func (m model) findStream(key string) (stream, bool) {
	for _, list := range [][]stream{m.snap.playback, m.snap.record} {
		for _, s := range list {
			if s.key() == key {
				return s, true
			}
		}
	}
	return stream{}, false
}

// openMenu — открыть меню mn на текущем значении. Выбирать не из чего — не
// открывать.
func (m *model) openMenu(mn menu) {
	m.menu = &mn
	items := m.menuItems()
	if len(items) == 0 {
		m.menu = nil
		return
	}
	mn.sel = items[0].id
	for _, it := range items {
		if it.cur {
			mn.sel = it.id
			break
		}
	}
	mn.number(items)
}

// number — раздать цифры пунктам, у которых их ещё нет.
func (mn *menu) number(items []menuItem) {
	for _, it := range items {
		if it.id != followItem && !slices.Contains(mn.nums, it.id) {
			mn.nums = append(mn.nums, it.id)
		}
	}
}

// menuIndex — на какой строке пункт id; -1 — его нет.
func menuIndex(items []menuItem, id string) int {
	return slices.IndexFunc(items, func(it menuItem) bool { return it.id == id })
}

// menuKey — ↑↓ — выбрать, Enter — выполнить выбранный, клавиша пункта —
// выполнить сразу, Esc — закрыть.
func (m model) menuKey(k string) (tea.Model, tea.Cmd) {
	items := m.menuItems()
	at := menuIndex(items, m.menu.sel)
	switch k {
	case "esc", "q":
		m.menu = nil
		return m, nil
	case "h":
		m.help = !m.help || m.releases
		return m, nil
	case "up", "k":
		if at >= 0 {
			m.menu.sel = items[(at+len(items)-1)%len(items)].id
		}
		return m, nil
	case "down", "j":
		if at >= 0 {
			m.menu.sel = items[(at+1)%len(items)].id
		}
		return m, nil
	case "enter":
		if at >= 0 {
			return m.pick(m.menu.sel)
		}
		return m, nil
	}
	for _, it := range items {
		if it.key != "" && it.key == k {
			return m.pick(it.id)
		}
	}
	return m, nil
}

// pick — выполнить пункт id открытого меню.
func (m model) pick(id string) (tea.Model, tea.Cmd) {
	mn := *m.menu
	if mn.kind != menuRestore {
		m.menu = nil // меню действий закрывается, настроек — нет
	}
	switch mn.kind {
	case menuDevice:
		if mn.stream != "" {
			m.route(mn.stream, id)
			return m, nil
		}
		if d, ok := m.snap.device(mn.out, id); ok && !m.snap.isDefault(d) {
			m.do(setDefault(d))
			if d.out {
				m.snap.defSink = d.name
			} else {
				m.snap.defSrc = d.name
			}
		}
	case menuPort:
		if d, ok := m.snap.device(m.tab == tabOut, mn.dev); ok && id != d.port {
			m.do(setPort(d, id))
			d.port = id
			m.patchDevice(d)
		}
	case menuProfile:
		if c, ok := m.snap.card(mn.card); ok {
			m.switchProfile(c, id)
		}
	case menuRestore:
		m.menu.sel = id
		if !m.restoreOK {
			return m, nil
		}
		if id == "v" {
			m.restore.props = !m.restore.props
			m.do(setRestore("props", m.restore.props))
		} else {
			m.restore.target = !m.restore.target
			m.do(setRestore("target", m.restore.target))
		}
	}
	return m, nil
}

// route — перевести поток key на устройство name (followItem — пусть снова
// идёт за устройством по умолчанию; громкость при этом та же).
func (m *model) route(key, name string) {
	s, ok := m.findStream(key)
	if !ok {
		return
	}
	pinned := maps.Clone(m.snap.pinned)
	if pinned == nil {
		pinned = map[int]bool{}
	}
	if name == followItem {
		if m.snap.routeWord(s) == "follows default" {
			return
		}
		m.do(followDefault(s))
		pinned[s.node()] = false
		if d, ok := m.snap.defaultDevice(s.out); ok {
			s.dev = d.index
		}
	} else {
		d, ok := m.snap.device(s.out, name)
		if !ok || s.dev == d.index {
			return
		}
		m.do(moveStream(s, d))
		pinned[s.node()] = true
		s.dev = d.index
	}
	m.snap.pinned = pinned
	m.patchStream(s)
}

// switchProfile — включить профиль p карты c (если он не включён), курсор
// списка profiles — на него.
func (m *model) switchProfile(c card, p string) {
	if p == c.active {
		return
	}
	m.do(setProfile(c, p))
	for j := range m.snap.cards {
		if m.snap.cards[j].name == c.name {
			m.snap.cards[j].active = p
		}
	}
	if m.sel[tabCard][subCards] == c.name {
		m.profileToActive()
	}
}
