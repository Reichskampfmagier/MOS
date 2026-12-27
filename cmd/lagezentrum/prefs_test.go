package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"mos/internal/theme"
)

// prefsAt — модель с базой и открытыми настройками, курсор на пункте name.
func prefsAt(t *testing.T, base, name string) model {
	t.Helper()
	m := treeModel(t, base)
	mm, _ := m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	return toPref(t, tkeys(t, mm.(model), "ctrl+s"), name)
}

// toPref — курсор на пункт name.
func toPref(t *testing.T, m model, name string) model {
	t.Helper()
	for i, it := range prefItems {
		if it.name == name {
			m.prefs.row, m.prefs.list = i, false
			return m
		}
	}
	t.Fatal("нет пункта ", name)
	return m
}

func shownFrame(m model) string { return ansi.Strip(m.render()) }

// Окно открывается из любой зоны, закрывается Esc и Ctrl+S; Alt+S сортирует только с
// фокусом на дереве; пока окно открыто, клавиши до приложения не доходят.
func TestPrefsOpen(t *testing.T) {
	fresh(t)
	m := treeModel(t, treeBase(t))
	for _, f := range []focus{focusTree, focusEditor} {
		m.focus = f
		for _, closing := range []string{"esc", "ctrl+s", "backspace"} {
			m = tkeys(t, m, "ctrl+s")
			if !m.prefs.open || !strings.Contains(shownFrame(m), "settings") {
				t.Fatalf("окна нет:\n%s", shownFrame(m))
			}
			if m = tkeys(t, m, "alt+s ctrl+a "+closing); m.prefs.open || m.tree.menu || m.tree.create || m.focus != f {
				t.Fatalf("%s не закрыл окно или клавиши прошли мимо", closing)
			}
		}
	}
	if m = tkeys(t, m, "alt+s"); m.tree.menu {
		t.Error("alt+s из редактора открыл сортировку")
	}
	m.focus = focusTree
	if m = tkeys(t, m, "alt+s"); !m.tree.menu {
		t.Error("alt+s в дереве не открыл сортировку")
	}
	if m = tkeys(t, m, "ctrl+s"); m.tree.menu || !m.prefs.open {
		t.Error("меню сортировки осталось под окном")
	}
	set := setupModel(t, settings{}) // базы нет — настроек тоже
	if set = press(t, set, keyed("ctrl+s")); set.prefs.open {
		t.Error("окно на экране первого входа")
	}
}

// Набирают имя файла — Ctrl+S его не теряет.
func TestPrefsWhileNaming(t *testing.T) {
	fresh(t)
	m := tkeys(t, treeModel(t, treeBase(t)), "ctrl+n 'имя ctrl+s")
	if m.prefs.open || m.tree.field == nil {
		t.Error("набранное имя пропало")
	}
}

// Один список: ↓ идёт через разделы; вариант действует и сохраняется сразу, список
// остаётся, Esc закрывает сначала его.
func TestPrefsVariants(t *testing.T) {
	fresh(t)
	m := tkeys(t, treeModel(t, treeBase(t)), "ctrl+s enter down")
	if !m.prefs.list || m.prefs.opt != 1 || m.set.Theme != "" {
		t.Fatalf("список: %+v", m.prefs)
	}
	m = tkeys(t, m, "enter")
	want := theme.ForPage(theme.PageBlack)
	if m.set.Theme != theme.PageBlack || m.st.Bg != want.Bg || !m.prefs.list {
		t.Fatalf("тема %q, список %v", m.set.Theme, m.prefs.list)
	}
	if savedSet(t).Theme != theme.PageBlack {
		t.Error("тема не сохранилась")
	}
	if newModel(savedSet(t), nil).st.Bg != want.Bg {
		t.Error("после перезапуска тема прежняя")
	}
	m = tkeys(t, m, "'а") // «f» русской раскладки: выбрать ещё раз
	if m = tkeys(t, m, "esc"); m.prefs.list || !m.prefs.open {
		t.Error("esc закрыл не список")
	}
	if m = tkeys(t, m, "down"); m.prefs.item().name != "text width" {
		t.Errorf("пункт %q", m.prefs.item().name)
	}
	m = tkeys(t, m, "f down down down f") // ширина текста — вся
	if m.set.TextW != TextFull {
		t.Errorf("ширина %d", m.set.TextW)
	}
}

