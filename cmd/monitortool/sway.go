package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"mos/internal/theme"
)

// Мониторы ведёт sway: здесь — что он о них говорит и команды ему.

// swayWait — сколько ждать ответа sway: смена режима бывает небыстрой.
const swayWait = 10 * time.Second

// swayOutput — нужное из get_outputs.
type swayOutput struct {
	Name       string `json:"name"`
	Make       string `json:"make"`
	Model      string `json:"model"`
	Serial     string `json:"serial"`
	NonDesktop bool   `json:"non_desktop"` // шлем и подобное: не монитор
	Active     bool   `json:"active"`
	Focused    bool   `json:"focused"`
	Rect       struct {
		X int `json:"x"`
		Y int `json:"y"`
	} `json:"rect"`
	Scale     float64    `json:"scale"`
	Transform string     `json:"transform"`
	VRR       string     `json:"adaptive_sync_status"`
	HDR       bool       `json:"hdr"`
	Tearing   bool       `json:"allow_tearing"`
	Modes     []swayMode `json:"modes"`
	Mode      *swayMode  `json:"current_mode"`
	Workspace string     `json:"current_workspace"`
	Features  struct {
		VRR bool `json:"adaptive_sync"`
		HDR bool `json:"hdr"`
	} `json:"features"`
}

type swayMode struct {
	W    int `json:"width"`
	H    int `json:"height"`
	Rate int `json:"refresh"`
}

// swayWorkspace — нужное из get_workspaces.
type swayWorkspace struct {
	Num     int    `json:"num"`
	Name    string `json:"name"`
	Output  string `json:"output"`
	Visible bool   `json:"visible"`
	Focused bool   `json:"focused"`
}

// runSway запускает swaymsg; переменная — для тестов.
var runSway = func(args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), swayWait)
	defer cancel()
	return exec.CommandContext(ctx, "swaymsg", append([]string{"-r"}, args...)...).Output()
}

func swayGet(what string, into any) error {
	b, err := runSway("-t", what)
	if err != nil {
		return errors.New("sway is not running")
	}
	return json.Unmarshal(b, into)
}

// swaymsg отправляет команды sway одним запуском. Не прошла одна — sway
// всё равно выполняет остальные.
func swaymsg(cmds ...string) error {
	if len(cmds) == 0 {
		return nil
	}
	out, err := runSway("--", strings.Join(cmds, "; "))
	var res []struct {
		Success bool   `json:"success"`
		Error   string `json:"error"`
	}
	json.Unmarshal(out, &res) // не разобрали — судим по err
	for _, r := range res {
		if !r.Success {
			if r.Error == "" {
				return errors.New("sway refused")
			}
			return errors.New(theme.Safe(r.Error))
		}
	}
	if err != nil {
		return errors.New("sway is not running")
	}
	return nil
}

// watchOutputs следит за мониторами: в канал приходит знак, что что-то
// изменилось. sway закрыл поток — канал закрывается.
func watchOutputs() (<-chan struct{}, func(), error) {
	cmd := exec.Command("swaymsg", "-r", "-m", "-t", "subscribe", `["output"]`)
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGTERM}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, nil, err
	}
	ch, ready := make(chan struct{}, 1), make(chan struct{})
	go func() {
		defer close(ch)
		dec := json.NewDecoder(out)
		for {
			var ev struct {
				Change string `json:"change"`
			}
			if dec.Decode(&ev) != nil {
				cmd.Wait()
				return
			}
			if ev.Change == "" { // первый ответ — {"success": true}
				close(ready)
				continue
			}
			select {
			case ch <- struct{}{}:
			default: // знак уже ждёт
			}
		}
	}()
	select {
	case <-ready: // с этого мига ни одно событие не пропадёт
	case <-time.After(2 * time.Second):
	}
	return ch, func() { cmd.Process.Kill() }, nil
}

