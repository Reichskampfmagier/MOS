-- topcut.lua — начало абзаца, разрезанного верхним краем окна (topcut.go).
-- Прокрутка идёт по строкам экрана (smoothscroll), и поверх первых трёх
-- клеток такого абзаца Neovim рисует «<<<» — выключить это нельзя. Какие
-- знаки под ними, считается здесь, а на место их ставит Lagezentrum. Делается
-- это во время самой перерисовки, поэтому приходит вместе с кадром.
local api, fn = vim.api, vim.fn
local CUT = 3 -- клеток под «<<<»

-- look — вид знака у байта col: подсветка Markdown и свои метки. Второе —
-- добавить к нему группу.
local function look(buf, row, col)
	local at = vim.inspect_pos(buf, row, col, {syntax = false, semantic_tokens = false})
	local groups = {}
	for _, x in ipairs(at.treesitter) do table.insert(groups, {x.hl_group, 100}) end
	for _, x in ipairs(at.extmarks) do
		if x.opts.hl_group then table.insert(groups, {x.opts.hl_group, x.opts.priority or 0}) end
	end
	local out = {}
	local function add(name)
		for k, v in pairs(api.nvim_get_hl(0, {name = name, link = false})) do out[k] = v end
	end
	for i, g in ipairs(groups) do g[3] = i end
	table.sort(groups, function(a, b) return a[2] < b[2] or (a[2] == b[2] and a[3] < b[3]) end)
	for _, g in ipairs(groups) do add(g[1]) end
	return out, add
end

-- marked — выделен ли байт col строки l (с 1).
local function marked(l, col)
	local mode = fn.mode():gsub('s', 'v'):gsub('S', 'V')
	if mode ~= 'v' and mode ~= 'V' then return false end
	local a, b = fn.getpos('v'), fn.getpos('.')
	if a[2] > b[2] or (a[2] == b[2] and a[3] > b[3]) then a, b = b, a end
	if l < a[2] or l > b[2] then return false end
	if mode == 'V' then return true end
	local last = vim.o.selection == 'exclusive' and b[3] - 1 or b[3]
	return (l > a[2] or col + 1 >= a[3]) and (l < b[2] or col + 1 <= last)
end

-- shown — видимые клетки строки l рядом со столбцом skip: {знак, байт}; у
-- второй половины широкого знак — ''. Скрытых знаков в списке нет. Второе —
-- номер первой клетки не левее skip.
local function shown(win, buf, l, s, skip, width)
	local hide = {}
	for _, m in ipairs(api.nvim_buf_get_extmarks(buf, -1, {l - 1, 0}, {l - 1, -1}, {details = true})) do
		if m[4].conceal == '' and m[4].end_col then hide[m[3]] = math.max(hide[m[3]] or 0, m[4].end_col) end
	end
	local col = fn.virtcol2col(win, l, math.max(skip - 2 * width, 0) + 1) - 1
	local start = fn.virtcol2col(win, l, skip + 1) - 1
	local out, at, till = {}, nil, 0
	while col >= 0 and col < #s and #out < 5 * width do
		if col >= start and not at then at = #out + 1 end
		till = math.max(till, hide[col] or 0)
		local ch = s:match('^[%z\1-\127\194-\244][\128-\191]*', col + 1) or s:sub(col + 1, col + 1)
		-- Знак, который накладывается (ударение), — вместе со своим.
		while true do
			local more = s:match('^[\194-\244][\128-\191]*', col + #ch + 1)
			if not more or fn.strdisplaywidth(more) > 0 then break end
			ch = ch .. more
		end
		if col >= till then
			if ch == '\t' then
				local v = fn.virtcol({l, col + 1}, 1, win)
				for _ = v[1], v[2] do table.insert(out, {' ', col}) end
			else
				table.insert(out, {ch, col})
				for _ = 2, fn.strdisplaywidth(ch) do table.insert(out, {'', col}) end
			end
		end
		col = col + #ch
	end
	return out, at or #out + 1
end

-- cells — клетки под «<<<»: {знак, вид}. Где Neovim перенёс строку, по
-- столбцам точно не узнать: скрытые знаки он учитывает по-своему. Поэтому
-- остаток строки читается с экрана и находится в тексте, а знаки — те, что
-- перед ним.
local function cells(win, buf, l, skip)
	local s = api.nvim_buf_get_lines(buf, l - 1, l, true)[1]
	local width = api.nvim_win_get_width(win) - fn.getwininfo(win)[1].textoff
	local place = fn.win_screenpos(win)
	local out = {}
	for _ = 1, math.min(fn.strdisplaywidth(s:match('^%s*')), CUT) do table.insert(out, {' ', {}}) end
	if #out == CUT then return out end -- всё — отступ переноса (breakindent)
	local text, at = shown(win, buf, l, s, skip, width)
	local rest, last = {}, 0
	for i = 1, width - CUT do
		rest[i] = fn.screenstring(place[1], place[2] + CUT + i - 1)
		if rest[i] ~= ' ' then last = i end
	end
	local from -- клетка текста, с которой начинается остаток
	for i = 1, last > 0 and #text - last + 1 or 0 do
		if not from or math.abs(i - at - CUT) < math.abs(from - at - CUT) then
			local same = true
			for k = 1, last do
				local ch = text[i + k - 1][1]
				-- «<<<» закрыло левую половину широкого знака: от него — пустая клетка.
				if ch ~= rest[k] and not (k == 1 and ch == '') then same = false break end
			end
			if same then from = i end
		end
	end
	from = (from or at + CUT - #out) - (CUT - #out)
	local cur = win == api.nvim_get_current_win()
	local to = from + CUT - #out - 1
	if text[to + 1] and text[to + 1][1] == '' then to = to + 1 end
	for i = from, to do
		local c = text[i]
		local hl, add = {}, nil
		if c then
			hl, add = look(buf, l - 1, c[2])
			if cur and marked(l, c[2]) then add('Visual') end
		end
		table.insert(out, {c and c[1] or ' ', hl})
	end
	return out
end

-- Во время перерисовки: какие окна разрезают абзац; в её конце, когда строки
-- уже нарисованы, — что под «<<<».
local cut = {}
api.nvim_set_decoration_provider(api.nvim_create_namespace('lagezentrum_topcut'), {
	on_win = function(_, win, buf, top)
		if not vim.wo[win].smoothscroll then return end
		local skip = api.nvim_win_call(win, fn.winsaveview).skipcol
		cut[win] = skip > 0 and {buf, top + 1, skip} or nil
	end,
	on_end = function()
		for win, c in pairs(cut) do
			local ok, list = pcall(cells, win, unpack(c))
			if ok then
				local at = api.nvim_win_get_position(win)
				vim.rpcnotify(0, 'lagezentrum', 'topcut', at[1], at[2], list)
			end
		end
		cut = {}
	end,
})
