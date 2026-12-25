package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"magicos/internal/theme"
)

// Звук ведёт PipeWire; утилита говорит с ним через pactl (сервер
// pipewire-pulse понимает протокол PulseAudio): читает устройства и потоки
// (pactl -f json list …), ждёт изменений (pactl subscribe) и меняет
// громкость, устройство по умолчанию, порт и профиль. Привязку потока к
// устройству («pinned») WirePlumber хранит в метаданных default — их читает
// и снимает pw-metadata. Своих служб и файлов состояния нет.

// Norm — громкость 100 % в единицах PulseAudio.
const Norm = 65536

// MaxPercent — выше этого громкость не поднимаем: дальше — только искажения.
const MaxPercent = 150

// MeterApp — метка потока индикатора уровня (meter.go): по ней свой поток
// не попадает в список приложений и не считается записью.
const MeterApp = "magicos.volume.meter"

// port — вход или выход устройства (динамики, наушники, HDMI).
type port struct {
	name, desc string
	avail      avail
}

type avail int

const (
	availUnknown avail = iota
	availYes
	availNo
)

// device — выход (sink) или вход (source).
type device struct {
	out      bool
	index    int
	name     string // имя узла: им устройство называют в командах
	desc     string // описание PulseAudio («USB Audio Device Analog Stereo»)
	props    map[string]string
	state    string // RUNNING, IDLE, SUSPENDED
	mute     bool
	vol      []uint32 // по каналам, в единицах PulseAudio
	channels []string // имена каналов в том же порядке (front-left…)
	spec     string   // «s16le 2ch 48000Hz»
	ports    []port
	port     string  // активный порт
	monitor  string  // у выхода — его монитор (источник, откуда слышно, что играет)
	latency  float64 // мкс, 0 — не известна
	card     string  // имя карты: у неё профили
}

// isMonitor — вход, который на самом деле монитор выхода.
func (d device) isMonitor() bool { return !d.out && d.props["device.class"] == "monitor" }

// stream — поток приложения: воспроизведение (sink-input) или запись
// (source-output).
type stream struct {
	out      bool
	index    int
	dev      int // номер устройства
	corked   bool
	mute     bool
	vol      []uint32
	channels []string
	spec     string
	props    map[string]string
}

// key — ключ потока для курсора, меню и вопроса: номер и процесс. Одного
// номера мало: после перезапуска PipeWire счёт начинается заново.
func (s stream) key() string {
	return strconv.Itoa(s.index) + "/" + s.props["application.process.id"]
}

// node — номер узла PipeWire: по нему WirePlumber хранит привязку.
func (s stream) node() int {
	n, err := strconv.Atoi(s.props["object.id"])
	if err != nil {
		return -1
	}
	return n
}

type profile struct {
	name, desc     string
	avail          bool
	prio           int
	sinks, sources int // сколько выходов и входов даёт профиль
}

// card — звуковая карта: её профиль решает, какие выходы и входы есть.
type card struct {
	name, desc string
	props      map[string]string
	active     string
	profiles   []profile // по убыванию приоритета
}

// snapshot — всё, что известно о звуке в один момент.
type snapshot struct {
	sinks, sources   []device
	playback, record []stream
	cards            []card
	defSink, defSrc  string
	pinned           map[int]bool // узел потока → привязан к устройству; false — явно следует за выбором
}

// ── разбор pactl -f json ──────────────────────────────────────────────

// num — число, которое pactl иногда пишет строкой или null.
type num float64

func (n *num) UnmarshalJSON(b []byte) error {
	s := strings.Trim(string(b), `"`)
	if s == "null" || s == "" {
		*n = 0
		return nil
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return nil // не число — не важно для нас
	}
	*n = num(f)
	return nil
}

type jsonVol struct {
	Value num `json:"value"`
}

