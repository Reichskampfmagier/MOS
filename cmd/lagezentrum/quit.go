package main

import (
	"path/filepath"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
)

// :q и падение Neovim.
//
// :q, :wq, :x, ZZ, ZQ и :qa не завершают встроенный Neovim, а закрывают
// вкладку (пока она одна — файл): набранная команда подменяется своей
// (сокращения командной строки, quitLua). С несколькими окнами внутри
// Neovim (:split) :q закрывает окно, как обычно. Несохранённые правки без
// ! не теряются: ошибка E37, как в Neovim. Автосохранение — этап 1.2.
//
// Если Neovim всё же завершился (другой путь выхода) или упал, Lagezentrum
// запускает его заново и открывает файл. Падает снова и снова — больше
// не пробует: ошибка в нижней линии.

// quitLua — свои команды закрытия и подмена ими набранных.
const quitLua = `
local function notify_closed(buf)
	vim.rpcnotify(0, 'lagezentrum', 'closed', vim.api.nvim_buf_get_name(buf))
end
-- close — закрыть файл buf. write: 'always' (:wq), 'changed' (:x) или nil.
local function close(buf, bang, write)
	if write == 'always' or (write == 'changed' and vim.bo[buf].modified) then
		local ok, err = pcall(vim.api.nvim_buf_call, buf, function() vim.cmd(bang and 'write!' or 'write') end)
		if not ok then
			vim.api.nvim_echo({{tostring(err):gsub('^.-(E%d+)', '%1')}}, true, {err = true})
			return false
		end
	end
	if vim.bo[buf].modified and not bang then
		vim.api.nvim_echo({{'E37: No write since last change (add ! to override)'}}, true, {err = true})
		return false
	end
	notify_closed(buf)
	if buf == vim.api.nvim_get_current_buf() then vim.cmd('enew') end
	vim.api.nvim_buf_delete(buf, {force = true})
	return true
end
local function files()
	local bufs = {}
	for _, b in ipairs(vim.api.nvim_list_bufs()) do
		if vim.bo[b].buflisted and vim.api.nvim_buf_get_name(b) ~= '' then table.insert(bufs, b) end
	end
	return bufs
end
local function quit(all, write)
	return function(a)
		if not all and #vim.api.nvim_tabpage_list_wins(0) > (lagezentrum_double and 2 or 1) then
			if write then vim.cmd(write == 'always' and 'write' or 'update') end
			vim.cmd(a.bang and 'close!' or 'close')
			return
		end
		if not all then
			local b = vim.api.nvim_get_current_buf()
			if vim.api.nvim_buf_get_name(b) ~= '' then close(b, a.bang, write) end
			return
		end
		vim.cmd('only')
		for _, b in ipairs(files()) do
			if not close(b, a.bang, write) then return end
		end
	end
end
local cmds = {
	LagezentrumQuit = {quit(false), {'q', 'qu', 'qui', 'quit', 'clo', 'clos', 'close'}},
	LagezentrumWq = {quit(false, 'always'), {'wq'}},
	LagezentrumXit = {quit(false, 'changed'), {'x', 'xi', 'xit', 'exi', 'exit'}},
	LagezentrumQall = {quit(true), {'qa', 'qal', 'qall', 'quita', 'quital', 'quitall'}},
	LagezentrumWqall = {quit(true, 'always'), {'wqa', 'wqal', 'wqall'}},
	LagezentrumXall = {quit(true, 'changed'), {'xa', 'xal', 'xall'}},
}
for name, c in pairs(cmds) do
	vim.api.nvim_create_user_command(name, c[1], {bang = true, bar = true})
	for _, short in ipairs(c[2]) do
		-- Только вся команда целиком: «:s/q/…» и «:qa» в середине — не трогаем.
		vim.keymap.set('ca', short, function()
			return (vim.fn.getcmdtype() == ':' and vim.fn.getcmdline() == short) and name or short
		end, {expr = true})
	end
end
vim.keymap.set('n', 'ZZ', '<Cmd>LagezentrumXit<CR>')
vim.keymap.set('n', 'ZQ', '<Cmd>LagezentrumQuit!<CR>')
`

// nvimClosedMsg — файл закрыли (:q): полный путь.
type nvimClosedMsg struct{ file string }

// Перезапуск: не больше RestartMax раз за RestartWindow — дальше Neovim,
// видимо, падает сразу, и пробовать снова бессмысленно.
const (
	RestartMax    = 3
	RestartWindow = 10 * time.Second
)

