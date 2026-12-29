package main

import (
	"cmp"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
)

// Что уже запущено — по окнам sway (IPC: get_tree), а не по своему
// списку: состояние живёт в системе. Пока окно лаунчера показано, отметки
// обновляются по событиям sway; при показе и перед действием окна
// перечитываются.

// Типы сообщений IPC sway (i3-ipc).
const (
	ipcCommand   = 0
	ipcSubscribe = 2
	ipcTree      = 4
)

var ipcMagic = []byte("i3-ipc")

// window — окно sway.
type window struct {
	ID    int64  // con_id
	AppID string // app_id (Wayland)
	Class string // класс окна X11 (XWayland)
	Here  bool   // на рабочем столе, где сейчас фокус
}

// windowsMsg — окна sway сейчас (err — sway недоступен).
type windowsMsg struct {
	wins []window
	err  error
}

// windowEventMsg — окна изменились: открылось или закрылось.
type windowEventMsg struct{}

// focusedMsg — переключились на окно приложения (или не вышло).
type focusedMsg struct{ err error }

// ipc — одно сообщение sway: отправить и прочитать ответ.
func ipc(conn io.ReadWriter, typ uint32, payload []byte) ([]byte, error) {
	if err := ipcSend(conn, typ, payload); err != nil {
		return nil, err
	}
	_, data, err := ipcRead(conn)
	return data, err
}

func ipcSend(w io.Writer, typ uint32, payload []byte) error {
	msg := make([]byte, 0, 14+len(payload))
	msg = append(msg, ipcMagic...)
	msg = binary.NativeEndian.AppendUint32(msg, uint32(len(payload)))
	msg = binary.NativeEndian.AppendUint32(msg, typ)
	msg = append(msg, payload...)
	_, err := w.Write(msg)
	return err
}

func ipcRead(r io.Reader) (typ uint32, data []byte, err error) {
	head := make([]byte, 14)
	if _, err := io.ReadFull(r, head); err != nil {
		return 0, nil, err
	}
	if string(head[:6]) != string(ipcMagic) {
		return 0, nil, errors.New("sway ipc: bad reply")
	}
	n := binary.NativeEndian.Uint32(head[6:10])
	typ = binary.NativeEndian.Uint32(head[10:14])
	data = make([]byte, n)
	_, err = io.ReadFull(r, data)
	return typ, data, err
}

func dialSway() (net.Conn, error) {
	sock := os.Getenv("SWAYSOCK")
	if sock == "" {
		return nil, errors.New("sway is not running")
	}
	return net.Dial("unix", sock)
}

// loadWindows — окна sway в фоне.
func loadWindows() tea.Cmd {
	return func() tea.Msg {
		wins, err := readWindows()
		return windowsMsg{wins, err}
	}
}

// readWindows — окна sway сейчас, недавние первыми.
func readWindows() ([]window, error) {
	conn, err := dialSway()
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	data, err := ipc(conn, ipcTree, nil)
	if err != nil {
		return nil, err
	}
	return parseTree(data)
}

// parseTree — окна из ответа get_tree. Порядок — по фокусу: у каждого узла
// sway перечисляет вложенные от недавних к давним (focus), поэтому первым
// идёт окно, где фокус сейчас, вторым — где он был до того на этом столе.
func parseTree(data []byte) ([]window, error) {
	type node struct {
		ID       int64  `json:"id"`
		Type     string `json:"type"`
		AppID    string `json:"app_id"`
		WinProps struct {
			Class string `json:"class"`
		} `json:"window_properties"`
		Focus    []int64 `json:"focus"`
		Nodes    []node  `json:"nodes"`
		Floating []node  `json:"floating_nodes"`
	}
	var root node
	if err := json.Unmarshal(data, &root); err != nil {
		return nil, err
	}
	var out []window
	desks := 0 // первый рабочий стол по порядку фокуса — тот, где он сейчас
	var walk func(n node, here bool)
	walk = func(n node, here bool) {
		if n.Type == "workspace" {
			desks++
			here = desks == 1
		}
		if (n.Type == "con" || n.Type == "floating_con") && (n.AppID != "" || n.WinProps.Class != "") {
			out = append(out, window{ID: n.ID, AppID: n.AppID, Class: n.WinProps.Class, Here: here})
		}
		// Кого в focus нет (спрятанное в scratchpad), тот — в конце.
		place := func(c node) int {
			if i := slices.Index(n.Focus, c.ID); i >= 0 {
				return i
			}
			return len(n.Focus)
		}
		kids := slices.Concat(n.Nodes, n.Floating)
		slices.SortStableFunc(kids, func(a, b node) int { return place(a) - place(b) })
		for _, c := range kids {
			walk(c, here)
		}
	}
	walk(root, false)
	return out, nil
}

// watchWindows подписывается на события окон sway — на всё время работы
// лаунчера. nil — sway недоступен.
func watchWindows() (net.Conn, error) {
	conn, err := dialSway()
	if err != nil {
		return nil, err
	}
	if _, err := ipc(conn, ipcSubscribe, []byte(`["window"]`)); err != nil {
		conn.Close()
		return nil, err
	}
	return conn, nil
}

