package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"

	"mos/internal/theme"
)

// maxRows — максимум строк списка: 20 имён и две строки указателей
// «↑ N more» / «↓ N more»; на низком терминале меньше (layout).
const maxRows = 22

// menuKind — какое меню открыто (S/V заменяют область списка).
type menuKind int

const (
	menuNone     menuKind = iota
	menuSort              // S: сортировка
	menuColumns           // V: колонки
	menuCollide           // вставка при совпадении имён: r/s/k
	menuCopyText          // Alt+C: скопировать имена/пути
)

// cols — какие колонки видны (V).
type cols struct {
	size, created, modified bool
	from, deleted           bool // корзина: откуда и когда удалено — видны там всегда
}

// shownCols — колонки, которые видны на деле: выбранные в V и та, по
// которой идёт сортировка (размер или дата) — она видна всегда.
func (m model) shownCols() cols {
	c := m.cols
	c.from, c.deleted = m.binRoot(), m.binRoot()
	key, _ := m.sorting()
	switch key {
	case "size":
		c.size = true
	case "mtime":
		c.modified = true
	case "btime":
		c.created = true
	}
	return c
}

// any — видна ли хоть одна колонка.
func (c cols) any() bool { return c != cols{} }

type model struct {
	st      theme.Styles
	entries []entry
	cursor  int      // −1 — список пуст или не читается
	start   int      // первая видимая строка (окно прокрутки)
	dir     string   // текущая папка, абсолютный путь
	bin     *binView // открыта корзина (T, bin.go); nil — обычная папка
	outPath string   // файл, куда Enter пишет путь
	rows    int      // видимых строк списка (layout)
	width   int      // ширина терминала
	height  int      // высота терминала; 0 — неизвестна

	// Мышь (mouse.go): где окно на экране и прошлый клик левой — для
	// двойного клика. frame nil — место окна неизвестно, клики не работают.
	frame        *theme.InlineFrame
	lastClick    time.Time
	lastClickRow int
	releases     bool // терминал сообщает об отпускании клавиш
	help         bool // h зажата — сетка подсказок вместо содержимого
	quit         bool
	blurred      bool      // окно терминала не в фокусе
	noAccess     bool      // папка не читается — «no access» вместо списка
	gone         bool      // папки больше нет (удалили или переименовали) — «folder gone»
	err          string    // ошибка последнего действия; снимается следующей клавишей или кликом
	errUntil     time.Time // раньше этого ошибку клавиша не снимает: пришла из фона
	touch        int       // сколько раз человек что-то нажал: вопрос из фона не перебивает занятого
	deaf         time.Time // до этого Enter не считается (enterGuard)

	// Картинки kitty: стрелка сортировки (sortpic.go). cw, ch — размер
	// клетки в пикселях; 0 — картинок нет, стрелка — знаком.
	cw, ch int
	pics   *theme.Pics

	// memo — память курсора на время работы: папка → имя строки, на
	// которой стоял курсор, когда из папки ушли. Не сохраняется между
	// запусками.
	memo map[string]string

	// Вид (этап 2).
	menu        menuKind        // открытое меню (S/V), иначе menuNone
	menuSel     int             // выбранная строка меню
	sortKey     string          // сортировка внутри групп: name, size, btime (создан), mtime (изменён), в корзине и dtime (удалён)
	sortAsc     bool            // порядок: возрастание
	cols        cols            // видимые колонки (V)
	filterText  []rune          // текст поиска (Ctrl+F); остаётся, пока поиск не снят
	filterPos   int             // каретка поиска: индекс следующего знака (←/→)
	filterInput bool            // фокус в поле поиска (верхняя линия), а не в списке
	filter      string          // действующий поиск (нижний регистр) — по ходу ввода
	renameInput bool            // переименование сейчас вводится (N, в верхней линии)
	renameText  []rune          // вводимое новое имя (предзаполнено старым)
	renamePos   int             // каретка переименования: индекс следующего знака (←/→)
	renameOld   string          // старое имя переименовываемого файла
	sel         map[string]bool // выделенные имена (Space и модификаторы)
	anchor      string          // имя последней выделенной строки ("" нет): для shift+space

	view []entry // то, что видно: отфильтровано + отсортировано (навигация по нему)

	// Буфер обмена: Ctrl+C/X кладёт файлы, Ctrl+V вставляет (paste.go).
	bufList   []string        // что в буфере (пусто — ничего нашего); метка внизу окна
	bufCut    bool            // буфер — вырезанное (перемещение при вставке)
	bufPaths  map[string]bool // то же для поиска: фон строк — зелёный у копии, красный у вырезанного
	bufGen    int             // номер смены метки: запоздавший итог узнаёт, что метка уже другая
	clipDirty bool            // буфер сменился, пока шла операция: проверить после неё
	pend      pending         // вставка, которая ждёт решения о совпадениях имён

	// Операции и вопросы (run.go, ask.go).
	jr       journal     // журнал операций для Ctrl+Z (только в памяти)
	op       *operation  // идущая операция; nil — не идёт
	bg       *background // фоновая работа, которую нельзя бросить при выходе
	leave    leaving     // выйти, когда операция кончится
	confirm  string      // текст вопроса («trash?», «wait?»), пусто — вопроса нет
	ask      askKind     // о чём он
	askPaths []string    // о каких файлах
	askLeave leaving     // «wait?»: как выйти
	askRow   int         // строка списка, у которой стоит вопрос; −1 — под списком

	// Чтение папки (read).
	readSeq   int  // номер последнего чтения: итог прежнего не нужен
	reading   bool // папка читается дольше readWait
	readAgain bool // пока читали, папка изменилась

	// Каретка полей ввода (фильтр, переименование): мигает, пока поле
	// открыто; ритм — от момента выбора поля (picked), как в остальных
	// утилитах.
	now     time.Time // текущее время: перерисовка мигания
	picked  time.Time // когда поле получили: каретка коротко гаснет
	ticking bool      // тик мигания назначен

	watch   *watcher      // inotify-наблюдение за текущей папкой
	send    func(tea.Msg) // отправка сообщений в программу (Program.Send)
	started bool          // наблюдение запущено (при первом WindowSizeMsg)
}