// Ширина колонки, крупные заголовки, режим запуска.
func TestPrefsEditor(t *testing.T) {
	for _, c := range []struct{ set, want int }{{0, 82}, {70, 70}, {100, 100}, {TextFull, 198}, {5, TextWLeast}} {
		m := sized(settings{TextW: c.set, HideTree: true, HideSide: true}, 200, 40)
		if l := m.layout(); l.textW != c.want {
			t.Errorf("ширина %d: колонка %d, ждали %d", c.set, l.textW, c.want)
		}
	}
	for _, c := range []struct {
		start       string
		write, want bool
	}{{"", true, true}, {"", false, false}, {StartRead, true, false}, {StartWrite, false, true}} {
		if m := newModel(settings{Start: c.start, Write: c.write}, nil); m.set.Write != c.want {
			t.Errorf("%+v: write %v", c, m.set.Write)
		}
	}
}

// Стартовое окружение empty: при запуске ни вкладок, ни раскрытых папок; последующее
// открытие (архив закрыли и открыли) — с тем, что было.
func TestPrefsStartup(t *testing.T) {
	fresh(t)
	b := treeBase(t)
	save := func() {
		m := treeModel(t, b)
		m.tabs, m.nums, m.file = []string{"Б.md", "а.md"}, []int{1, 2}, "а.md"
		m.tree.open = map[string]bool{"Папка": true}
		if msg := m.saveTree()().(treeSavedMsg); msg.err != nil {
			t.Fatal(msg.err)
		}
	}
	for startup, want := range map[string]int{"": 2, StartupEmpty: 0} {
		save()
		m := newModel(settings{Startup: startup, Store: StoreFolder, Folder: b}, nil)
		mm, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
		m, _ = mm.(model).baseCheck()
		if len(m.tabs) != want || len(m.tree.open) != want/2 || (m.file != "") != (want > 0) {
			t.Errorf("%q: вкладки %q, файл %q, раскрыто %v", startup, m.tabs, m.file, m.tree.open)
		}
		stopEd(m)
		save()
		m, _ = m.baseClosed().openBase(b, StoreFolder)
		if len(m.tabs) != 2 {
			t.Errorf("%q, снова: вкладки %q", startup, m.tabs)
		}
		stopEd(m)
	}
}

// Опасное — только F, потом Enter: Enter сам ничего не делает, повторное F вопрос не
// подтверждает, любая другая клавиша его снимает.
func TestPrefsDanger(t *testing.T) {
	fresh(t)
	b := treeBase(t)
	set := settings{Theme: theme.PageWhite, TextW: 70, TreeSort: "size", TreeRev: true, TreeW: 50, SideW: 40}
	m := prefsAt(t, b, "reset settings")
	m, _ = m.apply(set)
	m.set.TreeW, m.set.SideW = 50, 40
	if m = tkeys(t, m, "enter"); m.prefs.ask != "" {
		t.Fatal("enter задал вопрос")
	}
	m = tkeys(t, m, "f f")
	if m.prefs.ask != "reset?" || !strings.Contains(shownFrame(m), "reset?") || m.set.Theme != theme.PageWhite {
		t.Fatalf("вопрос %q", m.prefs.ask)
	}
	if m = tkeys(t, m, "down enter"); m.set.Theme != theme.PageWhite || !m.prefs.open {
		t.Fatal("вопрос не снялся")
	}
	m = toPref(t, m, "reset settings")
	m = tkeys(t, m, "f enter")
	if m.set.Theme != "" || m.set.TextW != 0 || m.set.TreeSort != "" || m.set.TreeRev {
		t.Errorf("не сброшено: %+v", m.set)
	}
	if m.set.TreeW != 50 || m.set.SideW != 40 {
		t.Errorf("ширины панелей сброшены: %+v", m.set)
	}
	m = toPref(t, m, "reset panel widths")
	if m = tkeys(t, m, "enter"); m.set.TreeW != 0 || m.set.SideW != 0 || savedSet(t).TreeW != 0 {
		t.Error("ширины не сброшены")
	}
}

