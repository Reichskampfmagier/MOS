package wifi

import (
	"image/color"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/godbus/dbus/v5"

	"mos/internal/theme"
)

// Список под верхним блоком. Вкладки — в линии-разделителе над ним,
// ←/→ переключают: available — сети вокруг, known — известные (known.go),
// vpn — подключения WireGuard (vpntab.go), bluetooth — устройства (bttab.go).

// tab — вкладка списка.
type tab int

const (
	tabAvailable tab = iota
	tabKnown
	tabVPN
	tabBT
	nTabs
)

var tabNames = [nTabs]string{"available", "known", "vpn", "bluetooth"}

// netRow — строка вкладки available: сеть вокруг.
type netRow struct {
	path      dbus.ObjectPath
	name      string
	typ       string // open, psk, wep, 8021x — как пишет iwd
	dbm       int
	hasSignal bool
	known     bool
	active    bool // Network.Connected: подключена или подключается
}

// newPass — можно ли дать сети новый пароль вместо сохранённого.
func (r netRow) newPass() bool { return r.known && r.typ == "psk" && !r.active }

// availableRows — сети вокруг интерфейса dev в порядке iwd. Если порядка
// нет (iwd не ответил), — по имени, без сигнала.
func availableRows(snap snapshot, dev dbus.ObjectPath) []netRow {
	row := func(n network) netRow {
		return netRow{path: n.Path, name: n.Name, typ: n.Type, known: n.Known != "", active: n.Connected}
	}
	var rows []netRow
	seen := map[dbus.ObjectPath]bool{}
	for _, o := range snap.Ordered {
		n, ok := snap.Networks[o.Path]
		if !ok || n.Device != dev {
			continue
		}
		r := row(n)
		r.dbm, r.hasSignal = int(o.Signal)/100, true
		rows = append(rows, r)
		seen[o.Path] = true
	}
	var rest []netRow
	for _, n := range snap.Networks {
		if n.Device == dev && !seen[n.Path] {
			rest = append(rest, row(n))
		}
	}
	sort.Slice(rest, func(i, j int) bool { return rest[i].name < rest[j].name })
	return append(rows, rest...)
}

// secLabel — защита сети. По свойствам iwd у сети с паролем (psk) не
// видно, WPA2 это или WPA3, — это знает только диагностика подключённой
// сети. Поэтому psk — «wpa», а у подключённой — точно (wpa2, wpa3).
func secLabel(r netRow, connected bool, d diag, hasDiag bool) string {
	if connected && hasDiag {
		if s := security(d.Security); s != "" {
			return s
		}
	}
	switch r.typ {
	case "psk":
		return "wpa"
	case "8021x":
		return "enterprise"
	}
	return r.typ // open, wep
}

// supported — можно ли подключиться из утилиты: WEP iwd не умеет вовсе,
// корпоративные сети — только заранее настроенные (известные).
func (r netRow) supported() bool {
	return r.typ != "wep" && (r.typ != "8021x" || r.known)
}

// miniLen — длина короткой шкалы сигнала в строке сети.
const miniLen = 5

// miniBar — короткая шкала сигнала: линейная от −90 до −30 dBm, как
// большая, цвет — по качеству (theme.Level): excellent и good — зелёный,
// fair — оранжевый, weak — красный; остаток — тусклый серый (MeterOff).
func miniBar(st theme.Styles, dbm int) []seg {
	n := min(max(int(math.Round(float64(dbm-dbmMin)/float64(dbmMax-dbmMin)*miniLen)), 0), miniLen)
	n = max(n, 1) // сеть видна — хоть одно деление
	return []seg{
		{t: strings.Repeat(theme.GlyphMeter, n), c: st.Level(level(dbm), 4)},
		{t: strings.Repeat(theme.GlyphMeter, miniLen-n), c: st.MeterOff},
	}
}

// fieldKind — что вводится в строке.
type fieldKind int

const (
	fPassword   fieldKind = iota // пароль новой сети
	fHiddenName                  // имя скрытой сети
	fHiddenPass                  // пароль скрытой сети
)

// field — поле ввода в строке списка.
type field struct {
	kind   fieldKind
	path   dbus.ObjectPath // строка, в которой поле (fPassword)
	net    dbus.ObjectPath // сеть, к которой подключаемся (fPassword)
	name   string          // имя сети (fPassword, fHiddenPass)
	text   []rune
	picked time.Time // когда поле выбрали — от этого мигает место ввода
	err    string    // что не так с введённым (пароль короче 8 знаков…)
	again  bool      // новый пароль вместо сохранённого
}

