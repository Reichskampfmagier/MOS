// Package screenspy — общее утилиты screenspy: настройки, команды
// gpu-screen-recorder для повтора и записи, мониторы из sway и состояние
// служб в systemd.
//
// Что включено, живёт в systemd: повтор монитора — это включённая служба
// mos-replay@<монитор>, запись — работающая mos-record@<монитор>.
// В файле настроек — только параметры: кадры, битрейт, длина буфера, звук,
// папки и клавиши.
package screenspy

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"

	"mos/internal/safefile"
)

// ConfDir — каталог настроек MOS в домашнем каталоге (как у layouttool).
const ConfDir = ".config/mos"

// ConfFile — файл настроек screenspy в ConfDir.
const ConfFile = "screenspy.json"

// Settings — параметры screenspy. Пустая папка — папка по умолчанию
// (из xdg-user-dir), пустая клавиша — клавиша по умолчанию.
type Settings struct {
	Shots  Shots             `json:"screenshots"`
	Record Record            `json:"recording"`
	Replay Replay            `json:"replay"`
	Keys   map[Action]string `json:"keys,omitempty"`
}

// Shots — скриншоты.
type Shots struct {
	Folder string `json:"folder,omitempty"`
	Clean  Clean  `json:"clean"`
}

// Clean — автоочистка папки: файлы screenspy старше Days дней уходят в
// корзину (screenspy clean, раз в день по таймеру).
type Clean struct {
	Off  bool `json:"off,omitempty"`
	Days int  `json:"days"`
}

// Пределы и значение по умолчанию автоочистки.
const (
	DefaultCleanDays = 30
	MaxCleanDays     = 999
)

// Record — обычная запись экрана. Звук — у первого из записываемых
// мониторов.
type Record struct {
	Output  string `json:"output,omitempty"` // для записи из окна: пусто — с фокусом, AllOutputs — все
	Audio   bool   `json:"audio"`
	NoSign  bool   `json:"no_sign,omitempty"` // не показывать знак «◌ rec» (RecordSign.qml)
	FPS     int    `json:"fps"`
	Bitrate int    `json:"bitrate"` // кбит/с
	Folder  string `json:"folder,omitempty"`
	Clean   Clean  `json:"clean"`
}

// Replay — мгновенный повтор. Какие мониторы пишутся — решает systemd
// (включённые службы), здесь только параметры.
type Replay struct {
	Seconds int    `json:"seconds"`
	FPS     int    `json:"fps"`
	Bitrate int    `json:"bitrate"` // кбит/с
	Sound   bool   `json:"sound"`   // звук — у первого по счёту из включённых мониторов (AudioOutput)
	Folder  string `json:"folder,omitempty"`
	Clean   Clean  `json:"clean"`
}

// AllOutputs — выбор «все мониторы» у записи из окна (имени монитора
// «all» в sway не бывает: там HDMI-A-1, DP-2 и т. п.).
const AllOutputs = "all"

// Defaults — настройки по умолчанию: как было в скрипте повтора автора
// (60 с, 60 к/с, 10000 кбит/с).
func Defaults() Settings {
	c := Clean{Days: DefaultCleanDays}
	return Settings{
		Shots:  Shots{Clean: c},
		Record: Record{FPS: 60, Bitrate: 20000, Clean: c},
		Replay: Replay{Seconds: 60, FPS: 60, Bitrate: 10000, Clean: c},
	}
}

// Пределы значений: что принимает gpu-screen-recorder и что разумно.
const (
	MinSeconds, MaxSeconds = 5, 30 * 60
	MinFPS, MaxFPS         = 10, 240
	MinBitrate, MaxBitrate = 1000, 99000 // кбит/с: пять разрядов в окне, ~100 Мбит/с — с запасом
)

// fix — значения в пределах; ноль (поле не записано) — по умолчанию.
func (s *Settings) fix() {
	d := Defaults()
	fixInt(&s.Record.FPS, d.Record.FPS, MinFPS, MaxFPS)
	fixInt(&s.Record.Bitrate, d.Record.Bitrate, MinBitrate, MaxBitrate)
	fixInt(&s.Replay.Seconds, d.Replay.Seconds, MinSeconds, MaxSeconds)
	fixInt(&s.Replay.FPS, d.Replay.FPS, MinFPS, MaxFPS)
	fixInt(&s.Replay.Bitrate, d.Replay.Bitrate, MinBitrate, MaxBitrate)
	for _, c := range []*Clean{&s.Shots.Clean, &s.Record.Clean, &s.Replay.Clean} {
		fixInt(&c.Days, DefaultCleanDays, 1, MaxCleanDays)
	}
	for a, k := range s.Keys {
		// Негодная клавиша (голый Enter отобрал бы его у всех программ) — как
		// будто её нет: действует клавиша по умолчанию.
		if n, err := NormalizeKey(k); a.Valid() && err == nil {
			s.Keys[a] = n
		} else {
			delete(s.Keys, a)
		}
	}
}

