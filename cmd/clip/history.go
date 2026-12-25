package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"
)

// История буфера живёт в cliphist (его база — ~/.cache/cliphist/db, пишет
// её служба magicos-clipboard): clip её только показывает и меняет —
// командами cliphist. Свои у clip только закрепы (pins.go).

// PreviewWidth — сколько знаков записи показывает cliphist list: по ним же
// идёт поиск.
const PreviewWidth = 500

// entry — запись истории.
type entry struct {
	ID      string // номер в cliphist
	Preview string // текст в одну строку (cliphist сжимает пробелы и переводы строк)
	Image   bool   // картинка: Preview тогда — «png 996×95 · 18 KiB»
	Mime    string // тип для wl-copy: у картинок image/png и т. п., у текста ""
}

// parseList разбирает вывод cliphist list: «номер<TAB>превью» на строку,
// новые сверху.
func parseList(out []byte) []entry {
	var es []entry
	for _, line := range strings.Split(string(out), "\n") {
		id, preview, ok := strings.Cut(line, "\t")
		if !ok || id == "" {
			continue
		}
		// Битые байты — сразу «�»: так их сохранит и файл закрепов, иначе
		// закреп не узнал бы свою запись.
		e := entry{ID: id, Preview: string([]rune(preview))}
		if p, mime, ok := binaryPreview(preview); ok {
			e.Preview, e.Mime, e.Image = p, mime, true
		}
		es = append(es, e)
	}
	return es
}

// binaryPreview — превью двоичной записи cliphist «[[ binary data 18 KiB png
// 996x95 ]]» по-нашему: «png 996×95 · 18 KiB» и тип для wl-copy.
func binaryPreview(p string) (preview, mime string, ok bool) {
	in, ok := strings.CutPrefix(p, "[[ binary data ")
	if !ok {
		return "", "", false
	}
	in, ok = strings.CutSuffix(in, " ]]")
	f := strings.Fields(in)
	if !ok || len(f) < 3 {
		return "", "", false
	}
	size, format := f[0]+" "+f[1], f[2]
	preview = format
	if len(f) > 3 {
		preview += " " + strings.Replace(f[3], "x", "×", 1)
	}
	preview += " · " + size
	if !strings.Contains(format, "/") {
		mime = "image/" + format
	}
	return preview, mime, true
}

// run — команда с вводом in; вывод — stdout. Ошибка — с текстом stderr.
// Переменная — чтобы тесты не трогали настоящую историю и буфер.
var run = runCommand

func runCommand(in []byte, name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	if in != nil {
		cmd.Stdin = bytes.NewReader(in)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return nil, fmt.Errorf("no %s", name)
		}
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return nil, errors.New(msg)
		}
	}
	return out, err
}

// listHistory — записи истории, новые сверху.
func listHistory() ([]entry, error) {
	out, err := run(nil, "cliphist", "-preview-width", fmt.Sprint(PreviewWidth), "list")
	if err != nil && strings.Contains(err.Error(), "please store something first") {
		return nil, nil // базы ещё нет: ничего не копировали
	}
	return parseList(out), err
}

// decode — содержимое записи id.
func decode(id string) ([]byte, error) { return run(nil, "cliphist", "decode", id) }

// errGone — записи под этим номером уже нет, а какая из новых — та же
// самая, наверняка не скажешь. Список после этого свежий.
var errGone = errors.New("entry moved, try again")

// decodeEntry — содержимое записи e из списка old. Список мог устареть:
// то же самое скопировали снова, и cliphist перенёс запись наверх под
// новым номером («id … not found»). Тогда — та же запись в свежем списке.
func decodeEntry(e entry, old []entry) ([]byte, error) {
	data, err := decode(e.ID)
	if err == nil {
		return data, nil
	}
	hist, lerr := listHistory()
	if lerr != nil {
		return nil, err
	}
	if slices.ContainsFunc(hist, func(h entry) bool { return h.ID == e.ID }) {
		return nil, err // запись на месте, дело в другом
	}
	if f, ok := findMoved(hist, old, e); ok {
		return decode(f.ID)
	}
	return nil, errGone
}

// findMoved — куда в свежей истории hist переехала запись e: единственная
// новая (в списке old её не было) с тем же превью. Только для текста,
// который в превью виден целиком: у картинок и длинных текстов одинаковое
// превью бывает у разных записей.
func findMoved(hist, old []entry, e entry) (entry, bool) {
	if e.Image || utf8.RuneCountInString(e.Preview) >= PreviewWidth {
		return entry{}, false
	}
	known := map[string]bool{}
	for _, o := range old {
		known[o.ID] = true
	}
	var found []entry
	for _, h := range hist {
		if !known[h.ID] && !h.Image && h.Preview == e.Preview {
			found = append(found, h)
		}
	}
	if len(found) != 1 {
		return entry{}, false
	}
	return found[0], true
}