// secret — поле, где знаки скрыты.
func (f *field) secret() bool { return f.kind != fHiddenName }

// wipe затирает введённое: пароль не остаётся в памяти дольше нужного.
func (f *field) wipe() {
	clear(f.text[:cap(f.text)])
	f.text = f.text[:0]
}

// seg — кусок строки своего цвета.
type seg struct {
	t     string
	c     color.Color
	glyph bool        // глиф состояния: в выбранной строке сохраняет свой цвет
	bg    color.Color // свой фон (вопрос у строки); nil — фон строки
	keep  bool        // вопрос или ошибка: место — им первым, сокращается остальное
	tail  bool        // набранное в поле: не влезло — видно конец, где каретка
}

// nameWidth — сколько места имя займёт в столбце имён: не больше nameMax.
func nameWidth(name string) int { return min(lipgloss.Width(theme.Safe(name)), nameMax) }

// nameCell — имя для столбца шириной w. Имя сети приходит из эфира, и в нём
// может быть что угодно: управляющие знаки — «?» (theme.Safe). Настоящее имя
// остаётся в данных — по нему подключаемся.
func nameCell(name string, w int) string {
	name = ansi.Truncate(theme.Safe(name), w, "…")
	return name + strings.Repeat(" ", max(w-lipgloss.Width(name), 0))
}

// fitSegs — тексты кусков для строки шириной w. Весь текст списков проходит
// здесь, поэтому здесь же и последняя защита от управляющих знаков в чужом
// тексте. Не влезает — сначала сокращается набранное в поле (tail, слева),
// потом всё, кроме вопроса и ошибки (keep): Enter подтверждает вопрос, и
// он не должен пропасть за краем. Начало строки — имя, про которое
// спрашивают, — остаётся всегда.
func fitSegs(segs []seg, w int) []string {
	out := make([]string, len(segs))
	total, kept := 0, 0
	for i, s := range segs {
		out[i] = theme.Safe(s.t)
		total += lipgloss.Width(out[i])
		if s.keep {
			kept += lipgloss.Width(out[i])
		}
	}
	for i, s := range segs {
		if n := lipgloss.Width(out[i]); s.tail && total > w && n > 0 {
			cut := min(total-w+1, n) // и знак на «…»
			out[i] = ansi.TruncateLeft(out[i], cut, "…")
			total += lipgloss.Width(out[i]) - n
		}
	}
	if total <= w {
		return out
	}
	rest := max(w-kept, min(w/4, total-kept)) // остальному — что осталось, но не меньше четверти
	kept = w - rest
	for i, s := range segs {
		left := &rest
		if s.keep {
			left = &kept
		}
		out[i] = ansi.Truncate(out[i], max(*left, 0), "…")
		*left -= lipgloss.Width(out[i])
	}
	return out
}

// line собирает строку шириной w из кусков на фоне bg (nil — без фона).
// Выбранная — инверсией.
func line(st theme.Styles, segs []seg, w int, selected bool, bg color.Color) string {
	if selected {
		bg = st.Gray[3]
	}
	var b strings.Builder
	used := 0
	texts := fitSegs(segs, w)
	for i, s := range segs {
		t := texts[i]
		used += lipgloss.Width(t)
		style := lipgloss.NewStyle().Foreground(s.c)
		switch {
		case s.bg != nil:
			style = style.Background(s.bg)
		case bg != nil:
			style = style.Background(bg)
		}
		if selected && !s.glyph {
			style = style.Foreground(st.Bg)
		}
		if t != "" {
			b.WriteString(style.Render(t))
		}
	}
	fill := strings.Repeat(" ", max(w-used, 0))
	if bg != nil {
		fill = lipgloss.NewStyle().Background(bg).Render(fill)
	}
	return b.String() + fill
}

// errSeg — ошибка в строке: место ей — раньше остального.
func errSeg(st theme.Styles, reason string) seg {
	return seg{t: "  " + theme.GlyphError + " " + reason, c: st.Color(theme.Error), keep: true}
}

// askSegs — вопрос у строки («delete?»): подтверждает Enter (CLAUDE.md).
func askSegs(st theme.Styles, question string) []seg {
	return []seg{{t: "  ", keep: true},
		{t: " " + question + " ", c: st.Color(theme.Error), bg: st.Tint[theme.Error], glyph: true, keep: true}}
}

