package wifi

import (
	"errors"
	"strconv"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/godbus/dbus/v5"

	"mos/internal/theme"
	"mos/internal/wg"
)

// DiagEvery — как часто спрашивать у iwd сигнал и скорости, пока есть
// подключение. Без подключения не спрашиваем вовсе.
const DiagEvery = 2 * time.Second

// ScanEvery — как часто пересканировать эфир самим: пока есть подключение,
// iwd этого не делает, и список сетей вокруг устаревает. Ручной R
// начинает отсчёт заново.
const ScanEvery = 10 * time.Second

// PowerScanDelay — через сколько после включения модуля сканировать: сразу
// iwd отвечает ошибкой — интерфейс ещё поднимается.
const PowerScanDelay = time.Second

// backend — то, через что утилита говорит с системой (watcher; в тестах —
// подделка).
type backend interface {
	next() stateMsg                                        // ждать следующий снимок
	poke()                                                 // перечитать снимок
	diag(dev dbus.ObjectPath) diagMsg                      // диагностика подключения
	setPower(dev dbus.ObjectPath, on bool) error           // включить или выключить адаптер
	connect(path dbus.ObjectPath, name, pass string) error // pass у известной — новый вместо сохранённого
	connectHidden(dev dbus.ObjectPath, ssid, pass string) error
	disconnect(dev dbus.ObjectPath) error
	scan(dev dbus.ObjectPath) error
	setAutoConnect(known dbus.ObjectPath, on bool) error
	forget(known dbus.ObjectPath) error
	readSecret(name string) ([]byte, error) // пароль сети через pkexec
	nextAuth() authRequest                  // ждать запрос пароля системы от polkit

	// VPN (vpn.go).
	vpnList() ([]vpnConf, error)
	vpnStates(names []string) map[string]vpnUnit
	vpnStart(name string, others []string) error // остальные — выключить; name — автозапуск
	vpnStop(name string) error                   // и снять автозапуск
	vpnAdd(c wg.Config) error
	vpnDelete(name string) error

	btEnable() error // включить службу bluetooth (bttab.go)
}

type (
	diagTickMsg struct{}
	pulseMsg    time.Time
	powerMsg    struct {
		on  bool
		err error
	}
	// connectMsg — подключение закончилось.
	connectMsg struct {
		path     dbus.ObjectPath // строка; "" — скрытая сеть
		hidden   string          // имя скрытой сети
		withPass bool            // пароль только что ввели
		saved    bool            // подключались с сохранённым паролем
		err      error
	}
	// disconnectMsg — отключение (или отмена подключения) закончилось.
	disconnectMsg struct {
		path dbus.ObjectPath
		err  error
	}
	scanMsg struct{ err error }
	// authRequestMsg — polkit просит пароль системы.
	authRequestMsg struct{ req authRequest }
	// authResultMsg — пароль системы проверили: nil — принят.
	authResultMsg struct {
		req authRequest
		err error
	}
	// authGoneMsg — запрос пароля системы кончился: принят, отменён или
	// polkit передумал.
	authGoneMsg struct{ req authRequest }
	// knownMsg — действие с известной сетью (autoconnect, forget) закончилось.
	knownMsg struct {
		path dbus.ObjectPath
		err  error
	}
	scanTickMsg struct{ gen int } // пора пересканировать (отсчёт номер gen)
)

// job — что сейчас делаем со строкой.
type job int

const (
	jobNone    job = iota
	jobConnect     // подключаемся: Enter отменяет
	jobCancel      // подключение отменили или начали другое — его ошибка не интересна
	jobOther       // прочее: ждём
)

type model struct {
	w backend

	snap   snapshot
	busErr error
	loaded bool // первый снимок уже пришёл

	diag    diag
	hasDiag bool // diag — про текущее подключение
	polling bool // запрос диагностики или таймер до него уже в пути

	busy   bool   // идёт включение или выключение
	lastOn bool   // что делали последним: true — включали
	actErr string // причина, по которой не вышло; "" — всё хорошо

	// Список.
	tab     tab
	menu    *actionMenu                        // меню действий над известной сетью; nil — закрыто
	ask     dbus.ObjectPath                    // известная сеть с вопросом у строки
	askAct  string                             // что спросили: x forget, p password, g qr code
	secret  *secretView                        // показанный пароль или QR; nil — ничего
	sGen    int                                // номер последнего показа
	reveal  func(name string, gen int) tea.Cmd // помощник за паролем (тесты подменяют)
	cursor  int                                // строка списка под курсором; -1 — radio
	sel     dbus.ObjectPath                    // сеть под курсором: курсор держится за неё, когда порядок меняется
	offset  int                                // первая видимая строка
	field   *field                             // поле ввода в строке; nil — не вводим
	working map[dbus.ObjectPath]job            // "" — скрытая сеть
	errs    map[dbus.ObjectPath]string         // ошибка в строке
	notes   map[dbus.ObjectPath]string         // серая пометка в строке
	listErr string                             // ошибка не про строку: скрытая сеть, сканирование
	scanGen int                                // номер отсчёта авторескана: R начинает новый
	stale   bool                               // авторескан пропустили: список сетей не был виден
	devs    *devMenu                           // меню адаптеров (devices.go); nil — закрыто

	ant  *antenna // картинка антенны и что из неё уже у терминала
	vmap *vpnMap  // карта на вкладке vpn (vpnmapcell.go)

	vpn vpnData // вкладка vpn (vpntab.go)
	bt  btData  // вкладка bluetooth (bttab.go)

	help     bool // h зажата: подсказки сеткой (если строкой не влезли)
	releases bool // терминал сообщает об отпускании клавиш

	width, height int
	window        bool // в своём окне (--window): рамка, на весь экран окна, без отступа снизу
	mini          bool // только available и антенна (Options.Mini)
	embedded      bool // внутри другой программы (Options.Embedded)
	blurred       bool // встроенное окно видно, но курсор у хозяина (Blur)
	st            theme.Styles
	now           time.Time
	ticking       bool // идёт таймер мигания
	quit          bool
	leaving       bool            // закрыться, когда кончится действие с VPN
	jobs          *sync.WaitGroup // включения и выключения VPN в пути — их ждёт Finish
}

