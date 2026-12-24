package main

import (
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// Вопросы: действие ставит вопрос, подтверждает его всегда Enter, Esc и
// любая другая клавиша снимают, повторная клавиша действия ничего не
// меняет. Здесь же — действия за вопросами: корзина, удаление, отмена.

// askKind — о чём спрашивает окно.
type askKind int

const (
	askNone   askKind = iota
	askTrash          // «trash?»: выделенное — в корзину
	askRemove         // «delete forever?»: корзина не взяла — удалить насовсем
	askWait           // «wait?»: выйти, когда кончится операция
	askCancel         // «cancel?»: отменить операцию
	askPurge          // «delete forever?» в корзине
	askSkip           // «skip?»: отмена (Ctrl+Z) не выходит — забыть эту запись
)

// askKey — клавиша, которая задаёт этот вопрос: повторное нажатие ничего
// не меняет.
func askKey(a askKind) string {
	switch a {
	case askTrash, askRemove, askPurge:
		return "x"
	case askWait:
		return "q"
	case askCancel:
		return "c"
	}
	return "ctrl+z"
}

// enterGuard — сколько после вопроса, который появился или исчез сам,
// Enter не считается: он из прошлой серии нажатий. Вопрос «delete
// forever?» приходит сразу за Enter на «trash?», и второй Enter той же
// привычной серии не должен удалить насовсем.
const enterGuard = 500 * time.Millisecond

// free — человек ничем не занят: ни меню, ни поля, ни вопроса, ни
// подсказок на экране.
func (m model) free() bool {
	return m.menu == menuNone && m.confirm == "" && !m.filterInput && !m.renameInput && !m.help
}

// dropQuestion — вопрос снят.
func (m *model) dropQuestion() {
	m.confirm, m.ask, m.askPaths, m.askLeave = "", askNone, nil, stay
}

// questionKey — клавиша, пока висит вопрос; prevErr — причина, показанная
// вместе с ним.
func (m *model) questionKey(k, prevErr string) {
	switch k {
	case askKey(m.ask):
		m.err = prevErr
		return
	case "enter":
	default:
		m.dropQuestion()
		return
	}
	ask, paths, leave := m.ask, m.askPaths, m.askLeave
	m.dropQuestion()
	switch ask {
	case askTrash:
		m.trash(paths)
	case askRemove:
		m.remove(paths)
	case askPurge:
		m.purge(paths)
	case askWait:
		m.leave = leave
	case askCancel:
		if m.op != nil {
			m.op.cancel()
		}
	case askSkip:
		m.jr.pop()
	}
}

// askToTrash — X: вопрос «trash?»; выделенное уходит в корзину после
// Enter. В самой корзине — «delete forever?»: удалить насовсем.
// Без выделения ничего не происходит: строка под курсором не удаляется.
// Выделенное может быть скрыто поиском, поэтому число видно сразу.
func (m *model) askToTrash() {
	if m.busy() {
		return
	}
	paths := m.selPaths()
	if len(paths) == 0 {
		return
	}
	if m.bin != nil {
		m.askForever(askPurge, paths)
		return
	}
	m.confirm, m.ask, m.askPaths = "trash?", askTrash, paths
	if len(paths) > 1 {
		m.confirm = fmt.Sprintf("trash %d?", len(paths))
	}
}

// askForever — вопрос «delete forever?» о paths.
func (m *model) askForever(ask askKind, paths []string) {
	m.confirm, m.ask, m.askPaths = "delete forever?", ask, paths
	if len(paths) > 1 {
		m.confirm = fmt.Sprintf("delete %d forever?", len(paths))
	}
}

// askToCancel — C: отменить идущую операцию.
func (m *model) askToCancel() {
	if m.op != nil {
		m.confirm, m.ask = "cancel?", askCancel
	}
}

// questionRow — строка списка, у которой стоит вопрос: он про одну вещь,
// и её видно. Иначе −1 — вопрос стоит под списком и называет вещь сам.
func (m model) questionRow() int {
	if len(m.askPaths) != 1 || m.menu != menuNone { // askPaths есть только у вопросов об удалении
		return -1
	}
	lo, hi := m.window()
	for i := lo; i < hi; i++ {
		if filepath.Join(m.dir, m.view[i].name) == m.askPaths[0] {
			return i
		}
	}
	return -1
}

// questionText — вопрос под списком: про одну вещь — с её именем.
func (m model) questionText() string {
	if len(m.askPaths) != 1 {
		return m.confirm
	}
	name := filepath.Base(m.askPaths[0])
	for _, e := range m.entries {
		if filepath.Join(m.dir, e.name) == m.askPaths[0] {
			name = e.label()
		}
	}
	name = safe(name)
	if m.ask != askTrash {
		return "delete " + name + " forever?"
	}
	return "trash " + name + "?"
}

// trash — Enter на «trash?»: каждый путь — в корзину отдельно (в фоне).
// Ушедшее в корзину — в журнал (Ctrl+Z вернёт), даже если с другими путями
// не вышло. Не вышло — причина видна, и только для тех путей, что ещё на
// месте и не держат смонтированный диск, — отдельный вопрос «delete
// forever?». Человек за это время что-то нажал — только причина: Enter,
// нажатый для другого дела, не должен удалить насовсем.
func (m *model) trash(paths []string) {
	touch := m.touch
	m.runOp("trash", func(j *job) func(*model) {
		var done []trashed
		var left []string
		var f fails
		for _, p := range paths {
			if j.canceled() != nil {
				break
			}
			t, err := trashOne(p)
			if err != nil {
				f.add(err)
				if exists(p) && !hasMount(p) {
					left = append(left, p)
				}
				continue
			}
			done = append(done, t)
		}
		return func(m *model) {
			if len(done) > 0 {
				m.jr.push(deletedEntry(done))
			}
			m.reload() // ушедшее из папки уходит и из выделения
			switch f.n {
			case 0:
				return
			case 1:
				m.report("not trashed: " + say(f.first))
			default:
				m.report(fmt.Sprintf("%d not trashed: %s", f.n, say(f.first)))
			}
			if len(left) > 0 && m.touch == touch && m.free() {
				m.askForever(askRemove, left)
				m.deaf = time.Now().Add(enterGuard)
			}
		}
	})
}

// remove — Enter на «delete forever?»: удалить насовсем (в фоне;
// RemoveAll необратим, в журнал не попадает).
func (m *model) remove(paths []string) {
	m.runOp("delete", func(j *job) func(*model) {
		var f fails
		for _, p := range paths {
			if j.canceled() != nil {
				break
			}
			if hasMount(p) { // диск могли смонтировать, пока висел вопрос
				f.add(fmt.Errorf("%w: %s", errMount, filepath.Base(p)))
				continue
			}
			f.add(os.RemoveAll(p))
		}
		return func(m *model) {
			m.reload() // удалённое уходит и из выделения
			m.report(f.text())
		}
	})
}

// undoOp — Ctrl+Z: отменить последнюю операцию журнала (в фоне). Успех —
// запись снята. Отказ — причина словами, запись остаётся (сорвалось
// посередине — в ней то, что ещё не отменено), и вопрос «skip?»: Enter
// забывает её, и Ctrl+Z идёт к более ранним. Пока отмена идёт, другие
// операции не начинаются, поэтому последняя запись к её концу та же.
func (m *model) undoOp() {
	if m.busy() {
		return
	}
	e, ok := m.jr.peek()
	if !ok {
		m.err = errNothingToUndo.Error()
		return
	}
	touch := m.touch
	m.runOp("undo", func(j *job) func(*model) {
		rest, err := undoEntry(e, j)
		canceled := j.canceled() != nil
		return func(m *model) {
			m.jr.undone(rest, err)
			m.reload()
			if err == nil || canceled {
				return
			}
			m.report(say(err))
			if m.touch == touch && m.free() {
				m.confirm, m.ask = "skip?", askSkip
			}
		}
	})
}
