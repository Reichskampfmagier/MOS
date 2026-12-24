// geoip-update — скачивает и обновляет базу «IP → страна» DB-IP Lite для
// карты на вкладке vpn утилиты wifi (internal/geo). Ставится пакетом magicos.
//
// Запускает его таймер systemd (dist/geoip/magicos-geoip-update.timer):
// вскоре после загрузки и раз в день. Решает сам:
//   - базы нет (первый запуск) — качает;
//   - база моложе недели — ничего не делает;
//   - старше — спрашивает файл этого месяца, а если его ещё нет (первое
//     число) — прошлого; не изменился (304) — только отмечает проверку.
//
// Рядом с базой — country.source: за какой она месяц и какую дату назвал
// сервер (Last-Modified). «Изменился ли с тех пор» спрашивается только про тот
// же файл и только этой датой: дата последней проверки не годится — новый
// месяц, собранный до неё, выглядел бы неизменившимся и пропускался.
//
// Работает от своего пользователя magicos-geoip и пишет только в свою папку
// ($STATE_DIRECTORY от systemd). Новая база качается рядом, распаковывается
// с ограничением размера, проверяется и только потом одним rename заменяет
// старую: битый файл карту не ломает.
package main

import (
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"time"

	"magicos/internal/geo"
)

const (
	every   = 7 * 24 * time.Hour
	maxSize = 64 << 20 // распакованная база — около 8 МБ; больше 64 — не она
	name    = "country.mmdb"
	source  = "country.source"
)

// base, check, now — подменяют тесты.
var (
	base  = "https://download.db-ip.com/free/"
	check = validate
	now   = time.Now
)

func main() {
	dir := os.Getenv("STATE_DIRECTORY")
	if dir == "" {
		dir = filepath.Dir(geo.DBPath)
	}
	client := &http.Client{Timeout: 5 * time.Minute}
	if err := update(client, dir); err != nil {
		fmt.Fprintln(os.Stderr, "geoip-update:", err)
		os.Exit(1)
	}
}

// update — обновить базу в dir, если пора.
func update(client *http.Client, dir string) error {
	path := filepath.Join(dir, name)
	have, date := "", "" // месяц нынешней базы и её дата на сервере
	if st, err := os.Stat(path); err == nil {
		if now().Sub(st.ModTime()) < every {
			return nil
		}
		have, date = readSource(dir)
	}
	t := now().UTC()
	for _, day := range []time.Time{t, t.AddDate(0, 0, -t.Day())} {
		month, since := day.Format("2006-01"), ""
		if month == have {
			since = date
		}
		url := base + "dbip-country-lite-" + month + ".mmdb.gz"
		got, modified, err := fetch(client, url, since, path)
		if errors.Is(err, errNotFound) {
			continue
		}
		if err != nil {
			return err
		}
		if !got { // 304: та же база — отметить проверку, следующая через неделю
			return os.Chtimes(path, now(), now())
		}
		// Не записалось — скажет журнал; база цела, в следующий раз скачается
		// заново.
		return os.WriteFile(filepath.Join(dir, source), []byte(month+"\n"+modified+"\n"), 0o644)
	}
	return errors.New("no database on " + base)
}

// readSource — за какой месяц база в dir и её дата на сервере; "" — неизвестно
// (базу поставила прежняя версия).
func readSource(dir string) (month, date string) {
	b, err := os.ReadFile(filepath.Join(dir, source))
	if err != nil {
		return "", ""
	}
	month, date, _ = strings.Cut(strings.TrimSpace(string(b)), "\n")
	if _, err := http.ParseTime(date); err != nil {
		return "", ""
	}
	return month, date
}

var errNotFound = errors.New("not found")

// fetch — скачать url в path. got — false, если файл не изменился с since
// (дата от сервера; "" — качать в любом случае); modified — его дата.
func fetch(client *http.Client, url, since, path string) (got bool, modified string, err error) {
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return false, "", err
	}
	req.Header.Set("User-Agent", "magicos-geoip")
	if since != "" {
		req.Header.Set("If-Modified-Since", since)
	}
	resp, err := client.Do(req)
	if err != nil {
		return false, "", err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotModified:
		return false, "", nil
	case http.StatusNotFound:
		return false, "", errNotFound
	default:
		return false, "", fmt.Errorf("%s: %s", url, resp.Status)
	}

	tmp, err := os.CreateTemp(filepath.Dir(path), ".country-*.mmdb")
	if err != nil {
		return false, "", err
	}
	defer os.Remove(tmp.Name()) // после rename уже нечего удалять
	if err := unpack(tmp, resp.Body); err != nil {
		tmp.Close()
		return false, "", fmt.Errorf("%s: %w", url, err)
	}
	if err := tmp.Chmod(0o644); err != nil {
		tmp.Close()
		return false, "", err
	}
	if err := tmp.Close(); err != nil {
		return false, "", err
	}
	if err := check(tmp.Name()); err != nil {
		return false, "", fmt.Errorf("%s: bad database: %w", url, err)
	}
	return true, resp.Header.Get("Last-Modified"), os.Rename(tmp.Name(), path)
}

// unpack — распаковать gzip из r в f, не больше maxSize.
func unpack(f *os.File, r io.Reader) error {
	z, err := gzip.NewReader(r)
	if err != nil {
		return err
	}
	n, err := io.Copy(f, io.LimitReader(z, maxSize+1))
	if err != nil {
		return err
	}
	if n > maxSize {
		return errors.New("too large")
	}
	return f.Sync()
}

// validate — база открывается и знает страну известного адреса.
func validate(path string) error {
	db, err := geo.Open(path)
	if err != nil {
		return err
	}
	defer db.Close()
	if c := db.Country(netip.MustParseAddr("8.8.8.8")); len(c) != 2 {
		return fmt.Errorf("8.8.8.8: country %q", c)
	}
	return nil
}
