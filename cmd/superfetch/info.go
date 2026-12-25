package main

// info.go — откуда берётся каждая строка сводки. Всё читается из системы:
// /proc, /sys, D-Bus, sway и штатные утилиты (lsblk, nvidia-smi). Своего
// состояния нет; на диск пишется только кэш: планки памяти (dimm.go) и
// потребление видеокарт (gpuWatts). Собирает значения в фоне sources.go.
//
// Коллектор возвращает список значений: обычно одно, но у того, чего
// несколько (диски, мониторы, сетевые интерфейсы), — по одному на строку.
// Пустое значение строку отсекает: нет данных — нет строки.

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
	"golang.org/x/sys/unix"

	"magicos/internal/safefile"
)

// collector — один ключ сводки и способ получить его значение. every —
// раз во сколько сборов (секунд) обновлять; 0 — значение не меняется за
// время сеанса (дистрибутив, ядро, плата) и собирается один раз.
// tab — вкладка: 0 — system (столбик сводки), 1 — hardware (столбик
// конфигурации пк справа от миниатюры).
type collector struct {
	key   string
	every int
	tab   int
	fn    func() []string
	// rows — вместо fn, если у строк свои подписи и шкала: у диска
	// подпись — точка монтирования (disk(/), disk(/home)).
	rows func() []entry
}

// collectors — порядок строк сводки. who — «кто и где» для адресной
// строки. Железо (tab: 1) — вкладка hardware: столбик справа от миниатюры;
// порядок строк столбика — как в старом правом столбике конфигурации.
// Планки (dimm) — без коллектора: их приносит помощник (dimm.go).
func collectors() []collector {
	return []collector{
		{key: "who", fn: func() []string { return []string{whoami()} }},
		{key: "os", fn: distro},
		{key: "kernel", fn: kernel},
		{key: "arch", fn: arch},
		{key: "uptime", every: 1, fn: uptime},
		{key: "shell", fn: shell},
		{key: "terminal", fn: terminal},
		{key: "wm", fn: wm},
		{key: "layout", every: 1, fn: keyboardLayout},
		{key: "packages", every: 60, fn: packages},
		{key: "disk", every: 5, rows: disks},
		{key: "wifi", every: 2, fn: wifiNet},
		{key: "ethernet", every: 2, fn: ethNet},
		{key: "display", every: 5, fn: display},
		{key: "battery", every: 5, fn: battery},
		{key: "timezone", fn: tzValue},
		// Железо — вкладка hardware.
		{key: "board", tab: 1, fn: board},
		{key: "bios", tab: 1, fn: bios},
		{key: "cpu", tab: 1, fn: cpuModel},
		{key: "cpu freq", every: 1, tab: 1, fn: cpuFreq},
		{key: "cpu temp", every: 1, tab: 1, fn: cpuTemp},
		{key: "gpu", tab: 1, fn: gpus},
		{key: "memory", every: 1, tab: 1, fn: memory},
		{key: "dimm", tab: 1},
		{key: "drives", tab: 1, fn: drives},
	}
}

// ── Система ──────────────────────────────────────────────────────────────

// userName — кто за машиной: имя из базы пользователей системы, не из
// переменной окружения: оно есть в любом сеансе.
func userName() []string {
	me, err := user.Current()
	if err != nil || me.Username == "" {
		return nil
	}
	return []string{me.Username}
}

// machineName — как компьютер зовётся в сети.
func machineName() []string {
	host, err := os.Hostname()
	if err != nil || host == "" {
		return nil
	}
	return []string{host}
}

// whoami — «pzgr@MWM-2»: кто за машиной и как она зовётся. Это адресная
// строка сводки (решение автора: вместо строк user и machine). Нет имени — только
// хост, нет хоста — только имя.
func whoami() string {
	var u, h string
	if v := userName(); len(v) > 0 {
		u = v[0]
	}
	if v := machineName(); len(v) > 0 {
		h = v[0]
	}
	switch {
	case u != "" && h != "":
		return u + "@" + h
	case u != "":
		return u
	default:
		return h
	}
}

func distro() []string {
	data, err := os.ReadFile("/etc/os-release")
	if err != nil {
		return nil
	}
	for _, line := range strings.Split(string(data), "\n") {
		if v, ok := strings.CutPrefix(line, "PRETTY_NAME="); ok {
			return []string{strings.Trim(strings.TrimSpace(v), `"`)}
		}
	}
	return nil
}

func kernel() []string {
	var u unix.Utsname
	if err := unix.Uname(&u); err != nil {
		return nil
	}
	return []string{unameStr(u.Release[:])}
}

func arch() []string {
	var u unix.Utsname
	if err := unix.Uname(&u); err != nil {
		return nil
	}
	return []string{unameStr(u.Machine[:])}
}

