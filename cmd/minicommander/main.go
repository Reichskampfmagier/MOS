// minicommander — мозг строчного проводника ex: показывает список текущей
// папки; на Enter пишет абсолютный путь папки в файл из argv[1] и выходит.
// Переход в папку делает шелл-функция ex (dist/bash/ex.bash): программа не
// может поменять каталог родительского шелла — для этого нужен временный
// файл между ними (тот же трюк, что у yazi, lf и broot).
package main

import (
	"fmt"
	"os"
	"os/signal"
	"sync/atomic"
	"syscall"

	tea "charm.land/bubbletea/v2"

	"magicos/internal/theme"
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: minicommander <result-file>")
		os.Exit(2)
	}
	dir, err := os.Getwd()
	if err != nil {
		fail(err)
	}
	m := newModel(theme.New(), dir, os.Args[1])
	// Мышь: окно начнётся на строке курсора — спросить терминал до
	// запуска Bubble Tea (потом ответ достался бы ему).
	if row, h, ok := theme.CursorRow(); ok {
		m.frame = theme.NewInlineFrame(row, h)
	}
	// tea.NewProgram копирует модель по значению: send надо ставить
	// замыканием-переходником, иначе внутри программы он останется nil
	// и сообщения из фона до модели не дойдут.
	var p *tea.Program
	m.send = func(msg tea.Msg) { p.Send(msg) }
	p = tea.NewProgram(m)
	// Закрыли окно терминала (SIGHUP): без этого программа умерла бы на
	// месте, оставив недоделанную копию. Операция отменяется, как по C.
	var closed atomic.Bool
	hup := make(chan os.Signal, 1)
	signal.Notify(hup, syscall.SIGHUP)
	go func() {
		<-hup
		closed.Store(true)
		m.bg.cancel()
		p.Kill()
	}()
	// Строчная — без alt-screen: блок рисуется прямо под командой.
	final, err := p.Run()
	if fm, ok := final.(model); ok {
		fm.stopWatch()
	}
	m.bg.stop() // операция убрала за собой, буфер обмена записан
	if err != nil && !closed.Load() {
		fail(err)
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, theme.New().Error.Render("minicommander: "+err.Error()))
	os.Exit(1)
}
