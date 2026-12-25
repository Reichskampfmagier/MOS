package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// greeter-session: раскладка экрана входа — из настроек системы, первая
// латинская; что угодно непонятное — без раскладки, и экран входа
// запускается всё равно.
func TestSessionLayout(t *testing.T) {
	for _, f := range []string{"xkbcli", "systemd-detect-virt", "timeout"} {
		if _, err := exec.LookPath(f); err != nil {
			t.Skip(err)
		}
	}
	bin := t.TempDir()
	// Вместо cage — показать, с чем бы он запустился.
	fake := "#!/bin/sh\necho \"$XKB_DEFAULT_LAYOUT/$XKB_DEFAULT_VARIANT $*\"\n"
	if err := os.WriteFile(filepath.Join(bin, "systemd-cat"), []byte(fake), 0o755); err != nil {
		t.Fatal(err)
	}
	script, err := filepath.Abs("../../dist/greeter/greeter-session")
	if err != nil {
		t.Fatal(err)
	}
	for conf, want := range map[string]string{
		"KEYMAP=us\n":                                   "us/",
		"KEYMAP=de-latin1\n":                            "de/",
		"XKBLAYOUT=\"fr\"\nXKBVARIANT=latin9\n":         "fr/latin9",
		"XKBLAYOUT=ru,de\nXKBVARIANT=,nodeadkeys\n":     "de/nodeadkeys", // на русской логин не набрать
		"XKBLAYOUT=ru\n":                                "/",
		"XKBLAYOUT=nonsense\n":                          "/",
		"XKBLAYOUT=de\nXKBVARIANT=nonsense\n":           "/",
		"XKBLAYOUT=$(touch x);us -\n\x00\xff\nKEYMAP\n": "/",
		"": "/",
	} {
		path := filepath.Join(t.TempDir(), "vconsole.conf")
		if err := os.WriteFile(path, []byte(conf), 0o644); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("/bin/sh", script)
		cmd.Env = []string{"PATH=" + bin + ":" + os.Getenv("PATH"), "XDG_RUNTIME_DIR=" + t.TempDir(), "MAGICOS_VCONSOLE=" + path}
		out, err := cmd.Output()
		got, rest, _ := strings.Cut(strings.TrimSpace(string(out)), " ")
		if err != nil || got != want || !strings.Contains(rest, "cage") {
			t.Errorf("%q: got %q (%s) %v, want %q", conf, got, rest, err, want)
		}
	}
}
