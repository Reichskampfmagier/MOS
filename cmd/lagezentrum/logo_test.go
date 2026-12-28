package main

import (
	"bytes"
	"image/color"
	"testing"

	"mos/internal/theme"
)

// logo.svg разбирается целиком: буквы и черта, без красных линий объёма.
func TestLogoParse(t *testing.T) {
	if parseErr != nil {
		t.Fatal(parseErr)
	}
	n := 0
	for _, o := range parsedLogo.paths[0] {
		if o.op == 'Z' {
			n++
		}
	}
	if len(parsedLogo.paths) != 1 || n != 89 {
		t.Errorf("путей %d, контуров в первом %d", len(parsedLogo.paths), n)
	}
	if bytes.Contains(logoSVG, []byte("stroke")) {
		t.Error("в logo.svg остались линии")
	}
	if _, err := parsePath("M0 0 l1 1", &svgLogo{}); err == nil {
		t.Error("относительная команда принята")
	}
}

// Логотип — своей ширины; не влезает по высоте — меньше. Картинка — с буквами и
// с просветами между полосами.
func TestLogoBox(t *testing.T) {
	const want = 70
	cols, rows, ok := logoBox(10, 20, 200, 50)
	if !ok || cols != want {
		t.Fatalf("ширина %d, want %d", cols, want)
	}
	small, low, ok := logoBox(10, 20, 200, 3)
	if !ok || low != 3 || small >= cols {
		t.Errorf("не влезает: %d×%d", small, low)
	}
	if _, _, ok := logoBox(0, 0, 200, 50); ok {
		t.Error("картинка без размера знака")
	}
	img := drawLogo(color.White, cols*10, rows*20)
	inked, rowsInk := 0, 0
	for y := range img.Bounds().Dy() {
		n := 0
		for x := range img.Bounds().Dx() {
			if img.NRGBAAt(x, y).A > 128 {
				n++
			}
		}
		inked += n
		if n > 0 {
			rowsInk++
		}
	}
	if inked == 0 || rowsInk == img.Bounds().Dy() {
		t.Errorf("закрашено %d, рядов с краской %d из %d", inked, rowsInk, img.Bounds().Dy())
	}
}

// Картинка логотипа уходит в терминал только после того, как известен
// цвет фона: раньше программа ещё не на полноэкранном экране, и у kitty
// картинка оказалась бы не на том экране.
func TestLogoWaitsForBackground(t *testing.T) {
	fresh(t)
	m := setupModel(t, settings{})
	m.cw, m.ch = 10, 20
	if m.syncLogo() != nil {
		t.Fatal("логотип ушёл до цвета фона")
	}
	if _, cmd := m.Update(bgTimeoutMsg{}); cmd == nil {
		t.Error("логотип не уходит и после ожидания фона")
	}
}

// Экран входа и «нет доступа к архиву» чёрные при любой внутренней теме; открытая
// база — в своей.
func TestEntryBlack(t *testing.T) {
	fresh(t)
	black := theme.ForPage(theme.PageBlack).Bg
	for _, name := range theme.PageThemes {
		m := setupModel(t, settings{Theme: name})
		if !m.setup.shown || m.View().BackgroundColor != black {
			t.Errorf("%s: фон экрана входа %v", name, m.View().BackgroundColor)
		}
		m.setup.shown, m.locked = false, true
		if m.View().BackgroundColor != black {
			t.Errorf("%s: фон без доступа к архиву %v", name, m.View().BackgroundColor)
		}
		m.locked, m.open = false, true
		if want := theme.ForPage(name).Bg; m.View().BackgroundColor != want {
			t.Errorf("%s: фон базы %v, нужно %v", name, m.View().BackgroundColor, want)
		}
	}
}