// caretSeg — место ввода: видно всегда.
func caretSeg(st theme.Styles, now, picked time.Time) seg {
	return seg{t: theme.GlyphCaret, c: st.Blink(now, picked), keep: true}
}

// listInput — всё, что нужно для строк списка.
type listInput struct {
	s        status
	d        diag
	hasDiag  bool
	rows     []netRow
	cursor   int // строка списка под курсором; -1 — курсор на radio
	offset   int // первая видимая строка
	visible  int // сколько строк видно
	field    *field
	errs     map[dbus.ObjectPath]string // ошибка в строке
	notes    map[dbus.ObjectPath]string // серая пометка в строке (not supported)
	now      time.Time
	scanning bool // iwd сканирует эфир

	tab    tab
	known  []knownRow
	menu   []menuItem      // меню действий под выбранной строкой; nil — закрыто
	mSel   int             // выбранный пункт меню
	ask    dbus.ObjectPath // строка с вопросом («forget?», «show password?»)
	askAct string          // какое действие ждёт подтверждения: x, p, g
	secret *secretView     // показанный под строкой пароль или QR
	clock  time.Time       // сейчас — для «3d ago»

	vpn vpnData // вкладка vpn
	bt  btData  // вкладка bluetooth

	devs []devRow // выбор адаптера вместо списка; nil — закрыт
	dSel int      // выбранный адаптер
}

// Колонки строки сети.
const (
	nameMax = 24 // самое длинное имя без «…»
	secW    = 10 // «enterprise»
)

// hiddenRow — строка ввода скрытой сети: стоит первой, пока идёт ввод.
func (in listInput) hiddenRow() bool {
	return in.field != nil && in.field.kind != fPassword
}

// count — сколько строк в списке (со строкой скрытой сети).
func (in listInput) count() int {
	switch in.tab {
	case tabKnown:
		return len(in.known)
	case tabVPN:
		if in.vpn.add != nil {
			return 0 // вместо списка — добавление
		}
		return len(in.vpn.confs)
	case tabBT:
		return len(in.bt.rows())
	}
	n := len(in.rows)
	if in.hiddenRow() {
		n++
	}
	return n
}

// listLines — строки списка шириной w.
func listLines(st theme.Styles, in listInput, w int) []string {
	dim := func(t string) []string { return []string{line(st, []seg{{t: "  " + t, c: st.Gray[1]}}, w, false, nil)} }
	switch {
	case in.devs != nil:
		return deviceLines(st, in.devs, in.dSel, w)
	case in.tab == tabVPN:
		return vpnLines(st, in, w)
	case in.tab == tabBT:
		return btLines(st, in, w)
	case in.tab == tabKnown:
		return knownLines(st, in, w, dim)
	case in.s.off():
		return dim("radio is off")
	case !in.s.on():
		return dim("—")
	case in.count() == 0:
		return dim("no networks found")
	}

	nameW := 0
	for _, r := range in.rows {
		nameW = max(nameW, nameWidth(r.name))
	}
	caret := func() seg { return caretSeg(st, in.now, in.field.picked) }
	shown := func(f *field) string {
		if f.secret() {
			return strings.Repeat("•", len(f.text))
		}
		return string(f.text)
	}

	var out []string
	for i := in.offset; i < min(in.count(), in.offset+in.visible); i++ {
		sel := i == in.cursor
		if in.hiddenRow() && i == 0 {
			f := in.field
			segs := []seg{{t: " + ", c: st.Gray[2]}, {t: "hidden network  ", c: st.Gray[1]}}
			if f.kind == fHiddenName {
				segs = append(segs, seg{t: "name ", c: st.Gray[1]}, seg{t: shown(f), c: st.Gray[3], tail: true}, caret())
			} else {
				segs = append(segs, seg{t: f.name + "  ", c: st.Gray[3]}, seg{t: "password ", c: st.Gray[1]},
					seg{t: shown(f), c: st.Gray[3], tail: true}, caret())
				if len(f.text) == 0 && f.err == "" {
					segs = append(segs, seg{t: "  empty — open network", c: st.Gray[0]})
				}
			}
			if f.err != "" {
				segs = append(segs, errSeg(st, f.err))
			}
			out = append(out, line(st, segs, w, sel, nil))
			continue
		}
		ri := i
		if in.hiddenRow() {
			ri--
		}
		out = append(out, netLine(st, in, in.rows[ri], nameW, w, sel))
	}
	return out
}

