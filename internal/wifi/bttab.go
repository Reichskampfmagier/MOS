package wifi

import (
	"errors"
	"image/color"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/godbus/dbus/v5"

	"mos/internal/bluez"
	"mos/internal/theme"
)

// Вкладка bluetooth — устройства (internal/bluez — как они живут в системе).
// Пока она открыта, весь верх окна — про Bluetooth, рядом ищутся новые
// устройства, а компьютер виден другим; ушли — всё это выключается.
//
//	 Keys      ● connected      keyboard    80%
//	 Ears      ○                headphones
//	  nearby:
//	 Speaker   ○                speaker
//	 12 unnamed
//
// Enter — подключить (незнакомое сначала сопрягается, и дальше подключается
// само) или отключить, X — забыть (вопрос «forget?», Enter).

// btClient — то, через что вкладка говорит с BlueZ (bluez.Client; в тестах —
// подделка).
type btClient interface {
	Next() bluez.State
	NextAsk() bluez.Ask
	Poke()
	Power(adapter dbus.ObjectPath, on bool) error
	Search(adapter dbus.ObjectPath, on bool) error
	Show(adapter dbus.ObjectPath, on bool) error
	Connect(d bluez.Device) error
	Cancel(dev dbus.ObjectPath) error
	Disconnect(dev dbus.ObjectPath) error
	Forget(adapter, dev dbus.ObjectPath) error
	Close()
}

// btOp — что сейчас делаем с устройством.
type btOp int

const (
	btNone btOp = iota
	btConnect
	btCancel // подключение отменили: его ошибка не интересна
	btDisconnect
	btForget
)

// btData — состояние вкладки.
type btData struct {
	c      btClient // nil — вкладки нет (мини-версия)
	loaded bool
	snap   bluez.Snapshot
	err    error // BlueZ не ответил

	busy   bool   // идёт включение или выключение
	lastOn bool   // что делали последним
	actErr string // почему не вышло; "" — всё хорошо
	note   string // ошибка поиска (в линии с вкладками)

	air     bool      // ищем устройства и видны другим
	airBusy bool      // включаем это или выключаем
	airAt   time.Time // когда пробовали последний раз

	op      map[dbus.ObjectPath]btOp
	errs    map[dbus.ObjectPath]string // ошибка в строке
	ask     dbus.ObjectPath            // строка с вопросом «forget?»
	unnamed bool                       // безымянные раскрыты

	query  *bluez.Ask // код или вопрос о сопряжении — вместо списка
	text   []rune     // вводимый код (AskEnter)
	picked time.Time  // когда вопрос появился
	bad    string     // что не так с введённым

	enabling bool       // включаем службу bluetooth
	wantOn   bool       // служба включится — включить и сам модуль
	auth     *authField // пароль системы для этого
}

func newBTData(c btClient) btData {
	return btData{c: c, op: map[dbus.ObjectPath]btOp{}, errs: map[dbus.ObjectPath]string{}}
}

type (
	btStateMsg bluez.State
	btAskMsg   bluez.Ask
	btPowerMsg struct {
		on  bool
		err error
	}
	btAirMsg struct {
		on  bool
		err error
	}
	btOpMsg struct {
		dev dbus.ObjectPath
		op  btOp
		err error
	}
	btEnableMsg  struct{ err error }
	btAirTickMsg struct{} // пора попробовать поиск снова
	// showTabMsg — попросили открыть вкладку bluetooth (команда bluetooth при
	// открытом окне).
	showTabMsg struct{}
)

// airRetry — не чаще этого пробуем снова искать и показываться, если BlueZ это
// прекратил: видимость, например, он сам снимает через три минуты.
const airRetry = 5 * time.Second

// guard — сколько вопрос не слушает клавиш: Enter, который человек уже нажимал
// в списке, не должен ни впустить чужое устройство, ни подтвердить код.
const guard = time.Second

