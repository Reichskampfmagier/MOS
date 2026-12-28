package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"mos/internal/board"
)

// boardHand — доска под рукой: мышь — в точках доски, клавиши — словами.
type boardHand struct {
	t *testing.T
	m model
}

func hand(t *testing.T, text string) *boardHand {
	fakeClip(t)
	return &boardHand{t, boardModel(t, text, 140, 44)}
}

func (h *boardHand) b() *boardTab { return h.m.shownBoard() }

func (h *boardHand) send(msg tea.Msg) { h.t.Helper(); h.m = drive(h.t, h.m, msg) }

func (h *boardHand) down(x, y float64, mod tea.KeyMod) {
	h.t.Helper()
	cx, cy := boardCell(h.t, h.m, x, y)
	h.send(tea.MouseMotionMsg{X: cx, Y: cy})
	h.send(tea.MouseClickMsg{X: cx, Y: cy, Button: tea.MouseLeft, Mod: mod})
}

func (h *boardHand) to(x, y float64, mod tea.KeyMod) {
	h.t.Helper()
	cx, cy := boardCell(h.t, h.m, x, y)
	h.send(tea.MouseMotionMsg{X: cx, Y: cy, Button: tea.MouseLeft, Mod: mod})
}

func (h *boardHand) up(x, y float64, mod tea.KeyMod) {
	h.t.Helper()
	cx, cy := boardCell(h.t, h.m, x, y)
	h.send(tea.MouseReleaseMsg{X: cx, Y: cy, Button: tea.MouseLeft, Mod: mod})
}

func (h *boardHand) click(x, y float64, mod tea.KeyMod) {
	h.t.Helper()
	h.b().click = boardClick{} // не двойной с прошлым
	h.down(x, y, mod)
	h.up(x, y, mod)
}

func (h *boardHand) double(x, y float64) {
	h.t.Helper()
	h.click(x, y, 0)
	h.down(x, y, 0)
	h.up(x, y, 0)
}

func (h *boardHand) drag(x, y, x2, y2 float64, mod tea.KeyMod) {
	h.t.Helper()
	h.b().click = boardClick{}
	h.down(x, y, mod)
	h.to((x+x2)/2, (y+y2)/2, mod)
	h.to(x2, y2, mod)
	h.up(x2, y2, mod)
}

