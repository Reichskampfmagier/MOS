package theme

import (
	"image/color"

	"charm.land/lipgloss/v2"
)

// Страница для долгого чтения (Lagezentrum): своё серое окно вместо фона
// терминала — светлый текст на чистом чёрном режет глаз. Ярче всего название и
// заголовки, потом текст, потом подписи; линии — одной яркости.

// PageColor — фон страницы.
var PageColor color.Color = lipgloss.Color("#121212")

// ForPage — стили страницы. Фокус их не меняет.
func ForPage() Styles {
	return newStyles(newPalette(PageColor, func(p *Palette) {
		c := lipgloss.Color
		p.Gray = [4]color.Color{c("#666666"), c("#757575"), c("#9A9A9A"), c("#D0D0D0")}
		p.Title, p.Bright = c("#F2F2F2"), c("#E4E4E4")
		p.Line, p.Rule, p.Action = c("#5C5C5C"), c("#343434"), c("#858585")
		p.Inverse = c("#D0D0D0")
		// Значки файлов — приглушённые: дерево уступает тексту.
		p.IconNote, p.IconBericht = c("#68645B"), c("#75593C")
		p.IconBoard, p.IconData = c("#4D6480"), c("#3F7257")
		p.IconSuper, p.IconPass = c("#3F6A66"), c("#64507F")
	}))
}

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
