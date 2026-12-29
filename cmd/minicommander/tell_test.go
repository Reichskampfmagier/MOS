package main

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"mos/internal/notify"
)

// Конец операции — уведомлением, только если окно не в фокусе: удача — после
// долгой операции, ошибка — всегда, отмена и ожидание решения — нет.
func TestTellOp(t *testing.T) {
	var got []string
	defer func(f func(string, ...string) error) { notify.Run = f }(notify.Run)
	notify.Run = func(_ string, args ...string) error {
		got = append(got, strings.Join(args[slices.Index(args, "--")+1:], " "))
		return nil
	}
	const long = 2 * notify.Long
	fail := func(m *model) { m.report("no space left") }
	for _, c := range []struct {
		name  string
		blur  bool
		ago   time.Duration
		msg   opDoneMsg
		stale string
		want  string
	}{
		{name: "in focus", ago: long, msg: opDoneMsg{files: 3}},
		{name: "short", blur: true, msg: opDoneMsg{files: 3}},
		{name: "long", blur: true, ago: long, msg: opDoneMsg{files: 240}, want: "copied · 240 files"},
		{name: "old error is not its own", blur: true, ago: long, msg: opDoneMsg{files: 1}, stale: "busy", want: "copied · 1 file"},
		{name: "canceled", blur: true, ago: long, msg: opDoneMsg{canceled: true}},
		{name: "failed", blur: true, msg: opDoneMsg{apply: fail}, want: "minicommander no space left"},
		{name: "failed in focus", msg: opDoneMsg{apply: fail}},
		{name: "names taken", blur: true, ago: long, msg: opDoneMsg{apply: func(m *model) { m.pend.collide = []transfer{{}} }}},
	} {
		got = nil
		m, _ := fixture(t)
		if c.blur {
			m = step(m, tea.BlurMsg{})
		}
		m.err = c.stale
		c.msg.op = &operation{what: "copy", start: time.Now().Add(-c.ago)}
		m.op = c.msg.op
		m, cmd := m.update(c.msg)
		if cmd != nil {
			cmd()
		}
		if strings.Join(got, "|") != c.want || m.err != c.stale && c.msg.apply == nil {
			t.Errorf("%s: %q, err %q", c.name, got, m.err)
		}
	}
}

// Сколько файлов скопировано — вместе с вложенными.
func TestCopyCounts(t *testing.T) {
	src := t.TempDir()
	for _, p := range []string{"a", "d/b", "d/e/c"} {
		p = filepath.Join(src, p)
		if err := errors.Join(os.MkdirAll(filepath.Dir(p), 0o755), os.WriteFile(p, []byte("x"), 0o644)); err != nil {
			t.Fatal(err)
		}
	}
	j := &job{}
	if err := CopyAny(src, t.TempDir()+"/x", j); err != nil || j.files != 3 {
		t.Fatal(err, j.files)
	}
}