type jsonDevice struct {
	Index       num                `json:"index"`
	State       string             `json:"state"`
	Name        string             `json:"name"`
	Description string             `json:"description"`
	Spec        string             `json:"sample_specification"`
	ChannelMap  string             `json:"channel_map"`
	Mute        bool               `json:"mute"`
	Volume      map[string]jsonVol `json:"volume"`
	Monitor     string             `json:"monitor_source"`
	Latency     struct {
		Actual num `json:"actual"`
	} `json:"latency"`
	Properties map[string]string `json:"properties"`
	Ports      []struct {
		Name         string `json:"name"`
		Description  string `json:"description"`
		Availability string `json:"availability"`
	} `json:"ports"`
	ActivePort string `json:"active_port"`
}

type jsonStream struct {
	Index      num                `json:"index"`
	Sink       num                `json:"sink"`
	Source     num                `json:"source"`
	Corked     bool               `json:"corked"`
	Mute       bool               `json:"mute"`
	Volume     map[string]jsonVol `json:"volume"`
	ChannelMap string             `json:"channel_map"`
	Spec       string             `json:"sample_specification"`
	Properties map[string]string  `json:"properties"`
}

type jsonCard struct {
	Name       string            `json:"name"`
	Properties map[string]string `json:"properties"`
	Active     string            `json:"active_profile"`
	Profiles   map[string]struct {
		Description string `json:"description"`
		Priority    num    `json:"priority"`
		Available   bool   `json:"available"`
		Sinks       num    `json:"sinks"`
		Sources     num    `json:"sources"`
	} `json:"profiles"`
}

// volumes — громкость по каналам в порядке channel_map.
func volumes(cm string, v map[string]jsonVol) ([]uint32, []string) {
	var chans []string
	for _, c := range strings.Split(cm, ",") {
		if c = strings.TrimSpace(c); c != "" {
			chans = append(chans, c)
		}
	}
	if len(chans) == 0 { // без карты каналов — как есть, по имени
		for c := range v {
			chans = append(chans, c)
		}
		sort.Strings(chans)
	}
	vol := make([]uint32, 0, len(chans))
	names := make([]string, 0, len(chans))
	for _, c := range chans {
		if x, ok := v[c]; ok {
			vol = append(vol, uint32(x.Value))
			names = append(names, c)
		}
	}
	return vol, names
}

// safeProps — свойства, чужие названия в которых можно рисовать
// (theme.Safe): заголовок вкладки или имя устройства задаёт кто угодно.
func safeProps(p map[string]string) map[string]string {
	out := make(map[string]string, len(p))
	for k, v := range p {
		out[k] = theme.Safe(v)
	}
	return out
}

func parseAvail(s string) avail {
	switch s {
	case "available":
		return availYes
	case "not available":
		return availNo
	}
	return availUnknown
}

func parseDevices(b []byte, out bool) ([]device, error) {
	var raw []jsonDevice
	if err := json.Unmarshal(b, &raw); err != nil {
		return nil, err
	}
	devs := make([]device, 0, len(raw))
	for _, r := range raw {
		d := device{
			out: out, index: int(r.Index), name: r.Name, desc: theme.Safe(r.Description), props: safeProps(r.Properties),
			state: r.State, mute: r.Mute, spec: r.Spec, port: r.ActivePort, latency: float64(r.Latency.Actual),
		}
		d.card = r.Properties["device.name"]
		if out {
			d.monitor = r.Monitor
		}
		d.vol, d.channels = volumes(r.ChannelMap, r.Volume)
		for _, p := range r.Ports {
			d.ports = append(d.ports, port{name: p.Name, desc: theme.Safe(p.Description), avail: parseAvail(p.Availability)})
		}
		devs = append(devs, d)
	}
	return devs, nil
}

func parseStreams(b []byte, out bool) ([]stream, error) {
	var raw []jsonStream
	if err := json.Unmarshal(b, &raw); err != nil {
		return nil, err
	}
	ss := make([]stream, 0, len(raw))
	for _, r := range raw {
		s := stream{out: out, index: int(r.Index), corked: r.Corked, mute: r.Mute, spec: r.Spec, props: safeProps(r.Properties)}
		if s.props["application.id"] == MeterApp {
			continue // свой индикатор уровня
		}
		if s.props["stream.monitor"] == "true" || s.props["pulse.peak-detect"] == "true" {
			continue // индикаторы уровня других программ (pavucontrol): это не звук приложения
		}
		s.dev = int(r.Sink)
		if !out {
			s.dev = int(r.Source)
		}
		s.vol, s.channels = volumes(r.ChannelMap, r.Volume)
		ss = append(ss, s)
	}
	return ss, nil
}

