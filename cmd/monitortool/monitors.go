package main

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
)

// mode — разрешение и частоты, на которых монитор его умеет (в мГц, как у sway).
type mode struct {
	W, H  int
	Rates []int
}

// monitor — подключённый монитор: что он за устройство и что умеет.
type monitor struct {
	ID      string // модель и серийный номер: по ним монитор узнаётся
	Ref     string // как его называть sway
	Name    string
	Output  string // разъём: DP-1
	WidthMM int    // ширина экрана, для масштаба по плотности
	Builtin bool   // встроен в ноутбук
	Modes   []mode // первое разрешение и первая его частота — рекомендованные
	Fixed   bool   // режим один, менять его нельзя (виртуальный монитор)

	HasBright, HasVRR, HasHDR bool
}

// config — настройки одного монитора в наборе. Сравнивается целиком.
type config struct {
	On     bool    `json:"on"`
	W      int     `json:"w"`
	H      int     `json:"h"`
	Rate   int     `json:"rate"`
	Scale  float64 `json:"scale"`
	Rot    int     `json:"rot"`            // градусы: 0, 90, 180, 270
	Flip   bool    `json:"flip,omitempty"` // отражён: так бывает только из чужих настроек
	Bright int     `json:"-"`              // проценты; её помнит сам монитор
	Pos    rect    `json:"pos"`

	VRR     bool `json:"vrr,omitempty"`
	HDR     bool `json:"hdr,omitempty"`
	Ten     bool `json:"ten,omitempty"`
	Tearing bool `json:"tearing,omitempty"`
}

// monitorSet — набор мониторов со своей конфигурацией.
type monitorSet struct {
	Name   string // подпись набора в макете
	Mons   []monitor
	Conf   []config         // по Mons
	Blocks map[blockKey]int // выбранные блоки столов
}

// Шаги настроек.
const (
	BrightStep = 5
	BrightMin  = 5
	// ScaleDPI — плотность, при которой масштаб 1: 27" 4K получает 1.5.
	ScaleDPI = 108
)

var (
	scales    = []float64{1, 1.25, 1.5, 1.75, 2, 2.5, 3}
	rotations = []int{0, 90, 180, 270}
)

// bestScale — масштаб по плотности пикселей.
func (mon monitor) bestScale() float64 {
	if mon.WidthMM <= 0 || len(mon.Modes) == 0 {
		return 1
	}
	want := float64(mon.Modes[0].W) / (float64(mon.WidthMM) / 25.4) / ScaleDPI
	best := scales[0]
	for _, s := range scales {
		if math.Abs(s-want) < math.Abs(best-want) {
			best = s
		}
	}
	return best
}

// recommended — настройки незнакомого монитора.
func (mon monitor) recommended() config {
	m := mon.Modes[0]
	return config{On: true, W: m.W, H: m.H, Rate: m.Rates[0], Scale: mon.bestScale(), Bright: 70}
}

// rates — частоты разрешения w×h.
func (mon monitor) rates(w, h int) []int {
	for _, m := range mon.Modes {
		if m.W == w && m.H == h {
			return m.Rates
		}
	}
	return nil
}

// nearestRate — частота нового разрешения, ближайшая к прежней.
func nearestRate(rates []int, was int) int {
	abs := func(n int) int { return max(n, -n) }
	return slices.MinFunc(rates, func(a, b int) int { return abs(a-was) - abs(b-was) })
}

// size — сколько места монитор занимает рядом с другими: с масштабом и поворотом.
func (c config) size() (w, h int) {
	w = int(float32(c.W) / float32(c.Scale)) // дробное sway отбрасывает
	h = int(float32(c.H) / float32(c.Scale))
	if c.Rot == 90 || c.Rot == 270 {
		w, h = h, w
	}
	return w, h
}

// on — сколько мониторов включено.
func (s monitorSet) on() int {
	n := 0
	for _, c := range s.Conf {
		if c.On {
			n++
		}
	}
	return n
}

