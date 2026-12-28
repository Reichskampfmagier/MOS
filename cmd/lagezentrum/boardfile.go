package main

import (
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"

	"mos/internal/board"
)

// Файл доски: сверху — свойства между ---, как у заметки, ниже — JSON (internal/board).

// boardReadMsg — доска прочитана.
type boardReadMsg struct {
	base, path string
	b          *boardTab
	text, head string
	data       *board.Board
	err        error
	edits      int // сколько правок было, когда начали читать
}

// parseBoard — свойства и карточки файла text.
func parseBoard(text string) (head string, b *board.Board, err error) {
	n := propsEnd(text)
	b, err = board.Parse(text[n:])
	return text[:n], b, err
}

// readBoard — прочитать доску path; она уже читается — ещё раз потом.
func (m model) readBoard(path string) tea.Cmd {
	b := m.boards[path]
	if b == nil {
		return nil
	}
	if b.busy {
		b.again = true
		return nil
	}
	b.busy, b.again = true, false
	base, edits := m.base, b.edits
	return func() tea.Msg {
		msg := boardReadMsg{base: base, path: path, b: b, edits: edits}
		data, err := os.ReadFile(filepath.Join(base, path))
		msg.text, msg.err = string(data), err
		if err == nil {
			msg.head, msg.data, msg.err = parseBoard(msg.text)
		}
		return msg
	}
}

// boardRead — доска прочитана: на экран.
func (m model) boardRead(msg boardReadMsg) (model, tea.Cmd) {
	b := msg.b
	b.busy = false
	path := m.boardPath(b)
	if !m.open || msg.base != m.base || path == "" {
		return m, nil
	}
	var facts tea.Cmd
	switch {
	case path != msg.path: // пока читали, файл переехал
		b.again = true
	case b.pending > 0: // на экране новее; что вышло, скажет запись
	case msg.edits != b.edits:
		b.again = true
	case msg.err != nil:
		b.ready, b.err, b.text = true, safeName(msg.err.Error()), msg.text
		b.touch()
	default:
		if changed := b.take(msg.text, msg.head, msg.data); changed || !m.factsOf(path).known {
			facts = m.boardFacts(path, b)
		}
	}
	if b.again {
		return m, tea.Batch(facts, m.readBoard(path))
	}
	return m, facts
}

// take — на доске теперь это; ответ — стало иначе.
func (b *boardTab) take(text, head string, data *board.Board) bool {
	if b.ready && b.err == "" && b.text == text && !b.stale {
		return false
	}
	b.stale = false
	b.ready, b.err, b.text, b.head, b.data = true, "", text, head, data
	b.touch()
	b.prune()
	return true
}

// cardLink — ссылка [[имя]] в тексте карточки: знаки [from, to) вместе со скобками.
type cardLink struct {
	from, to int
	target   string // имя#заголовок
}

// cardLinks — ссылки в тексте карточки. Он показывается буквально: кода в нём не бывает.
func cardLinks(text string) []cardLink {
	var out []cardLink
	for _, f := range wikiRe.FindAllStringIndex(text, -1) {
		from := utf8.RuneCountInString(text[:f[0]])
		target, _, _ := strings.Cut(text[f[0]+2:f[1]-2], "|")
		out = append(out, cardLink{from, from + utf8.RuneCountInString(text[f[0]:f[1]]), target})
	}
	return out
}

// ——— Правки ———

// boardLog — история доски, до закрытия вкладки: что изменилось в файле. Трогают её только
// работы (jobs).
type boardLog struct{ undo, redo []textEdit }

// boardOp — действие над доской: правка карточек (change), правка свойств (head), либо
// отмена и возврат.
type boardOp struct {
	change      func(*board.Board)
	head        func(text string) (string, error)
	back, again bool
	field       *boardField // чем набрано: не записалось — откроется снова
}

// boardDoneMsg — действие записано (err — не вышло); дальше — файл, какой он теперь.
type boardDoneMsg struct {
	base string
	b    *boardTab
	text string
	head string
	data *board.Board
	err  error

	field *boardField
}

// boardAct — выполнить действие: на экране сразу, на диск — в фоне, по порядку. Перед
// записью файл перечитывается, и правится свежее содержимое: чужое не затирается.
func (m model) boardAct(b *boardTab, o boardOp) tea.Cmd {
	path := m.boardPath(b)
	if path == "" || !b.ready || b.err != "" || !m.set.Write || inArchive(path) { // путь — её: на экране уже может быть другая вкладка
		return nil
	}
	if o.change != nil {
		b.data = b.data.Clone()
		o.change(b.data)
		b.touch()
		b.prune()
	}
	b.edits++
	b.pending++
	base, ch := m.base, make(chan boardDoneMsg, 1)
	m.jobs.add(func() {
		r := o.run(base, path, &b.log)
		r.base, r.b, r.field = base, b, o.field
		ch <- r
	})
	return func() tea.Msg { return <-ch }
}

