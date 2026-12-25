package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"unicode/utf8"

	"magicos/internal/safefile"
)

// Закрепы (alt+f) — записи, которые не уходят из истории и не стираются
// очисткой (alt+r). cliphist закрепов не умеет и при очистке стирает свою
// базу целиком, поэтому закреплённое хранится отдельно, с содержимым:
// ~/.config/magicos/clip.json, как состояние других утилит. Порядок —
// свой (alt+↑/↓). Окон clip бывает два (win+v и терминал), поэтому файл
// перечитывается при каждом показе, а меняется только по свежему
// содержимому (safefile.Update).

// ConfFile — файл закрепов, от домашней папки.
const ConfFile = ".config/magicos/clip.json"

// sum — хеш содержимого: по нему закреп узнаётся в истории. Превью для
// этого не годится: у всех снимков экрана одного размера оно одинаковое.
type sum [sha256.Size]byte

// pin — закреплённая запись.
type pin struct {
	Text    string `json:"text,omitempty"` // текст
	Data    []byte `json:"data,omitempty"` // картинка или текст не в UTF-8 (в файле — base64)
	Mime    string `json:"mime,omitempty"` // тип картинки для wl-copy
	Preview string `json:"preview"`        // как запись выглядела в истории

	sum sum // хеш содержимого; в файле его нет, считается при чтении
}

// content — содержимое закрепа.
func (p pin) content() []byte {
	if p.Data != nil {
		return p.Data
	}
	return []byte(p.Text)
}

// newPin — закреп из записи истории e с содержимым data. Строкой в JSON
// можно хранить только UTF-8: остальное он бы испортил.
func newPin(e entry, data []byte) pin {
	p := pin{Preview: e.Preview, Mime: e.Mime, sum: sha256.Sum256(data)}
	if e.Image || !utf8.Valid(data) {
		p.Data = data
	} else {
		p.Text = string(data)
	}
	return p
}

type state struct {
	Pins []pin `json:"pins"`
}

func statePath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ConfFile), nil
}

// parsePins разбирает файл закрепов.
func parsePins(data []byte) ([]pin, error) {
	var s state
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, fmt.Errorf("%s: %w", filepath.Base(ConfFile), err)
	}
	for i := range s.Pins {
		s.Pins[i].sum = sha256.Sum256(s.Pins[i].content())
	}
	return s.Pins, nil
}

// loadPins читает закрепы. Файла нет — закрепов нет; ссылка в никуда —
// ошибка: закрепы есть, но диск с ними не открыт.
func loadPins() ([]pin, error) {
	path, err := statePath()
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		if _, lerr := os.Lstat(path); lerr == nil {
			return nil, safefile.ErrDangling
		}
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return parsePins(data)
}

// updatePins меняет закрепы в файле: fn получает свежие. Испорченный файл
// остаётся как есть. Права — только владельцу: в буфер копируют и личное.
func updatePins(fn func([]pin) []pin) error {
	path, err := statePath()
	if err != nil {
		return err
	}
	if err := os.Chmod(path, 0o600); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return safefile.Update(path, 0o600, func(old []byte) ([]byte, error) {
		var ps []pin
		if old != nil {
			var err error
			if ps, err = parsePins(old); err != nil {
				return nil, err
			}
		}
		data, err := json.MarshalIndent(state{Pins: fn(ps)}, "", "\t")
		return append(data, '\n'), err
	})
}

func pinIndex(ps []pin, s sum) int {
	return slices.IndexFunc(ps, func(p pin) bool { return p.sum == s })
}

// addPin добавляет закреп в конец; то же содержимое второй раз — нет.
func addPin(p pin) error {
	return updatePins(func(ps []pin) []pin {
		if pinIndex(ps, p.sum) >= 0 {
			return ps
		}
		return append(ps, p)
	})
}

// removePin убирает закреп с содержимым s.
func removePin(s sum) error {
	return updatePins(func(ps []pin) []pin {
		return slices.DeleteFunc(ps, func(p pin) bool { return p.sum == s })
	})
}

// shiftPin сдвигает закреп с содержимым s на d мест.
func shiftPin(s sum, d int) error {
	return updatePins(func(ps []pin) []pin {
		i := pinIndex(ps, s)
		if j := i + d; i >= 0 && j >= 0 && j < len(ps) {
			ps[i], ps[j] = ps[j], ps[i]
		}
		return ps
	})
}

// unpin снимает закреп p: сначала содержимое возвращается в историю
// (одинаковые записи cliphist объединяет сам), и только когда оно точно
// там, закреп убирается из файла.
func unpin(p pin) error {
	data := p.content()
	if err := store(data); err != nil {
		return err
	}
	// cliphist молча не берёт слишком большое, а с настройкой — и короткое.
	hist, err := listHistory()
	if err != nil {
		return err
	}
	for _, e := range hist[:min(len(hist), 5)] { // выше могло лечь только что скопированное
		if got, err := decode(e.ID); err == nil && bytes.Equal(got, data) {
			return removePin(p.sum)
		}
	}
	return errors.New("history did not take it")
}

// deletePin удаляет закреп совсем: и из истории, иначе он там тут же
// показался бы снова. Записи с таким же превью, но другим содержимым,
// остаются.
func deletePin(p pin) error {
	if err := removePin(p.sum); err != nil {
		return err
	}
	hist, err := listHistory()
	if err != nil {
		return err
	}
	var gone []entry
	for _, e := range hist {
		if e.Preview != p.Preview {
			continue
		}
		data, err := decode(e.ID)
		if err != nil {
			return err
		}
		if sha256.Sum256(data) == p.sum {
			gone = append(gone, e)
		}
	}
	return deleteEntries(gone)
}
