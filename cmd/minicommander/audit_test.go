package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"golang.org/x/sys/unix"

	"magicos/internal/theme"
)

// Тесты по находкам второго аудита (docs/audits, 2026-12-23).

// screenAt — окно без красок в терминале w×h, по строкам, без отступа.
func screenAt(t *testing.T, m model, w, h int) []string {
	t.Helper()
	m = step(m, tea.WindowSizeMsg{Width: w, Height: h})
	var out []string
	for _, l := range m.frameLines(m.blockWidth()) {
		out = append(out, ansi.Strip(l))
	}
	if n := theme.FrameLines(m.View().Content); n > h {
		t.Fatalf("терминал %d×%d: кадр в %d строк — верх срезан", w, h, n)
	}
	return out
}

// lineWith — строка окна, где есть text; −1 — нет.
func lineWith(lines []string, text string) int {
	return slices.IndexFunc(lines, func(l string) bool { return strings.Contains(l, text) })
}

// toOther — вставка paths в другую папку, где эти имена уже есть.
func toOther(paths []string) []transfer {
	var out []transfer
	for _, p := range paths {
		out = append(out, transfer{src: p, dst: filepath.Join("/другая/папка", filepath.Base(p))})
	}
	return out
}

// many — модель в папке с n файлами file00…
func many(t *testing.T, n int) (model, string) {
	t.Helper()
	dir := t.TempDir()
	for i := range n {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("file%02d", i)), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return newModel(theme.New(), dir, filepath.Join(t.TempDir(), "out")), dir
}

// Н1. В терминале любой высоты видно путь и строку под курсором — и в
// начале списка, и в конце, с ошибкой, вопросом, операцией и меню.
func TestScreenFitsHeight(t *testing.T) {
	m, _ := many(t, 40)
	states := map[string]func(m *model){
		"список":    func(m *model) {},
		"ошибка":    func(m *model) { m.err = "boom" },
		"вопрос":    func(m *model) { m.confirm, m.ask, m.askPaths = "trash 2?", askTrash, []string{"/a", "/b"} },
		"операция":  func(m *model) { m.op = &operation{what: "copy"} },
		"всё сразу": func(m *model) { m.err = "boom"; m.op = &operation{what: "copy"}; m.confirm, m.ask = "skip?", askSkip },
	}
	for name, set := range states {
		for h := 5; h <= 45; h++ {
			for _, key := range []rune{tea.KeyHome, tea.KeyEnd} {
				mm := press(m, keyPress(key))
				set(&mm)
				mm = step(mm, tea.WindowSizeMsg{Width: 80, Height: h})
				lines := screenAt(t, mm, 80, h)
				if !strings.Contains(lines[0], "/40") || lineWith(lines, mm.cursorName()) < 1 {
					t.Fatalf("%s, высота %d: нет пути или курсора (%s):\n%s", name, h, mm.cursorName(), strings.Join(lines, "\n"))
				}
			}
		}
	}
	// Меню: выбранный вариант виден; подсказки — не выше терминала.
	mm := press(m, keyPress('s'), keyPress(tea.KeyDown), keyPress(tea.KeyDown), keyPress(tea.KeyDown))
	if lines := screenAt(t, mm, 80, 4); lineWith(lines, "modified") < 0 {
		t.Fatalf("меню в низком терминале:\n%s", strings.Join(lines, "\n"))
	}
	screenAt(t, press(m, keyPress('h')), 40, 10)
}

