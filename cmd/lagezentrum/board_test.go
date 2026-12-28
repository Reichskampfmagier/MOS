package main

import (
	"bytes"
	"image"
	"image/draw"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"mos/internal/board"
)

const fishBoard = `---
тема: рыбалка
---
{
"version": 1,
"cards": [
  {"id":"1","x":0,"y":0,"w":30,"text":"Осенью держится у бровок, см. [[Снасти]] и ещё раз про глубину"},
  {"id":"2","x":44,"y":1,"w":24,"text":"Где ямы?\nСпросить у Семёна","tone":"bright"},
  {"id":"5","x":44,"y":14,"w":24,"text":"Старая мысль","tone":"dim"}
],
"groups": [
  {"id":"3","x":-2,"y":-2,"w":80,"h":12,"name":"Щука"}
],
"arrows": [
  {"id":"4","from":"1","to":"2","fromSide":"right","shape":"curve","ends":"one","text":"поэтому"},
  {"id":"6","from":"2","to":"5","shape":"elbow","ends":"both"},
  {"id":"7","from":"1","to":"5","shape":"straight","ends":"none"}
]
}
`

// boardModel — открытая доска с файлом text; клетка — 10 на 20 пикселей.
func boardModel(t testing.TB, text string, w, h int) model {
	t.Helper()
	tt, ok := t.(*testing.T)
	if !ok {
		t.Fatal("нужен *testing.T")
	}
	b := treeBase(tt)
	put(t, b, "Рыба.board", text)
	m := treeModel(tt, b)
	m.width, m.height, m.open, m.focus, m.set.HideSide, m.set.Write = w, h, true, focusEditor, true, true
	m.set.HidePanel = true // доска — во всю ширину
	m.cw, m.ch, m.ready = 10, 20, true
	m.tabs, m.nums = []string{"Рыба.board"}, []int{1}
	return drive(tt, m, nil)
}

