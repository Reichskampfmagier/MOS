package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"

	"mos/internal/database"
)

// Чтение базы данных (.database) — в фоне: сам файл и свойства заметок из её
// папок-источников. Прочитанное держится только в памяти, пока база знаний
// открыта, и перечитывается лишь то, что изменилось (noteCache): большая папка
// читается целиком один раз.
//
// Слои заметок — не строки: слой — часть своей заметки. Скрытое не в счёт, как
// и в дереве.

// tableReadMsg — база прочитана.
type tableReadMsg struct {
	base, path string
	text       string // файл как есть: не изменился — не разбирается заново
	db         database.Database
	notes      []database.Note
	gone       map[string]bool // источники, папки которых нет
	err        error
}

// tableChangedMsg — в папках базы данных что-то изменилось.
type tableChangedMsg treeChangedMsg

// noteReaders — сколько заметок читается сразу.
const noteReaders = 8

// noteCache — свойства прочитанных заметок. Читает всегда только одна команда
// (tableLoad), поэтому без замка.
type noteCache struct {
	notes map[string]cachedNote // путь от корня
}

type cachedNote struct {
	size int64
	note database.Note
}

// readTable — прочитать базу данных path. Папки, от которых она зависит,
// watch начинает слушать раньше, чем они читаются: изменение не пропадёт.
func readTable(base, path string, cache *noteCache, watch *treeWatch) tea.Cmd {
	return func() tea.Msg {
		msg := tableReadMsg{base: base, path: path}
		dirs := []string{parentOf(path)}
		watch.add(dirs[0])
		data, err := os.ReadFile(filepath.Join(base, path))
		if err == nil {
			msg.text = string(data)
			msg.db, err = database.ParseFile(path, msg.text)
		}
		if err != nil {
			msg.err = err
			watch.set(dirs)
			return msg
		}
		var files []string
		seen := map[string]bool{}
		var visit func(dir string)
		visit = func(dir string) {
			if seen[dir] { // источники бывают один в другом
				return
			}
			seen[dir] = true
			dirs = append(dirs, dir)
			watch.add(dir)
			list, _ := os.ReadDir(filepath.Join(base, dir)) // папки нет — в ней нет и заметок
			for _, d := range list {
				name := d.Name()
				p := filepath.Join(dir, name)
				switch {
				case strings.HasPrefix(name, ".") || strings.HasSuffix(name, LayersExt):
				case d.IsDir():
					visit(p)
				case database.IsNote(name):
					files = append(files, p)
				}
			}
		}
		msg.gone = map[string]bool{}
		for _, s := range msg.db.Sources {
			dir := strings.TrimPrefix(s.Folder, database.Root)
			if st, err := os.Stat(filepath.Join(base, dir)); err != nil || !st.IsDir() {
				msg.gone[s.Folder] = true
			}
			visit(dir)
		}
		watch.set(dirs)
		slices.Sort(files)
		msg.notes = cache.read(base, files)
		return msg
	}
}

// read — заметки files (от корня базы). Пропавшие и нечитаемые пропускаются.
func (c *noteCache) read(base string, files []string) []database.Note {
	got := make([]*cachedNote, len(files))
	var wg sync.WaitGroup
	next := make(chan int)
	for range noteReaders {
		wg.Go(func() {
			for i := range next {
				p := files[i]
				full := filepath.Join(base, p)
				var e entry
				statEntry(full, &e)
				if e.size < 0 {
					continue
				}
				if old, ok := c.notes[p]; ok && old.size == e.size && old.note.Changed.Equal(e.mtime) {
					got[i] = &old
					continue
				}
				if data, err := os.ReadFile(full); err == nil {
					got[i] = &cachedNote{e.size, database.Note{Path: p, Props: database.ReadProps(string(data)), Created: e.btime, Changed: e.mtime}}
				}
			}
		})
	}
	for i := range files {
		next <- i
	}
	close(next)
	wg.Wait()
	if c.notes == nil {
		c.notes = map[string]cachedNote{}
	}
	var out []database.Note
	for i, n := range got {
		if n != nil {
			c.notes[files[i]] = *n
			out = append(out, n.note)
		}
	}
	return out
}

// sameNotes — те же заметки, и ни одна не менялась.
func sameNotes(a, b []database.Note) bool {
	return slices.EqualFunc(a, b, func(x, y database.Note) bool { return x.Path == y.Path && x.Changed.Equal(y.Changed) })
}

