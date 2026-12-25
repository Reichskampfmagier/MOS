package main

// layout.go — раскладка сводки под размер терминала. Места вдоволь —
// серафим (или миниатюра) слева, пары в две колонки, черты между блоками.
// Тесно — по очереди: картинка меньше, без черт, без картинки, пары друг
// под другом; длинные значения переносятся. Не влезло и так — столбик
// прокручивается.

import (
	"bytes"
	"fmt"
	"image/png"
	"slices"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"magicos/internal/logo"
	"magicos/internal/theme"
)

// minArt — уже этого картинка не нужна: лучше отдать место тексту.
const minArt = 16

// layout — раскладка под место w×h: всё, что нужно кадру.
type layout struct {
	w, h    int         // место под тело; 0 — не ограничено
	aw      int         // ширина картинки слева; 0 — её нет
	artRows int         // высота серафима
	colW    int         // ширина столбика (места нет предела — самой широкой строки)
	ruleW   int         // ширина черт: блока пар
	text    [2][]string // столбики вкладок
	cols    int         // место тела обеих вкладок: ширина и высота
	rows    int
	mini    miniPlaced // миниатюра: место, масштаб и ключ картинки
	miniS   float64
	miniKey string
}

// relayout — раскладка под нынешние данные и размер.
func (m model) relayout() model {
	m.lay = m.layoutFor(m.area())
	m.stale = false
	m.top = min(m.top, m.overflow())
	return m
}

func (m model) layoutFor(w, h int) layout {
	// Как вышло бы без ограничений: от высоты сводки — рост серафима, от
	// ширины — сколько ему остаётся места.
	pairW := m.pairWidth()
	natural := m.systemText(0, pairW, true)
	aw, artRows := 0, len(natural)
	if h > 0 {
		artRows = min(artRows, h)
	}
	if artRows > 0 && theme.GraphicsOK() {
		cw, ch := cellSize()
		full := logo.SeraphimCols(artRows, cw, ch)
		// Сначала — чтобы влезла и самая длинная строка, иначе — хотя бы
		// блок пар: длинные строки перенесутся.
		for _, need := range []int{widest(natural), pairW} {
			room := full
			if w > 0 {
				room = min(full, w-2-need)
			}
			if room == full || room >= minArt {
				aw = room
				break
			}
		}
		for artRows > 0 && logo.SeraphimCols(artRows, cw, ch) > aw {
			artRows--
		}
		if artRows > 0 {
			aw = logo.SeraphimCols(artRows, cw, ch) // без растяжения
		} else {
			aw = 0
		}
	}

	var l layout
	for _, try := range []struct{ art, rules bool }{{true, true}, {true, false}, {false, true}, {false, false}} {
		l = layout{w: w, h: h}
		if try.art {
			l.aw, l.artRows = aw, artRows
		}
		if w > 0 {
			l.colW = max(w-l.aw-2, 1)
		}
		l.text = [2][]string{m.systemText(l.colW, pairW, try.rules), m.hardwareText(l.colW, pairW, try.rules)}
		if h <= 0 || max(len(l.text[0]), len(l.text[1])) <= h {
			break
		}
	}
	l.ruleW = pairW
	if w <= 0 {
		l.colW = max(widest(l.text[0]), widest(l.text[1]))
	} else {
		l.ruleW = min(pairW, l.colW)
	}
	m.placeMini(&l)
	l.cols = l.aw + 2 + max(widest(l.text[0]), widest(l.text[1]))
	l.rows = max(len(l.text[0]), l.artRows, len(l.text[1]), l.mini.rows)
	if h > 0 {
		l.rows = min(l.rows, h)
	}
	return l
}

func widest(lines []string) int {
	w := 0
	for _, l := range lines {
		w = max(w, lipgloss.Width(l))
	}
	return w
}

