package main

import (
	"fmt"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"mos/internal/theme"
)

// Список вариантов в меню F (theme.Choice): цвет, линия, размер, группа…
// Пока по нему двигаются, выделенные объекты на карте нарисованы так, как
// будут с выбранным вариантом; сам холст при этом не меняется (drawSnap).
// Enter оставляет вариант — одна правка в истории, Esc — всё как было.

// propPick — открытый список; Now — вариант, который стоит сейчас, -1 — у
// выделенных разные.
type propPick struct {
	theme.Choice
	change []func(*object) // что делает вариант с объектом; у меню группы — нет
	groups []string        // меню группы: куда её положить
	moved  bool            // по списку двигались: вариант виден на карте
}

// newPick — список values: cur — что стоит у первого объекта (нет среди
// вариантов — встаёт первым: из старого файла), same — у всех ли так.
func newPick[T comparable](values []T, cur T, same bool, label func(T) string, set func(*object, T)) *propPick {
	if !slices.Contains(values, cur) {
		values = append([]T{cur}, values...)
	}
	p := &propPick{}
	p.Marks, p.Now = true, slices.Index(values, cur)
	p.Sel = p.Now
	if !same {
		p.Now = -1
	}
	for _, v := range values {
		p.Items = append(p.Items, theme.ChoiceItem{Label: label(v)})
		p.change = append(p.change, func(o *object) { set(o, v) })
	}
	return p
}

// newPropPick — список вариантов пункта it у объектов objs.
func (m model) newPropPick(objs []object, it propItem) *propPick {
	o := objs[0]
	text := func(s string) string { return s }
	var colors []string
	for _, c := range m.st.Map.Draw {
		colors = append(colors, c.Name)
	}
	paint := func(p *propPick) *propPick {
		for i := range p.Items {
			if slices.Contains(colors, p.Items[i].Label) {
				p.Items[i].Color = drawColor(m.st.Map, p.Items[i].Label)
			}
		}
		return p
	}
	str := func(values []string, get func(object) string, label func(string) string, set func(*object, string)) *propPick {
		cur, same := common(objs, get)
		if !same {
			cur = get(o)
		}
		return newPick(values, cur, same, label, set)
	}
	num := func(values []int, get func(object) int, label func(int) string, set func(*object, int)) *propPick {
		cur, same := common(objs, get)
		if !same {
			cur = get(o)
		}
		return newPick(values, cur, same, label, set)
	}
	textSize, imgSize := func(o object) int { return o.Style.TextSize }, func(o object) int { return o.Style.ImgSize }
	setText, setImg := func(o *object, v int) { o.Style.TextSize = v }, func(o *object, v int) { o.Style.ImgSize = v }
	// Другой масштаб — размер, который на экране сейчас такой же.
	scale := func(get func(object) int, set func(*object, int), img bool) *propPick {
		cur, same := common(objs, func(o object) string { return sizeScale(get(o)) })
		if !same {
			cur = sizeScale(get(o))
		}
		other := m.rescale(o, get(o), img)
		return newPick(sizeScales, cur, same, text, func(x *object, v string) {
			switch {
			case sizeScale(get(*x)) == v: // уже в нём — размер свой
			case v == cur:
				set(x, get(o))
			default:
				set(x, other)
			}
		})
	}
	switch it.name {
	case "group":
		none := func(s string) string { return or(s, "—") }
		return str(append([]string{""}, m.cv.allGroups()...), func(o object) string { return o.Group }, none,
			func(o *object, v string) { o.Group = v })
	case "color":
		if len(colors) == 0 {
			return nil
		}
		return paint(str(colors, func(o object) string { return or(o.Style.Color, colors[0]) }, text,
			func(o *object, v string) { o.Style.Color = v }))
	case "line":
		return str(lineTypes, func(o object) string { return or(o.Style.Line, "solid") }, text,
			func(o *object, v string) { o.Style.Line = v })
	case "fill":
		return num(fillSteps, func(o object) int { return o.Style.Fill }, fillName, func(o *object, v int) { o.Style.Fill = v })
	case "text position":
		return str(textPositions, func(o object) string { return or(o.Style.TextPos, "bottom") }, text,
			func(o *object, v string) { o.Style.TextPos = v })
	case "image position":
		return str(imgPositions, func(o object) string { return or(o.Style.ImgPos, "center") }, text,
			func(o *object, v string) { o.Style.ImgPos = v })
	case "text color": // "" — как у точки
		return paint(str(append([]string{""}, colors...), func(o object) string { return o.Style.TextColor },
			func(s string) string { return or(s, "as point") }, func(o *object, v string) { o.Style.TextColor = v }))
	case "text scale":
		return scale(textSize, setText, false)
	case "image scale":
		return scale(imgSize, setImg, true)
	case "text size":
		return num(sizesFor(o.Style.TextSize, textScreens), textSize, sizeName, setText)
	case "image size":
		return num(sizesFor(o.Style.ImgSize, imgScreens), imgSize, sizeName, setImg)
	}
	return nil
}

// fillName — заливка словами.
func fillName(pct int) string {
	if pct == 0 {
		return "off"
	}
	return fmt.Sprintf("%d%%", pct)
}

// press — клавиша в списке; picked — что выбрали, -1 — ничего (или то же,
// что и было).
func (m *model) pressPick(k string) (p propPick, picked int) {
	p = *m.pr.choice
	sel := p.Sel
	picked, done := p.Press(k)
	p.moved = p.moved || p.Sel != sel
	if m.pr.choice = &p; done {
		m.pr.choice = nil
	}
	if picked == p.Now {
		picked = -1
	}
	return p, picked
}

// pickKeyProp — клавиша в открытом списке свойств.
func (m model) pickKeyProp(objs []object, k string) (model, tea.Cmd) {
	p, picked := m.pressPick(k)
	if picked < 0 {
		return m, nil
	}
	return m.setProp(p.change[picked])
}

// preview — объекты objs с вариантом, на котором стоит курсор списка.
func (m model) preview(objs []object) []object {
	p := m.pr.choice
	if p == nil || !p.moved || p.change == nil {
		return objs
	}
	out := slices.Clone(objs)
	for i := range out {
		p.change[p.Sel](&out[i])
	}
	return out
}

// previewKey — что показано из списка: в ключ кадра.
func (m model) previewKey() string {
	if p := m.pr.choice; p != nil && p.moved && p.change != nil {
		return fmt.Sprint(m.menuSel, " ", p.Sel)
	}
	return ""
}

// pickRows — строки списка для меню шириной inner; не больше room: длинный
// (группы, размеры в метрах) прокручивается за курсором.
func (m model) pickRowsProp(st theme.Styles, room int) []string {
	p := m.pr.choice
	if p == nil {
		return nil
	}
	rows := st.ChoiceLines(p.Choice)
	room = max(room, 3)
	if len(rows) > room {
		top := min(max(p.Sel-room/2, 0), len(rows)-room)
		rows = rows[top : top+room]
	}
	for i := range rows {
		rows[i] = strings.Repeat(" ", 6) + rows[i] // под именем пункта
	}
	return rows
}

// padTo — r, дополненная пробелами до n.
func padTo(r string, n int) string { return r + strings.Repeat(" ", max(n-lipgloss.Width(r), 0)) }
