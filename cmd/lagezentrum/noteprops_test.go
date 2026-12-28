package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"mos/internal/theme"
)

// showProps — свойства names видны над текстом во всей базе.
func (lv *live) showProps(names ...string) {
	lv.m.tree.open = map[string]bool{}
	lv.m.tree.shown, lv.m.tree.own = map[string]bool{}, map[string]map[string]bool{}
	for _, n := range names {
		lv.m.tree.shown[n] = true
	}
	lv.m.tellShown()
	lv.settle()
}

// propText — заметка со свойствами всех видов.
const propText = "---\nавтор: Марк\nдата: 2026-12-28\ntags: [рыба, озеро]\nготово: false\nоценка: 8\nсм: \"[[Вода]]\"\nсложно:\n  а: 1\n---\nпервая\nвторая\n"

// newProps — такая заметка в write, панель открыта на свойствах, курсор — на первом.
func newProps(t *testing.T, text string) *live {
	t.Helper()
	lv := titled(t, "n.md", text, 190, 40)
	lv.m.set.Upper = screenProps
	lv.pump("текст", screenHas("вторая"))
	lv.showProps()
	lv.write()
	lv.press("alt+right")
	return lv
}

// propLooks — строки экрана свойств под базовыми, без пустых.
func (lv *live) propLooks() []string {
	y, h, _ := lv.m.screenPlace(screenProps)
	l := lv.m.layout()
	var out []string
	for _, r := range lv.frameRows()[1+y : 1+y+h] {
		if s := strings.TrimRight(ansi.Strip(ansi.Cut(r, l.sideX, l.sideX+l.sideW)), " "); s != "" {
			out = append(out, s)
		}
	}
	return out[min(7, len(out)):]
}

// head — начало файла в буфере, между ---.
func (lv *live) head() string {
	s, _, _ := strings.Cut(strings.TrimPrefix(lv.buf(), "---\n"), "\n---\n")
	return s
}

func TestPropsScreen(t *testing.T) {
	lv := newProps(t, propText)
	want := []string{"›○ автор    Марк", " ○ дата     28-12-2026", " ○ tags     рыба, озеро", " ○ готово   no", " ○ оценка   8", " ○ см       [[Вода]]", " ○ сложно   …", "   + add"}
	if got := lv.propLooks(); !slices.Equal(got, want) {
		t.Fatalf("%q", got)
	}
	all := strings.Join(lv.frameRows(), "\n")
	for _, s := range []string{"folder   /", "changed  ", "created  ", "words    2", "out      ", "in       "} {
		if !strings.Contains(all, s) {
			t.Errorf("нет %q:\n%s", s, all)
		}
	}
	// read: править нельзя, «+ add» нет.
	lv.typ(ctrlI)
	lv.pump("read", func(m model) bool { return !m.write() })
	lv.m.focus = focusSide
	lv.press("enter 'x ctrl+n ctrl+a")
	if lv.m.panel.field != nil || lv.m.panel.props.ask || strings.Contains(strings.Join(lv.propLooks(), "\n"), "+ add") {
		t.Fatalf("правится в read: %q", lv.propLooks())
	}
}

// Правка по видам: каждая ложится в начало файла, остальное — байт в байт; курсор текста
// и отмена — те же, что у текста.
func TestPropsEdit(t *testing.T) {
	lv := newProps(t, propText)
	was := lv.head()
	step := func(keys, from, to string) {
		t.Helper()
		lv.press(keys)
		was = strings.Replace(was, from, to, 1)
		if got := lv.head(); got != was {
			t.Fatalf("%s:\n%s\nнужно:\n%s", keys, got, was)
		}
	}
	step("enter ctrl+backspace 'Анна enter", "Марк", "Анна")
	step("down 'f '05 enter", "2026-12-28", "2026-12-05")
	step("down enter 'лёд enter esc", " [рыба, озеро]", "\n  - рыба\n  - озеро\n  - лёд")
	step("down enter", "false", "true")
	step("down enter ctrl+backspace '7,5 enter", "8", "7.5")
	step("enter ctrl+backspace 'хорошо enter", "7.5", "хорошо")
	step("down down enter", "", "") // сложное не правится
	if lv.m.err != errPropComplex.Error() {
		t.Fatalf("ошибка: %q", lv.m.err)
	}
	if got := lv.m.pos; got[0] != 14 || got[1] != 1 {
		t.Errorf("курсор текста уехал: %v", got)
	}
	// Отмена — по одной правке, из панели.
	lv.press("ctrl+z ctrl+z")
	if got := lv.head(); !strings.Contains(got, "оценка: 8") || !strings.Contains(got, "готово: true") {
		t.Fatalf("отмена:\n%s", got)
	}
	lv.press("ctrl+shift+z")
	if got := lv.head(); !strings.Contains(got, "оценка: 7.5") || lv.m.focus != focusSide || lv.m.pos[1] != 1 {
		t.Fatalf("возврат: %v\n%s", lv.m.pos, got)
	}
	if want := " ○ оценка   7.5"; !slices.Contains(lv.propLooks(), want) {
		t.Fatalf("в панели: %q", lv.propLooks())
	}
}