// dirChangedMsg — папка изменилась; lost — изменился сам путь к ней
// (удалена, переименована, диск извлечён): наблюдение нужно новое.
type dirChangedMsg struct{ lost bool }

// pulseMsg — тик мигания: каретка поля и строка операции.
type pulseMsg time.Time

func newModel(st theme.Styles, dir, outPath string) model {
	m := model{st: st, dir: filepath.Clean(dir), outPath: outPath, cursor: -1, rows: maxRows,
		sortKey: "name", sortAsc: true, sel: map[string]bool{}, anchor: "", now: time.Now(),
		pics: theme.NewPics(sortPicID), memo: map[string]string{}, bg: &background{}, askRow: -1}
	m.read("")
	return m
}

// pulse — тик мигания: кадры theme.PulseFrame у каретки, opFrame у
// операции; фаза считается от часов (как во всех утилитах). Мигать нечему
// или тик уже назначен — nil.
func (m *model) pulse() tea.Cmd {
	field := m.filterInput || m.renameInput
	if m.ticking || (!field && m.op == nil) {
		return nil
	}
	m.ticking = true
	step := opFrame
	if field {
		step = theme.PulseFrame
	}
	return tea.Every(step, func(t time.Time) tea.Msg { return pulseMsg(t) })
}

// selected — выделена ли запись с этим именем.
func (m model) selected(name string) bool { return m.sel[name] }

// applyFilter — применяет фильтр и сортировку: view становится тем, что
// видно (отфильтровано по подстроке в имени + отсортировано); entries —
// полный список (не меняется); курсор — на первую видимую строку.
func (m *model) applyFilter() {
	src := m.entries
	if m.filter != "" {
		out := make([]entry, 0, len(src))
		for _, e := range src {
			if strings.Contains(strings.ToLower(e.label()), m.filter) {
				out = append(out, e)
			}
		}
		src = out
	}
	key, asc := m.sorting()
	m.view = sortEntries(src, key, asc)
	m.cursor, m.start = -1, 0
	if len(m.view) > 0 {
		m.cursor = 0
	}
}

// refilter — applyFilter, но курсор остаётся на своём файле: после смены
// сортировки и снятия поиска.
func (m *model) refilter() {
	name, row := m.cursorName(), m.cursor
	m.applyFilter()
	m.place(name, row)
	m.scroll()
}

// cursorName — имя под курсором; курсора нет — пусто.
func (m model) cursorName() string {
	if m.cursor < 0 || m.cursor >= len(m.view) {
		return ""
	}
	return m.view[m.cursor].name
}

// place — курсор на файл name; нет его — на строку row.
func (m *model) place(name string, row int) {
	if len(m.view) == 0 {
		return
	}
	m.cursor = clamp(row, 0, len(m.view)-1)
	for i, e := range m.view {
		if e.name == name {
			m.cursor = i
			return
		}
	}
}

// readWait — дольше этого чтение папки окно не держит: сетевой или спящий
// диск дочитывается в фоне («loading…»).
const readWait = 80 * time.Millisecond

// readDirFn — шов для тестов: медленный диск.
var readDirFn = readEntries

// read — прочитать текущую папку. Курсор встаёт на land, если такое имя
// есть; пусто или нет его — остаётся на своём файле, а без файла — на
// своей строке. Без программы (тесты, запуск) — сразу.
func (m *model) read(land string) {
	m.readSeq++
	m.reading, m.readAgain = false, false
	dir, seq := m.dir, m.readSeq
	list := readDirFn
	if m.bin != nil {
		tdir := m.bin.dir
		list = func(dir string) ([]entry, error) { return readBin(tdir, dir) }
	}
	if m.send == nil {
		entries, err := list(dir)
		m.listed(entries, err, land)
		return
	}
	type listing struct {
		entries []entry
		err     error
	}
	ch := make(chan listing, 1)
	go func() {
		entries, err := list(dir)
		ch <- listing{entries, err}
	}()
	wait := time.NewTimer(readWait)
	defer wait.Stop()
	select {
	case l := <-ch:
		m.listed(l.entries, l.err, land)
	case <-wait.C:
		m.reading = true
		send := m.send
		go func() {
			l := <-ch
			send(applyMsg(func(m *model) {
				if m.readSeq != seq {
					return // читают уже другую папку или эту же заново
				}
				again := m.readAgain
				m.reading, m.readAgain = false, false
				m.listed(l.entries, l.err, land)
				if again {
					m.read("")
				}
			}))
		}()
	}
}