func newModel(w backend) model {
	return model{
		w: w, st: theme.New(), ant: newAntenna(), vmap: newVPNMap(), cursor: -1,
		reveal: func(name string, gen int) tea.Cmd {
			return func() tea.Msg { p, err := w.readSecret(name); return secretMsg{gen: gen, pass: p, err: err} }
		},
		working: map[dbus.ObjectPath]job{}, errs: map[dbus.ObjectPath]string{}, notes: map[dbus.ObjectPath]string{},
		vpn: newVPNData(), bt: newBTData(nil), jobs: &sync.WaitGroup{},
	}
}

// status — состояние для экрана. Неудачное действие показывается ошибкой,
// пока его не повторили или система сама не пришла туда, куда хотели.
func (m model) status() status {
	s := derive(m.snap, m.busErr)
	if m.actErr != "" {
		s.kind, s.reason = kFailed, m.actErr
	}
	return s
}

// rows — сети вокруг показанного интерфейса.
func (m model) rows() []netRow {
	s := m.status()
	if !s.on() {
		return nil
	}
	rows := availableRows(m.snap, s.devPath)
	for i, r := range rows {
		if m.working[r.path] == jobConnect {
			rows[i].active = true // попросили только что — iwd ещё не ответил
		}
	}
	return rows
}

// known — известные сети.
func (m model) known() []knownRow {
	rows := knownRows(m.snap, m.status())
	for i, r := range rows {
		if m.working[r.path] == jobConnect && !r.connected {
			rows[i].connecting = true
		}
	}
	return rows
}

// paths — строки текущей вкладки по порядку: за них держится курсор.
func (m model) paths() []dbus.ObjectPath {
	var p []dbus.ObjectPath
	if m.tab == tabVPN {
		if m.vpn.add != nil {
			return nil
		}
		for _, n := range m.vpn.names() {
			p = append(p, vpnKey(n))
		}
		return p
	}
	if m.tab == tabBT {
		for _, r := range m.bt.rows() {
			p = append(p, r.path)
		}
		return p
	}
	if m.tab == tabKnown {
		for _, r := range m.known() {
			p = append(p, r.path)
		}
		return p
	}
	for _, r := range m.rows() {
		p = append(p, r.path)
	}
	return p
}

// knownAt — известная сеть под курсором.
func (m model) knownAt() (knownRow, bool) {
	if k := m.known(); m.tab == tabKnown && m.cursor >= 0 && m.cursor < len(k) {
		return k[m.cursor], true
	}
	return knownRow{}, false
}

// menuOpen — пункты открытого меню; nil — закрыто (или сети больше нет).
func (m model) menuOpen() []menuItem {
	if m.menu == nil {
		return nil
	}
	if r, ok := m.knownAt(); ok && r.path == m.menu.path {
		return menuItems(r)
	}
	return nil
}

// input — данные для строк списка.
func (m model) input() listInput {
	s := m.status()
	in := listInput{
		s: s, d: m.diag, hasDiag: m.hasDiag, rows: m.rows(), cursor: m.cursor, offset: m.offset,
		visible: m.visibleRows(), field: m.field, errs: m.errs, notes: m.notes, now: m.now,
		scanning: m.scanning() && m.tab != tabVPN && m.tab != tabBT, tab: m.tab, known: m.known(), ask: m.ask, askAct: m.askAct, clock: time.Now(),
		menu: m.menuOpen(), secret: m.secret, vpn: m.vpn, bt: m.bt,
	}
	if m.menu != nil {
		in.mSel = m.menu.sel
	}
	if m.devs != nil {
		in.devs, in.dSel = devRows(m.snap), m.devs.sel
	}
	return in
}

// scanning — iwd сейчас сканирует эфир у показанного интерфейса.
func (m model) scanning() bool {
	dev, ok := pickDevice(m.snap)
	return ok && dev.Station != nil && dev.Station.Scanning
}

// listRows — сколько строк списка видно в просторном терминале; меньше —
// сжимается уже отступ под окном.
const listRows = 10

// bodyRows — сколько строк помещается под линией с вкладками: высота
// терминала минус заголовок, верхний блок (radio и показания — antRows),
// линия с вкладками и подсказки. В строчном окне остаётся ещё отступ снизу;
// тесно — сначала сжимается он, потом список.
func (m model) bodyRows() int {
	switch {
	case m.height <= 0:
		return listRows
	case m.window:
		return m.height - WindowFrameRows - antRows - 1 // и линия с вкладками
	case m.embedded:
		return m.height - antRows - 1 // верх и линия: заголовок, подсказки и отступ — у хозяина
	}
	n := m.height - (1 + antRows + 1 + 1)
	return max(n-theme.BottomGap-1, min(n, listRows))
}

// visibleRows — сколько строк списка видно.
func (m model) visibleRows() int {
	n := m.bodyRows()
	// Открытое меню, показ и поле пароля системы под строкой занимают
	// строки списка.
	if m.vpn.auth != nil && m.vpn.authFor != authForAdd {
		n--
	}
	if m.tab == tabBT && m.bt.split() {
		n-- // «nearby:»
	}
	return max(1, n-len(m.menuOpen())-len(secretLines(m.st, m.secret, 0, time.Time{})))
}

func (m model) Init() tea.Cmd {
	if m.mini { // ни пароля системы, ни VPN
		return tea.Batch(tea.RequestBackgroundColor, m.next(), scanAfter(m.scanGen))
	}
	cmds := []tea.Cmd{tea.RequestBackgroundColor, m.next(), scanAfter(m.scanGen), m.waitAuth(), m.vpnLoad()}
	if m.bt.c != nil {
		cmds = append(cmds, m.btWait(), m.btWaitAsk())
	}
	return tea.Batch(cmds...)
}

// waitAuth ждёт, когда polkit попросит пароль системы.
func (m model) waitAuth() tea.Cmd {
	w := m.w
	return func() tea.Msg { return authRequestMsg{w.nextAuth()} }
}

// scanAfter — тик авторескана через ScanEvery для отсчёта gen.
func scanAfter(gen int) tea.Cmd {
	return tea.Tick(ScanEvery, func(time.Time) tea.Msg { return scanTickMsg{gen} })
}

