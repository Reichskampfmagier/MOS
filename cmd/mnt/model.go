package main

import (
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"

	"mos/internal/notify"
	"mos/internal/theme"
)

// row — одна строка списка: раздел (или флешка без разделов).
type row struct {
	depth int
	dev   device
	disk  device // диск целиком, на котором лежит раздел (для извлечения)
	note  string // почему нельзя смонтировать: «locked», «no filesystem»
}

// Подписи строк, которые можно только извлечь.
const (
	noteLocked = "locked"
	noteBlank  = "no filesystem"
)

// buildRows раскладывает дерево устройств в плоский список строк.
// В список попадают только съёмные диски без системных разделов и на них —
// то, что можно смонтировать, и запертое шифрованием. Нет ни того, ни
// другого — строкой становится сам диск: его тоже надо извлекать. Заголовков
// дисков нет: строка — это сама флешка.
func buildRows(devs []device) []row {
	var rows []row
	var disk device
	var walk func(d device, depth int)
	walk = func(d device, depth int) {
		switch {
		case d.mountable():
			rows = append(rows, row{depth: depth, dev: d, disk: disk})
		case d.locked():
			rows = append(rows, row{depth: depth, dev: d, disk: disk, note: noteLocked})
		}
		for _, c := range d.Children {
			walk(c, depth+1)
		}
	}
	for _, d := range devs {
		if !d.external() || d.system() {
			continue // встроенные и системные диски — не задача mnt
		}
		disk = d
		before := len(rows)
		walk(d, 0)
		if len(rows) == before && d.blank() {
			rows = append(rows, row{dev: d, disk: d, note: noteBlank})
		}
	}
	return rows
}

func find(rows []row, path string) (row, bool) {
	i := slices.IndexFunc(rows, func(r row) bool { return r.dev.Path == path })
	if i < 0 {
		return row{}, false
	}
	return rows[i], true
}

// mark — каким устройство было: по отличию видно, что старый вопрос, ошибка
// или итог к нему больше не относятся.
type mark struct {
	id     ident
	mounts string
}

func markOf(r row) mark {
	return mark{identOf(r.disk, r.dev), strings.Join(r.dev.mounts(), "\n")}
}

// action — что делаем с устройством.
type action int

const (
	actNone   action = iota
	actToggle        // F: смонтировать или отмонтировать раздел
	actEject         // X: безопасно извлечь диск целиком
)

// question — вопрос, ждущий подтверждения у строки: о каком устройстве
// спросили и каким оно было. Изменилось — это уже другой вопрос.
type question struct {
	path string
	act  action
	was  mark
}

func ask(r row, act action) question { return question{r.dev.Path, act, markOf(r)} }

func (q question) mounted() bool { return q.was.mounts != "" }

// job — действие, которое идёт в фоне.
type job struct {
	question
	name  string           // имя устройства
	disk  string           // путь диска целиком
	start time.Time        // когда началось
	do    func() opDoneMsg // само действие: выполняется один раз, кто бы ни позвал
}

func newJob(q question, r row) *job {
	return &job{q, r.dev.Name, r.disk.Path, time.Now(), sync.OnceValue(func() opDoneMsg { return run(q) })}
}

// tell — сказать об итоге уведомлением: окна нет перед глазами. Об ошибке —
// всегда, об отключении — если оно было долгим. Пустой ответ — незачем.
func (j *job) tell(err error) func() {
	switch {
	case dismissed(err):
	case err != nil:
		_, text := describe(err)
		return func() { notify.Error("mnt", j.name+" · "+text) }
	case time.Since(j.start) < notify.Long:
	case j.act == actEject:
		return func() { notify.Info("mnt", "safe to unplug", j.name) }
	case j.mounted():
		return func() { notify.Info("mnt", "unmounted", j.name) }
	}
	return nil
}

// verb — что идёт.
func (j *job) verb() string {
	switch {
	case j.act == actEject:
		return "ejecting…"
	case j.mounted():
		return "unmounting…"
	}
	return "mounting…"
}

