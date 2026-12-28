-- title.lua — название и факты над текстом заметки и журнала (title.go). Это не
-- строки файла: Neovim оставляет над первой строкой текста пустые, курсор туда не
-- встаёт, а листаются они вместе с текстом. Каждая помечена, что в ней (hl), —
-- по меткам Lagezentrum рисует на их месте название, факты и свойства.
--
-- Строки в начале файла, которые там уже показаны, не видны: свойства (--- … ---) и
-- первый заголовок #, если он повторяет имя файла. В write ↑ с первой строки текста
-- открывает их, курсор ушёл — они снова спрятаны. Свойства журнала прячет bericht.lua.
local api, fn = vim.api, vim.fn
local ns = api.nvim_create_namespace('lagezentrum_title')
local on, shown = ... -- показывать ли название (тесты смотрят на один текст); какие свойства (noteprops.go)
if type(shown) ~= 'table' then shown = {roots = {}, all = {}, own = {}} end
local BLANK, FACTS, RULE, PROPS, NAME = 0, 1, 2, 3, 16 -- PROPS + номер строки блока свойств, NAME + названия
local PROPW, GAP = 24, 4 -- столбец блока свойств и место между ними (PropW, FactGap)
local NAMES = 16 -- больше строк под название нет
local HEAD = 300 -- длиннее свойства не ищем
local big = 0 -- во сколько раз название крупнее текста; 0 — картинок нет
local writing = false
local opened = {} -- буферы, где спрятанное сейчас открыто
local plain = {} -- и где свойства с ошибкой: они видны всегда (буфер → их текст)
local placed = {} -- буфер → {строка, под которой стоят наши, сколько их}

local function is(buf) return on and vim.bo[buf].filetype == 'markdown' and vim.bo[buf].buftype == '' end
local function journal(buf) return api.nvim_buf_get_name(buf):lower():match('%.brht$') ~= nil end
local function named(buf) return (fn.fnamemodify(api.nvim_buf_get_name(buf), ':t'):gsub('%.[mM][dD]$', ''):gsub('%.[bB][rR][hH][tT]$', '')) end

