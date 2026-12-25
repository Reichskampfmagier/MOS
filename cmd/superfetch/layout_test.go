package main

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"magicos/internal/theme"
)

// sample — сводка с подставленными значениями: от железа не зависит.
func sample(t *testing.T, window bool) model {
	t.Helper()
	t.Setenv("KITTY_WINDOW_ID", "1")
	old := cellSize
	t.Cleanup(func() { cellSize = old })
	cellSize = func() (int, int) { return 9, 18 }
	vals := map[string][]string{
		"who": {"user@machine"}, "os": {"MagicOS"}, "arch": {"x86_64"},
		"kernel": {"6.18.67-1-lts"}, "shell": {"bash 5.3.9"}, "uptime": {"3h 12m"}, "terminal": {"kitty"},
		"packages": {"812 installed · sync 2h ago"}, "wm": {"sway"}, "layout": {"English (US)"},
		"timezone": {"Europe/Moscow · UTC+3"},
		"wifi":     {"connected wlan0 192.168.0.12 Wi-Fi 6 AX200"},
		"ethernet": {"down enp3s0 RTL8125 2.5GbE Controller"},
		"display":  {"DP-1 · 2560x1440 · 144 Hz", "HDMI-A-1 · 1920x1080 · 60 Hz"},
		"board":    {"ASUSTeK COMPUTER INC. · ROG STRIX B650E-F GAMING WIFI · Rev 1.xx"},
		"bios":     {"American Megatrends Inc. · 3057 · 10/29/2024"},
		"cpu":      {"AMD Ryzen 9 7950X 16-Core Processor · 16 cores · 32 threads"}, "cpu freq": {"4.5 GHz · powersave"},
		"cpu temp": {"45.0 °C"}, "gpu": {"AD104 [GeForce RTX 4070] · nvidia"}, "memory": {"12G / 62G · 19%"},
		"drives": {"nvme0n1 · Samsung SSD 990 PRO 2TB · 1.8T · nvme", "sda · WDC WD40EZRZ-00GXCB0 · 3.6T · sata"},
	}
	m := model{st: theme.New(), pics: theme.NewPics(seraphimID), miniPics: theme.NewPics(miniID), window: window,
		mini: MiniConfig{Sockets: 1, Slots: 4, Sticks: 2, GPUs: gpuSizes(1), Drives: []string{"nvme", "hdd"}}, miniGiven: true}
	cols := collectors()
	m.src = newSources(cols)
	for _, c := range cols {
		r := row{key: c.key, tab: c.tab, rows: entries(c.key, vals[c.key])}
		if c.key == "disk" {
			r.rows = []entry{{"disk(/)", "61G / 76G", 80}, {"disk(/home)", "410G / 1.8T", 22}, {"disk(/run/media/user/My Stick)", "3.1G / 29G", 11}}
		}
		m.rows = append(m.rows, r)
	}
	m.setInventory(parseInventory(helperOut))
	return m.relayout()
}

func press(m model, key string) model {
	k := tea.KeyPressMsg{Code: []rune(key)[0], Text: key}
	switch key {
	case "down":
		k = tea.KeyPressMsg{Code: tea.KeyDown}
	case "up":
		k = tea.KeyPressMsg{Code: tea.KeyUp}
	}
	mm, cmd := m.Update(k)
	return drain(mm.(model), cmd)
}

// frame — строки кадра без цвета и заполнителей картинок.
func frame(m model) []string {
	var out []string
	for _, l := range strings.Split(m.View().Content, "\n") {
		out = append(out, strings.TrimRight(ansi.Strip(l), " "))
	}
	return out
}

// wordsOf — всё, что должно быть видно на вкладке, по словам.
func wordsOf(m model, tab int) []string {
	var out []string
	for _, l := range m.layoutFor(0, 0).text[tab] {
		for _, w := range strings.Fields(ansi.Strip(l)) {
			if strings.Trim(w, "─") != "" {
				out = append(out, w)
			}
		}
	}
	return out
}

// TestAnySize — при любом размере терминала кадр в него помещается, а
// каждое слово обеих вкладок видно целиком: сразу или прокруткой.
func TestAnySize(t *testing.T) {
	for _, window := range []bool{false, true} {
		m := sample(t, window)
		for _, size := range [][2]int{{200, 60}, {124, 24}, {100, 30}, {80, 24}, {80, 20}, {60, 24}, {60, 15}, {40, 12}, {36, 8}} {
			mm, cmd := m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
			m := drain(mm.(model), cmd)
			for tab := range 2 {
				name := fmt.Sprintf("окно %v, %dx%d, вкладка %d", window, size[0], size[1], tab)
				m = press(m, fmt.Sprint(tab+1))
				if size == [2]int{80, 24} && m.overflow() > 0 {
					t.Errorf("%s: не влезло без прокрутки", name)
				}
				var seen strings.Builder
				for {
					raw := strings.Split(m.View().Content, "\n")
					if len(raw) > size[1] {
						t.Fatalf("%s: кадр %d строк", name, len(raw))
					}
					for _, l := range raw {
						if w := lipgloss.Width(l); w > size[0] {
							t.Fatalf("%s: строка шириной %d: %q", name, w, ansi.Strip(l))
						}
					}
					f := frame(m)
					seen.WriteString(strings.Join(f, " ") + " ")
					if top := strings.Join(f[:1], ""); !strings.Contains(top, []string{"system", "hardware"}[tab]) {
						t.Errorf("%s: в верхней строке нет вкладки: %q", name, top)
					}
					if s := strings.Join(f, " "); !strings.Contains(s, "quit") && !strings.Contains(s, theme.HintsKey) {
						t.Errorf("%s: подсказок нет", name)
					}
					if m.top >= m.overflow() {
						break
					}
					m = press(m, "down")
				}
				// Слово шире строки режется: сравниваем без рамки и пробелов.
				all := strings.NewReplacer(" ", "", "│", "").Replace(seen.String())
				for _, w := range wordsOf(m, tab) {
					if !strings.Contains(all, w) {
						t.Errorf("%s: нет %q", name, w)
					}
				}
			}
		}
	}
}

