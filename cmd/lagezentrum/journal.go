package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"time"
)

// Журнал отмены (Ctrl+Z) — как в ex, но хранится в базе
// (.lagezentrum/journal.json): в нём имена из базы, и он переживает
// перезапуск. Запись — одно действие пользователя; в ней шаги, отмена
// идёт по ним с конца. Перед отменой шага проверяется, что всё на месте:
// иначе отмена отказывает словом, а запись остаётся.
//
// Отменённое можно вернуть (Ctrl+Shift+Z): отменённая запись уходит в
// список повтора; новое действие этот список очищает.
//
// Корзина хранит только то, что есть в журнале: запись старше undoDepth
// забывается — и её файлы стираются из корзины насовсем (sweepTrash).
// Удалить пять файлов одним действием — одна запись: они уйдут из корзины
// вместе, через undoDepth действий.

// JournalFile — журнал, от корня базы.
const JournalFile = MarkerDir + "/journal.json"

// JournalMax — сколько последних действий можно отменить, если в настройках не выбрали
// другое.
const JournalMax = 100

// undoDepth — сколько их сейчас (settings.undoMax). Журнал пишут и вне Update: из очереди
// Neovim и правок таблиц.
var undoDepth atomic.Int64

func init() { undoDepth.Store(JournalMax) }

// lastOf — последние действия списка, сколько их можно отменить.
func lastOf[T any](list []T) []T { return list[max(len(list)-int(undoDepth.Load()), 0):] }

var errNothingToUndo = errors.New("nothing to undo")

// Виды шагов.
const (
	opCreate = "create" // создан To (файл или папка)
	opMove   = "move"   // From переименован или перенесён в To
	opTrash  = "trash"  // From убран в корзину под именем Trash

	opArchive = "archive" // From убран в архив, под путь To (archive.go)
	opRestore = "restore" // From возвращён из архива в To
	opEmpty   = "empty"   // From — папка, опустевшая при отправке в архив, удалена
)

// step — шаг действия. Пути — от корня базы.
type step struct {
	Op    string `json:"op"`
	Dir   bool   `json:"dir,omitempty"` // создана папка (opCreate)
	From  string `json:"from,omitempty"`
	To    string `json:"to,omitempty"`
	Trash string `json:"trash,omitempty"`

	Home string    `json:"home,omitempty"` // opRestore: откуда файл попал в архив
	At   time.Time `json:"at,omitzero"`    // и когда
	Made string    `json:"made,omitempty"` // opRestore: верхняя папка, созданная для возврата
}

// record — одно действие пользователя.
type record struct {
	Steps []step    `json:"steps"`
	Time  time.Time `json:"time"`
	Loose bool      `json:"loose,omitempty"` // после него что-то удалили насовсем (journalLoosen)
}

type journalData struct {
	Records []record `json:"records"`
	Redo    []record `json:"redo,omitempty"` // отменённое, что можно вернуть (последнее — в конце)
	Made    []string `json:"made,omitempty"` // папки, созданные заново вместо удалённых насовсем (remake)
}

func loadJournal(base string) (journalData, error) {
	var j journalData
	data, err := os.ReadFile(filepath.Join(base, JournalFile))
	if errors.Is(err, os.ErrNotExist) {
		return j, nil
	}
	if err != nil {
		return j, err
	}
	return j, json.Unmarshal(data, &j)
}

func (j journalData) save(base string) error {
	data, err := json.Marshal(j)
	if err != nil {
		return err
	}
	return writeFileMode(filepath.Join(base, JournalFile), data, 0o600)
}

// journalPush — записать действие в журнал базы. Старше undoDepth —
// забываются.
func journalPush(base string, steps ...step) error {
	return journalAdd(base, time.Now(), steps...)
}

