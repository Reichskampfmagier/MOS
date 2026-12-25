package main

// model.go — модель сводки superfetch. Две вкладки (←→): system — серафим
// (internal/logo — картинка как есть; без картинок терминала блок пуст) и
// столбик сводки блоками через черту (адресная строка, блок пар, остальные
// строки), hardware — миниатюра конфигурации по центру пустого места слева
// и столбик железа на том же отступе, что и сводка. Сверху — строка
// «superfetch · system hardware», выбранная вкладка — инверсией.
// Данные собираются из системы (info.go) в фоне (sources.go), планки
// памяти приносит помощник (dimm.go). Пустые строки отсекаются: нет данных
// — нет строки. Раскладка под размер терминала — layout.go: она считается
// один раз на новые данные или размер, а не на каждый кадр.

import (
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"magicos/internal/theme"
)

// Refresh — как часто обновлять динамические значения (аптайм, нагрузка,
// частота, температура…); у каждого коллектора — раз в every таких шагов.
const Refresh = time.Second

// seraphimID — база номеров картинки серафима: картинка одна, номер у неё
// первый. У буквенного логотипа свои номера (logo.ID) — superfetch живёт в
// своём процессе, но номера не пересекаются и здесь.
const seraphimID = 0x10C400

// miniID — база номеров миниатюры конфигурации: своя, дальше seraphimID.
// Ключ картинки — размер в клетках и клетки, как у серафима.
const miniID = 0x10C500

type (
	tickMsg time.Time // пора обновить динамические значения
	dataMsg struct {
		vals map[int][]entry // новые строки: номер коллектора → строки
	}
	// dimmMsg — ответ помощника или почему его нет.
	dimmMsg struct {
		inv inventory
		err error
	}
	// miniMsg — железо миниатюры из системы.
	miniMsg struct {
		gpus   []gpuSize
		drives []string
		igpus  []int
	}
)

// row — строки одного коллектора: ключ, вкладка (0 — system, 1 — hardware)
// и сами строки. Их несколько, когда вещь не одна: диски, мониторы.
type row struct {
	key  string
	tab  int
	rows []entry
}

type model struct {
	src       *sources
	rows      []row // в порядке коллекторов
	inv       inventory
	width     int // ширина терминала в клетках
	height    int // высота терминала в клетках
	st        theme.Styles
	pics      *theme.Pics // серафим у терминала (kitty-заполнители)
	miniPics  *theme.Pics // миниатюра конфигурации у терминала
	tab       int         // вкладка: 0 — system, 1 — hardware
	top       int         // сколько строк столбика прокручено вверх
	help      bool        // h: вместо сводки — сетка подсказок
	releases  bool        // терминал сообщает об отпускании клавиш
	quit      bool
	err       string     // ошибка помощника (обе вкладки)
	errAt     time.Time  // когда она появилась (показ errFor секунд)
	mini      MiniConfig // конфигурация миниатюры: флаг -md или помощник
	miniGiven bool       // флаг задан: сводка помощника её не перекрывает
	window    bool       // своё окно (--window): рамка, вкладки в её линии
	ticked    bool       // прошёл хоть один шаг Refresh: окно уже на экране
	fitted    int        // под сколько строк данных окно подогнано; 0 — ещё нет

	lay   layout // раскладка под нынешние данные и размер
	stale bool   // раскладка устарела
}

// newModel ждёт первых значений недолго (firstWait): кто не успел, появится
// позже.
func newModel(mini MiniConfig, miniGiven bool) model {
	m := model{st: theme.New(), pics: theme.NewPics(seraphimID), miniPics: theme.NewPics(miniID), mini: mini, miniGiven: miniGiven}
	cols := collectors()
	m.src = newSources(cols)
	m.rows = make([]row, len(cols))
	for i, c := range cols {
		m.rows[i] = row{key: c.key, tab: c.tab}
	}
	m.setInventory(readCache())
	m.apply(m.src.collect(firstWait))
	return m.relayout()
}

// apply — новые строки коллекторов.
func (m *model) apply(vals map[int][]entry) {
	for i, v := range vals {
		m.rows[i].rows = v
		m.stale = true
	}
}

// setInventory — ответ помощника: строки планок и память миниатюры. Флаг
// -md память миниатюры задаёт сам (планки тогда одинаковые).
func (m *model) setInventory(inv inventory) {
	m.inv, m.stale = inv, true
	for i := range m.rows {
		if m.rows[i].key == "dimm" {
			m.rows[i].rows = entries("dimm", inv.dimm())
		}
	}
	if !m.miniGiven {
		m.mini.setMemory(inv)
	}
}