// Сообщения от фоновых действий.
type (
	opDoneMsg struct {
		question
		where   string // куда смонтировано
		err     error
		devs    []device // свежий список устройств после действия
		loadErr error
	}
	pulseMsg time.Time
	usageMsg map[string][]string // точка монтирования → процессы
	scanMsg  struct{}
	listMsg  struct{}
	watchMsg <-chan struct{} // сигналы udisks2; nil — их нет
	devsMsg  struct {
		devs []device
		err  error
	}
)

// result — итог удавшегося действия.
func (msg opDoneMsg) result() (theme.State, string) {
	switch {
	case msg.act == actEject:
		return theme.Inactive, "ejected · safe to remove"
	case msg.mounted():
		return theme.Inactive, "unmounted"
	}
	return theme.Active, "mounted · " + msg.where
}

const (
	// UsageEvery — как часто проверять, не занята ли флешка процессами.
	UsageEvery = time.Second
	// ListEvery — как часто перечитывать список устройств, если сигналов от
	// udisks2 нет.
	ListEvery = 2 * time.Second
)

// failure — действие с устройством не удалось.
type failure struct {
	state theme.State
	was   mark
	held  bool // видели процессы, которые его держат
}

// status — итог действия строкой под списком.
type status struct {
	text  string
	state theme.State
	path  string // о каком устройстве
	was   mark
}

type model struct {
	rows    []row
	cursor  int // индекс в rows; -1 — выбрать нечего
	top     int // первая видимая строка списка
	width   int
	height  int
	st      theme.Styles
	quit    bool
	blurred bool // окно терминала не в фокусе

	jobs    map[string]*job     // устройство → действие, которое с ним идёт
	failed  map[string]failure  // устройства, где действие не удалось
	status  status              // строка под списком
	listErr string              // список не обновился: показанный — старый
	confirm question            // вопрос «mount?» / «eject?» у строки
	leaving bool                // закрыться, когда действия кончатся
	users   map[string][]string // устройство → процессы, которые его держат
	changes <-chan struct{}     // сигналы udisks2; nil — список по таймеру

	help     bool // h зажата: подсказки сеткой
	releases bool // терминал сообщает об отпускании клавиш

	ticking bool // идёт ли таймер мигания
	now     time.Time
}

func newModel(devs []device) model {
	m := model{
		rows:   buildRows(devs),
		cursor: -1,
		st:     theme.New(),
		jobs:   map[string]*job{},
		failed: map[string]failure{},
	}
	m.cursor = m.next(-1, +1)
	return m
}

// next — соседняя строка в направлении dir. У края списка курсор
// остаётся на месте; если список пуст — -1.
func (m model) next(from, dir int) int {
	if len(m.rows) == 0 {
		return -1
	}
	return min(max(from+dir, 0), len(m.rows)-1)
}

func (m model) selected() (row, bool) {
	if m.cursor < 0 {
		return row{}, false
	}
	return m.rows[m.cursor], true
}

// diskMounted — смонтирован ли хоть один раздел на диске d.
func diskMounted(d device) bool {
	return d.mounted() || slices.ContainsFunc(d.Children, diskMounted)
}

// job — действие, которое касается строки r: с ней самой или со всем её
// диском. nil — ничего не идёт.
func (m model) job(r row) *job {
	for _, j := range m.jobs {
		if j.path == r.dev.Path || (j.act == actEject && j.disk == r.disk.Path) {
			return j
		}
	}
	return nil
}

// can — действие act над строкой r сейчас возможно. Извлечь можно только
// флешку, на которой ничего не смонтировано.
func (m model) can(r row, act action) bool {
	if act == actToggle {
		return r.note == "" && m.free(r)
	}
	if diskMounted(r.disk) {
		return false
	}
	for _, x := range m.rows {
		if x.disk.Path == r.disk.Path && !m.free(x) {
			return false
		}
	}
	return true
}