// lowBattery — с какого заряда он показывается тревожно; уведомление
// (dist/quickshell/mos/BluetoothModel.qml) — с того же.
const lowBattery = 15

const btUnnamed = dbus.ObjectPath("bt:unnamed") // строка «12 unnamed»

// btRow — строка вкладки: устройство или «12 unnamed».
type btRow struct {
	path  dbus.ObjectPath
	dev   bluez.Device
	n     int  // сколько безымянных (строка btUnnamed)
	first bool // первая из найденных рядом: перед ней — «nearby:»
}

// rows — знакомые (подключённые — первыми), потом найденные рядом, в конце —
// безымянные.
func (b btData) rows() []btRow {
	if !b.status().on() {
		return nil
	}
	var known, near, hidden []btRow
	for _, d := range b.snap.Devices {
		r := btRow{path: d.Path, dev: d}
		switch {
		case d.Known:
			known = append(known, r)
		case d.Name != "" || b.op[d.Path] != btNone:
			near = append(near, r)
		default:
			hidden = append(hidden, r)
		}
	}
	byName := func(x, y btRow) int {
		if x.dev.Connected != y.dev.Connected {
			if x.dev.Connected {
				return -1
			}
			return 1
		}
		if c := strings.Compare(strings.ToLower(btName(x.dev)), strings.ToLower(btName(y.dev))); c != 0 {
			return c
		}
		return strings.Compare(string(x.path), string(y.path))
	}
	slices.SortFunc(known, byName)
	slices.SortFunc(near, byName)
	if len(hidden) > 0 {
		near = append(near, btRow{path: btUnnamed, n: len(hidden)})
		if b.unnamed {
			near = append(near, hidden...)
		}
	}
	if len(known) > 0 && len(near) > 0 {
		near[0].first = true
	}
	return append(known, near...)
}

// split — между знакомыми и найденными есть строка «nearby:».
func (b btData) split() bool {
	return slices.ContainsFunc(b.rows(), func(r btRow) bool { return r.first })
}

// btName — имя для показа: безымянному — адрес.
func btName(d bluez.Device) string {
	if d.Name != "" {
		return d.Name
	}
	return d.Address
}

// btAt — строка под курсором.
func (m model) btAt() (btRow, bool) {
	if r := m.bt.rows(); m.tab == tabBT && m.cursor >= 0 && m.cursor < len(r) {
		return r[m.cursor], true
	}
	return btRow{}, false
}

func (b btData) device(path dbus.ObjectPath) (bluez.Device, bool) {
	i := slices.IndexFunc(b.snap.Devices, func(d bluez.Device) bool { return d.Path == path })
	if i < 0 {
		return bluez.Device{}, false
	}
	return b.snap.Devices[i], true
}

func (b btData) connected() []bluez.Device {
	var out []bluez.Device
	for _, d := range b.snap.Devices {
		if d.Connected {
			out = append(out, d)
		}
	}
	return out
}

// errNoBT — у компьютера нет Bluetooth (или он не определился).
const errNoBT = "no bluetooth adapter"

// status — состояние Bluetooth теми же словами, что у Wi-Fi: по нему рисуются
// переключатель radio, строка state и антенна.
func (b btData) status() status {
	s := b.system()
	if b.actErr != "" {
		s.kind, s.reason = kFailed, b.actErr
	}
	return s
}

// system — что говорит сама система, без наших неудач.
func (b btData) system() status {
	a := b.snap.Adapter
	switch {
	case b.err != nil:
		return status{kind: kFailed, reason: bluez.Describe(b.err)}
	case !b.snap.Hardware && a == nil:
		return status{kind: kFailed, reason: errNoBT}
	case !b.snap.Running:
		return status{kind: kOff, reason: bluez.ErrOff.Error()}
	case a == nil && b.snap.Block.Hard:
		return status{kind: kHardOff}
	case a == nil && b.snap.Block.Soft:
		return status{kind: kOff} // модуль исчез вместе с блокировкой
	case a == nil:
		return status{kind: kFailed, reason: errNoBT}
	}
	s := status{device: a.Name, devPath: a.Path}
	switch {
	case a.Block.Hard:
		s.kind = kHardOff
	case a.Block.Soft || !a.Powered:
		s.kind = kOff
	case b.doing(btConnect):
		s.kind = kConnecting
	case b.doing(btDisconnect):
		s.kind = kDisconnecting
	case len(b.connected()) > 0:
		s.kind = kConnected
	default:
		s.kind = kIdle
	}
	return s
}