// sums помнит хеши уже прочитанных записей: содержимое записи под своим
// номером не меняется, и читать её при каждом показе окна незачем.
type sums struct {
	mu sync.Mutex
	m  map[string]sum // номер и превью → хеш
}

// pinned — номера записей истории, которые закреплены: их содержимое уже
// наверху. Читаются только записи, чьё превью совпало с закрепом.
func (c *sums) pinned(hist []entry, pins []pin) map[string]bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	previews := map[string]bool{}
	for _, p := range pins {
		previews[p.Preview] = true
	}
	out, fresh := map[string]bool{}, map[string]sum{}
	for _, e := range hist {
		if !previews[e.Preview] {
			continue
		}
		key := e.ID + "\t" + e.Preview
		s, ok := c.m[key]
		if !ok {
			data, err := decode(e.ID)
			if err != nil {
				continue // не прочиталась — пусть видна: лучше лишняя строка, чем спрятанная
			}
			s = sha256.Sum256(data)
		}
		fresh[key] = s
		if pinIndex(pins, s) >= 0 {
			out[e.ID] = true
		}
	}
	c.m = fresh // ушедшие из истории больше не помним
	return out
}

// deleteEntries убирает записи из истории.
func deleteEntries(es []entry) error {
	if len(es) == 0 {
		return nil
	}
	var in strings.Builder
	for _, e := range es {
		in.WriteString(e.ID + "\t\n")
	}
	_, err := run([]byte(in.String()), "cliphist", "delete")
	return err
}

// wipe очищает всю историю cliphist. Закрепы живут отдельно и остаются.
func wipe() error {
	_, err := run(nil, "cliphist", "wipe")
	return err
}

// store кладёт data в историю (снятый закреп): наверх, а такая же запись
// ниже пропадает.
func store(data []byte) error {
	_, err := run(data, "cliphist", "store")
	return err
}

// current — что сейчас в буфере обмена (пусто — ничего или не вышло).
func current() []byte {
	out, _ := run(nil, "wl-paste", "-n")
	return out
}

// copyArgs — команда, которая кладёт data в буфер. Своя область systemd
// (--scope): wl-copy отдаёт данные, пока буфер не займёт кто-то другой, и
// должен пережить службу окна clip. Тип текста указан явно: иначе wl-copy
// угадывает его сам и сообщение PGP или ключ текстом не предлагает. Текст
// не в UTF-8 так помечать нельзя — его тип wl-copy определяет сам.
func copyArgs(data []byte, mime string) []string {
	args := []string{"systemd-run", "--user", "--scope", "--quiet", "--collect", "--", "wl-copy"}
	if mime == "" && utf8.Valid(data) {
		mime = "text/plain;charset=utf-8"
	}
	if mime != "" {
		args = append(args, "--type", mime)
	}
	return args
}

// copyData кладёт data в буфер обмена: wl-copy остаётся в фоне. Своя
// сессия — чтобы его не задело закрытие терминала. Служба
// magicos-clipboard тут же положит запись в историю — она станет первой.
//
// Ошибки wl-copy — в файл, а не в канал: фоновый wl-copy держит свой
// stderr открытым, и ожидание канала длилось бы до следующего копирования
// (первый Enter «не срабатывал», второй находил запись уже под другим
// номером).
var copyData = func(data []byte, mime string) error {
	if _, err := exec.LookPath("wl-copy"); err != nil {
		return errors.New("no wl-copy")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	args := copyArgs(data, mime)
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	cmd.Stdin = bytes.NewReader(data)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Env = os.Environ()
	stderr, err := os.CreateTemp("", "clip-wl-copy-*")
	if err != nil {
		return err
	}
	os.Remove(stderr.Name()) // файл живёт, пока открыт
	defer stderr.Close()
	cmd.Stderr = stderr
	if err := cmd.Run(); err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return errors.New("no systemd-run")
		}
		if msg, _ := io.ReadAll(io.NewSectionReader(stderr, 0, 4096)); len(bytes.TrimSpace(msg)) > 0 {
			return errors.New(strings.TrimSpace(string(msg)))
		}
		return err
	}
	return nil
}

// same — одно ли содержимое (без перевода строки в конце: wl-paste и
// программы ставят его по-разному).
func same(a, b []byte) bool {
	return len(a) > 0 && bytes.Equal(bytes.TrimRight(a, "\n"), bytes.TrimRight(b, "\n"))
}
