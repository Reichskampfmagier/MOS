package main

import (
	"errors"
	"sync"
	"sync/atomic"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/neovim/go-client/nvim"
)

// Встроенный Neovim: невидимый процесс (--embed), один на приложение.
// Он присылает события интерфейса (screen.go), Lagezentrum шлёт ему
// клавиши и размер.
//
// Запросы к Neovim идут через очередь в отдельной горутине, по порядку:
// Update никогда не ждёт Neovim, поэтому окно не замирает, даже если
// Neovim задумался.

// uiOptions — что Neovim рисует сам, а что отдаёт нам. Сетка одна, цвета
// rgb. Вкладки (ext_tabline), командную строку, меню дополнения и
// сообщения Neovim не рисует: их рисует Lagezentrum (cmdview.go). Вся
// сетка — под текст, строки команд в ней нет.
var uiOptions = map[string]any{
	"rgb":           true,
	"ext_linegrid":  true,
	"ext_tabline":   true,
	"ext_cmdline":   true,
	"ext_popupmenu": true,
	"ext_messages":  true,
}

// QueueLen — сколько запросов ждёт Neovim, пока он занят. Очередь полна —
// Neovim не отвечает, запрос теряется (nvimLost).
const QueueLen = 4096

// redrawMsg — события Neovim с прошлого flush до этого включительно:
// готовый кадр.
type redrawMsg struct{ events [][]any }

// nvimStartedMsg — Neovim запущен (err — не вышло).
type nvimStartedMsg struct{ err error }

// nvimExitedMsg — процесс Neovim завершился; ed — чей (после
// перезапуска старый уже не нужен).
type nvimExitedMsg struct{ ed *editor }

// nvimSelectMsg — выделение — select (набранное заменяет его), не visual.
type nvimSelectMsg bool

// nvimCursorMsg — курсор в тексте: строка и столбец в знаках, с 1; part — сколько
// пройдено, в процентах (-1 — неизвестно), section — в каком он разделе.
type nvimCursorMsg struct {
	line, col, part int
	section         string
	row             int // строка файла, с 0
}

// nvimErrMsg — запрос к Neovim не выполнился.
type nvimErrMsg struct{ err error }

// editor — процесс Neovim и очередь запросов к нему. Общий для копий
// модели — указатель.
type editor struct {
	send  func(tea.Msg) // сообщение программе (tea.Program.Send)
	reqs  chan func(*nvim.Nvim) error
	batch [][]any // события с прошлого flush (только горутина событий)
	cuts  [][]any // то же — знаки под «<<<» (topcut.go)

	big     bool // Neovim оставляет место под крупные заголовки (heads.go)
	title   bool // и под название с фактами (title.go)
	shown   any  // какие свойства видны над текстом (noteprops.go)
	once    sync.Once
	running atomic.Bool   // очередь запросов работает (Neovim запущен)
	done    chan struct{} // очередь закрыта, Neovim завершён
}

func newEditor() *editor {
	return &editor{title: true, reqs: make(chan func(*nvim.Nvim) error, QueueLen), done: make(chan struct{})}
}

// errLost — очередь запросов полна: Neovim не отвечает.
var errLost = errors.New("not responding")

// request — поставить запрос в очередь; false — очередь полна.
func (e *editor) request(f func(*nvim.Nvim) error) bool {
	select {
	case e.reqs <- f:
		return true
	default:
		return false
	}
}