// reload — перечитать папку, сохранив курсор на той же записи и окно на
// том же месте. Папка ещё читается — прочитать ещё раз после.
func (m *model) reload() {
	if m.reading {
		m.readAgain = true
		return
	}
	m.read("")
}

// listed — папка прочитана: список, курсор и окно прокрутки. Не
// читается — «no access», нет её — «folder gone», список пуст. Ошибку
// последнего действия (m.err) не трогает: перечитывание по inotify не
// должно стирать её раньше, чем её увидят. Из выделения уходят имена,
// которых в папке больше нет.
func (m *model) listed(entries []entry, err error, land string) {
	m.gone = errors.Is(err, fs.ErrNotExist)
	m.noAccess = err != nil && !m.gone
	if err != nil {
		m.entries, m.view, m.cursor, m.start = nil, nil, -1, 0
		m.sel, m.anchor = map[string]bool{}, ""
		return
	}
	if land == "" {
		land = m.cursorName()
	}
	row, start := m.cursor, m.start
	m.entries = entries
	m.pruneSel()
	m.applyFilter()
	m.place(land, row)
	m.start = start
	m.scroll()
}

// pruneSel — убрать из выделения имена, которых нет в списке папки
// (удалены или переименованы, в том числе другой программой).
func (m *model) pruneSel() {
	if len(m.sel) == 0 {
		return
	}
	here := make(map[string]bool, len(m.entries))
	for _, e := range m.entries {
		here[e.name] = true
	}
	for name := range m.sel {
		if !here[name] {
			delete(m.sel, name)
		}
	}
	if !here[m.anchor] {
		m.anchor = ""
	}
}

// gotoDir переходит в папку: курсор — на landedOn (если она есть в
// списке), иначе на строку, где он стоял, когда из этой папки в последний
// раз уходили (память, как у yazi), иначе на первую. Наблюдение inotify
// пересоздаётся под новую папку. bin — корзина, в которой эта папка; nil —
// обычная.
func (m *model) gotoDir(dir, landedOn string, bin *binView) {
	if name := m.cursorName(); name != "" {
		m.memo[m.dir] = name // запомнить, где стоял курсор
	}
	m.dir, m.bin = filepath.Clean(dir), bin
	if landedOn == "" {
		landedOn = m.memo[m.dir]
	}
	m.clearSearch() // поиск — внутри папки: в другой папке он снят
	// Выделение — тоже внутри папки: оно хранит только имена, и в другой
	// папке те же имена значили бы чужие файлы. Прежний список — тоже:
	// пока новая папка читается, действовать не над чем.
	m.sel, m.anchor = map[string]bool{}, ""
	m.entries, m.view, m.cursor, m.start = nil, nil, -1, 0
	m.noAccess, m.gone = false, false
	m.read(landedOn)
	m.rewatch()
}

// rewatch — пересоздать inotify-наблюдение под текущую папку. Наблюдение
// нужно только реальной программе (send != nil): в тестах send нет, и
// фоновых горутин не создаётся.
func (m *model) rewatch() {
	if m.watch != nil {
		m.watch.Close()
		m.watch = nil
	}
	if m.send == nil {
		return
	}
	w, err := newWatcher(m.dir, m.onInotify)
	if err != nil {
		return // не удалось следить — список просто не обновляется сам
	}
	m.watch = w
}

// onInotify — папка изменилась: сообщить модели. Зовётся из горутины
// наблюдателя.
func (m *model) onInotify(lost bool) { m.send(dirChangedMsg{lost: lost}) }

// stopWatch — остановить наблюдение при выходе.
func (m *model) stopWatch() {
	if m.watch != nil {
		m.watch.Close()
		m.watch = nil
	}
}

// enterDir — →: войти в папку под курсором. На файле — ничего.
func (m *model) enterDir() {
	if m.cursor < 0 || !m.view[m.cursor].dir {
		return
	}
	name := m.view[m.cursor].name
	m.gotoDir(filepath.Join(m.dir, name), "", m.bin)
}

// upDir — ←: на уровень вверх, курсор встаёт на папку, из которой
// вышли. В корне — ничего, в корне корзины — тоже: выше неё чужие папки.
func (m *model) upDir() {
	parent := filepath.Dir(m.dir)
	if parent == m.dir || m.binRoot() {
		return
	}
	m.gotoDir(parent, filepath.Base(m.dir), m.bin)
}

// jumpRows — на сколько строк перематывает Ctrl+↑/↓.
const jumpRows = 5

