package main

// Раскладка окна. Рамка во весь терминал, под ней — строка подсказок:
//
//	┌─ files ──────────┬─ вкладки ─────────────────────────────────┐
//	│ дерево           │ редактор                                  │
//	│                  │                                           │
//	└──────────────────┴─ путь ─ режим ─ строка:столбец ───────────┘
//	  alt+←→ focus · alt+v panels · ctrl+q quit
//
// Зоны три: дерево слева, редактор в центре, справа — будущий
// blackboard (пока его нет). Редактору достаётся то, что осталось от
// панелей. Граница между деревом и редактором тянется мышью.
//
// Текст заметки — колонкой посередине редактора, не шире TextWMax: длинную
// строку трудно читать, глаз теряет начало следующей. Лишнее место поровну
// слева и справа; его мало — колонка во весь редактор, без отступов.

const (
	// TextWMax — самая широкая колонка текста в знаках (выбор автора).
	TextWMax = 82

	// PagePad — сколько знаков листа под текстом видно по бокам от колонки
	// (render.go). Места меньше — лист доходит до рамки.
	PagePad = 4

	TreeWDef = 30 // ширина дерева по умолчанию (без линии справа)
	TreeWMin = 12 // уже дерево не тянется

	// Самый узкий редактор, при котором дерево ещё показывается. Места
	// меньше — дерево сначала сужается, потом прячется само (выбор в меню
	// Alt+V при этом не меняется).
	EditorWMin = 40

	// Самое маленькое окно. Меньше — сообщение вместо окна.
	MinW = 30
	MinH = 8

	// Боковое меню таблицы (side.go).
	SideWDef = 30
	SideWMin = 18
	// Таблице рядом с меню осталось бы меньше — меню ложится поверх неё.
	SideTableMin = 40
)

// layout — что где на экране. Столбцы — от левого края окна.
type layout struct {
	small bool // окно меньше MinW×MinH
	tree  bool // дерево видно
	treeW int  // ширина дерева (без линии справа); 0 — не видно
	editX int  // первый столбец редактора
	editW int  // ширина редактора
	textX int  // первый столбец колонки текста (сетки Neovim)
	textW int  // ширина колонки текста: editW, но не больше TextWMax
	h     int  // строк внутри рамки
	gridX int  // столбец сетки Neovim, с которого начинается колонка
	gridW int  // ширина всей сетки

	// Двойная вкладка (split.go): две колонки. textX, textW и gridX — той,
	// где курсор; другая — l.on.
	two   bool
	panes [2]pane
	sep   int // столбец линии между ними

	look stampLook // время слева от текста журнала (bericht.go)

	// Боковое меню — у таблицы и журнала. Рядом с ними, а тесно (over) — поверх,
	// пока в нём фокус.
	side  bool
	over  bool
	open  bool // оно сейчас на экране
	sideX int  // первый столбец; перед ним — граница
	sideW int

	sideRoom int // сколько рядом с ним остаётся самое меньшее
}

// withSide — l с боковым меню шириной w (0 — по умолчанию). focus — фокус в нём.
// Рядом с ним остаётся не меньше room, иначе оно — поверх. Колонка текста прежняя:
// Neovim под таблицей незачем менять размер.
func (l layout) withSide(w, room int, focus bool) layout {
	if w <= 0 {
		w = SideWDef
	}
	w = max(w, SideWMin)
	l.side, l.sideRoom = true, room
	if left := l.editW - w - 1; left >= room {
		l.open, l.sideW, l.editW = true, w, left
		l.sideX = l.editX + l.editW + 1
		return l
	}
	l.over, l.open = true, focus
	l.sideW = min(w, l.editW-2)
	l.sideX = l.editX + l.editW - l.sideW
	return l
}

// inSide — столбец x экрана — в боковом меню или на его границе.
func (l layout) inSide(x int) bool { return l.open && x >= l.sideX-1 }

// dragSideW — ширина меню, когда его границу тянут в столбец x окна шириной w.
func (l layout) dragSideW(x, w int) int {
	most := l.editW - 2
	if !l.over {
		most = l.editW + l.sideW - l.sideRoom
	}
	return max(min(w-2-x, most), SideWMin)
}