// tableLoad — чтение базы данных: одно за раз. Изменилось, пока читали, — ещё
// раз.
type tableLoad struct {
	path  string // какая база на экране: её папки слушаются
	busy  bool
	again bool
	edits int // сколько правок было у таблицы, когда чтение началось
}

// readShown — прочитать базу на экране.
func (m model) readShown() (model, tea.Cmd) {
	p := m.table()
	if p == "" || !m.open {
		return m, nil
	}
	if m.load.busy {
		m.load.again = true
		return m, nil
	}
	m.load.busy, m.load.again, m.load.edits = true, false, 0
	if t := m.tables[p]; t != nil {
		m.load.edits = t.edits
	}
	if m.tableWatch == nil && m.out != nil {
		if w, err := newTreeWatch(m.base, func(msg tea.Msg) { m.out.Send(tableChangedMsg(msg.(treeChangedMsg))) }); err == nil {
			m.tableWatch = w
		} else {
			m.err = "watch: " + err.Error()
		}
	}
	return m, readTable(m.base, p, m.noteCache, m.tableWatch)
}

// tableRead — база прочитана: в таблицу. Курсор остаётся на своей строке.
func (m model) tableRead(msg tableReadMsg) (model, tea.Cmd) {
	if !m.open || msg.base != m.base {
		return m, nil // старый ответ: базу знаний закрыли или сменили
	}
	m.load.busy = false
	if t := m.tables[msg.path]; t != nil {
		if t.pending == 0 && t.edits == m.load.edits {
			t.gone = msg.gone
		}
		switch {
		case t.pending > 0: // на экране уже новее, чем на диске: прочитаем, когда запишется (tableDone)
		case t.edits != m.load.edits:
			m.load.again = true
		case msg.err != nil:
			t.fail(msg.err)
		case !t.ready || t.err != "" || t.dirty || t.text != msg.text || !sameNotes(t.notes, msg.notes):
			t.text, t.db, t.notes, t.dirty = msg.text, msg.db, msg.notes, false
			t.build()
		}
	}
	if m.load.again || msg.path != m.load.path {
		return m.readShown()
	}
	return m, nil
}

// syncTable — после любого сообщения: база на экране другая — прочитать её,
// ни одной — папки больше не слушать; закрытые вкладки забыть.
func (m model) syncTable() (model, tea.Cmd) {
	if !m.open {
		return m, nil
	}
	for p := range m.tables {
		if m.tabAt(p) < 0 {
			delete(m.tables, p)
		}
	}
	p := m.table()
	if p == "" {
		m.load.path = ""
		m.tableWatch.Close()
		m.tableWatch = nil
		return m, nil
	}
	m.file, m.pos = "", [2]int{} // у Neovim под таблицей пустой буфер; старое имя он мог сообщить позже
	if m.tables == nil {
		m.tables = map[string]*table{}
	}
	if m.tables[p] == nil {
		m.tables[p] = m.newTable(p) // side.go
	}
	var cmd tea.Cmd
	if m.load.path != p {
		m.load.path = p
		m, cmd = m.readShown()
	}
	l := m.layout()
	m.tables[p].fit(l.editW, l.h, m.write())
	row := m.tables[p].side.row
	m.tables[p].lead() // side.go
	if m.tables[p].side.row != row {
		cmd = tea.Batch(cmd, m.remember(m.tables[p]))
	}
	pull := m.tables[p].pull
	m.tables[p].side.fit(m.tables[p].sideRows(m.write()), l.h, pull != nil && pull.side)
	m, card := m.syncCard(m.tables[p], l) // siderow.go
	return m, tea.Batch(cmd, card, m.passTick(m.tables[p]))
}

// dateText — дата, как её читают: 24-12-1990, 24-12 (год неизвестен), со
// временем — 24-12-1990 18:30. Так везде, где её видит только человек; в файлах,
// где по ней сортируют, — 1990-12-24.
func dateText(s string) (string, bool) {
	d, ok := database.ParseDate(s)
	if !ok {
		return s, false
	}
	t := time.Date(max(d.Year, 1), d.Month, d.Day, d.Hour, d.Minute, 0, 0, time.UTC)
	layout := "02-01-2006"
	if d.Year == 0 {
		t, layout = time.Date(2000, d.Month, d.Day, 0, 0, 0, 0, time.UTC), "02-01"
	}
	if d.Time {
		layout += " 15:04"
	}
	return t.Format(layout), true
}
