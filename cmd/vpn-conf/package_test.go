package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Пакет ставит всё, без чего VPN не включится: wg-quick, iptables для
// килл-свича и resolvconf — им wg-quick задаёт DNS, а DNS есть в каждом
// подключении MagicOS.
func TestPackageDepends(t *testing.T) {
	b, err := os.ReadFile("../../PKGBUILD")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?s)\ndepends=\((.*?)\n\)`).FindSubmatch(b)
	if m == nil {
		t.Fatal("no depends in PKGBUILD")
	}
	for _, pkg := range []string{"wireguard-tools", "iptables", "systemd-resolvconf"} {
		if !strings.Contains(string(m[1]), "'"+pkg+"'") {
			t.Errorf("%s is not in depends", pkg)
		}
	}
}

// Подсказка про systemd-resolved — только если он выключен, и установка
// из-за неё не ломается.
func TestResolvedHint(t *testing.T) {
	script, _ := filepath.Abs("../../magicos.install")
	for code, want := range map[string]bool{"0": false, "1": true} {
		bin := t.TempDir()
		os.WriteFile(filepath.Join(bin, "systemctl"), []byte("#!/bin/sh\nexit "+code+"\n"), 0o755)
		cmd := exec.Command("/bin/bash", "-c", `. "$1"; resolved_hint`, "sh", script)
		cmd.Env = []string{"PATH=" + bin + ":/usr/bin:/bin"}
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("is-enabled %s: %v\n%s", code, err, out)
		}
		if got := strings.Contains(string(out), "enable --now systemd-resolved"); got != want {
			t.Errorf("is-enabled %s: hint %v, want %v", code, got, want)
		}
	}
}
