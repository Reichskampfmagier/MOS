package main

import (
	"fmt"
	"image/color"

	"magicos/internal/theme"
)

// Цвета редактора. Своей цветовой схемы у Neovim нет: все группы
// подсветки теряют цвета и оставляют только жирность, курсив и
// подчёркивание, а нужные группы получают цвета из internal/theme. Текст
// оформляется яркостью серого, жирным и курсивом; цвет — только
// состояние (ошибка — коралловым). Под текстом — лист
// (PageBg), и фоны внутри него считаются от листа, а не от фона терминала:
// иначе код на нём не виден. Оттенки ещё не выбраны: они все здесь, в hlGroups.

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
	page := theme.NewPalette(st.PageBg)
	groups := map[string]map[string]any{
		"Normal":     fg(g[3]),                       // текст
		"Title":      with(fg(g[3]), "bold", true),   // заголовки
		"Comment":    with(fg(g[1]), "italic", true), // комментарии
		"NonText":    fg(g[0]),                       // служебные знаки
		"Whitespace": fg(g[0]),
		"LineNr":     fg(g[0]),
		"Visual":     {"bg": hex(selBg(st))}, // выделение
		"Search":     {"bg": hex(selBg(st)), "fg": hex(g[3])},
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
		"LagezentrumHighlight": {"bg": hex(page.ButtonBgOn[theme.Inactive])},
		// Ссылки [[…]] (links.go). Подчёркнуто только то, что открывается щелчком:
		// обычные ссылки Markdown — нет.
		"@markup.link":                {},
		"@markup.link.label":          {},
		"@markup.link.url":            {},
		"LagezentrumLink":             {"underline": true},
		"LagezentrumLinkMissing":      with(fg(g[1]), "underline", true),
		"@markup.raw.markdown_inline": {"bg": hex(page.ButtonBg[theme.Inactive])},
		"LagezentrumBold":             {"bold": true},
		"LagezentrumItalic":           {"italic": true},
		"LagezentrumStrike":           {"strikethrough": true},
		"@markup.strong":              {},
		"@markup.italic":              {},
		"@markup.strikethrough":       {},

		// Метки Lagezentrum (marks.go). Проба: цвет состояния «активно».
		"LagezentrumMark":     fg(st.Palette.Active),
		"LagezentrumFragment": {"bg": hex(page.Tint[theme.Active]), "fg": hex(g[3])},

		// Граница блока журнала (bericht.go).
		"LagezentrumBlock": {"sp": fmt.Sprintf("#%06x", blockMark)},

		// Пустые строки под крупным заголовком (heads.go).
		"LagezentrumHeadPad": {"sp": fmt.Sprintf("#%06x", headPad)},
	}
	// Заголовки: жирные; ###### — тусклее. sp — уровень для heads.go.
	for n := 1; n <= 6; n++ {
		h := with(fg(g[3]), "bold", true)
		if n == 6 {
			h = with(fg(g[2]), "bold", true)
		}
		h["sp"] = fmt.Sprintf("#%06x", headMark+n)
		groups[fmt.Sprint("LagezentrumH", n)] = h
	}
	return groups
}

// selBg — фон выделения и найденного на листе.
func selBg(st theme.Styles) color.Color {
	return theme.Mix(st.PageBg, st.Gray[3], theme.MarkAmount)
}

// hex — цвет в виде #rrggbb.
func hex(c color.Color) string {
	r, g, b, _ := c.RGBA()
	return fmt.Sprintf("#%02x%02x%02x", r>>8, g>>8, b>>8)
}