// nextWindowEvent ждёт, пока окно откроется или закроется. Остальные события
// (фокус, а заголовки терминалы и браузеры меняют постоянно) отметок не
// меняют и пропускаются. Соединение закрылось — команда больше не
// повторяется.
func nextWindowEvent(conn net.Conn) tea.Cmd {
	if conn == nil {
		return nil
	}
	return func() tea.Msg {
		for {
			_, data, err := ipcRead(conn)
			if err != nil {
				return nil
			}
			var ev struct {
				Change string `json:"change"`
			}
			if json.Unmarshal(data, &ev) == nil && (ev.Change == "new" || ev.Change == "close") {
				return windowEventMsg{}
			}
		}
	}
}

// open — главное действие: приложение запущено — переключиться на его окно,
// иначе запустить. Окна читаются заново: отметки на экране могли отстать.
func open(a app) tea.Cmd {
	return func() tea.Msg {
		if wins, err := readWindows(); err == nil {
			if w, ok := nextWindow(a, wins); ok {
				return focusedMsg{focusWindow(w.ID)}
			}
		}
		return launchedMsg{a.ID, start(a)}
	}
}

// focusWindow переключает sway на окно id (рабочий стол — как обычно).
func focusWindow(id int64) error {
	conn, err := dialSway()
	if err != nil {
		return err
	}
	defer conn.Close()
	data, err := ipc(conn, ipcCommand, []byte("[con_id="+strconv.FormatInt(id, 10)+"] focus"))
	if err != nil {
		return err
	}
	var res []struct {
		Success bool   `json:"success"`
		Error   string `json:"error"`
	}
	if json.Unmarshal(data, &res) == nil && len(res) > 0 && !res[0].Success {
		return errors.New(res[0].Error)
	}
	return nil
}

// windowsOf — окна приложения a, в том же порядке. Сопоставление честное:
// только точное совпадение (без учёта регистра) app_id или класса окна с
// одним из имён приложения (matchNames). Не уверен — не отмечаем.
func windowsOf(a app, wins []window) []window {
	names := matchNames(a)
	var out []window
	for _, w := range wins {
		if slices.ContainsFunc(names, func(n string) bool {
			return strings.EqualFold(w.AppID, n) || strings.EqualFold(w.Class, n)
		}) {
			out = append(out, w)
		}
	}
	return out
}

// matchNames — имена, под которыми окно приложения a видно в sway:
// StartupWMClass, id .desktop-файла и, только если StartupWMClass нет, имя
// программы (program).
func matchNames(a app) []string {
	names := []string{strings.TrimSuffix(a.ID, ".desktop")}
	if a.WMClass != "" {
		return append(names, a.WMClass)
	}
	if p := program(a.Exec); p != "" && !a.Terminal { // в терминале окно — kitty, а не программа
		names = append(names, p)
	}
	return names
}

// program — имя программы, если команда запускает только её. С аргументами
// это уже другое приложение: ярлык игры — «steam steam://rungameid/440»,
// веб-приложение — «chromium --app-id=…», и окно Steam или браузера не их.
// Обёртки снимаются: «env ИМЯ=значение … программа» и flatpak run, где имя
// программы — в --command. "" — по команде окно не узнать.
func program(argv []string) string {
	if len(argv) > 0 && filepath.Base(argv[0]) == "env" {
		argv = argv[1:]
		for len(argv) > 0 && strings.Contains(argv[0], "=") && argv[0][0] != '-' {
			argv = argv[1:]
		}
	}
	if len(argv) > 1 && filepath.Base(argv[0]) == "flatpak" && argv[1] == "run" {
		command := ""
		argv = argv[2:]
		for len(argv) > 0 && strings.HasPrefix(argv[0], "-") {
			if c, ok := strings.CutPrefix(argv[0], "--command="); ok {
				command = c
			}
			argv = argv[1:]
		}
		// Осталось имя приложения и его аргументы; @@ и @@u — место для файлов.
		argv = slices.DeleteFunc(slices.Clone(argv), func(s string) bool { return strings.HasPrefix(s, "@@") })
		if len(argv) != 1 || command == "" {
			return ""
		}
		return filepath.Base(command)
	}
	if len(argv) != 1 {
		return ""
	}
	return filepath.Base(argv[0])
}

// nextWindow — на какое окно приложения a переключиться; ok = false — окон
// нет. Обычно — на то, где были последним. Если лаунчер открыли прямо из окна
// этого приложения — на следующее по кругу, поэтому повторный Enter обходит
// их все.
func nextWindow(a app, wins []window) (w window, ok bool) {
	own := windowsOf(a, wins)
	if len(own) == 0 {
		return window{}, false
	}
	here := lastWindow(wins)
	if own[0].ID != here {
		return own[0], true
	}
	// Круг — по номерам: порядок фокуса после каждого перехода меняется, и по
	// нему ходили бы только между двумя окнами.
	slices.SortFunc(own, func(x, y window) int { return cmp.Compare(x.ID, y.ID) })
	i := slices.IndexFunc(own, func(w window) bool { return w.ID == here })
	return own[(i+1)%len(own)], true
}

// lastWindow — номер окна, из которого открыли лаунчер: первое по фокусу на
// рабочем столе, где фокус (сам лаунчер — не окно sway). 0 — стол пуст.
func lastWindow(wins []window) int64 {
	if len(wins) > 0 && wins[0].Here {
		return wins[0].ID
	}
	return 0
}