// Esc ничего не меняет; Tab сохраняет и ведёт к следующему; занятое имя — ошибка.
func TestPropsField(t *testing.T) {
	lv := newProps(t, propText)
	lv.press("enter 'ь esc")
	if lv.head() != strings.Split(propText, "\n---\n")[0][4:] {
		t.Fatal("esc сохранил")
	}
	lv.press("enter 'о tab")
	if f := lv.m.panel.field; f == nil || f.name != "дата" || f.date == nil || !strings.Contains(lv.head(), "автор: Марко\n") {
		t.Fatalf("tab: %+v", f)
	}
	if all := strings.Join(lv.frameRows(), "\n"); !strings.Contains(all, "December 2026") {
		t.Fatalf("календаря нет:\n%s", all)
	}
	lv.press("esc ctrl+n")
	lv.press("ctrl+backspace 'автор enter")
	if lv.m.panel.field == nil || lv.m.err != errPropTaken.Error() {
		t.Fatalf("занятое имя: %q", lv.m.err)
	}
	lv.press("ctrl+backspace 'когда enter")
	if !strings.Contains(lv.head(), "\nкогда: 2026-12-28\n") {
		t.Fatalf("имя:\n%s", lv.head())
	}
	// Удалить: x, потом Enter; другая клавиша снимает вопрос.
	lv.press("'x 'x")
	if !lv.m.panel.props.ask || !strings.Contains(lv.head(), "когда") {
		t.Fatal("повторный x")
	}
	lv.press("down")
	if lv.m.panel.props.ask {
		t.Fatal("другая клавиша не сняла вопрос")
	}
	lv.press("'x enter")
	if strings.Contains(lv.head(), "когда") {
		t.Fatal("не удалилось")
	}
}

// «+ add»: имя, вид, значение; имя из других заметок — сразу значение, с их вариантами.
func TestPropsAdd(t *testing.T) {
	lv := titled(t, "n.md", "просто текст\n", 190, 40)
	put(t, lv.m.base, "б.md", "---\ntags: [лес, рыба]\nгод: 1999\n---\n")
	lv.update(treeReadCmd(lv))
	lv.update(readFiles(lv.m.base, nil, nil, nil)())
	lv.m.set.Upper = screenProps
	lv.showProps()
	lv.write()
	lv.press("alt+right enter 'место enter")
	if f := lv.m.panel.field; f == nil || f.step != propPick || f.name != "место" {
		t.Fatalf("вид: %+v", f)
	}
	lv.press("enter 'Озеро enter")
	if got := lv.buf(); got != "---\nместо: Озеро\n---\nпросто текст" {
		t.Fatalf("%q", got)
	}
	lv.press("ctrl+a 'tags enter")
	lv.pump("варианты", func(m model) bool {
		f := m.panel.field
		return f != nil && slices.Equal(f.all, []string{"лес", "рыба"})
	})
	lv.press("down enter esc ctrl+a 'готово enter 'check enter ctrl+a 'см enter 'link enter 'Б enter")
	if got := lv.head(); got != "место: Озеро\ntags:\n  - рыба\nготово: false\nсм: \"[[Б]]\"" {
		t.Fatalf("%s", got)
	}
	lv.press("ctrl+a 'x:y enter enter esc")
	if strings.Contains(lv.head(), "x:y") {
		t.Fatal("свойство без значения осталось")
	}
	// Удалили все — нет и ---.
	lv.press("home down down down down down down 'x enter 'x enter 'x enter 'x enter")
	if got := lv.buf(); got != "просто текст" {
		t.Fatalf("%q", got)
	}
}

