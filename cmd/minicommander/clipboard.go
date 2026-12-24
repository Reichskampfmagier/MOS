package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
)

// MIME-типы буфера: text/uri-list — копирование (стандарт freedesktop),
// x-special/gnome-copied-files — вырезание (первая строка «cut»).
const (
	mimeURIs  = "text/uri-list"
	mimeGnome = "x-special/gnome-copied-files"
	mimeText  = "text/plain"
)

// clipTimeout — дольше wl-copy/wl-paste не ждём: композитор, который не
// отвечает, не должен вешать проводник.
const clipTimeout = 3 * time.Second

// errClipSlow — wl-copy или wl-paste не ответили за clipTimeout. Это не
// «буфер пуст»: что в нём, неизвестно.
var errClipSlow = errors.New("clipboard does not answer")

// errNoWayland — буфера Wayland нет (консоль, SSH).
var errNoWayland = errors.New("no Wayland clipboard")

// wlBin — путь к программе name (wl-copy, wl-paste); Wayland нет —
// errNoWayland.
func wlBin(name string) (string, error) {
	if os.Getenv("WAYLAND_DISPLAY") == "" {
		return "", errNoWayland
	}
	bin, err := exec.LookPath(name)
	if err != nil {
		return "", fmt.Errorf("no %s: %w", name, err)
	}
	return bin, nil
}

// wlRun — wl-copy или wl-paste с таймаутом: in — на вход, ответ — её вывод
// (если out). Не ответила вовремя — errClipSlow.
func wlRun(in []byte, out bool, name string, args ...string) ([]byte, error) {
	bin, err := wlBin(name)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), clipTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	if in != nil {
		cmd.Stdin = bytes.NewReader(in)
	}
	var data []byte
	if out {
		data, err = cmd.Output()
	} else {
		err = cmd.Run()
	}
	switch {
	case ctx.Err() != nil:
		return nil, errClipSlow
	case err != nil:
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return data, nil
}

// Швы для тестов: по умолчанию — внешние wl-copy и wl-paste; тесты
// подменяют их памятью.
var (
	// wl-copy уходит в фон и отдаёт буфер другим программам сама; нам важно
	// только, что она приняла данные. Её вывод не читаем: фоновая половина
	// держала бы трубу, и ожидание не кончилось бы.
	wlCopyFn = func(mime string, data []byte) error {
		_, err := wlRun(data, false, "wl-copy", "--type", mime)
		return err
	}
	wlPasteFn = func(mime string) ([]byte, error) {
		return wlRun(nil, true, "wl-paste", "--no-newline", "--type", mime)
	}
	wlClearFn = func() error {
		_, err := wlRun(nil, false, "wl-copy", "--clear")
		return err
	}
	// wlWatchFn — звать cb при каждой смене буфера, кто бы его ни сменил.
	// stop — больше не следить.
	wlWatchFn = func(cb func()) (stop func(), err error) {
		bin, err := wlBin("wl-paste")
		if err != nil {
			return nil, err
		}
		cmd := exec.Command(bin, "--watch", "echo")
		cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGTERM} // не пережить нас
		out, err := cmd.StdoutPipe()
		if err != nil {
			return nil, err
		}
		if err := cmd.Start(); err != nil {
			return nil, err
		}
		go func() {
			for lines := bufio.NewScanner(out); lines.Scan(); {
				cb()
			}
			cmd.Wait()
		}()
		return func() { cmd.Process.Kill() }, nil
	}
)

// clipMu — «прочитать буфер и, если он ещё наш, сменить» — одно действие:
// между половинами его не должна занять наша же запись.
var clipMu sync.Mutex

// clipQueue — записи в буфер идут в фоне, но по порядку: последняя
// нажатая — последняя записанная.
type clipQueue struct {
	last  chan struct{} // закроется, когда кончится последняя работа; nil — работы не было
	watch func()        // остановить слежку за буфером; nil — не следим
}

// run — выполнить f после всех прежних. Зовётся только из Update.
func (q *clipQueue) run(f func()) {
	prev, done := q.last, make(chan struct{})
	q.last = done
	go func() {
		defer close(done)
		if prev != nil {
			<-prev
		}
		f()
	}()
}

// stop — перед выходом: дождаться записи (не дольше clipTimeout каждая) и
// снять слежку.
func (q *clipQueue) stop() {
	if q.last != nil {
		<-q.last
	}
	if q.watch != nil {
		q.watch()
		q.watch = nil
	}
}

// errClipEmpty — в буфере нет путей: вставлять нечего.
var errClipEmpty = errors.New("clipboard empty")

// ClearBuffer — опустошить буфер обмена: вырезанное вставляется один раз,
// после этого вставлять его снова нечего.
func ClearBuffer() error { return wlClearFn() }

