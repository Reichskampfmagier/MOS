package main

import "sync"

// trouble — что у службы не так: окно часов показывает это строкой, иначе
// о беде знал бы только журнал.
type trouble struct {
	mu      sync.Mutex
	save    string // состояние не записывается на диск
	damaged string // файл состояния был испорчен; до перезапуска службы
	wake    string // спящий компьютер не разбудить

	changed func() // сказать окнам, что стало иначе
}

// set меняет одну из строк; окнам — только если она и правда сменилась.
func (t *trouble) set(field *string, text string) {
	t.mu.Lock()
	same := *field == text
	*field = text
	t.mu.Unlock()
	if !same {
		t.changed()
	}
}

// String — самое важное из того, что не так; пусто — всё в порядке.
func (t *trouble) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, s := range []string{t.save, t.damaged, t.wake} {
		if s != "" {
			return s
		}
	}
	return ""
}
