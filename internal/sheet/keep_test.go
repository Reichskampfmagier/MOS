package sheet

import (
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/xuri/excelize/v2"

	"mos/internal/theme"
)

// slowly — лист, где записи идут в фоне, а ответы приходят, только когда их позовут.
func slowly(t *testing.T, data []byte) (*window, *[]tea.Cmd, *sync.WaitGroup) {
	w := sheet(t, data)
	jobs := make(chan func(), 1000)
	var left sync.WaitGroup
	go func() {
		for fn := range jobs {
			fn()
			left.Done()
		}
	}()
	t.Cleanup(func() { close(jobs) })
	w.tab.env.Job = func(fn func()) { left.Add(1); jobs <- fn }
	var cmds []tea.Cmd
	return w, &cmds, &left
}

func (w *window) quick(cmds *[]tea.Cmd, list ...string) {
	for _, k := range list {
		msg := tea.KeyPressMsg{Code: codes[k]}
		if mod, rest, ok := strings.Cut(k, "+"); ok && mod == "ctrl" {
			msg = tea.KeyPressMsg{Code: []rune(rest)[0], Mod: tea.ModCtrl}
		} else if msg.Code == 0 {
			msg = tea.KeyPressMsg{Code: []rune(k)[0], Text: k}
		}
		cmd, _ := w.tab.Key(msg, theme.Key(msg), true)
		*cmds = append(*cmds, cmd)
	}
}

// Нажатое, пока книга перечитывается, выполняется по порядку.
func TestKeysWait(t *testing.T) {
	t.Parallel()
	w, cmds, left := slowly(t, nil)
	w.quick(cmds, "1", "enter", "down", "2", "enter", "left", "ctrl+a", "right", "7", "enter", "ctrl+z", "8", "enter", "ctrl+z", "ctrl+z", "9", "enter")
	for _, c := range *cmds {
		w.run(c)
	}
	left.Wait()
	w.disk("A1", "1", "A2", "9", "A3", "")
	w.top("A2  9")
}

// Из листа ушли, не дождавшись: правки — на диске.
func TestLeaveWhileBusy(t *testing.T) {
	t.Parallel()
	w, cmds, left := slowly(t, nil)
	w.quick(cmds, "1", "enter", "left", "ctrl+a", "right", "2", "enter")
	if _, ok := w.tab.Finish(); !ok {
		t.Fatal("не ушли")
	}
	left.Wait()
	w.disk("A1", "1", "A2", "2")
}

// Отменять нечего — прежняя правка всё равно записана.
func TestNothingToUndo(t *testing.T) {
	t.Parallel()
	w, cmds, left := slowly(t, nil)
	w.quick(cmds, "1", "enter", "ctrl+z", "ctrl+z", "ctrl+z", "2", "enter")
	for _, c := range *cmds {
		w.run(c)
	}
	left.Wait()
	w.disk("A1", "2")
}

// big — rows строк по десять ячеек, последний столбец — формулы.
func big(t testing.TB, rows int) []byte {
	t.Helper()
	f := excelize.NewFile()
	s, err := f.NewStreamWriter("Sheet1")
	if err != nil {
		t.Fatal(err)
	}
	for r := 1; r <= rows; r++ {
		row := make([]any, 10)
		for c := range row {
			row[c] = r * c
		}
		row[9] = excelize.Cell{Formula: fmt.Sprintf("B%d+C%d", r, r)}
		if err := s.SetRow(Ref{1, r}.String(), row); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Flush(); err != nil {
		t.Fatal(err)
	}
	buf, err := f.WriteToBuffer()
	if err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// Окно не ждёт сборки файла: ни одно нажатие и ни один кадр не занимают столько, сколько
// она. Мерка — сама сборка на этой же машине, а не секунды.
func TestWindowNeverWaits(t *testing.T) {
	data := big(t, 10_000)
	d := open(t, data)
	start := time.Now()
	fill(t, d, "A1", "5")
	if _, err := d.Bytes(); err != nil {
		t.Fatal(err)
	}
	build := time.Since(start)
	w, cmds, left := slowly(t, data)
	look := Look{St: theme.New(), Focus: true}
	var took []time.Duration
	for _, k := range []string{"5", "enter", "down", "6", "enter", "ctrl+z", "down", "left", "ctrl+a", "x", "enter", "right", "7", "enter"} {
		start := time.Now()
		w.quick(cmds, k)
		w.tab.View(look)
		took = append(took, time.Since(start))
	}
	if worst := slices.Max(took); worst > build/3 {
		t.Errorf("сборка файла %v, а окно стояло %v", build, worst)
	}
	took = nil // и ответы из фона окно принимает так же быстро
	for len(*cmds) > 0 {
		cmd := (*cmds)[0]
		if *cmds = (*cmds)[1:]; cmd == nil {
			continue
		}
		switch m := cmd().(type) {
		case tea.BatchMsg:
			*cmds = append(*cmds, m...)
		case Msg:
			start := time.Now()
			*cmds = append(*cmds, m.Handle())
			w.tab.View(look)
			took = append(took, time.Since(start))
		}
	}
	left.Wait()
	if worst := slices.Max(took); worst > build/3 {
		t.Errorf("сборка файла %v, а ответ принимался %v", build, worst)
	}
	t.Log("сборка", build, "худший ответ", slices.Max(took))
}
