package main

import (
	tea "charm.land/bubbletea/v2"
	"os"
	"slices"
	"strings"
	"time"

	"mos/internal/sheet"
	"mos/internal/theme"
)

// Все сочетания приложения — с модификаторами, во всех панелях: буквы без
// модификаторов принадлежат тексту. Стрелки, Enter и Esc — у панели с
// фокусом.

// focus — где сейчас клавиши: Alt+←/→ переводит между панелями слева
// направо, спрятанную пропускает. Мышь тоже переводит фокус: он идёт за
// ней из панели в панель (mouse.go).
type focus int

const (
	focusTree focus = iota
	focusEditor
	focusSide // боковая панель: таблицы (side.go), графа (graphside.go), заметки (notepanel.go)
	nFocus
)

type model struct {
	st            theme.Styles
	width, height int
	set           settings
	focus         focus
	hover         focus // панель, над которой мышь была последней; noPanel — ни над какой
	mouseY        int   // строка терминала, где мышь была в прошлый раз (motion)
	menu          bool  // меню Alt+V (какие панели видны) открыто
	menuSel       int   // выбранный пункт меню
	help          bool  // подсказки сеткой (Ctrl+H зажата)
	releases      bool  // терминал сообщает об отпускании клавиш
	drag          bool  // мышь тянет границу между деревом и редактором
	dragSide      bool  // или между таблицей и боковым меню
	err           string
	prefs         prefs    // окно настроек (prefs.go)
	faded         bool     // рисуется под ним (painted)
	move          *baseJob // базу переносят или удаляют (basemove.go)
	opened        bool     // база в этот раз уже открывалась

	base      string          // путь к базе (base.go); "" — без неё (тесты)
	envBase   string          // тестовая папка вместо места из настроек (BaseEnv)
	open      bool            // база на месте: можно работать
	locked    bool            // база в архиве arkancrypt, а он недоступен
	arkanOK   bool            // папка базы в архиве доступна (архив открыт)
	setup     setupForm       // экран первого входа (setup.go)
	logoPics  *theme.Pics     // картинка логотипа у терминала (logo.go)
	sortPics  *theme.Pics     // стрелки сортировки у терминала (sort.go)
	markPics  *theme.Pics     // метки дерева у терминала (treemarks.go)
	dropPic   *dropLine       // линия перемещения у терминала (treemarks.go)
	ready     bool            // терминал ответил (или ждать его больше нечего): можно слать картинки
	cw, ch    int             // размер знака в пикселях; 0 — неизвестен (логотип — словом)
	now       time.Time       // время последнего тика: мигание каретки
	checked   bool            // базу уже проверяли: до этого экран пуст, а не «sealed»
	mounts    *os.File        // таблица монтирования: по ней видно, что архив открыли или закрыли
	cwd       string          // рабочая папка Neovim — вне архива
	out       *sender         // куда шлёт сообщения новый Neovim
	ed        *editor         // встроенный Neovim (nvim.go); nil — без него (тесты)
	tabs      []string        // вкладки: файлы от корня базы, "" — пустая (tabs.go)
	nums      []int           // постоянные номера вкладок 1…9, по возрастанию
	tab       int             // текущая вкладка
	pairs     map[string]half // вторые файлы двойных вкладок, по первому (split.go)
	split     bool            // Neovim сейчас показывает два файла
	hoverHalf int             // половина, над которой мышь была последней
	req       int             // номер последнего запроса вкладок к Neovim (tabs.go)

	conflicts   map[string]bool         // файлы с правками, изменённые снаружи (conflict.go)
	conflictSel int                     // пункт меню конфликта
	tree        treeState               // дерево базы (tree.go)
	watch       *treeWatch              // inotify: изменения в базе снаружи (watch.go); nil — без него
	file        string                  // открытый файл, от корня базы
	scr         *screen                 // экран Neovim (screen.go); nil — ещё не нарисован
	nvimDown    bool                    // Neovim не запустился или завершился
	pos         [2]int                  // курсор в тексте: строка и столбец в знаках, с 1; 0 — неизвестно
	part        int                     // сколько текста пройдено, в процентах (title.lua)
	section     string                  // в каком разделе курсор
	row         int                     // в какой он строке файла, с 0
	notes       *noteTables             // таблицы в тексте заметок (notetable.go)
	facts       map[string]*noteFacts   // факты открытых файлов (title.go)
	asked       [2]int                  // размер сетки, который у Neovim уже попросили
	restarts    []time.Time             // когда Neovim перезапускали (quit.go)
	pressed     bool                    // левую кнопку нажали в тексте: движение — выделение в Neovim
	press       pressPlace              // где её нажали (mouse.go)
	format      formatMenu              // меню форматирования (format.go)
	insert      *insertion              // специальная вставка (insert.go); nil — закрыта
	bset        *setMenu                // настройки файла (fileset.go); nil — закрыты
	headPics    *headPics               // картинки крупных заголовков у терминала (heads.go)
	nearHeads   nvimHeadsMsg            // заголовки на экране и рядом
	tables      map[string]*table       // базы данных во вкладках (table.go)
	load        tableLoad               // их чтение (tabledata.go)
	sheets      map[string]*sheetTab    // листы расчётов во вкладках (sheettab.go)
	sheetOn     string                  // какой из них на экране
	boards      map[string]*boardTab    // доски во вкладках (board.go)
	boardOn     string                  // какая из них на экране
	boardPic    *boardPic               // её картинка у терминала
	noteCache   *noteCache              // свойства заметок
	tableWatch  *treeWatch              // inotify папок базы на экране; nil — её нет
	born        map[string]birth        // файлы, созданные в этот раз (born.go)
	jobs        *jobs                   // запись правок таблиц, по порядку (tableedit.go)
	files       *baseFiles              // все файлы базы (files.go); nil — ещё не прочитаны
	fileLoad    filesLoad               // их чтение
	backs       backLinks               // кто на какой файл ссылается (siderow.go)
	filesWatch  *treeWatch              // inotify всех папок базы
	links       []string                // на что ссылаются на экране и рядом (links.go)
	missing     []string                // каких файлов из них нет
	link        linkPress               // кнопку нажали на ссылке
	trails      map[int][]visit         // переходы по ссылкам, по номерам вкладок
	steps       int                     // номер последнего перехода
	graph       *graph                  // граф базы (graph.go)
	book        *propBook               // свойства других заметок (propedit.go)
	nearPic     *nearGraph              // картинка локального графа (neargraph.go)
	panel       *notePanel              // боковая панель заметки (notepanel.go)
	stamp       *stampEdit              // меняют время блока журнала (berichttime.go)
	berichts    map[string]*berichtFile // свои настройки журналов (fileset.go)
	argNext     bool                    // следующая клавиша — аргумент f, t, r: знак как набран (keymap.go)
}