// Глубина отмены меньше: сотрутся файлы из корзины — спросить; нечего терять — сразу.
func TestPrefsUndoDepth(t *testing.T) {
	fresh(t)
	b := treeBase(t)
	t.Cleanup(func() { undoDepth.Store(JournalMax) })
	for i := range 60 {
		deleteAction(t, b, fmt.Sprintf("ф%02d.md", i))
	}
	m := tkeys(t, prefsAt(t, b, "undo depth"), "f down enter")
	if m.prefs.ask != "" || !strings.Contains(m.prefs.note, "press f") {
		t.Fatalf("вопрос от enter: %q", m.prefs.ask)
	}
	m = tkeys(t, m, "f")
	if m.prefs.ask != "erase 10 files?" || m.set.UndoDepth != 0 {
		t.Fatalf("вопрос %q, глубина %d", m.prefs.ask, m.set.UndoDepth)
	}
	if !strings.Contains(shownFrame(m), "erase 10 files?") {
		t.Fatalf("вопроса не видно:\n%s", shownFrame(m))
	}
	m = tkeys(t, m, "esc")
	if n, _ := trashed(t, b); n != 60 || m.set.UndoDepth != 0 {
		t.Fatal("esc стёр")
	}
	m = tkeys(t, m, "f enter")
	if n, i := trashed(t, b); n != 50 || i != 50 || journalLen(b) != 50 || m.set.UndoDepth != 50 {
		t.Fatalf("осталось %d/%d, журнал %d", n, i, journalLen(b))
	}
	deleteAction(t, b, "ещё.md")
	if n, _ := trashed(t, b); n != 50 {
		t.Errorf("глубина 50: в корзине %d", n)
	}
	m = tkeys(t, m, "down enter") // 500: больше — терять нечего
	if m.prefs.ask != "" || m.set.UndoDepth != 500 {
		t.Errorf("вопрос %q, глубина %d", m.prefs.ask, m.set.UndoDepth)
	}
}

// Корзина пустая: удалённое не вернуть, остальные действия отменяются, как прежде.
func TestPrefsEmptyTrash(t *testing.T) {
	fresh(t)
	b := treeBase(t)
	deleteAction(t, b, "раз.md")
	if err := moveIn(b, "Б.md", "В.md"); err != nil {
		t.Fatal(err)
	}
	if err := journalPush(b, step{Op: opMove, From: "Б.md", To: "В.md"}); err != nil {
		t.Fatal(err)
	}
	deleteAction(t, b, "два.md", "три.md")
	m := tkeys(t, prefsAt(t, b, "empty trash"), "f")
	if m.prefs.ask != "empty?" {
		t.Fatalf("вопрос %q", m.prefs.ask)
	}
	m = tkeys(t, m, "enter")
	if n, i := trashed(t, b); n != 0 || i != 0 || m.prefs.err != "" {
		t.Fatalf("в корзине %d/%d, %q", n, i, m.prefs.err)
	}
	if !strings.Contains(shownFrame(m), "empty trash           empty") {
		t.Errorf("размер не обновился:\n%s", shownFrame(m))
	}
	m = tkeys(t, m, "esc ctrl+z")
	if !has(t, filepath.Join(b, "Б.md")) || m.err != "" {
		t.Errorf("перенос не отменился: %q", m.err)
	}
}

// Окно на любом размере: ровно на экран, пункт под курсором виден, а пустого места
// нет: строк в окне столько же, сколько в списке.
func TestPrefsSizes(t *testing.T) {
	fresh(t)
	b := treeBase(t)
	for _, c := range [][2]int{{240, 60}, {120, 40}, {80, 24}, {46, 14}, {40, 12}, {30, 8}} {
		for _, name := range []string{"theme", "undo depth", "move data", "delete data"} {
			m := prefsAt(t, b, name)
			mm, _ := m.Update(tea.WindowSizeMsg{Width: c[0], Height: c[1]})
			m = tkeys(t, mm.(model), "f")
			rows := strings.Split(shownFrame(m), "\n")
			if len(rows) != c[1] {
				t.Errorf("%v: строк %d", c, len(rows))
			}
			for _, r := range rows {
				if w := ansi.StringWidth(r); w > c[0] {
					t.Errorf("%v %s: ширина %d: %q", c, name, w, r)
				}
			}
			box := m.prefsPlace()
			if n := len(m.prefRows(m.st, box)) + 2; box.w > PrefsMaxW || box.h != min(n, c[1]-1) {
				t.Errorf("%v %s: окно %dx%d, строк в списке %d", c, name, box.w, box.h, n-2)
			}
			if y := box.y; c[1] >= 40 && y != tkeys(t, m, "esc").prefsPlace().y {
				t.Errorf("%v %s: верхний край сдвинулся", c, name)
			}
			if !strings.Contains(strings.Join(rows, "\n"), name) {
				t.Errorf("%v %s: пункта не видно\n%s", c, name, strings.Join(rows, "\n"))
			}
		}
	}
}