// rescan — пересканировать эфир сейчас, если радио работает.
func (m model) rescan() tea.Cmd {
	s := m.status()
	if !s.on() || s.devPath == "" {
		return nil
	}
	dev, w := s.devPath, m.w
	return func() tea.Msg { return scanMsg{w.scan(dev)} }
}

func (m model) next() tea.Cmd {
	return func() tea.Msg { return m.w.next() }
}

// pollDiag начинает спрашивать показания подключения, если оно есть и ещё
// не спрашиваем.
func (m *model) pollDiag() tea.Cmd {
	s := m.status()
	if s.kind != kConnected {
		m.hasDiag = false
		return nil
	}
	if m.polling {
		return nil
	}
	m.polling = true
	return m.askDiag(s.devPath)
}

func (m model) askDiag(dev dbus.ObjectPath) tea.Cmd {
	return func() tea.Msg { return m.w.diag(dev) }
}

// power включает или выключает Wi-Fi в фоне.
func (m *model) power(on bool) tea.Cmd {
	m.busy, m.lastOn, m.actErr = true, on, ""
	w, dev := m.w, m.snap.Show
	return func() tea.Msg { return powerMsg{on, w.setPower(dev, on)} }
}

func pulse() tea.Cmd {
	return tea.Every(theme.PulseFrame, func(t time.Time) tea.Msg { return pulseMsg(t) })
}

// blinking — есть ли сейчас что-то мигающее у самого Wi-Fi.
func (s status) blinking() bool { return s.kind == kConnecting || s.kind == kDisconnecting }

// animating — нужен ли таймер мигания: мигает состояние, строка
// подключения или место ввода в поле.
func (m model) animating() bool {
	if m.status().blinking() || m.field != nil || m.vpn.animating() || m.tab == tabBT && m.bt.animating() || m.vmap.revealing() {
		return true
	}
	for _, r := range m.rows() {
		if r.active {
			return true
		}
	}
	for _, j := range m.working {
		if j == jobConnect {
			return true
		}
	}
	return false
}

// tick запускает таймер мигания, если он нужен и ещё не идёт.
func (m *model) tick() tea.Cmd {
	if m.ticking || !m.animating() {
		return nil
	}
	m.ticking, m.now = true, time.Now()
	return pulse()
}

// Update — обработка сообщения и, если картинка антенны устарела,
// передача новой терминалу.
func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	mm, cmd := m.update(msg)
	m = mm.(model)
	if m.quit {
		return m, cmd
	}
	if !m.ready() {
		return m, tea.Batch(cmd, m.tick())
	}
	if m.antennaShown() {
		cmd = tea.Batch(cmd, m.syncAntenna())
	}
	r, ok := m.vpn.current()
	m.vmap.step(m.vmap.spec(m.st, r, ok, m.now), m.mapShown(), time.Now())
	if m.mapShown() {
		cmd = tea.Batch(cmd, m.vmap.pics.Sync(m.vmap.want(m.st, r, ok)))
		if ok {
			cmd = tea.Batch(cmd, m.vmap.lookup(r.endpoint))
		}
	}
	return m, tea.Batch(cmd, m.tick()) // после step: раскрытию тоже нужен таймер кадров
}

// ready — есть что показать: снимок для открытой вкладки пришёл.
func (m model) ready() bool { return m.loaded && (m.tab != tabBT || m.bt.loaded) }

func (m model) syncAntenna() tea.Cmd {
	s, d, ok := m.top()
	return m.ant.sync(m.st, s, d, ok)
}

// mapShown — видна ли карта: вкладка vpn без формы добавления, терминал
// умеет картинки, достаточно широк и высок (в своём окне под картой ещё
// строка с подписью базы).
func (m model) mapShown() bool {
	c, rows := m.vmap.cols(), mapRows
	if m.window {
		rows++
	}
	return m.tab == tabVPN && m.vpn.add == nil && c > 0 && m.contentW() >= blockW+mapGap+c && m.bodyRows() >= rows
}

// antennaShown — видна ли ячейка антенны (в узком терминале её нет).
func (m model) antennaShown() bool { return m.width == 0 || m.contentW() >= blockW }

// contentW — ширина, в которой рисуется блок: в окне — внутри рамки и
// полей.
func (m model) contentW() int {
	if m.window && m.width > 0 {
		return max(m.width-WindowMargin, 0)
	}
	return m.width
}