// Файл изменили в тексте, пока поле открыто: чужое не затирается.
func TestPropsStale(t *testing.T) {
	lv := newProps(t, propText)
	lv.m.factsOf("n.md").raw = "автор: Марк\nдругое: 1"
	lv.press("enter 'о enter")
	lv.pump("ошибка", func(m model) bool { return strings.HasPrefix(m.err, "not saved") })
	if !strings.Contains(lv.head(), "автор: Марк\n") || lv.propLooks()[0] != "›○ автор    Марк" {
		t.Fatalf("%q\n%s", lv.propLooks(), lv.head())
	}
}

// V — здесь, Shift+V — везде; кружок и блок над текстом — вместе с ними.
func TestPropsShown(t *testing.T) {
	lv := newProps(t, propText)
	dot := func(what string, st theme.State, glyph string) {
		t.Helper()
		if s, g := lv.m.propDot("автор"); s != st || g != glyph {
			t.Fatalf("%s: %v %s", what, s, g)
		}
		shown := strings.Contains(strings.Join(lv.column(), "\n"), "автор: Марк")
		if shown != (glyph == "●") {
			t.Fatalf("%s: над текстом %v:\n%s", what, shown, strings.Join(lv.column(), "\n"))
		}
	}
	line := strings.Repeat("─", lv.m.layout().textW)
	dot("сначала", theme.Inactive, "○")
	if c := lv.column(); c[5] != "" || c[6] != "первая" {
		t.Fatalf("лишнее над текстом:\n%s", strings.Join(c, "\n"))
	}
	lv.press("'v")
	lv.settle()
	dot("v", theme.Paused, "●")
	if c := lv.column(); c[5] != "автор: Марк" || c[6] != line || c[7] != "" || c[8] != "первая" {
		t.Fatalf("блок:\n%s", strings.Join(c, "\n"))
	}
	lv.press("'v")
	lv.settle()
	dot("v ещё раз", theme.Inactive, "○")
	lv.press("'v shift+v")
	lv.settle()
	dot("shift+v", theme.Active, "●")
	if len(lv.m.tree.own) != 0 {
		t.Fatal("своя настройка не снята")
	}
	lv.press("'v")
	lv.settle()
	dot("скрыто здесь", theme.Paused, "○")
	lv.press("down 'v down 'v down 'v down 'v")
	lv.settle()
	if c := lv.column(); c[7] != line || !strings.HasPrefix(c[5], "дата: 28-12-2026") || !strings.HasPrefix(c[6], "оценка: 8") {
		t.Fatalf("столбцы:\n%s", strings.Join(c, "\n"))
	}
	// Пережило перезапуск; переезжает вместе с файлом; без панели — то же.
	lv.m.saveTree()()
	if s := loadTree(lv.m.base); !s.shown["автор"] || len(s.own["n.md"]) != 5 {
		t.Fatalf("сохранено: %v %v", s.shown, s.own)
	}
	os.Rename(filepath.Join(lv.m.base, "n.md"), filepath.Join(lv.m.base, "м.md"))
	lv.m = lv.m.tabsFollow([][2]string{{"n.md", "м.md"}}, nil)
	lv.m.tree.followOwn([][2]string{{"n.md", "м.md"}})
	lv.m.tellShown()
	if lv.m.tree.own["n.md"] != nil || len(lv.m.tree.own["м.md"]) != 5 {
		t.Fatalf("после переезда: %v", lv.m.tree.own)
	}
}

// Мышь: щелчок по кружку — V, двойной по строке — правка, число в календаре — дата,
// пункт списка — отметка, мимо — сохранить.
func TestPropsMouse(t *testing.T) {
	lv := newProps(t, propText)
	l := lv.m.layout()
	at := func(what string) (int, int) {
		t.Helper()
		for y, r := range lv.frameRows() {
			side := ansi.Cut(ansi.Strip(r), l.sideX, l.sideX+l.sideW)
			if i := strings.Index(side, what); i >= 0 {
				return l.sideX + ansi.StringWidth(side[:i]), y
			}
		}
		t.Fatalf("нет %q:\n%s", what, strings.Join(lv.frameRows(), "\n"))
		return 0, 0
	}
	click := func(x, y int) {
		lv.update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
		lv.update(tea.MouseReleaseMsg{X: x, Y: y})
		lv.settle()
	}
	x, y := at("оценка")
	click(x-2, y)
	if here, _ := lv.m.propShown("n.md", "оценка"); !here || lv.m.panel.field != nil {
		t.Fatal("кружок")
	}
	x, y = at("28-12-2026")
	click(x, y)
	click(x, y)
	click(at(" 9 "))
	if !strings.Contains(lv.head(), "дата: 2026-12-09") || lv.m.panel.field != nil {
		t.Fatalf("календарь:\n%s", lv.head())
	}
	x, y = at("tags")
	click(x, y)
	click(x, y)
	click(at("● рыба"))
	if !strings.Contains(lv.head(), "tags:\n  - озеро\nготово") {
		t.Fatalf("список:\n%s", lv.head())
	}
	x, y = at("автор")
	click(x, y) // мимо списка: он закрылся, а курсор — здесь
	click(x, y)
	lv.press("'о")
	lv.update(tea.MouseClickMsg{X: l.textX + 3, Y: 12, Button: tea.MouseLeft})
	if !strings.Contains(lv.head(), "автор: Марко") || lv.m.focus != focusEditor {
		t.Fatalf("щелчок в текст:\n%s", lv.head())
	}
}