// Мышь: щелчок по пункту и варианту; подпись раздела — не пункт. Опасное щелчком не
// запускается.
func TestPrefsMouse(t *testing.T) {
	fresh(t)
	m := prefsAt(t, treeBase(t), "theme")
	click := func(s string) {
		t.Helper()
		b := m.prefsPlace()
		for y, r := range strings.Split(shownFrame(m), "\n") {
			from := b.x + 1
			if i := strings.Index(ansi.Cut(r, from, b.x+b.w-1), s); i >= 0 && y > b.y {
				m = drive(t, m, tea.MouseClickMsg{X: from + i, Y: y, Button: tea.MouseLeft})
				return
			}
		}
		t.Fatalf("нет %q:\n%s", s, shownFrame(m))
	}
	click("theme")
	click("soft white")
	if m.set.Theme != theme.PageSoftWhite || !m.prefs.list {
		t.Fatalf("тема %q", m.set.Theme)
	}
	click("editor")
	if m.prefs.item().name != "theme" {
		t.Fatalf("пункт %q", m.prefs.item().name)
	}
	click("empty trash")
	if m.prefs.item().name != "empty trash" || m.prefs.ask != "" {
		t.Errorf("пункт %d, вопрос %q", m.prefs.row, m.prefs.ask)
	}
	click("delete data")
	if m.prefs.word != nil {
		t.Error("щелчок начал удаление")
	}
}

// Под окном приложение тускнеет: ярких цветов темы вне окна не остаётся.
func TestPrefsFaded(t *testing.T) {
	fresh(t)
	m := prefsAt(t, treeBase(t), "theme")
	bright := fmt.Sprintf("38;2;%d;%d;%d", rgb(m.st.Gray[3])[0], rgb(m.st.Gray[3])[1], rgb(m.st.Gray[3])[2])
	p := m.painted()
	if s := p.frame(p.st, p.layout()); strings.Contains(s, bright) {
		t.Error("приложение под окном не потускнело")
	}
	if !strings.Contains(m.render(), bright) {
		t.Error("окно потускнело вместе с ним")
	}
}

func rgb(c interface{ RGBA() (r, g, b, a uint32) }) [3]uint32 {
	r, g, b, _ := c.RGBA()
	return [3]uint32{r >> 8, g >> 8, b >> 8}
}

// Слово execute — в любой раскладке; не оно — ничего не удаляется.
func TestPrefsDeleteWord(t *testing.T) {
	fresh(t)
	m := prefsAt(t, treeBase(t), "delete data")
	if m = tkeys(t, m, "enter"); m.prefs.word != nil {
		t.Fatal("enter начал удаление")
	}
	if m = tkeys(t, m, "f enter"); m.prefs.err == "" || m.move != nil {
		t.Fatal("удаление без слова")
	}
	if m = tkeys(t, m, "'delete enter"); m.move != nil {
		t.Fatal("удаление по слову delete")
	}
	if m = tkeys(t, m, "esc f 'учусгеу"); string(m.prefs.word.text) != DeleteWord {
		t.Errorf("русская раскладка: %q", string(m.prefs.word.text))
	}
}

// treeOf — всё, что лежит в папке: путь, вид, права, время, содержимое.
func treeOf(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			t.Fatal(err)
		}
		rel, _ := filepath.Rel(dir, p)
		if rel == "." {
			return nil
		}
		st, _ := d.Info()
		s := fmt.Sprint(st.Mode(), " ", st.ModTime().UnixNano())
		switch {
		case st.Mode().IsRegular():
			data, _ := os.ReadFile(p)
			s += " " + string(data)
		case st.Mode().Type() == fs.ModeSymlink:
			to, _ := os.Readlink(p)
			s += " → " + to
		}
		out[rel] = s
		return nil
	})
	return out
}