// move двигает курсор на d строк, у краёв — не выходит.
func (m *model) move(d int) {
	n := len(m.view)
	if n == 0 {
		return
	}
	m.cursor = clamp(m.cursor+d, 0, n-1)
	m.scroll()
}

// page — PgUp/PgDn: страница (размер окна).
func (m *model) page(d int) { m.move(d * m.rows) }

// home/end — первая и последняя строка.
func (m *model) home() { m.move(-len(m.view)) }
func (m *model) end()  { m.move(+len(m.view)) }

// size — сколько строк списка показать: когда список длиннее окна, две
// строки отдаётся указателям «↑ N more» / «↓ N more» сверху и снизу
// (как в clock). В совсем низком окне указателей нет: строки нужнее.
func (m model) size() int {
	if m.pointers() {
		return m.rows - 2
	}
	return m.rows
}

// pointers — есть ли у списка указатели скрытых строк.
func (m model) pointers() bool { return len(m.view) > m.rows && m.rows >= 3 }

// scroll — окно следует за курсором минимально: сдвигается только когда
// курсор ушёл за край.
func (m *model) scroll() {
	n := len(m.view)
	size := m.size()
	if n == 0 || m.rows <= 0 || m.cursor < 0 {
		m.start = 0
		return
	}
	if m.cursor < m.start {
		m.start = m.cursor
	}
	if m.cursor >= m.start+size {
		m.start = m.cursor - size + 1
	}
	m.start = clamp(m.start, 0, max(0, n-size))
}

// window — диапазон видимых записей [lo, hi).
func (m model) window() (int, int) {
	return m.start, min(m.start+m.size(), len(m.view))
}

// quitCmd — выход: картинки убираются из терминала, потом программа
// завершается.
func (m model) quitCmd() tea.Cmd {
	return tea.Sequence(tea.Raw(m.pics.Forget()), tea.Quit)
}

// finish — Enter: записать текущую папку в файл результата и выйти.
// Папки больше нет — ближайшую существующую выше: cd в пустоту бесполезен.
// Не записалось — окно остаётся и говорит почему: иначе терминал молча
// остался бы на месте.
func (m *model) finish() {
	dir := m.dir
	if m.bin != nil { // в корзину не переходим — в папку, откуда её открыли
		dir = m.bin.back
	}
	dir = nearest(dir)
	if m.outPath != "" {
		if err := os.WriteFile(m.outPath, []byte(dir+"\n"), 0o644); err != nil {
			m.err = "can't pass folder: " + say(err)
			return
		}
	}
	m.quit = true
}

func clamp(v, lo, hi int) int { return min(max(v, lo), hi) }

func (m model) Init() tea.Cmd { return nil }

// Update — событие, а после него общее для всех событий: меню
// совпадений, которое ждало своей минуты, размеры окна, тик мигания.
func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	next, cmd := m.update(msg)
	next.askCollide()
	next.layout()
	return next, tea.Batch(cmd, next.pulse())
}

// layout — сколько строк остаётся списку и где стоит вопрос. Терминалу
// тесно — сначала сжимается отступ под окном (theme.GapIn), потом список:
// верх окна не должен уходить за край.
func (m *model) layout() {
	room := func(lines int) {
		m.rows = maxRows
		if m.height > 0 {
			m.rows = clamp(m.height-lines, 1, maxRows)
		}
		m.scroll()
	}
	lines := 2 // верхняя линия и подсказки
	if m.opShown() {
		lines++
	}
	message := m.err != "" || m.pasteWaits()
	if message {
		lines++
	}
	room(lines)
	m.askRow = m.questionRow()
	if m.questionBelow() && !message {
		room(lines + 1)
	}
}

