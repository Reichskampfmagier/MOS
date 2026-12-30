package theme

import (
	"image/color"
	"reflect"

	"charm.land/lipgloss/v2"
)

// Страница для долгого чтения (Lagezentrum): своё окно вместо фона терминала. Ярче
// всего название и заголовки, потом текст, потом подписи; линии — одной яркости.
//
// Цвета страницы — внутренняя тема приложения: её выбирают в его настройках, и к теме
// MOS, которая одна, она отношения не имеет. Контраст у всех близкий; смысл цветов
// один и тот же, в светлых они темнее, иначе их не прочитать.

// Внутренние темы, по порядку в настройках. Первая — по умолчанию: светлый текст на
// чистом чёрном режет глаз.
const (
	PageSoftBlack = "soft black"
	PageBlack     = "black"
	PageSoftWhite = "soft white" // чуть кремовая
	PageWhite     = "white"
)

// PageThemes — все внутренние темы.
var PageThemes = []string{PageSoftBlack, PageBlack, PageSoftWhite, PageWhite}

// ForPage — стили страницы в теме name; неизвестная — первая. Фокус их не меняет.
func ForPage(name string) Styles {
	c := lipgloss.Color
	switch name {
	case PageBlack:
		return newStyles(newPalette(c("#000000"), darkPage))
	case PageSoftWhite:
		return newStyles(newPalette(c("#F7F3EA"), func(p *Palette) {
			lightPage(p)
			p.Gray = [4]color.Color{c("#8B867D"), c("#7A766E"), c("#58554F"), c("#302E2B")}
			p.Title, p.Bright = c("#141312"), c("#21201E")
			p.Line, p.Rule, p.Action = c("#979288"), c("#CFC8BA"), c("#6B6760")
			p.OpenBg, p.ListSelBg = c("#E2DCCF"), c("#DDD6C7")
		}))
	case PageWhite:
		return newStyles(newPalette(c("#FFFFFF"), func(p *Palette) {
			lightPage(p)
			p.Gray = [4]color.Color{c("#8E8E8E"), c("#7E7E7E"), c("#5C5C5C"), c("#333333")}
			p.Title, p.Bright = c("#1A1A1A"), c("#252525")
			p.Line, p.Rule, p.Action = c("#9A9A9A"), c("#D2D2D2"), c("#6E6E6E")
			p.OpenBg, p.ListSelBg = c("#E6E6E6"), c("#E1E1E1")
			p.Inverse = c("#3C3C3C")
		}))
	}
	return newStyles(newPalette(c("#121212"), darkPage))
}

// darkPage — цвета тёмной страницы.
func darkPage(p *Palette) {
	c := lipgloss.Color
	p.Gray = [4]color.Color{c("#666666"), c("#757575"), c("#9A9A9A"), c("#D0D0D0")}
	p.Title, p.Bright = c("#F2F2F2"), c("#E4E4E4")
	p.Line, p.Rule, p.Action = c("#5C5C5C"), c("#343434"), c("#858585")
	p.Inverse = c("#D0D0D0")
	// Значки файлов — приглушённые: дерево уступает тексту.
	p.IconNote, p.IconBericht = c("#68645B"), c("#75593C")
	p.IconData, p.IconSheet = c("#4D6480"), c("#3F7257")
	p.IconSuper, p.IconPass = c("#3F6A66"), c("#64507F")
	p.IconBoard = p.IconSuper
}

// lightPage — цвета светлой страницы, кроме серых: те у каждой свои.
func lightPage(p *Palette) {
	c := lipgloss.Color
	p.Active, p.Busy = c("#2D7D39"), c("#7A36FF")
	p.Progress, p.Paused, p.SortKey = c("#B5620E"), c("#B5620E"), c("#B5620E")
	p.Error = c("#C2452C")
	p.Alert, p.Seen, p.Off = c("#D80015"), c("#D80015"), c("#D80015")
	p.Notice, p.Folder = c("#0060F1"), c("#0060F1")
	p.Accent, p.Accent2 = c("#21893D"), c("#C01CC6")
	p.IconNote, p.IconBericht = c("#8D887C"), c("#A98056")
	p.IconData, p.IconSheet = c("#718AA9"), c("#529572")
	p.IconSuper, p.IconPass = c("#57928D"), c("#937FAE")
	p.IconBoard = p.IconSuper
	p.SelFg = c("#FFFFFF")
	p.Inverse = c("#3E3C38")
}

// FadeAmount — сколько от цвета остаётся у того, что лежит под окном настроек.
const FadeAmount = 0.35

// Faded — те же стили, почти растворённые в фоне: под окном поверх всего приложения.
func (s Styles) Faded() Styles {
	p := s.Palette
	fade := func(v reflect.Value) {
		if c, ok := v.Interface().(color.Color); ok && c != nil {
			v.Set(reflect.ValueOf(s.Fade(c)))
		}
	}
	v := reflect.ValueOf(&p).Elem()
	for i := range v.NumField() {
		switch f := v.Field(i); f.Kind() {
		case reflect.Interface:
			fade(f)
		case reflect.Array:
			for j := range f.Len() {
				fade(f.Index(j))
			}
		}
	}
	return newStyles(p)
}

// Fade — цвет c, почти растворённый в фоне (Faded).
func (p Palette) Fade(c color.Color) color.Color { return Mix(p.Bg, c, FadeAmount) }

// Arrow — тонкая стрелка r (←, →, ↑ или ↓) картинкой на одну клетку w×h пикселей
// (PNG): в шрифтах они разной величины и высоты. Без картинок — сам знак.
func Arrow(w, h int, c color.Color, r rune) []byte {
	cx, cy := float64(w)/2, float64(h)*MarkMid
	t := max(float64(w)*arrowStroke, 1.2) / 2 // половина толщины линии
	l := float64(w)*arrowLen/2 - t
	return triangle(w, h, c, 0, 0, float64(w), float64(h), func(x, y float64) bool {
		u, v := x-cx, y-cy // u — вдоль стрелки, остриё — справа
		switch r {
		case '←':
			u = -u
		case '↑':
			u, v = -v, u
		case '↓':
			u, v = v, u
		}
		v = max(v, -v)
		return segDist(u, v, -l, 0, l, 0) <= t || segDist(u, v, l, 0, l*(1-arrowHead), l*arrowHead) <= t
	})
}

// Размеры стрелки в долях ширины клетки и её половины длины.
const (
	arrowLen    = 0.95
	arrowStroke = 0.18
	arrowHead   = 0.85
)