func sameTree(t *testing.T, got, want map[string]string) {
	t.Helper()
	for p, s := range want {
		if got[p] != s {
			t.Errorf("%s: %q, было %q", p, got[p], s)
		}
	}
	if len(got) != len(want) {
		t.Errorf("файлов %d, было %d", len(got), len(want))
	}
}

// moveBase — база для переноса: права, старые даты, ссылка наружу.
func moveBase(t *testing.T) (base, outside string) {
	t.Helper()
	base = treeBase(t)
	outside = filepath.Join(t.TempDir(), "чужое.md")
	os.WriteFile(outside, []byte("чужое"), 0o600)
	os.Symlink(outside, filepath.Join(base, "наружу.md"))
	old := time.Now().Add(-72 * time.Hour)
	os.Chtimes(filepath.Join(base, "а.md"), old, old)
	os.Chmod(filepath.Join(base, "Б.md"), 0o400)
	os.Chmod(filepath.Join(base, "я"), 0o500)
	os.WriteFile(filepath.Join(base, "пустой.md"), nil, 0o600)
	return base, outside
}

// Перенос: на новом месте то же самое, старая папка пустая, ссылки остались ссылками, а
// то, на что они ведут, — нетронутым. Дата создания файла — прежняя.
func TestMoveBase(t *testing.T) {
	b, outside := moveBase(t)
	want := treeOf(t, b)
	var born entry
	statEntry(filepath.Join(b, "а.md"), &born)
	to := filepath.Join(t.TempDir(), "новое", "место")
	committed := false
	j := newBaseJob("moving", to, StoreFolder)
	moved, err := j.move(b, func() error {
		committed = isBase(to) && !isBase(b) && has(t, filepath.Join(b, "а.md")) // база одна, старое ещё цело
		return nil
	})
	if !moved || err != nil || !committed {
		t.Fatalf("moved %v, %v, записано вовремя %v", moved, err, committed)
	}
	sameTree(t, treeOf(t, to), want)
	if list, err := os.ReadDir(b); err != nil || len(list) != 0 {
		t.Errorf("старая папка: %v %v", list, err)
	}
	if data, _ := os.ReadFile(outside); string(data) != "чужое" {
		t.Error("файл за ссылкой изменился")
	}
	if at := createdMark(filepath.Join(to, "а.md")); at.UnixNano() != born.btime.UnixNano() {
		t.Errorf("дата создания %v, была %v", at, born.btime)
	}
	if j.done.Load() != j.total.Load() || !j.sure() {
		t.Errorf("сделано %d из %d", j.done.Load(), j.total.Load())
	}
}

// Не вышло — база цела, а на новом месте не остаётся ничего.
func TestMoveBaseFails(t *testing.T) {
	broken := errors.New("не записалось")
	for name, c := range map[string]struct {
		spoil  func(b string, j *baseJob) // до начала
		commit error
		want   error
	}{
		"отмена":      {spoil: func(_ string, j *baseJob) { j.stop() }},
		"настройки":   {commit: broken, want: broken},
		"не читается": {spoil: func(b string, _ *baseJob) { os.Chmod(filepath.Join(b, "а.md"), 0) }, want: fs.ErrPermission},
	} {
		for _, exists := range []bool{false, true} {
			b, _ := moveBase(t)
			to := filepath.Join(t.TempDir(), "место")
			if exists {
				os.Mkdir(to, 0o700)
			}
			j := newBaseJob("moving", to, StoreFolder)
			if c.spoil != nil {
				c.spoil(b, j)
			}
			want := treeStat(b)
			moved, err := j.move(b, func() error { return c.commit })
			if moved || err == nil || c.want != nil && !errors.Is(err, c.want) {
				t.Errorf("%s: moved %v, %v", name, moved, err)
			}
			if treeStat(b) != want || !isBase(b) {
				t.Errorf("%s: база изменилась", name)
			}
			if list, _ := os.ReadDir(to); len(list) != 0 || isDir(to) != exists {
				t.Errorf("%s: на новом месте осталось %v (папка %v)", name, list, isDir(to))
			}
		}
	}
}