func parseCards(b []byte) ([]card, error) {
	var raw []jsonCard
	if err := json.Unmarshal(b, &raw); err != nil {
		return nil, err
	}
	cards := make([]card, 0, len(raw))
	for _, r := range raw {
		c := card{name: r.Name, desc: theme.Safe(r.Properties["device.description"]), props: safeProps(r.Properties), active: r.Active}
		if c.desc == "" {
			c.desc = theme.Safe(r.Name)
		}
		for name, p := range r.Profiles {
			c.profiles = append(c.profiles, profile{name: name, desc: theme.Safe(p.Description), avail: p.Available, prio: int(p.Priority),
				sinks: int(p.Sinks), sources: int(p.Sources)})
		}
		sort.Slice(c.profiles, func(i, j int) bool {
			a, b := c.profiles[i], c.profiles[j]
			if (a.name == "off") != (b.name == "off") {
				return b.name == "off" // off — в конце
			}
			if a.prio != b.prio {
				return a.prio > b.prio
			}
			return a.name < b.name
		})
		cards = append(cards, c)
	}
	return cards, nil
}

// metaLine — строка pw-metadata: «update: id:93 key:'target.object' value:'…' type:'…'».
var metaLine = regexp.MustCompile(`id:(\d+) key:'([^']*)' value:'([^']*)'`)

// parsePinned — узлы, о которых в метаданных default сказано, куда им
// играть (target.object, а нет его — target.node): true — задано
// устройство, поток не уходит за устройством по умолчанию; false — «-1»,
// поток следует за ним, даже если программа просила другое.
func parsePinned(b []byte) map[int]bool {
	pinned := map[int]bool{}
	byObject := map[int]bool{}
	for _, l := range strings.Split(string(b), "\n") {
		m := metaLine.FindStringSubmatch(l)
		if m == nil || (m[2] != "target.object" && m[2] != "target.node") {
			continue
		}
		id, _ := strconv.Atoi(m[1])
		if id == 0 || m[3] == "" || (m[2] == "target.node" && byObject[id]) {
			continue
		}
		byObject[id] = m[2] == "target.object"
		pinned[id] = m[3] != "-1"
	}
	return pinned
}

type jsonInfo struct {
	Sink   string `json:"default_sink_name"`
	Source string `json:"default_source_name"`
}

// ── связь с системой ──────────────────────────────────────────────────

// action — одна команда системе: программа и её аргументы.
type action struct {
	prog string
	args []string
}

func pactl(args ...string) action { return action{"pactl", args} }

// backend — через что утилита говорит со звуком (pulse; в тестах — подделка).
type backend interface {
	load() (snapshot, error) // прочитать всё
	changed() bool           // ждать изменения; false — ждать больше нечего
	send(a action)           // выполнить команду (по очереди, в фоне)
	failed() error           // ждать ошибку команды; nil — ждать больше нечего
	restore() (restoreSetting, error)
}

// restoreSetting — помнит ли WirePlumber громкость и выход каждого
// приложения (wpctl settings node.stream.restore-*).
type restoreSetting struct{ props, target bool }

const (
	// CmdWait — сколько ждать одну команду: звуковой сервер завис, если
	// не ответил за это время.
	CmdWait = 3 * time.Second
	// Settle — сколько тишины после события ждать перед перечитыванием
	// (события идут пачками), SettleMax — но не дольше этого.
	Settle    = 50 * time.Millisecond
	SettleMax = 200 * time.Millisecond
	// Пауза перед новой подпиской, когда прежняя оборвалась: растёт, пока
	// сервера нет.
	SubPause    = time.Second
	SubPauseMax = 5 * time.Second
)