func (m model) update(msg tea.Msg) (model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.frame.Resize(msg.Height)
		if !m.started {
			m.started = true
			m.rewatch() // наблюдение запускается при первом кадре (program уже работает)
		}
		if theme.GraphicsOK() {
			m.cw, m.ch = theme.CellSize() // шрифт могли сменить вместе с размером
		}
		return m, m.syncPics()

	case tea.RawMsg: // картинки ушли в терминал
		m.pics.Delivered(msg)

	case tea.KeyboardEnhancementsMsg:
		m.releases = msg.SupportsEventTypes()

	case pulseMsg:
		m.now, m.ticking = time.Time(msg), false // следующий назначит Update

	case dirChangedMsg:
		m.reload() // курсор на той же записи, окно не прыгает
		if msg.lost {
			m.rewatch()
		}

	case applyMsg:
		msg(&m)

	case clipChangedMsg:
		m.checkBuf()

	case opDoneMsg:
		failure := m.opDone(msg)
		tell := m.tellOp(msg, failure)
		if m.quit {
			return m, tea.Sequence(tell, m.quitCmd())
		}
		return m, tell

	case tea.BlurMsg:
		m.blurred = true

	case tea.FocusMsg:
		m.blurred = false

	case tea.MouseMsg:
		return m.mouse(msg)

	case tea.PasteMsg: // вставка текста из терминала — в поле ввода, как набранная
		switch {
		case m.filterInput:
			m.filterText, m.filterPos = insertText(m.filterText, m.filterPos, msg.Content)
			m.search()
		case m.renameInput:
			m.renameText, m.renamePos = insertText(m.renameText, m.renamePos, msg.Content)
		}

	case tea.KeyReleaseMsg: // отпустили h — сетка подсказок снята
		if m.help && theme.Key(tea.KeyPressMsg(msg)) == "h" {
			m.help = false
		}

	case tea.KeyPressMsg:
		if m.deafTo(msg) {
			return m, nil
		}
		m.touch++
		prevErr := m.err
		m.seen()
		// Фильтр вводится: буквы — просто буквы, а не команды.
		if m.filterInput {
			return m.filterKey(msg)
		}
		// Переименование вводится: то же правило для всех клавиш.
		if m.renameInput {
			return m.renameKey(msg)
		}
		k := theme.Key(msg)
		if k == "backspace" {
			k = "esc" // Backspace вне текстовых полей — то же, что Esc
		}
		// Сетка подсказок снимается любой другой клавишей: если терминал
		// потерял отпускание h, она не остаётся навсегда.
		if m.help && k != "h" {
			m.help = false
		}
		if m.confirm != "" {
			m.questionKey(k, prevErr)
			return m, nil
		}
		// Открытое меню S/V: буква варианта срабатывает сразу.
		if m.menu != menuNone {
			return m.menuKey(k)
		}
		if m.bin != nil && slices.Contains(binOff, k) {
			return m, nil
		}
		switch k {
		case "esc", "q":
			switch {
			case k == "esc" && m.leave != stay:
				m.leave = stay // передумали выходить после операции
			case k == "esc" && m.filter != "":
				m.clearSearch() // Esc сначала снимает поиск, потом закрывает
				m.refilter()
			case k == "esc" && m.bin != nil:
				m.closeBin()
			default:
				m.leaveOrAsk(leaveQuit)
			}
		case "up":
			if m.cursor <= 0 && m.filter != "" {
				m.focusSearch() // с верхней строки — обратно в поиск
				return m, nil
			}
			m.move(-1)
		case "down":
			m.move(+1)
		case "ctrl+up": // перемотка сразу на jumpRows строк
			m.move(-jumpRows)
		case "ctrl+down":
			m.move(+jumpRows)
		case "shift+up": // сразу в самый верх или низ
			m.home()
		case "shift+down":
			m.end()
		case "pgup":
			m.page(-1)
		case "pgdown":
			m.page(+1)
		case "home":
			m.home()
		case "end":
			m.end()
		case "left":
			m.upDir()
		case "right":
			m.enterDir()
		case "enter":
			m.leaveOrAsk(leaveCd)
		case "h":
			m.help = !m.help || m.releases // без сообщений об отпускании — переключатель
		case "s":
			m.openMenu(menuSort)
		case "v":
			m.openMenu(menuColumns)
		case "ctrl+f":
			m.focusSearch()
		case "ctrl+c":
			m.copyToBuffer(false)
		case "ctrl+x":
			m.copyToBuffer(true)
		case "ctrl+v":
			m.pasteBuffer()
		case "x":
			m.askToTrash()
		case "c":
			m.askToCancel()
		case "n": // переименование (R по правилам — сброс)
			m.startRename()
		case "t":
			m.toggleBin()
		case "f":
			if m.bin != nil {
				m.restore()
				return m, nil
			}
			return m, m.openTarget()
		case "alt+c":
			m.openMenu(menuCopyText)
		case "ctrl+z":
			m.undoOp()
		case "space":
			m.onlySelect(m.cursor)
		case "ctrl+space":
			m.toggleSelect(m.cursor)
		case "shift+space", "alt+space":
			m.rangeSelect(m.cursor)
		case "ctrl+a":
			m.selectAll()
		}
		if m.quit {
			return m, m.quitCmd()
		}
	}
	return m, nil
}

// deafTo — это Enter (или пробел в меню), нажатый сразу после того, как
// вопрос появился или исчез сам: он из прошлой серии нажатий.
func (m model) deafTo(msg tea.KeyPressMsg) bool {
	if !time.Now().Before(m.deaf) {
		return false
	}
	k := theme.Key(msg)
	return k == "enter" || (k == "space" && m.menu != menuNone)
}

// fieldLimit — длиннее поле ввода не бывает (знаков).
const fieldLimit = 256

// insertText — вставить текст в поле на место каретки: переводы строк и
// прочие управляющие знаки выпадают (имя и поиск — одна строка), длина —
// не больше fieldLimit.
func insertText(text []rune, pos int, add string) ([]rune, int) {
	pos = clamp(pos, 0, len(text))
	var in []rune
	for _, r := range add {
		if r == utf8.RuneError || r < 0x20 || (r >= 0x7f && r < 0xa0) {
			continue
		}
		in = append(in, r)
	}
	in = in[:min(len(in), max(fieldLimit-len(text), 0))]
	out := make([]rune, 0, len(text)+len(in))
	out = append(append(append(out, text[:pos]...), in...), text[pos:]...)
	return out, pos + len(in)
}

