package main

import (
	"os"
	"strings"
	"testing"
)

const helperOut = "summary\t1\t4\t2\nSamsung\t16384 MiB\tDDR5\t4800 MT/s\n859B\t8192 MiB\tDDR5\t4800 MT/s\n"

// Ответ помощника: первая строка — сводка конфигурации, ниже — планки.
func TestParseInventory(t *testing.T) {
	inv := parseInventory(helperOut)
	if inv.sockets != 1 || inv.slots != 4 || inv.sticks != 2 {
		t.Errorf("сводка %d/%d/%d, нужно 1/4/2", inv.sockets, inv.slots, inv.sticks)
	}
	want := "Samsung · 16384 MiB · DDR5 · 4800 MT/s|859B · 8192 MiB · DDR5 · 4800 MT/s"
	if got := strings.Join(inv.dimm(), "|"); got != want {
		t.Errorf("планки %q, нужно %q", got, want)
	}
	if ty := inv.stickTypes(); len(ty) != 2 || ty[0] != 0 || ty[1] != 1 {
		t.Errorf("типы планок %v, нужно [0 1]", ty)
	}
	// Кэша нет — «—»; старый кэш без сводки — одни планки.
	if got := parseInventory("").dimm(); len(got) != 1 || got[0] != dash {
		t.Errorf("%q, нужно [—]", got)
	}
	if old := parseInventory("Samsung\t16384 MiB\n"); old.sockets != 0 || len(old.rows) != 1 || old.fresh() {
		t.Errorf("старый кэш: %+v", old)
	}
}

// Кэш хранит номер загрузки: в ту же загрузку помощник больше не нужен, в
// другую — нужен.
func TestFetchDimm(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	defer func(f func() ([]byte, error)) { askHelper = f }(askHelper)
	askHelper = func() ([]byte, error) { return []byte(helperOut), nil }

	if readCache().fresh() {
		t.Fatal("пустой кэш считается свежим")
	}
	msg := fetchDimm()().(dimmMsg)
	if msg.err != nil || len(msg.inv.rows) != 2 {
		t.Fatalf("ответ помощника: %+v", msg)
	}
	if inv := readCache(); !inv.fresh() || inv.slots != 4 || len(inv.rows) != 2 {
		t.Errorf("кэш после помощника: %+v", inv)
	}
	data, _ := os.ReadFile(cachePath())
	os.WriteFile(cachePath(), []byte(strings.Replace(string(data), bootID(), "другая", 1)), 0o644)
	if inv := readCache(); inv.fresh() || len(inv.rows) != 2 {
		t.Errorf("кэш прошлой загрузки: %+v", inv)
	}
}

// Кэш не записался — планки всё равно видны.
func TestFetchDimmNoCache(t *testing.T) {
	file := t.TempDir() + "/file"
	write(t, file, "")
	t.Setenv("XDG_CACHE_HOME", file) // не папка: запись не выйдет
	defer func(f func() ([]byte, error)) { askHelper = f }(askHelper)
	askHelper = func() ([]byte, error) { return []byte(helperOut), nil }

	m := newModel(MiniConfig{}, false)
	mm, _ := m.Update(fetchDimm()())
	m = mm.(model)
	if m.err != "" || !strings.Contains(strings.Join(m.lay.text[1], "\n"), "Samsung") {
		t.Errorf("планок нет, ошибка %q", m.err)
	}
	if m.mini.Slots != 4 || m.mini.Sticks != 2 {
		t.Errorf("миниатюра: %+v", m.mini)
	}
}

// setMemory — гнёзда и планки на сокет, остаток — первым сокетам; сводки
// нет — дефолт 1-4-0.
func TestSetMemory(t *testing.T) {
	for _, tc := range []struct {
		name                   string
		sockets, slots, sticks int
		want                   [][2]int // гнёзда и планки каждого сокета
	}{
		{"нет сводки — дефолт", 0, 0, 0, [][2]int{{4, 0}}},
		{"два сокета", 2, 8, 4, [][2]int{{4, 2}, {4, 2}}},
		{"сокётов нет, слоты есть", 0, 4, 2, [][2]int{{4, 2}}},
		{"с остатком", 2, 5, 3, [][2]int{{3, 2}, {2, 1}}},
		{"виртуальная машина", 4, 1, 1, [][2]int{{1, 1}, {0, 0}, {0, 0}, {0, 0}}},
	} {
		var c MiniConfig
		c.setMemory(inventory{sockets: tc.sockets, slots: tc.slots, sticks: tc.sticks})
		if c.Sockets != len(tc.want) {
			t.Errorf("%s: сокетов %d, надо %d", tc.name, c.Sockets, len(tc.want))
			continue
		}
		for i, w := range tc.want {
			if slots, sticks := c.bank(i); slots != w[0] || sticks != w[1] {
				t.Errorf("%s: сокет %d — %d/%d, надо %d/%d", tc.name, i, slots, sticks, w[0], w[1])
			}
		}
	}
}
