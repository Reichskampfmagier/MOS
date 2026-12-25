package main

import (
	"os"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"magicos/internal/logo"
	"magicos/internal/power"
	"magicos/internal/theme"
)

// Вход — как в консоли (tty): одно поле, сначала логин, Enter — greetd
// открывает сессию PAM и просит пароль, тогда то же поле просит пароль
// (звёздочки), Enter — проверка. Неверно — «login incorrect» и снова логин.
// Сколько попыток — решает PAM (pam_faillock: три неверных подряд —
// вход заблокирован на 10 минут). Всё, что говорит PAM, экран показывает
// под рамкой, целиком: и пока ждёт (приложите палец), и пока просит
// пароль, и после отказа. Сказал уже после пароля, а вход удался (скоро
// кончится пароль), — сессия запускается через readWait или по клавише,
// чтобы это успели прочитать.

type phase int

const (
	askLogin    phase = iota // поле просит логин
	askPassword              // поле просит пароль (или другое, что спросит PAM)
)

const (
	loginLimit  = 64   // знаков в логине
	secretLimit = 1024 // и в пароле
)

type model struct {
	st            theme.Styles
	width, height int
	g             greeter
	session       []string // чем запускать сессию человека
	demo          bool

	phase    phase
	busy     bool // ждём ответа greetd
	user     []rune
	secret   []rune   // набранный ответ: пароль или то, что спросил PAM
	visible  bool     // PAM спросил то, что можно показывать (не пароль)
	prompt   string   // что спросил PAM, если не пароль
	notes    []string // что сказал PAM в этой попытке (info, error)
	late     bool     // и сказал уже после пароля
	note     string   // вместо пустого поля логина: почему не вошли
	cancel   bool     // нажали Esc, пока ждали greetd: отменить, как ответит
	reading  bool     // вошли, но PAM что-то сказал: дать прочитать
	starting bool     // пароль принят, запускаем сессию
	started  bool     // сессия запущена: экран входа закрывается
	err      error    // связь с greetd потеряна: выйти с ошибкой

	now    time.Time // кадр мигания
	beat   int       // какой по счёту таймер мигания сейчас: прежние не считаются
	picked time.Time // когда поле стало просить то, что просит: место ввода сразу гаснет
	caps   bool      // Caps Lock: kitty присылает его с каждой клавишей
	host   string    // имя компьютера — в верхней линии, как «host login:» в консоли
	layout string    // раскладка экрана входа, коротко: US

	// Автосон: сколько осталось до сна (сторож power-conf пишет раз в
	// секунду). sleepOK — отсчёт идёт; иначе (автосон выключен, кто-то
	// вошёл на другом терминале) верхняя линия — просто серая.
	logo   *theme.Pics // картинка логотипа у терминала (internal/logo)
	cw, ch int         // размер знака в пикселях; 0 — неизвестен (логотип — знаками)

	revealed  bool            // экран показан (логотип готов или ждать больше нечего)
	bgKnown   bool            // терминал сообщил цвет фона
	shine     []theme.PicSpec // кадры блика
	shineBase string          // для какого логотипа (ключ неподвижного) кадры
	shineAt   time.Time       // когда блик начался; нулевое — ещё нет
	shineWait time.Time       // когда все кадры у терминала и пошёл отсчёт до блика; нулевое — отсчёта нет
	shineDone bool            // блик прошёл (или уже не нужен)

	sleep     power.AutosleepStatus
	sleepOK   bool
	readSleep func(now time.Time) (power.AutosleepStatus, bool)
}

// greetMsg — ответ greetd на запрос kind.
type greetMsg struct {
	kind string
	resp response
	err  error
}

func newModel(g greeter, session []string) model {
	host, _ := os.Hostname()
	now := time.Now()
	return model{st: theme.New(), g: g, session: session, now: now, picked: now, logo: theme.NewPics(logo.ID),
		host: host, layout: layoutShort(os.Getenv("XKB_DEFAULT_LAYOUT")),
		readSleep: func(now time.Time) (power.AutosleepStatus, bool) {
			return power.ReadAutosleepStatus(power.AutosleepStatusPath, now)
		}}
}

// sleepMsg — отсчёт автосна прочитан.
type sleepMsg struct {
	s  power.AutosleepStatus
	ok bool
}

// watchSleep — прочитать отсчёт автосна сейчас (delay 0) или через delay.
func (m model) watchSleep(delay time.Duration) tea.Cmd {
	read := m.readSleep
	if delay == 0 {
		return func() tea.Msg { s, ok := read(time.Now()); return sleepMsg{s, ok} }
	}
	return tea.Tick(delay, func(t time.Time) tea.Msg { s, ok := read(t); return sleepMsg{s, ok} })
}

