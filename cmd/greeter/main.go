// greeter — экран входа MagicOS. Его запускает greetd на tty1 вместо
// обычного входа в консоли: cage (оконный сервер на одно окно), в нём kitty
// на весь экран, в kitty — эта программа (dist/greeter/greetd.toml). Вход —
// как в консоли: логин, потом пароль в том же поле. Пароль проверяет сам
// greetd через PAM, программа только передаёт набранное. После входа
// greetd запускает сессию человека: /usr/lib/magicos/sway-session.
//
//	greeter         — под greetd;
//	greeter --demo  — понарошку, в обычном kitty: любой логин, пароль magic,
//	                  автосон — по кругу каждые 30 секунд.
package main

import (
	"fmt"
	"log/syslog"
	"os"
	"time"

	tea "charm.land/bubbletea/v2"

	"magicos/internal/theme"
)

// sessionCmd — сессия человека после входа.
var sessionCmd = []string{"/usr/lib/magicos/sway-session"}

func main() {
	var g greeter
	d := &demo{}
	switch {
	case len(os.Args) == 1:
		gd, err := dialGreetd()
		if err != nil {
			fail(err)
		}
		g = gd
	case len(os.Args) == 2 && os.Args[1] == "--demo":
		g = d
	default:
		fmt.Fprintln(os.Stderr, "usage: greeter [--demo]")
		os.Exit(2)
	}
	m := newModel(g, sessionCmd)
	m.demo = g == greeter(d)
	logged = !m.demo
	if m.demo {
		m.readSleep = demoSleep(time.Now())
	}
	out, err := tea.NewProgram(m).Run()
	if err != nil {
		fail(err)
	}
	fm := out.(model)
	fmt.Print(fm.logo.Forget()) // картинки логотипа больше не нужны терминалу
	if fm.err != nil {
		fail(fm.err)
	}
	if d.started != "" {
		fmt.Println("demo: session would start for " + d.started)
	}
}

// logged — ошибку писать и в журнал (journalctl -t magicos-greeter): под
// greetd окно с ней сразу закрывается. Не вышло — не беда.
var logged = os.Getenv("GREETD_SOCK") != ""

func fail(err error) {
	if logged {
		if w, lerr := syslog.New(syslog.LOG_ERR|syslog.LOG_AUTH, "magicos-greeter"); lerr == nil {
			w.Err(err.Error())
			w.Close()
		}
	}
	fmt.Fprintln(os.Stderr, theme.New().Error.Render("greeter: "+err.Error()))
	os.Exit(1)
}