// boardShot — картинка доски в файл, если попросили: LZ_SHOTS=папка.
func boardShot(t *testing.T, m model, name string) {
	t.Helper()
	f, ok := m.boardFrameNow()
	if !ok {
		t.Fatal("доски нет на экране")
	}
	data := drawBoard(f, f.b.scene(m.write()), newGraphNames())
	pic, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if dir := os.Getenv("LZ_SHOTS"); dir != "" { // на цвете окна: сама картинка прозрачная
		all := image.NewRGBA(pic.Bounds())
		draw.Draw(all, all.Rect, image.NewUniform(f.look.bg), image.Point{}, draw.Src)
		draw.Draw(all, all.Rect, pic, image.Point{}, draw.Over)
		var out bytes.Buffer
		if err := png.Encode(&out, all); err != nil {
			t.Fatal(err)
		} else if err := os.WriteFile(filepath.Join(dir, name+".png"), out.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// boardCell — клетка экрана, где точка доски x, y.
func boardCell(t *testing.T, m model, x, y float64) (int, int) {
	t.Helper()
	f, ok := m.boardFrameNow()
	if !ok {
		t.Fatal("доски нет на экране")
	}
	_, a := m.boardSeen()
	p := f.place(board.Vec{X: x, Y: y})
	return a.x + int(p.X)/m.cw, 1 + int(p.Y)/m.ch
}

func TestBoardShown(t *testing.T) {
	m := boardModel(t, fishBoard, 120, 40)
	b := m.shownBoard()
	if b == nil || !b.ready || b.err != "" || len(b.data.Cards) != 3 {
		t.Fatalf("доска не прочитана: %+v", b)
	}
	if b.view.Zoom != 1 { // вся доска и так влезает
		t.Errorf("масштаб %v", b.view.Zoom)
	}
	if g := m.boardPic.shown; g.id < BoardPicID || g.b != b {
		t.Fatalf("кадра нет: %+v", g)
	}
	if !strings.ContainsRune(m.render(), '\U0010EEEE') {
		t.Error("в окне нет картинки")
	}
	if s := strings.Join(m.boardItems(m.st), " "); !strings.Contains(s, "Рыба") || !strings.Contains(s, "3 cards") {
		t.Errorf("внизу %q", s)
	}
	boardShot(t, m, "normal")
}

// Колесо меняет масштаб к месту под мышью, поле тянут за пустое место.
func TestBoardZoomPan(t *testing.T) {
	m := boardModel(t, fishBoard, 120, 40)
	b := m.shownBoard()
	x, y := boardCell(t, m, 50, 2)
	f, _ := m.boardFrameNow()
	at, _ := m.boardPoint(x, y)
	was := f.from(at)
	for range 3 {
		m = drive(t, m, tea.MouseWheelMsg{X: x, Y: y, Button: tea.MouseWheelUp})
	}
	f, _ = m.boardFrameNow()
	if now := f.from(at); math.Abs(now.X-was.X) > 0.01 || math.Abs(now.Y-was.Y) > 0.01 {
		t.Errorf("место под мышью уехало: %v → %v", was, now)
	}
	boardShot(t, m, "near")
	for range 20 {
		m = drive(t, m, tea.MouseWheelMsg{X: x, Y: y, Button: tea.MouseWheelUp})
	}
	if b.view.Zoom != BoardClose {
		t.Errorf("самое близкое — %v", b.view.Zoom)
	}
	m = drive(t, m, tea.MouseWheelMsg{X: x, Y: y, Button: tea.MouseWheelDown})
	x, y = boardCell(t, m, 60, 6) // пустое место внутри группы пока тоже поле
	px, py := b.view.X, b.view.Y
	m = drive(t, m, tea.MouseClickMsg{X: 60, Y: 35, Button: tea.MouseLeft})
	m = drive(t, m, tea.MouseMotionMsg{X: 55, Y: 32, Button: tea.MouseLeft})
	m = drive(t, m, tea.MouseReleaseMsg{X: 55, Y: 32, Button: tea.MouseLeft})
	if b.view.X <= px || b.view.Y <= py {
		t.Errorf("поле не поехало: %v %v → %v %v", px, py, b.view.X, b.view.Y)
	}
	if len(m.tree.savedBoards()) != 1 {
		t.Error("место доски не запомнено")
	}
	b.pan(f, 1e6, 1e6)
	for range 30 {
		m = press(t, m, keyed("-"))
	}
	if f, _ = m.boardFrameNow(); b.view != f.whole(b.data) {
		t.Errorf("дальше некуда, а доска не целиком: %+v", b.view)
	}
}

// Большая доска в первый раз видна целиком; место помнит база.
func TestBoardWhole(t *testing.T) {
	var s strings.Builder
	s.WriteString(`{"version":1,"cards":[`)
	for i := range 12 {
		if i > 0 {
			s.WriteString(",")
		}
		s.WriteString(`{"id":"` + string(rune('a'+i)) + `","x":` + strings.Repeat("9", 1+btoi(i > 5)) + `,"y":` + []string{"0", "20", "40", "60", "80", "95"}[i%6] + `,"w":30,"text":"Мысль о том, как всё устроено\nи ещё строка"}`)
	}
	s.WriteString(`],"groups":[{"id":"gr","x":0,"y":-4,"w":135,"h":104,"name":"Конспект"}]}`)
	m := boardModel(t, s.String(), 120, 40)
	b := m.shownBoard()
	f, _ := m.boardFrameNow()
	r, _ := b.data.Whole()
	w, h := f.size()
	if q := f.rect(r); b.view.Zoom >= 1 || q.X < 0 || q.Y < 0 || q.X+q.W > w || q.Y+q.H > h {
		t.Errorf("доска не целиком: %v, масштаб %v", q, b.view.Zoom)
	}
	boardShot(t, m, "far")
	m.tree.boards["Рыба.board"] = boardView{5, 6, 1.5}
	b.placed = false
	if f, _ = m.boardFrameNow(); f.view != (boardView{5, 6, 1.5}) {
		t.Errorf("место не то: %v", f.view)
	}
}

func TestBoardBroken(t *testing.T) {
	m := boardModel(t, "{ это не доска", 100, 20)
	if !strings.Contains(m.render(), "not a board") {
		t.Error("нет сообщения")
	}
	if got, _ := os.ReadFile(filepath.Join(m.base, "Рыба.board")); string(got) != "{ это не доска" {
		t.Error("файл тронут")
	}
	if m = boardModel(t, "", 100, 20); m.shownBoard().err != "" {
		t.Error("пустой файл — не пустая доска")
	}
}