func (b btData) doing(op btOp) bool {
	for _, o := range b.op {
		if o == op {
			return true
		}
	}
	return false
}

// top — состояние для верха окна и антенны: у вкладки bluetooth — своё.
func (m model) top() (status, diag, bool) {
	if m.tab != tabBT {
		return m.status(), m.diag, m.hasDiag
	}
	s := m.bt.status()
	if s.kind == kIdle && m.bt.snap.Adapter.Discovering {
		s.kind = kConnecting // антенна пульсирует, пока ищем
	}
	return s, diag{RSSI: dbmMax, HasRSSI: true}, true // подключено — антенна горит вся
}

// btWait ждёт следующий снимок, btWaitAsk — вопрос о сопряжении.
func (m model) btWait() tea.Cmd {
	c := m.bt.c
	return func() tea.Msg { return btStateMsg(c.Next()) }
}

func (m model) btWaitAsk() tea.Cmd {
	c := m.bt.c
	return func() tea.Msg { return btAskMsg(c.NextAsk()) }
}

// btAir приводит поиск и видимость к тому, что нужно: вкладка открыта и радио
// включено — ищем и видны, иначе — нет. Одно действие за раз.
func (m *model) btAir() tea.Cmd {
	b := &m.bt
	if b.c == nil || b.airBusy || !b.loaded {
		return nil
	}
	on := b.system().on()
	want := on && m.tab == tabBT && !m.quit
	if !on {
		b.air = false // выключенный модуль и так не ищет
		return nil
	}
	if want == b.air {
		a := b.snap.Adapter
		if !want || a.Discovering && a.Discoverable || time.Since(b.airAt) < airRetry {
			return nil
		}
	}
	b.airBusy, b.airAt = true, time.Now()
	c, path := b.c, b.snap.Adapter.Path
	return func() tea.Msg {
		err := c.Search(path, want)
		if e := c.Show(path, want); err == nil {
			err = e
		}
		return btAirMsg{want, err}
	}
}