-- shows — сколько свойств из строк list видно над текстом файла name: имена и значения
-- здесь читаются приблизительно, сами значения рисует Lagezentrum.
local function shows(name, list, brht)
	local own = {}
	for _, root in ipairs(shown.roots) do
		if name:sub(1, #root + 1) == root .. '/' then own = shown.own[name:sub(#root + 2)] or own end
	end
	local n, now, full = 0, nil, false
	local function done()
		if now and full and not (brht and (now == 'time' or now == 'separator')) then
			local here = own[now]
			if here == nil then here = shown.all[now] end
			if here then n = n + 1 end
		end
	end
	for _, l in ipairs(list) do
		local key, value = l:match('^"(.-)"%s*:(.*)$')
		if key then key = key:gsub('\\(.)', '%1') else key, value = l:match("^'(.-)'%s*:(.*)$") end
		if not key then
			key, value = l:match('^([^%s#%-"\'].-)%s*:(%s.*)$')
			if not key then key, value = l:match('^([^%s#%-"\'].-)%s*:()$'), '' end
		end
		if key then
			done()
			now, value = key, vim.trim(value)
			full = value ~= '' and value ~= '""' and value ~= "''" and value ~= '[]' and value ~= '~' and value:lower() ~= 'null' and value:sub(1, 1) ~= '#'
		elseif l:match('%S') and not l:match('^#') then
			full = full or l:match('^%s*%-?%s*[^%s%-]') ~= nil
		end
	end
	done()
	return n
end

-- head — что в начале буфера: hide — сколько строк там прятать, props — свойства
-- текстом (без ---), shows — сколько из них видно над текстом, gap — за ними пустая
-- строка.
local cache = {}
local function head(buf)
	local tick, name = api.nvim_buf_get_changedtick(buf), api.nvim_buf_get_name(buf)
	local c = cache[buf]
	if c and c.tick == tick and c.name == name then return c end
	local lines = api.nvim_buf_get_lines(buf, 0, HEAD, false)
	c = {tick = tick, name = name, hide = 0, props = '', shows = 0}
	local from = 0
	if (lines[1] or ''):match('^%-%-%-%s*$') then
		for i = 2, #lines do
			if lines[i]:match('^%-%-%-%s*$') or lines[i]:match('^%.%.%.%s*$') then
				from = i
				break
			end
		end
		local list = {unpack(lines, 2, from - 1)}
		c.props = table.concat(list, '\n')
		c.shows = shows(name, list, journal(buf))
	end
	if journal(buf) then
		c.hide = lagezentrum_block_top(buf)
	else
		if plain[buf] == c.props then from, c.shows = 0, 0 else plain[buf] = nil end
		c.hide = from
		for i = from + 1, #lines do
			if lines[i]:match('%S') then
				local text = lines[i]:match('^#%s+(.-)%s*#*%s*$')
				if text and fn.tolower(text) == fn.tolower(named(buf)) then c.hide = i end
				break
			end
		end
		if c.hide >= api.nvim_buf_line_count(buf) then c.hide = 0 end -- кроме них ничего нет
	end
	c.gap = not (lines[c.hide + 1] or '%'):match('%S') and api.nvim_buf_line_count(buf) > c.hide + 1
	cache[buf] = c
	return c
end

-- plan — какие строки поставить над текстом в окне win: их метки.
local function plan(win, buf)
	local h = head(buf)
	local info = fn.getwininfo(win)[1]
	local w, room = info.width - info.textoff, info.height - 3
	local n
	if big > 0 then
		n = 2 * lagezentrum_wrap(named(buf), math.max(math.floor(w / big), 1))
	else
		n = lagezentrum_wrap(named(buf), w)
	end
	n = math.min(math.max(n, 1), NAMES)
	local out = {BLANK}
	for i = 0, n - 1 do table.insert(out, NAME + i) end
	local gap = opened[buf] or not h.gap -- у текста есть своя пустая строка
	local block = {}
	if h.shows > 0 then
		local per = math.max(math.floor((w + GAP) / (PROPW + GAP)), 1)
		for i = 1, math.min(math.ceil(h.shows / per), NAME - PROPS) do block[i] = PROPS + i - 1 end
		table.insert(block, RULE)
	end
	for _, more in ipairs({{BLANK, FACTS, RULE}, block}) do
		if #out + #more + 1 > room then break end
		vim.list_extend(out, more)
	end
	if gap then table.insert(out, BLANK) end
	return #out <= room and out or {}
end

local told = {}
-- place — поставить строки над текстом буфера окна win; ответ — первая видимая
-- строка текста (с 0) и сколько строк над ней.
local function place(win)
	local buf = api.nvim_win_get_buf(win)
	if not is(buf) then
		if placed[buf] then
			placed[buf] = nil
			api.nvim_buf_clear_namespace(buf, ns, 0, -1)
		end
		return
	end
	local h, list = head(buf), plan(win, buf)
	local at = opened[buf] and 0 or h.hide
	local sig = at .. ':' .. table.concat(list, ' ')
	local p = placed[buf]
	local mark = p and api.nvim_buf_get_extmark_by_id(buf, ns, 1, {})
	local cover = p and api.nvim_buf_get_extmark_by_id(buf, ns, 2, {details = true})
	local covers = at > 0 and not journal(buf) and at or 0
	if not p or p.sig ~= sig or (#list > 0 and mark[1] ~= at) or (covers > 0 and (cover[1] ~= 0 or cover[3].end_row ~= covers - 1)) then
		api.nvim_buf_clear_namespace(buf, ns, 0, -1)
		if covers > 0 then api.nvim_buf_set_extmark(buf, ns, 0, 0, {id = 2, end_row = covers - 1, conceal_lines = '', undo_restore = false}) end
		if #list > 0 then
			local rows = {}
			for i, code in ipairs(list) do rows[i] = {{' ', 'LagezentrumTitle' .. code}} end
			api.nvim_buf_set_extmark(buf, ns, at, 0, {id = 1, virt_lines = rows, virt_lines_above = true, undo_restore = false})
		end
	end
	-- Рамка таблицы над первой строкой текста (notetable.lua) листается вместе с нашими.
	local n = #list + (#list > 0 and lagezentrum_table_above(buf, at) or 0)
	placed[buf] = {sig = sig, at = at, n = n, was = p and p.n or 0}
	local text = h.name .. '\n' .. h.props
	if told[buf] ~= text then
		told[buf] = text
		vim.rpcnotify(0, 'lagezentrum', 'title', h.name, h.props)
	end
	return at, #list
end

-- show — окно win у начала файла: строки над текстом видны. Neovim показывает их,
-- только пока они заняты местом (topfill), а спрятанные строки считает верхними.
-- whole — видны целиком.
local function show(win, whole)
	local buf = api.nvim_win_get_buf(win)
	local p = placed[buf]
	if not p then return end
	api.nvim_win_call(win, function()
		local v = fn.winsaveview()
		if v.topline > p.at + 1 or v.topline == p.at + 1 and (v.skipcol > 0 or v.topfill == p.n) then return end
		if v.topline <= p.at or whole or v.topfill > p.n or p.was ~= p.n and v.topfill == p.was then
			fn.winrestview({topline = p.at + 1, topfill = p.n, skipcol = 0})
		end
	end)
end

-- keep — курсор на спрятанной строке: в write открыть их, в read — вернуть на текст.
local function keep(buf)
	local h, row = head(buf), fn.line('.') - 1
	if journal(buf) then return end -- там курсор ведёт bericht.lua
	if row >= h.hide then
		opened[buf] = nil
	elseif not opened[buf] then
		if writing then
			opened[buf] = true
		else
			api.nvim_win_set_cursor(0, {h.hide + 1, 0})
			lagezentrum_cursor() -- init.lua: о прежнем месте уже сказано
		end
	end
end

local function update(whole)
	local win = api.nvim_get_current_win()
	local buf = api.nvim_win_get_buf(win)
	if is(buf) then keep(buf) end
	local at = place(win)
	if at then show(win, whole or fn.line('.') - 1 == at) end
end

-- lagezentrum_first — первая строка текста (с 1): выше неё курсор не уводит Ctrl+Home.
function _G.lagezentrum_first()
	local buf = api.nvim_get_current_buf()
	return is(buf) and not opened[buf] and not journal(buf) and head(buf).hide + 1 or 1
end

-- lagezentrum_covered — над строкой row (с 0) спрятанное: Backspace в её начале не
-- приклеивает её к свойствам, а открывает их.
function _G.lagezentrum_covered(row)
	local buf = api.nvim_get_current_buf()
	return is(buf) and not opened[buf] and not journal(buf) and row > 0 and row == head(buf).hide
end

function _G.lagezentrum_title_mode(write)
	writing = write
	if not write then opened = {} end
	update()
end

-- lagezentrum_title — name — во сколько раз название крупнее текста, 0 — картинок
-- нет.
function _G.lagezentrum_title(scale)
	big = scale
	for _, win in ipairs(api.nvim_tabpage_list_wins(0)) do
		if place(win) then show(win) end
	end
end

-- lagezentrum_shown — какие свойства видны над текстом, стало другим.
function _G.lagezentrum_shown(what)
	shown, cache = what, {}
	for _, win in ipairs(api.nvim_tabpage_list_wins(0)) do
		if place(win) then show(win) end
	end
end

-- lagezentrum_tell — сказать Lagezentrum о свойствах буфера ещё раз.
function _G.lagezentrum_tell(buf)
	told[buf] = nil
	update()
end

-- lagezentrum_plain — свойства файла path не разобрать: показать их текстом.
function _G.lagezentrum_plain(path, props)
	for _, buf in ipairs(api.nvim_list_bufs()) do
		if api.nvim_buf_is_loaded(buf) and api.nvim_buf_get_name(buf) == path and head(buf).props == props then
			plain[buf], cache[buf] = props, nil
			for _, win in ipairs(fn.win_findbuf(buf)) do
				local old = placed[buf]
				local top = old and fn.getwininfo(win)[1].topline <= old.at + 1
				place(win)
				if top then -- был виден верх файла — он теперь выше
					api.nvim_win_call(win, function() fn.winrestview({topline = 1, topfill = placed[buf].n, skipcol = 0}) end)
				end
			end
		end
	end
end

---------------------------------------------------------------- счёт

-- Слова и заголовки считаются в другом потоке: длинная заметка набор не задерживает.
local outlined = {} -- буфер → оглавление, о котором Lagezentrum знает (outline.go)
local info = {} -- буфер → {tick, heads = {{строка с 0, текст}…}}
local count = vim.uv.new_work(function(buf, tick, skip, brht, text)
	local words, heads, row, fence = 0, {}, 0, nil
	local fresh -- блок журнала начался, а текста ещё не было
	for l in (text .. '\n'):gmatch('(.-)\n') do
		local stamp = brht and l:match('^###### (%d%d%d%d%-%d%d%-%d%d %d%d:%d%d)%s*$')
		if stamp then
			fence, fresh = nil, true
			heads[#heads + 1] = row .. ' 0 ' .. stamp
		end
		if row >= skip and not stamp then
			local f = l:match('^%s*(```+)') or l:match('^%s*(~~~+)')
			if fence then
				if f and f:sub(1, 1) == fence:sub(1, 1) and #f >= #fence then fence = nil end
			elseif f then
				fence = f
			else
				local marks, h = l:match('^(#+)%s+(.-)%s*#*%s*$')
				if marks and #marks <= 6 and h ~= '' then
					heads[#heads + 1] = row .. (fresh and ' 8 ' or ' ' .. #marks .. ' ') .. h
					fresh = nil
				end
			end
			if fresh and not f and l:find('%S') then
				local cut = #l > 400 and l:sub(1, 400):gsub('[\192-\255][\128-\191]*$', '') or l
				heads[#heads + 1] = row .. ' 9 ' .. cut
				fresh = nil
			end
			for w in l:gmatch('%S+') do
				if w:find('[%w\195-\225\227-\244]') then words = words + 1 end
			end
		end
		row = row + 1
	end
	return buf, tick, words, table.concat(heads, '\n')
end, vim.schedule_wrap(function(buf, tick, words, heads)
	if not api.nvim_buf_is_valid(buf) then return end
	local list = {}
	for row, kind, text in heads:gmatch('(%d+) (%d) ([^\n]*)') do
		if kind ~= '0' and kind ~= '9' then table.insert(list, {tonumber(row), text}) end
	end
	info[buf] = {tick = tick, heads = list}
	if outlined[buf] ~= heads then
		outlined[buf] = heads
		vim.rpcnotify(0, 'lagezentrum', 'outline', api.nvim_buf_get_name(buf), heads)
	end
	vim.rpcnotify(0, 'lagezentrum', 'words', api.nvim_buf_get_name(buf), words)
	if buf == api.nvim_get_current_buf() then lagezentrum_cursor() end
end))
local function recount(buf)
	if not is(buf) then return end
	local tick = api.nvim_buf_get_changedtick(buf)
	if info[buf] and info[buf].tick == tick then
		return
	end
	local h = head(buf)
	count:queue(buf, tick, h.hide, journal(buf), table.concat(api.nvim_buf_get_lines(buf, 0, -1, true), '\n'))
end

-- lagezentrum_where — сколько пройдено (в процентах; -1 — неизвестно), в каком разделе
-- курсор и в какой строке файла (с 0).
function _G.lagezentrum_where()
	local buf = api.nvim_get_current_buf()
	local row = fn.line('.') - 1
	if not is(buf) then return -1, '', row end
	local from = head(buf).hide
	local n = api.nvim_buf_line_count(buf) - from - 1
	local part = n > 0 and math.floor(100 * math.max(row - from, 0) / n + 0.5) or 100
	local heads = info[buf] and info[buf].heads or {}
	local lo, hi = 0, #heads -- последний заголовок не ниже курсора
	while lo < hi do
		local mid = math.ceil((lo + hi) / 2)
		if heads[mid][1] <= row then lo = mid else hi = mid - 1 end
	end
	return part, heads[lo] and heads[lo][2] or '', row
end

-- lagezentrum_jump — курсор — к заголовку в строке row (с 0) или, если есть stamp, к блоку
-- журнала с этим временем. Текст могли сменить после счёта — ищется ближайший такой же.
-- Раздел встаёт наверх, но ниже конца текста не листается.
function _G.lagezentrum_jump(row, stamp)
	local win, buf = api.nvim_get_current_win(), api.nvim_get_current_buf()
	local text
	for _, h in ipairs(info[buf] and info[buf].heads or {}) do
		if h[1] == row then text = h[2] end
	end
	local function same(l)
		if stamp ~= '' then return l == '###### ' .. stamp end
		return l:match('^#+%s+(.-)%s*#*%s*$') == text
	end
	local lines = api.nvim_buf_get_lines(buf, 0, -1, true)
	local to
	for d = 0, #lines do
		for _, i in ipairs({row + 1 - d, row + 1 + d}) do
			if not to and lines[i] and same(lines[i]) then to = i end
		end
		if to then break end
	end
	if not to then return end
	_G.lagezentrum_jump_go = function()
		api.nvim_win_set_cursor(win, {#lines, 0})
		vim.cmd('noautocmd normal! zb')
		local last = fn.line('w0')
		local at = stamp ~= '' and math.min(to + 1, #lines) or to
		api.nvim_win_set_cursor(win, {at, stamp == '' and #lines[to]:match('^#+%s+') or 0})
		fn.winrestview({topline = math.min(to, last), topfill = 0, skipcol = 0})
		update()
	end
	if fn.mode():match('^[vVsS\22\19]') then -- выделение сначала снимается
		api.nvim_feedkeys(api.nvim_replace_termcodes('<Esc><Cmd>lua lagezentrum_jump_go()<CR>', true, true, true), 'ni', false)
	else
		lagezentrum_jump_go()
	end
end

-------------------------------------------------------------- события

local group = api.nvim_create_augroup('lagezentrum_title', {})
local function own(a) return a.buf == api.nvim_get_current_buf() end
api.nvim_create_autocmd({'BufWinEnter', 'FileType', 'BufFilePost'}, {group = group, callback = function(a)
	if a.event == 'BufFilePost' then -- имя новое: слова и оглавление Lagezentrum ждёт под ним
		if info[a.buf] then info[a.buf].tick = -1 end
		outlined[a.buf] = nil
	end
	if not own(a) then return end
	if is(a.buf) and not opened[a.buf] and fn.line('.') <= head(a.buf).hide then -- открыли: курсор — на текст
		if not journal(a.buf) then api.nvim_win_set_cursor(0, {head(a.buf).hide + 1, 0}) end
	end
	update()
	vim.schedule(function() if api.nvim_buf_is_valid(a.buf) then recount(a.buf) end end)
end})
api.nvim_create_autocmd({'CursorMoved', 'CursorMovedI', 'ModeChanged'}, {group = group, callback = function(a) if own(a) then update() end end})
api.nvim_create_autocmd('WinScrolled', {group = group, callback = function()
	for _, win in ipairs(api.nvim_tabpage_list_wins(0)) do show(win) end
end})
api.nvim_create_autocmd({'WinResized', 'VimResized', 'WinEnter'}, {group = group, callback = function()
	for _, win in ipairs(api.nvim_tabpage_list_wins(0)) do
		if place(win) then show(win) end
	end
end})
-- Файл в другой половине перечитали с диска: спрятанное там могло стать другим.
api.nvim_create_autocmd({'BufReadPost', 'FileChangedShellPost'}, {group = group, callback = function(a)
	if own(a) then return end
	vim.schedule(function()
		for _, win in ipairs(fn.win_findbuf(a.buf)) do
			if place(win) then show(win) end
		end
	end)
end})
local later = vim.uv.new_timer()
api.nvim_create_autocmd({'TextChanged', 'TextChangedI', 'TextChangedP'}, {group = group, callback = function(a)
	if not own(a) then return end
	update()
	later:stop()
	later:start(250, 0, vim.schedule_wrap(function() if api.nvim_buf_is_valid(a.buf) then recount(a.buf) end end))
end})
api.nvim_create_autocmd('BufWipeout', {group = group, callback = function(a)
	for _, t in ipairs({cache, opened, plain, placed, told, info, outlined}) do t[a.buf] = nil end
end})
