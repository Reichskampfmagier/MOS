package main

// window.go — оконная форма superfetch (--window): своё плавающее окно
// kitty (его открывает superfetch --open, openWindow; в отличие от volume и
// wifi окон может быть несколько, sway ставит их в центр), тело —
// то же, что в строчной форме, в рамке theme.Panel:
//
//	┌─ ¹system ─ ²hardware ────────────────────────────────────────┐
//	│                                                              │
//	│        ░░░░░░░░    user@host                                 │
//	│        ░серафим    ───────────────                           │
//	│        ░░░░░░░░    kernel: …          shell: …               │
//	│                    …                                         │
//	│                                                              │
//	└──────────────────── ←→ tabs · q quit ────────────────────────┘
//
// Вкладки — в верхней линии рамки (цифра — надстрочным знаком, как в
// volume), подсказки — в нижней; черты между блоками сводки доходят до
// правой рамки и стыкуются с ней. Тело стоит по центру окна; место —
// общее для обеих вкладок: столбик при переключении не прыгает. Окно,
// собрав данные, само просит sway подогнать свой размер под тело (как
// clock): без пустот по краям (решение автора 2026-12-10); и снова, если
// строк стало больше или меньше (вставили флешку, подключили монитор) или
// значение перестало влезать.

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	tea "charm.land/bubbletea/v2"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"golang.org/x/sys/unix"

	"magicos/internal/theme"
)

// Стартовый размер окна в знаках: с ним openWindow открывает kitty
// (TestWindowFits); дальше окно само подгоняет его под сводку (fitWindow).
const (
	WindowCols = 124 // как у окон volume и wifi
	WindowRows = 24
)

// AppID — app_id окна в sway (kitty --class): по нему sway ставит окно.
const AppID = "magicos-superfetch"

// windowPad — отступ тела от рамки по бокам, в знаках: один — без
// пустот у рамки (решение автора 2026-12-10).
const windowPad = 1

// windowSize — размер окна в знаках: пока терминал не сообщил — стартовый
// (WindowCols×WindowRows).
func (m model) windowSize() (int, int) {
	if m.width <= 0 || m.height <= 0 {
		return WindowCols, WindowRows
	}
	return m.width, m.height
}

// area — место под тело сводки в знаках: в строчной форме — терминал без
// верхней и нижней линий (и строки ошибки), в окне — внутри рамки без
// отступов по бокам. 0 — размер неизвестен, места сколько угодно; так и
// пока окно подгоняется: сводка в полный вид, окно растёт под неё, а не она
// сжимается под прежнее окно.
func (m model) area() (w, h int) {
	if m.window {
		if !m.fit.done {
			return 0, 0
		}
		w, h = m.windowSize()
		return max(w-2-2*windowPad, 1), max(h-2, 1) // сверху и снизу — только рамка
	}
	if m.height > 0 {
		h = m.height - 2
		if m.err != "" {
			h--
		}
		h = max(h, 1)
	}
	return m.width, h
}

// windowView — окно целиком: рамка, вкладки в верхней линии, подсказки
// (или ошибка помощника) в нижней, тело по центру.
func (m model) windowView() string {
	st := m.st
	w, h := m.windowSize()
	iw, ih := w-2, max(h-2, 0)

	// Место тела — общее для обеих вкладок (layout.cols, rows): столбик
	// при переключении не прыгает, миниатюра — посередине этого места.
	body := m.bodyLines()
	padX := max((iw-m.lay.cols)/2, windowPad)
	padY := max((ih-m.lay.rows)/2, 0) // без воздуха сверху и снизу (решение автора 2026-12-10)

	// Черты между блоками сводки доходят до правой рамки и стыкуются с
	// ней (┤, решение автора): справа нет обрыва в пустоте.
	rule := strings.Repeat("─", m.lay.ruleW)
	rows := make([]string, ih)
	for i, l := range body {
		if r := padY + i; r < ih {
			row := strings.Repeat(" ", padX) + l
			if rule != "" && strings.HasSuffix(ansi.Strip(l), rule) {
				row += st.FrameLine(max(iw-lipgloss.Width(row), 0))
			}
			row = ansi.Truncate(row, iw, "") // окно ещё не подогнано
			rows[r] = row
		}
	}

	tabs := st.Tabs([]theme.Tab{
		{Key: theme.Superscript(1), Name: "system"},
		{Key: theme.Superscript(2), Name: "hardware"},
	}, m.tab, iw)
	label := ""
	if e := m.errLine(); e != "" {
		label = " " + ansi.Truncate(e, max(iw-2, 0), "…") + " "
	} else if hint, _ := m.hintBar(); lipgloss.Width(hint)+2 <= iw {
		label = " " + st.Hint.Render(hint) + " "
	}
	return st.Panel(w, tabs, rows, st.FrameLabel(iw, label))
}

