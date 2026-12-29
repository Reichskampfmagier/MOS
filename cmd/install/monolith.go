package main

import (
	"bytes"
	"fmt"
	"image/png"
	"math"
	"strings"

	"charm.land/lipgloss/v2"

	"mos/internal/monolith"
	"mos/internal/theme"
)

// Монолит — картинка справа от списка в шаге layout, по макету «монолит —
// иконка»: пятигранная призма, гранью к зрителю, из срезов снизу вверх:
//   - / — залит, с блоками (тёмные черты через равный шаг);
//   - /home — просто залит: самый обычный раздел;
//   - swap — косая штриховка: это память, а не файлы;
//   - free — оранжевый пунктир без заливки, всегда сверху;
//   - сверху — крышка: верхняя грань и пустой срез.
//
// Высота среза — по размеру, но не меньше 3 % (маленький swap виден);
// строк с размером 0 нет. У btrfs / и /home — одна часть: у подтомов нет
// своего размера. Срез строки под курсором залит ярче. При шифровании
// вокруг всего, что в LUKS (кроме free), — оболочка. Всё зелёное, кроме
// free. Рисование — internal/monolith. Под картинкой — «ext4 · luks · 249G».
const (
	monoID   = 0x10D000 // много номеров: картинка меняется с размерами
	monoRows = 8
)

// monoSlice — срез монолита и чья это строка.
type monoSlice struct {
	part part
	monolith.Slice
}

// monoSlices — срезы снизу вверх: /, /home, swap, free (без пустых).
func (f *layoutForm) monoSlices() []monoSlice {
	var parts []part
	total := 0.0
	for i := range nParts {
		if f.size[i] > 0 {
			parts = append(parts, i)
			total += float64(f.size[i])
		}
	}
	if len(parts) == 0 {
		return nil
	}
	fracs := make([]float64, len(parts))
	for j, i := range parts {
		fracs[j] = float64(f.size[i]) / total
	}
	var out []monoSlice
	for j, s := range monolith.Stack(fracs) {
		out = append(out, monoSlice{parts[j], s})
	}
	return out
}

// monoCols — ширина картинки в знаках.
func (m model) monoCols() int {
	return int(math.Ceil(monolith.W / monolith.H * float64(monoRows*m.ch) / float64(m.cw)))
}

// monoCell — ширина ячейки картинки в знаках (с воздухом): не уже
// подписи.
func (m model) monoCell() int {
	return max(m.monoCols()+2*lockPad, lipgloss.Width(m.monoCaption())+2)
}

// monoMinW — список слева от монолита не уже: строки пароля длинные.
const monoMinW = 52

// monoFits — ячейка монолита помещается справа в части шириной w.
func (m model) monoFits(w int) bool {
	return m.cw > 0 && m.ch > 0 && w-m.monoCell()-1 >= monoMinW
}

// monoCaption — подпись под монолитом: ext4 · luks · 249G.
func (m model) monoCaption() string {
	f := &m.layout
	s := fsNames[f.fs]
	if f.crypt {
		s += " · luks"
	}
	return s + " · " + sizeText(f.total)
}

// monoCur — срез под курсором; -1 — курсор не на размерах.
func (m model) monoCur() part {
	f := &m.layout
	if !m.inside || f.row >= int(nParts) || f.fsMenu || f.menu {
		return -1
	}
	return part(f.row)
}

// monoSpec — монолит для терминала сейчас. В ключе — уровни в пикселях:
// размер на 1G, который не сдвигает ни одного пикселя, — та же картинка.
func (m model) monoSpec() theme.PicSpec {
	st, cw, ch, cols, f := m.st, m.cw, m.ch, m.monoCols(), &m.layout
	slices := f.monoSlices()
	cur, crypt := m.monoCur(), f.crypt
	k := min(float64(cols*cw)/monolith.W, float64(monoRows*ch)/monolith.H)
	var lv []string
	for _, s := range slices {
		lv = append(lv, fmt.Sprintf("%d:%.0f-%.0f", s.part, s.Top*k, s.Bottom*k))
	}
	key := fmt.Sprintf("%dx%d@%dx%d %v %d %v %v %v", cols, monoRows, cw, ch, lv, cur, crypt, st.Bg, st.Active)
	return theme.PicSpec{Key: key, Cols: cols, Rows: monoRows, Draw: func() []byte {
		var b bytes.Buffer
		png.Encode(&b, drawMonolith(st, cols*cw, monoRows*ch, lineWidth(ch), slices, cur, crypt).Image())
		return b.Bytes()
	}}
}

// monoLines — ячейка монолита шириной cell: картинка, пустая строка,
// подпись.
func (m model) monoLines(cell int) []string {
	cols := m.monoCols()
	id := m.monoPics.View(m.monoSpec().Key)
	pad := strings.Repeat(" ", (cell-cols)/2)
	var out []string
	for r := range monoRows {
		if id == 0 {
			out = append(out, "")
		} else {
			out = append(out, pad+theme.PlaceholderRow(id, r, cols))
		}
	}
	return append(out, "", lipgloss.PlaceHorizontal(cell, lipgloss.Center, m.st.Header.Render(m.monoCaption())))
}

// drawMonolith рисует монолит в картинку w×h пикселей линиями толщиной t.
func drawMonolith(st theme.Styles, w, h int, t float64, slices []monoSlice, cur part, crypt bool) *theme.Picture {
	var out []monolith.Slice
	for _, s := range slices {
		isCur := s.part == cur
		pick := func(on, off float64) float64 {
			if isCur {
				return on
			}
			return off
		}
		d := s.Slice
		d.C, d.Shell = st.Active, crypt
		switch s.part {
		case partFree:
			d.C, d.Alpha, d.Dash, d.Shell = st.Color(theme.Paused), pick(0.3, 0), true, false
		case partSwap:
			d.Alpha, d.Hatch = pick(0.95, 0.55), true
		default:
			d.Alpha, d.Blocks = pick(0.72, 0.34), s.part == partRoot
		}
		out = append(out, d)
	}
	p := theme.NewPicture(w, h)
	monolith.Draw(p, st, w, h, t, out)
	return p
}
