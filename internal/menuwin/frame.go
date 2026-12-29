package menuwin

import (
	"fmt"
	"image/color"
	"strings"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

// Вид меню — та же строка с цветами, что ушла бы в терминал. Графическому
// слою она отдаётся частями одного цвета, каждая — со своей колонкой: в Qt
// ширина знаков из запасного шрифта бывает другой, и без колонок строка
// поехала бы.

// seg — часть строки.
type seg struct {
	X    int    `json:"x"`           // колонка
	N    int    `json:"n"`           // сколько колонок занимает
	T    string `json:"t"`           // текст
	C    string `json:"c,omitempty"` // цвет текста; "" — обычный
	B    string `json:"b,omitempty"` // фон; "" — нет
	Line bool   `json:"l,omitempty"` // T — знак рамки, повторённый на N колонок: рисуется линией
}

// frameSigns — знаки рамки: линии, а не буквы, иначе между строками они не
// смыкаются.
const frameSigns = "─│┌┐└┘├┤┬┴┼"

func hex(c color.Color) string {
	if c == nil {
		return ""
	}
	r, g, b, _ := c.RGBA()
	return fmt.Sprintf("#%02x%02x%02x", r>>8, g>>8, b>>8)
}

// plain — знак есть в любом моноширинном шрифте (латиница, греческий,
// кириллица): такие идут подряд одной частью, остальные — каждый своей.
func plain(s string) bool {
	r := []rune(s)
	return len(r) == 1 && r[0] < 0x530
}

// segments разбирает строку вида на части.
func segments(line string) []seg {
	w := ansi.StringWidth(line)
	if w == 0 {
		return []seg{}
	}
	buf := uv.NewScreenBuffer(w, 1)
	uv.NewStyledString(line).Draw(buf, uv.Rect(0, 0, w, 1))
	out := []seg{}
	joins := false // к последней части можно дописать
	for x := 0; x < w; x++ {
		c := buf.CellAt(x, 0)
		if c == nil || c.Width == 0 { // вторая половина широкого знака
			continue
		}
		s := seg{X: x, N: c.Width, T: c.Content, C: hex(c.Style.Fg), B: hex(c.Style.Bg)}
		s.Line = strings.Contains(frameSigns, s.T)
		if n := len(out); n > 0 {
			p := &out[n-1]
			same := p.C == s.C && p.B == s.B
			switch {
			case same && s.Line && p.Line && p.T == s.T && s.T == "─":
				p.N++
				continue
			case same && joins && plain(s.T):
				p.N++
				p.T += s.T
				continue
			}
		}
		joins = !s.Line && plain(s.T)
		out = append(out, s)
	}
	return out
}