// layoutShort — первая раскладка XKB коротко: «us,ru» — US. Экран входа
// работает на первой раскладке (пароли обычно латиницей), без переключения:
// cage берёт её из XKB_DEFAULT_LAYOUT, а без неё — us.
func layoutShort(xkb string) string {
	l, _, _ := strings.Cut(xkb, ",")
	if l = strings.TrimSpace(l); l == "" {
		l = "us"
	}
	return strings.ToUpper(l)
}

// pulseMsg — кадр мигания.
type pulseMsg struct {
	t    time.Time
	beat int
}

// after — tea.Tick; в тестах подменяется.
var after = tea.Tick

// look — всё, что на экране меняется само, от времени: место ввода,
// «идёт процесс», секунды до сна.
func (m model) look(t time.Time) (v struct {
	caret, progress bool
	sleep           int
}) {
	if m.busy {
		v.progress = theme.ProgressOn(t)
	} else {
		v.caret = theme.BlinkOn(t, m.picked)
	}
	if m.sleepOK {
		v.sleep = m.sleepLeft(t)
	}
	return v
}

// pulse — следующий кадр мигания: не каждые PulseFrame, а когда на экране
// что-то переменится, но не позже чем через секунду.
func (m model) pulse() tea.Cmd {
	now, beat := time.Now(), m.beat
	d := theme.PulseFrame
	for ; d < time.Second && m.look(now.Add(d)) == m.look(now); d += theme.PulseFrame {
	}
	return after(d, func(t time.Time) tea.Msg { return pulseMsg{t, beat} })
}

// send — запрос к greetd в фоне; ответ придёт greetMsg.
func (m model) send(r request) tea.Cmd {
	g := m.g
	return func() tea.Msg {
		resp, err := g.send(r)
		return greetMsg{r.Type, resp, err}
	}
}

func (m model) Init() tea.Cmd {
	return tea.Batch(tea.RequestBackgroundColor, m.pulse(), m.watchSleep(0),
		tea.Tick(bgWait, func(time.Time) tea.Msg { return bgTimeoutMsg{} }),
		tea.Tick(revealWait, func(time.Time) tea.Msg { return revealMsg{} }))
}

// Экран появляется целиком, когда картинка логотипа уже у терминала:
// рамка и логотип — в одном кадре. Но не позже revealWait: что-то пошло
// не так — экран входа всё равно нужен.
const revealWait = 700 * time.Millisecond

type revealMsg struct{}

// bgWait — сколько ждать ответа терминала о цвете фона; не ответил —
// логотип рисуется под тёмный фон.
const bgWait = 300 * time.Millisecond

type bgTimeoutMsg struct{}

// Update — обработка сообщения и, если картинка логотипа устарела,
// передача новой терминалу.
func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	m, cmd := m.update(msg)
	switch msg.(type) {
	case tea.KeyPressMsg, greetMsg, sleepMsg: // мигать теперь может другое: ритм — заново
		m.now = time.Now()
		m.beat++
		cmd = tea.Batch(cmd, m.pulse())
	}
	// Логотип — только когда известен цвет фона: иначе его пришлось бы
	// рисовать дважды, и он появлялся бы позже.
	spec, ok := m.logoSpec()
	if !m.revealed && m.width > 0 && (!ok || m.logo.Sent(spec.Key)) {
		m.revealed = true // логотип у терминала (или картинки не будет): показать экран
	}
	if ok && m.bgKnown {
		cmd = tea.Batch(cmd, m.logo.Sync([]theme.PicSpec{spec}))
		var c tea.Cmd
		m, c = m.syncShine(spec.Key)
		cmd = tea.Batch(cmd, c)
	}
	return m, cmd
}

// Блик на логотипе (internal/logo, ShineSpecs) — один раз, когда экран
// входа появился: кадры рисуются в фоне, уходят в терминал, и как только
// все там — подождать shineDelay, и блик проходит за shineFor; потом кадры
// убираются из терминала.
//
// Блик начинается не сразу, а через shineDelay после появления экрана:
// кадры к этому моменту уже у терминала, поэтому анимация идёт без
// задержек и мерцаний, и неподвижный логотип ни разу не пропадает.
//
// Блик ускоряется, и в конце за шаг обычной перерисовки (PulseFrame) он
// прыгал бы дальше своей ширины, поэтому, пока он идёт, экран
// перерисовывается чаще — каждые shineStep, и кадров столько же.
const (
	shineDelay  = 2 * time.Second
	shineFor    = time.Second
	shineStep   = time.Second / 60
	shineFrames = int(shineFor/shineStep) + 1
)