// Удаление дожидается начатой операции: её запись в журнал не воскрешает базу.
func TestDeleteWaits(t *testing.T) {
	lv := newLive(t, "текст\n", 120, 40)
	lv.pump("текст", screenHas("текст"))
	b := lv.m.base
	os.MkdirAll(filepath.Join(b, MarkerDir), 0o700)
	lv.run(lv.m.onBase(func(base string) error {
		time.Sleep(1300 * time.Millisecond) // дольше, чем ждёт editor.stop
		return journalPush(base, step{Op: opMove, From: "а", To: "б"})
	}))
	time.Sleep(50 * time.Millisecond)
	var cmd tea.Cmd
	lv.m, cmd = lv.m.startDelete()
	lv.run(cmd)
	lv.pump("удаление", func(m model) bool { return m.move == nil })
	lv.wait(300 * time.Millisecond)
	if list, err := os.ReadDir(b); err != nil || len(list) != 0 {
		t.Errorf("осталось %v %v", list, err)
	}
}

// treeStat — имена и размеры: сравнить, не читая.
func treeStat(dir string) string {
	list, size, err := listBase(dir)
	return fmt.Sprint(len(list), size, err)
}

// Куда нельзя: внутрь базы, в неё саму, в непустую папку; путь через ссылку — тоже внутрь.
func TestCheckTarget(t *testing.T) {
	b := treeBase(t)
	full := t.TempDir()
	os.WriteFile(filepath.Join(full, "x"), nil, 0o600)
	link := filepath.Join(t.TempDir(), "ссылка")
	os.Symlink(b, link)
	for path, want := range map[string]error{
		b: errInsideBase, filepath.Join(b, "новая"): errInsideBase, filepath.Join(link, "новая"): errInsideBase,
		full: errNotEmpty, b + "2": nil,
	} {
		if err := checkTarget(b, path); !errors.Is(err, want) {
			t.Errorf("%s: %v, ждали %v", path, err, want)
		}
	}
}

// Удаление стирает всё в папке базы, сама она остаётся; по ссылкам никуда не ходит; не
// базу не трогает.
func TestWipeBase(t *testing.T) {
	b, outside := moveBase(t)
	os.Symlink(filepath.Dir(outside), filepath.Join(b, "папка-ссылка"))
	if err := wipeBase(b); err != nil {
		t.Fatal(err)
	}
	if list, err := os.ReadDir(b); err != nil || len(list) != 0 {
		t.Errorf("осталось %v %v", list, err)
	}
	if !has(t, outside) {
		t.Error("стёрто за ссылкой")
	}
	alien := filepath.Dir(outside)
	if err := wipeBase(alien); err == nil || !has(t, outside) {
		t.Error("стёрта не база")
	}
}

