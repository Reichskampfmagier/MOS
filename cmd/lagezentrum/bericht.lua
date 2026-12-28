-- bericht.lua — журнал .brht (bericht.go): текст разбит на блоки, у каждого
-- своё время. Граница блока — строка «###### 2026-12-26 10:42» в самом тексте:
-- отмена, автосохранение и правка снаружи работают как у заметок. Курсор на
-- границу не встаёт, на экране вместо неё — разделитель (его рисует
-- Lagezentrum), а граница первого блока не видна вовсе.
local api, fn = vim.api, vim.fn
local ns = api.nvim_create_namespace('lagezentrum_bericht')
local MARK = '^###### (%d%d%d%d%-%d%d%-%d%d %d%d:%d%d)%s*$'

vim.filetype.add({extension = {brht = 'markdown'}})

local function is(buf)
	return vim.bo[buf].buftype == '' and api.nvim_buf_get_name(buf):lower():match('%.brht$') ~= nil
end

function _G.lagezentrum_now() return os.date('%Y-%m-%d %H:%M') end

-- Настройки журнала — в свойствах в начале файла (berichtset.go); первое значение
-- — по умолчанию, в файл оно не пишется. Свойства не видны, как и границы.
local PROPS = {time = {'time', 'date time', 'date'}, separator = {'line', 'gap'}}

-- props — сколько строк занимают свойства в начале lines и что в них: 0 — их нет.
local function props(lines)
	local got = {time = PROPS.time[1], separator = PROPS.separator[1]}
	if lines[1] ~= '---' then return 0, got end
	local found = {}
	for i = 2, #lines do
		local l = lines[i]
		if l:match('^%-%-%-%s*$') or l:match('^%.%.%.%s*$') then return i, vim.tbl_extend('force', got, found) end
		local key, value = l:match('^(%w+)%s*:%s*(.-)%s*$')
		value = value and (value:match('^"(.*)"$') or value:match("^'(.*)'$") or value)
		if PROPS[key] and vim.tbl_contains(PROPS[key], value) then found[key] = value end
	end
	return 0, got
end

