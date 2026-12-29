package main

import (
	"fmt"
	"slices"
	"time"

	"mos/internal/screenspy"
	"mos/internal/theme"
)

// tab — вкладка окна. Номер совпадает с разделом screenspy.Kind (папка,
// автоочистка).
type tab int

const (
	tabShots tab = iota
	tabRecord
	tabReplay
	nTabs
)

var tabNames = [nTabs]string{"screenshots", "recording", "instant replay"}

func (t tab) kind() screenspy.Kind { return screenspy.Kind(t) }

// rowKind — что за строка.
type rowKind int

const (
	rKey       rowKind = iota // горячая клавиша действия
	rFolder                   // папка
	rClean                    // автоочистка папки: off или через сколько дней
	rRecord                   // действие: начать или остановить запись (с вопросом)
	rRecOutput                // монитор записи: focused или имя
	rRecAudio                 // звук записи
	rSign                     // знак записи на экране
	rFPS                      // кадры в секунду
	rBitrate                  // битрейт
	rMonitor                  // повтор монитора: off / on
	rSound                    // звук повтора
	rBuffer                   // длина буфера повтора
)

// row — строка вкладки: что это, на какой вкладке (у кадров, битрейта,
// папки и очистки — своё значение на каждой), какое действие (у клавиш) и
// какой монитор (у строк повтора мониторов).
type row struct {
	kind   rowKind
	tab    tab
	action screenspy.Action
	output string
	line   bool // после строки — линия
}

// name — подпись строки.
func (r row) name() string {
	switch r.kind {
	case rKey:
		return actionNames[r.action]
	case rFolder:
		return "folder"
	case rClean:
		return "auto-clean"
	case rRecord:
		return "recording"
	case rRecOutput:
		return "monitor"
	case rRecAudio, rSound:
		return "audio"
	case rSign:
		return "sign"
	case rFPS:
		return "fps"
	case rBitrate:
		return "bitrate"
	case rMonitor:
		return r.output
	case rBuffer:
		return "buffer"
	}
	return ""
}

var actionNames = map[screenspy.Action]string{
	screenspy.AreaClip:   "area → clipboard",
	screenspy.AreaEdit:   "area → editor",
	screenspy.Full:       "full screen",
	screenspy.RecordOne:  "focused key",
	screenspy.RecordAll:  "all monitors key",
	screenspy.ReplaySave: "save key",
}

// toggle — строка из одного переключателя: Enter переключает сразу (ничего
// не теряется, поэтому без вопроса).
func (r row) toggle() bool {
	return r.kind == rRecAudio || r.kind == rSign || r.kind == rMonitor || r.kind == rSound
}

// tabRows — строки вкладки t; у повтора — по строке на монитор.
func tabRows(t tab, s snapshot) []row {
	folder := []row{{kind: rFolder, tab: t}, {kind: rClean, tab: t, line: true}}
	switch t {
	case tabShots:
		rows := []row{
			{kind: rKey, tab: t, action: screenspy.AreaClip},
			{kind: rKey, tab: t, action: screenspy.AreaEdit},
			{kind: rKey, tab: t, action: screenspy.Full, line: true},
		}
		folder[1].line = false
		return append(rows, folder...)
	case tabRecord:
		rows := []row{
			{kind: rRecord, tab: t},
			{kind: rRecOutput, tab: t},
			{kind: rRecAudio, tab: t},
			{kind: rSign, tab: t, line: true},
			{kind: rFPS, tab: t},
			{kind: rBitrate, tab: t},
		}
		rows = append(rows, folder...)
		return append(rows,
			row{kind: rKey, tab: t, action: screenspy.RecordOne},
			row{kind: rKey, tab: t, action: screenspy.RecordAll},
		)
	}
	var rows []row
	for _, o := range s.replayOutputs() {
		rows = append(rows, row{kind: rMonitor, tab: t, output: o})
	}
	rows = append(rows,
		row{kind: rSound, tab: t, line: true},
		row{kind: rBuffer, tab: t},
		row{kind: rFPS, tab: t},
		row{kind: rBitrate, tab: t},
	)
	rows = append(rows, folder...)
	return append(rows, row{kind: rKey, tab: t, action: screenspy.ReplaySave})
}

// cell — ячейка строки, которую правят: число.
type cell struct {
	digits   int // сколько разрядов
	min, max int
	step     int    // шаг ↑↓
	pre      string // тусклое перед ячейкой
	post     string // тусклое после (единица)
	name     string // что это — в линии вкладок, пока правится
}

// layout — ячейки строки r (у строк, которые правятся в строке).
func layout(r row, s snapshot) []cell {
	switch r.kind {
	case rFPS:
		return []cell{{digits: 3, min: screenspy.MinFPS, max: screenspy.MaxFPS, step: 1, name: "frames per second"}}
	case rBitrate:
		return []cell{{digits: 5, min: screenspy.MinBitrate, max: screenspy.MaxBitrate, step: 1000,
			post: " kbit/s", name: "video bitrate"}}
	case rBuffer:
		n := "how much is kept for saving"
		return []cell{
			{digits: 2, max: screenspy.MaxSeconds / 60, step: 1, post: "m", name: n},
			{digits: 2, max: 59, step: 1, pre: " ", post: "s", name: n},
		}
	}
	return nil
}

// focusedOption — вариант «монитор с фокусом» у записи.
const focusedOption = "focused"

// CleanDays — из чего выбирают автоочистку: 0 — выключена. Как в disktool.
var CleanDays = []int{0, 14, 30, 60}

// picker — открытый выбор строки row (theme.Choice): что ставит каждый
// вариант. Варианты — те, с которыми выбор открыли: мониторы за это время
// могли отключиться.
type picker struct {
	theme.Choice
	row row
	set []func(*screenspy.Settings)
}