// quote — строка в кавычках для команды sway.
func quote(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", " ").Replace(s) + `"`
}

// readOutputs — мониторы, как их видит sway, без шлемов.
func readOutputs() ([]swayOutput, error) {
	var outs []swayOutput
	if err := swayGet("get_outputs", &outs); err != nil {
		return nil, err
	}
	outs = slices.DeleteFunc(outs, func(o swayOutput) bool { return o.NonDesktop })
	slices.SortFunc(outs, func(a, b swayOutput) int { return strings.Compare(a.Name, b.Name) })
	if len(outs) == 0 {
		return nil, errors.New("no monitors")
	}
	return outs, nil
}

// builtin — монитор ноутбука: по разъёму.
func builtin(output string) bool {
	for _, p := range []string{"eDP-", "LVDS-", "DSI-"} {
		if strings.HasPrefix(output, p) {
			return true
		}
	}
	return false
}

// fromSway — набор, каким он стоит в sway сейчас.
func fromSway(outs []swayOutput) monitorSet {
	idOf := func(o swayOutput) string { return o.Make + " " + o.Model + " " + o.Serial }
	same := map[string]int{}
	for _, o := range outs {
		same[idOf(o)]++
	}
	s := monitorSet{Blocks: map[blockKey]int{}}
	for _, o := range outs {
		mon := monitor{
			ID: idOf(o), Ref: idOf(o), Output: o.Name, Builtin: builtin(o.Name), WidthMM: widthMM(o.Name),
			HasVRR: o.Features.VRR, HasHDR: o.Features.HDR,
		}
		if same[mon.ID] > 1 { // одинаковые без серийного номера: различает только разъём
			mon.ID, mon.Ref = mon.ID+" @"+o.Name, o.Name
		}
		mon.Name = monitorName(o, mon.Builtin)
		for _, md := range o.Modes {
			mon.addMode(md)
		}
		mon.Fixed = len(o.Modes) == 0
		if o.Mode != nil {
			mon.addMode(*o.Mode) // своего режима в списке может не быть
		}
		if len(mon.Modes) == 0 {
			mon.addMode(swayMode{1920, 1080, 60000})
		}
		c := mon.recommended()
		c.On = o.Active
		if o.Active && o.Mode != nil {
			c.W, c.H, c.Rate, c.Scale = o.Mode.W, o.Mode.H, o.Mode.Rate, math.Round(o.Scale*10000)/10000
			c.Rot, c.Flip = parseTransform(o.Transform)
			c.VRR, c.HDR, c.Tearing = o.VRR == "enabled", o.HDR, o.Tearing
			if c.Scale <= 0 {
				c.Scale = 1
			}
			w, h := c.size()
			c.Pos = rect{o.Rect.X, o.Rect.Y, w, h}
		}
		s.Mons, s.Conf = append(s.Mons, mon), append(s.Conf, c)
	}
	return s
}

// addMode добавляет режим: разрешения и частоты — в порядке монитора,
// первым идёт рекомендованный.
func (mon *monitor) addMode(md swayMode) {
	for i := range mon.Modes {
		if m := &mon.Modes[i]; m.W == md.W && m.H == md.H {
			if !slices.Contains(m.Rates, md.Rate) {
				m.Rates = append(m.Rates, md.Rate)
			}
			return
		}
	}
	mon.Modes = append(mon.Modes, mode{md.W, md.H, []int{md.Rate}})
}

// monitorName — короткое имя: модель без производителя.
func monitorName(o swayOutput, builtin bool) string {
	model := strings.TrimSpace(theme.Safe(o.Model))
	switch {
	case builtin:
		return "Built-in monitor"
	case model == "" || model == "Unknown":
		return o.Name
	case strings.HasPrefix(model, "0x"): // вместо модели — её номер
		return strings.TrimSpace(theme.Safe(o.Make) + " " + model)
	}
	return model
}

func parseTransform(t string) (rot int, flip bool) {
	t, flip = strings.CutPrefix(t, "flipped")
	rot, _ = strconv.Atoi(strings.TrimPrefix(t, "-")) // «normal» и пусто — 0
	return rot, flip
}

func (c config) transform() string {
	switch {
	case c.Flip && c.Rot == 0:
		return "flipped"
	case c.Flip:
		return "flipped-" + strconv.Itoa(c.Rot)
	case c.Rot == 0:
		return "normal"
	}
	return strconv.Itoa(c.Rot)
}

// drmDir — папка разъёма в /sys; переменная — для тестов.
var drmDir = func(output string) string {
	dirs, _ := filepath.Glob("/sys/class/drm/card*-" + output)
	if len(dirs) == 0 {
		return ""
	}
	return dirs[0]
}

// widthMM — ширина экрана из паспорта монитора (EDID); 0 — неизвестна.
func widthMM(output string) int {
	dir := drmDir(output)
	if dir == "" {
		return 0
	}
	b, err := os.ReadFile(filepath.Join(dir, "edid"))
	if err != nil {
		return 0
	}
	return edidWidth(b)
}

func edidWidth(b []byte) int {
	if len(b) < 128 {
		return 0
	}
	mm := int(b[21]) * 10
	if b[54] != 0 || b[55] != 0 { // подробный режим: ширина в миллиметрах
		mm = int(b[66]) | int(b[68]>>4)<<8
	}
	// Проекторы и телевизоры пишут вместо размера ноль или пропорции (160×90).
	if mm < 100 || mm == 160 {
		return 0
	}
	return mm
}

// outputCmd — команда sway (и строка его настроек) для одного монитора.
// Координаты никогда не отрицательные: от них ломаются некоторые программы.
func outputCmd(mon monitor, c config) string {
	name := "output " + quote(mon.Ref)
	if !c.On {
		return name + " disable"
	}
	yes := func(on bool, a, b string) string {
		if on {
			return a
		}
		return b
	}
	out := name + " enable"
	if !mon.Fixed {
		out += fmt.Sprintf(" mode %dx%d", c.W, c.H)
		if c.Rate > 0 {
			out += fmt.Sprintf("@%d.%03dHz", c.Rate/1000, c.Rate%1000)
		}
	}
	out += fmt.Sprintf(" scale %s transform %s position %d %d", scaleText(c.Scale), c.transform(), max(c.Pos.X, 0), max(c.Pos.Y, 0))
	if mon.HasVRR {
		out += " adaptive_sync " + yes(c.VRR, "on", "off")
	}
	out += " allow_tearing " + yes(c.Tearing, "yes", "no")
	if mon.HasHDR {
		out += " hdr " + yes(c.HDR, "on", "off")
	}
	return out + " render_bit_depth " + yes(c.Ten || c.HDR, "10", "8")
}

// outputCmds — команды для всего набора: сначала включённые, чтобы sway ни
// на миг не остался без мониторов.
func (s monitorSet) outputCmds() []string {
	s = s.clone()
	s.setPlaces(s.places()) // левый верхний угол — в нуле
	var on, off []string
	for i, mon := range s.Mons {
		if c := s.Conf[i]; c.On {
			on = append(on, outputCmd(mon, c))
		} else {
			off = append(off, outputCmd(mon, c))
		}
	}
	return append(on, off...)
}

// sameMons — те же мониторы в тех же разъёмах: наборы можно сравнивать по
// порядку.
func (s monitorSet) sameMons(o monitorSet) bool {
	return slices.EqualFunc(s.Mons, o.Mons, func(a, b monitor) bool { return a.ID == b.ID && a.Output == b.Output })
}

// sameAs — стоит ли уже в sway то, что нужно. 10 бит sway не сообщает.
func (s monitorSet) sameAs(live monitorSet) bool {
	for i, c := range s.Conf {
		l := live.Conf[i]
		if !c.On && !l.On {
			continue
		}
		c.Bright, l.Bright, c.Ten, l.Ten = 0, 0, false, false
		if c != l {
			return false
		}
	}
	return true
}

// deskConf — строки настроек sway: какой стол чей. У общих — ничего.
func (s monitorSet) deskConf(d desks) []string {
	if !d.Fixed {
		return nil
	}
	var out []string
	size, share := d.sizeFor(s.on()), s.share(d)
	for i, mon := range s.Mons {
		if b, ok := share[i]; ok {
			for n := b*size + 1; n <= (b+1)*size; n++ {
				out = append(out, fmt.Sprintf("workspace %d output %s", n, quote(mon.Ref)))
			}
		}
	}
	return out
}

// deskMoves — команды, которые переносят открытые столы на свои мониторы;
// на виду и в фокусе остаётся то, что было.
func (s monitorSet) deskMoves(d desks, open []swayWorkspace) []string {
	if !d.Fixed {
		return nil
	}
	size, home := d.sizeFor(s.on()), map[int]string{}
	for i, b := range s.share(d) {
		home[b] = s.Mons[i].Output
	}
	var moves, back []string
	focus := ""
	for _, w := range open {
		cmd := "workspace " + quote(w.Name)
		if w.Visible {
			back = append(back, cmd)
		}
		if w.Focused {
			focus = cmd
		}
		if w.Num < 1 || w.Num > Desks {
			continue
		}
		if out, ok := home[(w.Num-1)/size]; ok && out != w.Output {
			moves = append(moves, cmd, "move workspace to output "+quote(out))
		}
	}
	if len(moves) == 0 {
		return nil
	}
	moves = append(moves, back...)
	if focus != "" {
		moves = append(moves, focus)
	}
	return moves
}