// shineMsg — шаг блика.
type shineMsg time.Time

func shineTick() tea.Cmd {
	return tea.Tick(shineStep, func(t time.Time) tea.Msg { return shineMsg(t) })
}

// syncShine — кадры блика для логотипа key: нарисовать и передать, а
// когда все у терминала — через shineDelay запустить блик. Пока блик не
// начался, новый размер или цвет фона — новые кадры (отсчёт заново);
// начался — доигрывает до конца, а если логотип за это время сменился,
// блик просто кончается.
func (m model) syncShine(key string) (model, tea.Cmd) {
	if m.shineDone || !m.bgKnown || !m.logo.Sent(key) {
		return m, nil // кадры — после того как логотип уже на экране: не отнимать у него ядра
	}
	if key != m.shineBase {
		if !m.shineAt.IsZero() {
			return m.endShine()
		}
		m.shineWait = time.Time{} // новые кадры — отсчёт до блика заново
		drop := m.logo.Drop(m.shineKeys())
		w, h := m.logoRoom()
		m.shine, _ = logo.ShineSpecs(m.st, m.cw, m.ch, w, h, shineFrames)
		m.shineBase = key
		if drop != "" {
			return m, tea.Batch(tea.Raw(drop), m.logo.Sync(m.shine))
		}
	}
	if m.shineAt.IsZero() && m.shineReady() {
		if m.shineWait.IsZero() {
			m.shineWait = time.Now() // кадры у терминала: отсчёт до блика пошёл
		}
		if !time.Now().Before(m.shineWait.Add(shineDelay)) {
			m.shineAt = time.Now()
			m.now = m.shineAt
			return m, shineTick()
		}
	}
	return m, m.logo.Sync(m.shine)
}

func (m model) shineKeys() []string {
	keys := make([]string, len(m.shine))
	for i, s := range m.shine {
		keys[i] = s.Key
	}
	return keys
}

// shineReady — все кадры у терминала.
func (m model) shineReady() bool {
	for _, s := range m.shine {
		if !m.logo.Sent(s.Key) {
			return false
		}
	}
	return len(m.shine) > 0
}

// shineFrame — какой кадр блика показать сейчас; ok — блик идёт.
func (m model) shineFrame() (theme.PicSpec, bool) {
	if m.shineDone || m.shineAt.IsZero() {
		return theme.PicSpec{}, false
	}
	i := int(m.now.Sub(m.shineAt) * time.Duration(len(m.shine)-1) / shineFor)
	return m.shine[min(max(i, 0), len(m.shine)-1)], true
}

// endShine — блик кончился. Кадры убираются из терминала не сразу, а
// через dropAfter: иначе команда удаления может дойти до kitty раньше, чем
// кадр с неподвижным логотипом, и логотип на миг пропадает.
func (m model) endShine() (model, tea.Cmd) {
	keys := m.shineKeys()
	m.shineDone, m.shine = true, nil
	if len(keys) == 0 {
		return m, nil
	}
	return m, tea.Tick(dropAfter, func(time.Time) tea.Msg { return dropMsg(keys) })
}

// dropAfter — через сколько после блика убрать его кадры из терминала.
const dropAfter = 500 * time.Millisecond

// dropMsg — пора убрать из терминала кадры блика.
type dropMsg []string

func (m model) update(msg tea.Msg) (model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.RawMsg:
		m.logo.Delivered(msg)
	case tea.BackgroundColorMsg:
		m.st = theme.ForBackground(msg.Color)
		m.bgKnown = true // теперь цвета логотипа окончательные: можно рисовать блик
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		if theme.GraphicsOK() {
			m.cw, m.ch = theme.CellSize() // шрифт могли сменить вместе с размером
		}
	case pulseMsg:
		if msg.beat != m.beat {
			return m, nil // ритм уже новый
		}
		m.now = msg.t
		return m, m.pulse()
	case noteReadMsg:
		return m.start()
	case shineMsg:
		if m.shineDone {
			return m, nil
		}
		m.now = time.Time(msg)
		if m.now.Sub(m.shineAt) >= shineFor {
			return m.endShine()
		}
		return m, shineTick()
	case revealMsg:
		m.revealed = true
		return m, nil
	case bgTimeoutMsg:
		m.bgKnown = true
		return m, nil
	case dropMsg:
		if drop := m.logo.Drop(msg); drop != "" {
			return m, tea.Raw(drop)
		}
		return m, nil
	case sleepMsg:
		m.sleep, m.sleepOK = msg.s, msg.ok
		return m, m.watchSleep(time.Second)
	case greetMsg:
		return m.greet(msg)
	case tea.KeyPressMsg:
		m.caps = msg.Mod&tea.ModCapsLock != 0
		return m.key(msg)
	case tea.KeyReleaseMsg: // отпустили Caps Lock — уже новое положение
		m.caps = msg.Mod&tea.ModCapsLock != 0
	}
	return m, nil
}

