// Package safefile — запись файлов настроек, одна на все утилиты: файл
// всегда либо старый, либо новый целиком; если он ссылка (настройки в своей
// папке, dotfiles), ссылка остаётся, а меняется то, на что она указывает;
// правки двух окон не затирают друг друга (Update).
package safefile

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/unix"
)

// ErrDangling — файл — ссылка в никуда: диск или контейнер с настройками
// ещё не открыт. Писать нельзя: на месте ссылки появился бы чужой файл.
var ErrDangling = errors.New("broken link")

// ErrBusy — файл долго держит другое окно.
var ErrBusy = errors.New("file is busy")

// lockWait — сколько ждать другое окно. Переменная — для тестов.
var lockWait = 3 * time.Second

// Write записывает файл целиком или не записывает вовсе: временный рядом,
// потом переименование. perm — права нового файла; у существующего права
// остаются прежними.
func Write(path string, data []byte, perm fs.FileMode) error {
	path, err := resolve(path)
	if err != nil {
		return err
	}
	return write(path, data, perm)
}

// Update меняет файл по свежему содержимому: берёт замок, читает, отдаёт
// старое fn (файла нет — nil) и записывает то, что fn вернула. Ничего не
// изменилось или fn вернула ошибку — файл не трогается. Замок действует
// между теми, кто тоже пишет через Update.
func Update(path string, perm fs.FileMode, fn func(old []byte) ([]byte, error)) error {
	path, err := resolve(path)
	if err != nil {
		return err
	}
	unlock, err := lock(path)
	if err != nil {
		return err
	}
	defer unlock()
	old, err := os.ReadFile(path)
	missing := errors.Is(err, fs.ErrNotExist)
	if err != nil && !missing {
		return err
	}
	data, err := fn(old)
	if err != nil {
		return err
	}
	if !missing && bytes.Equal(old, data) {
		return nil
	}
	return write(path, data, perm)
}

// resolve — настоящий путь файла: по ссылкам до конца.
func resolve(path string) (string, error) {
	real, err := filepath.EvalSymlinks(path)
	if err == nil {
		return real, nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	if fi, lerr := os.Lstat(path); lerr == nil {
		if fi.Mode()&fs.ModeSymlink == 0 { // файл только что создало другое окно
			return filepath.EvalSymlinks(path)
		}
		return "", fmt.Errorf("%s: %w", path, ErrDangling)
	}
	return filepath.Abs(path) // файла ещё нет
}

func write(path string, data []byte, perm fs.FileMode) error {
	if fi, err := os.Stat(path); err == nil {
		if !fi.Mode().IsRegular() {
			return fmt.Errorf("%s: not a regular file", path)
		}
		perm = fi.Mode().Perm()
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*") // права 0600
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // после переименования удалять уже нечего
	_, err = tmp.Write(data)
	if err == nil {
		err = tmp.Chmod(perm)
	}
	if err == nil {
		err = tmp.Sync() // иначе после обрыва питания файл может оказаться пустым
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// lock — замок файла path между программами. Сам замок лежит в папке
// сеанса, а не рядом с файлом: в чужих папках лишнего не остаётся.
func lock(path string) (unlock func(), err error) {
	dir := os.Getenv("XDG_RUNTIME_DIR")
	if dir == "" {
		if dir, err = os.UserCacheDir(); err != nil {
			return nil, err
		}
	}
	dir = filepath.Join(dir, "mos-locks")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	sum := sha256.Sum256([]byte(path))
	f, err := os.OpenFile(filepath.Join(dir, hex.EncodeToString(sum[:8])), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	for end := time.Now().Add(lockWait); ; time.Sleep(20 * time.Millisecond) {
		err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB)
		if err == nil {
			return func() { f.Close() }, nil // с файлом снимается и замок
		}
		if !errors.Is(err, unix.EWOULDBLOCK) && !errors.Is(err, unix.EINTR) {
			f.Close()
			return nil, err
		}
		if time.Now().After(end) {
			f.Close()
			return nil, fmt.Errorf("%s: %w", path, ErrBusy)
		}
	}
}