// unameStr — строка из поля unix.Utsname ([65]byte, нуль-терминированное).
func unameStr(a []byte) string {
	for i, c := range a {
		if c == 0 {
			return string(a[:i])
		}
	}
	return string(a)
}

func uptime() []string {
	data, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return nil
	}
	f := strings.Fields(string(data))
	if len(f) == 0 {
		return nil
	}
	secs, err := strconv.ParseFloat(f[0], 64)
	if err != nil {
		return nil
	}
	return []string{formatUptime(time.Duration(secs * float64(time.Second)))}
}

// formatUptime — «3d 4h», «4h 12m», «12m», «45s».
func formatUptime(d time.Duration) string {
	s := int64(d / time.Second) // вниз, не вверх: 59s — ещё не минута
	switch {
	case s >= 86400:
		return fmt.Sprintf("%dd %dh", s/86400, (s%86400)/3600)
	case s >= 3600:
		return fmt.Sprintf("%dh %dm", s/3600, (s%3600)/60)
	case s >= 60:
		return fmt.Sprintf("%dm", s/60)
	default:
		return fmt.Sprintf("%ds", s)
	}
}

func shell() []string {
	sh := os.Getenv("SHELL")
	if sh == "" {
		return nil
	}
	name := filepath.Base(sh)
	out, err := run(cmdLimit, sh, "--version")
	if err != nil {
		return []string{name}
	}
	if v := versionOf(firstLine(string(out))); v != "" {
		return []string{name + " " + v}
	}
	return []string{name}
}

// firstLine — первая непустая строка вывода.
func firstLine(s string) string {
	for _, line := range strings.Split(s, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			return line
		}
	}
	return ""
}

var versionRe = regexp.MustCompile(`\d+\.[\d.]+`)

// versionOf — номер версии из первой строки «--version»: у bash она
// начинается с «GNU bash, version 5.2.37…», у zsh — «zsh 5.9 …».
func versionOf(s string) string {
	if m := versionRe.FindString(s); m != "" {
		return m
	}
	return ""
}

func terminal() []string {
	if os.Getenv("KITTY_WINDOW_ID") != "" || os.Getenv("KITTY_PID") != "" {
		return []string{"kitty"}
	}
	if t := os.Getenv("TERM_PROGRAM"); t != "" {
		return []string{t}
	}
	if t := os.Getenv("TERM"); t != "" {
		return []string{t}
	}
	return nil
}

func wm() []string {
	if os.Getenv("SWAYSOCK") != "" {
		return []string{"sway"}
	}
	return nil
}

// keyboardLayout — активная раскладка клавиатуры: её называет композитор.
func keyboardLayout() []string {
	out, err := swayAsk(os.Getenv("SWAYSOCK"), ipcInputs, "")
	if err != nil {
		return nil
	}
	var inputs []struct {
		Type string `json:"type"`
		XKB  string `json:"xkb_active_layout_name"`
	}
	if err := json.Unmarshal(out, &inputs); err != nil {
		return nil
	}
	for _, in := range inputs {
		if in.Type == "keyboard" && in.XKB != "" {
			return []string{in.XKB}
		}
	}
	return nil
}

// tzValue — часовой пояс: имя зоны и сдвиг от UTC («Europe/Moscow · UTC+3»).
// Имя — из /etc/localtime (timezone), сдвиг — сейчас, с учётом DST.
func tzValue() []string {
	z := timezone()
	if z == "" {
		return nil
	}
	_, off := time.Now().Zone()
	return []string{z + " · " + tzOffset(off)}
}

// tzOffset — сдвиг от UTC: «UTC+3», «UTC-3», «UTC+5:30» (как в clock).
func tzOffset(sec int) string {
	sign := "+"
	if sec < 0 {
		sign, sec = "-", -sec
	}
	s := fmt.Sprintf("UTC%s%d", sign, sec/3600)
	if m := sec % 3600 / 60; m != 0 {
		s += fmt.Sprintf(":%02d", m)
	}
	return s
}

// timezone — имя зоны из /etc/localtime (ссылка на zoneinfo), иначе —
// короткое имя, которое даёт сама Go.
func timezone() string {
	if target, err := os.Readlink("/etc/localtime"); err == nil {
		if _, z, ok := strings.Cut(target, "zoneinfo/"); ok {
			return z
		}
	}
	return time.Local.String()
}

func packages() []string {
	var parts []string
	if ents, err := os.ReadDir("/var/lib/pacman/local"); err == nil {
		n := 0
		for _, e := range ents {
			if e.IsDir() {
				n++
			}
		}
		parts = append(parts, fmt.Sprintf("%d installed", n))
	}
	if t, ok := lastSync(); ok {
		parts = append(parts, "sync "+ago(t))
	}
	return join(parts)
}