// journalAdd — journalPush с временем действия: по нему действие потом находит
// отмена таблицы (journalTake).
func journalAdd(base string, at time.Time, steps ...step) error {
	j, err := loadJournal(base)
	if err != nil {
		j = journalData{} // битый журнал не мешает работать
	}
	broken := err != nil
	j.Redo = nil // новое действие: отменённое уже не вернуть
	j.add(record{Steps: steps, Time: at})
	if err := j.save(base); err != nil {
		return err
	}
	if broken {
		return nil // прежний журнал не прочитался: корзину не трогаем, вдруг он нужен
	}
	return sweepTrash(base, j)
}

// add — запись в конец журнала; старше undoDepth — забываются.
func (j *journalData) add(r record) {
	j.Records = lastOf(append(j.Records, r))
}

// addRedo — в список повтора; шаги — в прямом порядке.
func (j *journalData) addRedo(steps []step, loose bool) {
	if len(steps) == 0 {
		return
	}
	j.Redo = lastOf(append(j.Redo, record{Steps: steps, Time: time.Now(), Loose: loose}))
}

// reversed — шаги в обратном порядке.
func reversed(s []step) []step {
	out := make([]step, len(s))
	for i := range s {
		out[len(s)-1-i] = s[i]
	}
	return out
}

// sweepTrash — стереть из корзины насовсем всё, на что журнал не
// ссылается.
func sweepTrash(base string, j journalData) error {
	keep := map[string]bool{}
	for _, r := range j.Records {
		for _, s := range r.Steps {
			if s.Op == opTrash {
				keep[s.Trash] = true
			}
		}
	}
	files, info := filepath.Join(base, TrashDir, "files"), filepath.Join(base, TrashDir, "info")
	var first error
	note := func(err error) {
		if err != nil && first == nil {
			first = err
		}
	}
	list, _ := os.ReadDir(files)
	for _, e := range list {
		if !keep[e.Name()] {
			note(os.RemoveAll(filepath.Join(files, e.Name()))) // ссылку — саму, не то, куда ведёт
		}
	}
	list, _ = os.ReadDir(info)
	for _, e := range list {
		if name, ok := strings.CutSuffix(e.Name(), ".trashinfo"); !ok || !keep[name] {
			note(os.Remove(filepath.Join(info, e.Name())))
		}
	}
	return first
}

// journalUndo — отменить последнее действие. Отменилось — запись снята;
// ответ — отменённые шаги. Не вышло — запись остаётся (можно исправить
// причину и отменить снова); уже отменённые шаги этой записи из неё
// убираются.
func journalUndo(base string) ([]step, error) {
	j, err := loadJournal(base)
	if err != nil {
		return nil, err
	}
	if len(j.Records) == 0 {
		return nil, errNothingToUndo
	}
	var done []step
	loose := false
	for len(done) == 0 && len(j.Records) > 0 { // от записи ничего не осталось — отменяется прежняя
		last := &j.Records[len(j.Records)-1]
		loose = last.Loose
		for len(last.Steps) > 0 {
			s := last.Steps[len(last.Steps)-1]
			switch err := j.undo(base, s, loose); {
			case err == nil:
				done = append(done, s)
			case loose && isGone(err): // удалён насовсем: отменять нечего
			default:
				j.addRedo(reversed(done), loose)
				j.save(base)
				return done, fmt.Errorf("cannot undo: %w", err)
			}
			last.Steps = last.Steps[:len(last.Steps)-1]
		}
		j.Records = j.Records[:len(j.Records)-1]
	}
	j.addRedo(reversed(done), loose)
	j.sweepMade(base)
	if err := j.save(base); err != nil {
		return done, err
	}
	if len(done) == 0 {
		return nil, errNothingToUndo
	}
	return done, sweepTrash(base, j)
}

// isGone — того, о чём шаг, больше нет.
func isGone(err error) bool { return errors.Is(err, errGone) || errors.Is(err, fs.ErrNotExist) }

