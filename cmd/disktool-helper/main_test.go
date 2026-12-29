package main

import (
	"errors"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"mos/internal/disktool"
)

// fake — система во временной папке; чужие программы только записываются.
func fake(t *testing.T) (disktool.Sys, *[]string) {
	calls := &[]string{}
	return disktool.Sys{Root: t.TempDir(), Now: time.Now, Busy: func() bool { return false },
		Run: func(name string, args ...string) ([]byte, error) {
			if name == "pacman" {
				if args[0] == "-Qtdq" {
					return []byte("go\n"), nil
				}
				return []byte("go 5000\n"), nil
			}
			return nil, errors.New("nothing")
		},
		Do: func(name string, args ...string) error {
			*calls = append(*calls, name+" "+strings.Join(args, " "))
			return nil
		}}, calls
}

func TestAuto(t *testing.T) {
	s, _ := fake(t)
	for _, bad := range []string{"", "auto", "auto trash 14", "auto caches 14", "auto logs 1", "auto logs -14", "auto logs x",
		"auto packages 9", "auto orphans 2", "auto logs 14 more", "other logs 14", "auto /etc 14"} {
		if err := run(s, io.Discard, strings.Fields(bad)); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	if _, err := os.Stat(s.RootConf()); err == nil {
		t.Fatal("a refused call wrote the file")
	}
	for _, good := range []string{"auto logs 30", "auto packages 2", "auto orphans 1", "auto logs 0"} {
		if err := run(s, io.Discard, strings.Fields(good)); err != nil {
			t.Errorf("%q: %v", good, err)
		}
	}
	if a, err := disktool.LoadAuto(s.RootConf()); err != nil || a != (disktool.Auto{Packages: 2, Orphans: true}) {
		t.Errorf("%+v %v", a, err)
	}
}

func TestClean(t *testing.T) {
	s, calls := fake(t)
	for _, bad := range []string{"clean", "clean /etc", "clean logs /etc", "clean orphans", "clean orphans=", "clean packages=1", "clean trash", "auto-run now"} {
		if err := run(s, io.Discard, strings.Fields(bad)); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	if len(*calls) != 0 {
		t.Fatalf("a refused call did %q", *calls)
	}
	var out strings.Builder
	if err := run(s, &out, []string{"clean", "logs", "orphans=" + disktool.Digest([]string{"go"})}); err != nil {
		t.Fatal(err)
	}
	if out.String() != "logs\t0\t\norphans\t5000\t\n" || strings.Join(*calls, ";") != "pacman -Rns --noconfirm -- go" {
		t.Errorf("%q, calls %q", out.String(), *calls)
	}
	// Настроек нет — автоочистка не делает ничего.
	*calls = nil
	if err := run(s, io.Discard, []string{"auto-run"}); err != nil || len(*calls) != 0 {
		t.Errorf("%v %q", err, *calls)
	}
}
