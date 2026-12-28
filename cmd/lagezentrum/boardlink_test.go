package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// Ссылки в карточках — связи доски; файл переехал — они исправляются, остальное в файле
// цело.
func TestBoardLinks(t *testing.T) {
	b := treeBase(t)
	put(t, b, "Снасти.md", "")
	put(t, b, "Река.md", "")
	text := strings.Replace(fishBoard, "тема: рыбалка", `где: "[[Река]]"`, 1)
	put(t, b, "Рыба.board", text)
	if got := linksOf("Рыба.board", text); !slices.Equal(got, []string{"Река", "Снасти"}) {
		t.Fatalf("ссылки %v", got)
	}
	if err := moved(t, b, "Снасти.md", "Удочки.md"); err != nil {
		t.Fatal(err)
	}
	if err := moved(t, b, "Река.md", "Озеро.md"); err != nil {
		t.Fatal(err)
	}
	bad := strings.Replace(text, `"version": 1`, `"version": 2`, 1) // файл новее не трогается, и об этом сказано
	put(t, b, "Новая.board", bad)
	if err := moved(t, b, "Озеро.md", "Река.md"); err != nil {
		t.Fatal(err)
	}
	if err := moved(t, b, "Река.md", "Озеро.md"); err == nil || get(t, b, "Новая.board") != bad {
		t.Errorf("файл новее программы: %v", err)
	}
	got := get(t, b, "Рыба.board")
	if want := strings.NewReplacer("Снасти", "Удочки", "Река", "Озеро").Replace(text); got != want {
		t.Errorf("%s\nа нужно\n%s", got, want)
	}
}

// После [[ — список файлов; Ctrl+щелчок по ссылке открывает файл.
func TestBoardOffer(t *testing.T) {
	h := hand(t, twoCards)
	put(t, h.m.base, "Снасти.md", "")
	h.m.files = filesOf(t, h.m.base, nil)
	h.double(10, 1)
	h.key("ctrl+backspace")
	h.typ("см. [[сн")
	f := h.b().field
	if !slices.Equal(f.offers, []string{"Снасти.md"}) || !strings.Contains(ansi.Strip(h.m.render()), "Снасти") {
		t.Fatalf("список %v", f.offers)
	}
	h.key("enter")
	if string(f.text) != "см. [[Снасти]]" || f.pos != len(f.text) {
		t.Fatalf("%q, каретка %d", string(f.text), f.pos)
	}
	h.typ(" [[")
	h.key("esc")
	if h.b().field == nil || len(f.offers) != 0 {
		t.Fatal("Esc закрыл не список")
	}
	h.key("esc")
	c := h.file().Card("1")
	if c == nil {
		t.Fatal("карточка пропала")
	}
	h.click(c.X+8, c.Y+1, tea.ModCtrl)
	if len(h.m.tabs) != 2 || h.m.tabs[1] != "Снасти.md" {
		t.Fatalf("вкладки %v", h.m.tabs)
	}
}

// Свойства доски правятся в боковой панели; карточек это не касается.
func TestBoardProps(t *testing.T) {
	h := hand(t, fishBoard)
	h.m.width, h.m.focus, h.m.set.HidePanel = 190, focusSide, false
	h.m.set.Upper = screenProps
	if !h.m.panelOn() || !h.m.panelMerged() {
		t.Fatal("панель не одна")
	}
	if props := h.m.factsOf("Рыба.board").props; len(props) != 1 || props[0].name != "тема" {
		t.Fatalf("свойства %+v", props)
	}
	h.m.setProp("тема", "", []string{"щука"})
	h.send(nil)
	got := get(t, h.m.base, "Рыба.board")
	if !strings.HasPrefix(got, "---\nтема: щука\n---\n{") || len(h.file().Cards) != 3 {
		t.Fatalf("файл:\n%s", got)
	}
	h.m, _ = h.m.removeProp("тема")
	h.send(nil)
	if got = get(t, h.m.base, "Рыба.board"); !strings.HasPrefix(got, "{") {
		t.Fatalf("файл:\n%s", got)
	}
	h.m.focus = focusEditor
	h.key("ctrl+z")
	if props := h.m.factsOf("Рыба.board").props; len(props) != 1 || props[0].text() != "щука" {
		t.Fatalf("после отмены %+v", props)
	}
	h.m.set.Upper = screenGraph
	if h.m.panelScreen(false) != screenGraph || h.m.panelScreen(true) != screenProps {
		t.Fatal("экраны не те")
	}
}