func (m model) Init() tea.Cmd {
	cmds := []tea.Cmd{tea.RequestBackgroundColor, m.collect(), probeMini}
	if !m.inv.fresh() {
		cmds = append(cmds, fetchDimm())
	}
	return tea.Batch(cmds...)
}

// probeMini — железо миниатюры: накопители, дискретные видеокарты и
// встроенные (встроенная — не карта на плате, решение автора: только
// подпись, линия которой указывает на процессор).
func probeMini() tea.Msg {
	return miniMsg{gpus: discreteGPUs(), drives: driveKinds(), igpus: integratedGPUs()}
}

// refresh ставит следующий тик обновления. Тик всегда один: его ставит
// только ответ на прежний сбор (dataMsg).
func (m model) refresh() tea.Cmd {
	return tea.Tick(Refresh, func(time.Time) tea.Msg { return tickMsg(time.Now()) })
}

// collect собирает значения, которым пора обновиться, в фоне.
func (m model) collect() tea.Cmd {
	src := m.src
	return func() tea.Msg { return dataMsg{vals: src.collect(collectWait)} }
}

// Update — обработка сообщения, раскладка, если она устарела, и передача
// терминалу картинок, которых у него ещё нет.
func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	m, cmd := m.update(msg)
	if m.stale {
		m = m.relayout()
	}
	if spec, ok := m.seraphimSpec(); ok {
		cmd = tea.Batch(cmd, m.pics.Sync([]theme.PicSpec{spec}))
	}
	if spec, ok := m.miniSpec(); ok {
		cmd = tea.Batch(cmd, m.miniPics.Sync([]theme.PicSpec{spec}))
	}
	return m, cmd
}

func (m model) update(msg tea.Msg) (model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.BackgroundColorMsg:
		m.st = theme.ForBackground(msg.Color)
		m.stale = true

	case tea.KeyboardEnhancementsMsg:
		m.releases = msg.SupportsEventTypes()

	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.stale = true // мог смениться и размер клетки

	case tickMsg:
		m.ticked = true
		return m, m.collect()

	case dataMsg:
		m.apply(msg.vals)
		if m.err != "" && time.Since(m.errAt) >= errFor {
			m.err, m.stale = "", true
		}
		// Окно — по размеру сводки: когда пришли данные и когда строк
		// стало больше или меньше. Сами значения меняются каждую секунду,
		// от них окно не дёргается.
		if n := m.count(); m.window && m.ticked && m.width > 0 && n != m.fitted {
			m.fitted = n
			return m, tea.Batch(m.refresh(), m.fitWindow())
		}
		return m, m.refresh()

	case miniMsg:
		// Железо в конфиге перекрывает систему: случайная сборка (-md без
		// значения) приносит своё.
		if len(m.mini.GPUs) == 0 {
			m.mini.GPUs = msg.gpus
		}
		if len(m.mini.Drives) == 0 {
			m.mini.Drives = msg.drives
		}
		if m.mini.IGPUs == nil {
			m.mini.IGPUs = msg.igpus
		}
		m.stale = true

	case dimmMsg:
		m.err, m.stale = "", true // вышло — старая ошибка уходит
		if msg.err != nil {
			m.err, m.errAt = theme.Safe(msg.err.Error()), time.Now()
			break
		}
		m.setInventory(msg.inv)

	case tea.RawMsg:
		m.pics.Delivered(msg)     // картинка серафима у терминала
		m.miniPics.Delivered(msg) // миниатюра у терминала

	case tea.KeyReleaseMsg:
		if m.help && m.releases && theme.Key(tea.KeyPressMsg(msg)) == "h" {
			m.help = false
		}

	case tea.KeyPressMsg:
		switch theme.Key(msg) {
		case "q", "esc", "backspace", "ctrl+c":
			m.quit = true
			// картинки — из памяти терминала (как в install и wifi).
			return m, tea.Sequence(tea.Raw(m.pics.Forget()+m.miniPics.Forget()), tea.Quit)
		case "left", "right":
			m.tab, m.top = (m.tab+1)%2, 0 // ←→ — вкладки, по кругу
		case "1", "2":
			m.tab, m.top = int(theme.Key(msg)[0]-'1'), 0 // цифра вкладки: в окне она видна в её имени
		case "up":
			m.top = max(m.top-1, 0)
		case "down":
			m.top = min(m.top+1, m.overflow())
		case "h":
			// Подсказки видны, пока h зажата. Терминал не сообщает об
			// отпускании — h включает и выключает их.
			if _, fits := m.hintBar(); !fits {
				m.help = !m.help || m.releases
			}
		}
	}
	return m, nil
}

// count — сколько строк данных на обеих вкладках.
func (m model) count() int {
	n := 0
	for _, r := range m.rows {
		n += len(r.rows)
	}
	return n
}

