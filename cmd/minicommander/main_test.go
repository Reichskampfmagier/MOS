package main

import (
	"os"
	"path/filepath"
	"testing"
)

// Тесты не должны касаться настоящих корзины, папок и буфера обмена того,
// кто их запускает (в том числе при сборке пакета): дом — временный,
// переменных XDG нет, Wayland нет.
func TestMain(m *testing.M) {
	home, err := os.MkdirTemp("", "minicommander-home-")
	if err != nil {
		panic(err)
	}
	os.Setenv("HOME", home)
	for _, v := range []string{"XDG_DATA_HOME", "XDG_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_RUNTIME_DIR", "WAYLAND_DISPLAY"} {
		os.Unsetenv(v)
	}
	code := m.Run()
	os.RemoveAll(home)
	os.Exit(code)
}

// Домашняя корзина тестов — во временном доме.
func TestHomeIsTemporary(t *testing.T) {
	home, _ := os.UserHomeDir()
	tdir, err := TrashDir(filepath.Join(home, "x"))
	if err != nil || !within(tdir, home) || !within(home, os.TempDir()) {
		t.Fatalf("корзина тестов %q, дом %q, %v", tdir, home, err)
	}
}