// btUpdate — сообщения вкладки bluetooth; ok — сообщение было её.
func (m model) btUpdate(msg tea.Msg) (model, tea.Cmd, bool) {
	b := &m.bt
	switch msg := msg.(type) {
	case btStateMsg:
		was := b.connected()
		b.loaded, b.snap, b.err = true, msg.Snap, msg.Err
		if raw := b.system(); b.actErr != "" && (b.lastOn && raw.on() || !b.lastOn && raw.kind == kOff) {
			b.actErr = "" // не вышло у нас, но вышло иначе
		}
		for _, d := range b.connected() {
			if !slices.ContainsFunc(was, func(o bluez.Device) bool { return o.Path == d.Path }) {
				delete(b.errs, d.Path) // подключилось — прошлая неудача больше не правда
			}
		}
		if d, ok := b.device(b.ask); !ok || !d.Known {
			b.ask = ""
		}
		cmds := []tea.Cmd{m.btWait()}
		if b.wantOn && b.snap.Adapter != nil {
			b.wantOn = false
			if b.system().kind == kOff {
				cmds = append(cmds, m.btPower(true))
			}
		}
		m.follow()
		return m, tea.Batch(append(cmds, m.btAir())...), true

	case btAirMsg:
		b.airBusy, b.air, b.note = false, msg.on, ""
		if msg.err != nil && msg.on && b.system().on() {
			b.note = "search: " + bluez.Describe(msg.err)
			return m, tea.Tick(airRetry, func(time.Time) tea.Msg { return btAirTickMsg{} }), true
		}
		return m, m.btAir(), true // пока включали, вкладку могли закрыть

	case btAirTickMsg:
		return m, m.btAir(), true

	case btPowerMsg:
		b.busy = false
		if msg.err != nil {
			b.actErr = bluez.Describe(msg.err)
		}
		b.c.Poke()
		return m, nil, true

	case btOpMsg:
		was := b.op[msg.dev]
		if msg.op == btCancel {
			return m, nil, true // кончится само подключение — кончится и отмена
		}
		delete(b.op, msg.dev)
		if msg.err != nil && was != btCancel {
			b.errs[msg.dev] = bluez.Describe(msg.err)
		}
		b.c.Poke()
		m.follow()
		return m, nil, true

	case btAskMsg:
		return m.btAsked(bluez.Ask(msg)), m.btWaitAsk(), true

	case btEnableMsg:
		b.enabling = false
		if b.auth != nil {
			b.auth.wipe()
			b.auth = nil
		}
		switch {
		case msg.err == nil:
			b.wantOn = true
		case !errors.Is(msg.err, errCanceled):
			b.actErr = firstLine(msg.err.Error())
		}
		b.c.Poke()
		return m, nil, true

	case showTabMsg:
		if b.c == nil || m.tab == tabBT || m.field != nil || m.activeAuth() != nil || m.vpn.add != nil {
			return m, nil, true // посреди ввода вкладку не меняем
		}
		m.hideSecret()
		m.menu, m.devs, m.ask, m.askAct, m.vpn.ask = nil, nil, "", "", ""
		return m, m.openTab(tabBT), true
	}
	return m, nil, false
}

// btAsked — BlueZ прислал код или вопрос.
func (m model) btAsked(q bluez.Ask) model {
	b := &m.bt
	if q.Kind == bluez.AskGone {
		if b.query != nil && b.query.N == q.N {
			m.btCloseQuery()
		}
		return m
	}
	if !q.Mine && m.tab != tabBT {
		q.Reply(false, "") // вкладку не открывали — незнакомых не пускаем
		return m
	}
	if old := b.query; old == nil || old.Device != q.Device || old.Kind != q.Kind {
		clear(b.text)
		b.text, b.bad, b.picked = nil, "", time.Now()
	}
	b.query, b.ask = &q, ""
	return m
}

func (m *model) btCloseQuery() {
	clear(m.bt.text)
	m.bt.query, m.bt.text = nil, nil
	m.follow()
}

// btPower включает или выключает Bluetooth в фоне.
func (m *model) btPower(on bool) tea.Cmd {
	b := &m.bt
	b.busy, b.lastOn, b.actErr = true, on, ""
	c, path := b.c, b.system().devPath // "" — модуль исчез вместе с блокировкой
	return func() tea.Msg { return btPowerMsg{on, c.Power(path, on)} }
}

// btRadioEnter — Enter на radio. Служба не работает — включает её: пароль
// системы спросит polkit.
func (m model) btRadioEnter() (tea.Model, tea.Cmd) {
	b := &m.bt
	s := b.status()
	switch {
	case b.busy || b.enabling || s.kind == kHardOff || s.kind == kFailed:
		return m, nil
	case !b.snap.Running:
		return m.btEnable()
	}
	return m, m.btPower(s.off())
}

func (m model) btEnable() (tea.Model, tea.Cmd) {
	m.bt.enabling, m.bt.lastOn, m.bt.actErr = true, true, ""
	w := m.w
	return m, func() tea.Msg { return btEnableMsg{w.btEnable()} }
}

// btRetry — R при ошибке.
func (m model) btRetry() (tea.Model, tea.Cmd) {
	b := &m.bt
	switch {
	case b.busy || b.enabling:
	case b.actErr != "" && !b.snap.Running:
		return m.btEnable()
	case b.actErr != "" && b.system().kind != kFailed:
		return m, m.btPower(b.lastOn)
	default:
		b.actErr = ""
		b.c.Poke()
	}
	return m, nil
}