// lastSync — время последнего обновления баз pacman (самый свежий файл
// в /var/lib/pacman/sync).
func lastSync() (time.Time, bool) {
	ents, err := os.ReadDir("/var/lib/pacman/sync")
	if err != nil {
		return time.Time{}, false
	}
	var latest time.Time
	found := false
	for _, e := range ents {
		if fi, err := e.Info(); err == nil && (!found || fi.ModTime().After(latest)) {
			latest, found = fi.ModTime(), true
		}
	}
	return latest, found
}

// ago — «3d ago», «5h ago», «2m ago», «now».
func ago(t time.Time) string {
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	}
}

// humanSize — размер в коротком виде: 732M, 1.8T.
func humanSize(b uint64) string {
	const units = "BKMGTPE"
	v := float64(b)
	i := 0
	for v >= 1024 && i < len(units)-1 {
		v /= 1024
		i++
	}
	switch {
	case i == 0:
		return fmt.Sprintf("%dB", b)
	case v < 10:
		return fmt.Sprintf("%.1f%c", v, units[i])
	default:
		return fmt.Sprintf("%.0f%c", v, units[i])
	}
}

// memory — занято ОЗУ: всего и свободно (MemTotal, MemAvailable).
func memory() []string {
	total, ok := meminfoKB("MemTotal")
	if !ok || total == 0 {
		return nil
	}
	avail, _ := meminfoKB("MemAvailable")
	used := total - avail
	pct := used * 100 / total
	return []string{fmt.Sprintf("%s / %s · %d%%", humanSize(used*1024), humanSize(total*1024), pct)}
}

// meminfoKB — значение строки MemTotal/MemAvailable из /proc/meminfo в КиБ.
func meminfoKB(key string) (uint64, bool) {
	for _, line := range strings.Split(readFile("/proc/meminfo"), "\n") {
		if v, ok := strings.CutPrefix(line, key+":"); ok {
			f := strings.Fields(v)
			if len(f) > 0 {
				if n, err := strconv.ParseUint(f[0], 10, 64); err == nil {
					return n, true
				}
			}
		}
	}
	return 0, false
}

const iwdName = "net.connman.iwd"

// ipv4Of — первый глобальный IPv4 интерфейса (не loopback). Нет
// интерфейса или адреса — пустая строка.
func ipv4Of(ifname string) string {
	iface, err := net.InterfaceByName(ifname)
	if err != nil {
		return ""
	}
	addrs, err := iface.Addrs()
	if err != nil {
		return ""
	}
	for _, a := range addrs {
		if ip, ok := a.(*net.IPNet); ok && !ip.IP.IsLoopback() && ip.IP.To4() != nil {
			return ip.IP.String()
		}
	}
	return ""
}

// wifiNet — состояние Wi-Fi через iwd (системная шина, как в
// internal/wifi). iwd не работает или не отвечает — nil, строки нет.
func wifiNet() []string {
	ctx, cancel := context.WithTimeout(context.Background(), cmdLimit)
	defer cancel() // закрывает и соединение
	conn, err := dbus.ConnectSystemBus(dbus.WithContext(ctx))
	if err != nil {
		return nil
	}
	defer conn.Close()
	var has bool
	if err := conn.BusObject().CallWithContext(ctx, "org.freedesktop.DBus.NameHasOwner", 0, iwdName).Store(&has); err != nil || !has {
		return nil
	}
	var objs iwdObjects
	if err := conn.Object(iwdName, "/").CallWithContext(ctx, "org.freedesktop.DBus.ObjectManager.GetManagedObjects", dbus.FlagNoAutoStart).Store(&objs); err != nil {
		return nil
	}
	return wifiValue(objs)
}

// iwdObjects — ответ GetManagedObjects: путь → интерфейс → свойства.
type iwdObjects map[dbus.ObjectPath]map[string]map[string]dbus.Variant

// wifiValue — значение строки Wi-Fi: «connected <интерфейс> <IPv4>
// <модель>» — есть подключение, «idle» — адаптер включён, но сети нет,
// «off» — все адаптеры выключены. Адаптеров нет — nil: выключать нечего, а
// служебные объекты iwd отдаёт и тогда. Модель рисует глиф по
// слову-состоянию (netValue).
//
// Интерфейс, адрес и модель — от одного адаптера. Подключены два — первый
// по порядку путей iwd, всегда один и тот же. Имя сети (SSID) в значение не
// попадает — решение автора.
func wifiValue(objs iwdObjects) []string {
	str := func(p map[string]dbus.Variant, key string) string {
		s, _ := p[key].Value().(string)
		return s
	}
	adapters, powered := 0, false
	for _, path := range slices.Sorted(maps.Keys(objs)) {
		props := objs[path]
		if a, ok := props[iwdName+".Adapter"]; ok {
			adapters++
			on, _ := a["Powered"].Value().(bool)
			powered = powered || on
		}
		// Подключена ли станция — по Station.State, как в internal/wifi:
		// Network.Connected может врать.
		if s := str(props[iwdName+".Station"], "State"); s != "connected" && s != "roaming" {
			continue
		}
		parts := []string{"connected"}
		dev := props[iwdName+".Device"]
		name := str(dev, "Name")
		adapter, _ := dev["Adapter"].Value().(dbus.ObjectPath)
		for _, v := range []string{name, ipv4Of(name), str(objs[adapter][iwdName+".Adapter"], "Model")} {
			if v != "" {
				parts = append(parts, v)
			}
		}
		return []string{strings.Join(parts, " ")}
	}
	switch {
	case powered:
		return []string{"idle"}
	case adapters > 0:
		return []string{"off"}
	}
	return nil
}

