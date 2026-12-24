package main

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"golang.org/x/sys/unix"

	"magicos/internal/theme"
)

// Корзина на T (bin.go). Корзина тестов — в своём HOME (homeTrash).

// putBin — положить в корзину tdir вещь name, удалённую из orig в when;
// orig пуст — без сведений. Содержимое файла — его имя; имя на «/» — папка.
func putBin(t *testing.T, tdir, name, orig string, when time.Time) {
	t.Helper()
	p := filepath.Join(tdir, "files", name)
	if strings.HasSuffix(name, "/") {
		os.MkdirAll(p, 0o755)
	} else {
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(name), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if orig == "" {
		return
	}
	os.MkdirAll(filepath.Join(tdir, "info"), 0o755)
	info := "[Trash Info]\nPath=" + escapeTrashPath(orig) + "\nDeletionDate=" + when.Format("2006-01-02T15:04:05") + "\n"
	if err := os.WriteFile(infoPath(tdir, strings.TrimSuffix(name, "/")), []byte(info), 0o600); err != nil {
		t.Fatal(err)
	}
}

// binSetup — папка docs с файлом here.txt и корзина: папка photos
// (внутри sub/a.jpg, b.jpg), файл note 1.txt, который был note.txt в другой
// папке, и вещь без сведений.
func binSetup(t *testing.T) (m model, dir, tdir string) {
	t.Helper()
	tdir, dir = homeTrash(t)
	tree(t, dir, map[string]string{"docs/here.txt": "here"})
	now := time.Now()
	putBin(t, tdir, "photos/", filepath.Join(dir, "docs", "photos"), now.Add(-time.Hour))
	putBin(t, tdir, "photos/sub/a.jpg", "", now)
	putBin(t, tdir, "photos/b.jpg", "", now)
	putBin(t, tdir, "note 1.txt", filepath.Join(dir, "other", "note.txt"), now.Add(-time.Minute))
	putBin(t, tdir, "lost", "", now)
	m = newModel(theme.New(), filepath.Join(dir, "docs"), filepath.Join(t.TempDir(), "out"))
	m = step(m, tea.WindowSizeMsg{Width: 92, Height: 24})
	return m, dir, tdir
}

// labels — имена строк, как их видно.
func labels(m model) string {
	var out []string
	for _, e := range m.view {
		out = append(out, fitName(e, 80))
	}
	return strings.Join(out, " ")
}

// on — курсор на строку с именем name.
func on(t *testing.T, m model, name string) model {
	t.Helper()
	i := slices.IndexFunc(m.view, func(e entry) bool { return e.label() == name })
	if i < 0 {
		t.Fatalf("нет строки %q: %s", name, labels(m))
	}
	m.cursor = i
	return m
}

// T показывает всю корзину, а не удалённое из открытой папки: прежние
// имена, откуда, когда; последнее удалённое — сверху. T и Esc — обратно, с
// прежними курсором и сортировкой.
func TestBinOpen(t *testing.T) {
	m, dir, tdir := binSetup(t)
	m = press(m, keyPress('s'), keyPress('s')) // в папке — по размеру
	m = press(m, typeKey('е'))                 // T в русской раскладке
	if labels(m) != "note.txt photos/ lost" || m.cursor != 0 {
		t.Fatalf("в корзине %q, курсор %d", labels(m), m.cursor)
	}
	lines := screenAt(t, m, 92, 24)
	if !strings.Contains(lines[0], " trash ─ deleted ") || !strings.Contains(lines[0], filepath.Base(tdir)) || strings.Contains(lines[0], "files") {
		t.Fatalf("верхняя линия %q", lines[0])
	}
	if l := lines[1]; !strings.Contains(l, "/other") || !strings.HasSuffix(l, "1 m ago") {
		t.Fatalf("строка файла %q", l)
	}
	if l := lines[3]; !strings.Contains(l, "—") {
		t.Fatalf("вещь без сведений %q", l)
	}
	for _, key := range []tea.KeyPressMsg{keyPress('t'), keyPress(tea.KeyEsc)} {
		b := press(press(m, keyPress(tea.KeyDown), keyPress(tea.KeyRight)), key) // и изнутри папки
		if b.bin != nil || b.dir != filepath.Join(dir, "docs") || b.cursorName() != "here.txt" || b.sortKey != "size" || b.quit {
			t.Fatalf("после выхода: %q, курсор %q, сортировка %s", b.dir, b.cursorName(), b.sortKey)
		}
	}
	if strings.Contains(screenAt(t, press(m, keyPress('t')), 92, 24)[0], "trash") {
		t.Fatal("метка осталась в обычной папке")
	}
}

// Удалили — и сразу T: оно сверху, F возвращает, Ctrl+Z кладёт обратно
// вместе со сведениями, ещё раз Ctrl+Z отменяет само удаление.
func TestBinDeleteRestoreUndo(t *testing.T) {
	m, dir, tdir := binSetup(t)
	here := filepath.Join(dir, "docs", "here.txt")
	m = press(m, keyPress(' '), keyPress('x'), keyPress(tea.KeyEnter), keyPress('t'))
	if m.cursorName() != "here.txt" {
		t.Fatalf("сверху %q", labels(m))
	}
	info := readStr(infoPath(tdir, "here.txt"))
	m = press(m, keyPress('f'))
	if readStr(here) != "here" || exists(infoPath(tdir, "here.txt")) || exists(filepath.Join(tdir, "files", "here.txt")) || m.err != "" {
		t.Fatalf("не вернулось: err %q", m.err)
	}
	m = press(m, ctrl('z'))
	if exists(here) || readStr(infoPath(tdir, "here.txt")) != info || info == "" {
		t.Fatalf("отмена: err %q", m.err)
	}
	m = press(m, ctrl('z'))
	if readStr(here) != "here" || m.err != "" || len(m.jr.entries) != 0 {
		t.Fatalf("вторая отмена: err %q", m.err)
	}
}

// Вход в удалённую папку; F возвращает оттуда один файл, папки для него
// создаются; остальное остаётся в корзине. Ctrl+Z — обратно в ту же папку.
func TestBinFolder(t *testing.T) {
	m, dir, tdir := binSetup(t)
	m = press(m, keyPress('t'))
	m = press(on(t, m, "photos"), keyPress(tea.KeyRight), keyPress(tea.KeyRight))
	if labels(m) != "a.jpg" {
		t.Fatalf("в photos/sub %q", labels(m))
	}
	if l := screenAt(t, m, 92, 24)[0]; !strings.Contains(l, "Trash/photos/sub") || !strings.Contains(l, "trash ─ A-z") {
		t.Fatalf("верхняя линия %q", l)
	}
	m = press(m, keyPress('f'))
	back := filepath.Join(dir, "docs", "photos", "sub", "a.jpg")
	if !exists(back) || exists(filepath.Join(dir, "docs", "photos", "b.jpg")) || !exists(infoPath(tdir, "photos")) {
		t.Fatalf("err %q", m.err)
	}
	m = press(m, ctrl('z'))
	if exists(back) || labels(m) != "a.jpg" {
		t.Fatalf("после отмены %q, err %q", labels(m), m.err)
	}
	// ← до корня корзины, выше не пускает.
	m = press(m, keyPress(tea.KeyLeft), keyPress(tea.KeyLeft))
	if !m.binRoot() || m.cursorName() != "photos" {
		t.Fatalf("%q, курсор %q", m.dir, m.cursorName())
	}
	if m = press(m, keyPress(tea.KeyLeft)); !m.binRoot() {
		t.Fatalf("ушли выше корзины: %q", m.dir)
	}
}

// Место занято — то же меню, что у вставки. replace кладёт лежащее там в
// корзину, keep both даёт номер, skip оставляет в корзине; Ctrl+Z отменяет.
func TestBinCollide(t *testing.T) {
	setup := func(t *testing.T) (model, string, string) {
		m, dir, tdir := binSetup(t)
		tree(t, dir, map[string]string{"other/note.txt": "новое"})
		m = press(m, keyPress('t'), keyPress('f'))
		if m.menu != menuCollide || lineWith(screenAt(t, m, 92, 24), "note.txt exists in ") < 0 {
			t.Fatalf("меню %d, err %q:\n%s", m.menu, m.err, strings.Join(screenAt(t, m, 92, 24), "\n"))
		}
		return m, filepath.Join(dir, "other"), tdir
	}
	t.Run("replace", func(t *testing.T) {
		m, other, tdir := setup(t)
		m = press(m, keyPress('r'))
		if readStr(filepath.Join(other, "note.txt")) != "note 1.txt" || readStr(filepath.Join(tdir, "files", "note.txt")) != "новое" {
			t.Fatalf("err %q", m.err)
		}
		m = press(m, ctrl('z'))
		if readStr(filepath.Join(other, "note.txt")) != "новое" || !exists(infoPath(tdir, "note 1.txt")) || exists(infoPath(tdir, "note.txt")) {
			t.Fatalf("отмена: err %q", m.err)
		}
	})
	t.Run("keep both", func(t *testing.T) {
		m, other, tdir := setup(t)
		press(m, keyPress('k'))
		if names(t, other) != "note 1.txt note.txt" || exists(infoPath(tdir, "note 1.txt")) {
			t.Fatalf("%q", names(t, other))
		}
	})
	t.Run("skip", func(t *testing.T) {
		m, other, tdir := setup(t)
		m = press(m, keyPress('s'))
		if readStr(filepath.Join(other, "note.txt")) != "новое" || !exists(filepath.Join(tdir, "files", "note 1.txt")) || len(m.jr.entries) != 0 {
			t.Fatal("skip что-то сделал")
		}
	})
}

// Возвращаются папка и файл, удалённый из неё раньше: папка — первой.
func TestBinFolderBeforeItsFile(t *testing.T) {
	m, dir, tdir := binSetup(t)
	putBin(t, tdir, "early", filepath.Join(dir, "docs", "photos", "early"), time.Now())
	m = press(m, keyPress('t'), ctrl('a'), keyPress('f'))
	if got := names(t, filepath.Join(dir, "docs", "photos")); got != "b.jpg early sub" {
		t.Fatalf("в photos %q, err %q", got, m.err)
	}
	if m.err != "its place is unknown: lost" || labels(m) != "lost" {
		t.Fatalf("err %q, осталось %q", m.err, labels(m))
	}
}

// Два файла из одного места: первый возвращается, второй спрашивает.
func TestBinSamePlace(t *testing.T) {
	m, dir, tdir := binSetup(t)
	putBin(t, tdir, "note 2.txt", filepath.Join(dir, "other", "note.txt"), time.Now().Add(-time.Hour))
	m = press(m, keyPress('t'), keyPress(' '))
	m.sel["note 2.txt"] = true
	m = press(m, keyPress('f'))
	if m.menu != menuCollide || len(m.pend.collide) != 1 || readStr(filepath.Join(dir, "other", "note.txt")) != "note 1.txt" {
		t.Fatalf("меню %d, ждут %d, err %q", m.menu, len(m.pend.collide), m.err)
	}
	m = press(m, keyPress('k'), ctrl('z'))
	if names(t, filepath.Join(dir, "other")) != "" || !exists(infoPath(tdir, "note 1.txt")) || !exists(infoPath(tdir, "note 2.txt")) {
		t.Fatalf("отмена обоих: %q, err %q", names(t, filepath.Join(dir, "other")), m.err)
	}
}

// X в корзине — «delete forever?»; Enter удаляет и вещь, и сведения.
// Папка «только для чтения» не мешает. Без выделения — ничего.
func TestBinPurge(t *testing.T) {
	m, _, tdir := binSetup(t)
	os.Chmod(filepath.Join(tdir, "files", "photos", "sub"), 0o500)
	m = press(m, keyPress('t'))
	if m = press(m, keyPress('x')); m.confirm != "" {
		t.Fatalf("без выделения %q", m.confirm)
	}
	m = press(m, keyPress(' '), keyPress('x'))
	if l := screenAt(t, m, 92, 24)[1]; !strings.Contains(l, "note.txt") || !strings.Contains(l, "delete forever?") {
		t.Fatalf("вопрос: %q", l)
	}
	if m2 := press(m, keyPress(tea.KeyEsc)); m2.bin == nil || !exists(filepath.Join(tdir, "files", "note 1.txt")) {
		t.Fatal("Esc на вопросе сделал лишнее")
	}
	m = press(m, keyPress(tea.KeyEsc), ctrl('a'), keyPress('x'))
	if m.confirm != "delete 3 forever?" {
		t.Fatalf("%q", m.confirm)
	}
	m = press(m, keyPress(tea.KeyEnter))
	if names(t, filepath.Join(tdir, "files")) != "" || names(t, filepath.Join(tdir, "info")) != "" || m.err != "" {
		t.Fatalf("осталось %q и %q, err %q", names(t, filepath.Join(tdir, "files")), names(t, filepath.Join(tdir, "info")), m.err)
	}
	if lineWith(screenAt(t, m, 92, 24), "empty") < 0 {
		t.Fatal("пустая корзина не названа пустой")
	}
}

// Ссылка в корзине — не папка: в неё не войти, а X удаляет саму ссылку.
// Папку на пути подменили ссылкой — ни удалить, ни вернуть через неё.
func TestBinLinks(t *testing.T) {
	m, dir, tdir := binSetup(t)
	real := filepath.Join(dir, "docs")
	os.Symlink(real, filepath.Join(tdir, "files", "link"))
	m = press(m, keyPress('t'))
	if m = press(on(t, m, "link"), keyPress(tea.KeyRight)); !m.binRoot() {
		t.Fatalf("вошли по ссылке: %q", m.dir)
	}
	press(m, keyPress(' '), keyPress('x'), keyPress(tea.KeyEnter))
	if exists(filepath.Join(tdir, "files", "link")) || !exists(filepath.Join(real, "here.txt")) {
		t.Fatal("удалена не ссылка")
	}
	os.Symlink(real, filepath.Join(tdir, "files", "link"))
	for _, p := range []string{filepath.Join(tdir, "files", "link", "here.txt"), filepath.Join(tdir, "files"), filepath.Join(real, "here.txt")} {
		if err := purgeOne(tdir, p); err == nil || !exists(p) {
			t.Fatalf("%s: err %v", p, err)
		}
		if _, err := binPlace(tdir, p); err == nil {
			t.Fatalf("%s: место нашлось", p)
		}
	}
}

// Смонтированное в корзине не удаляется.
func TestBinPurgeMount(t *testing.T) {
	_, _, tdir := binSetup(t)
	p := filepath.Join(tdir, "files", "photos")
	fakeMounts(t, filepath.Join(realPath(p), "sub"))
	if err := purgeOne(tdir, p); !errors.Is(err, errMount) || !exists(filepath.Join(p, "sub", "a.jpg")) {
		t.Fatalf("err %v", err)
	}
}

// Enter, N, Ctrl+X и Ctrl+V в корзине ничего не делают; выход после
// операции с переходом ведёт в папку, а не в корзину.
func TestBinKeysOff(t *testing.T) {
	fakeClip(t)
	m, dir, _ := binSetup(t)
	m = press(m, keyPress(' '), ctrl('c'), keyPress('t'), keyPress(' '))
	n := press(m, keyPress(tea.KeyEnter), keyPress('n'), ctrl('x'), ctrl('v'))
	if n.quit || n.renameInput || n.bufCut || n.op != nil || labels(n) != labels(m) || n.err != "" {
		t.Fatalf("quit %v rename %v cut %v err %q", n.quit, n.renameInput, n.bufCut, n.err)
	}
	m.leaveNow(leaveCd)
	if got := strings.TrimSpace(readStr(m.outPath)); got != filepath.Join(dir, "docs") {
		t.Fatalf("переход в %q", got)
	}
}

// Меню S в корзине — с «deleted»; Shift+D — сначала старые. Внутри папки
// его нет, там по имени.
func TestBinSort(t *testing.T) {
	m, _, _ := binSetup(t)
	if m2 := press(m, keyPress('s'), keyPress('d')); m2.sortKey != "name" || m2.menu != menuSort {
		t.Fatal("deleted в обычной папке")
	}
	m = press(m, keyPress('t'), keyPress('s'), tea.KeyPressMsg{Code: 'd', Mod: tea.ModShift})
	if labels(m) != "lost photos/ note.txt" {
		t.Fatalf("сначала старые: %q", labels(m))
	}
	m = press(m, keyPress('s'), keyPress('n'))
	if labels(m) != "photos/ lost note.txt" {
		t.Fatalf("по имени: %q", labels(m))
	}
	m = press(m, keyPress('s'), keyPress('d'), ctrl('f'), typeKey('n'), typeKey('o'), typeKey('t'), typeKey('e'), typeKey('.'))
	if labels(m) != "note.txt" {
		t.Fatalf("поиск по прежнему имени: %q", labels(m))
	}
}

// Корзины нет — она пуста, и сама появляется, когда в неё что-то удалят.
// Папку, из которой открыли, удалили — T всё равно работает.
func TestBinMissing(t *testing.T) {
	tdir, dir := homeTrash(t)
	gone := filepath.Join(dir, "gone")
	os.Mkdir(gone, 0o755)
	m := newModel(theme.New(), gone, "")
	c := &msgCollector{}
	m.send = c.send
	defer func() { m.stopWatch() }()
	os.Remove(gone)
	m = press(m, keyPress('t'))
	if m.bin == nil || m.bin.dir != tdir || lineWith(screenAt(t, m, 80, 24), "empty") < 0 {
		t.Fatalf("err %q", m.err)
	}
	putBin(t, tdir, "f", filepath.Join(gone, "f"), time.Now())
	for range 600 {
		c.mu.Lock()
		msgs := c.msgs
		c.msgs = nil
		c.mu.Unlock()
		for _, msg := range msgs {
			m = step(m, msg)
		}
		if labels(m) == "f" && m.view[0].from != "" {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("в корзине %q", labels(m))
}

// Корзина на другом диске: чужой или подменённой не верим; вещь не
// вернётся за пределы диска даже через ссылку на нём.
func TestBinDisk(t *testing.T) {
	root, home := t.TempDir(), t.TempDir()
	tdir := filepath.Join(root, ".Trash-1000")
	os.Symlink(home, filepath.Join(root, "docs"))
	putBin(t, tdir, "evil", "docs/new/evil", time.Now())
	putBin(t, tdir, "good", "a/good", time.Now())
	if _, err := binPlace(tdir, filepath.Join(tdir, "files", "evil")); err == nil || !strings.Contains(err.Error(), "another disk") {
		t.Fatalf("evil: %v", err)
	}
	if err := RestoreFromTrash(tdir, "evil"); err == nil || names(t, home) != "" {
		t.Fatalf("evil вернулся: %v", err)
	}
	if dst, err := binPlace(tdir, filepath.Join(tdir, "files", "good")); err != nil || dst != filepath.Join(root, "a", "good") {
		t.Fatalf("good: %q %v", dst, err)
	}
	os.Rename(filepath.Join(tdir, "files"), filepath.Join(root, "x"))
	os.Symlink(filepath.Join(root, "x"), filepath.Join(tdir, "files"))
	if err := checkTrash(tdir); err == nil {
		t.Fatal("ссылке вместо files поверили")
	}
}

// Возвращение на другой диск: копия на месте, в корзине ничего не осталось.
func TestBinRestoreCopy(t *testing.T) {
	otherDiskMoves(t)
	m, dir, tdir := binSetup(t)
	m = press(m, keyPress('t'))
	press(on(t, m, "photos"), keyPress('f'))
	if !exists(filepath.Join(dir, "docs", "photos", "sub", "a.jpg")) || exists(filepath.Join(tdir, "files", "photos")) || exists(infoPath(tdir, "photos")) {
		t.Fatalf("err %q", m.err)
	}
}

// Мест не создать — причина словами, вещь остаётся в корзине.
func TestBinNoRight(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root может всё")
	}
	m, dir, tdir := binSetup(t)
	os.Chmod(dir, 0o500)
	defer os.Chmod(dir, 0o755)
	m = press(m, keyPress('t'), keyPress('f'))
	if !strings.Contains(m.err, unix.EACCES.Error()) || !exists(filepath.Join(tdir, "files", "note 1.txt")) || !exists(infoPath(tdir, "note 1.txt")) {
		t.Fatalf("err %q", m.err)
	}
}

// Окно корзины при любой ширине: не шире терминала, имя и «trash» видны.
func TestBinWidths(t *testing.T) {
	m, dir, tdir := binSetup(t)
	putBin(t, tdir, "длинное имя файла с пробелами и ещё чем-нибудь.txt", filepath.Join(dir, "очень", "длинный", "путь", "к", "папке", "проекта", "x"), time.Now())
	m.cols = cols{size: true, created: true, modified: true}
	m = press(m, keyPress('t'), ctrl('a'))
	for w := 1; w <= 120; w++ {
		lines := screenAt(t, m, w, 24)
		for i, l := range lines {
			if ansi.StringWidth(l) > min(w, blockW) {
				t.Fatalf("ширина %d, строка %d шире: %q", w, i, l)
			}
		}
		if w >= 24 && (!strings.Contains(lines[0], "trash") || lineWith(lines, "note") < 0) {
			t.Fatalf("ширина %d:\n%s", w, strings.Join(lines, "\n"))
		}
	}
}