type savedMsg struct{ err error }

func newModel(set settings, err error) model {
	st := theme.ForPage(set.Theme)
	undoDepth.Store(int64(set.undoMax())) // journal.go
	if set.Start != "" {
		set.Write = set.Start == StartWrite
	}
	m := model{st: st, set: set, focus: focusEditor, hover: noPanel, logoPics: theme.NewPics(LogoID), sortPics: theme.NewPics(SortPicID), markPics: theme.NewPics(MarkPicID), dropPic: &dropLine{}, headPics: newHeadPics(), noteCache: &noteCache{}, jobs: &jobs{}, born: map[string]birth{}, berichts: map[string]*berichtFile{}, facts: map[string]*noteFacts{}, graph: newGraph(), notes: newNoteTables(), panel: &notePanel{}, nearPic: &nearGraph{art: newGraphNames()}, boardPic: &boardPic{art: newGraphNames()}, book: &propBook{}}
	if err != nil {
		m.err = "settings: " + err.Error()
	}
	return m
}

func (m model) Init() tea.Cmd {
	if m.out == nil { // тесты: без программы и без базы
		return tea.RequestBackgroundColor
	}
	// База на месте — Neovim запускается (baseCheck).
	return tea.Batch(tea.RequestBackgroundColor, m.watchBase(), bgTimeout())
}

// layout — раскладка под текущий размер окна и выбор в меню Alt+V.
func (m model) layout() layout {
	l := newLayout(m.width, m.height, !m.set.HideTree, m.set.TreeW)
	if !l.small {
		l.most = m.set.textMax()
		l = l.column()
	}
	if !l.small && !*m.hideSide() && m.table() != "" {
		l = l.withSide(m.set.SideW, SideTableMin, m.focus == focusSide && !m.help)
	}
	if !l.small && !*m.hideSide() && m.graphOn() { // graphside.go
		l = l.withSide(m.set.SideW, GraphRoom, m.focus == focusSide && !m.help)
	}
	if !l.small && !*m.hideSide() && m.panelOn() {
		if l = l.withSide(m.set.SideW, map[bool]int{false: NoteRoom, true: BoardRoom}[m.board() != ""], m.focus == focusSide && !m.help); !l.over {
			l = l.column()
		}
	}
	if !m.split || l.small {
		if !l.small && isBericht(m.file) {
			look := m.lookOf(m.file)
			l = l.stamped(look)
		}
		return l
	}
	looks := [2]stampLook{m.lookOf(m.halfFile(0)), m.lookOf(m.halfFile(1))}
	if m.scr == nil {
		return l.halves(0, looks)
	}
	l = l.halves(m.scr.w, looks)
	return l.on(btoi(m.scr.col >= l.panes[1].grid)) // где курсор
}