// placeMini — миниатюра на месте картинки: в [0, aw), шире — столбик
// справа сдвинулся бы. В окне она не выше сводки: окно — по высоте вкладки
// system, и на ней не остаётся пустот сверху и снизу. Масштаб и
// конфигурация в ключе: два масштаба с одинаковым числом клеток — разные
// картинки.
func (m model) placeMini(l *layout) {
	if l.aw <= 0 {
		return
	}
	cw, ch := cellSize()
	rows := l.h
	if m.window && (rows <= 0 || rows > len(l.text[0])) {
		rows = len(l.text[0])
	}
	l.mini, l.miniS = miniGeomFor(m.mini, l.aw, rows, cw, ch)
	if l.mini.cols > 0 {
		l.miniKey = fmt.Sprintf("%dx%d@%dx%d@%.4f@%v", l.mini.cols, l.mini.rows, cw, ch, l.miniS, m.mini)
	}
}

// overflow — на сколько строк столбик текущей вкладки выше места.
func (m model) overflow() int {
	if m.lay.h <= 0 {
		return 0
	}
	return max(len(m.lay.text[m.tab])-m.lay.h, 0)
}

// bodyLines — тело сводки без верхней и нижней линий: вкладка system
// (серафим и столбик сводки) или hardware (миниатюра и столбик железа), а
// пока зажата h — сетка подсказок. Одно и то же в строчной форме и в окне.
func (m model) bodyLines() []string {
	l := m.lay
	text := l.text[m.tab]
	var art []string
	pad, top, rows := 0, 0, 0
	if _, fits := m.hintBar(); m.help && !fits {
		text = m.st.HintGrid(m.hints(), max(l.colW, 1))
		if l.h > 0 {
			text = text[:min(len(text), l.h)]
		}
		rows = len(text)
		if m.window {
			rows = max(rows, l.rows) // сетка встаёт на место сводки
		}
	} else {
		if m.overflow() > 0 {
			text = text[m.top : m.top+l.h]
		}
		rows = len(text)
		if m.tab == 0 {
			// Серафим: в kitty картинка (kitty-заполнители), без поддержки
			// картинок пусто (решение автора).
			art = m.seraphimLines()
		} else {
			// Миниатюра — в центре места [0, aw) и по центру правых строк
			// (решение автора), а в окне — посередине места тела
			// (решение автора 2026-12-11): столбик бывает ниже места, и
			// тогда она не съезжает вверх вслед за ним.
			art = m.miniLines()
			pad = max((l.aw-l.mini.cols)/2, 0)
			if m.window {
				rows = max(rows, l.rows)
			}
		}
		top = max((rows-len(art))/2, 0)
		rows = max(rows, len(art)+top)
	}
	out := make([]string, 0, rows)
	for i := range rows {
		// Одинаковый отступ у всех строк: ключи столбика — в одной
		// колонке на обеих вкладках. Ширина картинки остаётся за ней и до
		// того, как она пришла.
		left := ""
		if j := i - top; j >= 0 && j < len(art) {
			left = strings.Repeat(" ", pad) + art[j]
		}
		s := left + strings.Repeat(" ", max(l.aw-lipgloss.Width(left), 0)) + "  "
		if i < len(text) {
			s += text[i]
		}
		if l.w > 0 {
			s = ansi.Truncate(s, l.w, "…")
		}
		out = append(out, s)
	}
	return out
}

// ── Столбики ─────────────────────────────────────────────────────────────

// flow — слова (уже окрашенные) строкой через пробел; не влезают в w —
// дальше на новой строке с отступом. Слово шире строки режется. w = 0 —
// места сколько угодно.
func flow(words []string, w int) []string {
	one := strings.Join(words, " ")
	if w <= 0 || lipgloss.Width(one) <= w {
		return []string{one}
	}
	indent := "  "
	if w < 8 {
		indent = ""
	}
	var out []string
	line, bare := "", true // bare — в строке ещё нет слов
	for _, s := range words {
		for s != "" {
			sep := " "
			if bare {
				sep = ""
			}
			room := w - lipgloss.Width(line) - len(sep)
			sw := lipgloss.Width(s)
			if sw <= room {
				line, bare = line+sep+s, false
				break
			}
			if bare {
				part := ansi.Cut(s, 0, room)
				if lipgloss.Width(part) == 0 {
					part, sw = s, room // знак шире строки — делить нечего
				}
				line, s = line+part, ansi.Cut(s, room, sw)
				if sw == room {
					s = ""
				}
			}
			out = append(out, line)
			line, bare = indent, true
		}
	}
	if !bare {
		out = append(out, line)
	}
	return out
}