// ── Железо ───────────────────────────────────────────────────────────────
// Функции этого раздела — вкладка hardware: столбик конфигурации пк
// справа от миниатюры (tab: 1 в collectors()). Данные же миниатюры
// (видеокарты, накопители, планки) читаются теми же функциями.

func board() []string {
	var parts []string
	for _, f := range []string{"sys_vendor", "board_name", "board_version"} {
		if v := dmi(f); v != "" {
			parts = append(parts, v)
		}
	}
	return join(parts)
}

func bios() []string {
	var parts []string
	for _, f := range []string{"bios_vendor", "bios_version", "bios_date"} {
		if v := dmi(f); v != "" {
			parts = append(parts, v)
		}
	}
	return join(parts)
}

// dmi — одно поле /sys/class/dmi/id. Часть полей читается только с root:
// ошибка — пустое значение, строка просто отсеется.
func dmi(file string) string {
	data, err := os.ReadFile("/sys/class/dmi/id/" + file)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

// join — значения в одну строку через « · » (одна строка на ключ).
func join(parts []string) []string {
	if len(parts) == 0 {
		return nil
	}
	return []string{strings.Join(parts, " · ")}
}

func cpuModel() []string {
	model := ""
	// model name — первая строка такого вида в /proc/cpuinfo.
	if data, err := os.ReadFile("/proc/cpuinfo"); err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			if v, ok := strings.CutPrefix(line, "model name"); ok {
				model = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(v), ":"))
				break
			}
		}
	}
	threads := cpuCount("/sys/devices/system/cpu/cpu[0-9]*")
	cores := physicalCores()
	var parts []string
	if model != "" {
		parts = append(parts, model)
	}
	if cores > 0 {
		parts = append(parts, fmt.Sprintf("%d cores", cores))
	}
	if threads > 0 {
		parts = append(parts, fmt.Sprintf("%d threads", threads))
	}
	return join(parts)
}

// readFile — содержимое файла или "".
func readFile(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return string(data)
}

// cpuCount — сколько процессоров насчитала система.
func cpuCount(glob string) int {
	dirs, err := filepath.Glob(glob)
	if err != nil {
		return 0
	}
	return len(dirs)
}

// physicalCores — уникальные пары (physical_package_id, core_id): столько
// физических ядер. У гибридных CPU (P+E) core_id у E-ядер свои — пара всё
// равно различает ядра. Топологии нет — 0 (строка отсеется).
func physicalCores() int {
	type pair struct{ pkg, core string }
	seen := map[pair]bool{}
	dirs, err := filepath.Glob("/sys/devices/system/cpu/cpu[0-9]*/topology")
	if err != nil {
		return 0
	}
	for _, d := range dirs {
		pkg := strings.TrimSpace(readFile(d + "/physical_package_id"))
		core := strings.TrimSpace(readFile(d + "/core_id"))
		if pkg == "" && core == "" {
			continue
		}
		seen[pair{pkg, core}] = true
	}
	return len(seen)
}

func cpuFreq() []string {
	// Средняя текущая частота по всем процессорам и governor первого.
	var sum, n int64
	dirs, err := filepath.Glob("/sys/devices/system/cpu/cpu[0-9]*/cpufreq/scaling_cur_freq")
	if err == nil {
		for _, f := range dirs {
			if v, err := strconv.ParseInt(strings.TrimSpace(readFile(f)), 10, 64); err == nil {
				sum += v
				n++
			}
		}
	}
	var parts []string
	if n > 0 {
		ghz := float64(sum/n) / 1e6 // кГц → ГГц
		parts = append(parts, fmt.Sprintf("%.1f GHz", ghz))
	}
	if g := strings.TrimSpace(readFile("/sys/devices/system/cpu/cpu0/cpufreq/scaling_governor")); g != "" {
		parts = append(parts, g)
	}
	return join(parts)
}