func (m model) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if mm, cmd, ok := m.vpnUpdate(msg); ok {
		return mm, cmd
	}
	if mm, cmd, ok := m.btUpdate(msg); ok {
		return mm, cmd
	}
	switch msg := msg.(type) {
	case tea.PasteMsg:
		m.paste(msg.Content)

	case tea.BackgroundColorMsg:
		m.st = theme.ForBackground(msg.Color)

	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.ant.measure() // размер знака мог измениться вместе с шрифтом
		m.vmap.measure()
		m.fitSecret()
		m.follow()

	case tea.RawMsg:
		m.ant.delivered(msg) // картинки антенны и карты уже в выводе — можно показывать
		m.vmap.pics.Delivered(msg)

	case mapWhereMsg:
		m.vmap.found(msg)

	case tea.KeyboardEnhancementsMsg:
		m.releases = msg.SupportsEventTypes()

	case stateMsg:
		wasLoaded, wasOn := m.loaded, m.status().on()
		show := m.snap.Show // держимся за показанный адаптер, пока он есть
		m.snap, m.busErr, m.loaded = msg.snap, msg.err, true
		m.snap.Show = show
		if d, ok := pickDevice(m.snap); ok {
			m.snap.Show = d.Path
		}
		if !m.severalDevs() {
			m.devs = nil
		}
		if raw := derive(m.snap, m.busErr); m.actErr != "" && (m.lastOn && raw.on() || !m.lastOn && raw.off()) {
			m.actErr = "" // не вышло у нас, но вышло иначе — ошибка больше не правда
		}
		s := m.status()
		if !s.on() && m.field != nil {
			m.field.wipe() // радио выключили, пока вводили
			m.field = nil
		}
		if s.kind == kConnected {
			delete(m.errs, s.netPath) // подключились — старая ошибка этой строки больше не правда
		}
		m.follow()
		if m.menuOpen() == nil {
			m.menu = nil // сеть пропала (забыли в другом месте)
		}
		if _, ok := m.snap.Known[m.ask]; !ok {
			m.ask = ""
		}
		cmds := []tea.Cmd{m.next()}
		if wasLoaded && !wasOn && s.on() {
			// Модуль только что включили: эфир — через PowerScanDelay, дальше —
			// отсчёт авторескана заново (его ставит сам тик).
			m.scanGen++
			gen := m.scanGen
			cmds = append(cmds, tea.Tick(PowerScanDelay, func(time.Time) tea.Msg { return scanTickMsg{gen} }))
		}
		cmds = append(cmds, m.pollDiag())
		return m, tea.Batch(cmds...)

	case powerMsg:
		m.busy = false
		if msg.err != nil {
			m.actErr = describe(msg.err)
		}
		// Удалось — новое состояние придёт сигналом от iwd.

	case connectMsg:
		was := m.working[msg.path]
		delete(m.working, msg.path)
		if msg.err == nil || was == jobCancel {
			break
		}
		reason := describe(msg.err)
		// iwd отвечает одним и тем же Failed на любой сбой рукопожатия,
		// отдельной ошибки «неверный пароль» у него нет.
		if reason == "failed" && msg.withPass {
			reason = "failed · check password"
		} else if reason == "failed" && msg.saved {
			reason = "failed · f new password" // пароль роутера могли сменить
		}
		if msg.hidden != "" {
			m.listErr = msg.hidden + ": " + reason
		} else {
			m.errs[msg.path] = reason
		}

	case disconnectMsg:
		if m.working[msg.path] == jobOther {
			delete(m.working, msg.path)
		}
		if msg.err == nil {
			break
		}
		for p, j := range m.working { // не отменилось — подключение идёт дальше
			if j == jobCancel {
				m.working[p] = jobConnect
			}
		}
		if reason := describe(msg.err); reason != "not connected" { // уже отключились — и хорошо
			m.errs[msg.path] = reason
		}

	case scanTickMsg:
		if msg.gen != m.scanGen {
			return m, nil // отсчёт сброшен ручным R
		}
		if m.tab != tabAvailable {
			// Сканирование мешает самому подключению, а списка сетей сейчас
			// не видно: просканируем, когда на него вернутся.
			m.stale = true
			return m, scanAfter(m.scanGen)
		}
		return m, tea.Batch(m.rescan(), scanAfter(m.scanGen))

	case secretMsg:
		v := m.secret
		if v == nil || msg.gen != v.gen {
			for i := range msg.pass { // показ уже скрыли — пароль не нужен
				msg.pass[i] = 0
			}
			return m, nil
		}
		if msg.err != nil {
			v.err = msg.err.Error()
		} else {
			v.pass = msg.pass
			m.fitSecret()
		}
		m.follow()
		gen := v.gen
		return m, tea.Tick(RevealFor, func(time.Time) tea.Msg { return hideMsg{gen} })

	case authRequestMsg:
		a := &authField{req: msg.req, picked: time.Now()}
		if v := m.secret; v != nil && v.pass == nil && v.err == "" && !v.open {
			a.what = strings.TrimSuffix(askText[map[revealKind]string{showPassword: "p", showQR: "g"}[v.kind]], "?")
			v.auth = a
		} else if m.bt.enabling && m.bt.auth == nil && m.field == nil && m.vpn.add == nil && !m.leaving {
			a.what = "turn on bluetooth service"
			m.bt.auth = a
			if m.tab != tabBT { // поле видно только там
				return m, tea.Batch(m.openTab(tabBT), m.waitAuth(), a.watch())
			}
		} else if m.vpn.authFor != "" && m.vpn.auth == nil && !m.leaving {
			a.what = "delete " + m.vpn.authFor
			if m.vpn.authFor == authForAdd {
				a.what = "add vpn"
			}
			m.vpn.auth = a
		} else {
			go msg.req.Cancel() // пароль сейчас никто не ждёт — отказ
			return m, m.waitAuth()
		}
		m.follow() // под строкой появилось поле
		return m, tea.Batch(m.waitAuth(), a.watch())

	case authResultMsg:
		if a := m.activeAuth(); a.of(msg.req) {
			a.result(msg.err)
			if msg.err == nil {
				m.closeAuth() // принят — дальше ответит помощник
			}
		}

	case authGoneMsg:
		if a := m.activeAuth(); a.of(msg.req) {
			a.wipe()
			m.closeAuth()
		}

	case hideMsg:
		if m.secret != nil && m.secret.gen == msg.gen {
			m.hideSecret()
		}

	case knownMsg:
		delete(m.working, msg.path)
		if msg.err != nil {
			m.errs[msg.path] = describe(msg.err)
		}

	case scanMsg:
		if msg.err != nil {
			m.listErr = "scan: " + describe(msg.err)
		}

	case diagMsg:
		s := m.status()
		if s.kind != kConnected || msg.dev != s.devPath {
			// Пока спрашивали, подключение сменилось: ответ не про него.
			m.hasDiag = false
			if s.kind == kConnected {
				return m, m.askDiag(s.devPath)
			}
			m.polling = false
			return m, nil
		}
		m.diag, m.hasDiag = msg.d, msg.err == nil
		return m, tea.Tick(DiagEvery, func(time.Time) tea.Msg { return diagTickMsg{} })

	case diagTickMsg:
		if s := m.status(); s.kind == kConnected {
			return m, m.askDiag(s.devPath)
		}
		m.polling, m.hasDiag = false, false

	case pulseMsg:
		m.now = time.Time(msg)
		if !m.animating() {
			m.ticking = false
			return m, nil
		}
		return m, pulse()

	case tea.KeyReleaseMsg:
		if m.help && m.releases && theme.Key(tea.KeyPressMsg(msg)) == "h" {
			m.help = false
		}

	case tea.KeyPressMsg:
		return m.key(msg)
	}
	return m, nil
}