// btRun — действие op с устройством d в фоне.
func (m model) btRun(d bluez.Device, op btOp) tea.Cmd {
	c, adapter := m.bt.c, m.bt.snap.Adapter
	if adapter == nil {
		return nil
	}
	delete(m.bt.errs, d.Path)
	m.bt.op[d.Path] = op
	return func() tea.Msg {
		var err error
		switch op {
		case btConnect:
			err = c.Connect(d)
		case btCancel:
			err = c.Cancel(d.Path)
		case btDisconnect:
			err = c.Disconnect(d.Path)
		case btForget:
			err = c.Forget(adapter.Path, d.Path)
		}
		return btOpMsg{d.Path, op, err}
	}
}

// btKey — клавиша на вкладке, когда ничего не спрашивают.
func (m model) btKey(k string) (tea.Model, tea.Cmd) {
	if m.cursor < 0 {
		switch {
		case k == "enter":
			return m.btRadioEnter()
		case k == "r" && m.bt.status().kind == kFailed:
			return m.btRetry()
		}
		return m, nil
	}
	r, ok := m.btAt()
	if !ok {
		return m, nil
	}
	if r.path == btUnnamed {
		if k == "enter" {
			m.bt.unnamed = !m.bt.unnamed
			m.follow()
		}
		return m, nil
	}
	op := m.bt.op[r.path]
	switch {
	case k == "enter" && op == btConnect:
		return m, m.btRun(r.dev, btCancel)
	case op != btNone:
	case k == "enter" && r.dev.Connected:
		return m, m.btRun(r.dev, btDisconnect)
	case k == "enter":
		return m, m.btRun(r.dev, btConnect)
	case k == "x" && r.dev.Known:
		delete(m.bt.errs, r.path)
		m.bt.ask = r.path
	}
	return m, nil
}

// btAskKey — клавиша, пока у строки «forget?» (CLAUDE.md).
func (m model) btAskKey(k string) (tea.Model, tea.Cmd) {
	d, ok := m.bt.device(m.bt.ask)
	if k == "x" {
		return m, nil
	}
	m.bt.ask = ""
	if k == "enter" && ok && m.bt.op[d.Path] == btNone {
		return m, m.btRun(d, btForget)
	}
	return m, nil
}

// btCodeMax — самый длинный код: 16 знаков у старых устройств, 6 цифр у новых.
func btCodeMax(q bluez.Ask) int {
	if q.Digits {
		return 6
	}
	return 16
}

// btCheck — годится ли введённый код.
func btCheck(q bluez.Ask) func([]rune) error {
	return func(rs []rune) error {
		if n := btCodeMax(q); len(rs) > n {
			return tooLong(n, "characters")
		}
		for _, r := range rs {
			if q.Digits && (r < '0' || r > '9') {
				return errors.New("digits only")
			}
			if r > unicode.MaxASCII || !unicode.IsPrint(r) {
				return errors.New("latin letters and digits only")
			}
		}
		return nil
	}
}

// btQueryKey — клавиша, пока на экране код или вопрос о сопряжении.
func (m model) btQueryKey(msg tea.KeyPressMsg, k string) (tea.Model, tea.Cmd) {
	b := &m.bt
	q := *b.query
	if (!q.Mine || q.Kind == bluez.AskMatch) && time.Since(b.picked) < guard {
		return m, nil
	}
	switch {
	case q.Kind == bluez.AskType:
		if k == "esc" || k == "backspace" {
			m.btCloseQuery()
			if d, ok := b.device(q.Device); ok && b.op[q.Device] == btConnect {
				return m, m.btRun(d, btCancel)
			}
			c := b.c // сопрягаться начало само устройство
			return m, func() tea.Msg { c.Cancel(q.Device); return nil }
		}
		return m, nil // код набирают на самом устройстве
	case q.Kind == bluez.AskEnter && k != "enter" && k != "esc" && !(k == "backspace" && len(b.text) == 0):
		if text, ok, err := editText(msg, b.text, btCheck(q)); ok {
			b.text, b.bad = text, ""
			if err != nil {
				b.bad = err.Error()
			}
		}
		return m, nil
	case q.Kind == bluez.AskEnter && k == "enter" && len(b.text) == 0:
		return m, nil
	}
	q.Reply(k == "enter", string(b.text))
	m.btCloseQuery()
	return m, nil
}