// undo — undoStep; loose — папки, куда файл возвращается, могло уже не стать: тогда она
// создаётся снова.
func (j *journalData) undo(base string, s step, loose bool) error {
	if loose && s.Op == opMove {
		if err := j.remake(base, s.To, s.From); err != nil {
			return err
		}
	}
	if !loose || s.Op == opCreate {
		return undoStep(base, s)
	}
	made := missing(base, s.From) // отмена удаления и отправки в архив создаёт папки сама
	err := undoStep(base, s)
	if err == nil {
		j.Made = append(j.Made, made...)
	}
	return err
}

// remake — папка, куда переезжает from, есть; нет — создать. Нет самого from — ошибка.
func (j *journalData) remake(base, from, to string) error {
	if p, err := basePath(base, from); err != nil {
		return err
	} else if _, err := os.Lstat(p); err != nil {
		return err
	}
	made := missing(base, to)
	if err := mkdirIn(base, parentOf(to)); err != nil {
		return err
	}
	j.Made = append(j.Made, made...)
	return nil
}

// missing — папки базы, которых не хватает, чтобы положить p: вложенные — раньше.
func missing(base, p string) (out []string) {
	if inArchive(p) {
		return nil
	}
	for d := parentOf(p); d != "" && !realDir(base, d); d = parentOf(d) {
		if _, err := os.Stat(filepath.Join(base, d)); err != nil {
			out = append(out, d)
		}
	}
	return out
}

// sweepMade — папки, созданные отменой взамен удалённых, опустев, уходят: человек их не
// создавал.
func (j *journalData) sweepMade(base string) {
	slices.SortFunc(j.Made, func(a, b string) int { return len(b) - len(a) }) // вложенные — раньше
	j.Made = slices.DeleteFunc(slices.Compact(j.Made), func(d string) bool {
		if !realDir(base, d) {
			return true
		}
		p, err := basePath(base, d)
		return err != nil || os.Remove(p) == nil // не пустая — ждёт дальше
	})
}

// journalLoosen — из архива что-то удаляют насовсем: шаги прежних действий о том, чего
// не стало, отмена теперь пропускает — иначе она навсегда упёрлась бы в них.
func journalLoosen(base string) error {
	j, err := loadJournal(base)
	if err != nil {
		return nil // не читается — отменять и так нечего
	}
	for i := range j.Records {
		j.Records[i].Loose = true
	}
	j.Redo = nil // новое действие: отменённое уже не вернуть
	return j.save(base)
}

// journalTake — отменить действие, сделанное в at, где бы в журнале оно ни
// стояло, и убрать его оттуда: у таблицы своя история (tableedit.go). Ответ —
// отменённые шаги.
func journalTake(base string, at time.Time) ([]step, error) {
	j, err := loadJournal(base)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(j.Records, func(r record) bool { return r.Time.Equal(at) })
	if i < 0 {
		return nil, errNothingToUndo // уже отменили в дереве
	}
	r := &j.Records[i]
	var done []step
	for len(r.Steps) > 0 {
		s := r.Steps[len(r.Steps)-1]
		if err := j.undo(base, s, r.Loose); err != nil && !(r.Loose && isGone(err)) {
			if len(done) > 0 {
				j.save(base)
			}
			return done, fmt.Errorf("cannot undo: %w", err)
		}
		done = append(done, s)
		r.Steps = r.Steps[:len(r.Steps)-1]
	}
	j.Records = slices.Delete(j.Records, i, i+1)
	j.sweepMade(base)
	return done, j.save(base)
}

var errNothingToRedo = errors.New("nothing to redo")

