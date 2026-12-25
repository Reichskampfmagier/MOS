package notify

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

// Уведомление показали — полосы нет; не показали — полоса, старая убрана.
// Чужой текст — без управляющих знаков и не читается как ключ команды.
func TestError(t *testing.T) {
	defer func(f func(string, ...string) error) { Run = f }(Run)
	for _, shown := range []bool{true, false} {
		var calls [][]string
		Run = func(name string, args ...string) error {
			calls = append(calls, append([]string{name}, args...))
			if name == "notify-send" && !shown {
				return errors.New("no daemon")
			}
			return nil
		}
		Error("screenspy", "-x\x1b[31m\n")
		if i := slices.Index(calls[0], "--"); i < 0 || calls[0][i+2] != "-x?[31m" {
			t.Fatalf("notify-send: %q", calls[0])
		}
		if shown {
			if len(calls) != 1 {
				t.Fatalf("extra calls: %q", calls[1:])
			}
			continue
		}
		if len(calls) != 3 || calls[1][0] != "systemctl" || !strings.Contains(strings.Join(calls[2], " "), "swaynag") {
			t.Fatalf("fallback: %q", calls)
		}
	}
}
