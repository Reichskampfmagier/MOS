package disktool

import (
	"encoding/json"
	"fmt"

	"mos/internal/safefile"
)

// Level — насколько мало места.
type Level int

const (
	Enough   Level = iota
	Low            // меньше 10 % и 20 ГБ
	Critical       // меньше 5 % и 5 ГБ
)

// bounds — ниже скольких байт свободного начинается уровень.
func (v Volume) bounds() (low, critical int64) {
	return min(v.Size/10, 20e9), min(v.Size/20, 5e9)
}

// Level — уровень сейчас.
func (v Volume) Level() Level {
	low, critical := v.bounds()
	switch {
	case v.Free < critical:
		return Critical
	case v.Free < low:
		return Low
	}
	return Enough
}

// next — уровень с памятью о прошлом was: у самого порога место то есть, то
// нет, поэтому уровень снимается, только когда освободили на четверть
// больше порога.
func (v Volume) next(was Level) Level {
	now := v.Level()
	if now >= was {
		return now
	}
	low, critical := v.bounds()
	if was == Critical && v.Free < critical+critical/4 {
		return Critical
	}
	if v.Free < low+low/4 {
		return Low
	}
	return now
}

// Warning — о чём сказать.
type Warning struct {
	Text  string
	Level Level
}

// Watch сравнивает место с тем, о чём уже говорили (файл state), и отдаёт
// новое. Каждый уровень — один раз, пока место не освободят.
func Watch(state string, vols []Volume) ([]Warning, error) {
	var out []Warning
	err := safefile.Update(state, 0o600, func(old []byte) ([]byte, error) {
		was, now := map[string]Level{}, map[string]Level{}
		_ = json.Unmarshal(old, &was) // испорчен — как будто его нет
		for _, v := range vols {
			l := v.next(was[v.Name])
			if l > was[v.Name] {
				out = append(out, Warning{fmt.Sprintf("%s · %s left", v.Name, Human(v.Free)), l})
			}
			now[v.Name] = l
		}
		return json.Marshal(now)
	})
	return out, err
}

// Human — размер для людей: десятичный, «12 GB», «1.2 GB».
func Human(n int64) string {
	const k = 1000
	f := float64(n)
	for _, u := range []struct {
		size float64
		name string
	}{{k * k * k * k, "TB"}, {k * k * k, "GB"}, {k * k, "MB"}, {k, "KB"}} {
		if f >= u.size {
			if v := f / u.size; v < 9.95 && u.size >= k*k*k {
				return fmt.Sprintf("%.1f %s", v, u.name)
			}
			return fmt.Sprintf("%.0f %s", f/u.size, u.name)
		}
	}
	return fmt.Sprintf("%d B", n)
}