// free — действие со строкой не идёт, и её не держат процессы.
func (m model) free(r row) bool { return m.job(r) == nil && len(m.users[r.dev.Path]) == 0 }

// state — состояние строки: идёт действие, ошибка или смонтировано/нет.
func (m model) state(r row) theme.State {
	f, failed := m.failed[r.dev.Path]
	switch {
	case m.job(r) != nil:
		return theme.Progress
	case failed:
		return f.state
	case len(m.users[r.dev.Path]) > 0:
		return theme.Busy
	case r.dev.mounted():
		return theme.Active
	default:
		return theme.Inactive
	}
}

func (m model) Init() tea.Cmd {
	return tea.Batch(tea.RequestBackgroundColor, m.scan(), func() tea.Msg { return watchMsg(watchDisks()) })
}

// scan проверяет в фоне, какие процессы держат смонтированные флешки.
func (m model) scan() tea.Cmd {
	var mounts []string
	for _, r := range m.rows {
		mounts = append(mounts, r.dev.mounts()...)
	}
	return func() tea.Msg { return usageMsg(usage(mounts)) }
}

// refresh ждёт повода перечитать список: сигнала udisks2, а без них — времени.
func (m model) refresh() tea.Cmd {
	changes := m.changes
	if changes == nil {
		return tea.Tick(ListEvery, func(time.Time) tea.Msg { return listMsg{} })
	}
	return func() tea.Msg {
		if _, ok := <-changes; !ok {
			return watchMsg(nil) // шина пропала — дальше по таймеру
		}
		return listMsg{}
	}
}

func load() tea.Msg {
	devs, err := loadDevices()
	return devsMsg{devs, err}
}

func pulse() tea.Cmd {
	return tea.Every(theme.PulseFrame, func(t time.Time) tea.Msg { return pulseMsg(t) }) // по часам: переключения мигания — ровно в кадр
}

// run выполняет действие, на которое ответили Enter. Сначала — свежий список:
// если на этом месте уже не то, о чём спросили, не делается ничего.
func run(q question) opDoneMsg {
	msg := opDoneMsg{question: q}
	msg.where, msg.err = act(q)
	msg.devs, msg.loadErr = loadDevices()
	return msg
}

func act(q question) (where string, err error) {
	devs, err := loadDevices()
	if err != nil {
		return "", err
	}
	r, ok := find(buildRows(devs), q.path)
	switch {
	case !ok || ask(r, q.act) != q:
		return "", errChanged
	case q.act == actEject && diskMounted(r.disk):
		return "", errMounted
	case q.act == actEject:
		return "", eject(r.disk)
	case q.mounted():
		return "", unmount(r.dev)
	}
	return mount(r.dev)
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	next, cmd := m.update(msg)
	next.scroll()
	return next, cmd
}

func (m model) update(msg tea.Msg) (model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.BackgroundColorMsg:
		m.st = theme.ForBackground(msg.Color)

	case tea.KeyboardEnhancementsMsg:
		m.releases = msg.SupportsEventTypes()

	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height

	case tea.BlurMsg:
		m.blurred = true

	case tea.FocusMsg:
		m.blurred = false

	case pulseMsg:
		m.now = time.Time(msg)
		if len(m.jobs) == 0 {
			m.ticking = false
			return m, nil
		}
		return m, pulse()

	case usageMsg:
		m.usage(msg)
		return m, tea.Tick(UsageEvery, func(time.Time) tea.Msg { return scanMsg{} })

	case scanMsg:
		return m, m.scan()

	case watchMsg:
		m.changes = msg
		return m, m.refresh()

	case listMsg:
		return m, load

	case devsMsg:
		m.loaded(msg.devs, msg.err)
		return m, m.refresh()

	case opDoneMsg:
		return m.done(msg)

	case tea.KeyReleaseMsg:
		// Отпустили h — сетка подсказок уходит.
		if m.releases && theme.Key(tea.KeyPressMsg(msg)) == "h" {
			m.help = false
		}

	case tea.KeyPressMsg:
		return m.key(msg)
	}
	return m, nil
}