// errHung — сервер не ответил за CmdWait.
var errHung = errors.New("sound server is not responding")

// pulse — настоящая связь: процессы pactl, pw-metadata, wpctl, parec. Ни
// один не переживает утилиту: при обычном выходе их останавливает close,
// при любом другом (убили, закрыли терминал) — ядро (child).
type pulse struct {
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup // подписка, очередь команд, индикаторы

	events chan struct{}
	queue  chan job
	errs   chan error

	mu    sync.Mutex
	raw   map[string][]byte // последний ответ на каждый вопрос (asks)
	stale map[string]bool   // какие ответы устарели
}

// job — работа очереди: команда или, если done не nil, отметка «всё, что
// было раньше, выполнено».
type job struct {
	a    action
	done chan struct{}
}

// barePulse — связь без подписки и очереди: только run.
func barePulse() *pulse {
	p := &pulse{events: make(chan struct{}, 1), queue: make(chan job, 256), errs: make(chan error, 16),
		raw: map[string][]byte{}, stale: map[string]bool{}}
	p.ctx, p.cancel = context.WithCancel(context.Background())
	p.touch("")
	return p
}

func newPulse() *pulse {
	p := barePulse()
	p.wg.Go(p.subscribe)
	p.wg.Go(p.work)
	return p
}

// nudge — громкость выхода по умолчанию на шаг d процентов (клавиши
// громкости). Вверх — не выше 100 %: клавишу держат, а окна, где видно
// проценты, нет.
func nudge(d int) error {
	p := barePulse()
	defer p.cancel()
	for _, what := range []string{"sinks", "info"} {
		out, err := p.run(asks[what][0], asks[what][1:]...)
		if err != nil {
			return err
		}
		p.raw[what] = out
	}
	sinks, err := parseDevices(p.raw["sinks"], true)
	if err != nil {
		return err
	}
	var in jsonInfo
	if err := json.Unmarshal(p.raw["info"], &in); err != nil {
		return err
	}
	dev, ok := snapshot{sinks: sinks, defSink: in.Sink}.defaultDevice(true)
	if !ok {
		return errors.New("no output device")
	}
	cur := percent(dev.vol)
	if d > 0 && cur >= 100 {
		return nil
	}
	a := setDevVolume(dev, withPercent(dev.vol, step(cur, d)))
	_, err = p.run(a.prog, a.args...)
	return err
}

// close — дождаться последних команд (громкость, нажатая перед самым
// выходом) и остановить все свои процессы. Сервер завис — ждём недолго.
func (p *pulse) close() {
	limit := time.After(time.Second)
	done := make(chan struct{})
	select {
	case p.queue <- job{done: done}:
		select {
		case <-done:
		case <-limit:
		}
	case <-limit:
	}
	p.cancel()
	stopped := make(chan struct{})
	go func() { p.wg.Wait(); close(stopped) }()
	select {
	case <-stopped:
	case <-time.After(time.Second):
	}
}

// child — процесс, который не переживёт утилиту: его останавливает отмена
// ctx, а если саму утилиту убили — ядро (Pdeathsig). Ядро следит не за
// процессом, а за потоком, который запустил child, поэтому запускать и
// ждать его надо из горутины с runtime.LockOSThread.
func child(ctx context.Context, prog string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, prog, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	cmd.WaitDelay = time.Second
	return cmd
}

// run — программа с аргументами; вывод — stdout, ошибка — первой строкой
// stderr (pactl пишет их несколько).
func (p *pulse) run(prog string, args ...string) ([]byte, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	ctx, cancel := context.WithTimeout(p.ctx, CmdWait)
	defer cancel()
	cmd := child(ctx, prog, args...)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	switch {
	case err == nil:
		return out, nil
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return out, errHung
	}
	if msg := errorLine(stderr.String()); msg != "" {
		return out, errors.New(msg)
	}
	return out, fmt.Errorf("%s: %w", prog, err)
}

