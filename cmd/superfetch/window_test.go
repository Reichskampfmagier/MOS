package main

import (
	"image/color"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// TestWindowFits — окно ровно заполняет стартовый размер на обеих вкладках:
// столько строк и такой ширины, сколько знаков у окна; рамка по краям,
// вкладки — в верхней линии.
func TestWindowFits(t *testing.T) {
	t.Setenv("KITTY_WINDOW_ID", "1")
	defer func(f func() (int, int)) { cellSize = f }(cellSize)
	cellSize = func() (int, int) { return 9, 18 }
	m := newModel(MiniConfig{Sockets: 2, Slots: 8, Sticks: 4, GPUs: gpuSizes(1), Drives: []string{"nvme", "hdd"}}, true)
	m.window = true
	mm, cmd := m.Update(tea.WindowSizeMsg{Width: WindowCols, Height: WindowRows})
	m = drain(mm.(model), cmd)
	for _, key := range []string{"1", "2"} {
		mm, cmd = m.Update(tea.KeyPressMsg{Code: rune(key[0]), Text: key})
		m = drain(mm.(model), cmd)
		v := m.View()
		if !v.AltScreen {
			t.Errorf("вкладка %s: окно не во весь терминал (AltScreen)", key)
		}
		lines := strings.Split(v.Content, "\n")
		if len(lines) != WindowRows {
			t.Errorf("вкладка %s: %d строк, надо %d", key, len(lines), WindowRows)
		}
		for i, l := range lines {
			if w := ansi.StringWidth(l); w != WindowCols {
				t.Errorf("вкладка %s: строка %d шириной %d, надо %d: %q", key, i, w, WindowCols, ansi.Strip(l))
			}
		}
		top := ansi.Strip(lines[0])
		if !strings.HasPrefix(top, "┌") || !strings.Contains(top, "system") || !strings.Contains(top, "hardware") {
			t.Errorf("вкладка %s: верхняя линия без вкладок: %q", key, top)
		}
		if bot := ansi.Strip(lines[len(lines)-1]); !strings.HasPrefix(bot, "└") || !strings.Contains(bot, "quit") {
			t.Errorf("вкладка %s: нижняя линия без подсказок: %q", key, bot)
		}
		if want := int(key[0] - '1'); m.tab != want {
			t.Errorf("клавиша %s: вкладка %d, надо %d", key, m.tab, want)
		}
	}
}

// TestWindowOpen — лаунчер открывает окно через superfetch --open (имя
// программы в Exec — superfetch, а не kitty: иначе любое окно kitty
// считалось бы окном superfetch), а --open — kitty с app_id окна и
// стартовым размером, в котором работает --window.
func TestWindowOpen(t *testing.T) {
	b, err := os.ReadFile("../../dist/applications/" + AppID + ".desktop")
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`(?m)^Exec=superfetch --open$`).Match(b) {
		t.Errorf("%s.desktop: Exec не superfetch --open", AppID)
	}
	got := strings.Join(openArgv("/usr/bin/kitty", "/usr/bin/superfetch"), " ")
	want := "/usr/bin/kitty --class " + AppID + " -o remember_window_size=no -o initial_window_width=" +
		strconv.Itoa(WindowCols) + "c -o initial_window_height=" + strconv.Itoa(WindowRows) + "c /usr/bin/superfetch --window"
	if got != want {
		t.Errorf("openArgv:\n%s\nнадо\n%s", got, want)
	}
	// Миниатюра из -md доходит до окна.
	if got := strings.Join(openArgv("/usr/bin/kitty", "/usr/bin/superfetch", "-md=1-4-2"), " "); got != want+" -md=1-4-2" {
		t.Errorf("openArgv с -md: %s", got)
	}
}

// TestWindowFitSize — окно по размеру сводки (fitSize): тело целиком
// влезает, слева от него — ровно рамка и отступ windowPad, сверху и снизу
// — сразу рамка, без пустот; миниатюра не выше сводки.
func TestWindowFitSize(t *testing.T) {
	t.Setenv("KITTY_WINDOW_ID", "1")
	defer func(f func() (int, int)) { cellSize = f }(cellSize)
	cellSize = func() (int, int) { return 9, 18 }
	m := newModel(MiniConfig{Sockets: 1, Slots: 4, Sticks: 2, GPUs: gpuSizes(1), Drives: []string{"nvme"}}, true)
	m.window = true
	mm, cmd := m.Update(tea.WindowSizeMsg{Width: WindowCols, Height: WindowRows})
	m = drain(mm.(model), cmd)
	cols, rows := m.fitSize()
	full := m.layoutFor(0, 0)
	bw, bh := full.cols, full.rows
	mm, cmd = m.Update(tea.WindowSizeMsg{Width: cols, Height: rows})
	m = drain(mm.(model), cmd)
	if gotW, gotH := m.lay.cols, m.lay.rows; gotW != bw || gotH != bh {
		t.Errorf("по размеру окна тело стало %dx%d, было %dx%d", gotW, gotH, bw, bh)
	}
	view := func(tab int) []string {
		m.tab = tab
		lines := strings.Split(m.View().Content, "\n")
		if len(lines) != rows {
			t.Fatalf("вкладка %d: %d строк, надо %d", tab, len(lines), rows)
		}
		return lines
	}
	inner := func(l string) string { return strings.TrimSuffix(strings.TrimPrefix(ansi.Strip(l), "│"), "│") }

	// Вкладка system: серафим во всю высоту тела — первая непустая
	// строка начинается сразу после рамки и отступа.
	for _, l := range view(0)[1 : rows-1] {
		if in := inner(l); strings.TrimSpace(in) != "" {
			if lead := len(in) - len(strings.TrimLeft(in, " ")); lead != windowPad {
				t.Errorf("слева от тела %d пробелов, надо %d: %q", lead, windowPad, in)
			}
			break
		}
	}

	// Окно — по более высокой вкладке: на ней под верхней линией и над
	// нижней сразу тело, пустых строк нет.
	m.tab = 1
	tall := 0
	if len(full.text[1]) == bh {
		tall = 1
	}
	lines := view(tall)
	for _, i := range []int{1, rows - 2} {
		if strings.TrimSpace(inner(lines[i])) == "" {
			t.Errorf("вкладка %d: строка %d пустая — пустота у рамки", tall, i)
		}
	}
}

