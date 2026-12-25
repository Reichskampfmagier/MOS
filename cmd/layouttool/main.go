// layouttool — строчная утилита MagicOS для раскладок клавиатуры.
// Раскладки ведёт sway: утилита показывает и меняет их командами sway,
// а список сохраняет в файл, который sway подключает при входе.
package main

import (
	"fmt"
	"os"

	tea "charm.land/bubbletea/v2"

	"magicos/internal/layouts"
	"magicos/internal/theme"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "--indicator" {
		indicatorMain()
		return
	}
	cat, err := layouts.LoadCatalog()
	if err != nil {
		fail(err)
	}
	if len(os.Args) > 1 && os.Args[1] == "--menu-data" {
		if err := printMenuData(cat); err != nil {
			fail(err)
		}
		return
	}
	ls, k, err := current(cat)
	if err != nil {
		fail(err)
	}
	events, stop, err := subscribe("input")
	if err != nil {
		stop = func() {} // просто без слежения за win+space
	}
	// Без alt-screen: окно рисуется прямо под командой.
	_, err = tea.NewProgram(newModel(cat, ls, k, loadFlag(RadialFile), loadFlag(InfieldFile), events)).Run()
	stop()
	if err != nil {
		fail(err)
	}
}

// layout — раскладка (общая с установщиком, internal/layouts).
type layout = layouts.Layout

func fail(err error) {
	fmt.Fprintln(os.Stderr, theme.New().Error.Render("layouttool: "+err.Error()))
	os.Exit(1)
}

// current — раскладки сейчас: из своего файла, если в sway их столько же
// (там точнее: с вариантами), иначе — как у sway. Имена не сверяются: у
// некоторых раскладок имя в карте клавиатуры не такое, как в каталоге
// («Russian (international, EN)» sway называет «English (US)»).
func current(cat []layout) ([]layout, swayKeyboard, error) {
	ls, ok, err := loadLayouts(cat)
	if err != nil {
		return nil, swayKeyboard{}, err
	}
	k, err := readSway(ls)
	if err != nil {
		return nil, k, err
	}
	if !ok || len(ls) != len(k.Names) {
		ls = fromSway(cat, k.Names) // файла ещё нет или sway настроен иначе
	}
	return ls, k, nil
}
