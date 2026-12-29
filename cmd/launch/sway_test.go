package main

import (
	"bytes"
	"net"
	"path/filepath"
	"slices"
	"testing"

	tea "charm.land/bubbletea/v2"

	"mos/internal/theme"
)

// Стол 3: лаунчер открыт из окна 94 (kitty), до него был 78; стол 6: Steam и
// второй firefox; в scratchpad (в focus его нет) — clip.
const treeJSON = `{"id":1,"type":"root","focus":[2],"nodes":[
 {"id":90,"type":"output","focus":[91],"nodes":[{"id":91,"type":"workspace","focus":[92],"nodes":[],
  "floating_nodes":[{"id":92,"type":"floating_con","app_id":"mos-clip"}]}]},
 {"id":2,"type":"output","focus":[3,6],"nodes":[
  {"id":6,"type":"workspace","focus":[60,61],"nodes":[{"id":61,"type":"con","app_id":"firefox"}],
   "floating_nodes":[{"id":60,"type":"floating_con","app_id":null,"window_properties":{"class":"Steam"}}]},
  {"id":3,"type":"workspace","focus":[95,94,78,5],
   "nodes":[{"id":78,"type":"con","app_id":"firefox"},
            {"id":94,"type":"con","app_id":"kitty"},
            {"id":5,"type":"con","focus":[39],"nodes":[{"id":39,"type":"con","app_id":"org.telegram.desktop"}]}],
   "floating_nodes":[{"id":95,"type":"floating_con","app_id":"mos-launch","focused":true}]}]}]}`

// Окна — по порядку фокуса, спрятанные — в конце.
func TestParseTree(t *testing.T) {
	wins, err := parseTree([]byte(treeJSON))
	if err != nil {
		t.Fatal(err)
	}
	var ids []int64
	for _, w := range wins {
		ids = append(ids, w.ID)
	}
	if !slices.Equal(ids, []int64{95, 94, 78, 39, 60, 61, 92}) {
		t.Errorf("order %v", ids)
	}
	if wins[4].Class != "Steam" || wins[4].Here || !wins[3].Here {
		t.Errorf("steam: %+v", wins[4])
	}
}

func TestWindowsOf(t *testing.T) {
	wins, _ := parseTree([]byte(treeJSON))
	flatpak := []string{"/usr/bin/flatpak", "run", "--branch=stable", "--command=/app/bin/steam", "com.valvesoftware.Steam"}
	cases := []struct {
		a    app
		want int
	}{
		{app{ID: "firefox.desktop", WMClass: "firefox", Exec: []string{"/usr/lib/firefox/firefox"}}, 2},
		{app{ID: "org.telegram.desktop.desktop", WMClass: "TelegramDesktop", Exec: []string{"Telegram"}}, 1}, // WMClass не тот, но id файла совпал
		{app{ID: "steam-native.desktop", Exec: []string{"/usr/bin/steam"}}, 1},                               // по имени программы, класс X11, регистр
		{app{ID: "kitty.desktop", Exec: []string{"kitty"}}, 1},
		{app{ID: "btop.desktop", Exec: []string{"btop"}, Terminal: true}, 0}, // окно kitty — не btop
		{app{ID: "foo.desktop", Exec: []string{"fire"}}, 0},                  // только точное совпадение, не кусок

		// Ярлык игры и веб-приложение — не Steam и не браузер.
		{app{ID: "Half-Life.desktop", Exec: []string{"steam", "steam://rungameid/70"}}, 0},
		{app{ID: "chat.desktop", Exec: []string{"/usr/bin/firefox", "--app-id=x"}}, 0},
		{app{ID: "chat.desktop", WMClass: "crx_x", Exec: []string{"firefox"}}, 0}, // класс окна известен: программа не в счёт
		// Обёртки.
		{app{ID: "x.desktop", Exec: []string{"env", "A=1", "B=2", "steam"}}, 1},
		{app{ID: "x.desktop", Exec: []string{"env", "A=1", "steam", "steam://rungameid/70"}}, 0},
		{app{ID: "com.valvesoftware.Steam.desktop", Exec: append(slices.Clone(flatpak), "@@u", "@@")}, 1},
		{app{ID: "Half-Life.desktop", Exec: append(slices.Clone(flatpak), "steam://rungameid/70")}, 0},
	}
	for _, c := range cases {
		if got := windowsOf(c.a, wins); len(got) != c.want {
			t.Errorf("%s %q: %d windows, want %d", c.a.ID, c.a.Exec, len(got), c.want)
		}
	}
}