// shown — видна ли сейчас панель f (редактор виден всегда).
func (l layout) shown(f focus) bool {
	if f == focusTree {
		return l.tree
	}
	if f == focusSide {
		return l.side
	}
	return true
}

// fixFocus — фокус ушёл со спрятанной панели: на редактор.
func (m *model) fixFocus() {
	if !m.layout().shown(m.focus) {
		m.focus = focusEditor
	}
}

// moveFocus — фокус на соседнюю видимую панель: d = -1 — левее, 1 — правее.
// Края нет дальше — фокус остаётся.
func (m *model) moveFocus(d int) {
	l := m.layout()
	if m.focus == focusEditor && m.split && m.rightHalf() == (d < 0) { // между половинами двойной вкладки
		*m = m.toHalf(d > 0)
		return
	}
	if m.focus == focusTree && d > 0 && m.split { // из дерева — в ближнюю
		*m = m.toHalf(false)
	}
	for f := int(m.focus) + d; f >= 0 && f < int(nFocus); f += d {
		if l.shown(focus(f)) {
			m.focus = focus(f)
			return
		}
	}
}

// save — записать настройки в фоне.
func (m model) save() tea.Cmd {
	set := m.set
	return func() tea.Msg { return savedMsg{set.save()} }
}

// Update — после любого сообщения сетка Neovim подгоняется под место
// редактора.
func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	was := m.focus
	m, cmd := m.update(msg)
	if was == focusEditor && m.focus != focusEditor {
		m.ed.save() // фокус ушёл из редактора — автосохранение (init.lua)
	}
	m, table := m.syncTable()
	m, sheetCmd := m.syncSheet()
	m, board := m.syncBoard()
	m.syncGraphSide()
	m = m.checkStamp().checkInsert().checkSetMenu()
	if !m.layout().small {
		m.fixFocus() // таблица закрылась — её меню тоже
	}
	m.syncNotes() // notetableview.go
	m.syncPanel()
	m, graph := m.syncGraph()
	cmds := []tea.Cmd{cmd, table, sheetCmd, board, graph, m.syncNear(), m.syncLogo(), m.syncSortPics(), m.syncMarkPics(), m.syncDrop(), m.syncHeads()}
	if p := m.painted(); p.faded { // и картинки того, что под окном настроек
		cmds = append(cmds, p.syncSortPics(), p.syncMarkPics(), p.syncHeads())
	}
	return m.syncSize(), tea.Batch(cmds...)
}

// isAlt — сама клавиша Alt.
func isAlt(k tea.Key) bool { return k.Code == tea.KeyLeftAlt || k.Code == tea.KeyRightAlt }

