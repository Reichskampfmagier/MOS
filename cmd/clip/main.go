// clip — история буфера обмена MOS (win+v).
//
//	clip         — меню в терминале
//	clip --panel — в окне графического слоя: так его открывает win+v
//
// Историю пишет cliphist (служба mos-clipboard), clip её показывает:
// Enter кладёт запись обратно в буфер. Окно — общее с launch
// (internal/menuwin).
package main

import (
	"fmt"
	"os"

	"mos/internal/menuwin"
	"mos/internal/theme"
)

func main() {
	if err := menuwin.Run(newModel()); err != nil {
		fmt.Fprintln(os.Stderr, theme.New().Error.Render("clip: "+err.Error()))
		os.Exit(1)
	}
}