func (m model) View() tea.View {
	if m.quit {
		v := tea.NewView("") // пустой кадр — меню стирается
		v.KeyboardEnhancements = theme.Keyboard
		return v
	}
	var v tea.View
	if m.window {
		v = tea.NewView(m.windowView())
		v.AltScreen = true // окно — целиком наше
	} else {
		v = tea.NewView(m.inlineView())
	}
	v.KeyboardEnhancements = theme.Keyboard // клавиши на любой раскладке
	return v
}

// keyHints — подсказки клавиш: одинаковы в строчной форме и в окне.
var keyHints = []theme.KeyHint{{Key: "←→", Do: "tabs"}, {Key: "q", Do: "quit"}}

// hints — подсказки сейчас: прокрутка — только когда есть что крутить.
func (m model) hints() []theme.KeyHint {
	if m.overflow() > 0 {
		return append([]theme.KeyHint{{Key: "↑↓", Do: "scroll"}}, keyHints...)
	}
	return keyHints
}

// hintBar — подсказки внизу: строкой, если влезают в линию, иначе «h help».
func (m model) hintBar() (string, bool) {
	w := m.lay.colW - 3 // «─ » и пробел после
	if m.window {
		w, _ = m.windowSize()
		w -= 4 // рамка и пробелы
	} else if m.width <= 0 {
		return theme.HintLine(m.hints()), true
	}
	return theme.HintBar(m.hints(), w)
}

// errLine — ошибка помощника; "" — её нет.
func (m model) errLine() string {
	if m.err == "" {
		return ""
	}
	return m.st.Error.Render(theme.GlyphError + " " + m.err)
}

// inlineView — строчная форма: верхняя линия с именем и вкладками, тело,
// ошибка, нижняя линия с подсказками, отступ снизу.
func (m model) inlineView() string {
	st := m.st
	// Отступ столбика: линии (заголовок, подсказки, черты) начинаются
	// там, где начинается текст, и не лезут до левой границы терминала —
	// конец у них там, где заканчивается основной текст.
	indent := strings.Repeat(" ", m.lay.aw+2)
	// line — текст внутри линии, как в остальных утилитах («─ текст ─»).
	line := func(text string) string {
		s := text
		if m.lay.ruleW > 0 {
			s = st.FrameLine(1) + " " + text + " " + st.FrameLine(max(m.lay.ruleW-3-lipgloss.Width(text), 0))
		}
		s = indent + s
		if m.width > 0 {
			s = ansi.Truncate(s, m.width, "…")
		}
		return s
	}

	// Верхняя линия: имя утилиты и вкладки внутри линии (решение
	// автора): «superfetch» — белый (самый яркий серый theme). Одинакова на
	// обеих вкладках: переключение видно там, где стоишь. Тесно — без имени.
	tabs := st.TabName("system", m.tab == 0) + " " + st.TabName("hardware", m.tab == 1)
	title := lipgloss.NewStyle().Foreground(st.Gray[3]).Render("superfetch") + st.Dim.Render(" · ") + tabs
	if m.width > 0 && lipgloss.Width(title)+3 > m.lay.colW {
		title = tabs
	}

	lines := []string{line(title)}
	lines = append(lines, m.bodyLines()...)
	if e := m.errLine(); e != "" {
		e = indent + e
		if m.width > 0 {
			e = ansi.Truncate(e, m.width, "…")
		}
		lines = append(lines, e)
	}
	// Нижняя линия занимает место черты, что закрывала последний блок:
	// иначе внизу были бы две черты подряд.
	hint, _ := m.hintBar()
	lines = append(lines, line(st.Hint.Render(hint)))
	return strings.Join(lines, "\n") + theme.GapIn(m.height, len(lines)) // окно чуть выше низа терминала
}

// collapse схлопывает одинаковые значения в одно с числом: несколько
// одинаковых планок (или видеокарт, дисков) — это «Nx значение», число
// видно сразу. Порядок сохраняется: значение остаётся на месте своего
// первого появления. Одинаковые значения могут стоять не рядом — считаем
// все вхождения, а не только соседние.
func collapse(vals []string) []string {
	if len(vals) < 2 {
		return vals
	}
	count := make(map[string]int, len(vals))
	for _, v := range vals {
		count[v]++
	}
	out := make([]string, 0, len(vals))
	seen := make(map[string]bool, len(vals))
	for _, v := range vals {
		if seen[v] {
			continue
		}
		seen[v] = true
		if n := count[v]; n > 1 {
			out = append(out, fmt.Sprintf("%dx %s", n, v))
		} else {
			out = append(out, v)
		}
	}
	return out
}