func (m model) update(msg tea.Msg) (model, tea.Cmd) {
	if m.late(msg) {
		return m, nil // base.go
	}
	switch msg := msg.(type) {
	case tea.BackgroundColorMsg, bgTimeoutMsg:
		m.ready = true // цвет не нужен, фон у окна свой: важно, что терминал ответил

	case tea.BlurMsg:
		m.ed.save() // окно терминала потеряло фокус — автосохранение
		return m, m.saveTree()

	case tea.RawMsg:
		m.logoPics.Delivered(msg) // картинка логотипа ушла в терминал (logo.go)
		m.sortPics.Delivered(msg) // стрелки сортировки (sort.go)
		m.markPics.Delivered(msg) // метки дерева (treemarks.go)
		m.dropPic.delivered(msg)
		m.headPics.pics.Delivered(msg) // заголовки (heads.go)
		return m, tea.Batch(m.graphDrawn(msg), m.nearDrawn(msg), m.boardDrawn(msg))

	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		if theme.GraphicsOK() {
			m.cw, m.ch = theme.CellSize() // шрифт могли сменить вместе с размером
		}
		m.fixFocus()

	case tea.KeyboardEnhancementsMsg:
		m.releases = msg.SupportsEventTypes()

	case tea.KeyReleaseMsg:
		if m.tree.drag && isAlt(tea.Key(msg)) {
			m.tree.alt = false
		}
		// Ctrl можно отпустить раньше H: смотрим только на букву.
		if k := theme.Key(tea.KeyPressMsg(msg)); m.help && m.releases && (k == "ctrl+h" || k == "h") {
			m.help = false
		}

	case tea.KeyPressMsg:
		if m.tree.drag && isAlt(tea.Key(msg)) {
			m.tree.alt = true // вид меняется сразу, без движения мыши
			return m, nil
		}
		return m.key(msg)

	case tea.PasteMsg:
		return m.paste(msg.Content) // textkeys.go
	case nvimHeadsMsg:
		m.nearHeads = msg
	case nvimLinksMsg:
		m.links, m.missing = msg, nil
		m.tellMissing()
	case nvimLinkMsg:
		return m.follow(msg) // links.go
	case nvimBackMsg:
		return m.goBack(msg)
	case nvimOfferMsg:
		m.offer(string(msg))
	case filesReadMsg:
		return m.filesRead(msg) // files.go
	case graphDataMsg:
		return m.graphRead(msg) // graph.go
	case graphSoonMsg:
		msg.g.soon = false // рисует syncGraph
	case filesChangedMsg:
		if m.open && msg.base == m.base {
			var read tea.Cmd
			if p, _ := m.boardSeen(); p != "" && slices.Contains(msg.dirs, parentOf(p)) {
				read = m.readBoard(p)
			}
			m, cmd := m.loadFiles(msg.dirs...)
			return m, tea.Batch(cmd, read, m.sheetsCheck(msg.dirs))
		}
	case sheet.Msg:
		return m, msg.Handle() // sheettab.go
	case boardReadMsg:
		return m.boardRead(msg) // boardfile.go
	case boardDoneMsg:
		return m.boardDone(msg)
	case boardPasteMsg:
		return m.boardPaste(msg) // boardkeys.go
	case boardSoonMsg:
		m.boardPic.soon = false // рисует syncBoard
	case nvimFormatMsg:
		m.format.on = msg
	case nvimCopyMsg:
		m.err = ""
		return m, copyText(string(msg))
	case clipErrMsg:
		m.err = "clipboard: " + msg.err.Error()

	case mountsMsg:
		return m.mountsChanged(msg) // base.go
	case passTickMsg: // passbase.go: следующий тик, если он ещё нужен, — в syncTable
		msg.t.ticking = false
		return m, nil
	case baseCheckMsg:
		return m.baseCheck()
	case blinkMsg:
		return m.blink(time.Time(msg))
	case treeReadMsg:
		if m.open && m.mounts != nil && msg.base == m.base && msg.errs[""] != "" && !isBase(m.base) {
			return m.baseCheck() // не прочёлся корень: базы нет (base.go); без mounts её и так проверяет таймер
		}
		return m.treeRead(msg), nil // tree.go
	case treeChangedMsg:
		return m.treeChanged(msg) // tree.go
	case treeOpMsg:
		return m.opDone(msg) // treeops.go
	case tableReadMsg:
		return m.tableRead(msg) // tabledata.go
	case tableDoneMsg:
		return m.tableDone(msg) // tableedit.go
	case cardMsg:
		return m.cardDone(msg), nil // siderow.go
	case backMsg:
		return m.backRead(msg), nil
	case tablePasteMsg:
		return m.tablePaste(msg) // tablefield.go
	case sideFoldersMsg:
		return m.sideFolders(msg), nil // side.go
	case sidePasteMsg:
		return m.sidePaste(msg) // side.go
	case tableChangedMsg:
		if msg.base == m.base {
			return m.readShown()
		}
	case treeSavedMsg:
		if msg.err != nil {
			m.err = "tree: " + msg.err.Error()
		}
	case foundMsg:
		return m.foundDone() // setup.go

	case tea.MouseClickMsg, tea.MouseMotionMsg, tea.MouseReleaseMsg, tea.MouseWheelMsg:
		if !m.open {
			return m, nil // закрытый архив: мыши делать нечего
		}
		if m.prefs.open {
			return m.prefsMouse(msg)
		}
		return m.mouse(msg)

	case prefInfoMsg:
		if msg.base == m.base {
			m.prefs.info = msg.info
		}
	case erasedMsg:
		return m.erased(msg) // prefs.go
	case prefDoneMsg:
		return m.prefDone(msg)
	case baseReadyMsg:
		return m.baseReady(msg) // basemove.go
	case baseMovedMsg:
		return m.baseMoved(msg)

	case savedMsg:

		if msg.err != nil {
			m.err = "settings: " + msg.err.Error()
		}

	case redrawMsg:
		if m.scr == nil {
			m.scr = newScreen()
		}
		if err := m.scr.apply(msg.events); err != nil {
			m.err = "nvim: " + err.Error()
		}
	case nvimStartedMsg:
		if msg.err != nil {
			m.nvimDown, m.err = true, "nvim: "+msg.err.Error()
		}
	case nvimExitedMsg:
		return m.exited(msg) // quit.go
	case nvimStampMsg:
		return m.stampOpen(msg) // berichttime.go
	case nvimPropsMsg:
		return m.berichtProps(msg), nil // fileset.go
	case nvimInsertGoneMsg:
		if m.insert != nil || msg.late { // insert.go
			m.insert, m.err = nil, "not inserted: the file has changed"
		}
	case nvimStaleMsg:
		m.err = "time not set: the file has changed"
	case stampPasteMsg:
		return m.stampPaste(msg), nil
	case nvimUnbornMsg:
		return m.unborn(msg) // born.go
	case nvimConflictMsg:
		return m.conflict(msg), nil // conflict.go
	case nvimFileMsg:
		return m.fileOpened(msg), nil // quit.go
	case nvimSplitMsg:
		m.split = bool(msg) // split.go
	case nvimClosedMsg:
		m = m.closed(msg)
	case nvimSelectMsg:
		if m.scr != nil {
			m.scr.selecting = bool(msg)
		}
	case nvimCursorMsg:
		m.pos, m.part, m.section, m.row = [2]int{msg.line, msg.col}, msg.part, msg.section, msg.row
	case nvimTitleMsg:
		return m.titleProps(msg) // title.go
	case nvimNoteTablesMsg:
		return m.noteTablesCame(msg), nil // notetable.go
	case nvimNoteAtMsg:
		return m.noteCame(msg)
	case nvimNoteSelMsg:
		m.notes.sel = map[int]bool{}
		for _, id := range msg {
			m.notes.sel[id] = true
		}
	case nvimNoteNewMsg:
		return m.noteNew(int(msg)) // notetableedit.go
	case nvimNoteStrayMsg:
		return m.noteStray(string(msg))
	case nvimNotePasteMsg:
		return m.paste(string(msg))
	case notePasteMsg:
		return m.notePaste(msg), nil // notetableedit.go
	case noteTypeMsg:
		return m.noteType(msg), nil
	case nvimStalePropsMsg:
		m.err = "not saved: the file has changed"
	case propPasteMsg:
		return m.propPaste(msg), nil // propedit.go
	case propBookMsg:
		return m.bookCame(msg), nil
	case nvimOutlineMsg:
		return m.outlineCame(msg), nil // outline.go
	case nvimWordsMsg:
		return m.titleWords(msg), nil
	case webMsg:
		return m.webRead(msg), nil // noteweb.go
	case nvimErrMsg:
		if !m.nvimDown {
			m.err = "nvim: " + msg.err.Error()
		}
	}
	return m, nil
}

