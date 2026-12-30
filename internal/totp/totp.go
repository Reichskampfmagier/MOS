// Package totp — одноразовые коды по ключу и времени (RFC 6238), как их считают
// почти все сайты: SHA-1, 6 цифр, 30 секунд.
package totp

import (
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base32"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Period — сколько действует код.
const Period = 30 * time.Second

// keyLeast — ключ короче не бывает: 80 бит.
const keyLeast = 10

var errKey = errors.New("not a totp key")

// Key — ключ, как его показал сайт (маленькие буквы, пробелы, дефисы), — в
// одном виде: большими буквами и слитно.
func Key(s string) (string, error) {
	s = strings.ToUpper(strings.Map(func(r rune) rune {
		if r == ' ' || r == '-' || r == '\t' || r == '\u00a0' {
			return -1
		}
		return r
	}, s))
	s = strings.TrimRight(s, "=")
	if b, err := decode(s); err != nil || len(b) < keyLeast {
		return "", errKey
	}
	return s, nil
}

func decode(key string) ([]byte, error) {
	return base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(key)
}

// Code — код по ключу key на время now и сколько он ещё действует.
func Code(key string, now time.Time) (string, time.Duration, error) {
	key, err := Key(key)
	if err != nil {
		return "", 0, err
	}
	b, _ := decode(key)
	h := hmac.New(sha1.New, b)
	step := int64(Period / time.Second)
	binary.Write(h, binary.BigEndian, uint64(now.Unix()/step))
	sum := h.Sum(nil)
	at := sum[len(sum)-1] & 0xf
	n := binary.BigEndian.Uint32(sum[at:]) & 0x7fffffff
	return fmt.Sprintf("%06d", n%1_000_000), time.Duration(step-now.Unix()%step) * time.Second, nil
}