// errorLine — первая строка ошибки для кадра: «Failure: No such entity» →
// «no such entity».
func errorLine(stderr string) string {
	msg, _, _ := strings.Cut(strings.TrimSpace(stderr), "\n")
	msg = theme.Safe(strings.TrimPrefix(strings.TrimSpace(msg), "Failure: "))
	if msg != "" && msg[0] >= 'A' && msg[0] <= 'Z' {
		msg = strings.ToLower(msg[:1]) + msg[1:]
	}
	return msg
}

// asks — что спросить, чтобы узнать о звуке всё. meta — не обязательно:
// нет ответа — не видно только привязок.
var asks = map[string][]string{
	"sinks":          {"pactl", "-f", "json", "list", "sinks"},
	"sources":        {"pactl", "-f", "json", "list", "sources"},
	"sink-inputs":    {"pactl", "-f", "json", "list", "sink-inputs"},
	"source-outputs": {"pactl", "-f", "json", "list", "source-outputs"},
	"cards":          {"pactl", "-f", "json", "list", "cards"},
	"info":           {"pactl", "-f", "json", "info"},
	"meta":           {"pw-metadata", "-n", "default"},
}

// touch — изменилось what (слово из события: sink, source, sink-input,
// source-output): его ответы устарели. Другое слово — устарело всё: от
// карты и сервера зависят и устройства, и потоки.
func (p *pulse) touch(what string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	switch what {
	case "sink", "source":
		p.stale[what+"s"] = true
	case "sink-input", "source-output":
		p.stale[what+"s"], p.stale["meta"] = true, true
	default:
		for k := range asks {
			p.stale[k] = true
		}
	}
}

// load — снимок. Сначала ждёт команды, отправленные раньше: иначе в снимке
// было бы то, что до них. Спрашивает только об изменившемся, всё сразу,
// параллельно: так снимок ближе к одному моменту.
func (p *pulse) load() (snapshot, error) {
	done := make(chan struct{})
	select {
	case p.queue <- job{done: done}:
	case <-p.ctx.Done():
		return snapshot{}, p.ctx.Err()
	}
	select {
	case <-done:
	case <-p.ctx.Done():
		return snapshot{}, p.ctx.Err()
	}

	p.mu.Lock()
	want := p.stale
	p.stale = map[string]bool{}
	p.mu.Unlock()

	var wg sync.WaitGroup
	var firstErr error
	for what := range want {
		wg.Go(func() {
			out, err := p.run(asks[what][0], asks[what][1:]...)
			p.mu.Lock()
			defer p.mu.Unlock()
			p.raw[what] = out
			if err != nil && what != "meta" && firstErr == nil {
				firstErr = err
			}
		})
	}
	wg.Wait()
	var s snapshot
	if firstErr == nil {
		s, firstErr = p.parse()
	}
	if firstErr != nil {
		p.touch("") // что-то не прочитали — в следующий раз спросить всё
		return snapshot{}, firstErr
	}
	return s, nil
}

// parse — снимок из последних ответов.
func (p *pulse) parse() (snapshot, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	var s snapshot
	var in jsonInfo
	var errs [6]error
	s.sinks, errs[0] = parseDevices(p.raw["sinks"], true)
	s.sources, errs[1] = parseDevices(p.raw["sources"], false)
	s.playback, errs[2] = parseStreams(p.raw["sink-inputs"], true)
	s.record, errs[3] = parseStreams(p.raw["source-outputs"], false)
	s.cards, errs[4] = parseCards(p.raw["cards"])
	errs[5] = json.Unmarshal(p.raw["info"], &in)
	s.defSink, s.defSrc = in.Sink, in.Source
	s.pinned = parsePinned(p.raw["meta"])
	for _, err := range errs {
		if err != nil {
			return s, err
		}
	}
	return s, nil
}