// gridLayout — раскладка, по которой размер сетки у Neovim: файла ещё нет — такая, какой
// она станет с заметкой, иначе та открывалась бы в одну ширину и тут же менялась.
func (m model) gridLayout() layout {
	if m.file == "" && !m.drawn() {
		m.file = "note.md"
	}
	return m.layout()
}

// syncSize — место текста изменилось (окно, панели, граница): попросить
// у Neovim сетку того же размера. Под таблицей, графом и доской его не видно, а панель у них
// другая: размер он сменит, когда вернётся текст.
func (m model) syncSize() model {
	l := m.gridLayout()
	if m.ed == nil || m.nvimDown || l.small || m.drawn() && m.pair().file == "" || m.asked == [2]int{l.gridW, l.h} {
		return m
	}
	if m.ed.resize(l.gridW, l.h) {
		m.asked = [2]int{l.gridW, l.h}
	}
	return m
}

// toNvim — клавиша в Neovim.
func (m model) toNvim(msg tea.KeyPressMsg) (model, tea.Cmd) {
	if m.ed == nil || m.nvimDown {
		return m, nil
	}
	keys, arg := m.keysFor(msg) // раскладка — keymap.go
	if keys == "" {
		return m, nil
	}
	// Без файла (no file) править нечего: Neovim получает только «:» и
	// то, что набирается в командной строке, — чтобы открыть или создать
	// файл (:e заметка.md).
	if m.file == "" {
		// Командная строка открыта — или только что открыта «:» и Neovim
		// ещё не ответил (guessMode, keymap.go).
		cmd := m.scr != nil && (m.scr.cmdLineOn() || strings.HasPrefix(m.scr.mode, "cmdline"))
		if !cmd && keys != ":" {
			return m, nil
		}
	}
	m.argNext = arg
	if m.scr != nil {
		m.scr.clearMessages() // их место займут ответы на эту клавишу
	}
	if !m.ed.input(keys) {
		m.err = "nvim: " + errLost.Error()
	}
	return m, nil
}