// openMenu — открыть меню S/V; курсор — на первом варианте.
func (m *model) openMenu(k menuKind) {
	m.menu, m.menuSel, m.help = k, 0, false
}

// menuKey — клавиша при открытом меню. Во всех меню ↑↓ двигают
// подсветку, Enter или пробел выбирают подсвеченный вариант, буква
// варианта срабатывает сразу (в сортировке с Shift — в обратную сторону),
// Esc закрывает.
// Меню совпадения вставки: выбор (r/s/k) решает за все совпадения этой
// вставки и закрывает меню; Esc отменяет вставку совпавших.
func (m model) menuKey(k string) (model, tea.Cmd) {
	switch k {
	case "up":
		m.menuSel = max(m.menuSel-1, 0)
		return m, nil
	case "down":
		m.menuSel = min(m.menuSel+1, len(m.menuItems())-1)
		return m, nil
	}
	if m.menu == menuCollide || m.menu == menuCopyText {
		if k == "enter" || k == "space" {
			if items := m.menuItems(); m.menuSel >= 0 && m.menuSel < len(items) {
				k = items[m.menuSel].key // подсвеченный вариант — как его буква
			}
		}
		switch menu := m.menu; {
		case menu == menuCollide && (k == "r" || k == "s" || k == "k"):
			m.menu = menuNone
			m.resolveCollide(k)
		case menu == menuCopyText && (k == "n" || k == "p"):
			m.menu = menuNone
			m.copyTextChoice(k)
		case k == "esc":
			m.menu = menuNone
			if menu == menuCollide {
				m.cancelCollide()
			}
		}
		return m, nil
	}
	switch k {
	case "esc":
		m.menu = menuNone
	case "enter", "space", "shift+enter", "shift+space": // выбор — Enter или пробел; с Shift — обратный порядок
		m.applyMenuSel(strings.HasPrefix(k, "shift+"))
		if m.menu == menuSort {
			m.menu = menuNone // сортировка закрывается сразу после выбора
		}
		return m, nil
	}
	if m.menu == menuSort {
		// Сортировка — не меню настроек: после выбора сразу закрывается.
		// Буква — порядок по умолчанию (sortDefaultAsc), с Shift — обратный.
		key, rev := "", strings.HasPrefix(k, "shift+")
		switch strings.TrimPrefix(k, "shift+") {
		case "n":
			key = "name"
		case "s":
			key = "size"
		case "c":
			key = "btime"
		case "m":
			key = "mtime"
		case "d":
			if !m.binRoot() {
				return m, nil
			}
			key = "dtime"
		default:
			return m, nil
		}
		m.setSort(key, sortDefaultAsc(key) != rev)
		m.menu = menuNone
		return m, nil
	}
	// menuColumns: s/c/m переключают колонки.
	switch k {
	case "s":
		m.cols.size = !m.cols.size
	case "c":
		m.cols.created = !m.cols.created
	case "m":
		m.cols.modified = !m.cols.modified
	}
	return m, nil
}

// applyMenuSel — Enter или пробел в меню S/V: применить подсвеченный
// вариант; rev (с Shift) — сортировка в обратную сторону.
// Меню колонок после выбора не закрывается (закрывает Esc), сортировка —
// закрывается (menuKey).
func (m *model) applyMenuSel(rev bool) {
	items := m.menuItems()
	if m.menuSel < 0 || m.menuSel >= len(items) {
		return
	}
	switch m.menu {
	case menuSort:
		key := sortKeyOf(items[m.menuSel].key)
		m.setSort(key, sortDefaultAsc(key) != rev)
	case menuColumns:
		switch items[m.menuSel].key {
		case "s":
			m.cols.size = !m.cols.size
		case "c":
			m.cols.created = !m.cols.created
		case "m":
			m.cols.modified = !m.cols.modified
		}
	}
}

// sortKeyOf — ключ сортировки по букве пункта меню S.
func sortKeyOf(letter string) string {
	switch letter {
	case "s":
		return "size"
	case "c":
		return "btime"
	case "m":
		return "mtime"
	case "d":
		return "dtime"
	}
	return "name"
}

// sortDefaultAsc — порядок сортировки по умолчанию: имя — по алфавиту,
// размер и дата — сначала больше и новее (по убыванию). Shift — обратный.
func sortDefaultAsc(key string) bool { return key == "name" }

// sorting — действующая сортировка. Внутри папки корзины времени удаления у
// строк нет: там по имени, пока выбрано оно.
func (m model) sorting() (key string, asc bool) {
	if m.sortKey == "dtime" && !m.binRoot() {
		return "name", true
	}
	return m.sortKey, m.sortAsc
}

// setSort — задать сортировку и перестроить вид; курсор — на том же файле.
func (m *model) setSort(key string, asc bool) {
	m.sortKey, m.sortAsc = key, asc
	m.refilter()
}

