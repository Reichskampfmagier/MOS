package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/godbus/dbus/v5"

	"magicos/internal/theme"
)

func TestMain(m *testing.M) {
	// Настоящего кэша и помощника тесты не касаются.
	dir, err := os.MkdirTemp("", "superfetch-test")
	if err != nil {
		panic(err)
	}
	os.Setenv("HOME", dir)
	os.Setenv("XDG_CACHE_HOME", dir)
	askHelper = func() ([]byte, error) { return nil, errNoHelper }
	firstWait = 10 * time.Second                          // первые значения — все
	fitWindow = func(int, int) (int, int) { return 0, 0 } // и окон
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// TestModelView — модель должна показывать все строки, включая uptime.
// Сверху — строка вкладок, потом адресная строка «кто и где» (система
// и архитектура — в ней же, справа) и черта блока пар.
func TestModelView(t *testing.T) {
	m := newModel(MiniConfig{}, false)
	mm, _ := m.Update(tea.WindowSizeMsg{Width: 120})
	m = mm.(model)

	// Статические значения уже на месте. Средовые строки (wm, layout,
	// display) здесь не проверяются: они появляются только под композитором.
	v := m.View().Content
	lines := strings.Split(v, "\n")
	if !strings.Contains(lines[0], "superfetch") || !strings.Contains(lines[0], "system") || !strings.Contains(lines[0], "hardware") {
		t.Errorf("первая строка — не имя и вкладки: %q", lines[0])
	}
	if !strings.Contains(lines[1], "@") {
		t.Errorf("вторая строка — не адресная: %q", lines[1])
	}
	if !strings.Contains(lines[2], "─") {
		t.Errorf("третья строка — не черта: %q", lines[2])
	}
	// Блок пар: ядро и консоль — на месте; os: и arch: как отдельные
	// строки исчезли (они в адресной строке).
	for _, key := range []string{"kernel:", "shell:"} {
		if !strings.Contains(v, key) {
			t.Errorf("в первом кадре нет %q", key)
		}
	}
	for _, gone := range []string{"os:", "arch:"} {
		if strings.Contains(v, gone) {
			t.Errorf("в первом кадре есть %q — она должна быть в адресной строке", gone)
		}
	}

	// Тик → сбор динамических значений в фоне.
	mm, cmd := m.Update(tickMsg(time.Now()))
	m = mm.(model)
	if cmd == nil {
		t.Fatal("на тик должна быть команда сбора")
	}
	msg := cmd()
	dm, ok := msg.(dataMsg)
	if !ok {
		t.Fatalf("команда вернула %T, а не dataMsg", msg)
	}
	mm, _ = m.Update(dm)
	m = mm.(model)

	v = m.View().Content
	for _, key := range []string{"uptime:"} {
		if !strings.Contains(v, key) {
			t.Errorf("после тика нет %q", key)
		}
	}
	t.Logf("кадр:\n%s", strip(v))
}

// TestMiniFitsWindow — миниатюра всегда сжимается до следа маленькой
// платы на один сокет и до окна минус отступы от краёв (решение автора
// 2026-12-10): большая плата сжата примерно до её места, маленькая
// остаётся натуральной; в очень узком окне сжимается ещё, но всегда
// видна. Порог считается из самой модели, так тест не зависит ни от
// размера клетки терминала, ни от железа.
func TestMiniFitsWindow(t *testing.T) {
	const cw, ch = 9, 18 // настоящая клетка: под go test терминал её не сообщает

	// Маленькая плата на один сокет, места вдоволь: натуральная величина.
	smallCfg := MiniConfig{Sockets: 1, Slots: 4, Sticks: 2}
	pSmall, sSmall := miniGeomFor(smallCfg, 200, 200, cw, ch)
	if sSmall != 1 {
		t.Errorf("маленькая плата: ждали масштаб 1 (натуральная величина), получено %v", sSmall)
	}

	// Большая плата: сжата до следа маленькой.
	pBig, sBig := miniGeomFor(MiniConfig{Sockets: 4, Slots: 12, Sticks: 8}, 200, 200, cw, ch)
	if sBig >= 1 {
		t.Errorf("большая плата: ждали масштаб <1 (сжатие до следа маленькой), получено %v", sBig)
	}
	if pBig.boardCols > pSmall.boardCols {
		t.Errorf("большая плата: %d клеток — больше следа маленькой платы (%d)", pBig.boardCols, pSmall.boardCols)
	}

	// Тесное место: миниатюра с подписями в него помещается.
	full := MiniConfig{Sockets: 2, Slots: 8, Sticks: 4, GPUs: gpuSizes(2), Drives: []string{"nvme", "nvme", "hdd"}}
	if p, _ := miniGeomFor(full, 30, 200, cw, ch); p.cols > 30 || len(p.labels) == 0 {
		t.Errorf("место 30 клеток: миниатюра %d клеток, подписей %d", p.cols, len(p.labels))
	}

	// В модели: строки — заполнители и подписи, вместе ровно c клеток:
	// область ровная, не рваная.
	t.Setenv("KITTY_WINDOW_ID", "1")
	defer func(f func() (int, int)) { cellSize = f }(cellSize)
	cellSize = func() (int, int) { return cw, ch }
	big := newModel(full, true)
	mm, cmd := big.Update(tea.WindowSizeMsg{Width: 300, Height: 300})
	big = drain(mm.(model), cmd)
	lines, p := big.miniLines(), big.lay.mini
	c := p.cols
	if len(lines) == 0 {
		t.Error("в просторном окне миниатюры нет")
	}
	ph := string(rune('\U0010EEEE'))
	for i, s := range lines {
		n := strings.Count(s, ph)
		for _, l := range p.labels {
			if l.row == i {
				n += len(l.text)
			}
		}
		if n != c {
			t.Errorf("строка %d: %d клеток (заполнители и подписи), ждали %d", i, n, c)
		}
	}

	// Низкое место: подписи над платой и под ней строк не добавляют.
	for rows := 3; rows < 30; rows++ {
		if p, _ := miniGeomFor(full, 40, rows, cw, ch); p.rows > rows || p.rows <= 0 {
			t.Errorf("место %d строк: миниатюра %d", rows, p.rows)
		}
	}
}

// TestTabs — ←→ переключает вкладки: system — сводка, hardware —
// миниатюра и столбик железа. Верхняя строка одинакова на обеих.
func TestTabs(t *testing.T) {
	t.Setenv("KITTY_WINDOW_ID", "1")
	m := newModel(MiniConfig{Sockets: 2, Slots: 8, Sticks: 4}, true)
	mm, cmd := m.Update(tea.WindowSizeMsg{Width: 200})
	m = drain(mm.(model), cmd)

	// system: сводка на месте, железа нет. Проверяем kernel: — у железа
	// такого ключа нет (а «os:» есть внутри «bios:»).
	if v := m.View().Content; !strings.Contains(v, "kernel:") || strings.Contains(v, "dimm:") {
		t.Errorf("на вкладке system должна быть сводка и не должно быть dimm:")
	}

	// → hardware: сводки нет, миниатюра есть.
	mm, cmd = m.Update(tea.KeyPressMsg{Code: tea.KeyRight})
	m = drain(mm.(model), cmd)
	v := m.View().Content
	if strings.Contains(v, "kernel:") {
		t.Errorf("на вкладке hardware сводки быть не должно")
	}
	if !strings.Contains(v, string(rune('\U0010EEEE'))) {
		t.Errorf("на вкладке hardware должна быть миниатюра")
	}

	// → возвращается на system.
	mm, cmd = m.Update(tea.KeyPressMsg{Code: tea.KeyRight})
	m = drain(mm.(model), cmd)
	if v := m.View().Content; !strings.Contains(v, "kernel:") {
		t.Errorf("←→ должен возвращать на вкладку system")
	}
}

// TestHardwareColumn — столбик железа на том же отступе, что и строки
// сводки (решение автора): миниатюры нет (картинок терминала нет), отступ
// aw=0 — ключи обеих вкладок с колонки 2 (aw + два пробела).
func TestHardwareColumn(t *testing.T) {
	t.Setenv("KITTY_WINDOW_ID", "")
	t.Setenv("TERM", "xterm") // тесты внутри kitty: картинки выключены
	m := newModel(MiniConfig{}, false)
	mm, _ := m.Update(tea.WindowSizeMsg{Width: 200})
	m = mm.(model)

	// Тик → динамические строки, в том числе dimm: (она есть всегда:
	// нет кэша — строка «—»).
	mm, cmd := m.Update(tickMsg(time.Now()))
	msg := cmd()
	dm, ok := msg.(dataMsg)
	if !ok {
		t.Fatalf("команда вернула %T, а не dataMsg", msg)
	}
	mm, _ = m.Update(dm)
	m = mm.(model)

	// Отступ строк system: ключи столбика сводки.
	sysIndent := -1
	for _, line := range strings.Split(m.View().Content, "\n") {
		if i := strings.Index(ansi.Strip(line), "kernel:"); i >= 0 {
			sysIndent = i
			break
		}
	}
	if sysIndent < 0 {
		t.Fatal("на вкладке system нет строки kernel:")
	}

	// → hardware: dimm: — на том же отступе, что и сводка.
	mm, cmd = m.Update(tea.KeyPressMsg{Code: tea.KeyRight})
	m = drain(mm.(model), cmd)

	found := false
	for _, line := range strings.Split(m.View().Content, "\n") {
		if i := strings.Index(ansi.Strip(line), "dimm:"); i >= 0 {
			found = true
			if i != sysIndent {
				t.Errorf("dimm: с колонки %d, ждали отступ system=%d: %q", i, sysIndent, line)
			}
		}
	}
	if !found {
		t.Errorf("на вкладке hardware нет строки dimm:")
	}
}

// TestHardwareBlocks — черты между блоками вкладки hardware (решение
// автора): плата, cpu, gpu, память, диски. Юнит-проверка hwBlock и мягкая
// проверка кадра: если блоков с данными ≥ двух, в кадре есть черты между
// ними (столько же или больше — máquina разная).
func TestHardwareBlocks(t *testing.T) {
	for _, tc := range []struct {
		key  string
		want int
	}{
		{"board", 0}, {"bios", 0},
		{"cpu", 1}, {"cpu freq", 1}, {"cpu temp", 1},
		{"gpu", 2},
		{"memory", 3}, {"dimm", 3},
		{"drives", 4},
		{"", 0},
	} {
		if got := hwBlock(tc.key); got != tc.want {
			t.Errorf("hwBlock(%q) = %d, нужно %d", tc.key, got, tc.want)
		}
	}

	t.Setenv("KITTY_WINDOW_ID", "")
	t.Setenv("TERM", "xterm") // тесты внутри kitty: картинки выключены
	m := newModel(MiniConfig{}, false)
	mm, _ := m.Update(tea.WindowSizeMsg{Width: 200})
	m = mm.(model)
	mm, cmd := m.Update(tickMsg(time.Now()))
	m = drain(mm.(model), cmd)

	// Сколько блоков вкладки hardware имеет данные.
	blocks := map[int]bool{}
	for _, r := range m.rows {
		if r.tab == 1 && len(r.rows) > 0 {
			blocks[hwBlock(r.key)] = true
		}
	}
	n := 0
	for range blocks {
		n++
	}

	mm, cmd = m.Update(tea.KeyPressMsg{Code: tea.KeyRight})
	m = drain(mm.(model), cmd)
	rules := 0
	for _, line := range strings.Split(m.View().Content, "\n") {
		if plain := strings.TrimSpace(ansi.Strip(line)); plain != "" && strings.Trim(plain, "─") == "" {
			rules++
		}
	}
	if n >= 2 && rules < n-1 {
		t.Errorf("на вкладке hardware %d блоков с данными, но черт в кадре %d, нужно ≥ %d", n, rules, n-1)
	}
}

// TestTwinGPUs — две одинаковые видеокарты на рисунке — две (решение
// автора), а в тексте — «2x …». Встроенная среди них не считается.
func TestTwinGPUs(t *testing.T) {
	bridge := filepath.Join(t.TempDir(), "pci0000:00")
	card := func(path ...string) gpuCard {
		dir := filepath.Join(append([]string{bridge}, path...)...)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		return gpuCard{name: "GeForce RTX 4070 · nvidia", path: dir, pci: filepath.Base(dir)}
	}
	cards := []gpuCard{
		card("0000:00:02.0"),
		card("0000:00:01.0", "0000:01:00.0"),
		card("0000:00:03.0", "0000:02:00.0"),
	}
	got := discrete(cards)
	if len(got) != 2 || got[0].pci != "0000:01:00.0" || got[1].pci != "0000:02:00.0" {
		t.Errorf("дискретные: %v, нужно две карты за портами", got)
	}
	if rows := entries("gpu", []string{got[0].name, got[1].name}); len(rows) != 1 || rows[0].val != "2x "+cards[0].name {
		t.Errorf("текст: %v, нужно одну строку «2x …»", rows)
	}
}

// TestIntegratedGPU — миниатюра не рисует видеокарту, встроенную в
// процессор (решение автора): устройство прямо под host-мостом считается
// встроенным, за PCIe-портом — нет. Пути — как в sysfs: …/pci0000:00/
// 0000:00:02.0 (встроенная) против …/pci0000:00/0000:00:01.0/0000:01:00.0
// (дискретная).
func TestIntegratedGPU(t *testing.T) {
	dir := t.TempDir()
	bridge := filepath.Join(dir, "pci0000:00")

	// Встроена: прямо под host-мостом.
	igpu := filepath.Join(bridge, "0000:00:02.0")
	if err := os.MkdirAll(igpu, 0o755); err != nil {
		t.Fatal(err)
	}
	if !integrated(igpu) {
		t.Errorf("%q должна считаться встроенной", igpu)
	}

	// Дискретная: за PCIe-портом.
	dgpu := filepath.Join(bridge, "0000:00:01.0", "0000:01:00.0")
	if err := os.MkdirAll(dgpu, 0o755); err != nil {
		t.Fatal(err)
	}
	if integrated(dgpu) {
		t.Errorf("%q не должна считаться встроенной", dgpu)
	}

	// Путь не существует — не встроенная: лишняя карта в миниатюре лучше
	// пропавшая.
	if integrated(filepath.Join(dir, "nowhere")) {
		t.Errorf("несуществующий путь не должен считаться встроенным")
	}

	// AMD Ryzen: за внутренним мостом, но рядом — процессор безопасности.
	apu := filepath.Join(bridge, "0000:00:08.1", "0000:05:00.0")
	psp := filepath.Join(bridge, "0000:00:08.1", "0000:05:00.2")
	for dir, class := range map[string]string{apu: "0x030000", psp: "0x108000"} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		write(t, filepath.Join(dir, "class"), class+"\n")
		write(t, filepath.Join(dir, "vendor"), "0x1022\n")
	}
	if !integrated(apu) {
		t.Errorf("%q должна считаться встроенной", apu)
	}

	// На настоящей машине: классов по картам столько же, сколько
	// дискретных карт, и дискретных не больше, чем всех.
	classes := discreteGPUs()
	t.Logf("машина: всего карт %d, классы %v", len(gpus()), classes)
	if len(classes) > len(gpus()) {
		t.Errorf("классов %d больше, чем карт %d", len(classes), len(gpus()))
	}
}