// boardEdit — правка карточек, групп и стрелок. change выполняется дважды: над тем, что на
// экране, и над свежим файлом.
func (m model) boardEdit(b *boardTab, change func(*board.Board)) tea.Cmd {
	return m.boardAct(b, boardOp{change: change})
}

// boardProps — правка свойств открытой доски; ok — false: не вышло, внизу — почему.
func (m *model) boardProps(change func(text string) (string, error)) (ok bool) {
	b := m.shownBoard()
	if b == nil || !b.ready || b.err != "" || !m.write() {
		return false
	}
	head := func(text string) (string, error) {
		out, err := change(text)
		if err != nil {
			return "", err
		}
		if raw := rawProps(out); strings.TrimSpace(raw) != "" { // не осталось ничего — нет и пустых ---
			return "---\n" + raw + "\n---\n", nil
		}
		return "", nil
	}
	now, err := head(b.head)
	if err != nil {
		m.err = err.Error()
		return false
	}
	m.err, b.head = "", now
	m.setProps(m.board(), rawProps(now))
	b.later = append(b.later, m.boardAct(b, boardOp{head: func(text string) (string, error) {
		n := propsEnd(text)
		now, err := head(text[:n])
		return now + text[n:], err
	}}))
	return true
}

// boardFacts — свойства и связи доски p — для боковой панели.
func (m model) boardFacts(p string, b *boardTab) tea.Cmd {
	m.setProps(p, rawProps(b.head))
	if m.factsOf(p).links != nil { // дальше их перечитывает readWebs, когда файл ляжет на диск
		return nil
	}
	return m.readWeb(p) // noteweb.go
}

// boardPath — файл доски b; "" — её уже закрыли.
func (m model) boardPath(b *boardTab) string {
	for p, x := range m.boards {
		if x == b {
			return p
		}
	}
	return ""
}

func (o boardOp) run(base, path string, h *boardLog) (r boardDoneMsg) {
	dbFiles.Lock()
	defer dbFiles.Unlock()
	text, err := readIn(base, path)
	if err != nil {
		r.err = err
		return r
	}
	to := text
	from, back := &h.undo, &h.redo
	if o.again {
		from, back = back, from
	}
	switch {
	case o.back || o.again:
		if len(*from) == 0 {
			if r.err = errNothingToUndo; o.again {
				r.err = errNothingToRedo
			}
			break
		}
		last := (*from)[len(*from)-1]
		if to, r.err = last.apply(text); r.err != nil {
			*from = nil // файл изменили мимо доски: ни эту правку, ни прежние уже не отменить
			to = text
		} else {
			*from = (*from)[:len(*from)-1]
		}
	case o.head != nil:
		if to, r.err = o.head(text); r.err != nil {
			to = text
		}
	default:
		head, data, err := parseBoard(text)
		if err == nil {
			o.change(data)
			to, err = data.Format()
			to = head + to
		}
		if r.err = err; err != nil {
			to = text
		}
	}
	if to != text {
		if err := writeIn(base, path, to); err != nil {
			r.err, to = err, text
		} else if e := diff(path, text, to); o.back || o.again {
			*back = append(*back, e.back())
		} else {
			h.redo, h.undo = nil, lastOf(append(h.undo, e.back()))
		}
	}
	r.text = to
	var bad error
	if r.head, r.data, bad = parseBoard(to); r.err == nil {
		r.err = bad
	}
	return r
}

// boardDone — действие записано: на экране — то, что в файле.
func (m model) boardDone(msg boardDoneMsg) (model, tea.Cmd) {
	b := msg.b
	b.pending--
	path := m.boardPath(b)
	if !m.open || msg.base != m.base || path == "" {
		return m, nil
	}
	if msg.err != nil {
		m.err = safeName(msg.err.Error())
		b.stale = true // на экране осталось незаписанное
		if msg.field != nil && b.field == nil && m.shownBoard() == b && m.write() {
			b.field = msg.field
			b.touch()
		}
	}
	if b.pending > 0 {
		return m, nil
	}
	if msg.data == nil {
		return m, m.readBoard(path)
	}
	b.take(msg.text, msg.head, msg.data)
	return m, m.boardFacts(path, b)
}
