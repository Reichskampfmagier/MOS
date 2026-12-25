// aliastool — строчная утилита MagicOS для алиасов шелла входа. Показывает
// алиасы из rc-файла (~/.bashrc или ~/.zshrc): F или Enter правит команду
// выбранного алиаса, a добавляет новый (имя + команда), x убирает с
// подтверждением. Свои алиасы утилита держит в блоке-маркерах rc-файла;
// чужие строки остаются как есть.
//
// aliastool --ensure — тихо, без окна: первая строка блока подключает оболочку
// MagicOS (/usr/share/magicos/shellrc). Запускается при каждом входе в сеанс;
// строка уже есть — файл не трогается.
//
// Меняет утилита только простые строки «alias имя=команда»; остальные
// (пояснение после #, два алиаса в строке, алиас на несколько строк)
// показывает, но правит их сам человек: «edit by hand».
package main

import (
	"errors"
	"fmt"
	"os"

	tea "charm.land/bubbletea/v2"

	"magicos/internal/safefile"
	"magicos/internal/theme"
)

func main() {
	ensure := len(os.Args) > 1 && os.Args[1] == "--ensure"
	path, err := storePath()
	if err != nil {
		if ensure {
			return // шелл не bash и не zsh — подключать некуда, это не ошибка
		}
		fail(err)
	}
	s, err := loadStore(path)
	if ensure {
		if err == nil {
			err = s.ensureHook()
		}
		if errors.Is(err, safefile.ErrDangling) {
			return // файл сейчас недоступен (диск не открыт) — в другой раз
		}
	}
	if err != nil {
		fail(err)
	}
	if ensure {
		return
	}
	// Без alt-screen: список рисуется прямо под командой.
	if _, err := tea.NewProgram(newModel(s)).Run(); err != nil {
		fail(err)
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, theme.New().Error.Render("aliastool: "+err.Error()))
	os.Exit(1)
}
