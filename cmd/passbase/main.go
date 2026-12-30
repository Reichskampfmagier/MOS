// passbase — пароли из базы lagezentrum (win+p).
//
//	passbase               — окно в терминале
//	passbase --panel       — в окне графического слоя: так его открывает win+p
//	passbase --menu-data   — что в кармане, для круга (win+ctrl+v), JSON
//	passbase --pick ID N   — столбец N строки ID ждёт вставки
//	passbase --hold        — держать карман (служба mos-passbase)
//
// Пароли лежат в базе паролей (.passbase) внутри lagezentrum. Строка,
// выбранная в окне, 15 минут лежит в кармане; круг выбирает в ней столбец,
// который ctrl+v вставит один раз.
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"

	"golang.org/x/sys/unix"

	"mos/internal/menuwin"
	"mos/internal/notify"
	"mos/internal/theme"
)

func main() {
	// Пароли — в памяти: ни дампов при падении, ни чтения чужими процессами.
	unix.Prctl(unix.PR_SET_DUMPABLE, 0, 0, 0, 0)
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, theme.New().Error.Render("passbase: "+err.Error()))
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		return menuwin.Run(newModel())
	}
	switch args[0] {
	case "--hold":
		return hold()
	case "--menu-data":
		return menuData()
	case "--pick":
		if len(args) != 3 {
			return errors.New("--pick needs a row and a column")
		}
		n, err := strconv.Atoi(args[2])
		if err == nil {
			_, err = ask(request{Do: "pick", ID: args[1], N: n})
		}
		if errors.Is(err, errNoHold) {
			err = errEmpty
		}
		if err != nil { // круг уже закрыт: сказать больше негде
			notify.Error("passbase", err.Error())
		}
		return err
	}
	return menuwin.Run(newModel())
}

// menuData — имя строки в кармане и её столбцы, по порядку.
func menuData() error {
	h, err := showHeld()
	if err != nil {
		return err
	}
	if len(h.Columns) > RingMost {
		h.Columns = h.Columns[:RingMost]
	}
	if h.Columns == nil {
		h.Columns = []string{}
	}
	for i, c := range h.Columns {
		h.Columns[i] = theme.Safe(c)
	}
	h.Name = theme.Safe(h.Name)
	return json.NewEncoder(os.Stdout).Encode(h)
}
