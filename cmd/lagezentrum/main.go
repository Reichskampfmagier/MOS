// lagezentrum — база знаний MOS: дерево заметок слева, редактор
// (встроенный Neovim) в центре. Полноэкранная утилита для kitty, команда
// запуска — lage. План — docs/specs/lagezentrum.md; сейчас — этап 1.2:
// база в архиве arkancrypt.
package main

import (
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	tea "charm.land/bubbletea/v2"

	"mos/internal/theme"
)

// TestFile — заметка с пробными метками (marks.go).
const TestFile = "test.md"

// QuitWait — сколько выход ждёт записи правок.
const QuitWait = 3 * time.Second

// MaxFPS — частота кадров: наибольшая, какую позволяет Bubble Tea.
const MaxFPS = 120

func main() {
	if len(os.Args) > 1 {
		fmt.Fprintln(os.Stderr, "usage: lage")
		os.Exit(2)
	}
	cwd, err := workDir()
	if err != nil {
		fail(err)
	}
	// Своя рабочая папка — тоже вне архива: запустили lage из базы —
	// архив всё равно не занят.
	if err := os.Chdir(cwd); err != nil {
		fail(err)
	}

	m := newModel(loadSettings())
	m.envBase, m.cwd, m.out = os.Getenv(BaseEnv), cwd, &sender{}
	m.mounts = openMounts()
	// Кадр выводится на экран по таймеру Bubble Tea: при 120 кадрах в
	// секунду знак ждёт его вдвое меньше, чем при обычных 60
	// (latency_test.go, замер — в отчёте шага 1.1.8).
	p := tea.NewProgram(m, tea.WithFPS(MaxFPS))
	m.out.send = p.Send
	hup := make(chan os.Signal, 1)
	signal.Notify(hup, syscall.SIGHUP) // окно терминала закрыли — выйти, как по Ctrl+Q
	go func() {
		<-hup
		p.Quit()
	}()
	final, err := p.Run()

	if fm, ok := final.(model); ok {
		if fm.move != nil { // базу переносят: недоделанная копия убирается, а решённое — до конца
			fm.move.stop()
			if fm.move.started.Load() {
				<-fm.move.ended
			}
		}
		if fm.drag || fm.dragSide { // вышли, не отпустив границу: ширина всё равно запоминается
			if err := fm.set.save(); err != nil {
				fmt.Fprintln(os.Stderr, theme.New().Error.Render("lagezentrum: settings: "+err.Error()))
			}
		}
		fmt.Print(fm.logoPics.Forget(), fm.sortPics.Forget(), fm.markPics.Forget(), fm.headPics.pics.Forget(), fm.dropPic.forget()) // картинки больше не нужны терминалу
		fmt.Print(fm.graph.forget(), fm.nearPic.forget(), fm.boardPic.forget())
		if cmd := fm.saveTree(); cmd != nil { // раскрытые папки и курсор — в базу
			if msg, _ := cmd().(treeSavedMsg); msg.err != nil {
				fmt.Fprintln(os.Stderr, theme.New().Error.Render("lagezentrum: tree: "+msg.err.Error()))
			}
		}
		fm.watch.Close()
		fm.tableWatch.Close()
		fm.jobs.wait(QuitWait) // правки таблиц — на диск
		if fm.ed != nil {
			fm.ed.save() // до остановки: запросы выполняются по очереди
			fm.ed.stop()
		}
	}
	if err != nil {
		fail(err)
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, theme.New().Error.Render("lagezentrum: "+err.Error()))
	os.Exit(1)
}