// Ни одна строка не шире окна — при любой ширине и в любом состоянии.
func TestScreenFitsWidth(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"длинное имя файла с пробелами и ещё чем-нибудь.txt", "日本語のファイル名はとても長い.txt", "a"} {
		os.WriteFile(filepath.Join(dir, n), make([]byte, 12345), 0o644)
	}
	os.Mkdir(filepath.Join(dir, "папка"), 0o755)
	base := newModel(theme.New(), dir, filepath.Join(t.TempDir(), "out"))
	base.cols = cols{size: true, created: true, modified: true}
	base = press(base, ctrl('a'))
	states := map[string]func(m *model){
		"буфер": func(m *model) { m.setBuf(m.selPaths(), true) },
		"один":  func(m *model) { m.confirm, m.ask, m.askPaths = "delete forever?", askRemove, m.selPaths()[1:2] },
		"скрытый": func(m *model) {
			m.confirm, m.ask, m.askPaths = "trash?", askTrash, []string{dir + "/нет " + m.view[1].name}
		},
		"ошибка": func(m *model) { m.err = "permission denied: " + m.view[1].name },
		"операция": func(m *model) {
			m.op = &operation{what: "copy", done: 1, total: 3}
			m.confirm, m.ask = "cancel?", askCancel
		},
		"имя":  func(m *model) { m.cursor = 2; m.startRename() },
		"ждёт": func(m *model) { m.filterInput = true; m.pend.collide = toOther(m.selPaths()) },
		"меню": func(m *model) {
			m.pend.collide = toOther(m.selPaths()[:1])
			m.menu = menuCollide
		},
	}
	for name, set := range states {
		m := base
		set(&m)
		for w := 1; w <= 120; w++ {
			for i, l := range screenAt(t, m, w, 24) {
				if ansi.StringWidth(l) > min(w, blockW) {
					t.Fatalf("%s, ширина %d, строка %d шире: %q", name, w, i, l)
				}
			}
		}
	}
	// Узкое окно: колонки уступают имени.
	if lines := screenAt(t, base, 24, 24); lineWith(lines, "ago") >= 0 || lineWith(lines, "длинное") < 0 {
		t.Fatalf("узкое окно:\n%s", strings.Join(lines, "\n"))
	}
}

// Н2. Отмена посреди копии: временного файла не остаётся, под настоящим
// именем ничего нет, оригинал цел; это не неудача.
func TestCancelCopy(t *testing.T) {
	dir := t.TempDir()
	tree(t, dir, map[string]string{"src/a": "a", "src/big": strings.Repeat("x", 5*copyChunk), "to/keep": "k"})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	j := once(cancel)
	j.ctx = ctx
	var f fails
	done := pasteAll([]transfer{{src: filepath.Join(dir, "src"), dst: filepath.Join(dir, "to", "src")}}, false, j, &f)
	if len(done) != 0 || f.n != 0 || names(t, filepath.Join(dir, "to")) != "keep" || names(t, filepath.Join(dir, "src")) != "a big" {
		t.Fatalf("вставлено %d, неудач %d, в папке %q", len(done), f.n, names(t, filepath.Join(dir, "to")))
	}
}

// C во время операции — вопрос; C ещё раз ничего не меняет, Enter
// отменяет. Без операции C ничего не делает.
func TestCancelKey(t *testing.T) {
	c := &msgCollector{}
	m, _ := fixture(t)
	if m = press(m, keyPress('c')); m.confirm != "" {
		t.Fatalf("без операции: %q", m.confirm)
	}
	m.send = c.send
	m.runOp("copy", func(j *job) func(*model) { <-j.ctx.Done(); return nil })
	m = press(m, keyPress('c'), keyPress('c'))
	if m.confirm != "cancel?" || lineWith(screenAt(t, m, 80, 24), "copy  cancel? ") < 0 {
		t.Fatalf("вопрос %q:\n%s", m.confirm, strings.Join(screenAt(t, m, 80, 24), "\n"))
	}
	m = press(m, keyPress(tea.KeyEnter))
	if m = step(m, c.op(t)); m.op != nil || m.err != "" || m.quit {
		t.Fatalf("op %v err %q quit %v", m.op, m.err, m.quit)
	}
}

// Операция кончилась, пока висел вопрос о ней: вопрос уходит, и Enter,
// нажатый на него с опозданием, не закрывает проводник.
func TestLateEnterAfterOp(t *testing.T) {
	c := &msgCollector{}
	m, _ := fixture(t)
	m.send = c.send
	release := make(chan struct{})
	m.runOp("copy", func(*job) func(*model) { <-release; return nil })
	m = press(m, keyPress('c'))
	close(release)
	m = step(m, c.op(t))
	if m = press(m, keyPress(tea.KeyEnter)); m.quit || m.confirm != "" {
		t.Fatalf("quit %v confirm %q", m.quit, m.confirm)
	}
	m.deaf = time.Time{}
	if m = press(m, keyPress(tea.KeyEnter)); !m.quit {
		t.Fatal("обычный Enter не работает")
	}
}