// cpuTemp — самая горячая температура процессора (sysfs hwmon: ядра
// coretemp/k10temp/zenpower и похожие). Чипа нет — строки нет.
func cpuTemp() []string {
	chips := []string{"coretemp", "k10temp", "zenpower", "cpu_thermal", "k8temp", "fam15h_power"}
	dirs, err := filepath.Glob("/sys/class/hwmon/hwmon*")
	if err != nil {
		return nil
	}
	for _, d := range dirs {
		name := strings.TrimSpace(readFile(d + "/name"))
		known := false
		for _, c := range chips {
			if strings.HasPrefix(name, c) {
				known = true
				break
			}
		}
		if !known {
			continue
		}
		temps, err := filepath.Glob(d + "/temp[0-9]*_input")
		if err != nil {
			continue
		}
		var max int64 = -1
		found := false
		for _, f := range temps {
			if v, err := strconv.ParseInt(strings.TrimSpace(readFile(f)), 10, 64); err == nil {
				if !found || v > max {
					max, found = v, true
				}
			}
		}
		if found {
			return []string{fmt.Sprintf("%.1f °C", float64(max)/1000)}
		}
	}
	return nil
}

var cardRe = regexp.MustCompile(`^card[0-9]+$`)

// gpuCard — видеокарта: имя (pci.ids, драйвер в конце), путь устройства
// в sysfs (по нему проверяют, встроена ли карта в процессор), «вендор:
// устройство» и PCI-адрес (для сверки с nvidia-smi).
type gpuCard struct {
	name string
	path string
	id   string
	pci  string
}

// gpuCards — все видеокарты: cardN (cardN-DP-1 — это коннектор, а не карта).
func gpuCards() []gpuCard {
	dirs, err := filepath.Glob("/sys/class/drm/card*/device")
	if err != nil {
		return nil
	}
	var out []gpuCard
	for _, d := range dirs {
		if !cardRe.MatchString(filepath.Base(filepath.Dir(d))) {
			continue
		}
		vendor := strings.TrimPrefix(strings.TrimSpace(readFile(d+"/vendor")), "0x")
		device := strings.TrimPrefix(strings.TrimSpace(readFile(d+"/device")), "0x")
		if vendor == "" || device == "" {
			continue
		}
		driver := ""
		if link, err := os.Readlink(d + "/driver"); err == nil {
			driver = filepath.Base(link)
		}
		name := pciName(vendor, device)
		if driver != "" {
			name += " · " + driver
		}
		// PCI-адрес из разрешённого пути: …/pci0000:00/0000:00:01.0/0000:01:00.0.
		pci := ""
		if p, err := filepath.EvalSymlinks(d); err == nil {
			pci = filepath.Base(p)
		}
		out = append(out, gpuCard{name: name, path: d, id: vendor + ":" + device, pci: pci})
	}
	return out
}

// gpus — видеокарты: имя устройства из pci.ids и драйвер. Карт несколько —
// по строке на каждую; одинаковые схлопнет collapse: «2x …».
func gpus() []string {
	var rows []string
	for _, c := range gpuCards() {
		rows = append(rows, c.name)
	}
	return rows
}

// discreteGPUs — классы дискретных карт для миниатюры: по одной на каждую
// карту, и на одинаковые тоже (решение автора). Класс — по дефолтному
// потреблению (gpuWatts → gpuSizeOf).
func discreteGPUs() []gpuSize {
	cards := discrete(gpuCards())
	watts := gpuWatts(cards)
	var out []gpuSize
	for _, c := range cards {
		w, ok := watts[pciBus(c.pci)]
		out = append(out, gpuSizeOf(w, ok))
	}
	return out
}

// discrete — карты без встроенных в процессор: те на рисунке — не карта, а
// подпись у процессора (integratedGPUs).
func discrete(cards []gpuCard) []gpuCard {
	var out []gpuCard
	for _, c := range cards {
		if !integrated(c.path) {
			out = append(out, c)
		}
	}
	return out
}

// integratedGPUs — встроенные в процессор видеокарты для миниатюры: по
// номеру сокета на каждую. В миниатюре это не карта на плате, а подпись,
// линия которой указывает на свой процессор. Одинаковые схлопываются,
// только если стоят в одном сокете.
func integratedGPUs() []int {
	seen := map[string]bool{}
	out := []int{}
	for _, c := range gpuCards() {
		if !integrated(c.path) {
			continue
		}
		socket := gpuSocket(c.path)
		if key := fmt.Sprintf("%s@%d", c.name, socket); !seen[key] {
			seen[key] = true
			out = append(out, socket)
		}
	}
	return out
}

// gpuSocket — номер сокета (с нуля) встроенной видеокарты: NUMA-узел
// устройства (numa_node) → пакет процессоров этого узла
// (physical_package_id) → место пакета среди всех пакетов по возрастанию
// (номера пакетов не обязаны идти подряд с нуля). Не узнать — узел -1, как
// на машинах с одним узлом, — первый сокет.
func gpuSocket(device string) int {
	node, err := strconv.Atoi(strings.TrimSpace(readFile(device + "/numa_node")))
	if err != nil || node < 0 {
		return 0
	}
	ids := func(pattern string) []int {
		files, _ := filepath.Glob(pattern)
		var out []int
		for _, f := range files {
			if n, err := strconv.Atoi(strings.TrimSpace(readFile(f))); err == nil && !slices.Contains(out, n) {
				out = append(out, n)
			}
		}
		slices.Sort(out)
		return out
	}
	mine := ids(fmt.Sprintf("/sys/devices/system/node/node%d/cpu[0-9]*/topology/physical_package_id", node))
	if len(mine) == 0 {
		return 0
	}
	return max(slices.Index(ids("/sys/devices/system/cpu/cpu[0-9]*/topology/physical_package_id"), mine[0]), 0)
}