// btHints — подсказки клавиш вкладки.
func (m model) btHints() []theme.KeyHint {
	quit, tabs := theme.KeyHint{Key: "q", Do: "quit"}, theme.KeyHint{Key: "←→", Do: "tabs"}
	b := m.bt
	if q := b.query; q != nil {
		switch q.Kind {
		case bluez.AskType:
			return []theme.KeyHint{{Key: "esc", Do: "cancel"}}
		case bluez.AskMatch:
			return []theme.KeyHint{{Key: "enter", Do: "same code"}, {Key: "esc", Do: "refuse"}}
		case bluez.AskAllow:
			return []theme.KeyHint{{Key: "enter", Do: "allow"}, {Key: "esc", Do: "refuse"}}
		}
		return []theme.KeyHint{{Key: "enter", Do: "send"}, {Key: "esc", Do: "cancel"}}
	}
	if b.ask != "" {
		return []theme.KeyHint{{Key: "enter", Do: "forget"}, {Key: "esc", Do: "cancel"}}
	}
	if m.cursor < 0 {
		h := radioHints(b.status())
		h = h[:len(h)-1] // выход — последним
		if len(b.rows()) > 0 {
			h = append(h, theme.KeyHint{Key: "↓", Do: "devices"})
		}
		return append(h, tabs, quit)
	}
	var h []theme.KeyHint
	if r, ok := m.btAt(); ok {
		op := b.op[r.path]
		switch {
		case r.path == btUnnamed && b.unnamed:
			h = append(h, theme.KeyHint{Key: "enter", Do: "hide"})
		case r.path == btUnnamed:
			h = append(h, theme.KeyHint{Key: "enter", Do: "show"})
		case op == btConnect:
			h = append(h, theme.KeyHint{Key: "enter", Do: "cancel"})
		case op != btNone:
		case r.dev.Connected:
			h = append(h, theme.KeyHint{Key: "enter", Do: "disconnect"})
		default:
			h = append(h, theme.KeyHint{Key: "enter", Do: "connect"})
		}
		if r.dev.Known && op == btNone {
			h = append(h, theme.KeyHint{Key: "x", Do: "forget"})
		}
	}
	return append(h, tabs, quit)
}

// animating — нужен ли таймер мигания, пока открыта вкладка.
func (b btData) animating() bool {
	return b.system().blinking() || b.system().kind == kIdle && b.snap.Adapter.Discovering || b.query != nil || b.auth != nil
}

// btReadings — показания в верхнем блоке: пара «подпись — значение» на строку.
func btReadings(st theme.Styles, b btData) [][2]string {
	label := lipgloss.NewStyle().Foreground(st.Gray[1])
	value := lipgloss.NewStyle().Foreground(st.Gray[3])
	s := b.status()
	state := stateValue(st, s)
	if s.kind == kOff && b.enabling {
		state = lipgloss.NewStyle().Foreground(st.Color(theme.Progress)).Render(theme.GlyphInactive + " turning on…")
	}
	out := [][2]string{{"state:", state}, {"connected:", unknown(st)}, {"battery:", unknown(st)}, {"nearby:", unknown(st)}, {"seen as:", unknown(st)}}
	if !b.loaded {
		out[0][1] = unknown(st)
	}
	if !b.loaded || !s.on() {
		return out
	}
	var names, power []string
	for _, d := range b.connected() {
		name := theme.Safe(btName(d))
		names = append(names, value.Render(name))
		if d.Battery >= 0 {
			power = append(power, label.Render(name+" ")+btBattery(st, d.Battery))
		}
	}
	if len(names) > 0 {
		out[1][1] = strings.Join(names, label.Render(" · "))
	}
	if len(power) > 0 {
		out[2][1] = strings.Join(power, label.Render(" · "))
	}
	near := 0
	for _, d := range b.snap.Devices {
		if !d.Known {
			near++
		}
	}
	word := " devices"
	if near == 1 {
		word = " device"
	}
	out[3][1] = label.Render(strconv.Itoa(near) + word)
	if a := b.snap.Adapter; a.Discoverable {
		out[4][1] = label.Render(theme.Safe(a.Alias)) // под этим именем нас найдёт телефон
	}
	return out
}