// usage — свежие сведения о том, кто держит флешки.
func (m *model) usage(byMount usageMsg) {
	m.users = map[string][]string{}
	for _, r := range m.rows {
		p := r.dev.Path
		for _, mp := range r.dev.mounts() {
			m.users[p] = append(m.users[p], byMount[mp]...)
		}
		f, ok := m.failed[p]
		switch {
		case !ok || f.state != theme.Busy:
		case len(m.users[p]) > 0:
			f.held = true
			m.failed[p] = f
		case f.held:
			m.forgive(p) // держали — и отпустили
		}
	}
	m.recheck()
}

// forgive снимает с устройства отметку об ошибке вместе с её подписью.
func (m *model) forgive(path string) {
	delete(m.failed, path)
	if m.status.path == path {
		m.status = status{}
	}
}

// recheck снимает вопрос, если он уже не о том: флешку подменили, вынули,
// смонтировали или заняли, пока спрашивали.
func (m *model) recheck() {
	if m.confirm.act == actNone {
		return
	}
	r, ok := find(m.rows, m.confirm.path)
	if !ok || ask(r, m.confirm.act) != m.confirm || !m.can(r, m.confirm.act) {
		m.confirm = question{}
	}
}

// done — действие кончилось.
func (m model) done(msg opDoneMsg) (model, tea.Cmd) {
	j := m.jobs[msg.path]
	delete(m.jobs, msg.path)
	delete(m.failed, msg.path)
	m.loaded(msg.devs, msg.loadErr)

	s := status{path: msg.path, was: msg.was}
	if msg.err != nil {
		s.state, s.text = describe(msg.err)
	} else {
		s.state, s.text = msg.result()
	}
	for i, r := range m.rows {
		p := r.dev.Path
		if p == msg.path {
			s.was = markOf(r)
			if m.leaving && msg.err != nil {
				m.cursor = i // окно остаётся ради этой ошибки
			}
		}
		// Не сделано ничего (не та флешка, снова смонтирована) — отмечать нечего.
		if msg.err != nil && !errors.Is(msg.err, errChanged) && !errors.Is(msg.err, errMounted) &&
			(p == msg.path || (msg.act == actEject && j != nil && r.disk.Path == j.disk)) {
			m.failed[p] = failure{state: s.state, was: markOf(r)}
		}
	}
	// Итог показываем, только если курсор всё ещё на этой флешке
	// или её уже нет (извлечена). Ушли на другую — итог не нужен.
	if r, ok := m.selected(); !ok || r.dev.Path == msg.path || !m.has(msg.path) {
		m.status = s
	}

	var tell tea.Cmd
	if m.blurred && j != nil {
		if say := j.tell(msg.err); say != nil {
			tell = func() tea.Msg { say(); return nil }
		}
	}
	switch {
	case !m.leaving:
	case msg.err != nil:
		m.leaving = false // остаёмся: иначе ошибку никто не увидит
	case len(m.jobs) == 0:
		m.quit = true
		return m, tea.Sequence(tell, tea.Quit)
	}
	return m, tell
}