// Перенос из окна с настоящим Neovim: несохранённое уходит с базой, вкладки те же, место —
// в настройках; потом удаление — и экран первого входа.
func TestPrefsMoveLive(t *testing.T) {
	lv := newLive(t, "было\n", 120, 40)
	lv.pump("текст", screenHas("было"))
	b := lv.m.base
	os.MkdirAll(filepath.Join(b, MarkerDir), 0o700)
	lv.m.tabs, lv.m.nums = []string{"n.md"}, []int{1}
	lv.press("ctrl+i")
	lv.press("'новое_")
	to := filepath.Join(t.TempDir(), "другая")
	lv.press("ctrl+s")
	lv.m = toPref(t, lv.m, "move data")
	lv.press("f up")
	for range lv.m.places() {
		lv.press("down")
	}
	lv.press("f ctrl+backspace '" + to + " enter")
	if lv.m.prefs.ask != "move?" {
		t.Fatalf("вопрос %q, %q", lv.m.prefs.ask, lv.m.prefs.err)
	}
	lv.press("enter")
	lv.pump("переезд", func(m model) bool { return m.move == nil && m.base == to })
	if lv.m.prefs.note != "moved" || lv.m.prefs.err != "" || !lv.m.prefs.open {
		t.Errorf("после переноса: %+v", lv.m.prefs)
	}
	if data, _ := os.ReadFile(filepath.Join(to, "n.md")); string(data) != "новое было\n" {
		t.Errorf("текст %q", data)
	}
	if set := savedSet(t); lv.m.envBase == "" && (set.Folder != to || set.Store != StoreFolder) {
		t.Errorf("в настройках %q %q", set.Store, set.Folder)
	}
	lv.pump("текст на новом месте", screenHas("новое было"))
	if len(lv.m.tabs) != 1 || isBase(b) {
		t.Errorf("вкладки %q, старая база %v", lv.m.tabs, isBase(b))
	}

	lv.m = toPref(t, lv.m, "delete data")
	lv.press("f 'execute enter")
	lv.pump("удаление", func(m model) bool { return m.move == nil && !m.open })
	if list, err := os.ReadDir(to); err != nil || len(list) != 0 {
		t.Errorf("осталось %v %v", list, err)
	}
	if lv.m.prefs.open || !strings.Contains(shownFrame(lv.m), "no data") {
		t.Errorf("экран первого входа:\n%s", shownFrame(lv.m))
	}
	lv.wait(300 * time.Millisecond) // запоздалые записи базу не воскрешают
	if list, _ := os.ReadDir(to); len(list) != 0 {
		t.Errorf("появилось %v", list)
	}
}

// База переезжает: клавиши ничего не делают, Esc отменяет, дерево в прежнюю не пишется.
func TestMovingLocks(t *testing.T) {
	fresh(t)
	m := prefsAt(t, treeBase(t), "move data")
	m.move = newBaseJob("moving", "/куда", StoreFolder)
	m.move.total.Store(200)
	m.move.done.Store(90)
	if !strings.Contains(shownFrame(m), "moving 45 %") {
		t.Errorf("хода не видно:\n%s", shownFrame(m))
	}
	if m = tkeys(t, m, "ctrl+s enter down"); !m.prefs.open || m.saveTree() != nil || m.move.ctx.Err() != nil {
		t.Error("приложение не заперто")
	}
	if m = tkeys(t, m, "esc"); m.move.ctx.Err() == nil {
		t.Error("esc не отменил")
	}
}

func TestSizeWord(t *testing.T) {
	for n, want := range map[int64]string{0: "0 B", 999: "999 B", 1200: "1.2 KB", 45_000: "45 KB", 999_700: "1.0 MB", 1_400_000_000: "1.4 GB"} {
		if got := sizeWord(n); got != want {
			t.Errorf("%d: %q, ждали %q", n, got, want)
		}
	}
}

// savedSet — настройки, какие они в файле.
func savedSet(t *testing.T) settings {
	t.Helper()
	set, err := loadSettings()
	if err != nil {
		t.Fatal(err)
	}
	return set
}

// Крупный заголовок остаётся крупным в любой теме, и под окном настроек — тоже: у светлой
// выделение чёрное, а чёрный — ещё и нуль.
func TestPrefsThemeHeads(t *testing.T) {
	lv := newLive(t, "# Заголовок\n", 120, 30)
	graphic(lv)
	for _, name := range theme.PageThemes {
		set := lv.m.set
		set.Theme = name
		var cmd tea.Cmd
		lv.m, cmd = lv.m.apply(set)
		lv.run(cmd)
		lv.wait(100 * time.Millisecond)
		lv.m.prefs.open = false
		lv.pump(name, big(1))
		lv.press("ctrl+s")
		lv.pump(name+" под окном", func(m model) bool { return big(1)(m.painted()) })
	}
}

// Граф под окном тускнеет вместе с остальным.
func TestPrefsGraphFaded(t *testing.T) {
	m := model{st: theme.ForPage(""), graph: newGraph()}
	m.cw, m.ch, m.ready, m.graph.paths = 10, 20, true, []string{"а.md"}
	l := layout{h: 20, editW: 60}
	bright, _ := m.wantGraph(l)
	m.prefs.open = true
	faded, _ := m.wantGraph(l)
	again, _ := m.painted().wantGraph(l)
	if bright.look == faded.look || again.look != faded.look {
		t.Error("граф не потускнел или потускнел дважды")
	}
}
