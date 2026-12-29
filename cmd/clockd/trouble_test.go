package main

import (
	"slices"
	"testing"
)

// О неполадке говорят один раз, пока она не прошла; прошла и вернулась — снова.
func TestTroubleTold(t *testing.T) {
	var told []string
	var last func() bool
	b := &trouble{changed: func() {}, tell: func(s string, still func() bool) {
		told, last = append(told, s), still
	}}
	for _, s := range []string{"", "no space", "no space", "read-only", "", "no space"} {
		b.set(&b.save, s)
	}
	b.set(&b.wake, "can't wake")
	if want := []string{"no space", "no space", "can't wake"}; !slices.Equal(told, want) {
		t.Fatalf("%q", told)
	}
	if !last() {
		t.Fatal("still there")
	}
	if b.set(&b.wake, ""); last() {
		t.Fatal("gone")
	}
}