// TestWindowRefit — окно подгоняется сразу, как известен его размер, и
// снова, когда строк стало больше или значение перестало влезать; от прочих
// новых значений — нет. Пока подгонка идёт, сводка и картинки — в полный
// вид, а не сжаты под прежнее окно.
func TestWindowRefit(t *testing.T) {
	var asked [][2]int
	defer func(f func(int, int) (int, int)) { fitWindow = f }(fitWindow)
	fitWindow = func(c, r int) (int, int) { asked = append(asked, [2]int{c, r}); return c, r }
	m := sample(t, true)
	full := m.lay
	// send — сообщение; возвращает подгонку, если её попросили. Новые
	// значения — без Update: он ставит и тик на секунду.
	send := func(msg tea.Msg) (got fitMsg, ok bool) {
		var cmd tea.Cmd
		if d, data := msg.(dataMsg); data {
			m.apply(d.vals)
			m, cmd = m.relayout().refit()
		} else {
			var mm tea.Model
			mm, cmd = m.Update(msg)
			m = mm.(model)
		}
		n := len(asked)
		var run func(tea.Cmd)
		run = func(cmd tea.Cmd) {
			if cmd == nil {
				return
			}
			switch v := cmd().(type) {
			case tea.BatchMsg:
				for _, c := range v {
					run(c)
				}
			case fitMsg:
				got = v
			}
		}
		run(cmd)
		return got, len(asked) > n
	}
	find := func(key string) int {
		return slices.IndexFunc(m.rows, func(r row) bool { return r.key == key })
	}
	same := func(when string) {
		t.Helper()
		if m.lay.aw != full.aw || m.lay.artRows != full.artRows || m.lay.mini.cols != full.mini.cols || m.lay.mini.cols == 0 {
			t.Errorf("%s: картинки %dx%d и %dx%d, надо %dx%d и %dx%d", when, m.lay.aw, m.lay.artRows, m.lay.mini.cols, m.lay.mini.rows, full.aw, full.artRows, full.mini.cols, full.mini.rows)
		}
	}

	fit, ok := send(tea.WindowSizeMsg{Width: 60, Height: 10})
	if !ok {
		t.Fatal("размер известен, а окно не подгоняется")
	}
	same("до подгонки")
	for i, l := range strings.Split(m.View().Content, "\n") {
		if w := ansi.StringWidth(l); w != 60 || i >= 10 {
			t.Fatalf("до подгонки строка %d шириной %d", i, w)
		}
	}
	if _, ok := send(tea.BackgroundColorMsg{Color: color.Black}); ok {
		t.Error("вторая просьба, пока идёт первая")
	}
	send(fit)
	if m.width != fit.cols || m.height != fit.rows || !m.fit.done {
		t.Fatalf("после подгонки окно %dx%d, надо %dx%d", m.width, m.height, fit.cols, fit.rows)
	}
	same("после подгонки")

	up := find("uptime")
	if _, ok := send(dataMsg{vals: map[int][]entry{up: {{"uptime", "3h 13m", noMeter}}}}); ok {
		t.Error("окно подгоняется от нового значения")
	}
	pk := find("packages")
	if _, ok := send(dataMsg{vals: map[int][]entry{pk: {{"packages", "1 installed", noMeter}}}}); ok {
		t.Error("окно сжимается от короткого значения")
	}
	fit, ok = send(dataMsg{vals: map[int][]entry{pk: {{"packages", "812 installed · sync 23h ago, more", noMeter}}}})
	if !ok || fit.cols <= m.width {
		t.Errorf("значение не влезает, а окно не растёт: %v %+v", ok, fit)
	}
	same("значение длиннее")
	send(fit)

	disk := find("disk")
	more := append(slices.Clone(m.rows[disk].rows), entry{"disk(/mnt)", "1G / 9G", 11})
	fit, ok = send(dataMsg{vals: map[int][]entry{disk: more}})
	if !ok || fit.rows != m.height+1 {
		t.Errorf("новая строка диска: %v %+v, было строк %d", ok, fit, m.height)
	}
	send(fit)

	// Человек задал размер сам — окно его держит.
	if _, ok := send(tea.WindowSizeMsg{Width: 90, Height: 20}); ok || m.lay.w == 0 {
		t.Error("окно спорит с размером, который задал человек")
	}
}