func btBattery(st theme.Styles, n int) string {
	c, t := btCharge(st, n)
	return lipgloss.NewStyle().Foreground(c).Render(t)
}

// btCharge — заряд цветом: мало — как слабый сигнал, со знаком.
func btCharge(st theme.Styles, n int) (color.Color, string) {
	if n <= lowBattery {
		return st.Level(1, 4), theme.GlyphError + " " + strconv.Itoa(n) + "%"
	}
	return st.Gray[3], strconv.Itoa(n) + "%"
}

// Колонки строки устройства.
const (
	btWordW = 14 // «disconnecting…»
	btKindW = 11 // «headphones»
)

// btLines — строки вкладки шириной w.
func btLines(st theme.Styles, in listInput, w int) []string {
	b := in.bt
	dim := func(t string) string { return line(st, []seg{{t: "  " + t, c: st.Gray[1]}}, w, false, nil) }
	s := b.status()
	switch {
	case !b.loaded:
		return []string{dim("—")}
	case b.auth != nil:
		return []string{authLine(st, b.auth, w, in.now)}
	case b.query != nil:
		return btQueryLines(st, b, w, in.now)
	case s.off() && !b.snap.Running:
		return []string{dim("the bluetooth service is off · turn it on above")}
	case s.off():
		return []string{dim("radio is off")}
	case !s.on():
		return []string{dim("—")}
	}
	rows := b.rows()
	if len(rows) == 0 {
		return []string{dim("no devices yet · put yours in pairing mode")}
	}
	nameW := 0
	for _, r := range rows {
		if r.path != btUnnamed {
			nameW = max(nameW, nameWidth(btName(r.dev)))
		}
	}
	var out []string
	for i := in.offset; i < min(len(rows), in.offset+in.visible); i++ {
		if rows[i].first {
			out = append(out, dim("nearby:"))
		}
		out = append(out, btLine(st, b, rows[i], nameW, w, i == in.cursor))
	}
	return out
}

// btLine — строка устройства. Фон — по состоянию: подключено — зелёный, идёт
// действие — оранжевый (мигает).
func btLine(st theme.Styles, b btData, r btRow, nameW, w int, sel bool) string {
	if r.path == btUnnamed {
		return line(st, []seg{{t: " " + strconv.Itoa(r.n) + " unnamed", c: st.Gray[1]}}, w, sel, nil)
	}
	state, glyph, word := theme.Inactive, theme.GlyphInactive, ""
	switch op := b.op[r.path]; {
	case op == btConnect:
		state, word = theme.Progress, "connecting…"
	case op == btForget:
		state, word = theme.Progress, "forgetting…"
	case op != btNone:
		state, word = theme.Progress, "disconnecting…"
	case r.dev.Connected:
		state, glyph, word = theme.Active, theme.GlyphActive, "connected"
	}
	var bg color.Color
	if state != theme.Inactive {
		bg = st.Tint[state]
	}
	cell := func(t string, n int) string { return t + strings.Repeat(" ", max(n-lipgloss.Width(t), 0)) + "  " }
	segs := []seg{
		{t: " " + nameCell(btName(r.dev), nameW) + "  ", c: st.Gray[3]},
		{t: glyph, c: st.Color(state), glyph: true},
		{t: " " + cell(word, btWordW), c: st.Gray[1]},
		{t: cell(r.dev.Kind, btKindW), c: st.Gray[1]},
	}
	if r.dev.Battery >= 0 {
		c, t := btCharge(st, r.dev.Battery)
		segs = append(segs, seg{t: t, c: c, glyph: r.dev.Battery <= lowBattery})
	}
	switch {
	case b.ask == r.path:
		segs = append(segs, askSegs(st, "forget?")...)
	case b.errs[r.path] != "":
		segs = append(segs, errSeg(st, b.errs[r.path]))
	}
	return line(st, segs, w, sel, bg)
}