// closed — файл закрыт командой: вкладки больше нет.
func (m model) closed(msg nvimClosedMsg) model {
	rel := m.relFile(msg.file)
	m = m.closedFile(rel) // tabs.go
	if rel == m.file {
		m.file, m.pos = "", [2]int{}
		if i := m.curTab(); m.split && i >= 0 {
			m.file = m.active(i) // второй файл остаётся на экране
		}
		if m.scr != nil {
			m.scr.clearMessages()
		}
	}
	return m
}

// nvimFileMsg — в Neovim открыт другой файл (:e, :saveas, закрытие):
// полный путь, "" — без файла.
type nvimFileMsg struct {
	path string
	req  int // номер запроса вкладок, после которого это случилось (tabs.go)
	win  int // в каком окне Neovim: 2 — вторая половина двойной вкладки
}

// relFile — путь файла для Lagezentrum: от корня базы; вне базы — полный.
// База — ссылка (arkancrypt), а Neovim может назвать файл и через неё, и
// настоящим путём.
func (m model) relFile(path string) string {
	if path == "" {
		return ""
	}
	roots := []string{m.base}
	if real, err := realBase(m.base); err == nil {
		roots = append(roots, real)
	}
	for _, root := range roots {
		if rel, err := filepath.Rel(root, path); err == nil && rel != ".." && !strings.HasPrefix(rel, "../") {
			return rel
		}
	}
	return path
}

// fileOpened — Neovim сообщил, какой файл открыт.
func (m model) fileOpened(msg nvimFileMsg) model {
	if msg.req == showReq {
		return m // два файла открываются по очереди: чей курсор, скажет последнее сообщение
	}
	if p := m.relFile(msg.path); ownTab(p) {
		return m.fileIsOwn(p, msg.req)
	}
	m.file = m.relFile(msg.path)               // позицию Neovim сообщает сам (cursor)
	return m.tabFile(m.file, msg.req, msg.win) // tabs.go
}

// fileIsOwn — в Neovim открыли базу данных или доску (:e): покажет её Lagezentrum, а текст
// Neovim закрывает.
func (m model) fileIsOwn(p string, req int) model {
	if req != m.req || m.ed == nil || m.nvimDown {
		return m
	}
	m = m.openFile(p)
	if m.tabAt(p) < 0 { // вкладки кончились — на экране прежнее
		m = m.openTab(m.curTab())
	}
	return m.ask(closeTabLua, m.fullPath(p), "", false)
}

// exited — процесс Neovim завершился: запустить заново с теми же файлами.
func (m model) exited(msg nvimExitedMsg) (model, tea.Cmd) {
	if msg.ed != m.ed { // старый, уже заменённый
		return m, nil
	}
	m.scr, m.pos, m.asked, m.pressed, m.argNext = nil, [2]int{}, [2]int{}, false, false
	m.split = false
	m.req = 0 // у нового Neovim номера запросов вкладок с нуля
	now := time.Now()
	recent := m.restarts[:0]
	for _, t := range m.restarts {
		if now.Sub(t) < RestartWindow {
			recent = append(recent, t)
		}
	}
	m.restarts = recent
	if len(m.restarts) >= RestartMax {
		m.nvimDown, m.err = true, "nvim: keeps exiting"
		return m, nil
	}
	m.restarts = append(m.restarts, now)
	old := m.ed
	go old.stop() // очередь старого — закрыть, его процесса уже нет
	ed := newEditor()
	m.notes = newNoteTables()
	ed.send, ed.title = old.send, old.title
	m.ed = ed
	return m, m.startEditor()
}

// startEditor — запустить Neovim: цвета, режим, файл, пробные метки.
// Запросы встают в очередь и выполнятся после запуска.
func (m model) startEditor() tea.Cmd {
	m.ed.lua(highlightLua, hlGroups(m.st))
	m.setMode()    // режим, выбранный пользователем
	w, h := 80, 24 // размер окна ещё может быть неизвестен — потом syncSize
	if l := m.gridLayout(); m.width > 0 && !l.small {
		w, h = l.gridW, l.h
	}
	file := ""
	if m.file != "" {
		file = m.file
		if !filepath.IsAbs(file) {
			file = filepath.Join(m.base, m.file)
		}
	}
	m.ed.shown = m.shownArgs() // noteprops.go
	cmd := m.ed.start(m.cwd, m.base, file, w, h)
	m.demoMarks() // после открытия файла
	if i := m.curTab(); i >= 0 && m.pairs[m.tabs[i]].file != "" {
		code, args := m.showCode(i)
		m.ed.lua(code, args...) // двойная вкладка: второй файл рядом (split.go)
	}
	return cmd
}
