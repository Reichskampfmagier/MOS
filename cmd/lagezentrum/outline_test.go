package main

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// outlined — строки оглавления на экране, без пустых.
func outlined(m model) []string {
	y, h, ok := m.screenPlace(screenOutline)
	if !ok {
		return nil
	}
	l := m.layout()
	var out []string
	for _, r := range strings.Split(ansi.Strip(m.render()), "\n")[1+y : 1+y+h] {
		if s := strings.TrimRight(ansi.Cut(r, l.sideX, l.sideX+l.sideW), " "); s != "" {
			out = append(out, s)
		}
	}
	return out
}

const pikeText = "# Щука\n\nвступление\n\n## Где **ловить**\n\nв яме\n\n### Река\n\nтам\n\n```\n# не заголовок\n```\n\n## Снасти\n\nкрючок\n"

// Заголовки — с отступом; раздел курсора текста отмечен и в панели; Enter ведёт к
// заголовку, хотя текст сверху успел сдвинуться.
func TestOutline(t *testing.T) {
	lv := titled(t, "n.md", pikeText+strings.Repeat("строка\n", 60), 190, 24)
	lv.m.focus = focusEditor
	want := []string{"  Щука", "    Где ловить", "      Река", "    Снасти"}
	lv.pump("оглавление", func(m model) bool { return len(outlined(m)) == 4 })
	if got := outlined(lv.m); !slices.Equal(got, want) {
		t.Fatalf("%q", got)
	}
	lv.write()
	lv.press("down down down down down down")
	lv.pump("раздел", func(m model) bool { return m.outlineNow() == 1 })
	lv.press("alt+right tab")
	if got := outlined(lv.m); got[1] != "›   Где ловить" {
		t.Fatalf("курсор панели не на разделе: %q", got)
	}
	lv.m.ed.lua("vim.api.nvim_buf_set_lines(0, 0, 0, true, {'сверху', 'ещё'})")
	lv.press("down down enter")
	lv.pump("заголовок", func(m model) bool { return m.row == 18 && m.focus == focusEditor })
	lv.press("'Я")
	if got := lv.buf(); !strings.Contains(got, "\n## ЯСнасти\n") {
		t.Fatalf("курсор не у заголовка:\n%s", got[:200])
	}
	lv.pump("новое название", func(m model) bool { return slices.Contains(outlined(m), "    ЯСнасти") })
	// Раздел встал наверх.
	if r := lv.frameRows()[1]; !strings.Contains(r, "Снасти") {
		t.Fatalf("раздел не наверху:\n%s", strings.Join(lv.frameRows(), "\n"))
	}
}

// Щелчок — туда же; конец текста не уезжает выше низа окна.
func TestOutlineClick(t *testing.T) {
	lv := titled(t, "n.md", strings.Repeat("строка\n", 40)+"## Конец\nвсё\n", 190, 24)
	lv.pump("оглавление", func(m model) bool { return slices.Equal(outlined(m), []string{"  Конец"}) })
	y, _, _ := lv.m.screenPlace(screenOutline)
	lv.update(tea.MouseMotionMsg{X: lv.m.layout().sideX + 4, Y: 1 + y})
	lv.update(tea.MouseClickMsg{X: lv.m.layout().sideX + 4, Y: 1 + y, Button: tea.MouseLeft})
	lv.pump("заголовок", func(m model) bool { return m.row == 40 && screenHas("Конец")(m) })
	lv.settle()
	if rows := lv.frameRows(); !strings.Contains(rows[lv.m.layout().h], "всё") {
		t.Fatalf("низ:\n%s", strings.Join(rows, "\n"))
	}
}

// Блок журнала — время и заголовок, с которого он начинается, или первая строка текста;
// другие заголовки — под ним.
func TestOutlineBericht(t *testing.T) {
	lv := titled(t, "ж.brht", berichtText("10:42 \n# Утро\nдела\n## Почта", "11:15 просто *текст*\nдальше", "12:00 "), 190, 24)
	want := []string{"  10:42  Утро", "           Почта", "  11:15  просто текст", "  12:00"}
	lv.pump("оглавление", func(m model) bool { return len(outlined(m)) == 4 })
	if got := outlined(lv.m); !slices.Equal(got, want) {
		t.Fatalf("%q", got)
	}
	lv.write()
	lv.press("alt+right tab down down enter 'Я")
	if got := lv.buf(); !strings.Contains(got, "11:15\nЯпросто") {
		t.Fatalf("курсор не в блоке:\n%s", got)
	}
}

// Заголовков нет — слово; открыли другую заметку — оглавление её.
func TestOutlineEmpty(t *testing.T) {
	lv := titled(t, "n.md", "просто текст\n", 190, 24)
	lv.pump("пусто", func(m model) bool { return slices.Equal(outlined(m), []string{" no headings"}) })
	put(t, lv.m.base, "б.md", "## Два\n")
	lv.m = lv.m.openFile("б.md")
	lv.pump("другая", func(m model) bool { return slices.Equal(outlined(m), []string{"  Два"}) })
	lv.m.ed.lua("vim.api.nvim_buf_set_name(0, ...)", filepath.Join(lv.m.base, "в.md"))
	lv.pump("имя", func(m model) bool { return m.file == "в.md" && slices.Equal(outlined(m), []string{"  Два"}) })
}
