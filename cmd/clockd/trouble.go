package main

import (
	"sync"
	"time"

	"mos/internal/notify"
)

// trouble — что у службы не так: окно часов показывает это строкой, иначе
// о беде знал бы только журнал.
type trouble struct {
	mu      sync.Mutex
	save    string // состояние не записывается на диск
	damaged string // файл состояния был испорчен; до перезапуска службы
	wake    string // спящий компьютер не разбудить

	changed func() // сказать окнам, что стало иначе
	// tell — сказать человеку: окно часов обычно закрыто. still — неполадка ещё есть.
	tell func(text string, still func() bool)
}

// set меняет одну из строк; окнам — только если она и правда сменилась,
// человеку — один раз, пока неполадка не прошла.
func (t *trouble) set(field *string, text string) {
	t.mu.Lock()
	same, news := *field == text, *field == "" && text != ""
	*field = text
	t.mu.Unlock()
	if !same {
		t.changed()
	}
	if news {
		t.tell(text, func() bool {
			t.mu.Lock()
			defer t.mu.Unlock()
			return *field != ""
		})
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

// tellWait — сколько ждать, пока уведомления станет кому показать: служба
// запускается раньше графического слоя. Переменные — для тестов.
var tellWait, tellStep = 2 * time.Minute, time.Second

// tellTrouble — неполадка ошибкой на экран, не задерживая службу. Прошла, пока
// ждали, — говорить уже не о чем.
func tellTrouble(text string, still func() bool) {
	go func() {
		for end := time.Now().Add(tellWait); !notify.Shown() && time.Now().Before(end); {
			time.Sleep(tellStep)
		}
		if still() {
			notify.Error("clock", text)
		}
	}()
}