// TestPciBus — домен при сравнении шин не учитывается: nvidia-smi пишет
// восемь цифр доменa («00000000:01:00.0»), sysfs — четыре («0000:01:00.0»).
func TestPciBus(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"00000000:01:00.0", "01:00.0"},
		{"0000:01:00.0", "01:00.0"},
		{"nodomain", "nodomain"},
	} {
		if got := pciBus(tc.in); got != tc.want {
			t.Errorf("pciBus(%q) = %q, нужно %q", tc.in, got, tc.want)
		}
	}
}

// drain проигрывает команды доставки: tea.RawMsg уходит обратно в модель —
// значит, картинки уже у терминала и заполнители в кадре настоящие.
func drain(m model, cmd tea.Cmd) model {
	for cmd != nil {
		msg := cmd()
		cmd = nil
		switch v := msg.(type) {
		case tea.BatchMsg:
			for _, c := range v {
				m = drain(m, c)
			}
		case tea.RawMsg, fitMsg:
			mm, c := m.Update(v)
			m, cmd = mm.(model), c
		}
	}
	return m
}

func strip(s string) string {
	var b strings.Builder
	for _, line := range strings.Split(s, "\n") {
		b.WriteString(strings.TrimSpace(line) + "\n")
	}
	return b.String()
}