// key — нажатая клавиша. Вопрос подтверждает Enter; повторное нажатие
// клавиши действия его не меняет; Esc только снимает его, любая другая
// клавиша — тоже снимает и делает своё.
func (m model) key(msg tea.KeyPressMsg) (model, tea.Cmd) {
	k := theme.Key(msg)
	if k == "backspace" {
		k = "esc" // Backspace — то же, что Esc
	}
	if m.leaving {
		switch k {
		case "esc":
			m.leaving = false // остаёмся
		case "ctrl+c":
			m.quit = true // дальше ждёт уже finish, без окна
			return m, tea.Quit
		}
		return m, nil
	}
	if q := m.confirm; q.act != actNone {
		switch {
		case k == "enter":
			return m.start()
		case k == "f" && q.act == actToggle, k == "x" && q.act == actEject:
			return m, nil // двойное нажатие не выполняет действие
		}
		m.confirm = question{}
		if k == "esc" {
			return m, nil
		}
	}
	switch k {
	case "esc", "q", "ctrl+c":
		// Действие ещё идёт — сначала дождаться конца: на флешку
		// дописываются данные, и вынуть её рано.
		if len(m.jobs) > 0 {
			m.leaving, m.help = true, false
			return m, nil
		}
		m.quit = true
		return m, tea.Quit
	case "up", "k":
		m.move(-1)
	case "down", "j":
		m.move(+1)
	case "f":
		m.ask(actToggle)
	case "x":
		m.ask(actEject)
	case "h":
		m.help = !m.help || m.releases // без сообщений об отпускании — переключатель
	}
	return m, nil
}

// move двигает курсор и убирает итог прошлого действия
// (ejected, mounted · … и т. д.).
func (m *model) move(dir int) {
	m.status = status{}
	if m.cursor >= 0 {
		m.cursor = m.next(m.cursor, dir)
	}
}

// has — есть ли устройство в списке.
func (m model) has(path string) bool {
	_, ok := find(m.rows, path)
	return ok
}

// ask — клавиша действия (F — смонтировать или отмонтировать, X — извлечь)
// задаёт вопрос у строки. Выполняет его только Enter (start).
func (m *model) ask(act action) {
	r, ok := m.selected()
	if !ok {
		return
	}
	if act == actToggle && r.note != "" {
		m.status = status{text: "can't mount · " + r.note, path: r.dev.Path, was: markOf(r)}
		return
	}
	if !m.can(r, act) {
		return // действие уже идёт, флешка занята или смонтирована
	}
	m.confirm = ask(r, act)
	m.status = status{}
}

// start выполняет то, о чём спросили.
func (m model) start() (model, tea.Cmd) {
	q := m.confirm
	m.confirm = question{}
	r, ok := find(m.rows, q.path)
	if !ok {
		return m, nil
	}
	j := newJob(q, r)
	m.jobs[q.path] = j
	for _, x := range m.rows {
		if m.job(x) == j {
			delete(m.failed, x.dev.Path)
		}
	}
	cmds := []tea.Cmd{func() tea.Msg { return j.do() }}
	if !m.ticking {
		m.ticking = true
		m.now = time.Now()
		cmds = append(cmds, pulse())
	}
	return m, tea.Batch(cmds...)
}

// loaded подставляет свежий список устройств, оставляя курсор на том же
// устройстве, а если его больше нет — на том же диске. Не прочитался —
// остаётся старый, и об этом сказано.
func (m *model) loaded(devs []device, err error) {
	if err != nil {
		m.listErr = "list is old · " + firstLine(err.Error())
		return
	}
	m.listErr = ""
	cur, _ := m.selected()
	m.rows = buildRows(devs)
	m.cursor = slices.IndexFunc(m.rows, func(r row) bool { return r.dev.Path == cur.dev.Path })
	if m.cursor < 0 {
		m.cursor = slices.IndexFunc(m.rows, func(r row) bool { return r.disk.Path == cur.disk.Path })
	}
	if m.cursor < 0 {
		m.cursor = m.next(-1, +1)
	}

	// Устройство стало другим (вынули, подменили, смонтировали без нас) —
	// забываем вопрос, ошибку и итог, которые относились к прежнему.
	for p, f := range m.failed {
		if r, ok := find(m.rows, p); !ok || markOf(r) != f.was {
			m.forgive(p)
		}
	}
	for p := range m.users {
		if r, ok := find(m.rows, p); !ok || !r.dev.mounted() {
			delete(m.users, p)
		}
	}
	if r, ok := find(m.rows, m.status.path); ok && markOf(r) != m.status.was || !ok && m.status.state == theme.Active {
		m.status = status{}
	}
	m.recheck()
}
