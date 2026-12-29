package main

import (
	"bytes"
	"cmp"
	"fmt"
	"image/color"
	"image/png"
	"math"
	"slices"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"mos/internal/diskpic"
	"mos/internal/disktool"
	"mos/internal/theme"
)

// Миниатюры справа: сначала /home, правее /. Корпус — по типу диска
// (internal/diskpic), внутри куски по размеру, от каждого линия к подписи.
// Зелёный — обычные файлы, оранжевый — то, что можно очистить, красный с × —
// выбранное для очистки, серый пунктир — свободно.

const (
	minPicRows = 8
	maxPicRows = 24
	labelCols  = 21 // подпись: имя и размер
	gutter     = 3  // от корпуса до подписи: место для наклона линии
	picGap     = 3  // между текстом и картинками
	minShare   = 1 << 20
)

// piece — кусок миниатюры.
type piece struct {
	name string
	size int64
	kind pieceKind
}

type pieceKind int

const (
	pcFiles pieceKind = iota
	pcTemp
	pcChosen
	pcFree
)

// pieces — куски разделов: /home и /, или один на двоих.
func (m model) pieces() [][]piece {
	if !m.known || !m.counted {
		return nil
	}
	// Сколько из отмеченного — временное, корзина и программы (сироты).
	var tempHome, tempRoot, trash, orphans int64
	// Красное — только там, где отмечают: в сводке временное — временное.
	var its []disktool.Item
	if m.tab == tabManual || m.cleaning() {
		its, _ = m.chosen()
	}
	for _, it := range its {
		switch {
		case it.Kind == disktool.Trash:
			trash += it.Size
		case it.Kind == disktool.Orphans:
			orphans += it.Size
		case it.Root():
			tempRoot += it.Size
		default:
			tempHome += it.Size
		}
	}
	finish := func(files []piece, used, temp, trashLeft, chosen, free int64) []piece {
		for _, p := range files {
			used -= p.size
		}
		files = append(files, piece{"other", used - max(temp, 0) - max(trashLeft, 0) - chosen, pcFiles},
			piece{disktool.Temporary, temp, pcTemp}, piece{disktool.TrashName, trashLeft, pcTemp},
			piece{"to clear", chosen, pcChosen}, piece{"free", free, pcFree})
		return slices.DeleteFunc(files, func(p piece) bool { return p.size < minShare })
	}
	row := func(u disktool.Usage, name string) int64 {
		for _, r := range u.Rows {
			if r.Name == name {
				return r.Size
			}
		}
		return 0
	}
	system := []piece{{"programs", row(m.usageRoot, "programs") - orphans, pcFiles}, {"system", row(m.usageRoot, "system"), pcFiles}}
	h, r, v := m.usageHome, m.usageRoot, m.vols
	if v.shared {
		files := append([]piece{{"home", h.Sum - h.Temp - h.Trash, pcFiles}}, system...)
		return [][]piece{finish(files, v.root.Used, h.Temp+r.Temp-tempHome-tempRoot, h.Trash-trash, tempHome+tempRoot+trash+orphans, v.root.Free)}
	}
	var files []piece
	for _, x := range h.Rows {
		if !x.Temp && len(files) < 3 {
			files = append(files, piece{x.Name, x.Size, pcFiles})
		}
	}
	return [][]piece{
		finish(files, v.home.Used, h.Temp-tempHome, h.Trash-trash, tempHome+trash, v.home.Free),
		finish(system, v.root.Used, r.Temp-tempRoot, 0, tempRoot+orphans, v.root.Free),
	}
}

func (m model) disks() []disktool.Volume {
	if m.vols.shared {
		return []disktool.Volume{m.vols.root}
	}
	return []disktool.Volume{m.vols.home, m.vols.root}
}

// cellSize — клетка терминала в пикселях. Переменная — для тестов.
var cellSize = func() (int, int) {
	if !theme.GraphicsOK() {
		return 0, 0
	}
	return theme.CellSize()
}

// picPlan — какими вышли миниатюры: места мало — меньше, потом без
// подписей, потом никаких.
type picPlan struct {
	rows   int
	labels bool
	ok     bool
}

func diskCols(k diskpic.Kind, rows, cw, ch int) int {
	return int(math.Ceil(k.Width() / diskpic.H * float64(rows*ch) / float64(cw)))
}

// plan — миниатюры высотой до h строк справа от текста.
func (m model) plan(h int) picPlan {
	cw, ch := cellSize()
	if cw <= 0 || ch <= 0 || m.width <= 0 || !m.known || !m.counted {
		return picPlan{}
	}
	room := m.width - textW - picGap
	for _, labels := range []bool{true, false} {
		for rows := min(h, maxPicRows); rows >= minPicRows; rows-- {
			w := 0
			for i, d := range m.disks() {
				if i > 0 {
					w += picGap
				}
				w += diskCols(d.Kind, rows, cw, ch)
				if labels {
					w += gutter + labelCols
				}
			}
			if w <= room {
				return picPlan{rows, labels, true}
			}
		}
	}
	return picPlan{}
}

