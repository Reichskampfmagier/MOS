package theme

import (
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// Выделение строки — одно на все утилиты, фон всегда от края до края:
//   - RowOn — курсор › и тихий фон: настройки, меню, варианты;
//   - Origin — инверсия: строка, из которой раскрыт список под ней;
//   - инверсия же — в списках, где можно потеряться (файлы, приложения,
//     буфер обмена, сети), у вкладок и клеток (List.Cursor, Tabs).

// RowW — где кончается фон строки у утилит без рамки и своей ширины (mnt,
// aliastool, defapp): в широком терминале он не тянется до самого края.
const RowW = 77

// CursorOn — курсор › на фоне строки состояния st.
func (s Styles) CursorOn(st State) string { return s.Cursor.Background(s.Tint[st]).Render(GlyphCursor) }

// RowOn — готовая строка row на тихом фоне состояния st, шириной w
// (длиннее — как есть). Цвета и свои фоны (кнопки, вопрос) остаются.
func (s Styles) RowOn(st State, row string, w int) string {
	const mark = "x"
	on, _, _ := strings.Cut(lipgloss.NewStyle().Background(s.Tint[st]).Render(mark), mark)
	row += strings.Repeat(" ", max(w-lipgloss.Width(row), 0))
	for _, reset := range []string{"\x1b[m", "\x1b[0m"} {
		row = strings.ReplaceAll(row, reset, reset+on)
	}
	return on + row + "\x1b[m"
}

// Origin — строка row, из которой раскрыт список: инверсией шириной w.
// Курсор — уже в списке, поэтому › у неё нет.
func (s Styles) Origin(row string, w int) string {
	row = strings.Replace(ansi.Strip(row), GlyphCursor, " ", 1)
	row = ansi.Truncate(row, w, "…")
	return lipgloss.NewStyle().Foreground(s.Bg).Background(s.Inverse).
		Render(row + strings.Repeat(" ", max(w-lipgloss.Width(row), 0)))
}