// knownLines — строки вкладки known и меню под выбранной.
func knownLines(st theme.Styles, in listInput, w int, dim func(string) []string) []string {
	if len(in.known) == 0 {
		return dim("no known networks")
	}
	nameW := 0
	for _, r := range in.known {
		nameW = max(nameW, nameWidth(r.name))
	}
	var out []string
	for i := in.offset; i < min(len(in.known), in.offset+in.visible); i++ {
		out = append(out, knownLine(st, in, in.known[i], nameW, w, i == in.cursor))
		if i == in.cursor && in.menu != nil {
			out = append(out, menuLines(st, in.menu, in.mSel, w)...)
		}
		if in.secret != nil && in.secret.path == in.known[i].path {
			out = append(out, secretLines(st, in.secret, w, in.now)...)
		}
	}
	return out
}

// netLine — строка сети: имя, сигнал, состояние, защита, connected или saved, пометки.
// Фон — по состоянию: подключённая — зелёный, подключается — оранжевый
// (мигает), известная — оранжевый ровный.
//
//	home-5g     ━━━━─ −54  ● wpa3        connected
//	cafe        ━━━── −67    wpa                    ! failed
func netLine(st theme.Styles, in listInput, r netRow, nameW, w int, sel bool) string {
	mine := r.path == in.s.netPath
	connected := mine && in.s.kind == kConnected
	state, glyph := theme.Inactive, " "
	switch {
	case connected:
		state, glyph = theme.Active, theme.GlyphActive
	case mine && in.s.blinking(), r.active:
		state, glyph = theme.Progress, theme.GlyphInactive // подключается — мигает
	case r.known:
		state, glyph = theme.Paused, theme.GlyphInactive
	}
	var bg color.Color
	if state != theme.Inactive {
		bg = st.Tint[state]
	}
	g := seg{t: glyph, c: st.Color(state), glyph: true}
	if in.errs[r.path] != "" {
		g = seg{t: theme.GlyphError, c: st.Color(theme.Error), glyph: true}
	}

	segs := []seg{{t: " " + nameCell(r.name, nameW) + "  ", c: st.Gray[3]}}

	if f := in.field; f != nil && f.kind == fPassword && f.path == r.path {
		return line(st, append(segs, fieldSegs(st, f, in.now)...), w, sel, bg)
	}

	if r.hasSignal {
		segs = append(segs, miniBar(st, r.dbm)...)
		segs = append(segs, seg{t: " " + padLeft(strings.Replace(strconv.Itoa(r.dbm), "-", "−", 1), 3) + "  ", c: st.Gray[1]})
	} else {
		segs = append(segs, seg{t: strings.Repeat(" ", miniLen) + "   —  ", c: st.Gray[1]})
	}
	segs = append(segs, g, seg{t: " "})

	sec := secLabel(r, connected, in.d, in.hasDiag)
	segs = append(segs, seg{t: sec + strings.Repeat(" ", max(secW-lipgloss.Width(sec), 0)) + "  ", c: st.Gray[1]})
	word := ""
	switch {
	case connected:
		word = "connected"
	case r.known:
		word = "saved"
	}
	segs = append(segs, seg{t: word + strings.Repeat(" ", len("connected")-len(word)), c: st.Gray[1]})
	switch {
	case in.errs[r.path] != "":
		segs = append(segs, errSeg(st, in.errs[r.path]))
	case in.notes[r.path] != "":
		segs = append(segs, seg{t: "  " + in.notes[r.path], c: st.Gray[1], keep: true})
	}
	return line(st, segs, w, sel, bg)
}

// fieldSegs — поле пароля в строке сети.
func fieldSegs(st theme.Styles, f *field, now time.Time) []seg {
	label := "password "
	if f.again {
		label = "new password "
	}
	segs := []seg{{t: label, c: st.Gray[1]}, {t: strings.Repeat("•", len(f.text)), c: st.Gray[3], tail: true}, caretSeg(st, now, f.picked)}
	if f.err != "" {
		segs = append(segs, errSeg(st, f.err))
	}
	return segs
}

func padLeft(s string, n int) string { return strings.Repeat(" ", max(n-lipgloss.Width(s), 0)) + s }