// asleep — видеокарта спит (runtime PM): спрашивать её нельзя — проснётся.
func (c gpuCard) asleep() bool {
	return strings.TrimSpace(readFile(c.path+"/power/runtime_status")) == "suspended"
}

// gpuWatts — дефолтное потребление карт в ваттах, по PCI-адресу (pciBus).
// NVIDIA — nvidia-smi power.default_limit: он не меняется, поэтому
// спрашивается один раз и помнится в кэше. AMD и прочие — power1_cap hwmon
// (микроватты; у AMD по умолчанию равен дефолтному лимиту платы). Спящую
// карту не будим: для неё — только кэш. Данных нет — карты нет в ответе
// (класс станет средним).
func gpuWatts(cards []gpuCard) map[string]float64 {
	cache := readGPUCache()
	out := map[string]float64{}
	askNvidia, nvidiaAsleep := false, false
	for _, c := range cards {
		w, known := cache[c.cacheKey()]
		switch asleep := c.asleep(); {
		case strings.HasPrefix(c.id, "10de:"):
			askNvidia = askNvidia || !known
			nvidiaAsleep = nvidiaAsleep || asleep
		case !asleep:
			if v, ok := hwmonWatts(c.path); ok {
				w, known = v, true
			}
		}
		if known {
			out[pciBus(c.pci)] = w
		}
	}
	// nvidia-smi будит все карты NVIDIA разом.
	if askNvidia && !nvidiaAsleep {
		for bus, w := range nvidiaLimits() {
			out[bus] = w
		}
	}
	fresh := maps.Clone(cache)
	for _, c := range cards {
		if w, ok := out[pciBus(c.pci)]; ok {
			fresh[c.cacheKey()] = w
		}
	}
	if !maps.Equal(fresh, cache) {
		writeGPUCache(fresh)
	}
	return out
}

// hwmonWatts — предел потребления из hwmon устройства карты.
func hwmonWatts(device string) (float64, bool) {
	files, _ := filepath.Glob(device + "/hwmon/hwmon*/power1_cap")
	for _, f := range files {
		if v, err := strconv.ParseFloat(strings.TrimSpace(readFile(f)), 64); err == nil && v > 0 {
			return v / 1e6, true
		}
	}
	return 0, false
}

// nvidiaLimits — дефолтное потребление всех карт NVIDIA одним вызовом. Нет
// утилиты или вызов не вышел — пусто.
func nvidiaLimits() map[string]float64 {
	watts := map[string]float64{}
	out, err := run(5*cmdLimit, "nvidia-smi", "--query-gpu=pci.bus_id,power.default_limit", "--format=csv,noheader,nounits")
	if err != nil {
		return watts
	}
	for _, line := range strings.Split(string(out), "\n") {
		bus, w, ok := strings.Cut(line, ",")
		if !ok {
			continue
		}
		if v, err := strconv.ParseFloat(strings.TrimSpace(w), 64); err == nil {
			watts[pciBus(strings.TrimSpace(bus))] = v
		}
	}
	return watts
}

// cacheKey — карта в кэше: место и модель. Другая карта в том же разъёме —
// другой ключ.
func (c gpuCard) cacheKey() string { return c.pci + " " + c.id }

// gpuCachePath — кэш потребления видеокарт: ~/.cache/superfetch-gpu,
// строка — «адрес вендор:устройство<таб>ватты».
func gpuCachePath() string { return cachePath() + "-gpu" }

func readGPUCache() map[string]float64 {
	out := map[string]float64{}
	for _, line := range strings.Split(readFile(gpuCachePath()), "\n") {
		key, w, _ := strings.Cut(line, "\t")
		if v, err := strconv.ParseFloat(w, 64); err == nil && v > 0 {
			out[key] = v
		}
	}
	return out
}

func writeGPUCache(watts map[string]float64) {
	var b strings.Builder
	for _, key := range slices.Sorted(maps.Keys(watts)) {
		fmt.Fprintf(&b, "%s\t%g\n", key, watts[key])
	}
	safefile.Write(gpuCachePath(), []byte(b.String()), 0o644) // не вышло — спросим в другой раз
}