// key — нажатая клавиша.
func (m model) key(msg tea.KeyPressMsg) (model, tea.Cmd) {
	k := theme.Key(msg)
	leaves := leavesCell(k) || m.winLeaves(msg, k)       // propwin.go
	if t := m.editing(); t != nil && !m.help && leaves { // из ячейки уходят — набранное сохраняется
		mm, saved, ok := m.saveCell(t)
		if !ok && k != "ctrl+q" {
			return mm, nil // не подходит столбцу: поле открыто, внизу — почему
		}
		mm, cmd := mm.key(msg)
		return mm, tea.Batch(saved, cmd)
	}
	if m.panel.field != nil && !m.help && leaves { // и со значением свойства (propedit.go)
		mm, saved, ok := m.saveProp()
		if !ok && k != "ctrl+q" {
			return mm, nil
		}
		mm, cmd := mm.key(msg)
		return mm, tea.Batch(saved, cmd)
	}
	if b := m.shownBoard(); b != nil && b.field != nil && b.err == "" && !m.help && leaves { // и с текстом карточки (boardfield.go)
		saved := m.boardFinish(b)
		m, cmd := m.key(msg)
		return m, tea.Batch(saved, cmd)
	}
	if s := m.shownSheet(); s != nil && !m.help && leaves { // и с ячейкой листа (sheettab.go)
		saved, ok := s.Finish()
		if !ok && k != "ctrl+q" {
			return m, nil
		}
		if saved != nil {
			m, cmd := m.key(msg)
			return m, tea.Batch(saved, cmd)
		}
	}
	if m.stamp != nil && !m.help && leaves { // то же со временем блока (berichttime.go)
		m, _ = m.stampSave()
	}
	if !m.help && leaves {
		m.noteFinish() // и с ячейкой таблицы в заметке (notetableedit.go)
	}
	if m.insert != nil && leaves { // insert.go
		m = m.closeInsert()
	}
	if m.bset != nil && leaves { // fileset.go
		m.bset = nil
	}
	if m.panel.win && !m.help && leavesCell(k) { // propwin.go
		m.panel.closeWin()
	}
	switch k {
	case "ctrl+q":
		if m, ok := m.sheetAsks(""); ok { // sheettab.go
			return m, nil
		}
		return m, tea.Quit
	}
	if !m.open { // базы нет: экран первого входа или нет доступа к архиву
		if m.setup.shown && !m.locked {
			return m.setupKey(msg)
		}
		return m, nil
	}
	if t := m.shownTable(); t != nil && t.pull != nil { // клавиша, пока тянут столбец, — он вернулся на место
		if t.stopPull(); k == "esc" {
			return m, nil
		}
	}
	switch k {
	case "ctrl+h":
		// Подсказки видны, пока Ctrl+H зажата. Если терминал не сообщает
		// об отпускании, Ctrl+H включает и выключает их.
		if !msg.IsRepeat {
			m.help = !m.help || m.releases
		}
		return m, nil
	}
	if t := m.sideInput(); t != nil && !m.help { // в меню таблицы что-то вводят (side.go)
		return m.sideInputKey(t, msg, k)
	}
	if m.panel.field != nil && !m.help {
		return m.propFieldKey(msg, k) // propedit.go
	}
	if b := m.shownBoard(); b != nil && b.field != nil && b.err == "" && !m.help {
		return m.boardFieldKey(b, msg, k) // boardfield.go
	}
	if m.stamp != nil && !m.help {
		return m.stampKey(msg, k)
	}
	if m.insert != nil {
		return m.insertKey(msg, k) // insert.go
	}
	if m.bset != nil {
		return m.setMenuKey(msg, k) // fileset.go
	}
	if m.panel.win {
		return m.winKey(msg, k) // propwin.go
	}
	if m.prefs.open {
		return m.prefsKey(msg, k) // prefs.go
	}
	switch k {
	case "ctrl+i":
		return m.toggleMode()
	case "alt+s":
		if m.tree.field != nil { // набирают имя: оно пропало бы
			return m, nil
		}
		return m.openPrefs()
	}
	if m.menu {
		return m.menuKey(k)
	}
	if m.format.open {
		return m.formatMenuKey(k)
	}
	if m, ok := m.openWin(msg, k); ok {
		return m, nil // propwin.go
	}
	if tabsKey(k) && m.tree.field == nil && !m.tree.create && !m.tree.menu {
		m.tree.confirm = ""
		m, cmd := m.tabKey(k)                  // tabs.go
		return m, tea.Batch(cmd, m.saveTree()) // вкладки — в базу сразу: окно могут и закрыть
	}
	if d, ok := nearKey(k); ok {
		if t := m.shownTable(); m.focus == focusSide && t != nil {
			return m.sideScreen(t, d < 0) // siderow.go
		}
		if m.focus == focusSide && m.panelOn() {
			return m.nextScreen(d) // notepanel.go
		}
		if m.focus == focusTree && m.layout().tree {
			return m.showArchive(d > 0) // archiveview.go
		}
		if m.focus != focusEditor {
			return m, nil
		}
		m = m.nearTab(d) // tabs.go
		return m, m.saveTree()
	}
	if m.focus == focusEditor && m.table() != "" && (m.scr == nil || !m.scr.cmdLineOn()) {
		if mm, cmd, ok := m.tableKey(msg, k); ok { // table.go; остальное — общее, а «:» — командная строка
			return mm, cmd
		}
	}
	if m.focus == focusEditor && m.sheet() != "" && !m.help && (m.scr == nil || !m.scr.cmdLineOn()) {
		if mm, cmd, ok := m.sheetKey(msg, k); ok { // sheettab.go
			return mm, cmd
		}
	}
	if m.focus == focusEditor && m.graphOn() && (m.scr == nil || !m.scr.cmdLineOn()) {
		if mm, cmd, ok := m.graphKey(k); ok { // graph.go
			return mm, cmd
		}
	}
	if m.focus == focusEditor && m.board() != "" && (m.scr == nil || !m.scr.cmdLineOn()) {
		if mm, cmd, ok := m.boardKey(msg, k); ok { // boardkeys.go
			return mm, cmd
		}
	}
	if t := m.shownTable(); m.focus == focusSide && t != nil && !m.help && k != "alt+left" && k != "alt+right" && k != "alt+v" {
		if t.side.row {
			return m.cardKey(t, msg, k) // siderow.go
		}
		return m.sideKey(t, k) // side.go
	}
	if m.focus == focusSide && m.graphOn() && !m.help && k != "alt+left" && k != "alt+right" && k != "alt+v" {
		return m.graphSideKey(k) // graphside.go
	}
	if m.focus == focusSide && m.panelOn() && !m.help && k != "alt+left" && k != "alt+right" && k != "alt+v" {
		return m.panelKey(msg, k) // notepanel.go
	}
	text := textKeys[k] && m.focus == focusEditor && m.file != "" // а не дереву (textkeys.go)
	if m.inConflict() && m.focus == focusEditor && (!treeKeys[k] || text) && k != "alt+left" && k != "alt+right" && k != "alt+v" {
		return m.conflictKey(k) // conflict.go: пока не выбрано, редактору клавиши не идут
	}
	if mm, ok := m.openSetMenu(msg, k); ok { // fileset.go
		return mm, nil
	}
	if mm, cmd, ok := m.noteKeyOn(msg, k); ok { // notetable.go
		return mm, cmd
	}
	if text {
		return m.textKey(msg, k)
	}
	if m.focus == focusEditor {
		if mm, cmd, ok := m.formatKey(msg, k); ok { // format.go
			return mm, cmd
		}
		if mm, cmd, ok := m.openInsert(k); ok { // insert.go
			return mm, cmd
		}
	}
	if treeKeys[k] && m.focus == focusEditor && m.layout().tree && m.tree.kids != nil {
		m.focus = focusTree // сочетание дерева из редактора (treeops.go)
		return m.treeKey(msg)
	}
	if k == "alt+x" || k == "ctrl+s" && m.focus != focusTree { // ничего не значат: Neovim понял бы их по-своему
		return m, nil
	}
	switch k {
	case "alt+left":
		m.moveFocus(-1)
	case "alt+right":
		m.moveFocus(1)
	case "alt+v":
		m.menu, m.menuSel, m.help = true, 0, false
	case "esc":
		if m.help { // подсказки, когда терминал не сообщает об отпускании
			m.help = false
			break
		}
		if m.focus == focusEditor {
			if mm, ok := m.escKey(); ok {
				return mm, nil
			}
		}
		fallthrough
	default:
		// Всё, что не сочетание приложения, — панели с фокусом.
		if m.focus == focusEditor {
			return m.toNvim(msg)
		}
		if m.focus == focusTree {
			return m.treeKey(msg)
		}
	}
	return m, nil
}

