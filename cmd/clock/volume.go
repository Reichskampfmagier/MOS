package main

import (
	"magicos/internal/clock"
)

// Громкость сигнала меняется в настройках (settings.go): ←/→ — на
// VolumeStep тише или громче, Enter — сохранить и сразу послушать.

// VolumeStep — шаг громкости, %.
const VolumeStep = 5

// VolumeSteps — сколько шагов на шкале.
const VolumeSteps = 100 / VolumeStep

// volSetMsg — служба сохранила громкость и сыграла пробу.
type volSetMsg struct{ err error }

// volumeDone — служба ответила: громкость сохранена (свежая придёт со
// списками по сигналу Changed).
func (m model) volumeDone(msg volSetMsg) (model, error) {
	if msg.err != nil {
		return m, msg.err
	}
	m.volume = m.set.vol
	return m, nil
}

// serviceSettings — настройки из службы. nil — служба не ответила (она
// старше окна и такой ещё не знает): остаётся то, что было.
type serviceSettings struct {
	volume   *int         // громкость сигнала, %
	sleep    *clock.Sleep // время сна
	daylight *bool        // показывать ли световой день
	compact  *bool        // открывать ли окно в компактном режиме
}

// fetchSettings спрашивает настройки. Ошибка одной не мешает ни другим, ни
// спискам.
func fetchSettings(c *clock.Client) serviceSettings {
	return serviceSettings{answer(c.Volume()), answer(c.Sleep()), answer(c.Daylight()), answer(c.Compact())}
}

func answer[T any](v T, err error) *T {
	if err != nil {
		return nil
	}
	return &v
}

func (s serviceSettings) apply(m *model) {
	if s.volume != nil {
		m.volume = *s.volume
	}
	if s.sleep != nil {
		m.sleep = *s.sleep
	}
	if s.daylight != nil {
		m.daylight = *s.daylight
	}
	if s.compact != nil {
		m.compactDef = *s.compact
	}
}
