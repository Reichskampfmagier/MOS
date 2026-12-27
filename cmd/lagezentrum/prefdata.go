package main

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/neovim/go-client/nvim"
)

// Что окно настроек (prefs.go) узнаёт о базе и что в ней стирает: журнал отмены короче,
// корзина пустая. Всё — в фоне.

// prefInfo — о базе: сколько в ней файлов, сколько места занимает она вся и корзина.
type prefInfo struct {
	known       bool
	files       int
	size, trash int64
	trashed     int // файлов в корзине
}

type prefInfoMsg struct {
	base string
	info prefInfo
}

// readInfo — посчитать.
func readInfo(base string) tea.Cmd {
	if base == "" {
		return nil
	}
	return func() tea.Msg {
		in := prefInfo{known: true}
		root, err := realBase(base)
		if err != nil {
			return prefInfoMsg{base, prefInfo{}}
		}
		trash := filepath.Join(root, TrashDir, "files") + "/"
		filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil // не читается — считается остальное
			}
			st, err := d.Info()
			if err != nil {
				return nil
			}
			in.size += st.Size()
			switch rel := strings.TrimPrefix(p, root); {
			case strings.HasPrefix(p, trash):
				in.trash += st.Size()
				in.trashed++
			case !strings.HasPrefix(rel, ".") && !strings.Contains(rel, "/."):
				in.files++
			}
			return nil
		})
		return prefInfoMsg{base, in}
	}
}

// sizeWord — размер коротко: «12 KB», «1.4 GB».
func sizeWord(n int64) string {
	if n < 1000 {
		return fmt.Sprint(n, " B")
	}
	v, unit := float64(n), ""
	for _, u := range []string{"KB", "MB", "GB", "TB"} {
		if v, unit = v/1000, u; v < 999.5 {
			break
		}
	}
	if v < 9.95 {
		return fmt.Sprintf("%.1f %s", v, unit)
	}
	return fmt.Sprintf("%.0f %s", v, unit)
}

// prefDoneMsg — onBase выполнено.
type prefDoneMsg struct {
	base string
	err  error
}

// onBase — do над базой в фоне, в очереди Neovim: туда же, по порядку, пишут журнал
// операции дерева.
func (m model) onBase(do func(base string) error) tea.Cmd {
	base, ed, down := m.base, m.ed, m.nvimDown
	if base == "" {
		return nil
	}
	return func() tea.Msg {
		err, ok := inNvim(ed, down, func(*nvim.Nvim) error { return do(base) })
		if !ok {
			err = errLost
		}
		return prefDoneMsg{base, err}
	}
}

// trashedBy — имена в корзине, на которые ссылаются записи list.
func trashedBy(list []record) map[string]bool {
	out := map[string]bool{}
	for _, r := range list {
		for _, s := range r.Steps {
			if s.Op == opTrash {
				out[s.Trash] = true
			}
		}
	}
	return out
}

// countErased — сколько файлов уйдёт из корзины, если отменить можно станет столько
// действий, сколько в q.set.
func countErased(q erasedMsg) tea.Cmd {
	return func() tea.Msg {
		j, err := loadJournal(q.base)
		if err != nil {
			q.err = err
			return q
		}
		cut := max(len(j.Records)-q.set.undoMax(), 0)
		keep := trashedBy(j.Records[cut:])
		for name := range trashedBy(j.Records[:cut]) {
			if keep[name] {
				continue
			}
			filepath.WalkDir(filepath.Join(q.base, TrashDir, "files", name), func(_ string, d fs.DirEntry, err error) error {
				if err == nil {
					q.files += btoi(!d.IsDir())
				}
				return nil
			})
		}
		return q
	}
}

// trimJournal — забыть действия старше undoDepth и стереть из корзины, что было в них.
func trimJournal(base string) error {
	j, err := loadJournal(base)
	if err != nil {
		return err
	}
	j.Records, j.Redo = lastOf(j.Records), lastOf(j.Redo)
	if err := j.save(base); err != nil {
		return err
	}
	return sweepTrash(base, j)
}

// emptyTrash — стереть всё, что в корзине. Удаления уходят из журнала: отменять их нечем,
// и отмена упёрлась бы в них. Остальные действия отменяются, как прежде, а те, чьих файлов
// больше нет, пропускаются (record.Loose).
func emptyTrash(base string) error {
	j, err := loadJournal(base)
	if err != nil {
		return sweepTrash(base, journalData{}) // журнал не читается: отменять и так нечего
	}
	if len(trashedBy(j.Records)) > 0 {
		for i := range j.Records {
			r := &j.Records[i]
			r.Loose = true
			r.Steps = slices.DeleteFunc(r.Steps, func(s step) bool { return s.Op == opTrash })
		}
		j.Records = slices.DeleteFunc(j.Records, func(r record) bool { return len(r.Steps) == 0 })
		if err := j.save(base); err != nil {
			return err
		}
	}
	return sweepTrash(base, j)
}

// prefDone — стёрто: размеры — заново.
func (m model) prefDone(msg prefDoneMsg) (model, tea.Cmd) {
	if msg.base != m.base {
		return m, nil
	}
	if msg.err != nil {
		if m.prefs.open {
			m.prefs.err = errWord(msg.err)
		} else {
			m.err = errWord(msg.err)
		}
	}
	if !m.prefs.open {
		return m, nil
	}
	return m, readInfo(m.base)
}

// placeName — где база: словами.
func placeName(base string) string {
	if base == arkanBase() {
		return "arkancrypt archive"
	}
	if home, err := os.UserHomeDir(); err == nil && (base == home || strings.HasPrefix(base, home+"/")) {
		return "~" + base[len(home):]
	}
	return base
}