// greet — ответ greetd.
func (m model) greet(msg greetMsg) (model, tea.Cmd) {
	if msg.err != nil {
		m.err = msg.err
		return m, tea.Quit // greetd запустит экран входа заново
	}
	if msg.kind == "cancel_session" {
		return m, nil // сессия отменена, поле уже просит логин
	}
	if m.cancel {
		m = m.reset()
		return m, m.send(cancelSession())
	}
	r := msg.resp
	switch r.Type {
	case "auth_message":
		switch r.MessageType {
		case "secret", "visible":
			m.phase, m.busy, m.visible = askPassword, false, r.MessageType == "visible"
			m.prompt = strings.ToLower(strings.TrimRight(strings.TrimSpace(theme.Safe(r.Message)), ":"))
			m.picked = time.Now()
			return m, nil
		default: // info, error — запомнить и дальше
			for l := range strings.Lines(r.Message) {
				if l = strings.TrimSpace(theme.Safe(l)); l != "" {
					m.notes = append(m.notes, l)
					m.late = m.phase == askPassword
				}
			}
			return m, m.send(next())
		}
	case "success":
		if m.starting {
			m.started = true
			return m, tea.Quit
		}
		if m.late {
			m.reading = true
			return m, after(readWait, func(time.Time) tea.Msg { return noteReadMsg{} })
		}
		return m.start()
	}
	// error: неверный логин или пароль, или сессия не запустилась.
	note, notes := "login incorrect", m.notes
	switch {
	case strings.Contains(r.Description, "NEW_AUTHTOK_REQD"):
		// Сменить пароль greetd не умеет, а обычная консоль — умеет.
		note = "password expired"
		notes = append(notes, "ctrl+alt+F2 log in there to change it")
	case len(notes) > 0:
		note = "login failed" // почему — под рамкой: например, вход заблокирован
	case r.ErrorType != "auth_error" && r.Description != "":
		note, notes = "login failed", []string{theme.Safe(r.Description)}
	}
	m = m.reset()
	m.note, m.notes = note, notes
	return m, m.send(cancelSession())
}

// readWait — сколько показывать, что PAM сказал напоследок.
const readWait = 5 * time.Second

// noteReadMsg — время прочитать вышло.
type noteReadMsg struct{}

// start — вошли: запустить сессию.
func (m model) start() (model, tea.Cmd) {
	if m.starting {
		return m, nil // уже: клавиша опередила таймер
	}
	m.reading, m.starting = false, true
	return m, m.send(startSession(m.session))
}

// reset — снова пустое поле логина.
func (m model) reset() model {
	m.phase, m.busy, m.user, m.secret, m.visible = askLogin, false, nil, nil, false
	m.notes, m.late, m.note = nil, false, ""
	m.cancel, m.reading, m.starting = false, false, false
	m.picked = time.Now()
	return m
}

func (m model) key(msg tea.KeyPressMsg) (model, tea.Cmd) {
	k := theme.Key(msg)
	if m.demo && k == "ctrl+c" {
		return m, tea.Quit
	}
	if m.reading {
		return m.start()
	}
	if m.busy {
		if k == "esc" && !m.starting {
			m.cancel = true // greetd отвечает по очереди: отмена — после ответа
		}
		return m, nil
	}
	switch k {
	case "enter":
		return m.submit()
	case "esc":
		if m.phase == askPassword { // другой логин
			m = m.reset()
			return m, m.send(cancelSession())
		}
		m.user = nil
		return m, nil
	}
	if m.phase == askLogin {
		if u, ok := theme.EditText(msg, m.user, loginLimit); ok {
			m.user, m.note = u, ""
		}
	} else if s, ok := theme.EditText(msg, m.secret, secretLimit); ok {
		m.secret = s
	}
	return m, nil
}

// submit — Enter: логин — открыть сессию, пароль — ответить PAM.
func (m model) submit() (model, tea.Cmd) {
	if m.phase == askLogin {
		if len(m.user) == 0 {
			return m, nil
		}
		m.busy, m.note, m.notes = true, "", nil
		return m, m.send(createSession(string(m.user)))
	}
	text := string(m.secret)
	m.busy, m.secret = true, nil
	return m, m.send(answer(text))
}