// openArgv — команда окна: kitty с app_id AppID и стартовым размером, в
// нём self --window. Свой app_id — чтобы sway ставил окно в центр, а
// лаунчер узнавал его среди других окон kitty.
// extra — остальные аргументы окна (-md).
func openArgv(kitty, self string, extra ...string) []string {
	return append([]string{kitty, "--class", AppID,
		"-o", "remember_window_size=no",
		"-o", fmt.Sprintf("initial_window_width=%dc", WindowCols),
		"-o", fmt.Sprintf("initial_window_height=%dc", WindowRows),
		self, "--window"}, extra...)
}

// openWindow — новое окно superfetch: процесс заменяет себя на kitty
// (exec), поэтому окно живёт в том же юните systemd, в котором лаунчер
// запустил superfetch --open. Возвращается только с ошибкой.
func openWindow(extra ...string) error {
	kitty, err := exec.LookPath("kitty")
	if err != nil {
		return fmt.Errorf("no kitty")
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	return syscall.Exec(kitty, openArgv(kitty, self, extra...), os.Environ())
}

// fitSize — размер окна под тело: рамка и отступы windowPad по бокам,
// сверху и снизу — только рамка. Не уже подсказок и вкладок.
func (m model) fitSize() (cols, rows int) {
	l := m.layoutFor(0, 0)
	minW := lipgloss.Width(theme.HintLine(keyHints)) + 6
	return max(l.cols+2*windowPad, minW) + 2, l.rows + 2
}

// fit — подгонка окна: какой размер нужен (в знаках) и как с ним дела.
type fit struct {
	cols, rows int
	asked      bool // sway попросили, ответа ещё нет
	done       bool // окно подогнано или не поддалось: сводка — под то, что есть
}

// fitMsg — подгонка под cols×rows кончилась; w×h — каким окно стало (0 —
// неизвестно).
type fitMsg struct{ cols, rows, w, h int }

// refit просит подогнать окно, если сводке нужен другой размер: строк стало
// больше или меньше, самая длинная стала длиннее. Короче — окно остаётся:
// значения меняются каждую секунду, и оно бы дёргалось. Размер, который
// человек задал сам, держится до такой же перемены.
func (m model) refit() (model, tea.Cmd) {
	if !m.window || m.width <= 0 || m.height <= 0 {
		return m, nil
	}
	cols, rows := m.fitSize()
	if rows == m.fit.rows {
		cols = max(cols, m.fit.cols)
	}
	if cols != m.fit.cols || rows != m.fit.rows {
		m.fit.cols, m.fit.rows, m.fit.done = cols, rows, false
		m = m.relayout()
	}
	if m.fit.done || m.fit.asked {
		return m, nil
	}
	m.fit.asked = true
	return m, func() tea.Msg {
		w, h := fitWindow(cols, rows)
		return fitMsg{cols, rows, w, h}
	}
}

// fitted — подгонка кончилась. Пока она шла, нужный размер мог смениться —
// тогда refit попросит снова.
func (m model) fitted(msg fitMsg) model {
	m.fit.asked, m.stale = false, true
	m.fit.done = msg.cols == m.fit.cols && msg.rows == m.fit.rows
	if msg.w > 0 && msg.h > 0 {
		m.width, m.height = msg.w, msg.h
	}
	return m
}

const (
	fitStep  = 10 * time.Millisecond  // как часто смотреть, что с окном
	fitShow  = time.Second            // сколько ждать, пока окно появится у sway
	fitApply = 300 * time.Millisecond // и пока оно примет новый размер
	fitTries = 3
)

// termSize — размер терминала в знаках сейчас; 0, 0 — неизвестен.
func termSize() (int, int) {
	ws, err := unix.IoctlGetWinsize(int(os.Stdout.Fd()), unix.TIOCGWINSZ)
	if err != nil {
		return 0, 0
	}
	return int(ws.Col), int(ws.Row)
}

// fitWindow — окно по размеру cols×rows знаков и снова в центр; отдаёт,
// каким оно стало. Размер знака — точный, дробный, как в clock: область
// программы в окне (без рамок sway), делённая на нынешнее число знаков. Не
// sway, окна не нашлось или оно не плавающее — окно остаётся как есть.
// Переменная — чтобы тесты не трогали окна.
var fitWindow = func(cols, rows int) (int, int) {
	sock := swaySocket()
	if sock == "" {
		return termSize()
	}
	// Окно — терминал, сводка работает в нём. Только что открытого у sway
	// может ещё не быть.
	w, floating, ok := ownWindow(sock, os.Getppid())
	for end := time.Now().Add(fitShow); !ok && time.Now().Before(end); w, floating, ok = ownWindow(sock, os.Getppid()) {
		time.Sleep(fitStep)
	}
	for try := 0; ok && floating && try < fitTries; try++ {
		curC, curR := termSize()
		if curC <= 0 || curR <= 0 || w.Window.Width <= 0 || w.Window.Height <= 0 || curC == cols && curR == rows {
			break
		}
		cw := float64(w.Window.Width) / float64(curC)
		ch := float64(w.Window.Height) / float64(curR)
		// Рамки sway и заголовок, если он есть: в rect его нет, а размер
		// sway задаёт вместе с ним.
		decoW := max(w.Rect.Width-w.Window.Width, 0)
		decoH := max(w.Rect.Height-w.Window.Height, 0) + w.Deco.Height
		width := int(math.Round(float64(cols)*cw)) + decoW
		height := int(math.Round(float64(rows)*ch)) + decoH
		swayAsk(sock, ipcCommand, fmt.Sprintf("[con_id=%d] resize set width %d px height %d px, move position center", w.ID, width, height))
		for end := time.Now().Add(fitApply); time.Now().Before(end); time.Sleep(fitStep) {
			if c, r := termSize(); c == cols && r == rows {
				return c, r
			}
		}
		w, floating, ok = ownWindow(sock, os.Getppid())
	}
	return termSize()
}

// swayNode — узел дерева окон sway (get_tree), только нужное.
type swayNode struct {
	ID       int64      `json:"id"`
	Type     string     `json:"type"`
	PID      int        `json:"pid"`
	Rect     swayRect   `json:"rect"`
	Window   swayRect   `json:"window_rect"` // сама программа, без рамок окна
	Deco     swayRect   `json:"deco_rect"`   // заголовок
	Nodes    []swayNode `json:"nodes"`
	Floating []swayNode `json:"floating_nodes"`
}

type swayRect struct {
	Width  int `json:"width"`
	Height int `json:"height"`
}

// ownWindow — окно процесса pid в дереве sway и плавающее ли оно.
func ownWindow(sock string, pid int) (w swayNode, floating, ok bool) {
	out, err := swayAsk(sock, ipcTree, "")
	var tree swayNode
	if err != nil || json.Unmarshal(out, &tree) != nil || pid <= 0 {
		return swayNode{}, false, false
	}
	var walk func(n swayNode, float bool) bool
	walk = func(n swayNode, float bool) bool {
		if n.PID == pid && (n.Type == "con" || n.Type == "floating_con") {
			w, floating, ok = n, float, true
			return true
		}
		return slices.ContainsFunc(n.Nodes, func(c swayNode) bool { return walk(c, float) }) ||
			slices.ContainsFunc(n.Floating, func(c swayNode) bool { return walk(c, true) })
	}
	walk(tree, false)
	return w, floating, ok
}

// swaySocket — сокет sway: SWAYSOCK, а без него — живой sway-ipc.<uid>.*
// в XDG_RUNTIME_DIR (как в clock). Нет — "".
func swaySocket() string {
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