func (p *picker) add(key, label string, now bool, set func(*screenspy.Settings)) {
	if now {
		p.Sel = len(p.Items)
	}
	p.Items = append(p.Items, theme.ChoiceItem{Key: key, Label: label})
	p.set = append(p.set, set)
}

// newPicker — выбор у строки r; nil — у неё не выбирают.
func newPicker(r row, s snapshot) *picker {
	p := &picker{row: r}
	switch r.kind {
	case rRecOutput:
		// С фокусом, подключённые, выбранный раньше (если он сейчас
		// отключён) и все.
		now := s.conf.Record.Output
		names := []string{""}
		for _, o := range s.outputs {
			names = append(names, o.Name)
		}
		if now != screenspy.AllOutputs && !slices.Contains(names, now) {
			names = append(names, now)
		}
		for _, o := range append(names, screenspy.AllOutputs) {
			key := ""
			if o == screenspy.AllOutputs {
				key = "a"
			}
			p.add(key, outputName(o), o == now, func(c *screenspy.Settings) { c.Record.Output = o })
		}
	case rClean:
		c := *cleanOf(r.tab, &s.conf)
		days := CleanDays
		if !slices.Contains(days, c.Days) { // своё число из файла настроек или прежних версий
			days = slices.Sorted(slices.Values(append([]int{c.Days}, days...)))
		}
		for _, d := range days {
			key := ""
			if d == 0 {
				key = "o"
			}
			p.add(key, cleanName(screenspy.Clean{Off: d == 0, Days: d}), !c.Off && d == c.Days || c.Off && d == 0,
				func(s *screenspy.Settings) {
					cl := cleanOf(r.tab, s)
					if cl.Off = d == 0; d > 0 {
						cl.Days = d
					}
				})
		}
	default:
		return nil
	}
	return p
}

// outputName — монитор записи: пусто — тот, что с фокусом.
func outputName(o string) string {
	if o == "" {
		return focusedOption
	}
	return o
}

// cleanName — автоочистка словами.
func cleanName(c screenspy.Clean) string {
	switch {
	case c.Off:
		return "off"
	case c.Days == 1:
		return "1 day"
	}
	return fmt.Sprintf("%d days", c.Days)
}

// cleanOf — автоочистка вкладки в настройках c (для правки).
func cleanOf(t tab, c *screenspy.Settings) *screenspy.Clean {
	switch t {
	case tabRecord:
		return &c.Record.Clean
	case tabReplay:
		return &c.Replay.Clean
	}
	return &c.Shots.Clean
}

// values — значения ячеек строки r сейчас.
func values(r row, s snapshot) []int {
	c := s.conf
	switch r.kind {
	case rFPS:
		if r.tab == tabRecord {
			return []int{c.Record.FPS}
		}
		return []int{c.Replay.FPS}
	case rBitrate:
		if r.tab == tabRecord {
			return []int{c.Record.Bitrate}
		}
		return []int{c.Replay.Bitrate}
	case rBuffer:
		return []int{c.Replay.Seconds / 60, c.Replay.Seconds % 60}
	}
	return nil
}

// errBuffer — буфер вне пределов.
var errBuffer = fmt.Errorf("buffer: %d s to %d min", screenspy.MinSeconds, screenspy.MaxSeconds/60)

// apply кладёт значения правки f в настройки c.
func (f *field) apply(c *screenspy.Settings) error {
	r, v := f.row, f.v
	switch r.kind {
	case rFPS:
		if r.tab == tabRecord {
			c.Record.FPS = clamp(v[0], screenspy.MinFPS, screenspy.MaxFPS)
		} else {
			c.Replay.FPS = clamp(v[0], screenspy.MinFPS, screenspy.MaxFPS)
		}
	case rBitrate:
		if r.tab == tabRecord {
			c.Record.Bitrate = clamp(v[0], screenspy.MinBitrate, screenspy.MaxBitrate)
		} else {
			c.Replay.Bitrate = clamp(v[0], screenspy.MinBitrate, screenspy.MaxBitrate)
		}
	case rBuffer:
		sec := v[0]*60 + v[1]
		if sec < screenspy.MinSeconds || sec > screenspy.MaxSeconds {
			return errBuffer
		}
		c.Replay.Seconds = sec
	}
	return nil
}

func clamp(v, lo, hi int) int { return min(max(v, lo), hi) }

// field — строка, которую правят: ←→ — ячейка, ↑↓ — значение, цифры —
// как на табло в clock (первая встаёт в правый разряд, следующие сдвигают
// влево). Enter — сохранить, Esc — отменить.
type field struct {
	row    row
	cells  []cell
	v      []int
	cell   int
	typed  bool
	picked time.Time // когда выбрали ячейку: она коротко гаснет (theme.Blink)
}

func newField(r row, s snapshot) *field {
	return &field{row: r, cells: layout(r, s), v: values(r, s), picked: time.Now()}
}

func (f *field) cur() cell { return f.cells[f.cell] }

func (f *field) move(d int) {
	c := clamp(f.cell+d, 0, len(f.cells)-1)
	if c != f.cell {
		f.picked = time.Now()
	}
	f.cell, f.typed = c, false
}

func (f *field) step(d int) {
	f.typed = false
	c := f.cur()
	f.v[f.cell] = clamp(f.v[f.cell]+d*max(c.step, 1), c.min, c.max)
}

func (f *field) digit(d int) {
	c := f.cur()
	v := d
	if f.typed {
		p := 1
		for range c.digits {
			p *= 10
		}
		v = (f.v[f.cell]*10 + d) % p
	}
	f.v[f.cell] = min(v, c.max)
	f.typed = true
}