// follow держит курсор на той же сети, когда список меняется, и видимым.
func (m *model) follow() {
	paths := m.paths()
	if f := m.field; f != nil && f.kind == fPassword {
		if _, ok := m.snap.Networks[f.net]; !ok {
			f.wipe() // сеть ушла из зоны, пока вводили пароль
			m.field = nil
		}
	}
	n := m.input().count()
	switch {
	case m.field != nil && m.field.kind != fPassword:
		m.cursor = 0 // строка скрытой сети — первая
	case m.cursor >= 0:
		prev := m.cursor
		m.cursor = -1
		for i, p := range paths {
			if p == m.sel {
				m.cursor = i
			}
		}
		if m.cursor < 0 && len(paths) > 0 { // сеть пропала — ближайшая строка
			m.cursor = min(prev, len(paths)-1)
			m.sel = paths[m.cursor]
		}
	}
	if n == 0 {
		m.cursor = -1
	}
	vis := m.visibleRows()
	switch {
	case m.cursor >= 0 && m.cursor < m.offset:
		m.offset = m.cursor
	case m.cursor >= m.offset+vis:
		m.offset = m.cursor - vis + 1
	}
	m.offset = max(0, min(m.offset, n-vis))
}

// move двигает курсор: ↑ с первой строки — на radio.
func (m *model) move(dir int) {
	n := m.input().count()
	m.cursor = min(max(m.cursor+dir, -1), n-1)
	m.sel = ""
	if p := m.paths(); m.cursor >= 0 && m.cursor < len(p) {
		m.sel = p[m.cursor]
	}
	m.follow()
}

func (m model) key(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	k := theme.Key(msg)
	if m.leaving {
		switch k {
		case "ctrl+c":
			return m.close() // действие доведёт до конца Finish
		case "esc", "backspace":
			m.leaving = false // остаёмся
		}
		return m, nil
	}
	if k == "ctrl+c" {
		return m.exit()
	}
	if m.field != nil {
		return m.fieldKey(msg, k)
	}
	if m.activeAuth() != nil {
		return m.authKey(msg, k)
	}
	if m.tab == tabVPN && m.vpn.add != nil {
		return m.addKey(msg, k)
	}
	if m.tab == tabBT && m.bt.query != nil {
		return m.btQueryKey(msg, k)
	}
	if k == "backspace" {
		k = "esc" // вне полей ввода Backspace — то же, что Esc
	}
	if m.secret != nil {
		m.hideSecret() // пароль и QR скрывает любая клавиша — и только
		return m, nil
	}
	if m.ask != "" {
		return m.askKey(k)
	}
	if m.vpn.ask != "" {
		return m.vpnAskKey(k)
	}
	if m.bt.ask != "" {
		return m.btAskKey(k)
	}
	if m.devs != nil {
		return m.devKey(k)
	}
	if items := m.menuOpen(); items != nil {
		return m.menuKey(k, items)
	}
	if k == "q" || k == "esc" {
		return m.exit()
	}
	if !m.loaded {
		return m, nil
	}
	clear(m.notes) // серые пометки — до следующей клавиши
	m.listErr = ""
	s := m.status()
	switch k {
	case "h":
		if !m.embedded { // во встроенном подсказки показывает хозяин
			m.help = !m.help || m.releases // без сообщений об отпускании — переключатель
		}
	case "up", "k":
		m.move(-1)
	case "down", "j":
		m.move(+1)
	case "left", "right":
		if !m.mini {
			cmd := m.switchTab(k)
			return m, cmd
		}
	case "enter":
		if m.tab == tabBT {
			return m.btKey(k)
		}
		if m.cursor < 0 {
			return m.radioEnter(s)
		}
		if m.tab == tabVPN {
			return m.vpnEnter()
		}
		if r, ok := m.knownAt(); ok {
			m.menu = &actionMenu{path: r.path} // известная сеть — меню действий
			m.follow()
			return m, nil
		}
		if rows := m.rows(); m.tab == tabAvailable && m.cursor < len(rows) {
			return m.rowEnter(s, rows[m.cursor])
		}
	case "d":
		if m.tab != tabBT {
			return m.openDevs(), nil
		}
	case "c", "f", "p", "g", "t", "x":
		if m.tab == tabBT {
			return m.btKey(k)
		}
		if m.tab == tabVPN && k == "x" {
			return m.vpnAskDelete()
		}
		if rows := m.rows(); k == "f" && m.tab == tabAvailable && m.cursor >= 0 && m.cursor < len(rows) && rows[m.cursor].newPass() {
			r := rows[m.cursor]
			return m.askNewPass(r.path, r.path, r.name), nil
		}
		// Действия меню — и без меню, сразу клавишей.
		if r, ok := m.knownAt(); ok {
			for _, it := range menuItems(r) {
				if it.key == k {
					return m.runItem(k)
				}
			}
		}
	case "r":
		if m.tab == tabBT {
			return m.btKey(k)
		}
		if m.cursor < 0 && s.kind == kFailed {
			return m.retry()
		}
		if m.tab == tabVPN {
			clear(m.vpn.errs)
			return m, m.vpnLoad()
		}
		if cmd := m.rescan(); cmd != nil {
			m.scanGen++ // отсчёт авторескана — заново
			return m, tea.Batch(cmd, scanAfter(m.scanGen))
		}
	case "a":
		if m.tab == tabVPN {
			return m.vpnOpenAdd()
		}
		if m.tab == tabAvailable && s.on() && s.kind != kFailed {
			m.field = &field{kind: fHiddenName, picked: time.Now()}
			m.cursor, m.sel, m.offset = 0, "", 0
		}
	}
	return m, nil
}

// switchTab — ←/→ по вкладкам (по кругу). Курсор в списке — на первую
// строку новой вкладки, на radio — остаётся. Вернулись к сетям вокруг, а
// авторескан за это время пропускали, — сканируем сразу.
func (m *model) switchTab(k string) tea.Cmd {
	n := len(m.tabs())
	d := 1
	if k == "left" {
		d = n - 1
	}
	return m.openTab(tab((int(m.tab) + d) % n))
}

// tabs — имена вкладок этого окна.
func (m model) tabs() []string {
	switch {
	case m.mini:
		return tabNames[:tabKnown]
	case m.bt.c == nil:
		return tabNames[:tabBT]
	}
	return tabNames[:]
}

