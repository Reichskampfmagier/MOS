package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"syscall"
)

// Раскладки ведёт sway: утилита читает их через get_inputs и меняет
// командами input. Касается всех клавиатур сразу (type:keyboard).

// swayKeyboard — нужное из get_inputs.
type swayKeyboard struct {
	Type   string   `json:"type"`
	Names  []string `json:"xkb_layout_names"`
	Active int      `json:"xkb_active_layout_index"`
}

// likeness — насколько имена раскладок клавиатуры похожи на список ls: сколько
// совпало; -1 — раскладок другое число.
func likeness(ls []layout, names []string) int {
	if len(ls) != len(names) {
		return -1
	}
	n := 0
	for i, l := range ls {
		if l.Desc == names[i] {
			n++
		}
	}
	return n
}

// keyboard — клавиатура, по которой судить о раскладках. Настройки
// type:keyboard у настоящих клавиатур одни, но экранная клавиатура или
// удалённый доступ создают свою, с другим списком. Поэтому — самая похожая
// на свой список ls, а если таких нет — та, где раскладок больше.
func keyboard(inputs []swayKeyboard, ls []layout) (best swayKeyboard, ok bool) {
	score := -1
	for _, in := range inputs {
		if in.Type != "keyboard" || len(in.Names) == 0 {
			continue
		}
		s := likeness(ls, in.Names)
		if !ok || s > score || s == score && len(in.Names) > len(best.Names) {
			best, score, ok = in, s, true
		}
	}
	return best, ok
}

// runSway запускает swaymsg; переменная — для тестов.
var runSway = func(args ...string) ([]byte, error) {
	return exec.Command("swaymsg", append([]string{"-r"}, args...)...).Output()
}

// readSway — раскладки sway сейчас: их имена и какая включена. ls — список,
// который там должен быть (keyboard).
func readSway(ls []layout) (swayKeyboard, error) {
	out, err := runSway("-t", "get_inputs")
	if err != nil {
		return swayKeyboard{}, errors.New("sway is not running")
	}
	var inputs []swayKeyboard
	if err := json.Unmarshal(out, &inputs); err != nil {
		return swayKeyboard{}, err
	}
	k, ok := keyboard(inputs, ls)
	if !ok {
		return swayKeyboard{}, errors.New("no keyboard")
	}
	return k, nil
}

// applyCmds — команды sway, ставящие список ls. Сначала вариант
// сбрасывается: sway не примет раскладку, которой нет (например, старый
// вариант у нового кода). Последней — включить раскладку active.
func applyCmds(ls []layout, active int) []string {
	names := make([]string, len(ls))
	vars := make([]string, len(ls))
	for i, l := range ls {
		names[i], vars[i] = l.Layout, l.Variant
	}
	cmds := []string{
		`input type:keyboard xkb_variant ""`,
		fmt.Sprintf(`input type:keyboard xkb_layout "%s"`, strings.Join(names, ",")),
	}
	if v := strings.Join(vars, ","); strings.Trim(v, ",") != "" {
		cmds = append(cmds, fmt.Sprintf(`input type:keyboard xkb_variant "%s"`, v))
	}
	return append(cmds, switchCmd(active))
}

// switchCmd — команда sway, включающая раскладку номер i.
func switchCmd(i int) string { return fmt.Sprintf("input type:keyboard xkb_switch_layout %d", i) }

// swaymsg отправляет команды sway одним запуском. Не прошла одна — sway всё
// равно выполняет остальные: вернуть, как было, — дело того, кто звал.
func swaymsg(cmds ...string) error {
	out, err := runSway(strings.Join(cmds, "; "))
	if msg := swayError(out); msg != "" {
		return errors.New(msg)
	}
	if err != nil {
		return errors.New("sway is not running")
	}
	return nil
}

// setLayouts ставит в sway список next с включённой active. Отказал —
// возвращает прежний список prev с включённой was: часть команд уже
// выполнена (варианты сброшены), и без этого до следующего входа работали
// бы не те раскладки.
func setLayouts(next []layout, active int, prev []layout, was int) error {
	if !known(next) {
		return errUnknown
	}
	err := swaymsg(applyCmds(next, active)...)
	if err != nil && known(prev) {
		swaymsg(applyCmds(prev, max(was, 0))...) // ошибка важнее та, первая
	}
	return err
}

// swayError — текст ошибки из ответа sway; пусто — всё прошло.
func swayError(out []byte) string {
	var res []struct {
		Success bool   `json:"success"`
		Error   string `json:"error"`
	}
	if json.Unmarshal(out, &res) != nil {
		return ""
	}
	for _, r := range res {
		if !r.Success {
			if r.Error == "" {
				return "sway refused"
			}
			return r.Error
		}
	}
	return ""
}

// swayEvent — событие sway (swaymsg -t subscribe): смена раскладки.
type swayEvent struct {
	Change string       `json:"change"`
	Input  swayKeyboard `json:"input"`
}

// keyboard — клавиатура после смены раскладки, если это она.
func (e swayEvent) keyboard() (swayKeyboard, bool) {
	return e.Input, e.Input.Type == "keyboard" && len(e.Input.Names) > 0
}

// subscribe следит за событиями sway types (например, input). Когда
// sway закрыл поток, канал закрывается. stop останавливает слежение: сам
// swaymsg заметил бы, что его не слушают, только при следующем событии.
func subscribe(types ...string) (events <-chan swayEvent, stop func(), err error) {
	list, _ := json.Marshal(types)
	cmd := exec.Command("swaymsg", "-r", "-m", "-t", "subscribe", string(list))
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGTERM} // закрыли терминал — тоже
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, nil, err
	}
	ch := make(chan swayEvent)
	go func() {
		defer close(ch)
		dec := json.NewDecoder(out)
		for {
			var ev swayEvent
			if dec.Decode(&ev) != nil {
				cmd.Wait()
				return
			}
			if ev.Change != "" { // первый ответ — {"success": true}
				ch <- ev
			}
		}
	}()
	return ch, func() { cmd.Process.Kill() }, nil
}
