package main

import (
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"

	"magicos/internal/desktop"
	"magicos/internal/theme"
)

// Список приложений — .desktop-файлы (internal/desktop). Здесь — какие из них
// показывать в меню и что из файла нужно лаунчеру. Утилиты MagicOS — такие же
// файлы с ключом X-MagicOS-Mode.

// Полноэкранные утилиты MagicOS (map, clock, powermenu) помечены ключом
// X-MagicOS-Mode=full: в списке у них метка «full» вместо «app».
// Запускаются они как обычные приложения (map — с Terminal=true, в kitty).
const (
	ModeApp  = ""     // обычное приложение
	ModeFull = "full" // полноэкранная утилита MagicOS
)

// cellRe — X-MagicOS-CellHeight: на сколько выше строка в окне kitty (modify_font
// cell_height) — «3px» или «10%». Другое не передаётся.
var cellRe = regexp.MustCompile(`^\d{1,2}(px|%)$`)

// app — приложение из .desktop-файла.
type app struct {
	ID       string   // id файла: «firefox.desktop», «org.gnome.Nautilus.desktop»
	Name     string   // имя для списка: Name на языке desktop.NameLang или Name
	Search   []string // по чему искать: все Name, GenericName и Keywords
	Exec     []string // команда без кодов %f, %u и т. п.
	Dir      string   // рабочая папка (Path); "" — домашняя
	Terminal bool     // запускать в терминале
	WMClass  string   // StartupWMClass: класс (app_id) окна приложения
	Mode     string   // ModeApp или ModeFull
	CellH    string   // на сколько строка в окне kitty выше обычной: «3px»
}

// label — имя на экране: оно чужое, управляющие знаки и знаки направления
// письма видны как «?».
func (a app) label() string { return theme.Safe(a.Name) }

// env — то, от чего зависит список: папки и окружение. Отдельно, чтобы
// тесты подставляли своё.
type env struct {
	Dirs     []string // папки данных XDG по важности
	Desktops []string // $XDG_CURRENT_DESKTOP
	LookPath func(string) (string, error)
}

// systemEnv — папки и окружение этой сессии.
func systemEnv() env {
	e := env{Dirs: desktop.Dirs(), LookPath: exec.LookPath}
	if d := os.Getenv("XDG_CURRENT_DESKTOP"); d != "" {
		e.Desktops = strings.Split(d, ":")
	}
	return e
}

// loadApps — приложения для меню, по алфавиту.
func loadApps(e env) []app {
	var apps []app
	for _, d := range desktop.Load(e.Dirs) {
		if a, ok := menuApp(d, e); ok {
			apps = append(apps, a)
		}
	}
	return apps
}

// menuApp — приложение из файла d. ok — его показывают в меню: оно не
// спрятано (NoDisplay, OnlyShowIn, NotShowIn), есть в системе (TryExec) и его
// можно запустить.
func menuApp(d desktop.Entry, e env) (a app, ok bool) {
	if d.Is("NoDisplay") || !shownIn(d, e.Desktops) || !d.Installed(e.LookPath) || d.Name() == "" {
		return app{}, false
	}
	a = app{ID: d.ID, Name: d.Name(), Dir: d.Text("Path"), Terminal: d.Is("Terminal"), WMClass: d.Text("StartupWMClass")}
	argv, err := d.Command()
	switch {
	case err == nil:
		a.Exec = argv
	case d.Keys["Exec"] == "" && d.Is("DBusActivatable"):
		// Команды нет: приложение запускает D-Bus по имени, его имя — id файла.
		a.Exec = []string{"gapplication", "launch", strings.TrimSuffix(d.ID, ".desktop")}
		a.Terminal = false
	default:
		return app{}, false
	}
	if d.Keys["X-MagicOS-Mode"] == ModeFull {
		a.Mode = ModeFull
	}
	if h := d.Keys["X-MagicOS-CellHeight"]; cellRe.MatchString(h) {
		a.CellH = h
	}

	// Искать — по всем именам на всех языках: набрать можно и «firefox»,
	// и «браузер».
	for k := range d.Keys {
		base, _, _ := strings.Cut(k, "[")
		switch base {
		case "Name", "GenericName":
			if s := d.Text(k); s != "" {
				a.Search = append(a.Search, s)
			}
		case "Keywords":
			a.Search = append(a.Search, d.List(k)...)
		}
	}
	slices.Sort(a.Search) // порядок map случаен, а результат должен быть одинаковым
	return a, true
}

// shownIn — показывать ли приложение в этой среде (OnlyShowIn, NotShowIn).
func shownIn(d desktop.Entry, desktops []string) bool {
	has := func(key string) bool {
		return slices.ContainsFunc(d.List(key), func(x string) bool {
			return slices.ContainsFunc(desktops, func(y string) bool { return strings.EqualFold(x, y) })
		})
	}
	if _, only := d.Keys["OnlyShowIn"]; only && !has("OnlyShowIn") {
		return false
	}
	return !has("NotShowIn")
}
