package main

import (
	"strings"
	"time"

	"github.com/godbus/dbus/v5"
)

// Settle — сколько ждать после сигнала: udisks2 шлёт их пачкой, а список
// перечитываем один раз.
const Settle = 100 * time.Millisecond

// watchDisks сообщает в канал, что у дисков что-то изменилось: вставили,
// вынули, смонтировали. Меняет список udisks2, мы только слушаем его сигналы.
// nil — слушать некого; закрытый канал — шина пропала.
func watchDisks() <-chan struct{} {
	conn, err := dbus.ConnectSystemBus()
	if err != nil {
		return nil
	}
	signals := make(chan *dbus.Signal, 64)
	conn.Signal(signals)
	for _, match := range [][]dbus.MatchOption{
		{dbus.WithMatchSender(udisksDest), dbus.WithMatchPathNamespace(udisksRoot)},
		// udisks2 перезапустили — сигналы могли пропасть.
		{dbus.WithMatchSender("org.freedesktop.DBus"), dbus.WithMatchMember("NameOwnerChanged"),
			dbus.WithMatchArg(0, udisksDest)},
	} {
		if err := conn.AddMatchSignal(match...); err != nil {
			conn.Close()
			return nil
		}
	}
	// udisks2 запускается по обращению: без этого сигналов не было бы.
	if err := conn.Object(udisksDest, udisksManager).Call("org.freedesktop.DBus.Peer.Ping", 0).Err; err != nil {
		conn.Close()
		return nil
	}

	changed := make(chan struct{}, 1)
	changed <- struct{}{} // что-то могло измениться, пока подписывались
	go func() {
		defer close(changed)
		var settled <-chan time.Time
		for {
			select {
			case s, ok := <-signals:
				if !ok {
					return
				}
				if settled == nil && aboutDisks(s) {
					settled = time.After(Settle)
				}
			case <-settled:
				settled = nil
				select {
				case changed <- struct{}{}:
				default: // прошлое сообщение ещё не забрали — хватит его
				}
			}
		}
	}()
	return changed
}

// aboutDisks — сигнал о дисках, а не о ходе работ самого udisks2 (jobs).
func aboutDisks(s *dbus.Signal) bool {
	if s.Name == "org.freedesktop.DBus.NameAcquired" {
		return false // это шина — о нашем подключении
	}
	const jobs = udisksRoot + "/jobs/"
	if len(s.Body) > 0 {
		if p, ok := s.Body[0].(dbus.ObjectPath); ok && strings.HasPrefix(string(p), jobs) {
			return false
		}
	}
	return !strings.HasPrefix(string(s.Path), jobs)
}