// У журнала — то же, но без его настроек.
func TestPropsBericht(t *testing.T) {
	lv := titled(t, "ж.brht", "---\ntime: date\nместо: дом\n---\n"+berichtText("10:42 один", "11:15 два"), 190, 40)
	lv.m.set.Upper = screenProps
	lv.pump("текст", screenHas("два"))
	lv.showProps("место", "time")
	lv.write()
	lv.press("alt+right")
	if got := lv.propLooks(); !slices.Equal(got, []string{"›● место    дом", "   + add"}) {
		t.Fatalf("%q", got)
	}
	lv.press("enter 'а enter ctrl+a 'time enter")
	if lv.head() != "time: date\nместо: дома" || lv.m.err != errPropTaken.Error() {
		t.Fatalf("%q\n%s", lv.m.err, lv.head())
	}
	lv.press("esc")
	lv.settle()
	if c := lv.column(); c[5] != "место: дома" || c[8] != "один" {
		t.Fatalf("над текстом:\n%s", strings.Join(c, "\n"))
	}
}

// Не разобрать — только слово, править в тексте.
func TestPropsBad(t *testing.T) {
	lv := newProps(t, "---\nпросто строка\n---\nпервая\nвторая\n")
	if got := lv.propLooks(); !slices.Equal(got, []string{"   not valid: fix in the text"}) {
		t.Fatalf("%q", got)
	}
	lv.press("ctrl+a enter 'x enter")
	if lv.m.panel.field != nil {
		t.Fatal("правится")
	}
}

// Neovim получает копии настроек показа: отправляет их другая горутина.
func TestPropsArgsCopied(t *testing.T) {
	m := model{tree: treeState{shown: map[string]bool{"а": true}, own: map[string]map[string]bool{"n.md": {"б": true}}}, base: t.TempDir()}
	args := m.shownArgs()
	m.tree.shown["в"], m.tree.own["n.md"]["г"] = true, true
	if len(args["all"].(map[string]bool)) != 1 || len(args["own"].(map[string]map[string]bool)["n.md"]) != 1 {
		t.Fatalf("%v", args)
	}
}

// Tab идёт мимо галочки, а от новой даты — дальше её, а не к первому свойству.
func TestPropsTab(t *testing.T) {
	lv := newProps(t, propText)
	lv.press("down down enter tab")
	if f := lv.m.panel.field; f == nil || f.name != "оценка" {
		t.Fatalf("после списка: %+v", f)
	}
	lv.press("esc ctrl+a 'срок enter 'date enter '05 tab")
	if f := lv.m.panel.field; f != nil || lv.m.panel.props.cur != propKey+"срок" || !strings.Contains(lv.head(), "\nсрок: ") {
		t.Fatalf("после новой даты: %+v, %q\n%s", f, lv.m.panel.props.cur, lv.head())
	}
}

// База по ссылке, как в архиве arkancrypt: имена файлов у Neovim — настоящие, а своя
// настройка файла работает.
func TestPropsLinkedBase(t *testing.T) {
	lv := newProps(t, propText)
	link := filepath.Join(t.TempDir(), "mnt")
	if err := os.Symlink(lv.m.base, link); err != nil {
		t.Fatal(err)
	}
	lv.m.base = link
	lv.press("'v")
	lv.settle()
	if c := lv.column(); c[5] != "автор: Марк" {
		t.Fatalf("v:\n%s", strings.Join(c, "\n"))
	}
	lv.press("'v shift+v 'v")
	lv.settle()
	if c := lv.column(); c[6] != "первая" {
		t.Fatalf("скрыто здесь:\n%s", strings.Join(c, "\n"))
	}
}