// start — команда: запустить Neovim в папке dir с сеткой w×h и открыть
// file. Запросы, поставленные раньше, выполнятся после запуска.
func (e *editor) start(dir, base, file string, w, h int) tea.Cmd {
	return func() tea.Msg {
		real, err := realBase(base)
		if err != nil {
			return nvimStartedMsg{err}
		}
		env, err := nvimEnv(real, dir)
		if err != nil {
			return nvimStartedMsg{err}
		}
		v, err := nvim.NewChildProcess(
			nvim.ChildProcessArgs("--embed", "--clean", "-n", "-i", "NONE"),
			nvim.ChildProcessDir(dir),
			nvim.ChildProcessEnv(env),
			nvim.ChildProcessServe(false),
			// Свой журнал клиента молчит: он писал бы поверх окна.
			nvim.ChildProcessLogf(func(string, ...any) {}),
		)
		if err != nil {
			return nvimStartedMsg{err}
		}
		if err := v.RegisterHandler("redraw", e.redraw); err != nil {
			v.Close()
			return nvimStartedMsg{err}
		}
		if err := v.RegisterHandler("lagezentrum", e.notify); err != nil {
			v.Close()
			return nvimStartedMsg{err}
		}
		go func() {
			v.Serve()
			e.send(nvimExitedMsg{e})
		}()
		for _, step := range []func() error{
			func() error { return v.ExecLua(initLua, nil, real, AutosaveDelay.Milliseconds()) }, // isolate.go
			func() error { return v.ExecLua(modeLua+marksLua+quitLua+wordLua, nil) },
			func() error { return v.ExecLua(textLua, nil) },
			func() error { return v.ExecLua(berichtLua, nil) },
			func() error { return v.ExecLua(formatLua, nil) },
			func() error { return v.ExecLua(linksLua, nil) },
			func() error { return v.ExecLua(titleLua, nil, e.title, e.shown) },
			func() error { return v.ExecLua(noteTableLua, nil) },
			func() error { return v.ExecLua(topcutLua, nil) },
			func() error { return v.ExecLua(splitLua, nil) },
			func() error { return v.AttachUI(max(w, 1), max(h, 1), uiOptions) },
			func() error {
				if file == "" { // все файлы закрыты (:q) — пусто
					return nil
				}
				return v.Command("edit " + escapePath(file))
			},
		} {
			if err := step(); err != nil {
				v.Close()
				return nvimStartedMsg{err}
			}
		}
		e.running.Store(true)
		go e.serve(v)
		return nvimStartedMsg{}
	}
}

// serve выполняет запросы по очереди, пока её не закроют (stop).
func (e *editor) serve(v *nvim.Nvim) {
	defer close(e.done)
	defer v.Close()
	for f := range e.reqs {
		if err := f(v); err != nil {
			e.send(nvimErrMsg{err})
		}
	}
}

// stop — закрыть очередь и дождаться, пока Neovim завершится (не дольше
// секунды). Neovim не запускался — сразу.
func (e *editor) stop() {
	e.once.Do(func() { close(e.reqs) })
	if !e.running.Load() {
		return
	}
	select {
	case <-e.done:
	case <-time.After(time.Second):
	}
}

// redraw — обработчик событий интерфейса. Копит события до flush и
// отдаёт программе пачкой: рисуется только целый кадр.
func (e *editor) redraw(updates ...[]any) {
	for _, u := range updates {
		if len(u) > 0 && u[0] == "flush" {
			e.batch = append(append(e.batch, e.cuts...), u)
			e.send(redrawMsg{e.batch})
			e.batch, e.cuts = nil, nil
			continue
		}
		e.batch = append(e.batch, u)
	}
}

