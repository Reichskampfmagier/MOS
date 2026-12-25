package main

import (
	"time"

	"magicos/internal/notify"
	"magicos/internal/power"
)

// Наблюдатель (--watch): служба пользователя, которая живёт, пока что-то
// назначено, и сообщает уведомлением, если оно не удалось, — окна в это
// время обычно уже нет. Запускает его power.Manager.Watch.

// Как часто наблюдатель смотрит, что с назначенным: ждёт таймер, идёт
// обновление, ничего нет (может быть, старое только что заменили новым).
const (
	watchWaiting = 30 * time.Second
	watchRunning = 2 * time.Second
	watchEmpty   = 3 * time.Second
)

// watchTries — сколько раз подряд ничего не найти или не прочесть, чтобы
// закончить.
const watchTries = 3

// watcher — что наблюдатель уже видел.
type watcher struct {
	failed  map[string]bool // об этих сбоях уже известно; nil — ещё не смотрел
	staying bool            // идёт обновление, после которого компьютер останется включён
	idle    int             // сколько раз подряд ничего не идёт
}

// step — новое состояние ps: что не удалось с прошлого раза, кончилось ли
// обновление без выключения и через сколько смотреть снова (0 — закончить).
func (w *watcher) step(ps []power.Pending) (failed []power.Pending, stayed bool, next time.Duration) {
	now := map[string]bool{}
	staying := false
	for _, p := range ps {
		switch p.Status {
		case power.Failed:
			now[p.UnitName()] = true
			if w.failed != nil && !w.failed[p.UnitName()] {
				failed = append(failed, p)
			}
		case power.Running:
			next, staying = watchRunning, staying || p.Stay
		case power.Waiting:
			if next == 0 {
				next = watchWaiting
			}
		}
	}
	stayed = w.staying && next == 0 && len(failed) == 0
	w.failed, w.staying = now, staying
	if next > 0 {
		w.idle = 0
		return failed, stayed, next
	}
	if w.idle++; w.idle < watchTries {
		next = watchEmpty
	}
	return failed, stayed, next
}

// watch — работа наблюдателя.
func watch(m *power.Manager) error {
	var w watcher
	for errs := 0; ; {
		ps, err := m.List()
		if err != nil {
			if errs++; errs == watchTries {
				return err
			}
			time.Sleep(watchEmpty)
			continue
		}
		errs = 0
		failed, stayed, next := w.step(ps)
		for _, p := range failed {
			log, _ := m.Log(p)
			notify.Error("powermenu", failedText(p, log))
		}
		if stayed {
			notify.Info("powermenu", "update finished", "the computer stays on")
		}
		if next == 0 {
			return nil
		}
		time.Sleep(next)
	}
}

// failedText — сбой одной строкой: «poweroff after update failed: …».
func failedText(p power.Pending, log []string) string {
	s := p.Action.Name()
	if p.Update {
		s += " after update"
	}
	return s + " failed: " + power.Reason(log)
}
