package main

// dimm.go — планки памяти и сводка конфигурации: их читает помощник, а
// кэш хранит до перезагрузки.
//
// SMBIOS (dmidecode -t memory -t processor) без root не читается. Утилита
// запускает помощника /usr/lib/magicos/superfetch-helper через pkexec — без
// пароля: действие org.magicos.superfetch.memory разрешено в активной
// сессии (allow_active=yes, как у списка VPN в wifi). Помощник печатает
// сводку конфигурации первой строкой, ниже — планки. Ответ идёт прямо в
// модель, а его копия — в кэш ~/.cache/superfetch, с номером загрузки
// системы первой строкой: планки без выключения не меняются, поэтому
// помощник нужен один раз за загрузку. Данных нет — строка планок «—».

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"magicos/internal/safefile"
)

const (
	// helperPath — куда пакет ставит помощника (PKGBUILD).
	helperPath = "/usr/lib/magicos/superfetch-helper"

	// dash — неизвестное значение, как в wifi.
	dash = "—"

	// errFor — сколько секунд показывать ошибку помощника.
	errFor = 10 * time.Second

	// helperLimit — сколько ждать помощника вместе с проверкой polkit.
	helperLimit = 15 * time.Second

	// pkexecDenied — не разрешено: например, неактивная сессия (SSH).
	pkexecDenied = 127

	// Первые поля служебных строк; остальные строки — планки.
	bootKey    = "boot"    // номер загрузки, в которую записан кэш
	summaryKey = "summary" // сводка конфигурации: сокёты, слоты, планки
)

// errNoHelper — помощник не установлен (пакет старый).
var errNoHelper = errors.New("helper is not installed")

// askHelper — ответ помощника. Переменная — чтобы тесты не звали pkexec.
var askHelper = func() ([]byte, error) {
	if _, err := os.Stat(helperPath); err != nil {
		return nil, errNoHelper // помощника нет — запускать нечего
	}
	out, err := run(helperLimit, "pkexec", "--disable-internal-agent", helperPath)
	return out, helperErr(err)
}

// fetchDimm спрашивает помощника и запоминает ответ. Кэш не записался — не
// беда: ответ уже в модели, в следующий раз помощник спросится снова.
func fetchDimm() tea.Cmd {
	return func() tea.Msg {
		out, err := askHelper()
		if err != nil {
			return dimmMsg{err: err}
		}
		safefile.Write(cachePath(), append([]byte(bootKey+"\t"+bootID()+"\n"), out...), 0o644)
		return dimmMsg{inv: parseInventory(string(out))}
	}
}

// helperErr — коротко, почему не вышло (как в wifi).
func helperErr(err error) error {
	var ee *exec.ExitError
	if err == nil || !errors.As(err, &ee) {
		return err
	}
	switch code := ee.ExitCode(); code {
	case pkexecDenied:
		return errors.New("not allowed")
	case -1:
		return errors.New("helper does not answer") // убит по пределу времени
	default:
		return fmt.Errorf("helper failed (exit %d)", code)
	}
}

// cachePath — файл кэша: ~/.cache/superfetch (os.UserCacheDir).
func cachePath() string {
	dir, err := os.UserCacheDir()
	if err != nil {
		dir = ".cache" // домашнего каталога нет — деваться некуда
	}
	return filepath.Join(dir, "superfetch")
}

// bootID — номер этой загрузки системы.
func bootID() string { return strings.TrimSpace(readFile("/proc/sys/kernel/random/boot_id")) }

// inventory — что рассказал помощник: сокёты процессоров, гнёзда и планки
// памяти всего и строка каждой планки.
type inventory struct {
	boot                   string // загрузка, в которую записан кэш
	sockets, slots, sticks int
	rows                   []string
}

// readCache — сохранённый ответ помощника; нет файла — пусто.
func readCache() inventory { return parseInventory(readFile(cachePath())) }

// fresh — кэш записан в эту загрузку: помощник не нужен.
func (inv inventory) fresh() bool { return inv.boot != "" && inv.boot == bootID() }

func parseInventory(data string) inventory {
	var inv inventory
	for _, line := range strings.Split(data, "\n") {
		var parts []string
		for _, f := range strings.Split(line, "\t") {
			if f = strings.TrimSpace(f); f != "" {
				parts = append(parts, f)
			}
		}
		switch {
		case len(parts) == 0:
		case parts[0] == bootKey && len(parts) == 2:
			inv.boot = parts[1]
		case parts[0] == summaryKey && len(parts) >= 4:
			inv.sockets, _ = strconv.Atoi(parts[1])
			inv.slots, _ = strconv.Atoi(parts[2])
			inv.sticks, _ = strconv.Atoi(parts[3])
		case parts[0] == summaryKey:
		default:
			inv.rows = append(inv.rows, strings.Join(parts, " · "))
		}
	}
	return inv
}

// dimm — строки планок; их нет — «—» (строка видна всегда: исключение из
// правила «пусто — строки нет»).
func (inv inventory) dimm() []string {
	if len(inv.rows) == 0 {
		return []string{dash}
	}
	return inv.rows
}

// stickTypes — тип каждой планки, по порядку строк (dmidecode перечисляет
// гнёзда по порядку, сокет за сокетом). Тип — вся строка планки
// (производитель, объём, тип, частота): строки отличаются — разные типы;
// номер — по первому появлению, с нуля.
func (inv inventory) stickTypes() []int {
	seen := map[string]int{}
	var out []int
	for _, r := range inv.rows {
		if _, ok := seen[r]; !ok {
			seen[r] = len(seen)
		}
		out = append(out, seen[r])
	}
	return out
}

// setMemory — сокёты, гнёзда и планки миниатюры: в ней они «на сокет», как
// цифры флага -md, а остаток от деления — по одному первым сокетам. Сводки
// нет — дефолт 1-4-0: одна сокёт-зона, четыре гнёзда.
func (c *MiniConfig) setMemory(inv inventory) {
	c.RAM = inv.stickTypes()
	c.ExtraSlots, c.ExtraSticks = 0, 0
	if inv.sockets <= 0 && inv.slots <= 0 && inv.sticks <= 0 {
		c.Sockets, c.Slots, c.Sticks = 1, 4, 0
		return
	}
	c.Sockets = max(inv.sockets, 1)
	c.Slots, c.ExtraSlots = inv.slots/c.Sockets, inv.slots%c.Sockets
	c.Sticks, c.ExtraSticks = inv.sticks/c.Sockets, inv.sticks%c.Sockets
}
