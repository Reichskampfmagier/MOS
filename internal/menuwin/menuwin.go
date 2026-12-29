// Package menuwin — окно-меню MOS: launch (win+d) и clip (win+v). Окно рисует
// графический слой (quickshell, dist/quickshell/mos/MenuPanel.qml), а всё
// остальное — правила, список, вид — обычная программа Bubble Tea. Она
// живёт, только пока меню открыто: держать её (и терминал для неё) весь
// сеанс стоило бы больше ста мегабайт на каждое меню.
//
// Графический слой запускает программу с --panel и говорит с ней строками
// JSON: в stdin — события (event), из stdout — изменившиеся строки окна и
// просьба спрятать его (reply). Без --panel та же программа работает в
// обычном терминале.
package menuwin

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// Flag — с ним программу запускает графический слой.
const Flag = "--panel"

// Model — меню. Busy — есть незаконченное дело (чтение, запись): пока оно
// идёт, программа спрятанного меню не выходит.
type Model interface {
	tea.Model
	Busy() bool
}

// linger — сколько программа ждёт после того, как меню спрятали: за это время
// успевает уйти уведомление об ошибке (notify ждёт до 5 секунд), а меню,
// открытое снова, появляется без запуска. Переменная — для тестов.
var linger = 6 * time.Second

// inPanel — программа работает в окне графического слоя, а не в терминале.
var inPanel bool

// Run — работа меню до выхода: в терминале или, с --panel, в окне графического
// слоя.
func Run(m Model) error {
	if len(os.Args) > 1 && os.Args[1] == Flag {
		return runPanel(m, os.Stdin, os.Stdout)
	}
	_, err := tea.NewProgram(m).Run()
	return err
}

// HideMsg — меню просит спрятать его окно.
type HideMsg struct{}

// Hide прячет окно меню. Программа запущена в обычном терминале — она просто
// выходит.
func Hide() tea.Cmd {
	if !inPanel {
		return tea.Quit
	}
	return func() tea.Msg { return HideMsg{} }
}

// event — что случилось с окном.
//
//	show  — окно открыли, оно cols × rows знаков
//	hide  — окно спрятали
//	key   — клавиша (key.go)
//	paste — вставка текста
type event struct {
	Type string `json:"type"`
	Cols int    `json:"cols"`
	Rows int    `json:"rows"`
	Text string `json:"text"`
	keyEvent
}

// reply — что показать: изменившиеся строки по номерам; Hide — спрятать окно.
type reply struct {
	Rows map[int][]seg `json:"rows,omitempty"`
	Hide bool          `json:"hide,omitempty"`
}

type (
	eofMsg    struct{} // графический слой закрылся
	lingerMsg int      // спрятанному меню пора выйти; число — какой это показ
)

// panel — меню в окне графического слоя: переводит события окна в сообщения
// Bubble Tea, а вид — в строки из цветных частей.
type panel struct {
	m     Model
	out   *json.Encoder
	shown bool
	shows int      // который по счёту показ
	last  []string // что уже на экране, по строкам
}

func runPanel(m Model, in io.Reader, out io.Writer) error {
	inPanel = true
	p := tea.NewProgram(&panel{m: m, out: json.NewEncoder(out)},
		tea.WithInput(nil), tea.WithOutput(io.Discard), tea.WithoutRenderer())
	go func() {
		sc := bufio.NewScanner(in)
		sc.Buffer(nil, 64<<20) // вставить могут и очень длинное
		for sc.Scan() {
			var e event
			if json.Unmarshal(sc.Bytes(), &e) == nil {
				p.Send(e)
			}
		}
		p.Send(eofMsg{})
	}()
	_, err := p.Run()
	return err
}

func (p *panel) Init() tea.Cmd { return p.m.Init() }

func (p *panel) View() tea.View { return tea.NewView("") } // рисует графический слой

func (p *panel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	switch msg := msg.(type) {
	case event:
		cmd = p.event(msg)
	case tea.WindowSizeMsg: // размер терминала, которого нет; настоящий — в show
	case HideMsg:
		if p.shown {
			p.out.Encode(reply{Hide: true})
			cmd = p.hide()
		}
	case eofMsg:
		cmd = p.hide()
	case lingerMsg:
		switch {
		case p.shown || int(msg) != p.shows: // снова открыли
		case p.m.Busy():
			cmd = p.wait(time.Second)
		default:
			return p, tea.Quit
		}
	default:
		cmd = p.feed(msg)
	}
	p.draw()
	return p, cmd
}

// feed передаёт сообщения меню.
func (p *panel) feed(msgs ...tea.Msg) tea.Cmd {
	var cmds []tea.Cmd
	for _, msg := range msgs {
		m, cmd := p.m.Update(msg)
		p.m = m.(Model)
		cmds = append(cmds, cmd)
	}
	return tea.Batch(cmds...)
}

func (p *panel) event(e event) tea.Cmd {
	switch e.Type {
	case "show":
		p.shown = true
		p.shows++
		p.last = nil
		return p.feed(tea.KeyboardEnhancementsMsg{Flags: ansi.KittyReportEventTypes},
			tea.WindowSizeMsg{Width: e.Cols, Height: e.Rows}, tea.FocusMsg{})
	case "hide":
		return p.hide()
	case "paste":
		return p.feed(tea.PasteMsg{Content: e.Text})
	case "key":
		k, ok := e.key(e.Text)
		switch {
		case !ok:
		case e.Up:
			return p.feed(tea.KeyReleaseMsg(k))
		default:
			return p.feed(tea.KeyPressMsg(k))
		}
	}
	return nil
}

func (p *panel) hide() tea.Cmd {
	p.shown = false
	return tea.Batch(p.feed(tea.BlurMsg{}), p.wait(linger))
}

func (p *panel) wait(d time.Duration) tea.Cmd {
	n := p.shows
	return tea.Tick(d, func(time.Time) tea.Msg { return lingerMsg(n) })
}

// draw отправляет строки, которые изменились.
func (p *panel) draw() {
	if !p.shown {
		return
	}
	lines := strings.Split(p.m.View().Content, "\n")
	changed := map[int][]seg{}
	for i, l := range lines {
		if i >= len(p.last) || p.last[i] != l {
			changed[i] = segments(l)
		}
	}
	p.last = lines
	if len(changed) > 0 {
		p.out.Encode(reply{Rows: changed})
	}
}

// Socket — сокет sway. Если SWAYSOCK нет, сокет ищется там, где sway его
// создаёт ($XDG_RUNTIME_DIR/sway-ipc.<uid>.<pid>.sock), у живого sway.
func Socket() string {
	if s := os.Getenv("SWAYSOCK"); s != "" {
		return s
	}
	dir := os.Getenv("XDG_RUNTIME_DIR")
	if !filepath.IsAbs(dir) {
		return ""
	}
	l, _ := filepath.Glob(filepath.Join(dir, fmt.Sprintf("sway-ipc.%d.*.sock", os.Getuid())))
	for _, s := range l {
		parts := strings.Split(filepath.Base(s), ".")
		if len(parts) != 4 {
			continue
		}
		if pid, err := strconv.Atoi(parts[2]); err == nil {
			if _, err := os.Stat(fmt.Sprintf("/proc/%d", pid)); err == nil {
				return s
			}
		}
	}
	return ""
}