// pciBus — «шина:устройство.функция» PCI-адреса: домен nvidia-smi пишет
// восемью цифрами («00000000:01:00.0»), sysfs — четырьмя («0000:01:00.0»),
// сравниваем без домена.
func pciBus(addr string) string {
	_, rest, ok := strings.Cut(addr, ":")
	if !ok {
		return addr
	}
	return rest
}

// integrated — видеокарта встроена в процессор. У Intel устройство стоит
// прямо под host-мостом (…/pci0000:00/0000:00:02.0). У AMD Ryzen — за
// внутренним мостом (…/0000:00:08.1/0000:05:00.0), как дискретная; там его
// выдают соседи по тому же устройству PCI: рядом сидит процессор
// безопасности (PSP), которого на дискретной карте нет. Разрешить путь не
// вышло — не встроена: лишняя карта в миниатюре лучше пропавшей.
func integrated(device string) bool {
	p, err := filepath.EvalSymlinks(device)
	if err != nil {
		return false
	}
	if strings.HasPrefix(filepath.Base(filepath.Dir(p)), "pci") {
		return true
	}
	slot, _, ok := strings.Cut(filepath.Base(p), ".") // «0000:05:00» — без функции
	if !ok {
		return false
	}
	classes, _ := filepath.Glob(filepath.Join(filepath.Dir(p), slot+".*", "class"))
	for _, f := range classes {
		// 0x1080xx — «Encryption controller», 0x1022 — AMD.
		if strings.HasPrefix(readFile(f), "0x1080") && strings.TrimSpace(readFile(filepath.Join(filepath.Dir(f), "vendor"))) == "0x1022" {
			return true
		}
	}
	return false
}

var (
	pciOnce  sync.Once
	pciNames map[string]string
)

// pciName — имя устройства из базы pci.ids: «10de:2702» → «AD104 [GeForce
// RTX 4070]». Базы нет — «vendor:device».
func pciName(vendor, device string) string {
	pciOnce.Do(func() { pciNames = parsePCIIDs(readFile("/usr/share/hwdata/pci.ids")) })
	if n, ok := pciNames[vendor+":"+device]; ok {
		return n
	}
	return vendor + ":" + device
}

// parsePCIIDs — база pci.ids: строка вендора «10de  NVIDIA Corporation»,
// под ней устройства с табом «\t2702  имя». Дочерние идентификаторы
// (два таба) пропускаются.
func parsePCIIDs(data string) map[string]string {
	names := map[string]string{}
	vendor := ""
	for _, line := range strings.Split(data, "\n") {
		if line == "" || line[0] == '#' {
			continue
		}
		switch {
		case strings.HasPrefix(line, "\t\t"):
			continue // subvendor/subdevice
		case strings.HasPrefix(line, "\t"):
			if f := strings.Fields(line); len(f) >= 2 && vendor != "" {
				names[vendor+":"+f[0]] = strings.Join(f[1:], " ")
			}
		default:
			if f := strings.Fields(line); len(f) >= 2 {
				vendor = f[0]
			}
		}
	}
	return names
}

// blockDisk — диск из lsblk.
type blockDisk struct {
	Name  string  `json:"name"`
	Size  uint64  `json:"size"`
	Type  string  `json:"type"`
	Tran  *string `json:"tran"`
	Model *string `json:"model"`
}

// lsblk — настоящие диски, без разделов и виртуальных. Один вызов на всю
// программу: из него и строки drives, и накопители миниатюры.
var lsblk = sync.OnceValue(func() []blockDisk {
	out, err := run(cmdLimit, "lsblk", "-J", "-b", "-d", "-o", "NAME,SIZE,TYPE,TRAN,MODEL")
	if err != nil {
		return nil
	}
	var data struct {
		BlockDevices []blockDisk `json:"blockdevices"`
	}
	if err := json.Unmarshal(out, &data); err != nil {
		return nil
	}
	return slices.DeleteFunc(data.BlockDevices, func(d blockDisk) bool { return d.Type != "disk" || virtualDisk(d.Name) })
})

func drives() []string {
	var rows []string
	for _, d := range lsblk() {
		parts := []string{d.Name}
		if d.Model != nil && *d.Model != "" {
			parts = append(parts, *d.Model)
		}
		parts = append(parts, humanSize(d.Size))
		if d.Tran != nil && *d.Tran != "" {
			parts = append(parts, *d.Tran) // nvme, sata, usb…
		}
		rows = append(rows, strings.Join(parts, " · "))
	}
	return rows
}

