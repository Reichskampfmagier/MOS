package screenspy

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"slices"
	"strings"
	"time"
)

// Output — монитор из sway.
type Output struct {
	Name    string `json:"name"`
	Active  bool   `json:"active"`
	Focused bool   `json:"focused"`
}

// callWait — сколько ждать ответа sway и systemd: зависшие, они не должны
// подвесить окно.
const callWait = 3 * time.Second

// Outputs — подключённые мониторы по счёту: HDMI-A-1 раньше HDMI-A-2, DP-2
// раньше DP-10 (sway перечисляет их в порядке подключения). Имён в коде нет:
// какие есть — такие и показываем.
func Outputs() ([]Output, error) {
	ctx, cancel := context.WithTimeout(context.Background(), callWait)
	defer cancel()
	out, err := exec.CommandContext(ctx, "swaymsg", "-r", "-t", "get_outputs").Output()
	if err != nil {
		return nil, err
	}
	return parseOutputs(out)
}

// parseOutputs — включённые мониторы из ответа get_outputs.
func parseOutputs(b []byte) ([]Output, error) {
	var all []Output
	if err := json.Unmarshal(b, &all); err != nil {
		return nil, err
	}
	var res []Output
	for _, o := range all {
		if o.Active && ValidOutput(o.Name) {
			res = append(res, o)
		}
	}
	slices.SortStableFunc(res, func(a, b Output) int { return CompareOutputs(a.Name, b.Name) })
	return res, nil
}

// CompareOutputs — порядок мониторов по счёту: числа в имени сравниваются как
// числа (DP-2 раньше DP-10).
func CompareOutputs(a, b string) int {
	for a != "" && b != "" {
		da, db := digits(a), digits(b)
		if da > 0 && db > 0 {
			na := strings.TrimLeft(a[:da], "0")
			nb := strings.TrimLeft(b[:db], "0")
			if c := cmp.Compare(len(na), len(nb)); c != 0 {
				return c
			}
			if c := strings.Compare(na, nb); c != 0 {
				return c
			}
			a, b = a[da:], b[db:]
			continue
		}
		if a[0] != b[0] {
			return cmp.Compare(a[0], b[0])
		}
		a, b = a[1:], b[1:]
	}
	return cmp.Compare(len(a), len(b))
}

// digits — сколько цифр в начале строки.
func digits(s string) int {
	n := 0
	for n < len(s) && s[n] >= '0' && s[n] <= '9' {
		n++
	}
	return n
}

// Focused — монитор с фокусом; нет такого — первый; нет мониторов — "".
func Focused(outs []Output) string {
	for _, o := range outs {
		if o.Focused {
			return o.Name
		}
	}
	if len(outs) > 0 {
		return outs[0].Name
	}
	return ""
}

// ValidOutput — годится ли имя монитора в имя службы (magicos-replay@<имя>):
// только знаки, которые systemd берёт в имя юнита без экранирования. Имена
// мониторов sway (HDMI-A-1, DP-2, eDP-1) такие и есть.
func ValidOutput(name string) bool {
	if name == "" || len(name) > 64 {
		return false
	}
	for _, r := range name {
		ok := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' ||
			r == '-' || r == '_' || r == '.' || r == ':'
		if !ok {
			return false
		}
	}
	return true
}

// Swaymsg — выполнить команды sway одним вызовом.
func Swaymsg(cmds ...string) error {
	if len(cmds) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), callWait)
	defer cancel()
	return exec.CommandContext(ctx, "swaymsg", strings.Join(cmds, "; ")).Run()
}

// WaitOutput ждёт, пока монитор output подключат: по событиям sway, без
// опроса. waiting вызывается, если ждать и правда приходится.
func WaitOutput(output string, waiting func()) error {
	connected := func() (bool, error) {
		outs, err := Outputs()
		return slices.ContainsFunc(outs, func(o Output) bool { return o.Name == output }), err
	}
	if ok, err := connected(); ok || err != nil {
		return err
	}
	cmd := exec.Command("swaymsg", "-r", "-m", "-t", "subscribe", `["output"]`)
	events, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	defer func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}()
	waiting()
	time.Sleep(200 * time.Millisecond) // подписка вступила в силу; дальше ничего не пропустим
	for lines := bufio.NewScanner(events); ; {
		if ok, err := connected(); ok || err != nil {
			return err
		}
		if !lines.Scan() {
			return errors.New("sway is gone")
		}
	}
}
