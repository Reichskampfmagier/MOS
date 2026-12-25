package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"time"

	"magicos/internal/safefile"
)

// Состояние лаунчера переживает перезапуск: JSON в
// ~/.config/magicos/launch.json, как у других утилит (map, intrusive).
// Окон лаунчера бывает два (win+d и терминал), поэтому файл перечитывается
// при каждом показе, а меняется только по свежему содержимому
// (safefile.Update).

// ConfFile — файл состояния, от домашней папки.
const ConfFile = ".config/magicos/launch.json"

// NSlots — сколько постоянных слотов: клавиши alt+1 … alt+9, alt+0.
const NSlots = 10

// HalfLife — за столько счёт запусков приложения уменьшается вдвое:
// давние запуски весят меньше недавних.
const HalfLife = 7 * 24 * time.Hour

// state — что запоминается.
type state struct {
	// Slots — id приложений в слотах: [0] — alt+1, …, [9] — alt+0; "" —
	// пустой слот. Места не двигаются: слот меняют только явно.
	Slots [NSlots]string `json:"slots"`
	// Launches — частота запусков (frecency) по id приложения: только для
	// порядка результатов поиска.
	Launches map[string]launches `json:"launches,omitempty"`
}

// launches — счёт запусков на момент At; со временем он затухает.
type launches struct {
	Score float64   `json:"score"`
	At    time.Time `json:"at"`
}

// slotKey — клавиша слота i: 1…9, 0.
func slotKey(i int) string { return string(rune('0' + (i+1)%10)) }

// slotOf — в каком слоте приложение id; -1 — ни в каком.
func (s state) slotOf(id string) int {
	for i, x := range s.Slots {
		if x != "" && x == id {
			return i
		}
	}
	return -1
}

// pin кладёт приложение id в слот i. Если оно уже было в другом слоте, тот
// освобождается: одно приложение — один слот. Прежнее приложение слота i
// из слотов уходит.
func (s *state) pin(id string, i int) {
	if j := s.slotOf(id); j >= 0 {
		s.Slots[j] = ""
	}
	s.Slots[i] = id
}

// unpin освобождает слот приложения id.
func (s *state) unpin(id string) {
	if j := s.slotOf(id); j >= 0 {
		s.Slots[j] = ""
	}
}

// score — счёт запусков приложения id в момент now.
func (s state) score(id string, now time.Time) float64 {
	l, ok := s.Launches[id]
	if !ok {
		return 0
	}
	return l.Score * decay(now.Sub(l.At))
}

// launched — приложение id запустили в момент now: к затухшему счёту
// прибавляется единица.
func (s *state) launched(id string, now time.Time) {
	if s.Launches == nil {
		s.Launches = map[string]launches{}
	}
	s.Launches[id] = launches{Score: s.score(id, now) + 1, At: now}
}

// decay — во сколько раз уменьшился счёт за время age.
func decay(age time.Duration) float64 {
	if age <= 0 {
		return 1
	}
	return math.Pow(0.5, float64(age)/float64(HalfLife))
}

func statePath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ConfFile), nil
}

// parseState разбирает файл состояния.
func parseState(data []byte) (state, error) {
	var s state
	if err := json.Unmarshal(data, &s); err != nil {
		return state{}, fmt.Errorf("%s: %w", filepath.Base(ConfFile), err)
	}
	return s, nil
}

// loadState читает состояние. Файла нет — пустое: слоты пустые; ссылка в
// никуда — ошибка: состояние есть, но диск с ним не открыт.
func loadState() (state, error) {
	path, err := statePath()
	if err != nil {
		return state{}, err
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		if _, lerr := os.Lstat(path); lerr == nil {
			return state{}, safefile.ErrDangling
		}
		return state{}, nil
	}
	if err != nil {
		return state{}, err
	}
	return parseState(data)
}

// updateState меняет состояние в файле: fn получает свежее. Возвращает то,
// что записано. Испорченный файл остаётся как есть.
func updateState(fn func(*state)) (state, error) {
	path, err := statePath()
	if err != nil {
		return state{}, err
	}
	var s state
	err = safefile.Update(path, 0o644, func(old []byte) ([]byte, error) {
		if old != nil {
			var err error
			if s, err = parseState(old); err != nil {
				return nil, err
			}
		}
		fn(&s)
		data, err := json.MarshalIndent(s, "", "\t")
		return append(data, '\n'), err
	})
	return s, err
}