// virtualDisk — устройство не настоящее: loop, zram, ram, dm- (LVM/шифрование).
func virtualDisk(name string) bool {
	for _, p := range []string{"loop", "zram", "ram", "dm-"} {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

// driveKinds — тип каждого накопителя для миниатюры: «nvme», «ssd», «hdd».
// Считаются только физические диски внутренних шин: usb — внешний, прочие
// (mmc, virtio…) не конфигурация платы. sata делится по rotational: 1 —
// вращающийся диск, 0 — твердотельный.
func driveKinds() []string {
	var kinds []string
	for _, d := range lsblk() {
		if d.Tran == nil {
			continue
		}
		switch *d.Tran {
		case "nvme":
			kinds = append(kinds, "nvme")
		case "sata":
			if strings.TrimSpace(readFile("/sys/block/"+d.Name+"/queue/rotational")) == "1" {
				kinds = append(kinds, "hdd")
			} else {
				kinds = append(kinds, "ssd")
			}
		}
	}
	return kinds
}

// display — мониторы: имя выхода, текущее разрешение и частота (их называет
// композитор). Без композитора строки нет.
func display() []string {
	out, err := swayAsk(os.Getenv("SWAYSOCK"), ipcOutputs, "")
	if err != nil {
		return nil
	}
	var outs []struct {
		Name        string `json:"name"`
		CurrentMode *struct {
			Width   int   `json:"width"`
			Height  int   `json:"height"`
			Refresh int64 `json:"refresh"`
		} `json:"current_mode"`
	}
	if err := json.Unmarshal(out, &outs); err != nil {
		return nil
	}
	var rows []string
	for _, o := range outs {
		if o.CurrentMode == nil || o.CurrentMode.Width == 0 {
			continue
		}
		parts := []string{o.Name, fmt.Sprintf("%dx%d", o.CurrentMode.Width, o.CurrentMode.Height)}
		if hz := formatHz(o.CurrentMode.Refresh); hz != "" {
			parts = append(parts, hz)
		}
		rows = append(rows, strings.Join(parts, " · "))
	}
	return rows
}

// formatHz — частота из миллигерц, округлённая до целых герц (решение
// автора 2026-12-11): 60000 → «60 Hz», 179998 → «180 Hz».
func formatHz(mhz int64) string {
	if mhz <= 0 {
		return ""
	}
	return strconv.FormatInt((mhz+500)/1000, 10) + " Hz"
}

// powerDir — источники питания. Переменная — для тестов.
var powerDir = "/sys/class/power_supply"

// battery — батареи самого компьютера: по типу, а не по имени (BAT0 — не у
// всех). Батареи мышей и клавиатур (scope Device) — не в счёт.
func battery() []string {
	dirs, _ := filepath.Glob(powerDir + "/*")
	var rows []string
	for _, d := range dirs {
		if strings.TrimSpace(readFile(d+"/type")) != "Battery" || strings.TrimSpace(readFile(d+"/scope")) == "Device" {
			continue
		}
		var parts []string
		if cap := strings.TrimSpace(readFile(d + "/capacity")); cap != "" {
			parts = append(parts, cap+"%")
		}
		if st := strings.TrimSpace(readFile(d + "/status")); st != "" {
			parts = append(parts, st)
		}
		if tech := strings.TrimSpace(readFile(d + "/technology")); tech != "" {
			parts = append(parts, tech)
		}
		if len(parts) > 0 {
			rows = append(rows, strings.Join(parts, " · "))
		}
	}
	return rows
}

// ethNet — состояние проводных интерфейсов: «up <имя> <IPv4> <модель> …» —
// у любого есть носитель (linked), «down <имя> …» — ни у одного. Имя, адрес
// и модель чипа (pci.ids) каждого интерфейса; виртуальные (docker0, virbr0,
// br-*, lo) и Wi-Fi отсеиваются: у виртуальных нет каталога device в sysfs,
// у Wi-Fi есть каталог wireless. Словарь состояния рисует модель (netValue).
func ethNet() []string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var names []string
	up := false
	for _, i := range ifaces {
		if i.Flags&net.FlagLoopback != 0 {
			continue
		}
		if _, err := os.Stat("/sys/class/net/" + i.Name + "/device"); err != nil {
			continue
		}
		if _, err := os.Stat("/sys/class/net/" + i.Name + "/wireless"); err == nil {
			continue
		}
		entry := i.Name
		if ip := ipv4Of(i.Name); ip != "" {
			entry += " " + ip
		}
		if chip := netChip(i.Name); chip != "" {
			entry += " " + chip
		}
		names = append(names, entry)
		if i.Flags&net.FlagUp != 0 && i.Flags&net.FlagRunning != 0 {
			up = true
		}
	}
	if len(names) == 0 {
		return nil
	}
	state := "down"
	if up {
		state = "up"
	}
	return []string{state + " " + strings.Join(names, " · ")}
}

// netChip — чип сетевого интерфейса: vendor/device из sysfs → pci.ids.
func netChip(ifname string) string {
	base := "/sys/class/net/" + ifname + "/device"
	vendor := strings.TrimPrefix(strings.TrimSpace(readFile(base+"/vendor")), "0x")
	device := strings.TrimPrefix(strings.TrimSpace(readFile(base+"/device")), "0x")
	if vendor == "" || device == "" {
		return ""
	}
	return pciName(vendor, device)
}
