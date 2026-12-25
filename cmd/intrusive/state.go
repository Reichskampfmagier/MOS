package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"magicos/internal/clock"
	"magicos/internal/safefile"
	"magicos/internal/wl"
)

// helper — один из трёх помощников. Порядок — порядок вкладок.
type helper int

const (
	eyeSaver helper = iota
	sleepSaver
	neugierGuard
	nHelpers
)

var helperNames = [nHelpers]string{"eye-saver", "sleep-saver", "neugier-guard"}

// priority — чьё действие показывать, если действия ждут несколько
// помощников: больше — важнее. Как в иерархии: сверху охрана, под ней
// перерывы, под ними сон.
var priority = [nHelpers]int{neugierGuard: 3, eyeSaver: 2, sleepSaver: 1}

// Файлы. Настройки пишет intrusive, читает графический слой (Intrusive.qml);
// состояние помощников он пишет при каждой перемене и раз в 5 секунд («я
// жив»). Время отхода ко сну хранит clock (служба clockd): оно общее.
const (
	ConfFile   = ".config/magicos/intrusive.json" // от домашней папки
	EyeState   = "magicos-eye-saver.json"         // в $XDG_RUNTIME_DIR
	SleepState = "magicos-sleep-saver.json"       // в $XDG_RUNTIME_DIR
	GuardState = "magicos-neugier-guard.json"     // в $XDG_RUNTIME_DIR
	Preview    = "magicos-night-preview.json"     // в $XDG_RUNTIME_DIR: предпросмотр температуры
	StaleTime  = 12 * time.Second                 // запись старше — помощник не работает
)

// settings — настройки из ConfFile. Время — в секундах.
type settings struct {
	Nextday      bool      `json:"nextday"` // nextday protection (заглушка)
	EyeSaver     eyeConf   `json:"eyeSaver"`
	SleepSaver   sleepConf `json:"sleepSaver"`
	NeugierGuard guardConf `json:"neugierGuard"`
}

type eyeConf struct {
	Enabled   bool `json:"enabled"`
	WarnAfter int  `json:"warnAfter"` // first warning: столько работы — рамка
	IdleReset int  `json:"idleReset"` // простой дольше — перерыв, отсчёт с нуля
	LockFor   int  `json:"lockFor"`   // lock time: на сколько win+q блокирует экран
}

type sleepConf struct {
	Enabled     bool      `json:"enabled"`
	WarnBefore  int       `json:"warnBefore"`  // first warning: за столько до отхода ко сну — рамка
	PowermenuAt int       `json:"powermenuAt"` // forced powermenu: от отхода ко сну; меньше нуля — до
	LockLogout  bool      `json:"lockLogout"`  // таймер выхода после закрытия меню нельзя отменить
	IdleLogout  idleConf  `json:"idleLogout"`  // автовыход: меню появилось, а за ПК никого
	Night       nightConf `json:"nightLight"`
}

// idleConf — автовыход по простою после появления forced powermenu.
type idleConf struct {
	Enabled bool `json:"enabled"`
	After   int  `json:"after"` // простой дольше — выход
}

// nightConf — ужелтение экрана (wlsunset).
type nightConf struct {
	Enabled bool `json:"enabled"`
	Temp    int  `json:"temp"`  // самая тёплая температура, K
	Start   int  `json:"start"` // от отхода ко сну: начинаем ужелтять
	Full    int  `json:"full"`  // от отхода ко сну: температура дошла до Temp
	Day     int  `json:"day"`   // минуты от полуночи: снова обычная
}

// guardConf — охрана: ПК оставили — взводится (красная рамка), за него
// сели — окно ожидания, за которое нужно нажать win+q (меню авторизации),
// иначе выход.
type guardConf struct {
	Enabled  bool `json:"enabled"`
	ArmAfter int  `json:"armAfter"` // простой дольше — охрана взведена
	Silent   bool `json:"silent"`   // тихий режим: без рамки
	Wait     int  `json:"wait"`     // окно ожидания: за ПК сели — успеть нажать win+q
}