// openTab открывает вкладку t.
func (m *model) openTab(t tab) tea.Cmd {
	m.tab = t
	m.offset, m.sel = 0, ""
	if m.cursor >= 0 {
		m.cursor = 0
		if p := m.paths(); len(p) > 0 {
			m.sel = p[0]
		}
	}
	m.follow()
	air := m.btAir()
	if m.tab != tabAvailable || !m.stale {
		return air
	}
	m.stale = false
	m.scanGen++
	return tea.Batch(air, m.rescan(), scanAfter(m.scanGen))
}

// menuKey — клавиша при открытом меню (CLAUDE.md): ↑/↓ — выбрать пункт,
// Enter — выполнить выбранный, буква пункта — выполнить сразу, Esc —
// закрыть.
func (m model) menuKey(k string, items []menuItem) (tea.Model, tea.Cmd) {
	switch k {
	case "esc":
		m.menu = nil
		m.follow()
		return m, nil
	case "up", "k":
		m.menu.sel = (m.menu.sel + len(items) - 1) % len(items)
		return m, nil
	case "down", "j":
		m.menu.sel = (m.menu.sel + 1) % len(items)
		return m, nil
	case "enter":
		return m.runItem(items[min(m.menu.sel, len(items)-1)].key)
	}
	for _, it := range items {
		if it.key == k {
			return m.runItem(k)
		}
	}
	return m, nil
}

// runItem — пункт меню действий над известной сетью.
func (m model) runItem(key string) (tea.Model, tea.Cmd) {
	r, ok := m.knownAt()
	m.menu = nil
	m.follow()
	if j := m.working[r.path]; !ok || j == jobCancel || j == jobOther || j == jobConnect && key != "c" {
		return m, nil
	}
	delete(m.errs, r.path)
	w := m.w
	switch key {
	case "c":
		if r.connected || r.connecting {
			return m.disconnect(r.path)
		}
		return m.connect(r.path, r.net, r.name, r.typ == "psk")
	case "f":
		return m.askNewPass(r.path, r.net, r.name), nil
	case "t":
		m.working[r.path] = jobOther
		return m, func() tea.Msg { return knownMsg{r.path, w.setAutoConnect(r.path, !r.auto)} }
	case "x", "p":
		m.ask, m.askAct = r.path, key // забыть и показать пароль — только после вопроса и Enter
	case "g":
		if r.typ == "open" {
			return m.show(r, showQR) // у открытой сети секрета нет — без вопроса
		}
		m.ask, m.askAct = r.path, key
	}
	return m, nil
}

// connect — подключиться к известной или открытой сети net; path — её
// строка, saved — у неё сохранённый пароль.
func (m model) connect(path, net dbus.ObjectPath, name string, saved bool) (tea.Model, tea.Cmd) {
	m.starting(path)
	w := m.w
	return m, func() tea.Msg { return connectMsg{path: path, saved: saved, err: w.connect(net, name, "")} }
}

// starting — начинаем подключение строки path. Другое, если шло, iwd
// оборвёт сам: это не ошибка.
func (m *model) starting(path dbus.ObjectPath) {
	m.dropConnects()
	m.working[path] = jobConnect
}

// dropConnects — подключения, что в пути, больше не нужны: чем бы они ни
// кончились, это не ошибка.
func (m *model) dropConnects() {
	for p, j := range m.working {
		if j == jobConnect {
			m.working[p] = jobCancel
		}
	}
}

// disconnect — отключиться от сети строки path или отменить подключение к ней.
func (m model) disconnect(path dbus.ObjectPath) (tea.Model, tea.Cmd) {
	m.dropConnects()
	if m.working[path] == jobNone {
		m.working[path] = jobOther
	}
	w, dev := m.w, m.status().devPath
	return m, func() tea.Msg { return disconnectMsg{path, w.disconnect(dev)} }
}

// askNewPass — F: поле нового пароля для сохранённой сети net в строке path.
func (m model) askNewPass(path, net dbus.ObjectPath, name string) model {
	if m.working[path] == jobNone {
		delete(m.errs, path)
		m.field = &field{kind: fPassword, path: path, net: net, name: name, again: true, picked: time.Now()}
	}
	return m
}

// show — показать под строкой пароль или QR сети r. Пароль сети с паролем
// читает помощник (через pkexec — пароль системы каждый раз).
func (m model) show(r knownRow, kind revealKind) (tea.Model, tea.Cmd) {
	m.hideSecret()
	m.sGen++
	m.secret = &secretView{path: r.path, kind: kind, name: r.name, hidden: r.hidden, open: r.typ == "open", gen: m.sGen}
	gen := m.sGen
	if m.secret.open {
		m.fitSecret()
		m.follow()
		return m, tea.Tick(RevealFor, func(time.Time) tea.Msg { return hideMsg{gen} })
	}
	m.follow()
	return m, m.reveal(r.name, gen)
}

// fitSecret — построить показанный QR под размер окна.
func (m *model) fitSecret() {
	if m.secret == nil {
		return
	}
	w, h := m.width, m.height
	if h > 0 {
		h = max(h-qrRows, 1)
	}
	if w > 0 {
		w = max(w-labelIn, 1)
	}
	m.secret.fit(m.st, w, h)
}

// hideSecret скрывает пароль или QR и затирает их. Если ещё ждали
// пароль системы — отказываемся от него.
func (m *model) hideSecret() {
	v := m.secret
	if v == nil {
		return
	}
	if a := v.auth; a != nil {
		a.refuse()
	}
	v.wipe()
	m.secret = nil
}

// activeAuth — поле пароля системы, которое ждёт ввода: для показа
// пароля сети или для VPN; nil — никакое.
func (m model) activeAuth() *authField {
	if v := m.secret; v != nil && v.auth != nil {
		return v.auth
	}
	if m.bt.auth != nil {
		return m.bt.auth
	}
	return m.vpn.auth
}

// closeAuth убирает поле пароля системы: запрос кончился.
func (m *model) closeAuth() {
	if v := m.secret; v != nil && v.auth != nil {
		v.auth = nil
	} else if m.bt.auth != nil {
		m.bt.auth = nil
	} else {
		m.vpn.auth = nil
	}
	m.follow()
}