// notify — свои уведомления из init.lua и сторожей: rpcnotify(0, 'lagezentrum', …).
func (e *editor) notify(args ...any) {
	if len(args) == 6 && args[0] == "cursor" {
		e.send(nvimCursorMsg{line: toInt(args[1]), col: toInt(args[2]), part: toInt(args[3]), section: toStr(args[4]), row: toInt(args[5])})
	}
	if len(args) == 3 && args[0] == "title" {
		e.send(nvimTitleMsg{toStr(args[1]), toStr(args[2])})
	}
	if len(args) == 4 && args[0] == "notetables" {
		e.send(parseNoteTables(toStr(args[1]), toInt(args[2]), args[3]))
	}
	if len(args) == 4 && args[0] == "noteat" {
		e.send(nvimNoteAtMsg{toInt(args[1]), toInt(args[2]), toInt(args[3])})
	}
	if len(args) == 2 && args[0] == "notenew" {
		e.send(nvimNoteNewMsg(toInt(args[1])))
	}
	if len(args) == 2 && args[0] == "notestray" {
		e.send(nvimNoteStrayMsg(toStr(args[1])))
	}
	if len(args) == 2 && args[0] == "notepaste" {
		e.send(nvimNotePasteMsg(toStr(args[1])))
	}
	if len(args) == 2 && args[0] == "notesel" {
		list, _ := args[1].([]any)
		out := nvimNoteSelMsg{}
		for _, x := range list {
			out = append(out, toInt(x))
		}
		e.send(out)
	}
	if len(args) == 3 && args[0] == "outline" {
		e.send(nvimOutlineMsg{toStr(args[1]), toStr(args[2])})
	}
	if len(args) == 3 && args[0] == "words" {
		e.send(nvimWordsMsg{toStr(args[1]), toInt(args[2])})
	}
	if len(args) == 4 && args[0] == "file" {
		e.send(nvimFileMsg{toStr(args[1]), toInt(args[2]), toInt(args[3])})
	}
	if len(args) == 4 && args[0] == "topcut" {
		e.cuts = append(e.cuts, []any{topcutEvent, args[1:]})
	}
	if len(args) == 3 && args[0] == "block" {
		e.cuts = append(e.cuts, []any{blockEvent, args[1:]})
	}
	if len(args) == 4 && args[0] == "stamp" {
		e.send(nvimStampMsg{toStr(args[1]), toInt(args[2]), toStr(args[3])})
	}
	if len(args) == 4 && args[0] == "props" {
		e.send(nvimPropsMsg{toStr(args[1]), toStr(args[2]), toStr(args[3])})
	}
	if len(args) == 2 && args[0] == "insertgone" {
		late, _ := args[1].(bool)
		e.send(nvimInsertGoneMsg{late})
	}
	if len(args) == 1 && args[0] == "stale" {
		e.send(nvimStaleMsg{})
	}
	if len(args) == 1 && args[0] == "staleprops" {
		e.send(nvimStalePropsMsg{})
	}
	if len(args) == 2 && args[0] == "split" {
		b, _ := args[1].(bool)
		e.send(nvimSplitMsg(b))
	}
	if len(args) == 3 && args[0] == "unborn" {
		typed, _ := args[2].(bool)
		e.send(nvimUnbornMsg{toStr(args[1]), typed})
	}
	if len(args) == 2 && args[0] == "links" {
		list, _ := args[1].([]any)
		out := nvimLinksMsg{}
		for _, x := range list {
			out = append(out, toStr(x))
		}
		e.send(out)
	}
	if len(args) == 4 && args[0] == "link" {
		new, _ := args[3].(bool)
		e.send(nvimLinkMsg{toStr(args[1]), toStr(args[2]), new})
	}
	if len(args) == 3 && args[0] == "back" {
		typed, _ := args[2].(bool)
		e.send(nvimBackMsg{toInt(args[1]), typed})
	}
	if len(args) == 2 && args[0] == "offer" {
		e.send(nvimOfferMsg(toStr(args[1])))
	}
	if len(args) == 2 && args[0] == "conflict" {
		e.send(nvimConflictMsg{toStr(args[1])})
	}
	if len(args) == 2 && args[0] == "closed" {
		e.send(nvimClosedMsg{toStr(args[1])})
	}
	if len(args) == 2 && args[0] == "copy" {
		e.send(nvimCopyMsg(toStr(args[1])))
	}
	if len(args) == 2 && args[0] == "heads" {
		e.send(parseHeads(args[1]))
	}
	if len(args) == 2 && args[0] == "format" {
		on := nvimFormatMsg{}
		if kinds, ok := args[1].(map[string]any); ok {
			for k, v := range kinds {
				on[k], _ = v.(bool)
			}
		}
		e.send(on)
	}
	if len(args) == 2 && args[0] == "select" {
		b, _ := args[1].(bool)
		e.send(nvimSelectMsg(b))
	}
}

// input — клавиши в нотации Neovim (keys.go).
func (e *editor) input(keys string) bool {
	return e.request(func(v *nvim.Nvim) error {
		_, err := v.Input(keys)
		return err
	})
}

// mouse — событие мыши в клетке сетки (nvim_input_mouse): button —
// left, wheel; action — press, drag, release, up, down; mod — S, C, A.
func (e *editor) mouse(button, action, mod string, row, col int) bool {
	return e.request(func(v *nvim.Nvim) error { return v.InputMouse(button, action, mod, 0, row, col) })
}

// resize — новый размер сетки.
func (e *editor) resize(w, h int) bool {
	return e.request(func(v *nvim.Nvim) error { return v.TryResizeUI(max(w, 1), max(h, 1)) })
}

// lua — выполнить код Lua с аргументами (их код получает через «...»).
// save — сохранить файлы с правками (init.lua, lagezentrum_save).
func (e *editor) save() {
	if e != nil {
		e.lua("lagezentrum_save()")
	}
}

func (e *editor) lua(code string, args ...any) bool {
	return e.request(func(v *nvim.Nvim) error { return v.ExecLua(code, nil, args...) })
}

// escapePath — путь для команды :edit: пробелы и особые знаки Ex —
// с обратной косой чертой (как fnameescape).
func escapePath(p string) string {
	var b []rune
	for _, r := range p {
		switch r {
		case ' ', '\t', '\n', '*', '?', '[', '{', '`', '$', '\\', '%', '#', '\'', '"', '|', '!', '<':
			b = append(b, '\\')
		}
		b = append(b, r)
	}
	return string(b)
}