// defaults — настройки, пока файла нет: все помощники выключены, а включённые внутри sleep-saver idle logout и
// night light заработают, как только его включат. Такие же — в EyeSaver.qml, SleepSaver.qml и NeugierGuard.qml.
func defaults() settings {
	return settings{
		EyeSaver: eyeConf{WarnAfter: 15 * 60, IdleReset: 5 * 60, LockFor: 20},
		SleepSaver: sleepConf{
			WarnBefore: 30 * 60, PowermenuAt: 5 * 60, IdleLogout: idleConf{Enabled: true, After: 10 * 60},
			Night: nightConf{Enabled: true, Temp: 3500, Start: -40 * 60, Full: -20 * 60, Day: 6 * 60},
		},
		NeugierGuard: guardConf{ArmAfter: 20 * 60, Wait: 10},
	}
}

// enabled — включён ли помощник h.
func (s settings) enabled(h helper) bool {
	switch h {
	case eyeSaver:
		return s.EyeSaver.Enabled
	case sleepSaver:
		return s.SleepSaver.Enabled
	}
	return s.NeugierGuard.Enabled
}

func (s *settings) setEnabled(h helper, on bool) {
	switch h {
	case eyeSaver:
		s.EyeSaver.Enabled = on
	case sleepSaver:
		s.SleepSaver.Enabled = on
	default:
		s.NeugierGuard.Enabled = on
	}
}

// eyeState — что пишет EyeSaver.qml.
type eyeState struct {
	At        int64 `json:"at"` // когда записано, мс от эпохи
	Work      int   `json:"work"`
	Counting  bool  `json:"counting"` // отсчёт идёт: после записи набежало ещё
	WarnAfter int   `json:"warnAfter"`
	Warning   bool  `json:"warning"`
	Locked    bool  `json:"locked"`
}

// sleepState — что пишет SleepSaver.qml.
type sleepState struct {
	At           int64 `json:"at"`
	Warning      bool  `json:"warning"`      // первое предупреждение: рамка под полноэкранными окнами
	Alarm        bool  `json:"alarm"`        // второе: настал bed time, рамка поверх всего
	Night        bool  `json:"night"`        // ужелтение включено
	NightRunning bool  `json:"nightRunning"` // wlsunset работает
}

// guardState — что пишет NeugierGuard.qml.
type guardState struct {
	At       int64 `json:"at"`
	Armed    bool  `json:"armed"`    // охрана взведена: красная рамка
	Waiting  bool  `json:"waiting"`  // за ПК сели: ждём win+q (меню авторизации)
	Auth     bool  `json:"auth"`     // открыто меню авторизации: ждём пароль
	Deadline int64 `json:"deadline"` // до какого момента, мс от эпохи; 0 — без срока
}

// action — что помощник требует сделать прямо сейчас.
type action struct {
	who      helper
	what     string    // коротко, по-английски: «take a break»
	deadline time.Time // до какого момента; нулевое — без срока
}

// snapshot — состояние помощников для экрана.
type snapshot struct {
	conf    settings
	running [nHelpers]bool // работает ли служба помощника
	actions []action       // чего ждут помощники; порядок любой
	work    int            // eye-saver: секунд работы с перерыва; -1 — неизвестно

	bed, wake  int  // время сна из clock, минуты от полуночи
	nightError bool // ужелтение включено, а wlsunset не работает
}

// backend — то, через что утилита узнаёт и меняет состояние.
type backend interface {
	load() (snapshot, error)     // без времени сна
	edit(func(*settings)) error  // поправить настройки в файле
	sleep() (clock.Sleep, error) // время сна из clock; ждёт не дольше clockWait
	setBed(clock.Sleep) error    // записать его в clock; тоже
	preview(temp int) error      // предпросмотр температуры; 0 — убрать
	openGamma() (gammaSetter, error)
}

// gammaSetter — гамма экранов (wl.Gamma; в тестах — подделка).
type gammaSetter interface {
	Set(temp int) error
	Close() error
}

// sleepClock — время сна в clock (служба clockd, по D-Bus).
type sleepClock interface {
	Sleep() (clock.Sleep, error)
	SetSleep(clock.Sleep) error
}