// actions — действия панели с фокусом: они — в ряду под рамкой (hintrow.go). whole —
// открыто меню или задан вопрос: кроме этих, никакие другие клавиши не работают.
func (m model) actions() (own []theme.KeyHint, whole bool) {
	if !m.open {
		if m.setup.shown && !m.locked {
			return m.setupHints(), true
		}
		return []theme.KeyHint{{Key: "ctrl+q", Do: "quit"}}, true
	}
	if m.prefs.open {
		return m.prefsHints(), true
	}
	if m.menu {
		return m.menuHints(), true
	}
	if m.format.open {
		return formatHints(), true
	}
	if m.insert != nil {
		return m.insertHints(), true
	}
	if m.bset != nil {
		return m.setMenuHints(), true
	}
	if m.panel.win {
		return m.winHints(), true
	}
	if m.stamp != nil {
		return stampHints(), true
	}
	if b := m.shownBoard(); b != nil && m.focus == focusEditor && (b.field != nil || b.menu != nil) {
		return m.boardHints(), true
	}
	var h []theme.KeyHint
	if m.inConflict() && m.focus == focusEditor {
		h = conflictHints()
	}
	if m.focus == focusTree && m.layout().tree {
		if m.tree.menu {
			return m.sortHints(), true
		}
		if h, ok := m.opsHints(); ok {
			return h, true
		}
		if m.tree.arch() {
			return append(h, archiveHints()...), false
		}
		h = append(h, theme.KeyHint{Key: "↑↓", Do: "move"}, theme.KeyHint{Key: "←→", Do: "fold"},
			theme.KeyHint{Key: "space", Do: "select"},
			theme.KeyHint{Key: "enter", Do: "open"}, theme.KeyHint{Key: "alt+enter", Do: "new tab"},
			theme.KeyHint{Key: "ctrl+enter", Do: "side by side"}, theme.KeyHint{Key: "ctrl+a", Do: "new"},
			theme.KeyHint{Key: "ctrl+n", Do: "rename"}, theme.KeyHint{Key: "x", Do: "delete"},
			theme.KeyHint{Key: "ctrl+e", Do: "archive"},
			theme.KeyHint{Key: "ctrl+x/v", Do: "move"}, theme.KeyHint{Key: "ctrl+z", Do: "undo"},
			theme.KeyHint{Key: "ctrl+shift+z", Do: "redo"},
			theme.KeyHint{Key: "ctrl+s", Do: "sort"}, theme.KeyHint{Key: "ctrl+alt+←→", Do: "see archive"})
	}
	if t := m.shownTable(); m.focus == focusSide && t != nil {
		sh, own := m.sideHints(t) // side.go
		if own {
			return sh, true
		}
		h = append(h, sh...)
	}
	if m.focus == focusSide && m.graphOn() {
		h = append(h, m.graphSideHints()...)
	}
	if m.focus == focusSide && m.panelOn() {
		ph, own := m.panelHints()
		if own {
			return ph, true
		}
		h = append(h, ph...)
	}
	if m.focus == focusEditor && m.table() != "" {
		th, own := m.tableHints()
		if own {
			return th, true
		}
		h = append(h, th...)
	}
	if s := m.shownSheet(); m.focus == focusEditor && s != nil {
		sh, own := s.Hints(m.write())
		if own {
			return sh, true
		}
		h = append(h, sh...)
	}
	if m.focus == focusEditor && m.graphOn() {
		h = append(h, m.graphHints()...)
	}
	if m.focus == focusEditor && m.board() != "" {
		h = append(h, m.boardHints()...)
	}
	if nh, own, ok := m.noteHints(); ok && !m.inConflict() { // notetable.go
		if own {
			return nh, true
		}
		return append(h, nh...), false
	}
	if m.focus == focusEditor && m.write() && m.file != "" && !m.inConflict() {
		if isBericht(m.file) {
			h = append(h, theme.KeyHint{Key: "ctrl+enter", Do: "new block"}, theme.KeyHint{Key: "←", Do: "time"}, theme.KeyHint{Key: "ctrl+s", Do: "settings"})
		}
		h = append(h, theme.KeyHint{Key: "ctrl+b", Do: "bold/italic"}, theme.KeyHint{Key: "ctrl+shift+b", Do: "format"},
			theme.KeyHint{Key: "alt+↑↓", Do: "heading"}, theme.KeyHint{Key: "[[", Do: "link"}, theme.KeyHint{Key: "ctrl+p", Do: "insert"})
	}
	if !m.drawn() && !m.archived() {
		h = append(h, theme.KeyHint{Key: "ctrl+i", Do: modeName(!m.write())})
	}
	return h, false
}