-- marks — границы в буфере по порядку, {строка с 0, время}; at — время по строке;
-- head — сколько строк сверху — свойства, set — настройки; skip — строки, где
-- курсору не место.
local cache = {}
local function marks(buf)
	local tick = api.nvim_buf_get_changedtick(buf)
	local c = cache[buf]
	if c and c.tick == tick then return c end
	local lines = api.nvim_buf_get_lines(buf, 0, -1, true)
	c = {tick = tick, at = {}, skip = {}, n = #lines}
	c.head, c.set = props(lines)
	for i = 0, c.head - 1 do c.skip[i] = true end
	for i, l in ipairs(lines) do
		local t = i > c.head and l:byte(1) == 35 and l:match(MARK)
		if t then
			table.insert(c, {i - 1, t})
			c.at[i - 1], c.skip[i - 1] = t, true
		end
	end
	cache[buf] = c
	return c
end
api.nvim_create_autocmd('BufWipeout', {callback = function(a) cache[a.buf] = nil end})

-- lagezentrum_block_at — строка row (с 0) буфера buf — граница или свойство:
-- форматировать её нельзя (format.lua).
function _G.lagezentrum_block_at(buf, row)
	if buf == 0 then buf = api.nvim_get_current_buf() end
	return is(buf) and marks(buf).skip[row] ~= nil
end

-- lagezentrum_line — номер строки курсора без границ и свойств: их не видно.
function _G.lagezentrum_line()
	local l, buf = fn.line('.'), api.nvim_get_current_buf()
	if not is(buf) then return l end
	local b = marks(buf)
	local n = b.head
	for _, m in ipairs(b) do
		if m[1] < l then n = n + 1 end
	end
	return math.max(l - n, 1)
end

-- block — номер блока, где строка row, и его строки [from, to) вместе с границей;
-- 0 — текст до первой границы.
local function block(b, row)
	local i = 0
	while b[i + 1] and b[i + 1][1] <= row do i = i + 1 end
	return i, i > 0 and b[i][1] or b.head, b[i + 1] and b[i + 1][1] or b.n
end

local function blank(buf, from, to)
	for _, l in ipairs(api.nvim_buf_get_lines(buf, from, to, true)) do
		if l:match('%S') then return false end
	end
	return true
end

local function step() vim.cmd('let &g:undolevels = &g:undolevels') end -- отмена: дальше — отдельный шаг

--------------------------------------------------------------- курсор

local back = {left = true, up = true, wordleft = true, top = true, home = true, pageup = true}
-- lagezentrum_settle — курсор оказался на границе — идёт дальше, куда шёл: name —
-- движение (textkeys.lua) или nil, тогда сторона — up.
function _G.lagezentrum_settle(name, up)
	local buf = api.nvim_get_current_buf()
	if not is(buf) then return end
	local b, l = marks(buf), fn.line('.') - 1
	if not b.skip[l] then return end
	if name then up = back[name] end
	local function free(d)
		local r = l
		while r >= 0 and r < b.n do
			if not b.skip[r] then return r end
			r = r + d
		end
	end
	local to = free(up and -1 or 1)
	if not to then -- у края: первая строка текста или последняя
		to = free(up and 1 or -1)
		if to then api.nvim_win_set_cursor(0, {to + 1, up and 0 or #fn.getline(to + 1)}) end
		return
	end
	if name == 'up' or name == 'down' then -- тот же столбец на экране
		for _ = 1, 50 do
			if not b.skip[fn.line('.') - 1] then return end
			vim.cmd('noautocmd normal! ' .. (fn.mode():match('^[sS\19]') and '\7' or '') .. (up and 'gk' or 'gj') .. (fn.mode():match('^[sS\19]') and '\7' or ''))
		end
	end
	api.nvim_win_set_cursor(0, {to + 1, (name == 'left' or name == 'wordleft') and #fn.getline(to + 1) or 0})
end
local was = 0
api.nvim_create_autocmd({'CursorMoved', 'CursorMovedI', 'BufEnter'}, {callback = function(a)
	if a.buf ~= api.nvim_get_current_buf() then return end
	lagezentrum_settle(nil, a.event ~= 'BufEnter' and fn.line('.') < was)
	was = fn.line('.')
end})

---------------------------------------------------------------- блоки

-- lagezentrum_block — новый пустой блок с временем stamp (нет — сейчас) на своём
-- месте по времени. Блок с курсором и так пуст — новое время получает он.
function _G.lagezentrum_block(stamp)
	local buf = api.nvim_get_current_buf()
	if not is(buf) or not vim.bo[buf].modifiable then return end
	stamp = stamp or lagezentrum_now()
	local b = marks(buf)
	local i, from, to = block(b, fn.line('.') - 1)
	local empty = i > 0 and blank(buf, from + 1, to)
	local next -- перед какой границей встать
	for j, m in ipairs(b) do
		if not next and m[2] > stamp and not (empty and j == i) then next = j end
	end
	step()
	local line = '###### ' .. stamp
	local at
	if empty and (next == i + 1 or not next and i == #b) then -- место то же
		api.nvim_buf_set_lines(buf, from, to, true, {line, ''})
		at = from
	elseif i == 0 and #b == 0 and blank(buf, from, -1) then -- в файле ничего нет
		api.nvim_buf_set_lines(buf, from, -1, true, {line, ''})
		at = from
	else
		at = next and b[next][1] or b.n
		if empty then
			api.nvim_buf_set_lines(buf, from, to, true, {})
			if at > from then at = at - (to - from) end
		end
		api.nvim_buf_set_lines(buf, at, at, true, {line, ''})
	end
	api.nvim_win_set_cursor(0, {at + 2, 0})
	step()
end

-- lagezentrum_unblock — убрать границу row: её блок продолжает предыдущий. Пустой
-- блок уходит целиком: свой — курсор едет к соседу, у соседа время прежнее.
function _G.lagezentrum_unblock(row)
	local buf = api.nvim_get_current_buf()
	local b = marks(buf)
	local i, from, to = block(b, row)
	local l = fn.line('.') - 1
	step()
	if blank(buf, from + 1, to) and from > b.head then -- пустой: курсор — в конец того, что выше
		api.nvim_buf_set_lines(buf, from, to, true, {})
		api.nvim_win_set_cursor(0, {from, #fn.getline(from)})
	else
		local mine, f = block(b, l) -- пустой — тот, где курсор: стереть его, а не границу соседа
		if mine > 0 and mine < #b and blank(buf, f + 1, b[mine + 1][1]) then
			api.nvim_buf_set_lines(buf, f, b[mine + 1][1], true, {})
			api.nvim_win_set_cursor(0, {f + 2, 0})
		elseif from > b.head then
			local col = fn.col('.') - 1
			api.nvim_buf_set_lines(buf, from, from + 1, true, {})
			if l > from then api.nvim_win_set_cursor(0, {l, col}) end
		end
	end
	step()
end

local function here()
	local buf = api.nvim_get_current_buf()
	return is(buf) and vim.bo[buf].modifiable and marks(buf), fn.line('.') - 1, fn.col('.') - 1
end
local map = vim.keymap.set
-- Слева — клавиша, справа — что она делает не у края блока: Ctrl+Backspace
-- стирает слово (tabs.go), и это назначение здесь заменяется.
for key, plain in pairs({
	['<BS>'] = '<BS>', ['<S-BS>'] = '<S-BS>', ['<C-BS>'] = '<C-w>', ['<M-BS>'] = '<M-BS>',
	['<C-h>'] = '<C-h>', ['<C-w>'] = '<C-w>', ['<C-u>'] = '<C-u>',
}) do
	map('i', key, function() -- в самом начале блока
		local b, l, c = here()
		if c == 0 and lagezentrum_covered(l) then return "<Cmd>lua lagezentrum_move('left')<CR>" end -- title.lua
		if c == 0 and lagezentrum_in_table(l - 1) then return ('<Cmd>lua lagezentrum_table_into(%d)<CR>'):format(l - 1) end -- notetable.lua
		if not b or c > 0 or not b.skip[l - 1] then return plain end
		if not b.at[l - 1] then return '' end -- выше — свойства
		return ('<Cmd>lua lagezentrum_unblock(%d)<CR>'):format(l - 1)
	end, {expr = true})
end
for _, key in ipairs({'<Del>', '<C-Del>', '<S-Del>'}) do
	map('i', key, function() -- в самом конце блока
		local b, l, c = here()
		if c >= #fn.getline('.') and lagezentrum_in_table(l + 1) then return ('<Cmd>lua lagezentrum_table_into(%d)<CR>'):format(l + 1) end
		if not b or not b.at[l + 1] or c < #fn.getline('.') then return key end
		return ('<Cmd>lua lagezentrum_unblock(%d)<CR>'):format(l + 1)
	end, {expr = true})
end
map('i', '<C-CR>', function() return here() and '<Cmd>lua lagezentrum_block()<CR>' or '<C-CR>' end, {expr = true})
map('s', '<C-CR>', function() return here() and '<Esc><Cmd>lua lagezentrum_block()<CR>' or '<C-CR>' end, {expr = true})

------------------------------------------------------------------ вид

-- lagezentrum_block_top — сколько строк в начале журнала не видно (title.lua).
function _G.lagezentrum_block_top(buf)
	local b = marks(buf)
	return b.at[b.head] and b.head + 1 or b.head
end

-- hide — свойства и граница первого блока не видны: над ней ничего нет, и разделять
-- нечего. Настройки сменились — о них узнаёт Lagezentrum: до кадра, где они видны.
local sent = {}
local function hide(buf)
	if not is(buf) then return end
	local b = marks(buf)
	api.nvim_buf_clear_namespace(buf, ns, 0, -1)
	local last = b.at[b.head] and b.head or b.head - 1
	if last >= 0 then api.nvim_buf_set_extmark(buf, ns, 0, 0, {end_row = last, conceal_lines = ''}) end
	local name = api.nvim_buf_get_name(buf)
	local sig = table.concat({name, b.set.time, b.set.separator}, '\n')
	if sent[buf] ~= sig then
		sent[buf] = sig
		vim.rpcnotify(0, 'lagezentrum', 'props', name, b.set.time, b.set.separator)
	end
end
api.nvim_create_autocmd('BufWipeout', {callback = function(a) sent[a.buf] = nil end})
api.nvim_create_autocmd('BufFilePost', {callback = function(a) hide(a.buf) end})

-- room — у каждого блока есть хотя бы пустая строка: иначе курсору в нём негде
-- встать.
local function room(buf, before)
	local b = marks(buf)
	if b.head == b.n then
		before()
		api.nvim_buf_set_lines(buf, b.n, b.n, true, {''})
	end
	for i = #b, 1, -1 do
		local r = b[i][1]
		if r + 1 == b.n or b.at[r + 1] then
			before()
			api.nvim_buf_set_lines(buf, r + 1, r + 1, true, {''})
		end
	end
end

-- first — файл открыли. В пустом — сразу первый блок. Файл этим не правлен: на
-- диск это ляжет с первой буквой, а отменять в нём нечего (born.go).
local function first(buf)
	if not is(buf) then return end
	local can, levels = vim.bo[buf].modifiable, vim.bo[buf].undolevels
	vim.bo[buf].modifiable, vim.bo[buf].undolevels = true, -1
	if api.nvim_buf_line_count(buf) == 1 and api.nvim_buf_get_lines(buf, 0, 1, true)[1] == '' then
		api.nvim_buf_set_lines(buf, 0, -1, true, {'###### ' .. lagezentrum_now(), ''})
	end
	room(buf, function() end)
	vim.bo[buf].modifiable, vim.bo[buf].undolevels, vim.bo[buf].modified = can, levels, false
end
api.nvim_create_autocmd({'BufReadPost', 'BufNewFile'}, {callback = function(a) first(a.buf) end})
api.nvim_create_autocmd({'BufWinEnter', 'BufReadPost'}, {callback = function(a)
	hide(a.buf)
	if a.buf == api.nvim_get_current_buf() then lagezentrum_settle() end
end})
api.nvim_create_autocmd({'TextChanged', 'TextChangedI', 'TextChangedP'}, {callback = function(a)
	local buf = a.buf
	if not is(buf) then return end
	if vim.bo[buf].modifiable then room(buf, function() pcall(vim.cmd, 'undojoin') end) end
	hide(buf)
	lagezentrum_settle()
end})

-- Во время перерисовки: клетки границ помечаются — по метке их узнаёт
-- Lagezentrum, — и для каждого окна сообщается время блока у его верхнего края:
-- самой границы на экране может уже не быть.
local told = {}
api.nvim_set_decoration_provider(ns, {
	on_win = function(_, win, buf, top)
		local mine, stamp = is(buf), false
		if mine then
			local b = marks(buf)
			while b.skip[top] and top <= b.head do top = top + 1 end
			local i = block(b, top)
			stamp = i > 0 and b[i][2] or ''
		end
		local col = api.nvim_win_get_position(win)[2]
		local sig = ('%d %s'):format(col, tostring(stamp))
		if told[win] ~= sig then
			told[win] = sig
			vim.rpcnotify(0, 'lagezentrum', 'block', col, stamp)
		end
		return mine
	end,
	on_line = function(_, _, buf, row)
		if marks(buf).at[row] then
			api.nvim_buf_set_extmark(buf, ns, row, 0, {
				end_col = #api.nvim_buf_get_lines(buf, row, row + 1, true)[1],
				hl_group = 'LagezentrumBlock', priority = 300, ephemeral = true,
			})
		end
	end,
})

--------------------------------------------------------------- время

-- enter — курсор — в начало блока i (0 — текст без времени), и его время
-- открывается для ввода (berichttime.go). Кадр с курсором на новом месте уходит
-- раньше: поле рисуется у его блока.
local function enter(buf, i)
	local b = marks(buf)
	local m = b[i]
	local row = m and m[1] or -1
	api.nvim_win_set_cursor(0, {(m and row or b.head - 1) + 2, 0})
	vim.cmd('redraw')
	vim.rpcnotify(0, 'lagezentrum', 'stamp', api.nvim_buf_get_name(buf), row, m and m[2] or '')
end

-- lagezentrum_stamp — ← в самом начале блока; false — курсор не там.
function _G.lagezentrum_stamp()
	local b, l, c = here()
	if not b or c > 0 or l > 0 and not b.skip[l - 1] then return false end
	enter(api.nvim_get_current_buf(), (block(b, l)))
	return true
end

-- lagezentrum_stamp_at — щелчок по времени в строке row (с 0) окна, которое
-- начинается со столбца col.
function _G.lagezentrum_stamp_at(row, col)
	for _, win in ipairs(api.nvim_tabpage_list_wins(0)) do
		local buf = api.nvim_win_get_buf(win)
		if api.nvim_win_get_config(win).relative == '' and api.nvim_win_get_position(win)[2] == col and is(buf) and vim.bo[buf].modifiable then
			local b = marks(buf)
			local i = block(b, fn.line('w0', win) - 1)
			while b[i + 1] and b[i + 1][1] < fn.line('w$', win) do
				local at = fn.screenpos(win, b[i + 1][1] + 2, 1).row
				if at == 0 or at > row + 1 then break end
				i = i + 1
			end
			api.nvim_set_current_win(win)
			_G.lagezentrum_stamp_go = function() enter(buf, i) end
			if fn.mode():match('^[vVsS\22\19]') then -- выделение сначала снимается
				api.nvim_feedkeys(api.nvim_replace_termcodes('<Esc><Cmd>lua lagezentrum_stamp_go()<CR>', true, true, true), 'ni', false)
			else
				lagezentrum_stamp_go()
			end
			return
		end
	end
end

-- lagezentrum_restamp — у блока с границей в строке row (-1 — у текста без
-- времени) теперь время stamp вместо was. Блоки стоят по времени: он переезжает,
-- среди равных порядок прежний. Одна замена строк — один шаг отмены.
function _G.lagezentrum_restamp(row, was, stamp)
	local buf = api.nvim_get_current_buf()
	local b = is(buf) and vim.bo[buf].modifiable and marks(buf)
	if not b or (row < 0 and b.at[b.head]) or (row >= 0 and b.at[row] ~= was) then
		vim.rpcnotify(0, 'lagezentrum', 'stale') -- текст успели сменить снаружи
		return
	end
	local i, from, to = block(b, row)
	local body = api.nvim_buf_get_lines(buf, i > 0 and from + 1 or from, to, true)
	table.insert(body, 1, '###### ' .. stamp)
	local at = from -- перед какой строкой встать
	local prev, next = b[i - 1], b[i + 1]
	if prev and prev[2] > stamp or next and next[2] < stamp then
		at = b.n
		for j, m in ipairs(b) do
			if j ~= i and (m[2] > stamp or m[2] == stamp and j > i) then
				at = m[1]
				break
			end
		end
	end
	step()
	if at <= from then
		vim.list_extend(body, api.nvim_buf_get_lines(buf, at, from, true))
		api.nvim_buf_set_lines(buf, at, to, true, body)
	else
		local lines = api.nvim_buf_get_lines(buf, to, at, true)
		vim.list_extend(lines, body)
		api.nvim_buf_set_lines(buf, from, at, true, lines)
		at = from + at - to
	end
	hide(buf)
	api.nvim_win_set_cursor(0, {at + 2, 0})
	step()
end

----------------------------------------------------------- настройки

-- keep — выполнить f, которая меняет только строки над текстом: курсор и то, что
-- видно, остаются на месте.
local function keep(f)
	local view, n = fn.winsaveview(), api.nvim_buf_line_count(0)
	f()
	local d = api.nvim_buf_line_count(0) - n
	view.lnum = math.max(view.lnum + d, 1)
	view.topline = view.topline > 1 and math.max(view.topline + d, 1) or 1
	fn.winrestview(view)
	lagezentrum_settle()
end

-- lagezentrum_prop — выбрать значение value настройки key. Чужие свойства файла
-- остаются, а не осталось никаких — нет и пустых «---».
function _G.lagezentrum_prop(key, value)
	local buf = api.nvim_get_current_buf()
	if not is(buf) or not vim.bo[buf].modifiable then return end
	local b = marks(buf)
	local head = {}
	for _, l in ipairs(b.head > 0 and api.nvim_buf_get_lines(buf, 1, b.head - 1, true) or {}) do
		if l:match('^(%w+)%s*:') ~= key then table.insert(head, l) end
	end
	if value ~= PROPS[key][1] then table.insert(head, key .. ': ' .. value) end
	if #head > 0 then
		table.insert(head, 1, '---')
		table.insert(head, '---')
	end
	step()
	keep(function() api.nvim_buf_set_lines(buf, 0, b.head, true, head) end)
	hide(buf)
	step()
end

-- lagezentrum_props — свойства файла name (заметки или журнала): вместо old (без ---) —
-- строки new, вместе с ---. Там уже другое — ничего не меняется (propedit.go).
function _G.lagezentrum_props(name, old, new)
	local buf = api.nvim_get_current_buf()
	local lines = api.nvim_buf_get_lines(buf, 0, -1, true)
	local n = props(lines)
	if fn.fnamemodify(api.nvim_buf_get_name(buf), ':t') ~= name or not vim.bo[buf].modifiable
		or table.concat(lines, '\n', 2, math.max(n - 1, 1)) ~= old then
		vim.rpcnotify(0, 'lagezentrum', 'staleprops')
		lagezentrum_tell(buf) -- title.lua
		return
	end
	step()
	keep(function() api.nvim_buf_set_lines(buf, 0, n, true, new) end)
	hide(buf)
	step()
	lagezentrum_tell(buf)
end

-- lagezentrum_undo_props — отмена cmd, если она меняет только свойства, оставляет
-- курсор на месте; ответ — так ли это было. old — строки до неё.
function _G.lagezentrum_undo_props(old, cmd)
	local buf = api.nvim_get_current_buf()
	if vim.bo[buf].filetype ~= 'markdown' or fn.line('.') <= (props(old)) then return false end
	local view = fn.winsaveview()
	vim.cmd('silent ' .. cmd)
	local new = api.nvim_buf_get_lines(0, 0, -1, true)
	local i, j = #old, #new
	while i > 0 and j > 0 and old[i] == new[j] do i, j = i - 1, j - 1 end
	if i == 0 and j == 0 or i > (props(old)) or j > (props(new)) then return true, false end
	local d = #new - #old
	view.lnum = math.max(view.lnum + d, 1)
	view.topline = view.topline > 1 and math.max(view.topline + d, 1) or 1
	fn.winrestview(view)
	lagezentrum_settle()
	return true, true
end
