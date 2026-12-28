-- split.lua — двойная вкладка: два окна Neovim рядом в одной сетке
-- (split.go). Первое — слева. Какие файлы в них, решает Lagezentrum.
local api, fn = vim.api, vim.fn
_G.lagezentrum_double = false
local wins = {}

-- Ширину окон задаём сами: Neovim не расширяет текущее и не равняет их.
vim.o.equalalways = false
vim.o.winminwidth = 1
vim.o.winwidth = 1

local function set(on)
	if on ~= lagezentrum_double then
		_G.lagezentrum_double = on
		vim.rpcnotify(0, 'lagezentrum', 'split', on)
	end
end

-- lagezentrum_half — в какой половине курсор: 1, 2; 0 — вкладка обычная.
function _G.lagezentrum_half()
	if not lagezentrum_double then return 0 end
	return api.nvim_get_current_win() == wins[2] and 2 or 1
end

local function widths()
	if lagezentrum_double then api.nvim_win_set_width(wins[1], math.max(math.floor((vim.o.columns - 1) / 2), 1)) end
end
api.nvim_create_autocmd('VimResized', {callback = widths})
api.nvim_create_autocmd('WinClosed', {callback = function(a)
	local w = tonumber(a.match)
	if lagezentrum_double and (w == wins[1] or w == wins[2]) then
		wins = {}
		set(false)
	end
end})

local function shows(win, path)
	local name = api.nvim_buf_get_name(api.nvim_win_get_buf(win))
	return name ~= '' and path ~= '' and fn.resolve(name) == fn.resolve(path)
end

-- open — файл path в текущем окне, '' — пустой буфер: уходя с него, Neovim
-- его стирает. Ошибка — сообщением Neovim, а не исключением.
local function open(path)
	if path == '' then
		if api.nvim_buf_get_name(0) ~= '' or vim.bo.modified then
			vim.cmd('enew')
			vim.bo.bufhidden = 'wipe'
		end
	elseif not shows(0, path) then
		local ok, err = pcall(vim.cmd.edit, fn.fnameescape(path))
		if not ok then
			api.nvim_echo({{tostring(err):gsub('^Vim%(%a+%):', ''), 'ErrorMsg'}}, true, {})
		end
	end
end

-- lagezentrum_show — показать вкладку: файл first, а рядом second (double — вкладка
-- двойная; '' — пустой буфер: там доска, её рисует Lagezentrum); right — курсор во втором. Окна переключаются по
-- очереди, и о каждом Neovim сообщает (init.lua) — такие сообщения идут с
-- номером -2, их Lagezentrum пропускает; настоящее — последнее.
function _G.lagezentrum_show(first, second, right, double)
	local req = vim.g.lagezentrum_req
	vim.g.lagezentrum_req = -2
	local ok, err = pcall(function()
		if not double then
			if lagezentrum_double then
				local keep, drop = wins[1], wins[2]
				if shows(drop, first) then keep, drop = drop, keep end -- на экране остаётся нужный файл
				api.nvim_set_current_win(keep)
				api.nvim_win_close(drop, true)
			end
			open(first)
			return
		end
		if not lagezentrum_double then
			vim.cmd('silent! only')
			local old = api.nvim_get_current_win()
			vim.cmd('rightbelow vsplit')
			wins = {old, api.nvim_get_current_win()}
			set(true)
			widths()
		end
		for i, path in ipairs({first, second}) do
			api.nvim_set_current_win(wins[i])
			open(path)
		end
		api.nvim_set_current_win(wins[right and 2 or 1])
	end)
	vim.g.lagezentrum_req = req
	if not ok then api.nvim_echo({{tostring(err)}}, true, {err = true}) end
	lagezentrum_file(-1)
end

-- lagezentrum_go — курсор в половину i.
function _G.lagezentrum_go(i)
	if lagezentrum_double then api.nvim_set_current_win(wins[i]) end
end