// hints — все клавиши, что сейчас работают: сетка помощи.
func (m model) hints() []theme.KeyHint {
	h, whole := m.actions()
	if whole {
		return h
	}
	if m.layout().zones() {
		h = append(h, zoneHint)
	}
	if !m.graphOn() {
		h = append(h, theme.KeyHint{Key: "ctrl+y", Do: "graph"})
	}
	if m.panelOwn() && !m.inConflict() {
		h = append(h, theme.KeyHint{Key: "ctrl+o", Do: "properties"})
	}
	if len(m.tabs) > 1 {
		h = append(h, theme.KeyHint{Key: "ctrl+1…9", Do: "tab"})
		if m.focus == focusEditor {
			h = append(h, theme.KeyHint{Key: "ctrl+alt+←→", Do: "next tab"})
		}
	}
	if len(m.tabs) > 0 {
		h = append(h, theme.KeyHint{Key: "ctrl+w", Do: "close"})
	}
	if m.drawn() && !m.archived() {
		h = append(h, theme.KeyHint{Key: "ctrl+i", Do: modeName(!m.write())})
	}
	return append(h, theme.KeyHint{Key: "alt+v", Do: "panels"}, theme.KeyHint{Key: "alt+s", Do: "settings"}, theme.KeyHint{Key: "ctrl+q", Do: "quit"})
}