// words — слова значения стилем st; «·» остаётся в конце строки, а не
// начинает новую.
func words(val string, st lipgloss.Style) []string {
	var out []string
	for _, f := range strings.Fields(val) {
		if f == "·" && len(out) > 0 {
			out[len(out)-1] += " ·"
			continue
		}
		out = append(out, f)
	}
	for i, f := range out {
		out[i] = st.Render(f)
	}
	return out
}

// keyStyle — ключ столбика: акцентом, значение ярче (решение автора).
func (m model) keyStyle() lipgloss.Style { return lipgloss.NewStyle().Foreground(m.st.Accent) }

// entryLines — строка «ключ: значение» шириной не больше w: у диска — со
// шкалой, у сети — с глифом состояния.
func (m model) entryLines(key string, e entry, w int) []string {
	out := []string{m.keyStyle().Render(e.key + ":")}
	switch key {
	case "disk":
		out = append(out, diskWords(m.st, e)...)
	case "wifi", "ethernet":
		out = append(out, netWords(m.st, e.val)...)
	default:
		out = append(out, words(e.val, m.st.Row)...)
	}
	return flow(out, w)
}

// block — строки одного блока столбика; блоки разделены чертами.
type block struct {
	id   int
	rows []string
}

// joinBlocks — столбик из строк по порядку: на смене блока — черта. В
// начале и в конце черты нет: их место занимают линии рамки (иначе были бы
// две черты подряд). rule = "" — без черт.
func joinBlocks(blocks []block, rule string) []string {
	var out []string
	prev := -1
	for _, b := range blocks {
		if len(b.rows) == 0 {
			continue
		}
		if prev >= 0 && b.id != prev && rule != "" {
			out = append(out, rule)
		}
		prev = b.id
		out = append(out, b.rows...)
	}
	return out
}

// rule — черта между блоками: по ширине блока пар, а не терминала — она
// ограничивает содержимое, а не уходит до края. "" — черт нет.
func (m model) rule(w, pairW int, on bool) string {
	if w > 0 {
		pairW = min(pairW, w)
	}
	if !on || pairW <= 0 {
		return ""
	}
	return m.st.FrameLine(pairW)
}

// Ключи адресной строки и блока пар: в остальные строки они не попадают.
var (
	addressKeys = []string{"who", "os", "arch"}
	pairKeys    = [][2]string{
		{"kernel", "shell"},
		{"uptime", "terminal"},
		{"packages", "wm"},
		{"layout", "timezone"},
	}
)

// systemText — столбик первой вкладки, блоками через черту (решение
// автора): адресная строка («кто и где» слева, система · архитектура
// справа), блок пар (две пары в строке, колонки выровнены; тесно — друг под
// другом), остальные строки: диски, сеть (wifi и ethernet), остальное
// (display, battery). w — ширина столбика (0 — любая), pairW — ширина блока
// пар в две колонки.
func (m model) systemText(w, pairW int, rules bool) []string {
	blocks := []block{{0, m.addressLines(w, pairW)}, {1, m.pairLines(w, pairW)}}
	taken := slices.Clone(addressKeys)
	for _, p := range pairKeys {
		taken = append(taken, p[0], p[1])
	}
	for _, r := range m.rows {
		if r.tab != 0 || slices.Contains(taken, r.key) {
			continue
		}
		id := 4 // display, battery
		switch r.key {
		case "disk":
			id = 2
		case "wifi", "ethernet":
			id = 3
		}
		for _, e := range r.rows {
			blocks = append(blocks, block{id, m.entryLines(r.key, e, w)})
		}
	}
	return joinBlocks(blocks, m.rule(w, pairW, rules))
}

// hardwareText — столбик железа, блоки (hwBlock) — через черту.
func (m model) hardwareText(w, pairW int, rules bool) []string {
	var blocks []block
	for _, r := range m.rows {
		if r.tab != 1 {
			continue
		}
		for _, e := range r.rows {
			blocks = append(blocks, block{hwBlock(r.key), m.entryLines(r.key, e, w)})
		}
	}
	return joinBlocks(blocks, m.rule(w, pairW, rules))
}