// Н3. Корзина отказала, а человек уже нажал что-то другое: причина видна,
// вопроса «delete forever?» нет, Enter ничего не удаляет.
func TestNoRemoveQuestionWhenBusy(t *testing.T) {
	m, dir := filesDir(t, "a.txt")
	t.Setenv("HOME", "/nonexistent-home-for-ex-test")
	c := &msgCollector{}
	m.send = c.send
	defer func() { m.stopWatch() }()
	m = press(m, keyPress(' '), keyPress('x'), keyPress(tea.KeyEnter), ctrl('f'))
	m = step(m, c.op(t))
	if m.confirm != "" || !strings.Contains(m.err, "not trashed") {
		t.Fatalf("вопрос %q, причина %q", m.confirm, m.err)
	}
	m = press(m, keyPress(tea.KeyEnter), keyPress(tea.KeyEnter))
	if !exists(filepath.Join(dir, "a.txt")) {
		t.Fatal("файл удалён насовсем")
	}
}

// Н7. Ошибка вставки видна и в меню совпадений, и после него.
func TestPasteErrorThroughMenu(t *testing.T) {
	fakeClip(t)
	_, dir := homeTrash(t)
	tree(t, dir, map[string]string{"a/f": "новое", "b/f": "старое"})
	unix.Mkfifo(filepath.Join(dir, "a", "pipe"), 0o644)
	m := at(t, filepath.Join(dir, "b"), false, filepath.Join(dir, "a", "f"), filepath.Join(dir, "a", "pipe"))
	m = press(m, ctrl('v'))
	if m.menu != menuCollide || lineWith(screenAt(t, m, 80, 24), "not copied: pipe") < 0 {
		t.Fatalf("меню %d:\n%s", m.menu, strings.Join(screenAt(t, m, 80, 24), "\n"))
	}
	if m = press(m, keyPress('r')); !strings.Contains(m.err, "not copied: pipe") || readStr(filepath.Join(dir, "b", "f")) != "новое" {
		t.Fatalf("после меню: %q", m.err)
	}
}

// Н8. Просили выйти после вставки, а она упёрлась в совпадение: окно
// остаётся с меню.
func TestWaitStaysForCollide(t *testing.T) {
	fakeClip(t)
	_, dir := homeTrash(t)
	tree(t, dir, map[string]string{"a/f": "1", "b/f": "2"})
	m := at(t, filepath.Join(dir, "b"), false, filepath.Join(dir, "a", "f"))
	c := &msgCollector{}
	m.send = c.send
	defer func() { m.stopWatch() }()
	m = press(m, ctrl('v'), keyPress(tea.KeyEnter), keyPress(tea.KeyEnter))
	if m = step(m, c.op(t)); m.quit || m.menu != menuCollide {
		t.Fatalf("quit %v menu %d", m.quit, m.menu)
	}
	// Enter из прошлой серии нажатий не выбирает «replace».
	if m = press(m, keyPress(tea.KeyEnter)); m.menu != menuCollide || m.op != nil {
		t.Fatal("ранний Enter ответил в меню")
	}
}

// Esc, пока ждём конца операции, — передумали выходить.
func TestEscStopsWaiting(t *testing.T) {
	c := &msgCollector{}
	m, _ := fixture(t)
	m.send = c.send
	release := make(chan struct{})
	m.runOp("copy", func(*job) func(*model) { <-release; return nil })
	m = press(m, keyPress(tea.KeyEsc), keyPress(tea.KeyEnter))
	if lineWith(screenAt(t, m, 80, 24), "then quit") < 0 {
		t.Fatal("не видно, что после операции — выход")
	}
	m = press(m, keyPress(tea.KeyEsc))
	close(release)
	if m = step(m, c.op(t)); m.quit {
		t.Fatal("вышли, хотя передумали")
	}
}

// Н10. Вопрос стоит у удаляемого файла, а не у курсора; его не видно —
// под списком и с именем.
func TestQuestionAtItsRow(t *testing.T) {
	m, _ := filesDir(t, "apple.txt", "zebra.txt")
	m = press(m, keyPress(tea.KeyEnd), keyPress(' '), keyPress(tea.KeyHome), keyPress('x'))
	lines := screenAt(t, m, 80, 24)
	if i := lineWith(lines, "trash?"); i < 0 || !strings.Contains(lines[i], "zebra.txt") {
		t.Fatalf("вопрос не у своего файла:\n%s", strings.Join(lines, "\n"))
	}
	m = press(m, keyPress(tea.KeyEsc), ctrl('f'))
	for _, r := range "apple" {
		m = press(m, typeKey(r))
	}
	m = press(m, keyPress(tea.KeyDown), keyPress('x')) // zebra.txt скрыт поиском
	if lines := screenAt(t, m, 80, 24); lineWith(lines, " trash zebra.txt? ") < 0 {
		t.Fatalf("нет вопроса с именем:\n%s", strings.Join(lines, "\n"))
	}
}

