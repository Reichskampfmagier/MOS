// Package logo — логотип MOS: установщик (cmd/install) и экран входа
// (cmd/greeter).
//
// Логотип — макет автора (logo.svg): серафим с глазом, под ним слово MOS;
// всё прорезано горизонтальными полосами. Из SVG берутся контуры, цвета —
// из темы: рисунок — самый яркий серый, глаз — зелёный (theme.LogoEye). Мало места по
// высоте — только слово.
//
// В kitty логотип — картинка (заполнители kitty, theme.Pics), растр — под
// настоящий размер знака в пикселях. Без картинок (консоль) — слово MOS из
// клеток знаками █.
package logo

import (
	"bytes"
	_ "embed"
	"encoding/xml"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"strconv"
	"strings"
	"sync"

	"charm.land/lipgloss/v2"
	"golang.org/x/image/vector"

	"mos/internal/theme"
)

//go:embed logo.svg
var logoSVG []byte

// glyphs — буквы для консоли: 5 рядов клеток, # — закрашено.
var glyphs = map[rune][5]string{
	'M': {".########.", "##..##..##", "##..##..##", "##..##..##", "##..##..##"},
	'O': {".######.", "##....##", "##....##", "##....##", ".######."},
	'S': {".#######", "##......", ".######.", "......##", "#######."},
}

// ID — первый номер картинок логотипа у терминала (theme.NewPics).
const ID = 0x10C000

const (
	logoText = "MOS"
	logoGap  = 1 // клеток между буквами
	Rows     = 5 // рядов клеток (логотип знаками — столько строк)

	fullMinRows = 10 // серафим со словом — не ниже: мельче не разобрать
	fullMaxRows = 20 // и не выше
	wordMinRows = 3  // только слово — от и до
	wordMaxRows = 4
)

// unit — шаг сетки макета: прорезь — один шаг, полоса — два. Картинка
// рисуется в целое число пикселей на шаг, поэтому края полос чёткие.
const unit = 16

// variant — часть макета: рамка в единицах SVG, кратная unit, и контуры.
type variant struct {
	name           string
	x0, y0, x1, y1 float64
	paths          []string // id контуров
}

var (
	full = variant{"full", 40, 48, 1112, 1232, []string{"wings", "ring", "eye", "word"}}
	word = variant{"word", 40, 912, 1112, 1232, []string{"word"}}
)

// eyeID — контур глаза: у него свой цвет.
const eyeID = "eye"

// size — рамка в шагах сетки.
func (v variant) size() (w, h int) { return int(v.x1-v.x0) / unit, int(v.y1-v.y0) / unit }

// scale — сколько пикселей на шаг сетки в месте w×h пикселей.
func (v variant) scale(w, h int) int {
	uw, uh := v.size()
	return min(w/uw, h/uh)
}

// box — место в знаках под вариант: не шире w и не выше h знаков.
func (v variant) box(cw, ch, w, h int) (cols, rows int, ok bool) {
	k := v.scale(w*cw, h*ch)
	if k < 1 {
		return 0, 0, false
	}
	uw, uh := v.size()
	return (uw*k + cw - 1) / cw, (uh*k + ch - 1) / ch, true
}

// pick — что рисовать в месте w×h знаков (знак — cw×ch пикселей): логотип
// целиком или только слово.
func pick(cw, ch, w, h int) (v variant, cols, rows int, ok bool) {
	if cw <= 0 || ch <= 0 {
		return variant{}, 0, 0, false
	}
	if h >= fullMinRows {
		if cols, rows, ok = full.box(cw, ch, w, min(h, fullMaxRows)); ok {
			return full, cols, rows, true
		}
	}
	if h >= wordMinRows {
		if cols, rows, ok = word.box(cw, ch, w, min(h, wordMaxRows)); ok {
			return word, cols, rows, true
		}
	}
	return variant{}, 0, 0, false
}

// Box — место логотипа-картинки в знаках: не шире w и не выше h; cw×ch —
// размер знака в пикселях. ok — размер знака известен и место есть.
func Box(cw, ch, w, h int) (cols, rows int, ok bool) {
	_, cols, rows, ok = pick(cw, ch, w, h)
	return cols, rows, ok
}

// Spec — картинка логотипа в месте w×h знаков (знак — cw×ch пикселей).
// ok — логотип сейчас картинка.
func Spec(st theme.Styles, cw, ch, w, h int) (theme.PicSpec, bool) {
	v, cols, rows, ok := pick(cw, ch, w, h)
	if !ok {
		return theme.PicSpec{}, false
	}
	key := fmt.Sprintf("%s %dx%d@%dx%d %v %v", v.name, cols, rows, cw, ch, st.Gray[3], st.LogoEye)
	return theme.PicSpec{Key: key, Cols: cols, Rows: rows, Draw: func() []byte {
		var b bytes.Buffer
		png.Encode(&b, newPainter(st, v, cols*cw, rows*ch).draw())
		return b.Bytes()
	}}, true
}

// Lines — строки логотипа в месте w×h знаков: картинка (заполнители kitty;
// пока она не у терминала — пустые строки), клетки знаками или слово.
// pics — картинки логотипа у терминала (их передаёт Spec через pics.Sync);
// nil или cw, ch = 0 — без картинки.
func Lines(pics *theme.Pics, st theme.Styles, cw, ch, w, h int) []string {
	if spec, ok := Spec(st, cw, ch, w, h); ok && pics != nil {
		return Placeholders(pics, spec.Key, spec.Cols, spec.Rows)
	}
	return Chars(st, w, h)
}