// first — первое значение ряда key; "" — его нет.
func (m model) first(key string) string {
	for _, r := range m.rows {
		if r.key == key && len(r.rows) > 0 {
			return r.rows[0].val
		}
	}
	return ""
}

// addressLines — адресная строка: «user@host» слева, справа — ключ
// «operating system:» и система · архитектура (решение автора 2026-12-11),
// до конца блока пар. Рядом не помещаются — друг под другом.
func (m model) addressLines(w, pairW int) []string {
	key := m.keyStyle()
	user, host, both := strings.Cut(m.first("who"), "@")
	left := key.Render(user)
	if both {
		left += m.st.Row.Render("@") + key.Render(host)
	}
	var where []string
	for _, k := range addressKeys[1:] {
		if v := m.first(k); v != "" {
			where = append(where, v)
		}
	}
	right := append([]string{key.Render("operating system:")}, words(strings.Join(where, " · "), m.st.Row)...)
	switch {
	case user == "" && len(where) == 0:
		return nil
	case len(where) == 0:
		return flow([]string{left}, w)
	case user == "":
		return flow(right, w)
	}
	one := strings.Join(right, " ")
	used := lipgloss.Width(left) + lipgloss.Width(one)
	if w > 0 {
		if used+2 > w {
			return append(flow([]string{left}, w), flow(right, w)...)
		}
		pairW = min(pairW, w)
	}
	return []string{left + strings.Repeat(" ", max(pairW-used, 2)) + one}
}

// pairCell — ячейка блока пар «ключ: значение»; нет значения — пусто.
func (m model) pairCell(key string, w int) []string {
	v := m.first(key)
	if v == "" {
		return nil
	}
	return m.entryLines(key, entry{key: key, val: v, pct: noMeter}, w)
}

// pairWidths — ширина левой колонки блока пар (по самой широкой ячейке) и
// правой.
func (m model) pairWidths() (left, right int) {
	for _, p := range pairKeys {
		left = max(left, widest(m.pairCell(p[0], 0)))
		right = max(right, widest(m.pairCell(p[1], 0)))
	}
	return left, right
}

// pairWidth — ширина блока пар в две колонки. По ней — черты, верхняя линия
// с заголовком и нижняя с подсказками. 0 — блок пуст.
func (m model) pairWidth() int {
	l, r := m.pairWidths()
	if l+r == 0 {
		return 0
	}
	return l + 2 + r
}

// pairLines — блок пар: левая ячейка выровнена по самой широкой, правая
// колонка встаёт в одну линию. Две колонки шире w — пары друг под другом.
func (m model) pairLines(w, pairW int) []string {
	var out []string
	lw, _ := m.pairWidths()
	for _, p := range pairKeys {
		if w > 0 && pairW > w {
			out = append(out, m.pairCell(p[0], w)...)
			out = append(out, m.pairCell(p[1], w)...)
			continue
		}
		l, r := strings.Join(m.pairCell(p[0], 0), ""), strings.Join(m.pairCell(p[1], 0), "")
		if l == "" && r == "" {
			continue // нет данных — нет строки
		}
		out = append(out, l+strings.Repeat(" ", lw-lipgloss.Width(l)+2)+r)
	}
	return out
}

// hwBlock — номер блока строки железа: черта ставится на смене блока
// (решение автора). Блоки: 0 — плата (board, bios), 1 — cpu (cpu, cpu
// freq, cpu temp), 2 — gpu, 3 — память (memory, dimm), 4 — диски
// (drives). Неизвестный ключ — блок 0: черта перед первым блоком не
// ставится, лишний разрыв не появится.
func hwBlock(key string) int {
	switch key {
	case "cpu", "cpu freq", "cpu temp":
		return 1
	case "gpu":
		return 2
	case "memory", "dimm":
		return 3
	case "drives":
		return 4
	default:
		return 0
	}
}

// netState — состояние сети по слову-состоянию в значении: подключено
// или есть носитель — зелёный (Active), выключено осознанно — красный
// (Off), остальное (idle, down, неизвестное) — неактивно (Inactive).
func netState(word string) theme.State {
	switch word {
	case "connected", "up":
		return theme.Active
	case "off":
		return theme.Off
	default:
		return theme.Inactive
	}
}