// filterKey — клавиша в поле поиска. Список фильтруется сразу по ходу
// ввода. Буквы — просто буквы, ←/→ двигают каретку, Backspace стирает
// знак перед кареткой, Ctrl/Alt+Backspace — всё. ↓ или Enter — вниз, к
// файлам: текст поиска остаётся в поле, список остаётся отфильтрованным.
// Esc снимает поиск.
func (m model) filterKey(msg tea.KeyPressMsg) (model, tea.Cmd) {
	text, pos, ok := theme.EditCaret(msg, m.filterText, m.filterPos, fieldLimit)
	m.filterText, m.filterPos = text, pos
	if ok {
		m.search()
		return m, nil // текст поля изменён; команды не выполняем
	}
	switch theme.Key(msg) {
	case "down", "enter":
		m.filterInput = false // фокус — в список, на первую строку
		if m.filter == "" {
			m.filterText, m.filterPos = m.filterText[:0], 0
		}
	case "esc":
		m.clearSearch()
		m.refilter()
	}
	return m, nil
}

// search — текст поиска изменился: список — по нему, курсор — на первую
// найденную строку.
func (m *model) search() {
	if f := strings.ToLower(string(m.filterText)); f != m.filter {
		m.filter = f
		m.applyFilter()
		m.scroll()
	}
}

// focusSearch — фокус в поле поиска (Ctrl+F или ↑ с верхней строки):
// прежний текст остаётся, каретка — в конце; каретка мигает с момента
// выбора поля.
func (m *model) focusSearch() {
	m.filterInput = true
	m.filterPos = len(m.filterText)
	m.now = time.Now()
	m.picked = m.now
}

// clearSearch — снять поиск: поле закрыто, текст стёрт. Список
// перестраивает вызывающий (refilter).
func (m *model) clearSearch() {
	m.filterInput, m.filterText, m.filterPos, m.filter = false, m.filterText[:0], 0, ""
}

// startRename — N: имя файла под курсором становится полем ввода
// (предзаполнено старым именем); каретка мигает (m.picked). Курсора
// нет — ничего.
func (m *model) startRename() {
	if m.cursorName() == "" || m.busy() {
		return
	}
	m.renameInput = true
	m.renameOld = m.cursorName()
	m.renameText = []rune(m.renameOld)
	m.renamePos = len(m.renameText) // каретка — на месте следующего знака
	m.now = time.Now()              // ритм каретки — с момента выбора поля
	m.picked = m.now
}

// renameKey — клавиша при вводе нового имени: буквы — просто буквы,
// ←/→ двигают каретку, Backspace стирает знак перед кареткой,
// Ctrl/Alt+Backspace — всё; Enter применяет, Esc отменяет. Пустое имя
// отменяет ввод как Esc.
func (m model) renameKey(msg tea.KeyPressMsg) (model, tea.Cmd) {
	text, pos, ok := theme.EditCaret(msg, m.renameText, m.renamePos, fieldLimit)
	m.renameText, m.renamePos = text, pos
	if ok {
		return m, nil // текст поля изменён; команды не выполняем
	}
	switch theme.Key(msg) {
	case "enter":
		m.applyRename()
	case "esc":
		m.closeRename()
	}
	return m, nil
}

// closeRename — поле переименования закрыто, введённое забыто.
func (m *model) closeRename() {
	m.renameInput, m.renameText, m.renameOld = false, m.renameText[:0], ""
}

// checkName — новое имя годится для файла в этой папке: без «/» (иначе
// файл уехал бы в другую папку), не «.» и не «..», не длиннее предела ФС.
func checkName(name string) error {
	switch {
	case strings.ContainsRune(name, '/'):
		return errors.New("no / in names")
	case strings.ContainsRune(name, 0), name == ".", name == "..":
		return errors.New("bad name")
	case len(name) > maxName:
		return errors.New("name too long")
	}
	return nil
}

// sameFile — a и b — один и тот же файл (на флешке с FAT «a.txt» и
// «A.txt» — одно имя). Ссылки не разворачиваются: переименуется сама ссылка.
func sameFile(a, b string) bool {
	sa, err1 := os.Lstat(a)
	sb, err2 := os.Lstat(b)
	return err1 == nil && err2 == nil && os.SameFile(sa, sb)
}

// hasName — в папке dir есть запись ровно с таким именем (на FAT
// «a.txt» находится и по имени «A.txt», а запись там одна).
func hasName(dir, name string) bool {
	d, err := os.Open(dir)
	if err != nil {
		return false
	}
	defer d.Close()
	names, _ := d.Readdirnames(-1)
	return slices.Contains(names, name)
}

// applyRename — Enter на поле переименования. Пустое или неизменённое
// имя — отмена, как Esc: имя с битыми буквами в поле выглядит иначе, чем
// на диске, и просто Enter не должен его менять. Негодное имя или
// имя, занятое другой записью (в том числе жёсткой ссылкой на этот же
// файл), — отказ словами, поле остаётся открытым: можно поправить. Смена
// только регистра там, где это одна запись (FAT), — переименование. Поверх
// ничего не пишется. В журнал — «renamed»; курсор — на переименованном.
func (m *model) applyRename() {
	newName, old := string(m.renameText), m.renameOld
	if newName == "" || newName == string([]rune(old)) {
		m.closeRename()
		return
	}
	if err := checkName(newName); err != nil {
		m.err = err.Error()
		return
	}
	if !utf8.ValidString(old) && strings.ContainsRune(newName, utf8.RuneError) {
		m.err = "broken letters in name: retype it"
		return
	}
	src, dst := filepath.Join(m.dir, old), filepath.Join(m.dir, newName)
	same := sameFile(src, dst) && !hasName(m.dir, newName)
	if exists(dst) && !same {
		m.err = "already exists: " + newName
		return
	}
	m.closeRename()
	var err error
	if same {
		err = os.Rename(src, dst)
	} else {
		err = renameFn(src, dst)
	}
	if err != nil {
		m.err = say(err)
		return
	}
	m.jr.push(renamedEntry(src, dst, same))
	m.read(newName)
}