// busClock — clockd по D-Bus; подключается при первом обращении и заново
// после ошибки. Если clockd не запущен, D-Bus запустит его сам.
type busClock struct{ c *clock.Client }

func (b *busClock) client() (*clock.Client, error) {
	if b.c == nil {
		c, err := clock.Connect()
		if err != nil {
			return nil, err
		}
		b.c = c
	}
	return b.c, nil
}

func (b *busClock) Sleep() (clock.Sleep, error) {
	c, err := b.client()
	if err != nil {
		return clock.Sleep{}, err
	}
	x, err := c.Sleep()
	if err != nil {
		c.Close()
		b.c = nil
	}
	return x, err
}

func (b *busClock) SetSleep(x clock.Sleep) error {
	c, err := b.client()
	if err != nil {
		return err
	}
	return c.SetSleep(x)
}

// files — настоящий backend: настройки и состояние в файлах, время сна —
// в clock. demo — показать упавшую службу и требуемые действия.
type files struct {
	conf, state, sleepState, guardState, previewFile string
	clock                                            sleepClock
	clockBusy                                        chan struct{} // место на один вызов clock
	now                                              func() time.Time
	demo                                             bool
	demoUntil                                        time.Time
}

func newFiles(demo bool) (*files, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	run := os.Getenv("XDG_RUNTIME_DIR")
	if run == "" {
		return nil, errors.New("XDG_RUNTIME_DIR is not set")
	}
	return &files{
		conf: filepath.Join(home, ConfFile), state: filepath.Join(run, EyeState),
		sleepState: filepath.Join(run, SleepState), guardState: filepath.Join(run, GuardState), previewFile: filepath.Join(run, Preview),
		clock: &busClock{}, clockBusy: make(chan struct{}, 1),
		now: time.Now, demo: demo, demoUntil: time.Now().Add(30 * time.Second),
	}, nil
}

// readConf — настройки; файла нет — по умолчанию. Чего нет в файле —
// тоже по умолчанию.
func readConf(path string) (settings, error) {
	b, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return defaults(), err
	}
	return parseConf(b)
}

// parseConf — настройки из содержимого файла (пусто — файла нет).
func parseConf(b []byte) (settings, error) {
	s := defaults()
	if len(b) == 0 {
		return s, nil
	}
	if err := json.Unmarshal(b, &s); err != nil {
		return s, fmt.Errorf("intrusive.json: %w", err)
	}
	return s, nil
}

func (f *files) load() (snapshot, error) {
	conf, err := readConf(f.conf)
	s := snapshot{conf: conf, work: -1}

	// fresh читает состояние помощника в v; false — файла нет или он старый
	// (помощник не работает).
	fresh := func(path string, v any, at *int64) bool {
		b, rerr := os.ReadFile(path)
		return rerr == nil && json.Unmarshal(b, v) == nil && f.now().Sub(time.UnixMilli(*at)) < StaleTime
	}

	var ss sleepState
	if fresh(f.sleepState, &ss, &ss.At) {
		s.running[sleepSaver] = true
		if conf.SleepSaver.Enabled && ss.Alarm { // действия требует только второе предупреждение
			s.actions = append(s.actions, action{who: sleepSaver, what: "go to sleep"})
		}
		s.nightError = ss.Night && !ss.NightRunning
	}

	var gs guardState
	if fresh(f.guardState, &gs, &gs.At) {
		s.running[neugierGuard] = true
		if conf.NeugierGuard.Enabled && gs.Armed {
			a := action{who: neugierGuard, what: "press win+q"} // снять охрану
			if gs.Auth {
				a.what = "type the password"
			}
			if (gs.Waiting || gs.Auth) && gs.Deadline > 0 {
				a.deadline = time.UnixMilli(gs.Deadline) // не успели — выход
			}
			s.actions = append(s.actions, a)
		}
	}

	var es eyeState
	if fresh(f.state, &es, &es.At) {
		s.running[eyeSaver] = true
		if conf.EyeSaver.Enabled {
			s.work = es.Work
			if es.Counting {
				s.work += max(int(f.now().Sub(time.UnixMilli(es.At))/time.Second), 0)
			}
			if es.Warning && !es.Locked {
				s.actions = append(s.actions, action{who: eyeSaver, what: "take a break"})
			}
		}
	}

	if f.demo {
		s.running[sleepSaver] = false
		s.actions = append(s.actions,
			action{who: eyeSaver, what: "take a break"},
			action{who: neugierGuard, what: "press win+q", deadline: f.demoUntil})
	}
	return s, err
}