// netWords — значение строки сети: «слово-состояние остаток» превращается
// в глиф состояния цветом плюс остаток текстом («● wlan0 …», «×», «○»).
// Слов-состояния из info.go: connected/idle/off (Wi-Fi через iwd),
// up/down (проводные интерфейсы).
func netWords(st theme.Styles, v string) []string {
	word, rest, _ := strings.Cut(v, " ")
	return append([]string{st.Glyph(netState(word))}, words(rest, st.Row)...)
}

// diskWords — значение диска «61G / 76G»: текст объёма плюс шкала — 10
// ячеек 🬋 (GlyphMeter): полоса посередине высоты знака, kitty рисует её
// сама, поэтому шкала стоит ровно по центру строки. Заполнено по проценту
// (meterLit), цвет — по порогам занятого (diskZone: зелёный ниже 75 %,
// оранжевый от 75, красный от 90). Пустые ячейки — MeterOff. Доля
// неизвестна — просто текст.
func diskWords(st theme.Styles, e entry) []string {
	out := []string{st.Row.Render(e.val)}
	if e.pct < 0 {
		return out
	}
	lit := meterLit(e.pct)
	on := lipgloss.NewStyle().Foreground(st.Color(diskZone(e.pct)))
	off := lipgloss.NewStyle().Foreground(st.MeterOff)
	return append(out, on.Render(strings.Repeat(theme.GlyphMeter, lit))+
		off.Render(strings.Repeat(theme.GlyphMeter, meterDiv-lit)))
}

// meterLit — сколько ячеек шкалы занято при pct процентах: по одной за
// каждые 100/meterDiv процентов, начатая ячейка уже считается занятой
// (как cloudCells в map). Округление вверх, в целых.
func meterLit(pct int) int {
	if pct <= 0 {
		return 0
	}
	return min((pct*meterDiv+99)/100, meterDiv)
}

// diskZone — состояние диска по занятому месту: пороги 75/90 — зелёный
// (Active) ниже 75 %, оранжевый (Paused) от 75, красный (Alert) от 90.
// Свои пороги, не Level: у диска «много» — от 75 %.
func diskZone(pct int) theme.State {
	switch {
	case pct >= 90:
		return theme.Alert
	case pct >= 75:
		return theme.Paused
	default:
		return theme.Active
	}
}

// meterDiv — делений в шкале занятого места.
const meterDiv = 10

// ── Картинки ─────────────────────────────────────────────────────────────

// cellSize — размер клетки терминала в пикселях; терминал не сообщил —
// клетка примерно вдвое выше ширины (1×2). Переменная — чтобы тесты
// считали картинки с настоящей клеткой: под go test размера нет.
var cellSize = func() (int, int) {
	cw, ch := theme.CellSize()
	if cw <= 0 || ch <= 0 {
		return 1, 2
	}
	return cw, ch
}

// seraphimKey — ключ картинки серафима под нынешний блок.
func (m model) seraphimKey() string {
	cw, ch := cellSize()
	return fmt.Sprintf("%dx%d@%dx%d", m.lay.aw, m.lay.artRows, cw, ch)
}

// seraphimSpec — картинка серафима под нынешний блок (без растяжения:
// ширина блока — из SeraphimCols). ok — блоку есть место и терминал умеет
// картинки.
func (m model) seraphimSpec() (theme.PicSpec, bool) {
	cols, rows := m.lay.aw, m.lay.artRows
	if cols <= 0 || rows <= 0 || !theme.GraphicsOK() {
		return theme.PicSpec{}, false
	}
	cw, ch := cellSize()
	return theme.PicSpec{Key: m.seraphimKey(), Cols: cols, Rows: rows, Draw: func() []byte {
		var b bytes.Buffer
		png.Encode(&b, logo.Seraphim(cols, cw, rows, ch))
		return b.Bytes()
	}}, true
}

// seraphimLines — левый блок: строки ячеек-заполнителей картинки (kitty);
// картинка ещё не пришла — пустые строки, её нет — ничего.
func (m model) seraphimLines() []string {
	if _, ok := m.seraphimSpec(); !ok {
		return nil
	}
	id := m.pics.View(m.seraphimKey())
	lines := make([]string, m.lay.artRows)
	for r := range lines {
		if id != 0 {
			lines[r] = theme.PlaceholderRow(id, r, m.lay.aw)
		}
	}
	return lines
}