// TestEntries — подписи строк значения: при нескольких значениях ключ
// получает номер (display1, display2); чужой текст не ломает строку.
func TestEntries(t *testing.T) {
	if got := entries("display", []string{"A"}); len(got) != 1 || got[0].key != "display" {
		t.Errorf("одно значение: %+v, ждали display", got)
	}
	got := entries("display", []string{"A", "B\nC"})
	if len(got) != 2 || got[0].key != "display1" || got[1].key != "display2" {
		t.Fatalf("два значения: %+v, ждали display1 и display2", got)
	}
	if got[1].val != "B?C" {
		t.Errorf("перевод строки остался: %q", got[1].val)
	}
	// Две одинаковые видеокарты — «2x», а не одна.
	if got := entries("gpu", []string{"GP102", "GP102"}); len(got) != 1 || got[0].val != "2x GP102" {
		t.Errorf("одинаковые: %+v", got)
	}
}

func write(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestCollapse — одинаковые значения схлопываются в одно с числом «Nx»,
// порядок первого появления сохраняется.
func TestCollapse(t *testing.T) {
	got := collapse([]string{"Samsung · 16 GiB", "Samsung · 16 GiB", "859B · 8 GiB"})
	want := []string{"2x Samsung · 16 GiB", "859B · 8 GiB"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("схлопывание дало %q, ждали %q", got, want)
	}

	// Одинаковые значения не рядом: считаем все вхождения.
	got = collapse([]string{"A", "B", "A"})
	want = []string{"2x A", "B"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("схлопывание дало %q, ждали %q", got, want)
	}

	// Разные значения и один элемент — без числа.
	got = collapse([]string{"A", "B"})
	if strings.Join(got, "|") != "A|B" {
		t.Errorf("разные значения изменились: %q", got)
	}
	if got = collapse([]string{"A"}); len(got) != 1 || got[0] != "A" {
		t.Errorf("один элемент изменился: %q", got)
	}
}

// TestDiskMeters — строки диска показывают шкалу занятого: 10 ячеек 🬋
// (GlyphMeter — полоса посередине высоты знака, kitty рисует её сама,
// поэтому она ровно по центру строки); текст «(79%)» в подписи больше нет —
// процент живёт в шкале.
func TestDiskMeters(t *testing.T) {
	m := newModel(MiniConfig{}, false)
	mm, _ := m.Update(tea.WindowSizeMsg{Width: 200})
	m = mm.(model)
	// Тик → сбор динамических значений (disk — среди них).
	mm, cmd := m.Update(tickMsg(time.Now()))
	m = mm.(model)
	if cmd == nil {
		t.Fatal("на тик должна быть команда сбора")
	}
	dm, ok := cmd().(dataMsg)
	if !ok {
		t.Fatalf("команда вернула %T, а не dataMsg", cmd())
	}
	mm, _ = m.Update(dm)
	m = mm.(model)
	v := m.View().Content
	found := false
	for _, line := range strings.Split(v, "\n") {
		plain := ansi.Strip(line)
		if !strings.Contains(plain, "disk(") {
			continue
		}
		found = true
		if n := strings.Count(plain, theme.GlyphMeter); n != 10 {
			t.Errorf("шкала диска: %d ячеек, нужно 10: %q", n, plain)
		}
		if strings.Contains(plain, "%") {
			t.Errorf("в строке диска остался процент — он теперь в шкале: %q", plain)
		}
	}
	if !found {
		t.Fatal("в кадре нет ни одной строки диска")
	}
}

// TestWifiValue — значение строки Wi-Fi по ответу iwd.
func TestWifiValue(t *testing.T) {
	v := dbus.MakeVariant
	adapter := func(on bool, model string) map[string]map[string]dbus.Variant {
		return map[string]map[string]dbus.Variant{iwdName + ".Adapter": {"Powered": v(on), "Model": v(model)}}
	}
	station := func(state, dev, adapter string) map[string]map[string]dbus.Variant {
		return map[string]map[string]dbus.Variant{
			iwdName + ".Station": {"State": v(state)},
			iwdName + ".Device":  {"Name": v(dev), "Adapter": v(dbus.ObjectPath(adapter))},
		}
	}
	service := map[string]map[string]dbus.Variant{iwdName + ".AgentManager": {}}
	for _, tc := range []struct {
		name string
		objs iwdObjects
		want string
	}{
		{"адаптера нет — нет и строки", iwdObjects{"/net/connman/iwd": service}, ""},
		{"выключен", iwdObjects{"/net/connman/iwd": service, "/0": adapter(false, "AX200")}, "off"},
		{"включён", iwdObjects{"/0": adapter(true, "AX200"), "/0/1": station("disconnected", "nowlan0", "/0")}, "idle"},
		{"подключён", iwdObjects{"/0": adapter(true, "AX200"), "/0/1": station("connected", "nowlan0", "/0")}, "connected nowlan0 AX200"},
		{"подключены два: всё от первого", iwdObjects{
			"/0": adapter(true, "AX200"), "/0/1": station("connected", "nowlan0", "/0"),
			"/1": adapter(true, "RT-BE50"), "/1/1": station("connected", "nowlan1", "/1"),
		}, "connected nowlan0 AX200"},
		{"подключён второй: и модель его", iwdObjects{
			"/0": adapter(true, "AX200"), "/0/1": station("disconnected", "nowlan0", "/0"),
			"/1": adapter(true, "RT-BE50"), "/1/1": station("connected", "nowlan1", "/1"),
		}, "connected nowlan1 RT-BE50"},
	} {
		for range 20 { // порядок обхода map случайный
			if got := strings.Join(wifiValue(tc.objs), "|"); got != tc.want {
				t.Errorf("%s: %q, нужно %q", tc.name, got, tc.want)
				break
			}
		}
	}
}

// TestEthNetFormat — «up <имя> <IPv4> <модель> …» или «down …». Тест терпим
// к машине: проводного интерфейса может не быть.
func TestEthNetFormat(t *testing.T) {
	v := ethNet()
	if len(v) == 0 {
		t.Skip("проводных интерфейсов нет")
	}
	word, rest, _ := strings.Cut(v[0], " ")
	if word != "up" && word != "down" {
		t.Errorf("неизвестное слово-состояние %q", word)
	}
	f := strings.Fields(rest)
	if len(f) == 0 {
		t.Fatalf("нет имён интерфейсов: %q", v[0])
	}
	if chip := netChip(f[0]); chip != "" && !strings.Contains(v[0], chip) {
		t.Errorf("в %q нет модели чипа %q", v[0], chip)
	}
}

// TestBattery — батарея узнаётся по типу, а не по имени; батарея мыши и
// блок питания — не в счёт.
func TestBattery(t *testing.T) {
	defer func(d string) { powerDir = d }(powerDir)
	powerDir = t.TempDir()
	for name, files := range map[string]map[string]string{
		"macsmc-battery":  {"type": "Battery", "capacity": "81", "status": "Charging"},
		"hidpp_battery_0": {"type": "Battery", "scope": "Device", "capacity": "50"},
		"AC":              {"type": "Mains", "online": "1"},
	} {
		for f, v := range files {
			write(t, filepath.Join(powerDir, name, f), v+"\n")
		}
	}
	if got := strings.Join(battery(), "|"); got != "81% · Charging" {
		t.Errorf("батареи: %q", got)
	}
}

// TestNetValue — значение строки сети: слово-состояние в начале превращается
// в глиф: connected/up — ● (подключено, носитель есть), off — × (осознанно
// выключено), остальное (idle, down и неизвестное) — ○ (неактивно).
func TestNetValue(t *testing.T) {
	m := newModel(MiniConfig{}, false)
	st := m.st
	for _, tc := range []struct{ val, glyph, rest string }{
		{"connected MyWiFi", theme.GlyphActive, "MyWiFi"},
		{"up enp3s0", theme.GlyphActive, "enp3s0"},
		{"off", theme.GlyphOff, ""},
		{"idle", theme.GlyphInactive, ""},
		{"down", theme.GlyphInactive, ""},
		{"", theme.GlyphInactive, ""},
	} {
		plain := ansi.Strip(strings.Join(netWords(st, tc.val), " "))
		if !strings.HasPrefix(plain, tc.glyph) {
			t.Errorf("netWords(%q) = %q, должно начинаться с %q", tc.val, plain, tc.glyph)
		}
		if tc.rest != "" && !strings.Contains(plain, tc.rest) {
			t.Errorf("netWords(%q) = %q, нет остатка %q", tc.val, plain, tc.rest)
		}
	}
}

// TestMeterLit — ячеек шкалы занятого при pct процентах: по одной за
// каждые 100/meterDiv процентов, начатая ячейка уже считается занятой
// (как cloudCells в map).
func TestMeterLit(t *testing.T) {
	for _, tc := range []struct{ pct, want int }{
		{0, 0}, {1, 1}, {9, 1}, {10, 1}, {11, 2},
		{64, 7}, {65, 7}, {79, 8}, {90, 9}, {100, 10},
	} {
		if got := meterLit(tc.pct); got != tc.want {
			t.Errorf("meterLit(%d) = %d, нужно %d", tc.pct, got, tc.want)
		}
	}
}

// TestDiskZone — состояние диска по занятому месту: пороги 75/90 —
// зелёный ниже 75 %, оранжевый от 75, красный от 90.
func TestDiskZone(t *testing.T) {
	for _, tc := range []struct {
		pct  int
		want theme.State
	}{
		{0, theme.Active}, {74, theme.Active},
		{75, theme.Paused}, {89, theme.Paused},
		{90, theme.Alert}, {100, theme.Alert},
	} {
		if got := diskZone(tc.pct); got != tc.want {
			t.Errorf("diskZone(%d) = %v, нужно %v", tc.pct, got, tc.want)
		}
	}
}

// TestFormatHz — частота монитора округляется до целых герц.
func TestFormatHz(t *testing.T) {
	for in, want := range map[int64]string{0: "", 60000: "60 Hz", 59950: "60 Hz", 179998: "180 Hz", 143856: "144 Hz", 100000: "100 Hz"} {
		if got := formatHz(in); got != want {
			t.Errorf("formatHz(%d) = %q, надо %q", in, got, want)
		}
	}
}
