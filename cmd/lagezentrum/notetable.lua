-- notetable.lua — таблицы Markdown в тексте (notetable.go). Их строки остаются
-- строками Neovim, но целиком скрыты: каждая занимает на экране ровно одну, и на ней
-- метка «таблица:строка» — по ней Lagezentrum рисует поверх. Рамка сверху и снизу —
-- строки не из файла (virt_lines) с метками «таблица:t» и «таблица:b».
--
-- Строку таблицы под курсором знает Neovim, ячейку — Lagezentrum: он забирает себе
-- клавиши, пока курсор здесь. Клавиша, которую послали раньше, чем он это узнал,
-- до текста не доходит, а возвращается ему (stray).
local api, fn = vim.api, vim.fn
local ns = api.nvim_create_namespace('lagezentrum_notetable')
local bufs = {} -- буфер → {list = {{id, first — с 0, last, lines}…}, fence — строки ```, dirty}
local nextId, seq = 1, 0 -- seq — последняя просьба Lagezentrum, которую выполнили

local function is(buf) return api.nvim_buf_is_valid(buf) and vim.bo[buf].filetype == 'markdown' and vim.bo[buf].buftype == '' end
local function visual() return fn.mode():match('^[vVsS\22\19]') ~= nil end
local function getline(buf, row) return api.nvim_buf_get_lines(buf, row, row + 1, false)[1] end

---------------------------------------------------------------- разбор

-- bars — сколько в строке ячеек; nil — черты «|» нет. «\|» — просто знак.
local function bars(l)
	if not l:find('|', 1, true) then return end
	l = l:gsub('\\.', 'xx'):gsub('%s+$', '')
	local n = select(2, l:gsub('|', ''))
	if n == 0 then return end
	if l:match('^%s*|') then n = n - 1 end
	if l:sub(-1) == '|' and l:match('^%s*(.*)') ~= '|' then n = n - 1 end
	return n + 1
end
-- rule — строка чёрточек под заголовком: сколько в ней столбцов.
local function rule(l)
	if not l:match('^ ? ? ?[|:-][|:%- \t]*$') then return end
	local n = bars(l)
	if not n then return end
	for c in (l:gsub('^%s*|', ''):gsub('|%s*$', '') .. '|'):gmatch('([^|]*)|') do
		if not c:match('^%s*:?%-+:?%s*$') then return end
	end
	return n
end
-- row — строка может быть строкой таблицы: не код, не цитата, не заголовок, не список.
local function row(l)
	return not l:match('^    ') and not l:match('^%s*\t') and not l:match('^%s*[#>]') and not l:match('^%s*[-*+]%s')
		and not l:match('^%s*%d+[.)]%s') and bars(l) or nil
end
local function fence(l) return l:match('^%s*(```+)') or l:match('^%s*(~~~+)') end