// places — где стоят включённые мониторы.
func (s monitorSet) places() places {
	p := places{}
	for i, c := range s.Conf {
		if c.On {
			p[i] = c.Pos
		}
	}
	return p
}

// setPlaces ставит мониторы на места p.
func (s *monitorSet) setPlaces(p places) {
	for i, r := range p.normal() {
		s.Conf[i].Pos = r
	}
}

// refit — после смены размера, поворота или числа включённых: соседи
// остаются соседями, вплотную. Только что включённый встаёт справа.
func (s *monitorSet) refit(was places) {
	sizes := map[int][2]int{}
	for i, c := range s.Conf {
		if c.On {
			w, h := c.size()
			sizes[i] = [2]int{w, h}
		}
	}
	s.setPlaces(was.resize(sizes))
}

func (c config) resText() string { return fmt.Sprintf("%d×%d", c.W, c.H) }

func rateText(mhz int) string {
	if mhz <= 0 {
		return "—"
	}
	return strings.TrimSuffix(strings.TrimRight(fmt.Sprintf("%.2f", float64(mhz)/1000), "0"), ".") + " Hz"
}

// scaleText — не длиннее четырёх знаков после точки: sway хранит масштаб
// коротким числом и отдаёт 1.2 как 1.2000000476837158.
func scaleText(s float64) string {
	return strconv.FormatFloat(math.Round(s*10000)/10000, 'f', -1, 64)
}

func rotText(deg int) string {
	if deg == 0 {
		return "normal"
	}
	return strconv.Itoa(deg) + "°"
}

func (c config) rotText() string {
	if c.Flip && c.Rot == 0 {
		return "flipped"
	}
	if c.Flip {
		return "flip " + rotText(c.Rot)
	}
	return rotText(c.Rot)
}

// newSet — набор, которого ещё не было: все включены, слева направо.
func newSet(name string, mons ...monitor) monitorSet {
	s := monitorSet{Name: name, Mons: mons, Blocks: map[blockKey]int{}}
	for _, mon := range mons {
		s.Conf = append(s.Conf, mon.recommended())
	}
	s.refit(places{})
	return s
}

// mockSets — выдуманные наборы макета (-md).
func mockSets() []monitorSet {
	laptop := monitor{ID: "BOE 0x0A9D", Name: "Built-in monitor", Output: "eDP-1", WidthMM: 302, HasBright: true, HasVRR: true, Modes: []mode{
		{2880, 1800, []int{120000, 60000}},
		{1920, 1200, []int{120000, 60000}},
		{1440, 900, []int{60000}},
	}}
	dell := monitor{ID: "Dell U2720Q 8K2X", Name: "Dell U2720Q", Output: "DP-1", WidthMM: 597, HasBright: true, HasHDR: true, Modes: []mode{
		{3840, 2160, []int{60000, 30000}},
		{2560, 1440, []int{59951}},
		{1920, 1080, []int{60000, 59940, 50000}},
		{1680, 1050, []int{59954}},
		{1280, 720, []int{60000, 50000}},
	}}
	asus := monitor{ID: "ASUS VG27A 1193", Name: "ASUS VG27AQ", Output: "DP-2", WidthMM: 597, HasBright: true, HasVRR: true, HasHDR: true, Modes: []mode{
		{2560, 1440, []int{165000, 144000, 120000, 59951}},
		{1920, 1080, []int{144000, 120000, 60000}},
		{1280, 720, []int{60000}},
	}}
	lg := monitor{ID: "LG 24MP88 77", Name: "LG 24MP88", Output: "HDMI-A-1", WidthMM: 527, Modes: []mode{
		{1920, 1080, []int{60000, 74973, 50000}},
		{1600, 900, []int{60000}},
		{1280, 720, []int{60000}},
	}}
	three := newSet("three monitors", asus, dell, lg)
	was := three.places()
	three.Conf[2].Rot = 90
	three.refit(was)
	return []monitorSet{
		newSet("one monitor", dell),
		newSet("laptop with a monitor", laptop, dell),
		three,
		newSet("no brightness, no hdr", lg),
	}
}
