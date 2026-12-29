// Package notify — уведомления рабочего стола, одни на все утилиты. Нужны
// там, где окна утилиты может не быть: действие с клавиши sway, служба,
// закрытое меню. Ошибку пропустить нельзя, поэтому если уведомления в
// системе никто не показывает, её показывает полоса sway вверху экрана.
package notify

import (
	"context"
	"fmt"
	"image/color"
	"os/exec"
	"strings"
	"time"

	"mos/internal/theme"
)

// wait — сколько ждать чужую программу.
const wait = 5 * time.Second

// Long — операция шла дольше: человек мог отойти от окна, и о конце ему
// говорят, если окно не в фокусе.
const Long = 10 * time.Second

// Run запускает чужую программу. Переменная — чтобы тесты не показывали
// настоящих уведомлений.
var Run = func(name string, args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), wait)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = time.Second
	return cmd.Run()
}

// Info — обычное уведомление от утилиты app; показать некому — не страшно.
func Info(app, title, text string) { info(app, "", title, text) }

// Open — уведомление, из которого herald (F) открывает утилиту: entry — имя её
// .desktop-файла, вида mos-….
func Open(app, entry, title string) { info(app, entry, title, "") }

func info(app, entry, title, text string) {
	args := []string{"-a", app}
	if entry != "" {
		args = append(args, "-h", "string:desktop-entry:"+entry)
	}
	args = append(args, "--", theme.Safe(title))
	if text != "" {
		args = append(args, theme.Safe(text))
	}
	_ = Run("notify-send", args...)
}

// Error — ошибка утилиты app: уведомлением, а если его никто не показал —
// полосой sway. Ждёт чужие программы до нескольких секунд: в окне звать из
// tea.Cmd, а не из Update.
func Error(app, text string) { ErrorOpen(app, "", text) }

// ErrorOpen — то же, но из уведомления herald (F) открывает утилиту: entry —
// как в Open.
func ErrorOpen(app, entry, text string) {
	text = theme.Safe(strings.TrimSpace(text))
	args := []string{"-a", app, "-u", "critical"}
	if entry != "" {
		args = append(args, "-h", "string:desktop-entry:"+entry)
	}
	if Run("notify-send", append(args, "--", app, text)...) == nil {
		return
	}
	unit := "mos-" + app + "-note.service"
	_ = Run("systemctl", "--user", "stop", unit) // полоса одна: новая вместо прошлой
	st := theme.New()
	// Отдельной службой: полоса переживает процесс, который её показал.
	_ = Run("systemd-run", "--user", "--collect", "--quiet", "--unit="+unit, "--",
		"swaynag", "--layer", "overlay", "--message", app+" · "+text, "--dismiss-button", "ok",
		"--background", hex(st.Bg), "--text", hex(st.Gray[3]), "--border-bottom", hex(st.Color(theme.Error)),
		"--button-background", hex(st.Bg), "--button-text", hex(st.Gray[2]), "--border", hex(st.Gray[0]))
}

// hex — цвет, как его понимает swaynag: RRGGBB.
func hex(c color.Color) string {
	r, g, b, _ := c.RGBA()
	return fmt.Sprintf("%02x%02x%02x", r>>8, g>>8, b>>8)
}
