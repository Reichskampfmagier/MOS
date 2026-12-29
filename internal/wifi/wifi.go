// Package wifi — окно Wi-Fi MOS: верхний блок с антенной, список сетей,
// VPN. Wi-Fi ведёт iwd, окно показывает и меняет его состояние по D-Bus.
// Своих служб нет.
//
// Окно живёт в двух программах: в утилите wifi (cmd/wifi) — целиком, и в
// установщике (cmd/install) — мини-версией: только вкладка available и
// антенна, внутри чужого окна.
package wifi

import (
	"time"

	"mos/internal/bluez"
	"mos/internal/theme"
)

// WindowUnit — служба systemd пользователя с окном wifi: через неё окно
// всегда одно.
const WindowUnit = "mos-wifi.service"

// Options — где и как показывается окно.
type Options struct {
	// Window — в своём окне (wifi --window): рамка, на весь экран окна.
	Window bool
	// Mini — только вкладка available и антенна, без known и vpn; строка
	// vpn в показаниях — адрес интерфейса.
	Mini bool
	// Embedded — внутри другой программы: выход (q, Esc) не закрывает
	// программу, а присылает DoneMsg; кадр берут из View().Content.
	Embedded bool
	// Bluetooth — открыть сразу вкладку bluetooth (команда bluetooth).
	Bluetooth bool
}

// Width — ширина окна с антенной в знаках: уже — антенна прячется.
const Width = blockW

// Model — окно. Хозяин встроенного окна передаёт ему все сообщения
// (клавиши — пока окно открыто), кадр берёт из View().Content, а
// подсказки клавиш (Hints) рисует у себя.
type Model = model

// DoneMsg — встроенное окно закрыли (q или Esc): программе-хозяину пора
// убрать его и вернуться к себе. Само окно живёт дальше: его можно
// открыть снова.
type DoneMsg struct{}

// New подключается к iwd и возвращает окно.
func New(o Options) (Model, error) {
	w, err := watch()
	if err != nil {
		return model{}, err
	}
	m := newModel(w)
	m.window, m.mini, m.embedded = o.Window, o.Mini, o.Embedded
	if o.Mini {
		return m, nil
	}
	c, err := bluez.Watch()
	if err != nil {
		return model{}, err
	}
	m.bt = newBTData(c)
	if o.Bluetooth {
		m.tab = tabBT
	}
	return m, nil
}

// finishWait — сколько Finish ждёт самое долгое: включение нового VPN,
// выключение прежнего, возврат назад и автозапуск.
func finishWait() time.Duration { return 3*vpnWait + helperLimit }

// Finish ждёт, пока закончится смена VPN, если программу закрыли посреди неё
// (закрыли окно, пришёл сигнал). Вызывается, когда окна уже нет.
func (m Model) Finish() {
	done := make(chan struct{})
	go func() { m.jobs.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(finishWait()):
	}
	if m.bt.c != nil {
		m.bt.c.Close() // компьютер снова не виден
	}
}

// ShowBluetooth — сообщение окну: открыть вкладку bluetooth.
func ShowBluetooth() any { return showTabMsg{} }

// Hints — подсказки клавиш для того, что сейчас под курсором.
func (m Model) Hints() []theme.KeyHint { return m.hints() }

// Connected — Wi-Fi подключён и получил адрес: сеть (имя — для показа, без
// управляющих знаков) и адрес. ok — можно пользоваться сетью.
func (m Model) Connected() (network, addr string, ok bool) {
	s := m.status()
	if s.kind != kConnected || s.device == "" {
		return "", "", false
	}
	addr = ifaceAddr(s.device)
	return theme.Safe(s.network), addr, addr != ""
}

// Blur — окно видно, но клавиши идут не ему (курсор у хозяина): курсор в
// окне не рисуется. on false — курсор снова в окне.
func (m Model) Blur(on bool) Model {
	m.blurred = on
	return m
}