// ParseURIs — разобрать text/uri-list: строки file://…, комментарии «#»,
// пустые строки и не-URI пропускаются; percent-encoding раскодирован
// (url.Parse сам декодирует u.Path). CRLF — тоже.
func ParseURIs(text []byte) []string {
	var out []string
	for _, line := range strings.Split(string(text), "\n") {
		line = strings.TrimRight(line, "\r")
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		u, err := url.Parse(line)
		if err != nil || u.Scheme != "file" {
			continue
		}
		if !localHost(u.Host) {
			continue // файл на другом компьютере — здесь его нет
		}
		// «/a/b/..» — это «/a»: так путь и проверяется, и сравнивается дальше.
		// Корень диска не вставить, повтор — одна и та же вещь.
		p := filepath.Clean(u.Path)
		if !filepath.IsAbs(p) || p == "/" || slices.Contains(out, p) {
			continue
		}
		out = append(out, p)
	}
	return out
}

// localHost — хост из file:// — этот компьютер: пусто, localhost или
// своё имя.
func localHost(h string) bool {
	if h == "" || h == "localhost" {
		return true
	}
	name, err := os.Hostname()
	return err == nil && strings.EqualFold(h, name)
}

// FormatURIs — собрать text/uri-list из путей (одна строка file://… на путь,
// CRLF, как требует спецификация).
func FormatURIs(paths []string) []byte {
	var b strings.Builder
	for _, p := range paths {
		abs, err := filepath.Abs(p)
		if err != nil {
			abs = p
		}
		u := &url.URL{Scheme: "file", Path: abs}
		b.WriteString(u.String())
		b.WriteString("\r\n")
	}
	return []byte(b.String())
}

// ParseGnome — разобрать x-special/gnome-copied-files: первая строка
// «cut» или «copy», дальше file:// URI.
func ParseGnome(text []byte) (paths []string, cut bool) {
	s := strings.TrimRight(string(text), "\r\n")
	if s == "" {
		return nil, false
	}
	lines := strings.Split(s, "\n")
	cut = strings.TrimSpace(lines[0]) == "cut"
	return ParseURIs([]byte(strings.Join(lines[1:], "\n"))), cut
}

// CopyBuffer — положить пути в буфер обмена Wayland: вырезание — в форме
// gnome-copied-files (первая строка «cut»), копирование — uri-list.
func CopyBuffer(paths []string, cut bool) error {
	if len(paths) == 0 {
		return errors.New("clipboard empty")
	}
	var mime string
	var data []byte
	if cut {
		mime = mimeGnome
		var b strings.Builder
		b.WriteString("cut\n")
		b.Write(FormatURIs(paths))
		data = []byte(b.String())
	} else {
		mime = mimeURIs
		data = FormatURIs(paths)
	}
	return wlCopyFn(mime, data)
}

// PasteBuffer — прочитать буфер: сперва gnome-copied-files (там видно,
// вырезано или скопировано: Nautilus, вырезая, кладёт и его, и uri-list),
// потом uri-list (копирование). Пусто → errClipEmpty; нет Wayland или
// wl-paste, буфер не отвечает — эта ошибка. wl-paste завершилась с ошибкой —
// в буфере нет такого вида данных.
func PasteBuffer() (paths []string, cut bool, err error) {
	for _, mime := range []string{mimeGnome, mimeURIs} {
		data, err := wlPasteFn(mime)
		if errors.Is(err, exec.ErrNotFound) || errors.Is(err, errNoWayland) || errors.Is(err, errClipSlow) {
			return nil, false, err
		}
		if err != nil {
			continue
		}
		if mime == mimeGnome {
			paths, cut = ParseGnome(data)
		} else {
			paths, cut = ParseURIs(data), false
		}
		if len(paths) > 0 {
			return paths, cut, nil
		}
	}
	return nil, false, errClipEmpty
}

// bufferIs — в буфере лежит именно это.
func bufferIs(paths []string, cut bool) bool {
	got, gotCut, err := PasteBuffer()
	return err == nil && gotCut == cut && slices.Equal(got, paths)
}

// syncCut — после вставки вырезанного в буфере остаётся то, что ещё на
// старом месте (не переехало: совпало и пропущено, ошибка). Не
// изменилось — буфер не трогаем; переехало всё — буфер пуст. Пока шла
// вставка, буфер мог занять кто-то другой (скопировали текст) — его не
// трогаем. Ответ — что осталось в буфере от этой вставки.
func syncCut(srcs []string) ([]string, error) {
	var left []string
	for _, s := range srcs {
		if exists(s) {
			left = append(left, s)
		}
	}
	if len(left) == len(srcs) {
		return left, nil
	}
	clipMu.Lock()
	defer clipMu.Unlock()
	if !bufferIs(srcs, true) {
		return nil, nil
	}
	if len(left) == 0 {
		return nil, ClearBuffer()
	}
	return left, CopyBuffer(left, true)
}

// CopyTextBuffer — положить обычный текст в буфер (Alt+C: имя/путь).
func CopyTextBuffer(text string) error {
	return wlCopyFn(mimeText, []byte(text))
}
