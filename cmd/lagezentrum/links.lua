-- links.lua — ссылки [[имя]] (links.go): переход, возврат и список файлов, пока
-- имя набирают. Как ссылка выглядит — format.lua.
local api, fn = vim.api, vim.fn

-- lagezentrum_follow — открыть ссылку под курсором; new — в новой вкладке. Что
-- она значит, решает Lagezentrum. Щелчок по ссылке курсор не двигает: он сюда —
-- только чтобы её найти, а место до щелчка запомнено (lagezentrum_hold).
local held, left
function _G.lagezentrum_hold() held = fn.winsaveview() end
function _G.lagezentrum_follow(new)
	local c = api.nvim_win_get_cursor(0)
	local x = lagezentrum_link_at(c[1] - 1, c[2])
	if x then
		if held then fn.winrestview(held) end
		left = fn.winsaveview()
		vim.rpcnotify(0, 'lagezentrum', 'link', api.nvim_buf_get_name(0), x.target, new)
	end
	held = nil
	return x ~= nil
end
for key, new in pairs({['<CR>'] = false, ['<C-CR>'] = true}) do -- read: и с клавиатуры
	vim.keymap.set('n', key, function() return not lagezentrum_follow(new) and '<CR>' or '' end, {expr = true})
end
-- Ctrl+клик у Neovim — переход по тегам, их здесь нет.
vim.keymap.set({'n', 'i', 'x', 's'}, '<C-LeftMouse>', '<LeftMouse>')

-- came — чем файл был, когда в него пришли по ссылке: номер перехода → буфер и
-- место в истории правок. Пока оно то же, Ctrl+Z — вернуться. view — как был виден
-- файл, откуда пришли.
local came = {}
function _G.lagezentrum_came(step, head)
	came[step] = {buf = api.nvim_get_current_buf(), seq = fn.undotree().seq_cur, view = left}
	left = nil -- ушли не по ссылке (граф) — вспоминать нечего
	vim.g.lagezentrum_step = step
	head = vim.trim(head:match('[^#]*$'))
	if head == '' then return end
	for i, l in ipairs(api.nvim_buf_get_lines(0, 0, -1, true)) do
		local text = l:match('^#+%s+(.-)%s*#*%s*$')
		if text and fn.tolower(text) == fn.tolower(head) then
			fn.winrestview({topline = i})
			api.nvim_win_set_cursor(0, {i, #l:match('^#+%s+')})
			return
		end
	end
end
-- lagezentrum_same — буфер b сменился не правкой человека: место seq в истории — то
-- же, что теперь.
function _G.lagezentrum_same(b, seq)
	for _, c in pairs(came) do
		if c.buf == b and c.seq == seq then c.seq = fn.undotree(b).seq_cur end
	end
end
function _G.lagezentrum_back()
	local step = vim.g.lagezentrum_step or 0
	local c, u = came[step], fn.undotree()
	if not c or c.buf ~= api.nvim_get_current_buf() or c.seq ~= u.seq_cur then return false end
	vim.rpcnotify(0, 'lagezentrum', 'back', step, u.seq_last > 0)
	return true
end
-- lagezentrum_return — вернулись с перехода step: файл — как был; prev — переход,
-- который отменит следующий Ctrl+Z.
function _G.lagezentrum_return(step, prev)
	vim.g.lagezentrum_step = prev
	if came[step] and came[step].view then fn.winrestview(came[step].view) end
	came[step] = nil
end

-- typing — имя, которое сейчас набирают после [[: строка, байт его начала с 0 и
-- само имя.
local function typing()
	if fn.mode() ~= 'i' or vim.bo.filetype ~= 'markdown' then return end
	local c = api.nvim_win_get_cursor(0)
	local l = api.nvim_get_current_line():sub(1, c[2])
	local s = l:match('.*()%[%[')
	if not s or l:find('[%]|#]', s) then return end
	return c[1], s + 1, l:sub(s + 2)
end
local closed -- список закрыли (Esc): для этой ссылки больше не показывать
local shown -- для какого имени список уже виден: показ сам приходит сюда правкой
local offering = false
api.nvim_create_autocmd({'TextChangedI', 'TextChangedP'}, {callback = function()
	local row, col, name = typing()
	if not row then
		closed = nil
	elseif not (closed and closed[1] == row and closed[2] == col) and not lagezentrum_in_code(row - 1)
		and not (shown == name and fn.pumvisible() == 1) then
		vim.rpcnotify(0, 'lagezentrum', 'offer', name)
	end
end})
-- lagezentrum_offer — файлы к набранному имени name: {имя, папка}.
function _G.lagezentrum_offer(name, files)
	local row, col, now = typing()
	if not row or now ~= name then return end -- уже набирают другое
	local rest = api.nvim_get_current_line():sub(api.nvim_win_get_cursor(0)[2] + 1)
	local close = rest:sub(1, 2) == ']]' and '' or ']]'
	local items = {}
	for _, f in ipairs(type(files) == 'table' and files or {}) do
		table.insert(items, {word = f[1] .. close, abbr = f[1], menu = f[2], dup = 1})
	end
	if #items == 0 and fn.pumvisible() == 0 then return end
	vim.bo.completeopt = 'menuone,noinsert'
	shown, offering = name, true
	fn.complete(col + 1, items)
	offering = false
end
-- Новый список сначала закрывает прежний: его настройки тогда остаются, иначе
-- список из одного файла не показался бы.
api.nvim_create_autocmd('CompleteDone', {callback = function()
	if not offering then vim.bo.completeopt = '' end
end})
vim.keymap.set('i', '<CR>', function() return fn.pumvisible() == 1 and typing() and '<C-y>' or '<CR>' end, {expr = true})
vim.keymap.set('i', '<C-e>', function()
	local row, col = typing()
	if row and fn.pumvisible() == 1 then closed = {row, col} end
	return '<C-e>'
end, {expr = true})
