package main

import (
	"os"
	"strings"
	"testing"

	"mos/internal/disktool"
)

func TestAuto(t *testing.T) {
	conf := t.TempDir() + "/mos/disktool.json"
	for _, bad := range []string{"", "auto", "auto trash 14", "auto caches 14", "auto logs 1", "auto logs -14", "auto logs x",
		"auto packages 9", "auto orphans 2", "auto logs 14 more", "other logs 14", "auto /etc 14"} {
		if err := run(conf, strings.Fields(bad)); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	if _, err := os.Stat(conf); err == nil {
		t.Fatal("a refused call wrote the file")
	}
	for _, good := range []string{"auto logs 30", "auto packages 2", "auto orphans 1", "auto logs 0"} {
		if err := run(conf, strings.Fields(good)); err != nil {
			t.Errorf("%q: %v", good, err)
		}
	}
	if a, err := disktool.LoadAuto(conf); err != nil || a != (disktool.Auto{Packages: 2, Orphans: true}) {
		t.Errorf("%+v %v", a, err)
	}
}