func fixInt(v *int, def, lo, hi int) {
	switch {
	case *v == 0:
		*v = def
	case *v < lo:
		*v = lo
	case *v > hi:
		*v = hi
	}
}

// ConfPath — путь к файлу настроек.
func ConfPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ConfDir, ConfFile), nil
}

// Load — настройки из файла; файла нет — по умолчанию.
func Load() (Settings, error) {
	path, err := ConfPath()
	if err != nil {
		return Defaults(), err
	}
	return load(path)
}

func load(path string) (Settings, error) {
	b, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return Defaults(), err
	}
	return parse(b)
}

// parse — настройки из содержимого файла; пустое — по умолчанию.
func parse(b []byte) (Settings, error) {
	if len(bytes.TrimSpace(b)) == 0 {
		return Defaults(), nil
	}
	var s Settings
	if err := json.Unmarshal(b, &s); err != nil {
		return Defaults(), fmt.Errorf("%s: %w", ConfFile, err)
	}
	s.fix()
	return s, nil
}

// Update меняет настройки по свежему файлу: правки двух окон не затирают
// друг друга. Файл не читается (опечатка после правки руками) — ошибка, и он
// остаётся как был. Возвращает то, что записано.
func Update(change func(*Settings) error) (Settings, error) {
	path, err := ConfPath()
	if err != nil {
		return Settings{}, err
	}
	return update(path, change)
}

func update(path string, change func(*Settings) error) (Settings, error) {
	var s Settings
	err := safefile.Update(path, 0o644, func(old []byte) ([]byte, error) {
		var err error
		if s, err = parse(old); err != nil {
			return nil, err
		}
		if err := change(&s); err != nil {
			return nil, err
		}
		s.fix()
		b, err := json.MarshalIndent(s, "", "\t")
		return append(b, '\n'), err
	})
	return s, err
}

// Папки по умолчанию — внутри папок пользователя XDG, как было у автора:
// ~/Pictures/Screenshots, ~/Videos/Recordings, ~/Videos/InstantReplays.
const (
	shotsSub  = "Screenshots"
	recordSub = "Recordings"
	replaySub = "InstantReplays"
)

// ShotsDir, RecordDir, ReplayDir — папки скриншотов, записей и повторов
// (у повтора внутри — по папке на монитор).
func (s Settings) ShotsDir() string  { return folder(s.Shots.Folder, "PICTURES", shotsSub) }
func (s Settings) RecordDir() string { return folder(s.Record.Folder, "VIDEOS", recordSub) }
func (s Settings) ReplayDir() string { return folder(s.Replay.Folder, "VIDEOS", replaySub) }

// ErrFolder — папка не от корня и не от дома.
var ErrFolder = errors.New("folder must start with / or ~/")

// CleanFolder — папка, как её ввели: без пробелов по краям; пусто — папка по
// умолчанию. Только от / или от ~: относительная у окна и у службы значила бы
// разные места.
func CleanFolder(v string) (string, error) {
	v = strings.TrimSpace(v)
	if v == "" || v == "~" || strings.HasPrefix(v, "~/") || filepath.IsAbs(v) {
		return v, nil
	}
	return "", ErrFolder
}

// folder — своя папка (~ — домашний каталог) или папка XDG + sub.
// Относительная (вписана в файл руками) — от дома: так её понимает служба
// записи.
func folder(own, xdg, sub string) string {
	home, _ := os.UserHomeDir()
	own = strings.TrimSpace(own)
	if rest, ok := strings.CutPrefix(own, "~"); ok && (rest == "" || rest[0] == '/') {
		return filepath.Join(home, rest)
	}
	switch {
	case own == "":
		return filepath.Join(userDir(xdg, home), sub)
	case filepath.IsAbs(own):
		return filepath.Clean(own)
	}
	return filepath.Join(home, own)
}

// userDirs — папки пользователя, которые уже узнали: окно спрашивает их на
// каждый кадр, а xdg-user-dir — отдельная программа.
var userDirs sync.Map

// userDir — папка пользователя XDG (xdg-user-dir PICTURES); нет утилиты —
// ~/Pictures или ~/Videos.
func userDir(name, home string) string {
	key := [2]string{name, home}
	if d, ok := userDirs.Load(key); ok {
		return d.(string)
	}
	dir := filepath.Join(home, strings.ToUpper(name[:1])+strings.ToLower(name[1:]))
	if out, err := exec.Command("xdg-user-dir", name).Output(); err == nil {
		if d := strings.TrimSpace(string(out)); filepath.IsAbs(d) && d != home {
			dir = d
		}
	}
	userDirs.Store(key, dir)
	return dir
}

// Short — путь для подписи: домашний каталог как ~.
func Short(path string) string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return path
	}
	if rest, ok := strings.CutPrefix(path, home); ok && (rest == "" || rest[0] == '/') {
		return "~" + rest
	}
	return path
}
