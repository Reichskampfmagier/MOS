package main

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"mos/internal/disktool"
	"mos/internal/polkit"
)

// fake — система в памяти; вызовы записываются.
type fake struct {
	v          volumes
	home, root []disktool.Item
	ah, ar     disktool.Auto
	noatime    bool
	calls      []string
	fail       map[string]error // шаг очистки по имени первой строки
}

func newFake() *fake {
	return &fake{
		v: volumes{home: disktool.Volume{Name: "/home", Size: 500e9, Used: 300e9, Free: 175e9},
			root: disktool.Volume{Name: "/", Size: 100e9, Used: 40e9, Free: 55e9}},
		home: []disktool.Item{{Kind: disktool.Trash, Name: "trash", Size: 3e9}, {Kind: disktool.Yay, Name: "yay builds", Size: 2e9},
			{Kind: disktool.Cache, Name: "firefox", Size: 1e9, Busy: true}, {Kind: disktool.Cache, Name: "orphans", Size: 1e9}},
		root: []disktool.Item{{Kind: disktool.Packages, Name: "old packages", Size: 4e9},
			{Kind: disktool.Orphans, Name: "orphans", Size: 5e8, Names: []string{"go", "lib-a"}}},
	}
}

func (f *fake) volumes() (volumes, error) { return f.v, nil }
func (f *fake) usage(volumes) (home, root disktool.Usage) {
	return disktool.Usage{Rows: []disktool.Row{{Name: "Videos/Recordings", Size: 200e9}, {Name: disktool.Temporary, Size: 3e9, Temp: true}, {Name: "trash", Size: 3e9, Temp: true}},
			Temp: 3e9, Trash: 3e9, Sum: 206e9},
		disktool.Usage{Rows: []disktool.Row{{Name: "programs", Size: 20e9}, {Name: disktool.Temporary, Size: 5e9, Temp: true}, {Name: "system", Size: 1e9}, {Name: "other", Size: 14e9}}, Temp: 5e9, Sum: 40e9}
}
func (f *fake) items() (home, root []disktool.Item) { return f.home, f.root }
func (f *fake) autoHome() (disktool.Auto, error)    { return f.ah, nil }
func (f *fake) autoRoot() (disktool.Auto, error)    { return f.ar, nil }
func (f *fake) reads() bool                         { return !f.noatime }
func (f *fake) saveHome(change func(*disktool.Auto)) error {
	change(&f.ah)
	return nil
}
func (f *fake) saveRoot(k autoKind, v int) error {
	f.calls = append(f.calls, fmt.Sprintf("root %s %d", k, v))
	k.Set(&f.ar, v)
	return nil
}
func (f *fake) clean(items []disktool.Item) (n int64, err error) {
	var names []string
	for _, i := range items {
		names, n = append(names, string(i.Kind)), n+i.Size
	}
	f.calls = append(f.calls, strings.Join(names, "+"))
	if err := f.fail[items[0].Name]; err != nil {
		return 0, err
	}
	return n, nil
}
func (f *fake) nextAuth() polkit.Request { select {} }

// send отдаёт модели сообщение и выполняет команды; те, что ждут (пароль,
// мигание), — не дольше мига.
func send(m model, msg tea.Msg) model {
	next, cmd := m.Update(msg)
	return drain(next.(model), cmd)
}

func drain(m model, cmd tea.Cmd) model {
	if cmd == nil {
		return m
	}
	got := make(chan tea.Msg, 1)
	go func() { got <- cmd() }()
	select {
	case msg := <-got:
		switch msg := msg.(type) {
		case tea.BatchMsg:
			for _, c := range msg {
				m = drain(m, c)
			}
			return m
		case pulseMsg, tea.QuitMsg, nil:
			return m
		default:
			return send(m, msg)
		}
	case <-time.After(20 * time.Millisecond):
		return m
	}
}

func open(f *fake) model {
	m := newModel(f)
	m = send(m, tea.WindowSizeMsg{Width: 200, Height: 50})
	return drain(m, m.Init())
}

var special = map[string]rune{"enter": tea.KeyEnter, "esc": tea.KeyEscape, "right": tea.KeyRight, "left": tea.KeyLeft, "down": tea.KeyDown, "up": tea.KeyUp}

func press(m model, keys ...string) model {
	for _, k := range keys {
		msg := tea.KeyPressMsg{}
		if c, ok := special[k]; ok {
			msg.Code = c
		} else if k == "space" {
			msg.Code, msg.Text = tea.KeySpace, " "
		} else {
			msg.Code, msg.Text = []rune(k)[0], k
		}
		m = send(m, msg)
	}
	return m
}

func screen(m model) string { return ansi.Strip(m.render()) }

func want(t *testing.T, m model, parts ...string) {
	t.Helper()
	s := screen(m)
	for _, p := range parts {
		if !strings.Contains(s, p) {
			t.Errorf("no %q in\n%s", p, s)
		}
	}
}

func TestSummary(t *testing.T) {
	want(t, open(newFake()), "/home      175 GB free of 500 GB", "/          55 GB free of 100 GB", "Videos/Recordings", "temporary", "programs")
}

func TestAuto(t *testing.T) {
	f := newFake()
	m := press(open(f), "2", "enter", "down", "down")
	if f.ah != (disktool.Auto{}) {
		t.Error("saved before enter")
	}
	m = press(m, "esc", "f", "down", "enter")
	if f.ah.Trash != 14 || len(f.calls) != 0 {
		t.Errorf("home %+v, calls %v", f.ah, f.calls)
	}
	m = press(m, "down", "down", "down", "enter", "down", "down", "enter")
	if !slices.Equal(f.calls, []string{"root packages 2"}) || m.autoRoot.Packages != 2 {
		t.Errorf("calls %v, root %+v", f.calls, m.autoRoot)
	}
}

