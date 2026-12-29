package polkit

import (
	"fmt"
	"strings"

	"github.com/godbus/dbus/v5"
)

// Refused — пароль не принят, и PAM объяснил почему: например, вход
// заблокирован после неверных попыток (pam_faillock). Дело не в пароле.
type Refused []string

func (r Refused) Error() string { return strings.Join(r, " · ") }

// NewSession — агент всей сессии (gatekeeper): отвечает на запросы любых
// программ, у которых нет своего агента. Запросы ждут по одному, без срока.
//
// Готовый агент quickshell не подошёл: он начинает разговор с PAM сразу, не
// дожидаясь пароля, и pam_faillock засчитывает отказ (Esc) как неверный
// пароль; а второй запрос вытесняет у него первый. Здесь помощник polkit
// запускается, только когда пароль уже набран.
func NewSession(conn *dbus.Conn, path dbus.ObjectPath) (*Agent, error) {
	a, err := New(conn, path)
	if err != nil {
		return nil, err
	}
	a.session = true
	return a, nil
}

// Register — стать агентом графической сессии пользователя. Отдельно снимать
// регистрацию не нужно: polkitd забывает агента, когда тот отключился от шины.
func (a *Agent) Register() error {
	id, err := a.sessionID()
	if err != nil {
		return err
	}
	subj := struct {
		Kind    string
		Details map[string]dbus.Variant
	}{"unix-session", map[string]dbus.Variant{"session-id": dbus.MakeVariant(id)}}
	if err := a.call(polkitName, authorityPath, ifAuthority+".RegisterAuthenticationAgent", subj, "en_US.UTF-8", string(a.path)).Err; err != nil {
		return fmt.Errorf("polkit agent: %w", err)
	}
	return nil
}

// sessionID — графическая сессия: сами мы — служба пользователя и в сессию не входим.
func (a *Agent) sessionID() (string, error) {
	var v dbus.Variant
	err := a.call("org.freedesktop.login1", "/org/freedesktop/login1/user/self",
		"org.freedesktop.DBus.Properties.Get", "org.freedesktop.login1.User", "Display").Store(&v)
	if err != nil {
		return "", fmt.Errorf("logind: %w", err)
	}
	if f, ok := v.Value().([]any); ok && len(f) == 2 {
		if id, _ := f[0].(string); id != "" {
			return id, nil
		}
	}
	return "", fmt.Errorf("logind: no graphical session")
}

// Restarted — канал, который закрывается, когда polkitd остановился или
// сменился: о нашей регистрации он забыл.
func (a *Agent) Restarted() (<-chan struct{}, error) {
	if err := a.conn.AddMatchSignal(dbus.WithMatchSender("org.freedesktop.DBus"), dbus.WithMatchInterface("org.freedesktop.DBus"),
		dbus.WithMatchMember("NameOwnerChanged"), dbus.WithMatchArg(0, polkitName)); err != nil {
		return nil, err
	}
	in, out := make(chan *dbus.Signal, 8), make(chan struct{})
	a.conn.Signal(in)
	go func() {
		defer close(out)
		for s := range in { // шина закрылась — канал закрывается сам
			if s.Name != "org.freedesktop.DBus.NameOwnerChanged" || len(s.Body) != 3 || s.Body[0] != polkitName {
				continue
			}
			if old, _ := s.Body[1].(string); old != "" {
				return
			}
		}
	}()
	return out, nil
}