// Швы для теста: открытие файла клавишей F. По умолчанию — настоящий
// запуск: редактор — в этом терминале (окно на это время убирается),
// остальное — через xdg-open.
var (
	execFn    = tea.ExecProcess
	xdgOpenFn = func(path string) error {
		bin, err := exec.LookPath("xdg-open")
		if err != nil {
			return fmt.Errorf("no xdg-open: %w", err)
		}
		cmd := exec.Command(bin, path)
		if err := cmd.Start(); err != nil {
			return err
		}
		go cmd.Wait() // xdg-open кончится сам — забрать его, не оставить зомби
		return nil
	}
)

// openTarget — F: открыть строку под курсором. Папка — войти (как →);
// текстовый файл — $EDITOR в этом терминале ($EDITOR пуст — xdg-open);
// остальное — xdg-open. Курсора нет — ничего.
func (m *model) openTarget() tea.Cmd {
	if m.cursorName() == "" {
		return nil
	}
	e := m.view[m.cursor]
	if e.dir {
		m.enterDir()
		return nil
	}
	path := filepath.Join(m.dir, e.name)
	// Канал, сокет, устройство: открыть их нечем, а чтение канала ждало
	// бы писателя вечно.
	if st, err := os.Stat(path); err != nil {
		m.err = say(err)
		return nil
	} else if !st.Mode().IsRegular() {
		m.err = "not a regular file: " + e.name
		return nil
	}
	if ed := strings.Fields(os.Getenv("EDITOR")); IsTextFile(path) && len(ed) > 0 {
		// $EDITOR бывает с аргументами: «code --wait», «nvim -p». Фоновая
		// операция, пока открыт редактор, продолжается.
		cmd := exec.Command(ed[0], append(ed[1:len(ed):len(ed)], path)...)
		return execFn(cmd, func(err error) tea.Msg {
			return applyMsg(func(m *model) {
				m.reload()
				if err != nil {
					m.report(ed[0] + ": " + say(err))
				}
			})
		})
	}
	if err := xdgOpenFn(path); err != nil {
		m.err = say(err)
	}
	return nil
}

// toggleSelect — переключить выделение строки под курсором.
func (m *model) toggleSelect(i int) {
	if i < 0 || i >= len(m.view) {
		return
	}
	name := m.view[i].name
	if m.sel[name] {
		delete(m.sel, name)
	} else {
		m.sel[name] = true
	}
	m.anchor = name
}

// onlySelect — обычный Space: выделение — ровно строка под курсором,
// всё предыдущее снято.
func (m *model) onlySelect(i int) {
	if i < 0 || i >= len(m.view) {
		return
	}
	m.sel = map[string]bool{m.view[i].name: true}
	m.anchor = m.view[i].name
}

// rangeSelect — Shift+Space: всё между последней выделенной строкой
// (anchor) и текущей, включая обе. Диапазон добавляется к уже имеющемуся
// выделению: несколько диапазонов сосуществуют.
func (m *model) rangeSelect(i int) {
	if i < 0 || i >= len(m.view) {
		return
	}
	a := i
	if m.anchor != "" {
		for j := range m.view {
			if m.view[j].name == m.anchor {
				a = j
			}
		}
	}
	for j := min(a, i); j <= max(a, i); j++ {
		m.sel[m.view[j].name] = true
	}
	m.anchor = m.view[i].name
}

// selectAll — Ctrl+A: выделить всё, что видно (при поиске — найденное).
func (m *model) selectAll() {
	for _, e := range m.view {
		m.sel[e.name] = true
	}
}

// selPaths — пути выделенных файлов (сортировкой — предсказуемый
// порядок); выделения нет — nil.
func (m model) selPaths() []string {
	if len(m.sel) == 0 {
		return nil
	}
	out := make([]string, 0, len(m.sel))
	for name := range m.sel {
		out = append(out, filepath.Join(m.dir, name))
	}
	slices.Sort(out)
	return out
}

// targetPaths — пути файлов для Alt+C (скопировать имена или пути):
// выделенные имена, иначе строка под курсором. Копирование, вырезание и
// удаление работают только с выделенным (selPaths).
func (m model) targetPaths() []string {
	if paths := m.selPaths(); len(paths) > 0 {
		return paths
	}
	if m.cursor >= 0 && m.cursor < len(m.view) {
		return []string{filepath.Join(m.dir, m.view[m.cursor].name)}
	}
	return nil
}