// btQueryLines — код или вопрос о сопряжении вместо списка:
//
//	Keys · keyboard
//	type it on the device and press Enter there
//
//	▄█  ▀▀█ …
//
//	2 of 6 typed
func btQueryLines(st theme.Styles, b btData, w int, now time.Time) []string {
	q := *b.query
	put := func(segs ...seg) string { return line(st, append([]seg{{t: "  "}}, segs...), w, false, nil) }
	gray := func(t string) seg { return seg{t: t, c: st.Gray[1]} }
	d, ok := b.device(q.Device)
	name := "a device"
	if ok {
		name = btName(d)
	}
	head := []seg{{t: name, c: st.Gray[3]}}
	if d.Kind != "" {
		head = append(head, gray(" · "+d.Kind))
	}
	if !q.Mine {
		head = append(head, gray(" wants to connect"))
	}
	out := []string{put(head...)}
	code := func(typed int) {
		out = append(out, "")
		for _, l := range theme.BigDigits(q.Code) {
			// Набранное на устройстве — зелёным, остальное — светлым.
			cut := min(typed*theme.BigDigitW, len(l))
			out = append(out, put(seg{t: string(l[:cut]), c: st.Color(theme.Active)}, seg{t: string(l[cut:]), c: st.Gray[3]}))
		}
		out = append(out, "")
	}
	switch q.Kind {
	case bluez.AskType:
		out = append(out, put(gray("type it on the device and press Enter there")))
		code(q.Entered)
		if q.Entered > 0 {
			out = append(out, put(gray(strconv.Itoa(q.Entered)+" of "+strconv.Itoa(len(q.Code))+" typed")))
		}
	case bluez.AskMatch:
		out = append(out, put(gray("does it show the same code?")))
		code(0)
		out = append(out, put(askSegs(st, "same code?")[1]))
	case bluez.AskAllow:
		out = append(out, "", put(askSegs(st, "allow?")[1]))
	case bluez.AskEnter:
		in := []seg{gray("its code  "), {t: string(b.text), c: st.Gray[3], tail: true}, caretSeg(st, now, b.picked)}
		if b.bad != "" {
			in = append(in, errSeg(st, b.bad))
		}
		out = append(out, "", put(in...), "", put(gray("it is in its manual · often 0000 or 1234")))
	}
	return out
}

// btEnable включает службу bluetooth сейчас и при загрузке. systemctl — под
// pkexec: включить и запустить — одно действие с одним паролем.
func (w *watcher) btEnable() error {
	return w.polkit.With(func() error {
		err := runHelper(exec.Command("pkexec", "--disable-internal-agent", "/usr/bin/systemctl", "enable", "--now", btUnit), askLimit)
		var ee *exec.ExitError
		switch {
		case !errors.As(err, &ee):
			return err
		case ee.ExitCode() == pkexecDismissed:
			return errCanceled
		case ee.ExitCode() == pkexecDenied:
			return errors.New("not allowed")
		}
		return errors.New("failed · journalctl -u bluetooth")
	})
}

const (
	btUnit       = "bluetooth.service"
	pkexecAction = "org.freedesktop.policykit.exec"
)
