package theme

import (
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// Вставка в готовую цветную строку. ansi.Truncate и ansi.TruncateLeft оставляют в обоих
// кусках все цветовые коды строки, и если резать её раз за разом, коды удваиваются с
// каждым разрезом: двадцать линий столбцов — миллион кодов. Здесь строка проходится один
// раз, и коды не множатся.

// Patch — W знаков строки, начиная с X, уступают место Text той же ширины. С Over
// заменяется только этот знак: на другом месте (подпись в линии рамки) всё остаётся.
type Patch struct {
	X, W int
	Text string
	Over string
}

// Splice — строка s с заменами list: по возрастанию X, друг друга не задевают.
func Splice(s string, list ...Patch) string {
	var out strings.Builder
	out.Grow(len(s) + 32*len(list))
	var pen string // цвета, включённые к этому месту
	var state byte
	x, i := 0, 0       // знак строки, замена
	open := false      // внутри замены: её Text уже стоит, прежнее пропускается
	finish := func() { // замена кончилась — вернуть цвета
		out.WriteString(pen)
		open = false
		i++
	}
	for len(s) > 0 {
		if open && x >= list[i].X+list[i].W {
			finish()
		}
		for !open && i < len(list) && list[i].X < x { // опоздала: началась внутри широкого знака
			i++
		}
		seq, w, n, next := ansi.DecodeSequence(s, state, nil)
		state = next
		s = s[n:]
		if w == 0 {
			if sgr(seq) {
				if seq == "\x1b[m" || seq == "\x1b[0m" {
					pen = ""
				} else {
					pen += seq
				}
				if open {
					continue
				}
			}
			out.WriteString(seq)
			continue
		}
		if !open && i < len(list) && x+w > list[i].X {
			if p := list[i]; p.Over != "" && p.Over != seq {
				i++
			} else {
				if pen != "" {
					out.WriteString("\x1b[m")
				}
				out.WriteString(strings.Repeat(" ", p.X-x)) // от широкого знака осталась половина
				out.WriteString(p.Text)
				open = true
			}
		}
		if !open {
			out.WriteString(seq)
		} else if past := x + w - list[i].X - list[i].W; past > 0 {
			x += w
			finish()
			out.WriteString(strings.Repeat(" ", past))
			continue
		}
		x += w
	}
	if !open && i < len(list) && x == list[i].X && list[i].Over == "" { // сразу за концом строки
		out.WriteString(list[i].Text)
	}
	return out.String()
}

// sgr — код цвета или начертания.
func sgr(seq string) bool {
	return strings.HasPrefix(seq, "\x1b[") && strings.HasSuffix(seq, "m") && len(seq) > 2 && seq[2] != '>' && seq[2] != '?'
}