// miniGeomFor — масштаб и область заполнителей с полями подписей
// (miniPlace) для места maxCols×maxRows клеток (не больше нуля — сторона
// не ограничена). Два ограничения масштаба (решение автора 2026-12-10):
// след маленькой платы на один сокет — большая плата (больше сокетов или
// комплектующих) сжимается примерно до её места; и место минус поля
// подписей. Плате остаётся меньше miniMinCols клеток — подписи прячутся.
func miniGeomFor(c MiniConfig, maxCols, maxRows, cw, ch int) (miniPlaced, float64) {
	W, H := miniSize(c)
	if W <= 0 || H <= 0 {
		return miniPlaced{}, 0
	}
	// Маленькая плата: эта же конфигурация, но на один сокет — цель
	// по месту; комплектующие остаются, меняется только число сокетов.
	ref := c
	ref.Sockets = 1
	refW, refH := miniSize(ref)
	s := miniScale(W, H, refW, refH)
	labels := miniLabels(c)
	lc, rc := miniMargins(labels)
	availW := maxCols - lc - rc
	if maxCols > 0 && availW < miniMinCols {
		labels, availW = nil, maxCols
	}
	// Подписи над платой и под ней добавляют строки: не влезло — плата
	// мельче, а совсем мелкой подписи не нужны.
	for r := maxRows; ; r-- {
		sr := min(s, miniScale(W, H, availW*cw, r*ch))
		p := miniPlace(c, labels, sr, cw, ch)
		if maxRows <= 0 || p.rows <= maxRows {
			return p, sr
		}
		if r <= maxRows/2 {
			sr = min(s, miniScale(W, H, maxCols*cw, maxRows*ch))
			return miniPlace(c, nil, sr, cw, ch), sr
		}
	}
}

// miniSpec — картинка миниатюры под нынешнюю конфигурацию: холст ровно
// cols*cw × rows*ch (масштаб 1:1 с областью заполнителей), миниатюра
// нарисована в масштабе из placeMini, с линиями подписей. ok — ей есть
// место и терминал умеет картинки.
func (m model) miniSpec() (theme.PicSpec, bool) {
	p, s := m.lay.mini, m.lay.miniS
	if !theme.GraphicsOK() || p.cols <= 0 || p.rows <= 0 {
		return theme.PicSpec{}, false
	}
	cw, ch := cellSize()
	return theme.PicSpec{Key: m.lay.miniKey, Cols: p.cols, Rows: p.rows, Draw: func() []byte {
		return miniPNG(m.mini, m.st.Palette, p, cw, ch, s)
	}}, true
}

// miniLines — блок миниатюры: строки ячеек-заполнителей картинки
// миниатюры (kitty), а в клетках подписей — текст подписи; или пусто.
// Пока картинка не пришла, строки пустые: подписи без линий не
// показываются.
func (m model) miniLines() []string {
	if _, ok := m.miniSpec(); !ok {
		return nil
	}
	p := m.lay.mini
	id := m.miniPics.View(m.lay.miniKey)
	lines := make([]string, p.rows)
	if id == 0 {
		return lines
	}
	text := lipgloss.NewStyle().Foreground(m.st.Gray[2])
	for r := range lines {
		lines[r] = miniRow(id, r, p, text)
	}
	return lines
}

// miniRow — строка r области миниатюры: заполнители картинки id, а в
// клетках подписей этой строки — их текст стилем text.
func miniRow(id uint32, r int, p miniPlaced, text lipgloss.Style) string {
	var row []placedLabel
	for _, l := range p.labels {
		if l.row == r {
			row = append(row, l)
		}
	}
	slices.SortFunc(row, func(a, b placedLabel) int { return a.col - b.col })
	var b strings.Builder
	at := 0
	for _, l := range row {
		b.WriteString(theme.PlaceholderCells(id, r, at, l.col))
		b.WriteString(text.Render(l.text))
		at = l.col + len(l.text)
	}
	b.WriteString(theme.PlaceholderCells(id, r, at, p.cols))
	return b.String()
}
