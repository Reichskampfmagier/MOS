package main

import (
	"bytes"
	"fmt"
	"image/png"
	"math"
	"strings"

	"charm.land/lipgloss/v2"

	"mos/internal/diskpic"
	"mos/internal/theme"
)

// Картинка диска справа от списка в шаге space — значок из тонких линий
// по макету «hdd — иконка». Корпус и всё, что на нём (винты, разъёмы,
// головка), всегда зелёные. Внутри — куски диска по порядку, сверху (у hdd —
// от верха по часовой стрелке) — начало диска. Вид — по типу диска:
//   - nvme — планка M.2: вырез под винт сверху, контакты с ключом снизу,
//     куски — полосами вдоль всей платы (без чипов: так больше места);
//   - ssd — коробка 2,5" с разъёмами SATA снизу, куски — полосами;
//   - hdd — коробка с пластиной: куски — сектора поперёк дорожек, сбоку —
//     головка в покое.
//
// Цвет куска — его состояние:
//   - раздел — фиолетовый (Busy), смонтирован — тёмный насыщенный
//     фиолетовый (BusyDeep);
//   - свободно — оранжевый пунктир (Paused);
//   - под Linux — зелёный (Active);
//   - к удалению — красный контур с ×.
//
// Залитые полосы ssd и nvme — с блоками (тёмные черты поперёк), кусок под
// курсором залит ярче. Размер куска — по его доле, но не меньше видимого:
// маленький раздел EFI тоже виден. Под картинкой — тип и размер диска.
//
// Рисует internal/diskpic.

const (
	diskPicID   = 0x10C300
	diskPicRows = 8
)

// diskPicCols — ширина картинки диска в знаках.
func (m model) diskPicCols() int {
	return int(math.Ceil(diskpic.W / diskpic.H * float64(diskPicRows*m.ch) / float64(m.cw)))
}

// diskCell — ширина ячейки картинки в знаках (с воздухом).
func (m model) diskCell() int { return m.diskPicCols() + 2*lockPad }

// diskPicFits — ячейка картинки помещается справа в части шириной w.
func (m model) diskPicFits(w int) bool {
	f := &m.space
	return m.cw > 0 && m.ch > 0 && len(f.disks) > 0 && w-m.diskCell()-1 >= leftMinW
}

// picDisk — диск, который показывает картинка: тот, где курсор.
func (m model) picDisk() (int, int) {
	f := &m.space
	rows := f.rows()
	if len(rows) == 0 {
		return 0, -1
	}
	r := rows[min(f.row, len(rows)-1)]
	return r.disk, r.seg
}

// diskCells — куски диска di по порядку.
func (m model) diskCells(di, cursor int) []diskpic.Cell {
	st, f := m.st, &m.space
	d := f.disks[di]
	var out []diskpic.Cell
	for i, s := range d.segs {
		c := diskpic.Cell{Frac: float64(s.size()) / float64(d.size), Cur: i == cursor && m.inside, Fill: true}
		switch f.segState(di, i) {
		case stLinux:
			c.C = st.Active
		case stDeleted:
			c.C, c.Fill, c.Cross = st.Color(theme.Off), false, true
		case stBusy:
			c.C = st.BusyDeep
		case stFree:
			c.C, c.Fill, c.Dash = st.Color(theme.Paused), false, true
		default:
			c.C = st.Color(theme.Busy)
		}
		out = append(out, c)
	}
	return out
}

// diskSpec — картинка диска под курсором для терминала.
func (m model) diskSpec() theme.PicSpec {
	st, cw, ch, cols := m.st, m.cw, m.ch, m.diskPicCols()
	di, seg := m.picDisk()
	kind := m.space.kindOf(di)
	cells := m.diskCells(di, seg)
	key := fmt.Sprintf("%dx%d@%dx%d %d %v %v %v", cols, diskPicRows, cw, ch, kind, cells, st.Bg, st.Active)
	return theme.PicSpec{Key: key, Cols: cols, Rows: diskPicRows, Draw: func() []byte {
		var b bytes.Buffer
		png.Encode(&b, diskpic.Draw(st, cols*cw, diskPicRows*ch, lineWidth(ch), kind, cells).Image())
		return b.Bytes()
	}}
}

// diskPicLines — ячейка картинки шириной cell: картинка, пустая строка,
// тип и размер диска.
func (m model) diskPicLines(cell int) []string {
	cols := m.diskPicCols()
	id := m.diskPics.View(m.diskSpec().Key)
	var out []string
	for r := range diskPicRows {
		if id == 0 {
			out = append(out, "")
		} else {
			out = append(out, strings.Repeat(" ", lockPad)+theme.PlaceholderRow(id, r, cols))
		}
	}
	di, _ := m.picDisk()
	d := m.space.disks[di]
	return append(out, "", lipgloss.PlaceHorizontal(cell, lipgloss.Center,
		m.st.Header.Render(m.space.kindOf(di).String()+" · "+humanSize(d.size))))
}