// dropAuth — отказаться от пароля системы: поле закрыть, polkit — отказ.
func (m *model) dropAuth() {
	if v := m.secret; v != nil && v.auth != nil {
		m.hideSecret()
		m.follow()
		return
	}
	if a := m.bt.auth; a != nil {
		a.refuse()
		m.bt.auth = nil
		return
	}
	m.vpn.dropAuth()
}

// authKey — клавиша в поле пароля системы: буквы — в поле, Enter —
// проверить, Esc или Backspace на пустом поле — отказаться.
func (m model) authKey(msg tea.KeyPressMsg, k string) (tea.Model, tea.Cmd) {
	a := m.activeAuth()
	if a.checking {
		return m, nil // ждём ответ помощника polkit
	}
	switch k {
	case "esc":
		m.dropAuth()
		return m, nil
	case "backspace":
		if len(a.text) == 0 {
			m.dropAuth()
			return m, nil
		}
	case "enter":
		return m, a.submit()
	}
	a.key(msg)
	return m, nil
}

// askKey — клавиша, пока у строки вопрос «forget?» (CLAUDE.md): Enter
// подтверждает, X ещё раз ничего не меняет, любая другая клавиша (и Esc)
// снимает вопрос и больше ничего не делает.
func (m model) askKey(k string) (tea.Model, tea.Cmd) {
	path, act := m.ask, m.askAct
	switch k {
	case act:
		return m, nil // та же клавиша ещё раз — ничего
	case "enter":
		m.ask, m.askAct = "", ""
		if act == "p" || act == "g" {
			r, ok := m.knownAt()
			if !ok || r.path != path {
				return m, nil
			}
			kind := showPassword
			if act == "g" {
				kind = showQR
			}
			return m.show(r, kind)
		}
		w := m.w
		m.working[path] = jobOther
		return m, func() tea.Msg { return knownMsg{path, w.forget(path)} }
	}
	m.ask, m.askAct = "", ""
	return m, nil
}

// exit — закрыть окно. Идёт действие с VPN — сначала дождаться его конца:
// брошенная на полпути смена оставила бы без сети.
func (m model) exit() (tea.Model, tea.Cmd) {
	if m.field != nil {
		m.field.wipe()
	}
	m.hideSecret()
	m.vpn.wipe()
	if a := m.bt.auth; a != nil {
		a.refuse()
		m.bt.auth = nil
	}
	if m.embedded { // окно ещё откроют снова: не закрываемся, картинки оставляем
		return m, func() tea.Msg { return DoneMsg{} }
	}
	if m.vpn.working() {
		m.leaving = true
		return m, nil
	}
	return m.close()
}

// leave — действие с VPN кончилось, а окно ждало этого, чтобы закрыться.
// Не вышло — остаёмся: иначе ошибку никто не увидит. Отказ от пароля — не
// ошибка: окно и закрывали.
func (m model) leave(err error) (model, tea.Cmd) {
	switch {
	case !m.leaving || m.vpn.working():
		return m, nil
	case err != nil && !errors.Is(err, errCanceled):
		m.leaving = false
		return m, nil
	}
	mm, cmd := m.close()
	return mm.(model), cmd
}

// close закрывает окно сразу.
func (m model) close() (tea.Model, tea.Cmd) {
	m.quit = true
	return m, tea.Sequence(tea.Raw(m.ant.forget()+m.vmap.pics.Forget()), tea.Quit) // картинки — из памяти терминала
}

// radioEnter — Enter на radio переключает сразу, без вопроса. Аппаратную
// блокировку программно не снять, при ошибке — только R.
func (m model) radioEnter(s status) (tea.Model, tea.Cmd) {
	if m.busy {
		return m, nil // действие уже идёт
	}
	switch {
	case s.on():
		return m, m.power(false)
	case s.kind == kOff:
		return m, m.power(true)
	}
	return m, nil
}

// retry — R при ошибке: повторить то, что не вышло, или проверить снова.
func (m model) retry() (tea.Model, tea.Cmd) {
	if m.busy {
		return m, nil
	}
	if m.actErr != "" {
		return m, m.power(m.lastOn)
	}
	m.w.poke() // ошибка не наша (iwd не запущен и т. п.) — проверить снова
	return m, nil
}

// rowEnter — Enter на сети: подключённая — отключиться; подключается —
// отменить; известная или открытая — подключиться; с паролем — поле
// пароля в строке; WEP и незнакомая корпоративная — «not supported».
func (m model) rowEnter(s status, r netRow) (tea.Model, tea.Cmd) {
	if j := m.working[r.path]; j == jobCancel || j == jobOther {
		return m, nil
	}
	delete(m.errs, r.path)
	switch {
	case r.active || r.path == s.netPath:
		return m.disconnect(r.path)
	case !r.supported():
		m.notes[r.path] = "not supported"
	case r.known || r.typ == "open":
		return m.connect(r.path, r.path, r.name, r.known && r.typ == "psk")
	default:
		m.field = &field{kind: fPassword, path: r.path, net: r.path, name: r.name, picked: time.Now()}
	}
	return m, nil
}

// fieldKey — клавиша, пока в строке поле ввода: буквы — в поле, Enter —
// дальше, Esc или Backspace на пустом поле — отмена.
func (m model) fieldKey(msg tea.KeyPressMsg, k string) (tea.Model, tea.Cmd) {
	f := m.field
	cancel := func() (tea.Model, tea.Cmd) {
		f.wipe()
		m.field = nil
		m.follow()
		return m, nil
	}
	switch k {
	case "esc":
		return cancel()
	case "backspace":
		if len(f.text) == 0 {
			return cancel()
		}
	case "enter":
		return m.submit()
	}
	if text, ok, err := editText(msg, f.text, f.check()); ok {
		f.text = text
		f.say(err)
	}
	return m, nil
}