// Н11. Пока шёл перенос, буфер занял кто-то другой: он не стирается.
func TestSyncCutForeign(t *testing.T) {
	fakeClip(t)
	dir := t.TempDir()
	gone := []string{filepath.Join(dir, "переехал")}
	CopyTextBuffer("чужой текст")
	if left, err := syncCut(gone); left != nil || err != nil {
		t.Fatalf("%v %v", left, err)
	}
	if data, _ := wlPasteFn(mimeText); string(data) != "чужой текст" {
		t.Fatalf("буфер стёрт: %q", data)
	}
	CopyBuffer(gone, true)
	syncCut(gone)
	if _, _, err := PasteBuffer(); !errors.Is(err, errClipEmpty) {
		t.Fatalf("переехавшее осталось в буфере: %v", err)
	}
}

// Метка буфера: Ctrl+C и сразу Ctrl+V — вставка ждёт записи; запись не
// вышла, буфер занял другой, скопировали текст — метка уходит.
func TestClipLabel(t *testing.T) {
	fakeClip(t)
	copyFn, watchFn := wlCopyFn, wlWatchFn
	t.Cleanup(func() { wlCopyFn, wlWatchFn = copyFn, watchFn })
	var mu sync.Mutex
	put := func(mime string, data []byte) error { mu.Lock(); defer mu.Unlock(); return copyFn(mime, data) }
	paste := wlPasteFn
	wlPasteFn = func(mime string) ([]byte, error) { mu.Lock(); defer mu.Unlock(); return paste(mime) }
	var changed func()
	stopped := false
	wlWatchFn = func(cb func()) (func(), error) { changed = cb; return func() { stopped = true }, nil }
	wlCopyFn = func(mime string, data []byte) error { time.Sleep(100 * time.Millisecond); return put(mime, data) }

	m, dir := fixture(t)
	c := &msgCollector{}
	m.send = c.send
	defer func() { m.stopWatch() }()
	m = press(m, keyPress(tea.KeyEnd), keyPress(' '), ctrl('c'), keyPress(tea.KeyHome), keyPress(tea.KeyRight), ctrl('v'))
	m = step(m, c.op(t))
	if names(t, m.dir) != "apple.txt" || len(m.bufList) != 1 {
		t.Fatalf("вставлено %q, метка %v (%s)", names(t, m.dir), m.bufList, dir)
	}
	// Буфер занял другой.
	apply := func() {
		t.Helper()
		for range 400 {
			c.mu.Lock()
			msgs := c.msgs
			c.msgs = nil
			c.mu.Unlock()
			for _, msg := range msgs {
				m = step(m, msg)
			}
			if len(m.bufList) == 0 {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatal("метка осталась")
	}
	put(mimeText, []byte("текст"))
	put(mimeURIs, nil)
	changed()
	apply()
	// Запись не вышла.
	wlCopyFn = func(string, []byte) error { return errClipSlow }
	m.sel = map[string]bool{"apple.txt": true}
	m = press(m, ctrl('x'))
	apply()
	if m.err != errClipSlow.Error() {
		t.Fatalf("err %q", m.err)
	}
	// Скопировали имя текстом.
	m.setBuf([]string{"/x"}, false)
	m.copyTextChoice("n")
	if len(m.bufList) != 0 {
		t.Fatal("после Alt+C метка осталась")
	}
	if m.bg.stop(); !stopped {
		t.Fatal("слежка за буфером не снята")
	}
}

// Буфер, который не ответил, — ошибка, а не «пусто».
func TestSlowClipIsError(t *testing.T) {
	fakeClip(t)
	paste := wlPasteFn
	t.Cleanup(func() { wlPasteFn = paste })
	wlPasteFn = func(string) ([]byte, error) { return nil, errClipSlow }
	m, _ := fixture(t)
	if m = press(m, ctrl('v')); m.err != "clipboard does not answer" {
		t.Fatalf("err %q", m.err)
	}
}

// Н12. N и сразу Enter не трогают имя с битыми буквами; правка, где они
// остались, — отказ.
func TestRenameBrokenName(t *testing.T) {
	dir := t.TempDir()
	bad := "\xff\xfe\xfd.txt"
	if err := os.WriteFile(filepath.Join(dir, bad), nil, 0o644); err != nil {
		t.Skip(err)
	}
	m := newModel(theme.New(), dir, "")
	m = press(m, keyPress('n'), keyPress(tea.KeyEnter))
	if names(t, dir) != bad || m.renameInput || len(m.jr.entries) != 0 {
		t.Fatalf("имя %q, поле %v", names(t, dir), m.renameInput)
	}
	m = press(m, keyPress('n'), typeKey('1'), keyPress(tea.KeyEnter))
	if names(t, dir) != bad || !m.renameInput || !strings.Contains(m.err, "broken letters") {
		t.Fatalf("имя %q, err %q", names(t, dir), m.err)
	}
}

// Н13. Имя занято жёсткой ссылкой на этот же файл — занято.
func TestRenameHardLink(t *testing.T) {
	m, dir := filesDir(t, "a", "z")
	os.Remove(filepath.Join(dir, "z"))
	os.Link(filepath.Join(dir, "a"), filepath.Join(dir, "b"))
	m = press(m, keyPress('n'), tea.KeyPressMsg{Code: tea.KeyBackspace}, typeKey('b'), keyPress(tea.KeyEnter))
	if m.err != "already exists: b" || !m.renameInput || len(m.jr.entries) != 0 || names(t, dir) != "a b" {
		t.Fatalf("err %q журнал %d", m.err, len(m.jr.entries))
	}
}

// Н15. В ошибке сначала причина, потом имя — без пути.
func TestSay(t *testing.T) {
	long := "/очень/длинный/путь/secret"
	for _, tc := range []struct {
		err  error
		want string
	}{
		{&fs.PathError{Op: "open", Path: long, Err: unix.EACCES}, "permission denied: secret"},
		{&os.LinkError{Op: "rename", Old: long, New: "/b/new", Err: unix.ENOSPC}, "no space left on device: secret"},
		{&os.LinkError{Op: "rename", Old: long, New: "/b/new", Err: fs.ErrExist}, "file already exists: new"},
		{fmt.Errorf("cannot undo %q: %w", "pasted", &fs.PathError{Op: "lstat", Path: long, Err: unix.ENOENT}), `cannot undo "pasted": no such file or directory: secret`},
		{errors.New("просто"), "просто"},
	} {
		if got := say(tc.err); got != tc.want {
			t.Errorf("say(%v) = %q, want %q", tc.err, got, tc.want)
		}
	}
	f := fails{}
	f.add(errCanceled)
	f.add(nil)
	if f.text() != "" {
		t.Fatalf("отмена — не неудача: %q", f.text())
	}
	f.add(unix.EACCES)
	f.add(unix.ENOSPC)
	if f.text() != "2 failed: permission denied" {
		t.Fatalf("%q", f.text())
	}
}

// Н16. Папку выше переименовали, саму папку удалили и создали снова —
// наблюдатель сообщает, что путь изменился; спящий Close выходит сразу.
func TestWatchPath(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "a", "b", "c")
	os.MkdirAll(dir, 0o755)
	lost := make(chan bool, 64)
	watch := func() *watcher {
		w, err := newWatcher(dir, func(l bool) { lost <- l })
		if err != nil {
			t.Fatal(err)
		}
		return w
	}
	wait := func(what string) {
		t.Helper()
		for {
			select {
			case l := <-lost:
				if l {
					return
				}
			case <-time.After(3 * time.Second):
				t.Fatal(what, "не замечено")
			}
		}
	}
	w := watch()
	os.WriteFile(filepath.Join(root, "a", "посторонний"), nil, 0o644) // не на пути — молчим
	select {
	case <-lost:
		t.Fatal("посторонний файл в папке выше принят за изменение")
	case <-time.After(2 * coalesce):
	}
	os.Rename(filepath.Join(root, "a"), filepath.Join(root, "x"))
	wait("переименование папки выше")
	w.Close()
	w = watch() // папки нет — ждём, не появится ли
	os.Rename(filepath.Join(root, "x"), filepath.Join(root, "a"))
	wait("возвращение папки")
	w.Close()
	w = watch()
	os.RemoveAll(dir)
	wait("удаление папки")
	w.Close()
}

// Папка пропала и вернулась — список сам становится верным.
func TestGoneAndBack(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "d")
	tree(t, dir, map[string]string{"f": "f"})
	m := newModel(theme.New(), dir, "")
	c := &msgCollector{}
	m.send = c.send
	m = step(m, tea.WindowSizeMsg{Width: 80, Height: 24})
	defer func() { m.stopWatch() }()
	until := func(what string, ok func() bool) {
		t.Helper()
		for range 600 {
			c.mu.Lock()
			msgs := c.msgs
			c.msgs = nil
			c.mu.Unlock()
			for _, msg := range msgs {
				m = step(m, msg)
			}
			if ok() {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatal(what)
	}
	os.Rename(dir, dir+"2")
	until("пропажа не замечена", func() bool { return m.gone })
	os.Rename(dir+"2", dir)
	until("возвращение не замечено", func() bool { return !m.gone && len(m.view) == 1 })
}

// Н17. Отмена отказала: «skip?» → Enter забывает эту запись, и Ctrl+Z
// доходит до более ранней.
func TestSkipUndo(t *testing.T) {
	_, _ = homeTrash(t)
	m, dir := filesDir(t, "a", "b")
	m = press(m, keyPress(' '), keyPress('x'), keyPress(tea.KeyEnter)) // a — в корзину
	m = press(m, keyPress(' '), keyPress('x'), keyPress(tea.KeyEnter)) // b — в корзину
	os.WriteFile(filepath.Join(dir, "b"), []byte("другой"), 0o644)
	m = press(m, ctrl('z'))
	if m.confirm != "skip?" || !strings.Contains(m.err, "cannot undo") {
		t.Fatalf("вопрос %q, err %q", m.confirm, m.err)
	}
	if lines := screenAt(t, m, 80, 24); lineWith(lines, " skip? ") < 0 || lineWith(lines, "already exists: b") < 0 {
		t.Fatalf("окно:\n%s", strings.Join(lines, "\n"))
	}
	if m2 := press(m, keyPress(tea.KeyEsc)); len(m2.jr.entries) != 2 {
		t.Fatal("Esc забыл запись")
	}
	m = press(m, keyPress(tea.KeyEnter), ctrl('z'))
	if readStr(filepath.Join(dir, "a")) != "a" || readStr(filepath.Join(dir, "b")) != "другой" || len(m.jr.entries) != 0 {
		t.Fatalf("a %q, b %q, записей %d", readStr(filepath.Join(dir, "a")), readStr(filepath.Join(dir, "b")), len(m.jr.entries))
	}
}

// Н19. Совпадения при открытом поиске: буквы идут в поиск, меню
// открывается, когда поле закрыто.
func TestCollideWaitsForField(t *testing.T) {
	fakeClip(t)
	_, dir := homeTrash(t)
	tree(t, dir, map[string]string{"a/f": "1", "b/f": "2"})
	m := at(t, filepath.Join(dir, "b"), false, filepath.Join(dir, "a", "f"))
	c := &msgCollector{}
	m.send = c.send
	defer func() { m.stopWatch() }()
	m = press(m, ctrl('v'), ctrl('f'))
	m = step(m, c.op(t))
	if m.menu != menuNone || lineWith(screenAt(t, m, 80, 24), "paste waits: f exists") < 0 {
		t.Fatalf("меню %d:\n%s", m.menu, strings.Join(screenAt(t, m, 80, 24), "\n"))
	}
	m = press(m, typeKey('r'))
	if string(m.filterText) != "r" || readStr(filepath.Join(dir, "b", "f")) != "2" {
		t.Fatalf("поиск %q", string(m.filterText))
	}
	if m = press(m, keyPress(tea.KeyEsc)); m.menu != menuCollide {
		t.Fatal("меню не открылось после поиска")
	}
}

// Строка в буфере под курсором: клетка глифа — цвета буфера; у
// невыделенной строки — свой глиф.
func TestBufferCursorRow(t *testing.T) {
	m, _ := filesDir(t, "a", "b")
	for _, tc := range []struct {
		cut   bool
		glyph string
		bg    theme.State
	}{{false, theme.GlyphCopied, theme.Active}, {true, theme.GlyphCut, theme.Seen}} {
		m.setBuf([]string{filepath.Join(m.dir, "a"), filepath.Join(m.dir, "b")}, tc.cut)
		m = step(m, tea.WindowSizeMsg{Width: 40, Height: 24})
		for i := range 2 { // под курсором и нет
			line := m.rowLine(m.st, 40, i, m.colWidths(40))
			if !strings.HasPrefix(ansi.Strip(line), tc.glyph+"ab"[i:i+1]) || !strings.Contains(line, bgCode(m.st.MarkBg[tc.bg])) {
				t.Errorf("cut %v, строка %d: %q", tc.cut, i, line)
			}
		}
	}
}

// Курсор остаётся на своём файле после смены сортировки и снятия поиска;
// Ctrl+A выделяет всё видимое.
func TestCursorStaysOnFile(t *testing.T) {
	m, dir := filesDir(t, "a", "bb", "c")
	os.WriteFile(filepath.Join(dir, "c"), make([]byte, 100), 0o644)
	m = step(m, dirChangedMsg{})
	m = press(m, keyPress(tea.KeyEnd), keyPress('s'), keyPress('s'))
	if m.cursorName() != "c" || m.cursor != 0 {
		t.Fatalf("после сортировки: %q, строка %d", m.cursorName(), m.cursor)
	}
	m = press(m, ctrl('f'), typeKey('b'), keyPress(tea.KeyDown), ctrl('a'), keyPress(tea.KeyEsc))
	if m.cursorName() != "bb" || len(m.sel) != 1 || !m.sel["bb"] {
		t.Fatalf("после поиска: %q, выделено %v", m.cursorName(), m.sel)
	}
}

// Медленная папка: окно не ждёт её дольше readWait, пишет «loading…», и
// список приходит потом; уйти из неё можно сразу.
func TestSlowFolder(t *testing.T) {
	m, dir := fixture(t)
	release := make(chan struct{})
	t.Cleanup(func() { readDirFn = readEntries })
	readDirFn = func(d string) ([]entry, error) {
		if filepath.Base(d) == "sub" {
			<-release
			return []entry{{name: "late"}}, nil
		}
		return readEntries(d)
	}
	c := &msgCollector{}
	m.send = c.send
	defer func() { m.stopWatch() }()
	start := time.Now()
	m = press(m, keyPress(tea.KeyRight))
	if d := time.Since(start); d > time.Second || lineWith(screenAt(t, m, 80, 24), "loading…") < 0 {
		t.Fatalf("ждали %v, экран:\n%s", d, strings.Join(screenAt(t, m, 80, 24), "\n"))
	}
	left := press(m, keyPress(tea.KeyLeft))
	defer func() { left.stopWatch() }()
	if len(left.view) != 3 {
		t.Fatalf("из медленной папки не уйти: %v (%s)", left.view, dir)
	}
	close(release)
	msgs := c.wait(1)
	for _, msg := range msgs {
		m, left = step(m, msg), step(left, msg)
	}
	if len(m.view) != 1 || m.reading || len(left.view) != 3 {
		t.Fatalf("дочитано %v; в другой папке %v", m.view, left.view)
	}
}

// Перенос многих файлов на другой диск: отмена во время записи на диск —
// оригиналы целы, вставленное — копии.
func TestCancelMoveKeepsOriginals(t *testing.T) {
	otherDiskMoves(t)
	dir := t.TempDir()
	tree(t, dir, map[string]string{"a/1": "1", "a/2": "2", "b/k": ""})
	ctx, cancel := context.WithCancel(context.Background())
	j := &job{ctx: ctx, report: func(done, total int64) {
		if exists(filepath.Join(dir, "b", "1")) {
			cancel()
		}
	}}
	var f fails
	done := pasteAll([]transfer{
		{src: filepath.Join(dir, "a", "1"), dst: filepath.Join(dir, "b", "1")},
		{src: filepath.Join(dir, "a", "2"), dst: filepath.Join(dir, "b", "2")},
	}, true, j, &f)
	if names(t, filepath.Join(dir, "a")) != "1 2" || names(t, filepath.Join(dir, "b")) != "1 k" || len(done) != 1 || done[0].cut {
		t.Fatalf("на старом месте %q, на новом %q, %+v", names(t, filepath.Join(dir, "a")), names(t, filepath.Join(dir, "b")), done)
	}
	if f.text() != "canceled, originals kept: 1" {
		t.Fatalf("%q", f.text())
	}
}
