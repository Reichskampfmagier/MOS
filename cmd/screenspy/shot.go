package main

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"magicos/internal/screenspy"
)

// Скриншоты — как было в конфиге sway автора: slurp выделяет зону, grim
// снимает, wl-copy кладёт в буфер обмена, swappy — редактор (до своего
// редактора скриншотов MagicOS).
//
//	area — зона → файл в папке скриншотов и буфер обмена
//	edit — зона → swappy (сохраняет он сам, по своей кнопке)
//	full — все мониторы → файл
func shot(kind string) error {
	s, err := screenspy.Load()
	if err != nil {
		return err
	}
	switch kind {
	case "area":
		geom, ok, err := selectArea()
		if !ok || err != nil {
			return err
		}
		path, err := capture(s, "Area", geom)
		if err != nil {
			return err
		}
		if err := copyImage(path); err != nil {
			return fmt.Errorf("saved, but not copied: %w", err)
		}
		return nil
	case "edit":
		geom, ok, err := selectArea()
		if !ok || err != nil {
			return err
		}
		png, err := exec.Command("grim", "-g", geom, "-").Output()
		if err != nil {
			return toolError("grim", err)
		}
		cmd := exec.Command("swappy", "-f", "-")
		cmd.Stdin = bytes.NewReader(png)
		if err := cmd.Run(); err != nil {
			return toolError("swappy", err)
		}
		return nil
	case "full":
		_, err := capture(s, "Full", "")
		return err
	}
	return errUsage
}

// selectArea — зона от slurp. Esc в slurp — не ошибка, а отмена: ok=false.
// Отмену slurp называет сам, остальное (не установлен, нет экрана) — ошибка.
func selectArea() (geom string, ok bool, err error) {
	out, err := exec.Command("slurp").Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && bytes.Contains(exit.Stderr, []byte("selection cancelled")) {
			return "", false, nil
		}
		return "", false, toolError("slurp", err)
	}
	geom = strings.TrimSpace(string(out))
	return geom, geom != "", nil
}

// toolError — программа tool не сработала: что она сказала сама, а если
// ничего — чем кончилась.
func toolError(tool string, err error) error {
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		if s := oneLine(string(exit.Stderr)); s != "" {
			return fmt.Errorf("%s: %s", tool, s)
		}
	}
	return fmt.Errorf("%s: %w", tool, err)
}

// capture — снимок зоны geom (пусто — все мониторы) в файл в папке
// скриншотов.
func capture(s screenspy.Settings, prefix, geom string) (string, error) {
	dir := s.ShotsDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	path := shotFile(dir, prefix, time.Now(), exists)
	args := []string{"-t", "png"}
	if geom != "" {
		args = append(args, "-g", geom)
	}
	if _, err := exec.Command("grim", append(args, path)...).Output(); err != nil {
		_ = os.Remove(path) // недописанный снимок
		return "", toolError("grim", err)
	}
	return path, nil
}

// shotFile — имя файла: приставка, дата и время; два снимка за одну
// секунду — второй с номером.
func shotFile(dir, prefix string, now time.Time, exists func(string) bool) string {
	base := filepath.Join(dir, prefix+"_"+now.Format("2006-01-02_15-04-05"))
	path := base + ".png"
	for i := 2; exists(path); i++ {
		path = fmt.Sprintf("%s_%d.png", base, i)
	}
	return path
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return !errors.Is(err, fs.ErrNotExist)
}

// copyImage — файл в буфер обмена как картинку.
func copyImage(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	cmd := exec.Command("wl-copy", "--type", "image/png")
	cmd.Stdin = f
	if err := cmd.Run(); err != nil { // его stderr не читаем: wl-copy остаётся работать и держал бы его
		return toolError("wl-copy", err)
	}
	return nil
}