// pane — колонка текста: первый столбец на экране, ширина, первый столбец
// в сетке Neovim.
type pane struct {
	x, w, grid int
	look       stampLook
}

// newLayout — раскладка для терминала w×h. wantTree — дерево выбрано в
// меню Alt+V, treeW — его запомненная ширина (0 — по умолчанию).
func newLayout(w, h int, wantTree bool, treeW int) layout {
	if w < MinW || h < MinH {
		return layout{small: true}
	}
	l := layout{h: innerH(h), editX: 1, editW: w - 2}
	if !wantTree {
		return l.column()
	}
	if treeW <= 0 {
		treeW = TreeWDef
	}
	tw := min(treeW, maxTreeW(w))
	if tw < TreeWMin {
		return l.column() // тесно — дерево прячется
	}
	l.tree, l.treeW = true, tw
	l.editX = 1 + tw + 1 // рамка, дерево, граница
	l.editW = w - 2 - tw - 1
	return l.column()
}

// column — l с колонкой текста посередине редактора. Лишнее место не
// делится пополам — столбец остаётся справа.
func (l layout) column() layout {
	l.textW = min(l.editW, TextWMax)
	l.textX = l.editX + (l.editW-l.textW)/2
	l.gridX, l.gridW = 0, l.textW
	return l
}

// PaneGap — самый узкий зазор двойной вкладки: по обе стороны каждого
// текста. Между ними — ещё линия.
const PaneGap = 2

// halves — l с двумя колонками одной ширины: мало места — уже обе, много —
// лишнее поровну по обе стороны каждой, между ними — линия. gridW — какая сетка у Neovim
// сейчас (0 — уже нужная): окна в ней делят её пополам, между ними столбец.
//
// looks — время в них, если там журнал: слева от него — место под время (bericht.go).
func (l layout) halves(gridW int, looks [2]stampLook) layout {
	w := min((l.editW-4*PaneGap-1)/2, TextWMax)
	for k := range looks {
		if looks[k].w > 0 {
			looks[k] = looks[k].fit((l.editW-1)/2 - PaneGap)
			w = min(w, (l.editW-1)/2-looks[k].tight()-PaneGap)
		}
	}
	w = max(w, 1)
	gap := (l.editW - 2*w - 1) / 4
	l.gridW, l.two = 2*w+1, true
	now := w
	if gridW > 0 {
		now = max((gridW-1)/2, 1)
	}
	l.panes = [2]pane{
		{l.editX + gap, min(w, now), 0, looks[0]},
		{l.editX + l.editW - gap - w, min(w, now), now + 1, looks[1]},
	}
	l.sep = l.editX + l.editW/2
	for k, from := range [2]int{l.editX, l.sep + 1} {
		if looks[k].w > 0 {
			l.panes[k].x = max(l.panes[k].x, min(from+looks[k].lead(), from+(l.editW-1)/2-PaneGap-w))
		}
	}
	return l.on(0)
}

// on — l, где колонка текста — k-я (0 — первая). У обычной вкладки она одна.
func (l layout) on(k int) layout {
	if l.two {
		p := l.panes[k]
		l.textX, l.textW, l.gridX, l.look = p.x, p.w, p.grid, p.look
	}
	return l
}

// half — у какой колонки столбец x экрана.
func (l layout) half(x int) int {
	if l.two && x >= l.sep {
		return 1
	}
	return 0
}

// maxTreeW — самое широкое дерево в окне шириной w: редактору остаётся
// EditorWMin.
func maxTreeW(w int) int { return w - 2 - 1 - EditorWMin }

// dragTreeW — ширина дерева, когда границу тянут мышью в столбец x окна
// шириной w: не уже TreeWMin и не шире maxTreeW.
func dragTreeW(x, w int) int {
	return max(min(x-1, maxTreeW(w)), TreeWMin)
}

// border — столбец границы между деревом и редактором; -1 — дерева нет.
func (l layout) border() int {
	if !l.tree {
		return -1
	}
	return 1 + l.treeW
}

// innerH — строк внутри рамки: без верхней и нижней линии и строки
// подсказок.
func innerH(h int) int { return h - 3 }