// clockWait — сколько ждать clockd. Переменная — для тестов.
var clockWait = 3 * time.Second

var errClock = errors.New("clock is not responding")

// ask — вызов clockd с пределом времени: зависшая служба не должна вешать
// окно. Вызов, который не дождались, доделывается сам; пока он идёт,
// новые не начинаются — иначе они копились бы.
func (f *files) ask(call func() error) error {
	limit := time.After(clockWait)
	select {
	case f.clockBusy <- struct{}{}:
	case <-limit:
		return errClock
	}
	done := make(chan error, 1)
	go func() {
		err := call()
		<-f.clockBusy
		done <- err
	}()
	select {
	case err := <-done:
		return err
	case <-limit:
		return errClock
	}
}

func (f *files) sleep() (clock.Sleep, error) {
	got := make(chan clock.Sleep, 1) // через канал: опоздавший ответ никому не мешает
	err := f.ask(func() error {
		x, err := f.clock.Sleep()
		got <- x
		return err
	})
	if err != nil {
		return clock.Sleep{}, err
	}
	return <-got, nil
}

func (f *files) setBed(x clock.Sleep) error {
	return f.ask(func() error { return f.clock.SetSleep(x) })
}

// preview пишет температуру для предпросмотра (SleepSaver.qml берёт её,
// пока запись свежая); 0 — убрать файл.
func (f *files) preview(temp int) error {
	if temp <= 0 {
		if err := os.Remove(f.previewFile); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	b, _ := json.Marshal(struct {
		Temp int   `json:"temp"`
		At   int64 `json:"at"`
	}{temp, f.now().UnixMilli()})
	return safefile.Write(f.previewFile, b, 0o644)
}

// openGamma берёт гамму экранов для предпросмотра. Пока её держит
// wlsunset (графический слой останавливает его по файлу предпросмотра),
// ждёт до GammaWait.
func (f *files) openGamma() (gammaSetter, error) {
	deadline := time.Now().Add(GammaWait)
	for {
		g, err := wl.OpenGamma()
		if err == nil {
			return g, nil
		}
		if !errors.Is(err, wl.ErrGammaBusy) || time.Now().After(deadline) {
			return nil, err
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// GammaWait — сколько ждать, пока wlsunset отпустит гамму.
const GammaWait = 3 * time.Second

// edit правит настройки по свежему содержимому файла: перемены из другого
// окна не теряются. Файл не прочитать (опечатка) — не трогаем: иначе на его
// место легли бы настройки по умолчанию.
func (f *files) edit(change func(*settings)) error {
	return safefile.Update(f.conf, 0o644, func(old []byte) ([]byte, error) {
		s, err := parseConf(old)
		if err != nil {
			return nil, err
		}
		change(&s)
		b, err := json.MarshalIndent(s, "", "\t")
		return append(b, '\n'), err
	})
}

// failing — включённые помощники, чья служба не работает.
func (s snapshot) failing() []helper {
	var out []helper
	for h := range nHelpers {
		if s.conf.enabled(h) && !s.running[h] {
			out = append(out, h)
		}
	}
	return out
}

// anyEnabled — включён ли хоть один помощник.
func (s snapshot) anyEnabled() bool {
	for h := range nHelpers {
		if s.conf.enabled(h) {
			return true
		}
	}
	return false
}

// top — самое важное из требуемых действий; ok — есть ли хоть одно.
func (s snapshot) top() (a action, ok bool) {
	for _, x := range s.actions {
		if !ok || priority[x.who] > priority[a.who] {
			a, ok = x, true
		}
	}
	return a, ok
}

// wants — требует ли помощник h действия.
func (s snapshot) wants(h helper) bool {
	for _, a := range s.actions {
		if a.who == h {
			return true
		}
	}
	return false
}
