package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

// Frame — кадр при 60 Гц: от нажатия до знака на экране — не дольше.
const Frame = time.Second / 60

// pct — перцентиль p (0..100) отсортированных замеров.
func pct(d []time.Duration, p int) time.Duration {
	return d[min(len(d)*p/100, len(d)-1)]
}

// Задержка ввода по частям: от клавиши до нового экрана Neovim в модели
// (Neovim и разбор событий) и сборка кадра (View). Окно большое, текст
// длинный, с подсветкой и широкими знаками — как у настоящей заметки.
func TestLatency(t *testing.T) {
	var text strings.Builder
	for i := 1; i <= 2000; i++ {
		fmt.Fprintf(&text, "## Раздел %d\n\nОбычный абзац с **жирным**, _курсивом_ и 日本語 — строка номер %d, достаточно длинная, чтобы переноситься по ширине панели.\n\n", i, i)
	}
	lv := newLive(t, text.String(), 220, 60)
	lv.m.ed.lua(highlightLua, hlGroups(lv.m.st))
	lv.pump("текст", screenHas("Раздел 1"))
	lv.typ(ctrlI)
	lv.pump("write", func(m model) bool { return m.scr.mode == "insert" })
	lv.settle()
	latency(t, lv)
}

// То же с названием и фактами, ссылки в каждом абзаце.
func TestLatencyTitle(t *testing.T) {
	text := "---\nсезон: осень\n---\n\n" + strings.Repeat("## Раздел\n\nОбычный абзац со [[Вода|ссылкой]] и ещё одной — [[Цвет]], достаточно длинный, чтобы переноситься по ширине колонки.\n\n", 2000)
	lv := titled(t, "Щука.md", text, 220, 60)
	lv.pump("текст", screenHas("Обычный абзац"))
	lv.typ(ctrlI)
	lv.pump("write", func(m model) bool { return m.scr.mode == "insert" })
	lv.settle()
	latency(t, lv)
}

// То же в двойной вкладке: рядом такая же длинная заметка.
func TestLatencySplit(t *testing.T) {
	lv := newSplit(t, 220, 60)
	text := strings.Repeat("## Раздел\n\nОбычный абзац с **жирным**, _курсивом_ и 日本語, достаточно длинный, чтобы переноситься по ширине половины окна.\n\n", 2000)
	for _, f := range []string{"а.md", "б.md"} {
		if err := os.WriteFile(filepath.Join(lv.m.base, f), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	lv.m.ed.lua(highlightLua, hlGroups(lv.m.st))
	lv.typ(ctrlI)
	lv.pick("а.md", enterKey)
	lv.pick("б.md", ctrlEnter)
	lv.pump("пара", pairIs("б.md", "б.md", "а.md"))
	lv.pump("write", func(m model) bool { return m.scr.mode == "insert" })
	lv.settle()
	latency(t, lv)
}

func latency(t *testing.T, lv *live) {
	const n = 200
	var nv, view []time.Duration
	for i := 0; i < n; i++ {
		before := lv.m.pos
		start := time.Now()
		lv.typ(tea.KeyPressMsg{Code: 'ж', Text: "ж"})
		lv.pump("знак", func(m model) bool { return m.pos[1] == before[1]+1 })
		nv = append(nv, time.Since(start))
		start = time.Now()
		_ = lv.m.View()
		view = append(view, time.Since(start))
	}
	slices.Sort(nv)
	slices.Sort(view)
	t.Logf("Neovim:      медиана %v, 95%% %v, худший %v", pct(nv, 50), pct(nv, 95), nv[n-1])
	t.Logf("сборка кадра: медиана %v, 95%% %v, худший %v", pct(view, 50), pct(view, 95), view[n-1])
	if sum := pct(nv, 95) + pct(view, 95); sum > Frame/2 {
		t.Errorf("Neovim и кадр вместе — %v: дольше полукадра (%v)", sum, Frame/2)
	}
}
