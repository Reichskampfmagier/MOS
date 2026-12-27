package main

import (
	"fmt"
	"image/color"
	"strconv"
	"strings"

	"mos/internal/theme"
)

// Цвета редактора. Своей цветовой схемы у Neovim нет: все группы
// подсветки теряют цвета и оставляют только жирность, курсив и
// подчёркивание, а нужные группы получают цвета из internal/theme. Текст
// оформляется яркостью серого, жирным и курсивом; цвет — только
// состояние (ошибка — коралловым). Оттенки ещё не выбраны: они все здесь, в
// hlGroups.

// highlightLua — снять цвета со всех групп (ссылки на другие группы
// остаются), потом задать свои: первый аргумент — таблица имя → вид.
const highlightLua = `
local own = ...
for name, hl in pairs(vim.api.nvim_get_hl(0, {})) do
	if not hl.link then
		vim.api.nvim_set_hl(0, name, {
			bold = hl.bold, italic = hl.italic, underline = hl.underline,
			undercurl = hl.undercurl, strikethrough = hl.strikethrough, reverse = hl.reverse,
		})
	end
end
for name, spec in pairs(own) do
	vim.api.nvim_set_hl(0, name, spec)
end
`

// hlGroups — свои группы подсветки из палитры st (nvim_set_hl).
func hlGroups(st theme.Styles) map[string]map[string]any {
	fg := func(c color.Color) map[string]any { return map[string]any{"fg": hex(c)} }
	with := func(m map[string]any, k string, v any) map[string]any { m[k] = v; return m }
	g := st.Gray
	groups := map[string]map[string]any{
		"Normal":     fg(g[3]),                         // текст
		"Title":      with(fg(st.Title), "bold", true), // заголовки
		"Comment":    with(fg(g[1]), "italic", true),   // комментарии
		"NonText":    fg(g[0]),                         // служебные знаки
		"Whitespace": fg(g[0]),
		"LineNr":     fg(g[0]),
		"Visual":     {"bg": hex(selBg(st))}, // выделение
		"Search":     {"bg": hex(selBg(st)), "fg": hex(st.Bright)},
		"CurSearch":  {"bg": hex(st.SelBg), "fg": hex(st.SelFg)},
		"IncSearch":  {"bg": hex(st.SelBg), "fg": hex(st.SelFg)},
		"MatchParen": with(fg(g[3]), "bold", true),
		"ErrorMsg":   fg(st.Palette.Error),
		"WarningMsg": fg(g[3]),
		"ModeMsg":    fg(g[3]),
		"MoreMsg":    fg(g[3]),
		"Question":   fg(g[3]),
		"SignColumn": {},

		// Форматирование (format.lua): знаки разметки там, где они видны, —
		// тусклее текста; код и маркер — серым фоном, маркер ярче.
		"LagezentrumSyntax":    fg(g[1]),
		"LagezentrumHighlight": {"bg": hex(st.ButtonBgOn[theme.Inactive])},
		// Ссылки [[…]] (links.go). Подчёркнуто только то, что открывается щелчком:
		// обычные ссылки Markdown — нет.
		"@markup.link":                {},
		"@markup.link.label":          {},
		"@markup.link.url":            {},
		"LagezentrumLink":             {"underline": true},
		"LagezentrumLinkMissing":      with(fg(g[1]), "underline", true),
		"@markup.raw.markdown_inline": {"bg": hex(st.ButtonBg[theme.Inactive])},
		"LagezentrumBold":             {"bold": true},
		"LagezentrumItalic":           {"italic": true},
		"LagezentrumStrike":           {"strikethrough": true},
		"@markup.strong":              {},
		"@markup.italic":              {},
		"@markup.strikethrough":       {},

		// Метки Lagezentrum (marks.go). Проба: цвет состояния «активно».
		"LagezentrumMark":     fg(st.Palette.Active),
		"LagezentrumFragment": {"bg": hex(st.Tint[theme.Active]), "fg": hex(g[3])},

		// Граница блока журнала (bericht.go).
		"LagezentrumBlock": {"sp": fmt.Sprintf("#%06x", blockMark)},

		// Строка таблицы (notetableview.go).
		"LagezentrumNoteTable": {"sp": fmt.Sprintf("#%06x", noteMark)},

		// Пустые строки под крупным заголовком (heads.go).
		"LagezentrumHeadPad": {"sp": fmt.Sprintf("#%06x", headPad)},
	}
	// Заголовки: жирные; ###### — тусклее. sp — уровень для heads.go.
	for n := 1; n <= 6; n++ {
		h := with(fg(st.Title), "bold", true)
		if n == 6 {
			h = with(fg(g[2]), "bold", true)
		}
		h["sp"] = fmt.Sprintf("#%06x", headMark+n)
		groups[fmt.Sprint("LagezentrumH", n)] = h
	}
	for i := range titleCodes { // строки над текстом (title.lua)
		groups[fmt.Sprint("LagezentrumTitle", i)] = map[string]any{"sp": fmt.Sprintf("#%06x", titleMark+i)}
	}
	return groups
}

// hexNum — «#rrggbb» числом, как цвета у Neovim.
func hexNum(s string) int {
	n, _ := strconv.ParseInt(strings.TrimPrefix(s, "#"), 16, 32)
	return int(n)
}

// selBg — фон выделения и найденного.
func selBg(st theme.Styles) color.Color {
	return theme.Mix(st.Bg, st.Gray[3], theme.MarkAmount)
}

// hex — цвет в виде #rrggbb.
func hex(c color.Color) string {
	r, g, b, _ := c.RGBA()
	return fmt.Sprintf("#%02x%02x%02x", r>>8, g>>8, b>>8)
}