// lit — цвет куска. Удаляемое мигает.
func (m model) lit(k pieceKind) color.Color {
	switch k {
	case pcFiles:
		return m.st.Active
	case pcTemp:
		return m.st.Color(theme.Paused)
	case pcFree:
		return m.st.Gray[1]
	}
	if m.cleaning() && !theme.ProgressOn(m.now) {
		return m.st.Gray[0]
	}
	return m.st.Color(theme.Off)
}

// picSpecs — картинки для терминала.
func (m model) picSpecs() []theme.PicSpec {
	p := m.plan(m.picHeight())
	if !p.ok {
		return nil
	}
	var out []theme.PicSpec
	for i, ps := range m.pieces() {
		out = append(out, m.picSpec(i, ps, p))
	}
	return out
}

func (m model) picSpec(i int, ps []piece, p picPlan) theme.PicSpec {
	st, d := m.st, m.disks()[i]
	cw, ch := cellSize()
	cols := diskCols(d.Kind, p.rows, cw, ch)
	wide := cols
	if p.labels {
		wide += gutter
	}
	cells := make([]diskpic.Cell, len(ps))
	for j, x := range ps {
		cells[j] = diskpic.Cell{Frac: float64(x.size) / float64(max(d.Used+d.Free, 1)), C: m.lit(x.kind),
			Fill: x.kind == pcFiles || x.kind == pcTemp, Dash: x.kind == pcFree, Cross: x.kind == pcChosen}
	}
	key := fmt.Sprintf("%d %dx%d@%dx%d %d %v %v %v", i, wide, p.rows, cw, ch, d.Kind, cells, st.Bg, p.labels)
	return theme.PicSpec{Key: key, Cols: wide, Rows: p.rows, Draw: func() []byte {
		t := max(1, math.Round(float64(ch)/18))
		img := theme.NewPicture(wide*cw, p.rows*ch)
		at := diskpic.DrawOn(img, st, cols*cw, p.rows*ch, t, d.Kind, cells)
		if p.labels {
			body := float64(cols*cw) + float64(cw)/2 // за корпусом
			for j, row := range labelRows(at, p.rows, ch) {
				y := (float64(row) + 0.5) * float64(ch)
				c := st.Gray[2]
				img.Line(at[j].X, at[j].Y, body, at[j].Y, t, 0, c)
				img.Line(body, at[j].Y, float64(wide*cw)-2*t, y, t, t/2, c)
				if d.Kind == diskpic.HDD { // линия начинается внутри сектора
					img.Ring(at[j].X, at[j].Y, t, 2*t, c)
				}
			}
		}
		var b bytes.Buffer
		png.Encode(&b, img.Image())
		return b.Bytes()
	}}
}

// labelRows — строки подписей: напротив своих кусков, но не ближе строки
// друг к другу.
func labelRows(at []diskpic.Point, rows, ch int) []int {
	order := make([]int, len(at))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(a, b int) int { return cmp.Compare(at[a].Y, at[b].Y) })
	out := make([]int, len(at))
	next := 0
	for n, i := range order {
		r := max(int(at[i].Y)/ch, next)
		r = max(min(r, rows-len(order)+n), 0) // остальным ещё нужно место ниже
		out[i], next = r, r+1
	}
	return out
}

// picLines — миниатюра i с подписями, строками.
func (m model) picLines(i int, ps []piece, p picPlan) []string {
	d := m.disks()[i]
	cw, ch := cellSize()
	cols := diskCols(d.Kind, p.rows, cw, ch)
	spec := m.picSpec(i, ps, p)
	labels := make([]string, p.rows)
	if p.labels {
		// Где куски, знает рисование: повторяем его на пустой картинке.
		cells := make([]diskpic.Cell, len(ps))
		for j, x := range ps {
			cells[j] = diskpic.Cell{Frac: float64(x.size) / float64(max(d.Used+d.Free, 1)), C: m.st.Bg}
		}
		at := diskpic.DrawOn(theme.NewPicture(1, 1), m.st, cols*cw, p.rows*ch, 1, d.Kind, cells)
		for j, row := range labelRows(at, p.rows, ch) {
			labels[row] = m.label(ps[j])
		}
	}
	out := make([]string, p.rows)
	for r := range out {
		if id := m.pics[i].View(spec.Key); id != 0 { // новая ещё рисуется — видна прежняя
			out[r] = theme.PlaceholderRow(id, r, spec.Cols)
		} else {
			out[r] = strings.Repeat(" ", spec.Cols)
		}
		if p.labels {
			out[r] += pad(labels[r], labelCols)
		}
	}
	return out
}

func (m model) label(p piece) string {
	size := disktool.Human(p.size)
	name := p.name
	if p.kind == pcChosen {
		name = theme.GlyphOff + " " + name
	}
	fg := func(c color.Color, s string) string { return lipgloss.NewStyle().Foreground(c).Render(s) }
	c := m.st.Gray[2]
	if p.kind == pcChosen || p.kind == pcTemp {
		c = m.lit(p.kind)
	}
	return " " + fg(c, disktool.Short(name, labelCols-3-len(size))) + " " + fg(m.st.Gray[1], size)
}

func pad(r string, n int) string {
	r = ansi.Truncate(r, n, "…")
	return r + strings.Repeat(" ", max(n-lipgloss.Width(r), 0))
}
