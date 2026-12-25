package main

import (
	"os/exec"
	"slices"
	"testing"
	"time"
)

// Процесс с рабочей папкой на флешке её держит; соседняя с похожим именем —
// свободна.
func TestUsage(t *testing.T) {
	dir := t.TempDir()
	c := exec.Command("sleep", "60")
	c.Dir = dir
	if err := c.Start(); err != nil {
		t.Skip(err)
	}
	defer func() { c.Process.Kill(); c.Wait() }()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		got := usage([]string{dir, dir[:len(dir)-1]})
		if slices.Equal(got[dir], []string{"sleep"}) && len(got) == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("%v", got)
		}
	}
	if usage(nil) != nil {
		t.Fatal("nothing mounted — nothing to look for")
	}
}