// journalRedo — вернуть последнее отменённое: шаги — снова, по порядку;
// запись — опять в журнале (её можно снова отменить). Не вышло — то, что
// успело, в журнале, остальное ждёт в списке повтора.
func journalRedo(base string) ([]step, error) {
	j, err := loadJournal(base)
	if err != nil {
		return nil, err
	}
	if len(j.Redo) == 0 {
		return nil, errNothingToRedo
	}
	last := &j.Redo[len(j.Redo)-1]
	loose := last.Loose
	var done []step
	var failed error
	for len(last.Steps) > 0 {
		s := last.Steps[0]
		var err error
		if loose && s.Op == opMove { // папку могла убрать отмена (sweepMade)
			err = j.remake(base, s.From, s.To)
		}
		if err == nil {
			s, err = redoStep(base, s)
		}
		if err != nil {
			failed = fmt.Errorf("cannot redo: %w", err)
			break
		}
		done = append(done, s)
		last.Steps = last.Steps[1:]
	}
	if len(last.Steps) == 0 {
		j.Redo = j.Redo[:len(j.Redo)-1]
	}
	if len(done) > 0 {
		j.add(record{Steps: done, Time: time.Now(), Loose: loose})
	}
	j.sweepMade(base)
	if err := j.save(base); err != nil {
		return done, err
	}
	if err := sweepTrash(base, j); err != nil && failed == nil {
		failed = err
	}
	return done, failed
}

// redoStep — выполнить шаг снова; ответ — шаг, каким он вышел (в корзине
// новое имя).
func redoStep(base string, s step) (step, error) {
	switch s.Op {
	case opCreate:
		return s, createIn(base, s.To, s.Dir)
	case opMove:
		return s, moveIn(base, s.From, s.To)
	case opTrash:
		name, err := trashItem(base, s.From)
		s.Trash = name
		return s, err
	case opArchive, opRestore:
		return s, archiveStep(base, s, false)
	case opEmpty:
		if p, err := basePath(base, s.From); err == nil {
			os.Remove(p) // в ней снова что-то есть — остаётся
		}
		return s, nil
	}
	return s, fmt.Errorf("unknown step %q", s.Op)
}

// blank — в файле p только пустая строка: её оставляет Neovim, когда всё набранное
// стёрли.
func blank(p string) bool {
	st, err := os.Stat(p)
	if err != nil || st.Size() > 1 {
		return false
	}
	data, err := os.ReadFile(p)
	return err == nil && string(data) == "\n"
}

// journalUncreate — отменить создание файла rel: последнее действие — обычной
// отменой (его можно вернуть), раньше — вынув из середины.
func journalUncreate(base, rel string) ([]step, error) {
	j, err := loadJournal(base)
	if err != nil {
		return nil, err
	}
	for i := len(j.Records) - 1; i >= 0; i-- {
		if s := j.Records[i].Steps; len(s) == 1 && s[0].Op == opCreate && s[0].To == rel {
			if i == len(j.Records)-1 {
				return journalUndo(base)
			}
			return journalTake(base, j.Records[i].Time)
		}
	}
	return nil, errNothingToUndo
}

// undoStep — отменить шаг. Созданное удаляется, только пока оно пустое
// (пустой файл, пустая папка): в корзину ему нельзя — её записи в
// журнале не будет, а написанное в нём не пропадёт без следа.
func undoStep(base string, s step) error {
	switch s.Op {
	case opCreate:
		p, err := basePath(base, s.To)
		if err != nil {
			return err
		}
		st, err := os.Lstat(p)
		if err != nil {
			return fmt.Errorf("%s: %w", s.To, errGone)
		}
		if st.IsDir() {
			if list, err := os.ReadDir(p); err != nil || len(list) > 0 {
				return fmt.Errorf("%s: not empty", s.To)
			}
		} else if !st.Mode().IsRegular() || st.Size() > 0 && !blank(p) && !blankSheet(p) {
			return fmt.Errorf("%s: not empty", s.To)
		}
		return os.Remove(p)
	case opMove:
		return moveIn(base, s.To, s.From)
	case opTrash:
		return restoreItem(base, s.Trash, s.From)
	case opArchive, opRestore:
		return archiveStep(base, s, true)
	case opEmpty:
		return mkdirIn(base, s.From)
	}
	return fmt.Errorf("unknown step %q", s.Op)
}