// submit — Enter в поле.
func (m model) submit() (tea.Model, tea.Cmd) {
	f := m.field
	n := len(f.text)
	if f.kind == fHiddenName {
		if n == 0 {
			return m, nil
		}
		m.field = &field{kind: fHiddenPass, name: string(f.text), picked: time.Now()}
		return m, nil
	}
	if (f.kind == fPassword || n > 0) && (n < passMin || n > passMax) {
		f.err = "8–63 characters"
		return m, nil
	}
	pass := string(f.text)
	f.wipe()
	m.field = nil
	w, s := m.w, m.status()
	if f.kind == fHiddenPass {
		m.starting("")
		m.follow()
		return m, func() tea.Msg {
			return connectMsg{hidden: f.name, withPass: pass != "", err: w.connectHidden(s.devPath, f.name, pass)}
		}
	}
	m.starting(f.path)
	return m, func() tea.Msg {
		return connectMsg{path: f.path, withPass: true, err: w.connect(f.net, f.name, pass)}
	}
}

// hints — подсказки клавиш для того, что сейчас под курсором.
func (m model) hints() []theme.KeyHint {
	quit := theme.KeyHint{Key: "q", Do: "quit"}
	if m.embedded {
		quit.Do = "back" // окно закрывается, программа-хозяин — нет
	}
	if m.leaving {
		return []theme.KeyHint{{Key: "esc", Do: "stay"}}
	}
	if f := m.field; f != nil {
		do := "connect"
		if f.kind == fHiddenName {
			do = "next"
		}
		return []theme.KeyHint{{Key: "enter", Do: do}, {Key: "esc", Do: "cancel"}}
	}
	if m.activeAuth() != nil {
		return []theme.KeyHint{{Key: "enter", Do: "confirm"}, {Key: "esc", Do: "cancel"}}
	}
	if m.tab == tabVPN && (m.vpn.add != nil || m.vpn.ask != "") {
		return m.vpnHints()
	}
	if m.tab == tabBT {
		return m.btHints()
	}
	if m.secret != nil {
		return []theme.KeyHint{{Key: "any key", Do: "hide"}}
	}
	if m.ask != "" {
		do := map[string]string{"x": "forget", "p": "show password", "g": "show qr"}[m.askAct]
		return []theme.KeyHint{{Key: "enter", Do: do}, {Key: "esc", Do: "cancel"}}
	}
	if m.devs != nil {
		n := strconv.Itoa(len(devRows(m.snap)))
		return []theme.KeyHint{{Key: "enter", Do: "select"}, {Key: "1–" + n, Do: "adapter"}, {Key: "esc", Do: "close"}}
	}
	if items := m.menuOpen(); items != nil {
		keys := ""
		for _, it := range items {
			keys += it.key
		}
		return []theme.KeyHint{{Key: "enter", Do: "select"}, {Key: keys, Do: "action"}, {Key: "esc", Do: "close"}}
	}
	s := m.status()
	tabs := theme.KeyHint{Key: "←→", Do: "tabs"}
	if m.cursor < 0 {
		h := radioHints(s)
		h = h[:len(h)-1] // выход — последним
		if s.on() && len(m.paths()) > 0 {
			h = append(h, theme.KeyHint{Key: "↓", Do: "networks"})
		}
		if m.severalDevs() {
			h = append(h, theme.KeyHint{Key: "d", Do: "adapter"})
		}
		return append(h, quit)
	}
	if m.tab == tabVPN {
		return m.vpnHints()
	}
	if m.tab == tabKnown {
		h := []theme.KeyHint{{Key: "enter", Do: "menu"}}
		if r, ok := m.knownAt(); ok {
			for _, it := range menuItems(r) {
				do := it.do
				switch it.key { // коротко: строка подсказок не резиновая
				case "t":
					do = "auto"
				case "p":
					do = "pass"
				case "f":
					do = "new pass"
				case "g":
					do = "qr"
				}
				h = append(h, theme.KeyHint{Key: it.key, Do: do})
			}
		}
		return append(h, tabs, theme.KeyHint{Key: "r", Do: "rescan"}, quit)
	}
	var h []theme.KeyHint
	if rows := m.rows(); m.cursor < len(rows) {
		switch r := rows[m.cursor]; {
		case r.path == s.netPath && !s.blinking():
			h = append(h, theme.KeyHint{Key: "enter", Do: "disconnect"})
		case r.active || r.path == s.netPath:
			h = append(h, theme.KeyHint{Key: "enter", Do: "cancel"})
		case r.supported():
			h = append(h, theme.KeyHint{Key: "enter", Do: "connect"})
			if r.newPass() {
				h = append(h, theme.KeyHint{Key: "f", Do: "new pass"})
			}
		}
	}
	if m.mini {
		return append(h, theme.KeyHint{Key: "r", Do: "rescan"}, theme.KeyHint{Key: "a", Do: "hidden"}, quit)
	}
	return append(h, tabs, theme.KeyHint{Key: "r", Do: "rescan"}, theme.KeyHint{Key: "a", Do: "hidden"}, quit)
}

func (m model) View() tea.View {
	var v tea.View
	switch {
	case m.quit:
		v = tea.NewView("") // пустой кадр — блок стирается, как в mnt
	case !m.ready():
		v = tea.NewView("") // снимок придёт через миг
	default:
		s, d, hasDiag := m.top()
		var mc mapCell
		if m.mapShown() {
			r, ok := m.vpn.current()
			mc = m.vmap.view(m.st, r, ok, m.now)
		}
		list := m.input()
		if m.blurred {
			list.cursor = -2 // курсора нет нигде: ни на radio, ни в списке
		}
		v = tea.NewView(render(screen{
			st: m.st, now: m.now, s: s, d: d, hasDiag: hasDiag, tabs: m.tabs(), width: m.width, height: m.height, window: m.window, mini: m.mini, embedded: m.embedded,
			av: m.ant.view(m.st, s, d, hasDiag, m.now), list: list, radio: m.cursor < 0 && !m.blurred && m.devs == nil,
			hints: m.hints(), help: m.help, listErr: m.tabErr(), vpn: m.vpn, mc: mc, leaving: m.leaving,
		}))
	}
	v.AltScreen = m.window                  // окно — целиком наше
	v.KeyboardEnhancements = theme.Keyboard // клавиши на любой раскладке
	return v
}

// tabErr — ошибка в линии с вкладками: у вкладки vpn — своя.
func (m model) tabErr() string {
	if m.tab == tabVPN {
		return m.vpn.err
	}
	if m.tab == tabBT {
		return m.bt.note
	}
	return m.listErr
}
