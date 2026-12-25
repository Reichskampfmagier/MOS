package clock

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Часовой пояс системы. Go узнаёт его один раз, при запуске, а служба и
// окно часов живут неделями: переехали — и будильник звонил бы по старому
// времени. Поэтому время здесь берётся через Now и Local: они замечают,
// что /etc/localtime теперь другой.

// Now — текущее время в нынешнем поясе системы.
func Now() time.Time { return Local(time.Now()) }

// Local — момент t в нынешнем поясе системы.
func Local(t time.Time) time.Time { return t.In(systemZone.location()) }

var systemZone = &zoneFile{path: "/etc/localtime"}

// zoneFile — пояс из файла path; файл перечитывается, только когда сменился.
type zoneFile struct {
	path string

	mu   sync.Mutex
	link string    // куда указывал файл в прошлый раз
	mod  time.Time // и когда был изменён
	loc  *time.Location
}

func (z *zoneFile) location() *time.Location {
	if _, ok := os.LookupEnv("TZ"); ok {
		return time.Local // пояс задан самой программе: система ни при чём
	}
	z.mu.Lock()
	defer z.mu.Unlock()
	link, _ := os.Readlink(z.path) // не ссылка — ""
	fi, err := os.Stat(z.path)
	if err == nil && (z.loc == nil || link != z.link || !fi.ModTime().Equal(z.mod)) {
		if data, err := os.ReadFile(z.path); err == nil {
			if loc, err := time.LoadLocationFromTZData(zoneName(z.path), data); err == nil {
				z.loc, z.link, z.mod = loc, link, fi.ModTime()
			}
		}
	}
	if z.loc == nil {
		return time.Local
	}
	return z.loc
}

// zoneName — имя пояса по пути, на который указывает path: «Europe/Kyiv».
// Не узналось — «Local».
func zoneName(path string) string {
	p, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "Local"
	}
	_, name, ok := strings.Cut(p, "zoneinfo/")
	if !ok {
		return "Local"
	}
	return strings.TrimPrefix(strings.TrimPrefix(name, "posix/"), "right/")
}

// Moment — момент hour:minute дня y-mo-d в поясе loc. Часа, который
// пропадает при переходе на летнее время, нет: тогда — на столько же позже,
// на сколько перевели часы (2:30 → 3:30), но никогда не раньше.
func Moment(y int, mo time.Month, d, hour, minute int, loc *time.Location) time.Time {
	at := time.Date(y, mo, d, hour, minute, 0, 0, loc)
	ay, amo, ad := at.Date()
	want := time.Date(y, mo, d, hour, minute, 0, 0, time.UTC)
	got := time.Date(ay, amo, ad, at.Hour(), at.Minute(), 0, 0, time.UTC)
	if short := want.Sub(got); short > 0 {
		at = at.Add(short)
	}
	return at
}