func (h *boardHand) typ(s string) {
	h.t.Helper()
	for _, r := range s {
		h.send(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
}

var boardKeysOf = map[string]tea.KeyPressMsg{
	"enter": {Code: tea.KeyEnter}, "esc": {Code: tea.KeyEscape}, "backspace": {Code: tea.KeyBackspace},
	"left": {Code: tea.KeyLeft}, "right": {Code: tea.KeyRight}, "up": {Code: tea.KeyUp}, "down": {Code: tea.KeyDown},
	"home": {Code: tea.KeyHome}, "end": {Code: tea.KeyEnd},
}

func (h *boardHand) key(keys ...string) {
	h.t.Helper()
	for _, k := range keys {
		var mod tea.KeyMod
		for name, v := range map[string]tea.KeyMod{"ctrl+": tea.ModCtrl, "shift+": tea.ModShift, "alt+": tea.ModAlt} {
			if strings.Contains(k, name) {
				mod |= v
				k = strings.ReplaceAll(k, name, "")
			}
		}
		msg, ok := boardKeysOf[k]
		if !ok {
			msg = tea.KeyPressMsg{Code: []rune(k)[0]}
			if mod == 0 {
				msg.Text = k
			}
		}
		msg.Mod = mod
		h.send(msg)
	}
}

// file — доска, какой она лежит на диске.
func (h *boardHand) file() *board.Board {
	h.t.Helper()
	data, err := os.ReadFile(filepath.Join(h.m.base, "Рыба.board"))
	if err != nil {
		h.t.Fatal(err)
	}
	_, b, err := parseBoard(string(data))
	if err != nil {
		h.t.Fatal(err)
	}
	if h.m.err != "" {
		h.t.Fatalf("внизу ошибка: %s", h.m.err)
	}
	return b
}

func (h *boardHand) texts() string {
	h.t.Helper()
	var out []string
	for _, c := range h.file().Cards {
		out = append(out, c.Text)
	}
	return strings.Join(out, "|")
}

func (h *boardHand) want(want string) {
	h.t.Helper()
	if got := h.texts(); got != want {
		h.t.Fatalf("карточки %q, а нужно %q", got, want)
	}
}

const twoCards = `{"version":1,"cards":[{"id":"1","x":0,"y":0,"w":30,"text":"один"},{"id":"2","x":50,"y":0,"w":30,"text":"два"}],"groups":[],"arrows":[]}`

// Двойной щелчок по пустому месту — новая карточка, Esc её сохраняет, пустая исчезает;
// вся правка — один шаг отмены.
func TestBoardNewCard(t *testing.T) {
	h := hand(t, twoCards)
	h.double(20, 10)
	if h.b().field == nil {
		t.Fatal("поле не открылось")
	}
	h.typ("новая")
	h.key("enter")
	h.typ("строка xх")
	boardShot(t, h.m, "typing")
	h.want("один|два")
	h.key("esc")
	h.want("один|два|новая\nстрока xх")
	h.double(20, 10)
	h.typ("!")
	h.click(-8, -10, 0) // щелчок мимо заканчивает правку
	h.want("один|два|новая\nстрока xх!")
	h.key("ctrl+z")
	h.want("один|два|новая\nстрока xх")
	h.key("ctrl+z")
	h.want("один|два")
	h.key("ctrl+shift+z")
	h.want("один|два|новая\nстрока xх")
	h.double(30, 16)
	h.key("esc")
	h.want("один|два|новая\nстрока xх")
	h.double(10, 1)
	h.key("ctrl+backspace", "esc")
	h.want("два|новая\nстрока xх")
}

// Поле набора: слова, выделение, отмена внутри, буфер.
func TestBoardField(t *testing.T) {
	h := hand(t, twoCards)
	h.double(10, 1)
	f := h.b().field
	h.typ(" два три")
	h.key("ctrl+left", "ctrl+left")
	h.typ("и ")
	if string(f.text) != "один и два три" {
		t.Fatalf("%q", string(f.text))
	}
	h.key("ctrl+z")
	if string(f.text) != "один два три" {
		t.Fatalf("после отмены %q", string(f.text))
	}
	h.key("ctrl+shift+right", "ctrl+x", "home", "ctrl+v")
	if string(f.text) != "дваодин  три" {
		t.Fatalf("после переноса %q", string(f.text))
	}
	h.key("end", "shift+home", "backspace")
	if len(f.text) != 0 {
		t.Fatalf("осталось %q", string(f.text))
	}
	h.typ("длинная строка, которая переносится на вторую")
	h.key("home", "up")
	if f.pos != 0 {
		t.Fatalf("каретка на %d", f.pos)
	}
	h.key("down")
	if row, col := spotOf(f.text, f.lines(), f.pos); row != 1 || col != 0 {
		t.Fatalf("каретка в строке %d, столбце %d", row, col)
	}
	x, y := boardCell(t, h.m, 5, 1) // щелчок ставит каретку, протянуть — выделить
	h.send(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
	h.send(tea.MouseMotionMsg{X: x + 4, Y: y, Button: tea.MouseLeft})
	h.send(tea.MouseReleaseMsg{X: x + 4, Y: y, Button: tea.MouseLeft})
	if from, to := f.marked(); to-from != 4 {
		t.Fatalf("выделено %d…%d", from, to)
	}
	boardShot(t, h.m, "marked")
}

// Карточку двигают — к сетке, с Alt — свободно; ширина — за угол; порядок — сверху.
func TestBoardMove(t *testing.T) {
	h := hand(t, twoCards)
	h.drag(10, 1, 21, 6, 0)
	c := h.file().Card("1")
	if c == nil || c.X != 12 && c.X != 10 || c.Y != 5 {
		t.Fatalf("карточка на %+v", c)
	}
	if h.file().Cards[1].ID != "1" {
		t.Error("взятая карточка не сверху")
	}
	x := c.X
	h.drag(x+10, 6, x+15, 6, tea.ModAlt)
	if c = h.file().Card("1"); c.X != x+5 {
		t.Errorf("с Alt — на %v, а была на %v", c.X, x)
	}
	r := c.Rect()
	h.drag(r.X+r.W-0.5, r.Y-0.3, r.X+r.W+9.5, r.Y-0.3, 0)
	if c = h.file().Card("1"); c.W != 40 {
		t.Errorf("ширина %v", c.W)
	}
	h.key("ctrl+z", "ctrl+z", "ctrl+z")
	if c = h.file().Card("1"); c.X != 0 || c.Y != 0 || c.W != 30 {
		t.Errorf("после отмены %+v", c)
	}
}

// Выбор: щелчок, Ctrl, прямоугольник; удаление — с вопросом, один на всё.
func TestBoardSelectDelete(t *testing.T) {
	h := hand(t, fishBoard)
	h.click(10, 1.5, 0)
	h.click(55, 3, tea.ModCtrl)
	if len(h.b().sel) != 2 {
		t.Fatalf("выбрано %v", h.b().sel)
	}
	h.click(55, 3, tea.ModCtrl)
	if len(h.b().sel) != 1 {
		t.Fatalf("выбрано %v", h.b().sel)
	}
	h.key("esc")
	h.drag(40, 12, 72, 18, tea.ModCtrl)
	if len(h.b().sel) != 1 || h.b().sel[0] != "5" {
		t.Fatalf("прямоугольник: %v", h.b().sel)
	}
	boardShot(t, h.m, "picked")
	h.key("x", "x")                                             // сразу, без вопроса; второе — уже не о чем
	if d := h.file(); len(d.Cards) != 2 || len(d.Arrows) != 1 { // со своими стрелками
		t.Fatalf("осталось %d карточек, %d стрелок", len(d.Cards), len(d.Arrows))
	}
	h.key("ctrl+z")
	if d := h.file(); len(d.Cards) != 3 || len(d.Arrows) != 3 {
		t.Fatal("удаление не отменилось")
	}
}

// Скопированные карточки вставляются со стрелками, чужой текст — одной карточкой.
func TestBoardCopy(t *testing.T) {
	h := hand(t, twoCards)
	h.drag(30, 1, 50.5, 1, 0)
	if len(h.file().Arrows) != 1 {
		t.Fatal("стрелки нет")
	}
	h.drag(-3, -3, 82, 5, tea.ModCtrl)
	h.key("ctrl+c")
	if text, _ := clipPaste(); text != "один\n\nдва" {
		t.Fatalf("в буфере %q", text)
	}
	h.click(40, 12, 0)
	h.key("ctrl+v")
	if d := h.file(); len(d.Cards) != 4 || len(d.Arrows) != 2 {
		t.Fatalf("вставлено: %d карточек, %d стрелок", len(d.Cards), len(d.Arrows))
	}
	if err := clipCopy("чужое\n\nв два абзаца\n"); err != nil {
		t.Fatal(err)
	}
	h.key("ctrl+v")
	h.want("один|два|один|два|чужое\n\nв два абзаца")
}

// Стрелка: от края к краю; на пустое место — новая карточка; конец перетаскивается.
func TestBoardArrows(t *testing.T) {
	h := hand(t, twoCards)
	h.drag(29.5, 1, 50.5, 1, 0)
	a := h.file().Arrows
	if len(a) != 1 || a[0].FromSide != board.Right || a[0].ToSide != board.Left || a[0].Shape != board.Curve || a[0].Ends != board.One {
		t.Fatalf("стрелка %+v", a)
	}
	boardShot(t, h.m, "arrow")
	h.key("f", "s")
	h.key("b", "esc")
	if a = h.file().Arrows; a[0].Shape != board.Straight || a[0].Ends != board.Both {
		t.Fatalf("вид %+v", a[0])
	}
	h.click(20, 14, 0)
	h.drag(0.2, 1, -10, 12, 0) // в пустоту: новая карточка
	if h.b().field == nil {
		t.Fatal("карточка не открылась")
	}
	h.typ("три")
	boardShot(t, h.m, "pulled")
	h.key("esc")
	d := h.file()
	if len(d.Cards) != 3 || len(d.Arrows) != 2 {
		t.Fatalf("%d карточек, %d стрелок", len(d.Cards), len(d.Arrows))
	}
	if x := d.Arrows[1]; x.To != d.Cards[2].ID || x.From != "1" || x.FromSide != board.Left || x.Shape != board.Straight || x.Ends != board.Both {
		t.Fatalf("новая стрелка %+v", x)
	}
	h.key("ctrl+z")
	if d = h.file(); len(d.Cards) != 2 || len(d.Arrows) != 1 {
		t.Fatal("карточка со стрелкой — не один шаг")
	}
	h.click(40, 1, 0) // стрелка между карточками
	if len(h.b().sel) != 1 || h.b().sel[0] != a[0].ID {
		t.Fatalf("выбрано %v", h.b().sel)
	}
	h.drag(50, 1, 65, 2.2, 0) // конец — на нижний край той же карточки
	if a = h.file().Arrows; a[0].ToSide != board.Bottom {
		t.Fatalf("конец: %+v", a[0])
	}
	h.click(40, 14, 0)
	h.b().pick(a[0].ID)
	h.key("f", "t")
	h.typ("потому что")
	h.key("enter")
	if a = h.file().Arrows; a[0].Text != "потому что" {
		t.Fatalf("подпись %q", a[0].Text)
	}
}

// Группа: G вокруг выбранного, название, движение со всем внутри, размер.
func TestBoardGroups(t *testing.T) {
	h := hand(t, twoCards)
	h.click(10, 1, 0)
	h.click(60, 1, tea.ModCtrl)
	h.key("g")
	h.typ("пара")
	boardShot(t, h.m, "group")
	h.key("enter")
	g := h.file().Groups
	if len(g) != 1 || g[0].Name != "пара" || !g[0].Rect().Holds(h.file().Card("1").Rect()) || !g[0].Rect().Holds(h.file().Card("2").Rect()) {
		t.Fatalf("группа %+v", g)
	}
	h.drag(40, 1, 44, 9, 0) // за пустое место внутри
	d := h.file()
	if d.Card("1").Y != 8 || d.Card("2").Y != 8 || d.Groups[0].Y != 7 {
		t.Fatalf("группа уехала одна: %+v %+v", d.Cards, d.Groups)
	}
	r := d.Groups[0].Rect()
	h.drag(r.X+20, r.Y+r.H-0.2, r.X+20, r.Y+r.H+4.8, 0)
	if now := h.file().Groups[0]; now.H != r.H+5 || now.W != r.W {
		t.Fatalf("размер %+v, был %+v", now, r)
	}
	h.click(40, 11.5, 0)
	h.key("x")
	if d = h.file(); len(d.Groups) != 0 || len(d.Cards) != 2 {
		t.Fatal("удалили группу — а карточки?")
	}
	h.drag(20, 9, 20, 13, 0)
	h.drag(0, 5, 100, 20, tea.ModCtrl)
	h.key("a", "t", "esc")
	if d = h.file(); d.Card("1").Y != d.Card("2").Y {
		t.Fatalf("не выровнялись: %+v", d.Cards)
	}
}

// read — только смотреть; клавиши действуют и в русской раскладке.
func TestBoardReadMode(t *testing.T) {
	h := hand(t, twoCards)
	h.m.set.Write = false
	h.double(10, 1)
	h.drag(10, 1, 40, 9, 0)
	h.key("x", "g", "ctrl+v")
	if h.b().field != nil {
		t.Fatal("в read открылось поле")
	}
	h.want("один|два")
	h.m.set.Write = true
	h.b().view = boardView{40, 5, 1}
	h.click(10, 1, 0)
	h.send(tea.KeyPressMsg{Code: 'ч', Text: "ч"})
	h.want("два")
}

// Файл изменили снаружи: чужое не затирается, набранное не пропадает.
func TestBoardOutside(t *testing.T) {
	h := hand(t, twoCards)
	h.double(10, 1)
	h.typ("!")
	put(t, h.m.base, "Рыба.board", strings.Replace(twoCards, `"два"`, `"два снаружи"`, 1))
	h.key("esc")
	h.want("два снаружи|один!")
	h.double(60, 1)
	h.typ("?")
	put(t, h.m.base, "Рыба.board", `{"version":1,"cards":[]}`)
	h.key("esc")
	h.want("два снаружи?")
	put(t, h.m.base, "Рыба.board", twoCards)
	h.send(filesChangedMsg{base: h.m.base, dirs: []string{""}})
	if got := len(h.b().data.Cards); got != 2 {
		t.Errorf("на экране %d карточек", got)
	}
}

// Большая доска: несколько сотен карточек, движение не должно тормозить.
func TestBoardFast(t *testing.T) {
	d := &board.Board{}
	for i := range 600 {
		id := d.AddCard(board.Card{X: float64(i%30) * 36, Y: float64(i/30) * 8, W: 30, Text: "Мысль о том, как всё устроено, и ещё [[Снасти]]\nвторая строка подлиннее первой"})
		if i > 0 {
			d.AddArrow(board.Arrow{From: "1", To: id})
			d.AddArrow(board.Arrow{From: d.Cards[i-1].ID, To: id, Shape: board.Elbow})
		}
	}
	text, _ := d.Format()
	h := &boardHand{t, boardModel(t, text, 240, 60)}
	b := h.b()
	for _, zoom := range []float64{b.view.Zoom, 0.5, 1, 2} {
		b.view.Zoom = zoom
		f, _ := h.m.boardFrameNow()
		names := newGraphNames()
		drawBoard(f, b.scene(true), names)
		start := time.Now()
		const n = 5
		for range n {
			b.touch()
			drawBoard(f, b.scene(true), names)
		}
		took := time.Since(start) / n
		start = time.Now()
		for range n {
			b.touch()
			b.hit(f, f.middle(), true, names)
		}
		t.Logf("масштаб %.2f: кадр %v, что под мышью %v", zoom, took, time.Since(start)/n)
		if took > 120*time.Millisecond {
			t.Errorf("кадр рисуется %v", took)
		}
	}
	boardShot(t, h.m, "big")
}

// Набранное не пропадает: запись не вышла — поле открывается снова, файл стал не
// разобрать — ждёт, пока его исправят. На экране — то, что в файле.
func TestBoardKeepsText(t *testing.T) {
	h := hand(t, twoCards)
	p := filepath.Join(h.m.base, "Рыба.board")
	h.double(10, 1)
	h.typ(" важное")
	if err := os.Chmod(h.m.base, 0o500); err != nil {
		t.Fatal(err)
	}
	h.key("esc")
	os.Chmod(h.m.base, 0o700)
	if f := h.b().field; f == nil || string(f.text) != "один важное" || h.m.err == "" {
		t.Fatalf("поле %+v, ошибка %q", f, h.m.err)
	}
	if err := os.WriteFile(p, []byte("{сломано"), 0o600); err != nil {
		t.Fatal(err)
	}
	h.send(h.m.readBoard("Рыба.board")())
	h.key("esc")
	if h.b().err == "" || h.b().field == nil {
		t.Fatal("поле закрылось, хотя писать некуда")
	}
	if err := os.WriteFile(p, []byte(twoCards), 0o600); err != nil {
		t.Fatal(err)
	}
	h.send(h.m.readBoard("Рыба.board")())
	h.key("esc")
	if c := h.file().Card("1"); c == nil || c.Text != "один важное" {
		t.Fatalf("карточка %+v", c)
	}
	// Удаление не записалось — карточка снова на экране.
	h.click(60, 1, 0)
	os.Chmod(h.m.base, 0o500)
	h.key("x")
	os.Chmod(h.m.base, 0o700)
	if h.b().data.Card("2") == nil {
		t.Fatal("карточки нет на экране, а в файле есть")
	}
}

// Esc при нажатой кнопке, потом движение мыши; слишком длинный текст можно укоротить.
func TestBoardFieldEdges(t *testing.T) {
	h := hand(t, strings.Replace(twoCards, "один", strings.Repeat("а", BoardTextMax+50), 1))
	h.b().pick("1")
	c := *h.b().data.Card("1")
	h.m.boardOpen(h.b(), &boardField{card: &c})
	h.key("backspace")
	if n := len(h.b().field.text); n != BoardTextMax+49 {
		t.Fatalf("знаков %d", n)
	}
	h = hand(t, twoCards)
	h.double(10, 1)
	h.down(10, 1, 0)
	h.key("esc")
	h.to(20, 1, 0)
	h.up(20, 1, 0)
}

// Группе без имени название дают из меню; в read меню закрывается. Вид стрелки помнит база.
func TestBoardMenus(t *testing.T) {
	h := hand(t, twoCards)
	h.click(10, 1, 0)
	h.key("g", "enter")
	h.key("f", "n")
	h.typ("пара")
	h.key("enter")
	if g := h.file().Groups; len(g) != 1 || g[0].Name != "пара" {
		t.Fatalf("группы %+v", g)
	}
	h = hand(t, strings.Replace(twoCards, `"arrows":[]`, `"arrows":[{"id":"9","from":"1","to":"2"}]`, 1))
	h.m.saveTree()()
	h.b().pick(h.b().data.Arrows[0].ID)
	h.key("f", "e")
	if a := loadTree(h.m.base).arrow; a.Shape != board.Elbow || a.Ends != board.One {
		t.Fatalf("база помнит %+v", a)
	}
	h.key("ctrl+i")
	if h.b().menu != nil {
		t.Fatal("меню осталось в read")
	}
}

// F у карточки — текст слева или по центру; отметка яркости из старого файла цела.
func TestBoardCenter(t *testing.T) {
	h := hand(t, strings.Replace(twoCards, `"text":"один"`, `"text":"один","tone":"dim"`, 1))
	h.b().pick("1", "2")
	h.key("f", "m", "esc")
	if d := h.file(); d.Card("1").Align != board.TextCenter || d.Card("2").Align != board.TextCenter || string(d.Card("1").Extra["tone"]) != `"dim"` {
		t.Fatalf("%+v", d.Cards)
	}
	h.key("esc")
	boardShot(t, h.m, "center")
	// Щелчок по первой букве ставит каретку перед ней: слева от неё — половина пустого.
	h.double(10, 1)
	h.down(14, 1, 0) // поля 2, текст 26, слово из 4: слева 11, слово с 13-го знака
	h.up(14, 1, 0)
	if f := h.b().field; f == nil || f.pos != 1 {
		t.Fatalf("каретка %+v", f)
	}
	h.key("enter", "esc")
	if c := h.file().Card("1"); c.Text != "о\nдин" || c.Align != board.TextCenter {
		t.Fatalf("%+v", c)
	}
	h.b().pick("1")
	h.key("f", "l")
	if h.file().Card("1").Align != board.TextLeft {
		t.Fatal("обратно не вернулось")
	}
}