// Стандарт MOS для нескольких вариантов: в строке — текущее значение,
// варианты — списком под ней.
func TestAutoChoice(t *testing.T) {
	f := newFake()
	f.ah.Trash = 30
	m := press(open(f), "2")
	want(t, m, "● trash", "30 days", "○ logs")
	if strings.Contains(screen(m), "60 days") {
		t.Error("other values are visible before the list is open")
	}
	want(t, press(m, "f", "up"), "○ off", "› ○ 14 days", "● 30 days", "○ 60 days") // курсор двигается, зелёный — нет
	if press(m, "f", "up", "up", "enter"); f.ah.Trash != 0 {
		t.Errorf("off is not chosen: %+v", f.ah)
	}
}

func TestManualMarks(t *testing.T) {
	m := press(open(newFake()), "3")
	// Корзина и сироты не отмечены, занятое — тоже; кэш по имени «orphans»
	// с сиротами не путается.
	want(t, m, "○ trash", "× yay builds", "in use", "× orphans", "○ orphans", "go lib-a", "clear · 7.0 GB", "x to unlock")
	want(t, press(m, "space"), "× trash", "clear · 10 GB")
	want(t, press(open(newFake()), "3", "down", "down", "space"), "firefox is in use", "clear · 7.0 GB")
}

func TestClearLock(t *testing.T) {
	f := newFake()
	m := press(open(f), "3")
	press(m, "down", "down", "down", "down", "down", "down", "down", "enter") // заперто
	press(m, "x", "esc", "enter")
	press(m, "x", "up", "enter")
	press(m, "x", "x", "x")
	if len(f.calls) != 0 {
		t.Fatalf("cleaned: %v", f.calls)
	}
	want(t, press(m, "x", "x"), "clear? · 7.0 GB")
	m = press(m, "ч", "x", "enter") // ч — X в русской раскладке
	if !slices.Equal(f.calls, []string{"packages", "yay", "cache"}) {
		t.Errorf("calls %v", f.calls)
	}
	want(t, m, "freed 7.0 GB")
}

// Не удалось одно — остальное чистится; отказались от пароля — ничего.
func TestClearFailures(t *testing.T) {
	f := newFake()
	f.fail = map[string]error{"yay builds": errors.New("no luck")}
	want(t, press(open(f), "3", "x", "enter"), "no luck", "freed 5.0 GB")

	f = newFake()
	f.fail = map[string]error{"old packages": errCanceled}
	m := press(open(f), "3", "x", "enter")
	if len(f.calls) != 1 || strings.Contains(screen(m), "freed") {
		t.Errorf("calls %v\n%s", f.calls, screen(m))
	}
}

// Окно не шире и не выше терминала; места на картинки нет — текст остаётся.
func TestSizes(t *testing.T) {
	defer func(f func() (int, int)) { cellSize = f }(cellSize)
	cellSize = func() (int, int) { return 9, 18 }
	if s := screen(open(newFake())); strings.Contains(s, "to clear") {
		t.Error("summary shows what is marked")
	}
	m := press(open(newFake()), "3")
	if p := m.plan(m.picHeight()); !p.ok || !p.labels {
		t.Errorf("wide: %+v", p)
	}
	want(t, m, "× to clear", "free", "…/Recordings")
	for _, w := range []int{300, 200, 120, 90, 60, 40, 20} {
		for _, h := range []int{60, 24, 12} {
			m = send(m, tea.WindowSizeMsg{Width: w, Height: h})
			rows := strings.Split(screen(m), "\n")
			if len(rows) > h {
				t.Errorf("%dx%d: %d rows", w, h, len(rows))
			}
			for _, r := range rows {
				if ansi.StringWidth(r) > w {
					t.Errorf("%dx%d: row is %d wide: %q", w, h, ansi.StringWidth(r), r)
				}
			}
			if w >= 40 && !strings.Contains(screen(m), "yay builds") && h > 12 {
				t.Errorf("%dx%d: no text", w, h)
			}
		}
	}
	m.vols.shared = true
	m = send(m, tea.WindowSizeMsg{Width: 200, Height: 50})
	if n := len(m.pieces()); n != 1 {
		t.Errorf("%d miniatures for one disk", n)
	}
}

func TestHelperTalk(t *testing.T) {
	f := newFake()
	args := cleanArgs(f.root)
	if want := []string{"clean", "packages", "orphans=" + disktool.Digest([]string{"go", "lib-a"})}; !slices.Equal(args, want) {
		t.Errorf("args %q", args)
	}
	n, err := cleanResult("packages\t100\t\nlogs\t20\tno luck\n")
	if n != 120 || err == nil || err.Error() != "no luck" {
		t.Errorf("%d %v", n, err)
	}
}

// Пока человек подтверждает, пришёл новый список — подтверждать заново.
func TestListChangesBeforeEnter(t *testing.T) {
	f := newFake()
	m := press(open(f), "3", "x")
	m = send(m, itemsMsg{m.gen, f.home, f.root})
	press(m, "enter")
	if len(f.calls) != 0 {
		t.Errorf("cleaned an unseen list: %v", f.calls)
	}
	m.stale = true
	press(m, "x", "enter")
	if len(f.calls) != 0 {
		t.Errorf("cleaned an old list: %v", f.calls)
	}
}

// Диск с noatime: очистка забытых кэшей не работает, и это видно, даже если
// она включена.
func TestCachesNeedAtime(t *testing.T) {
	f := newFake()
	f.ah.Caches = 30
	if strings.Contains(screen(press(open(f), "2")), "atime") {
		t.Error("the note is shown on a normal disk")
	}
	f.noatime = true
	want(t, press(open(f), "2"), "○ unused caches · needs atime", "30 days")
}
