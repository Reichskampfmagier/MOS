package wifi

import (
	"fmt"
	"strings"
	"testing"

	"magicos/internal/theme"
)

// Кадр не выше терминала: лишние строки пропали бы сверху — вместе с
// заголовком и radio. Сначала сжимается отступ, потом список, потом
// показания.
func TestLowTerminal(t *testing.T) {
	downloads(t, map[string]string{"a.conf": providerConf, "b.conf": providerConf, "c.conf": providerConf})
	views := map[string]func() model{
		"available": func() model { return onRow(t, loaded(&fake{}, withKnown()), "old") },
		"known":     func() model { return knownTab(t, &fake{}, "far") },
		"menu":      func() model { m, _ := key(knownTab(t, &fake{}, "work"), '\r'); return m },
		"vpn":       func() model { return vpnTab(t, vpnFake(), "us") },
		"pick":      func() model { return feed(key(vpnTab(t, vpnFake(), "us"), 'a')) },
		"form":      func() model { return feed(key(feed(key(vpnTab(t, vpnFake(), "us"), 'a')), '\r')) },
		"adapters":  func() model { m, _ := key(loaded(&fake{}, twoDevs()), 'd'); return m },
	}
	for name, open := range views {
		m := open()
		for h := 14; h < 50; h++ {
			for _, window := range []bool{false, true} {
				what := fmt.Sprintf("%s, %d rows, window %v", name, h, window)
				m := resized(m, 100, h, window)
				f := frame(m)
				if len(f) > h || window && len(f) != h {
					t.Errorf("%s: %d lines", what, len(f))
				}
				if !strings.Contains(f[0], "wifi · wlan0") || !strings.Contains(screenText(m), "radio") {
					t.Errorf("%s: no top:\n%s", what, screenText(m))
				}
			}
		}
	}
	// Курсор виден на любой высоте.
	for h := 10; h < 30; h++ {
		m := resized(loaded(&fake{}, withKnown()), 100, h, false)
		if m = onRow(t, m, "old"); !strings.Contains(strings.Join(listPart(m), "\n"), " old ") {
			t.Errorf("%d rows: the cursor is out of sight:\n%s", h, screenText(m))
		}
	}
}

// Отступ снизу — во всю величину, пока места хватает и ему, и списку.
func TestBottomGap(t *testing.T) {
	gap := func(h int) int {
		text := screenText(resized(loaded(&fake{}, withKnown()), 100, h, false))
		return strings.Count(text[strings.Index(text, "quit"):], "\n")
	}
	if got := gap(40); got != theme.BottomGap+1 {
		t.Errorf("tall terminal: %d", got)
	}
	if got := gap(18); got != 3 { // 9 строк — окно, 6 — список
		t.Errorf("18 rows: %d", got)
	}
	if got := gap(12); got != 0 {
		t.Errorf("12 rows: %d", got)
	}
}

// Карте не хватает высоты — её нет: иначе она вытеснила бы верх окна.
func TestNoMapInLowTerminal(t *testing.T) {
	m := vpnTab(t, vpnFake(), "nl")
	m.vmap = &vpnMap{graphics: true, cw: 10, ch: 22, where: map[string]string{}, asking: map[string]bool{}, pics: theme.NewPics(mapID)}
	m.width = blockW + mapGap + m.vmap.cols()
	for h, want := range map[int]bool{0: true, 18: false, 19: true, 60: true} {
		if m.height = h; m.mapShown() != want {
			t.Errorf("%d rows: map %v", h, !want)
		}
	}
	m.window, m.width = true, m.width+WindowMargin
	for h, want := range map[int]bool{21: false, 22: true, 24: true} {
		if m.height = h; m.mapShown() != want {
			t.Errorf("window of %d rows: map %v", h, !want)
		}
	}
}