// TestWideAsBefore — где места хватает, вид прежний: серафим в полный рост,
// пары в две колонки, черты между блоками.
func TestWideAsBefore(t *testing.T) {
	m := sample(t, false)
	mm, _ := m.Update(tea.WindowSizeMsg{Width: 124, Height: 40})
	m = mm.(model)
	natural := m.layoutFor(0, 0)
	if m.lay.aw != natural.aw || m.lay.aw < 30 || m.lay.artRows != len(m.lay.text[0]) {
		t.Errorf("серафим %dx%d, надо %dx%d", m.lay.aw, m.lay.artRows, natural.aw, natural.artRows)
	}
	if strings.Join(m.lay.text[0], "\n") != strings.Join(natural.text[0], "\n") {
		t.Error("столбик сводки изменился")
	}
	// Без картинок отступа под них нет.
	t.Setenv("KITTY_WINDOW_ID", "")
	t.Setenv("TERM", "xterm")
	if l := m.layoutFor(80, 22); l.aw != 0 || l.mini.cols != 0 {
		t.Errorf("без картинок место под них %d", l.aw)
	}
}

// TestHelp — в узком терминале внизу «h help», и пока h зажата, подсказки —
// сеткой; отпустили — снова сводка.
func TestHelp(t *testing.T) {
	m := sample(t, false)
	mm, _ := m.Update(tea.KeyboardEnhancementsMsg{Flags: ansi.KittyReportEventTypes})
	mm, _ = mm.Update(tea.WindowSizeMsg{Width: 24, Height: 12})
	m = mm.(model)
	if s := strings.Join(frame(m), "\n"); !strings.Contains(s, theme.HintsKey) || strings.Contains(s, "quit") {
		t.Fatalf("внизу не «h help»:\n%s", s)
	}
	m = press(m, "р") // h в русской раскладке
	if s := strings.Join(frame(m), "\n"); !strings.Contains(s, "quit") || !strings.Contains(s, "tabs") || !strings.Contains(s, "scroll") {
		t.Errorf("сетки подсказок нет:\n%s", s)
	}
	mm, _ = m.Update(tea.KeyReleaseMsg{Code: 'h', Text: "h"})
	if m = mm.(model); m.help {
		t.Error("h отпущена, а подсказки остались")
	}
	// Влезают строкой — h ничего не делает.
	mm, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	if m = press(mm.(model), "h"); m.help {
		t.Error("подсказки и так видны, а h открыла сетку")
	}
}

// TestHelperError — ошибка помощника видна в любой форме и высоте.
func TestHelperError(t *testing.T) {
	for _, window := range []bool{false, true} {
		m := sample(t, window)
		mm, _ := m.Update(tea.WindowSizeMsg{Width: 80, Height: 20})
		mm, _ = mm.Update(dimmMsg{err: errNoHelper})
		f := frame(mm.(model))
		if s := strings.Join(f, "\n"); !strings.Contains(s, errNoHelper.Error()) || len(f) > 20 {
			t.Errorf("окно %v: ошибки нет или кадр выше терминала (%d строк)", window, len(f))
		}
	}
}

func TestFlow(t *testing.T) {
	for _, tc := range []struct {
		words []string
		w     int
		want  string
	}{
		{[]string{"a", "b"}, 0, "a b"},
		{[]string{"aaa", "bbb"}, 7, "aaa bbb"},
		{[]string{"aaaa", "bbbb", "cc", "dd"}, 9, "aaaa bbbb|  cc dd"},
		{[]string{"key:", "abcdefghijklmnop"}, 10, "key:|  abcdefgh|  ijklmnop"},
		{[]string{"abcdef"}, 2, "ab|cd|ef"},
		{[]string{"漢字"}, 1, "漢字"},
	} {
		if got := strings.Join(flow(tc.words, tc.w), "|"); got != tc.want {
			t.Errorf("flow(%q, %d) = %q, надо %q", tc.words, tc.w, got, tc.want)
		}
	}
}

func BenchmarkRelayout(b *testing.B) {
	m := newModel(MiniConfig{Sockets: 1, Slots: 4}, true)
	m.width, m.height = 120, 40
	for b.Loop() {
		m = m.relayout()
	}
}

func BenchmarkView(b *testing.B) {
	m := newModel(MiniConfig{Sockets: 1, Slots: 4}, true)
	m.width, m.height = 120, 40
	m = m.relayout()
	for b.Loop() {
		m.View()
	}
}