-- scan — таблицы среди строк lines: {первая, последняя} с 0; строки, где
-- открывается или закрывается код; и где текст не для таблиц — свойства и код.
local function scan(lines)
	local out, fences, i, open, from = {}, {}, 1, nil, nil
	local other = {}
	if lines[1] == '---' then -- свойства
		for k = 2, math.min(#lines, 300) do
			if lines[k]:match('^%-%-%-%s*$') or lines[k]:match('^%.%.%.%s*$') then i = k + 1 table.insert(other, {0, k - 1}) break end
		end
	end
	while i <= #lines do
		local l = lines[i]
		local f = fence(l)
		if f then
			fences[i - 1] = true
			if not open then
				open, from = f, i - 1
			elseif f:sub(1, 1) == open:sub(1, 1) and #f >= #open then
				open = nil
				table.insert(other, {from, i - 1})
			end
		elseif not open and i > 1 and l:find('-', 1, true) then
			local n = rule(l)
			if n and row(lines[i - 1]) == n and not (out[#out] and out[#out][2] >= i - 2) then
				local last = i
				while lines[last + 1] and lines[last + 1]:find('|', 1, true) and not fence(lines[last + 1]) and row(lines[last + 1]) do last = last + 1 end
				table.insert(out, {i - 2, last - 1})
				i = last
			end
		end
		i = i + 1
	end
	if open then table.insert(other, {from, #lines - 1}) end
	return out, fences, other
end

----------------------------------------------------------------- вид

local function tell(buf)
	local list = {}
	for _, t in ipairs(bufs[buf] and bufs[buf].list or {}) do table.insert(list, {t.id, t.lines}) end
	vim.rpcnotify(0, 'lagezentrum', 'notetables', api.nvim_buf_get_name(buf), seq, list)
end

local function mark(id, what) return {{id .. ':' .. what, 'LagezentrumNoteTable'}} end
local function paint(buf)
	api.nvim_buf_clear_namespace(buf, ns, 0, -1)
	for _, t in ipairs(bufs[buf].list) do
		for r = t.first, t.last do
			api.nvim_buf_set_extmark(buf, ns, r, 0, {
				end_col = #t.lines[r - t.first + 1], conceal = '', priority = 250, undo_restore = false,
				virt_text = mark(t.id, r - t.first), virt_text_pos = 'overlay', hl_mode = 'combine',
			})
		end
		-- На знак правее начала строки: там стоит название (title.lua), а в одном месте
		-- порядок строк случайный — рамка оказалась бы над ним.
		api.nvim_buf_set_extmark(buf, ns, t.first, 1, {virt_lines = {mark(t.id, 't')}, virt_lines_above = true, undo_restore = false})
		api.nvim_buf_set_extmark(buf, ns, t.last, 0, {virt_lines = {mark(t.id, 'b')}, undo_restore = false})
	end
end

-- update — разобрать буфер заново, если правка могла задеть таблицу. Номер таблицы
-- прежний, пока её первая строка на месте.
local function update(buf)
	local b = bufs[buf]
	if not b or not b.dirty or not api.nvim_buf_is_loaded(buf) then return end
	b.dirty = false
	local lines = api.nvim_buf_get_lines(buf, 0, -1, true)
	local found, fences = scan(lines)
	local old = {}
	for _, t in ipairs(b.list) do old[t.first] = t.id end
	b.list, b.fence = {}, fences
	for _, x in ipairs(found) do
		local id = old[x[1]]
		if not id then id, nextId = nextId, nextId + 1 end
		table.insert(b.list, {id = id, first = x[1], last = x[2], lines = vim.list_slice(lines, x[1] + 1, x[2] + 1)})
	end
	paint(buf)
	tell(buf)
end

-- changed — строки [from, was) стали [from, now): могла ли измениться таблица; нет —
-- они только переехали.
local function changed(buf, from, was, now)
	local b = bufs[buf]
	if b.dirty then return end
	local d = now - was
	local hit = from == 0
	for _, t in ipairs(b.list) do hit = hit or t.last >= from - 1 and t.first <= was end
	for r in pairs(b.fence) do hit = hit or r >= from and r < was end
	if not hit then
		for _, l in ipairs(api.nvim_buf_get_lines(buf, from, now, false)) do
			if l:find('|', 1, true) or fence(l) or l:match('^%-%-%-') or l:match('^%.%.%.') then hit = true break end
		end
	end
	if hit then
		for _, t in ipairs(b.list) do
			if t.first >= was then t.first = t.first + d end
		end
		b.dirty = true
		vim.schedule(function() update(buf) end)
	elseif d ~= 0 then
		local moved = {}
		for r in pairs(b.fence) do moved[r >= was and r + d or r] = true end
		b.fence = moved
		for _, t in ipairs(b.list) do
			if t.first >= was then t.first, t.last = t.first + d, t.last + d end
		end
	end
end

local function watch(buf)
	if not is(buf) or bufs[buf] then return end
	bufs[buf] = {list = {}, fence = {}, dirty = true}
	api.nvim_buf_attach(buf, false, {
		on_lines = function(_, _, _, from, was, now)
			if not bufs[buf] then return true end
			changed(buf, from, was, now)
		end,
		on_reload = function() if bufs[buf] then bufs[buf].dirty = true vim.schedule(function() update(buf) end) end end,
		on_detach = function() bufs[buf] = nil end,
	})
	update(buf)
end

-------------------------------------------------------------- курсор

-- at — таблица, где стоит строка row (с 0) буфера buf, и какая она в ней.
local function at(buf, row)
	for _, t in ipairs(bufs[buf] and bufs[buf].list or {}) do
		if row >= t.first and row <= t.last then return t, row - t.first end
	end
end
local function here() return at(api.nvim_get_current_buf(), fn.line('.') - 1) end

local told = ''
local function where(force)
	local t, r
	if not visual() then t, r = here() end
	local s = (t and t.id or 0) .. ' ' .. (r or 0) .. ' ' .. api.nvim_get_current_buf()
	if s == told and not force then return end
	told = s
	vim.rpcnotify(0, 'lagezentrum', 'noteat', t and t.id or 0, r or 0, seq)
end

-- edges — рамка таблицы у самого края окна видна вместе с её строкой.
local function edges(t, r)
	local win = api.nvim_get_current_win()
	if r == 0 then
		local v = fn.winsaveview()
		if v.topline == t.first + 1 and v.topfill == 0 then fn.winrestview({topfill = 1}) end
	elseif t.first + r == t.last and fn.winline() >= api.nvim_win_get_height(win) then
		vim.cmd('noautocmd normal! ' .. api.nvim_replace_termcodes('<C-e>', true, true, true))
	end
end

-- chosen — какие таблицы внутри выделенного: они рисуются выделенными.
local chosen = ''
local function choose()
	local list, buf = {}, api.nvim_get_current_buf()
	if visual() then
		local a, b = fn.line('v'), fn.line('.')
		if a > b then a, b = b, a end
		for _, t in ipairs(bufs[buf] and bufs[buf].list or {}) do
			if a <= t.first + 1 and b > t.last then table.insert(list, t.id) end
		end
	end
	local s = table.concat(list, ' ')
	if s ~= chosen then
		chosen = s
		vim.rpcnotify(0, 'lagezentrum', 'notesel', list)
	end
end

local was = 1
-- settle — курсор: на чёрточках не стоит; выделение, которое заходит в таблицу,
-- берёт её целиком или отпускает целиком.
local function settle()
	local buf, l = api.nvim_get_current_buf(), fn.line('.')
	local t, r = here()
	if t and visual() then
		local v = fn.line('v')
		local below = v < t.first + 1 -- выделяли сверху вниз
		if v < t.first + 1 or v > t.last + 1 then
			local to
			if below then
				to = l < was and {t.first, #(getline(buf, t.first - 1) or '')} or {t.last + 1, #getline(buf, t.last)}
			else
				to = l > was and t.last + 2 <= api.nvim_buf_line_count(buf) and {t.last + 2, 0} or {t.first + 1, 0}
			end
			if to[1] >= 1 then
				local c = api.nvim_win_get_cursor(0)
				if c[1] ~= to[1] or c[2] ~= to[2] then api.nvim_win_set_cursor(0, to) end
			end
		end
	elseif t and r == 1 then
		local down = was <= l and t.last > t.first + 1
		api.nvim_win_set_cursor(0, {t.first + (down and 3 or 1), 0})
	end
	was = fn.line('.')
	where()
	choose()
end

local group = api.nvim_create_augroup('lagezentrum_notetable', {})
local function on(events, f)
	api.nvim_create_autocmd(events, {group = group, callback = function(a)
		if a.buf == api.nvim_get_current_buf() then f(a.buf) end
	end})
end
on({'BufWinEnter', 'FileType', 'BufEnter'}, function(buf)
	watch(buf)
	update(buf)
	if bufs[buf] then tell(buf) end
	where(true)
end)
-- apart — под таблицей, вплотную, набирают текст: в Markdown он стал бы её строкой.
-- Между ними встаёт пустая. typing — первый знак ещё только ложится в пустую строку.
local function apart(buf, typing)
	local l = fn.line('.') - 1
	local t = l > 0 and at(buf, l - 1)
	if fn.mode() ~= 'i' or not t or t.last ~= l - 1 or not typing and not getline(buf, l):match('%S') then return end
	pcall(vim.cmd, typing and 'let &g:undolevels = &g:undolevels' or 'undojoin')
	api.nvim_buf_set_lines(buf, l, l, true, {''})
	update(buf)
end
on({'TextChanged', 'TextChangedI', 'TextChangedP'}, function(buf)
	update(buf)
	apart(buf)
	settle()
end)
on({'CursorMoved', 'CursorMovedI', 'ModeChanged', 'WinEnter'}, function(buf)
	update(buf)
	settle()
end)

-- Клавиша дошла до текста таблицы: Lagezentrum ещё не знал, что курсор уже здесь.
-- Набранное попало бы в скрытую строку — возвращается ему.
local swallow = false
vim.on_key(function(key, typed)
	if typed == '' then return swallow and '' or nil end
	swallow = false
	if fn.mode() ~= 'i' then return end
	if not here() then -- знак раньше, чем TextChangedI: набрать могли сразу и черту
		if api.nvim_get_current_line() == '' and typed ~= '|' and vim.fn.keytrans(typed):match('^[^<]') then apart(api.nvim_get_current_buf(), true) end
		return
	end
	local name = fn.keytrans(typed)
	if name:match('Mouse') or name:match('Drag>') or name:match('Release>') or name:match('ScrollWheel') then return end
	swallow = true
	where() -- сначала — что курсор здесь: CursorMoved между быстрыми клавишами не бывает
	vim.rpcnotify(0, 'lagezentrum', 'notestray', name)
	return ''
end, ns)

------------------------------------------------------------- просьбы

local function find(id)
	for buf, b in pairs(bufs) do
		for _, t in ipairs(b.list) do
			if t.id == id then return buf, t end
		end
	end
end

-- deselect — выделение текста снять: дальше работают с таблицей.
local function deselect()
	if visual() then vim.cmd('normal! ' .. api.nvim_replace_termcodes('<Esc>', true, true, true)) end
end

-- done — просьба n выполнена: где теперь курсор, а с buf — и таблицы. Сказанное по
-- дороге ещё с прежним номером, и Lagezentrum его пропустит.
local function done(n, buf)
	seq = n
	if buf then tell(buf) end
	where(true)
end

-- lagezentrum_table_go — курсор на строку r таблицы id, хоть и в другой половине
-- двойной вкладки.
function _G.lagezentrum_table_go(n, id, r)
	local buf, t = find(id)
	if t then
		if api.nvim_get_current_buf() ~= buf then
			for _, win in ipairs(api.nvim_tabpage_list_wins(0)) do
				if api.nvim_win_get_buf(win) == buf then api.nvim_set_current_win(win) end
			end
		end
		if api.nvim_get_current_buf() == buf then
			deselect()
			r = math.min(math.max(r, 0), t.last - t.first)
			api.nvim_win_set_cursor(0, {t.first + r + 1, 0})
			was = fn.line('.')
			edges(t, r)
		end
	end
	done(n)
end

-- lagezentrum_table_leave — из таблицы id в текст: вниз или вверх. Текста там нет —
-- в write появляется пустая строка.
function _G.lagezentrum_table_leave(n, id, down)
	local buf, t = find(id)
	if t and api.nvim_get_current_buf() == buf then
		local to = down and t.last + 2 or t.first
		local none = to < 1 or to > api.nvim_buf_line_count(buf)
		if none and not vim.bo[buf].modifiable then return done(n) end
		-- В журнале под таблицей — уже другой блок: текст нужен в этом.
		if none or down and vim.bo[buf].modifiable and lagezentrum_block_at(buf, to - 1) then
			vim.cmd('let &g:undolevels = &g:undolevels')
			-- Вплотную под таблицей в Markdown — ещё её строка: между ними пустая.
			local at = down and to - 1 or 0
			api.nvim_buf_set_lines(buf, at, at, true, down and {'', ''} or {''})
			update(buf)
			to = down and to + 1 or 1
		end
		api.nvim_win_set_cursor(0, {to, down and 0 or #getline(buf, to - 1)})
		lagezentrum_settle(down and 'down' or 'up')
		settle()
	end
	done(n)
end

-- lagezentrum_table_set — строки [from, to) таблицы id были old, стали new; курсор —
-- на строке r. Одним шагом отмены. Таблица уже другая — ничего не менять.
function _G.lagezentrum_table_set(n, id, from, to, old, new, r)
	local buf, t = find(id)
	if not t or not vim.bo[buf].modifiable or not vim.deep_equal(vim.list_slice(t.lines, from + 1, to), old) then
		done(n, t and buf)
		return api.nvim_echo({{'not saved: the table has changed'}}, false, {})
	end
	vim.cmd('let &g:undolevels = &g:undolevels')
	local first = t.first
	api.nvim_buf_set_lines(buf, first + from, first + to, true, new)
	vim.cmd('let &g:undolevels = &g:undolevels')
	bufs[buf].dirty = true
	update(buf)
	if api.nvim_get_current_buf() == buf then
		api.nvim_win_set_cursor(0, {math.min(math.max(first + r + 1, 1), api.nvim_buf_line_count(buf)), 0})
		settle()
	end
	done(n, buf)
end

-- answer — выполнить f по просьбе n и ответить, что бы ни вышло: ответа ждут клавиши.
local function answer(n, f)
	local buf = api.nvim_get_current_buf()
	local ok, err = pcall(f)
	if api.nvim_buf_is_valid(buf) and bufs[buf] then
		update(buf)
		if buf == api.nvim_get_current_buf() then settle() end
		done(n, buf)
	else
		done(n)
	end
	if not ok then error(err, 0) end
end

-- lagezentrum_table_undo — отмена или возврат.
function _G.lagezentrum_table_undo(n, cmd)
	answer(n, function() lagezentrum_undo(cmd) end)
end

-- lagezentrum_table_new — новая таблица под абзацем курсора (insert.go): три столбца и
-- две строки, вокруг — по пустой строке.
local function new()
	if not lagezentrum_insert_ready() then return end
	local buf, l = api.nvim_get_current_buf(), fn.line('.') - 1
	deselect()
	local lines = api.nvim_buf_get_lines(buf, 0, -1, true)
	local _, _, other = scan(lines)
	for _, x in ipairs(other) do
		if l >= x[1] and l <= x[2] then l = x[2] end
	end
	local function full(i) return lines[i + 1] and lines[i + 1]:match('%S') and not lagezentrum_block_at(buf, i) end
	local from, to = l, l -- что заменить: пустая строка курсора — место таблицы
	if full(l) then
		if not lines[l + 1]:match('^#+%s') then
			local function next(i) -- тот же абзац: не заголовок, не код и не другая таблица
				local s = lines[i + 1]
				return full(i) and not s:match('^#+%s') and not fence(s) and not at(buf, i)
			end
			while next(l + 1) do l = l + 1 end
		end
		from, to = l + 1, l + 1
	else
		to = math.min(l + 1, #lines)
	end
	local new = {'|  |  |  |', '| --- | --- | --- |', '|  |  |  |', '|  |  |  |'}
	local first = from
	if full(from - 1) then
		table.insert(new, 1, '')
		first = from + 1
	end
	if full(to) then table.insert(new, '') end
	vim.cmd('let &g:undolevels = &g:undolevels')
	api.nvim_buf_set_lines(buf, from, to, true, new)
	vim.cmd('let &g:undolevels = &g:undolevels')
	bufs[buf].dirty = true
	update(buf)
	api.nvim_win_set_cursor(0, {first + 1, 0})
	settle()
	local t = here()
	if t then
		-- Вся таблица на экране, если влезает.
		vim.cmd('noautocmd normal! ' .. t.last - t.first .. 'gj')
		vim.cmd('redraw')
		api.nvim_win_set_cursor(0, {first + 1, 0})
		edges(t, 0)
		vim.rpcnotify(0, 'lagezentrum', 'notenew', t.id)
	end
end
function _G.lagezentrum_table_new(n) answer(n, new) end

-- lagezentrum_table_into — в таблицу, где стоит строка row (с 0): Backspace под ней и
-- Delete над ней к скрытым строкам ничего не приклеивают.
function _G.lagezentrum_table_into(row)
	local t = at(api.nvim_get_current_buf(), row)
	if not t then return end
	api.nvim_win_set_cursor(0, {row + 1, 0})
	settle()
	edges(t, row - t.first)
end

-- lagezentrum_table_paste — вставить нельзя: курсор уже в таблице, вставляет
-- Lagezentrum.
function _G.lagezentrum_table_paste(text)
	if visual() or fn.mode() == 'c' or not here() then return false end
	vim.rpcnotify(0, 'lagezentrum', 'notepaste', text)
	return true
end

-- lagezentrum_table_above — сколько строк рамки стоит над строкой row (с 0).
function _G.lagezentrum_table_above(buf, row)
	local t, r = at(buf, row)
	return t and r == 0 and 1 or 0
end

-- lagezentrum_in_table — строка row (с 0) — в таблице.
function _G.lagezentrum_in_table(row) return at(api.nvim_get_current_buf(), row) ~= nil end