// Enter ведёт в последнее окно приложения, а из него самого — в следующее:
// повторный Enter обходит все.
func TestNextWindow(t *testing.T) {
	a := app{ID: "x.desktop"}
	const here, other = true, false
	x := func(id int64, here bool) window { return window{ID: id, AppID: "x", Here: here} }
	next := func(wins ...window) int64 {
		w, ok := nextWindow(a, wins)
		if !ok {
			t.Fatal("no window")
		}
		return w.ID
	}
	if got := next(window{ID: 9, AppID: "y", Here: true}, x(2, here), x(1, here)); got != 2 {
		t.Errorf("from another app: %d, want the recent 2", got)
	}
	if got := next(x(1, other), x(2, other)); got != 1 {
		t.Errorf("from an empty workspace: %d, want the recent 1", got)
	}
	// Круг: после каждого Enter выбранное окно — самое недавнее.
	wins := []window{x(1, here), x(2, here), x(3, here)}
	var seen []int64
	for range 4 {
		id := next(wins...)
		seen = append(seen, id)
		i := slices.IndexFunc(wins, func(w window) bool { return w.ID == id })
		wins = slices.Insert(slices.Delete(wins, i, i+1), 0, x(id, here))
	}
	if !slices.Equal(seen, []int64{2, 3, 1, 2}) {
		t.Errorf("repeated enter: %v", seen)
	}
	if _, ok := nextWindow(a, nil); ok {
		t.Error("no windows, but one was found")
	}
}

// Фокус на пустом рабочем столе: ни одно окно не «здесь».
func TestParseTreeEmptyDesk(t *testing.T) {
	wins, err := parseTree([]byte(`{"type":"root","focus":[1],"nodes":[{"id":1,"type":"output","focus":[3,2],"nodes":[
		{"id":2,"type":"workspace","focus":[5],"nodes":[{"id":5,"type":"con","app_id":"x"}]},
		{"id":3,"type":"workspace","focus":[],"nodes":[]}]}]}`))
	if err != nil || len(wins) != 1 || wins[0].Here {
		t.Fatalf("%v %v", wins, err)
	}
}

func TestIPCFrame(t *testing.T) {
	var b bytes.Buffer
	if err := ipcSend(&b, ipcTree, []byte("{}")); err != nil {
		t.Fatal(err)
	}
	typ, data, err := ipcRead(&b)
	if err != nil || typ != ipcTree || string(data) != "{}" {
		t.Errorf("roundtrip: %d %q %v", typ, data, err)
	}
}

// fakeSway — сокет, который отвечает на get_tree деревом treeJSON и
// записывает команды: до настоящего sway тест не доходит.
func fakeSway(t *testing.T) (cmds chan string) {
	t.Helper()
	sock := filepath.Join(t.TempDir(), "sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	t.Setenv("SWAYSOCK", sock)
	cmds = make(chan string, 8)
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			typ, data, _ := ipcRead(c)
			if typ == ipcTree {
				ipcSend(c, typ, []byte(treeJSON))
			} else {
				cmds <- string(data)
				ipcSend(c, typ, []byte(`[{"success":true}]`))
			}
			c.Close()
		}
	}()
	return cmds
}

// Enter на запущенном — переключиться на окно, а не запускать второе. Окна —
// свежие: отметки на экране могли отстать.
func TestEnterFocusesRunning(t *testing.T) {
	cmds := fakeSway(t)
	m := newModel([]app{{ID: "firefox.desktop", Name: "Firefox", Exec: []string{"firefox"}}}, state{}, nil)
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("enter must do something")
	}
	if msg, ok := cmd().(focusedMsg); !ok || msg.err != nil {
		t.Fatalf("enter on a running app must focus it, got %T %v", msg, msg.err)
	}
	if got := <-cmds; got != "[con_id=78] focus" {
		t.Errorf("command %q", got)
	}
	mm, _ := m.Update(loadWindows()())
	if m = mm.(model); m.state(m.apps[0]) != theme.Active {
		t.Error("firefox must be marked as running")
	}
}

// Смена заголовка и фокуса лаунчер не будит, новое окно — будит.
func TestNextWindowEvent(t *testing.T) {
	a, b := net.Pipe()
	defer b.Close()
	go func() {
		for _, c := range []string{"title", "focus", "new"} {
			ipcSend(b, 0x80000003, []byte(`{"change":"`+c+`"}`))
		}
	}()
	if _, ok := nextWindowEvent(a)().(windowEventMsg); !ok {
		t.Error("no event")
	}
	go func() {
		ipcSend(b, 0x80000003, []byte(`{"change":"title"}`))
		b.Close()
	}()
	if msg := nextWindowEvent(a)(); msg != nil {
		t.Errorf("title: %T, want nothing", msg)
	}
}
