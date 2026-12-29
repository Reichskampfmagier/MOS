// launch — меню запуска приложений MOS (win+d).
//
//	launch         — меню в терминале
//	launch --panel — в окне графического слоя: так его открывает win+d
//	launch --list  — какие приложения видит лаунчер
//
// Окно — общее с clip (internal/menuwin).
package main

import (
	"fmt"
	"os"

	"mos/internal/menuwin"
	"mos/internal/theme"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "--list" { // что видит лаунчер: проверка списка
		for _, a := range loadApps(systemEnv()) {
			fmt.Printf("%-40s %-30s %q\n", theme.Safe(a.ID), a.label(), a.Exec)
		}
		return
	}
	st, err := loadState()
	if err := menuwin.Run(newModel(loadApps(systemEnv()), st, err)); err != nil {
		fail(err)
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, theme.New().Error.Render("launch: "+err.Error()))
	os.Exit(1)
}
