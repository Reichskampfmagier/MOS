// defapp — строчная утилита MagicOS для смены приложения, открывающего
// тип файла по умолчанию. Показывает связи («txt — nano», «html — firefox»):
// F открывает список приложений для выбранного типа, a добавляет новую
// связь, x убирает с подтверждением. Хранилище системное: в
// ~/.config/mimeapps.list меняется только раздел [Default Applications].
package main

import (
	"fmt"
	"os"

	tea "charm.land/bubbletea/v2"

	"magicos/internal/desktop"
	"magicos/internal/theme"
)

func main() {
	store, err := systemStore()
	if err != nil {
		fail(err)
	}
	dirs := desktop.Dirs()
	apps := loadAppList(dirs)
	store.names = apps.names
	list, err := store.load()
	if err != nil {
		fail(fmt.Errorf("%s: %w", store.path, err))
	}
	// Без alt-screen: меню рисуется прямо под командой.
	if _, err := tea.NewProgram(newModel(store, list, loadMimeMap(dirs, "/etc/mime.types"), apps)).Run(); err != nil {
		fail(err)
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, theme.New().Error.Render("defapp: "+err.Error()))
	os.Exit(1)
}