// Доска рядом с заметкой: каждый в своей половине, набирают туда, где курсор; двух досок
// рядом не бывает.
func TestBoardSplit(t *testing.T) {
	lv := newSplit(t, 200, 30)
	lv.m.set.Write, lv.m.cw, lv.m.ch, lv.m.ready = true, 10, 20, true
	for _, n := range []string{"Рыба.board", "Ещё.board"} {
		if err := os.WriteFile(filepath.Join(lv.m.base, n), []byte(twoCards), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	lv.update(readTree(lv.m.base, "")())
	lv.pick("Рыба.board", ctrlEnter)
	lv.pump("доска рядом", func(m model) bool {
		return m.split && m.pair().file == "Рыба.board" && m.board() == "Рыба.board" && m.boardPic.shown.id != 0
	})
	l := lv.m.layout()
	_, a := lv.m.boardSeen()
	if a.x != l.sep+1 || a.x+a.w != l.editX+l.editW {
		t.Fatalf("доска на %+v, линия %d, редактор %d+%d", a, l.sep, l.editX, l.editW)
	}
	for i, r := range strings.Split(lv.m.render(), "\n") {
		if w := ansi.StringWidth(r); w != 200 && i <= l.h {
			t.Fatalf("строка %d шириной %d", i, w)
		}
	}
	h := &boardHand{t, lv.m}
	x, y := boardCell(t, h.m, 10, 1)
	lv.update(tea.MouseMotionMsg{X: x, Y: y})
	for range 2 {
		lv.update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
		lv.update(tea.MouseReleaseMsg{X: x, Y: y, Button: tea.MouseLeft})
	}
	lv.typ(txt("!")...)
	if f := lv.m.shownBoard().field; f == nil || string(f.text) != "один!" {
		t.Fatalf("поле %+v", f)
	}
	ms := tea.MouseClickMsg{X: l.panes[0].x + 3, Y: 2, Button: tea.MouseLeft}
	lv.update(ms)
	lv.update(tea.MouseReleaseMsg(ms))
	lv.pump("курсор в заметке", func(m model) bool {
		return m.file == "n.md" && m.board() == "" && m.boards["Рыба.board"].pending == 0
	})
	if got, _ := os.ReadFile(filepath.Join(lv.m.base, "Рыба.board")); !strings.Contains(string(got), "один!") {
		t.Fatalf("набранное пропало:\n%s", got)
	}
	lv.pick("Рыба.board", altEnter) // уже открыта — курсор в неё
	lv.pump("курсор в доске", func(m model) bool { return m.board() == "Рыба.board" })
	lv.pick("Ещё.board", ctrlEnter) // место рядом с заметкой одно — как и у второй заметки
	lv.pump("другая доска рядом", func(m model) bool { return m.split && m.board() == "Ещё.board" && len(m.tabs) == 1 })
	lv.pick("Рыба.board", altEnter)
	lv.pump("доска одна", func(m model) bool { return !m.split && m.board() == "Рыба.board" })
	lv.pick("Ещё.board", ctrlEnter) // рядом с доской доске не место: переход туда, где она открыта
	lv.pump("две доски рядом не стоят", func(m model) bool { return m.split && m.board() == "Ещё.board" && len(m.tabs) == 2 })
	lv.pick("Рыба.board", altEnter)
	lv.pump("снова доска", func(m model) bool { return !m.split && m.board() == "Рыба.board" })
	lv.pick("а.md", ctrlEnter) // доска слева, заметка справа
	lv.pump("заметка справа", func(m model) bool {
		_, a := m.boardSeen()
		return m.split && m.file == "а.md" && a.x == m.layout().editX && a.w > 0
	})
}