// Placeholders — строки картинки key размером cols×rows знаков
// (заполнители kitty); пока она не у терминала — прежняя или пусто.
func Placeholders(pics *theme.Pics, key string, cols, rows int) []string {
	id := pics.View(key)
	out := make([]string, rows)
	for r := range out {
		if id == 0 {
			out[r] = strings.Repeat(" ", cols)
		} else {
			out[r] = theme.PlaceholderRow(id, r, cols)
		}
	}
	return out
}

// Chars — логотип знаками: слово, клетка — знак █; не влезает — просто
// слово.
func Chars(st theme.Styles, w, h int) []string {
	ink := lipgloss.NewStyle().Foreground(st.Gray[3])
	var out [Rows]string
	for y := range out {
		for i, r := range logoText {
			if i > 0 {
				out[y] += strings.Repeat(" ", logoGap)
			}
			out[y] += strings.NewReplacer("#", "█", ".", " ").Replace(glyphs[r][y])
		}
	}
	if lipgloss.Width(out[0]) > w || Rows > h {
		return []string{ink.Render(strings.ToLower(logoText))}
	}
	for y := range out {
		out[y] = ink.Render(out[y])
	}
	return out[:]
}

// outline — замкнутые контуры одного path: точки в единицах SVG.
type outline [][][2]float64

// outlines — контуры макета по id, разбираются один раз.
var outlines = sync.OnceValue(func() map[string]outline {
	m, err := parse(logoSVG)
	if err != nil {
		panic("logo: logo.svg: " + err.Error())
	}
	return m
})

// parse — контуры SVG по id: только абсолютные M, L и Z (их и пишет макет).
func parse(data []byte) (map[string]outline, error) {
	var doc struct {
		Paths []struct {
			ID string `xml:"id,attr"`
			D  string `xml:"d,attr"`
		} `xml:"path"`
	}
	if err := xml.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	out := map[string]outline{}
	for _, p := range doc.Paths {
		o, err := parsePath(p.D)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", p.ID, err)
		}
		out[p.ID] = o
	}
	for _, id := range full.paths {
		if len(out[id]) == 0 {
			return nil, fmt.Errorf("no path %q", id)
		}
	}
	return out, nil
}

func parsePath(d string) (outline, error) {
	var out outline
	for _, sub := range strings.Split(d, "Z") {
		if sub = strings.TrimSpace(sub); sub == "" {
			continue
		}
		if sub[0] != 'M' {
			return nil, errors.New("contour does not start with M")
		}
		var pts [][2]float64
		for _, s := range strings.Split(sub[1:], "L") {
			xs, ys, ok := strings.Cut(strings.TrimSpace(s), " ")
			x, err1 := strconv.ParseFloat(xs, 64)
			y, err2 := strconv.ParseFloat(ys, 64)
			if !ok || err1 != nil || err2 != nil {
				return nil, fmt.Errorf("bad point %q", s)
			}
			pts = append(pts, [2]float64{x, y})
		}
		out = append(out, pts)
	}
	return out, nil
}

// painter — логотип в картинке w×h пикселей: где он закрашен и чем.
type painter struct {
	st       theme.Styles
	w, h     int
	k        float64      // пикселей на шаг сетки
	ox, oy   int          // левый верхний угол рисунка: он по центру картинки
	ink, eye *image.Alpha // доля пикселя под рисунком и под глазом
}

func newPainter(st theme.Styles, v variant, w, h int) painter {
	k := max(v.scale(w, h), 1)
	uw, uh := v.size()
	p := painter{st: st, w: w, h: h, k: float64(k), ox: (w - uw*k) / 2, oy: (h - uh*k) / 2}
	ink, eye := vector.NewRasterizer(w, h), vector.NewRasterizer(w, h)
	at := func(pt [2]float64) (float32, float32) {
		return float32(float64(p.ox) + (pt[0]-v.x0)*p.k/unit), float32(float64(p.oy) + (pt[1]-v.y0)*p.k/unit)
	}
	for _, id := range v.paths {
		z := ink
		if id == eyeID {
			z = eye
		}
		for _, c := range outlines()[id] {
			z.MoveTo(at(c[0]))
			for _, pt := range c[1:] {
				z.LineTo(at(pt))
			}
			z.ClosePath()
		}
	}
	mask := func(z *vector.Rasterizer) *image.Alpha {
		m := image.NewAlpha(image.Rect(0, 0, w, h))
		z.Draw(m, m.Bounds(), image.Opaque, image.Point{})
		return m
	}
	p.ink, p.eye = mask(ink), mask(eye)
	return p
}

// draw — картинка логотипа.
func (p painter) draw() *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, p.w, p.h))
	for y := range p.h {
		for x := range p.w {
			p.set(img, x, y)
		}
	}
	return img
}

// set — пиксель (x, y); вне рисунка — прозрачно.
func (p painter) set(img *image.NRGBA, x, y int) {
	i := p.ink.PixOffset(x, y)
	ink, eye := p.ink.Pix[i], p.eye.Pix[i]
	if ink == 0 && eye == 0 {
		return
	}
	c := color.Color(p.st.Gray[3])
	if eye > ink {
		c, ink = p.st.LogoEye, eye
	}
	r, g, b, _ := c.RGBA()
	img.SetNRGBA(x, y, color.NRGBA{uint8(r >> 8), uint8(g >> 8), uint8(b >> 8), ink})
}