// subscribe — pactl subscribe: каждое событие — знак перечитать. Если
// pactl завершился (перезапустили PipeWire), — заново после паузы.
func (p *pulse) subscribe() {
	runtime.LockOSThread() // за этим потоком следит Pdeathsig, см. child
	defer runtime.UnlockOSThread()
	pause := SubPause
	for p.ctx.Err() == nil {
		began := time.Now()
		cmd := child(p.ctx, "pactl", "subscribe")
		out, err := cmd.StdoutPipe()
		if err == nil && cmd.Start() == nil {
			// Пока подписка устанавливалась, что-то могло измениться.
			late := time.AfterFunc(SubPause/2, func() { p.touch(""); p.poke() })
			sc := bufio.NewScanner(out)
			for sc.Scan() {
				what := eventOf(sc.Text())
				if what == "client" {
					continue // клиенты приходят и уходят (и наши pactl тоже) — это не звук
				}
				p.touch(what)
				p.poke()
			}
			cmd.Wait()
			late.Stop()
		}
		if time.Since(began) > SubPauseMax {
			pause = SubPause
		}
		p.touch("") // сервер мог смениться — перечитать всё
		p.poke()
		select {
		case <-p.ctx.Done():
		case <-time.After(pause):
		}
		pause = min(pause*2, SubPauseMax)
	}
}

// eventOf — о чём событие: «Event 'change' on sink-input #52» → sink-input.
func eventOf(line string) string {
	_, what, _ := strings.Cut(line, " on ")
	what, _, _ = strings.Cut(what, " ")
	return what
}

func (p *pulse) poke() {
	select {
	case p.events <- struct{}{}:
	default: // уже ждёт перечитывания
	}
}

// changed — ждать события, а за ним — тишины: события идут пачкой.
func (p *pulse) changed() bool {
	select {
	case <-p.events:
	case <-p.ctx.Done():
		return false
	}
	limit := time.After(SettleMax)
	for {
		select {
		case <-p.events:
		case <-time.After(Settle):
			return true
		case <-limit:
			return true
		case <-p.ctx.Done():
			return false
		}
	}
}

// work — команды по очереди: громкость при зажатой клавише меняется
// много раз подряд, и порядок важен. Сервер завис — всё, что нажато,
// пока он молчал, отбрасывается: ожив, он не должен вдруг прибавить звук.
func (p *pulse) work() {
	hung := false
	for {
		var j job
		select {
		case j = <-p.queue:
		case <-p.ctx.Done():
			return
		}
		if j.done != nil {
			hung = false
			close(j.done)
			continue
		}
		if hung {
			continue
		}
		_, err := p.run(j.a.prog, j.a.args...)
		p.touch(j.a.touches())
		if err != nil && p.ctx.Err() == nil {
			hung = errors.Is(err, errHung)
			select {
			case p.errs <- err:
			default:
			}
		}
	}
}

// touches — что меняет команда (слово для touch). Громкость и звук — своё
// устройство или поток, остальное — всё.
func (a action) touches() string {
	for _, what := range []string{"sink", "source", "sink-input", "source-output"} {
		if a.args[0] == "set-"+what+"-volume" || a.args[0] == "set-"+what+"-mute" {
			return what
		}
	}
	return ""
}

func (p *pulse) send(a action) {
	select {
	case p.queue <- job{a: a}:
	default: // очередь полна — клавишу держат слишком долго; пропустить
	}
}

func (p *pulse) failed() error {
	select {
	case err := <-p.errs:
		return err
	case <-p.ctx.Done():
		return nil
	}
}

func (p *pulse) restore() (restoreSetting, error) {
	get := func(key string) (bool, error) {
		out, err := p.run("wpctl", "settings", key)
		if err != nil {
			return false, err
		}
		return parseSetting(out)
	}
	var r restoreSetting
	var err error
	if r.props, err = get("node.stream.restore-props"); err != nil {
		return r, err
	}
	r.target, err = get("node.stream.restore-target")
	return r, err
}

// parseSetting — значение из вывода wpctl settings <ключ>: «Value: true».
func parseSetting(out []byte) (bool, error) {
	for _, l := range strings.Split(string(out), "\n") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(l), "Value:"); ok {
			return strconv.ParseBool(strings.TrimSpace(v))
		}
	}
	return false, errors.New("no value")
}
