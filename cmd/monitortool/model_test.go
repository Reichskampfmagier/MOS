package main

import (
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

func press(m *model, keys ...string) {
	for _, k := range keys {
		m.key(k, false)
	}
}

func demo(set int) model {
	m := newModel(mockSets(), set)
	m.width, m.height = 100, 50
	return m
}

func TestArgs(t *testing.T) {
	for _, c := range []struct {
		args string
		want int
		ok   bool
	}{{"-md", 2, true}, {"-md=2", 1, true}, {"-md 3", 2, true}, {"-md=9", 0, false}, {"-md=", 0, false}, {"", 0, false}, {"-x", 0, false}, {"-md=1 2", 0, false}} {
		got, err := parseMD(strings.Fields(c.args))
		if got != c.want || (err == nil) != c.ok {
			t.Errorf("%q: %d, %v", c.args, got, err)
		}
	}
}

func TestBestScale(t *testing.T) {
	want := map[string]float64{"Dell U2720Q": 1.5, "LG 24MP88": 1, "ASUS VG27AQ": 1, "Built-in monitor": 2}
	for _, s := range mockSets() {
		for _, mon := range s.Mons {
			if got := mon.bestScale(); got != want[mon.Name] {
				t.Errorf("%s: scale %v, want %v", mon.Name, got, want[mon.Name])
			}
		}
	}
}

// Мониторы стоят вплотную, что бы ни нажимали.
func TestAlwaysJoined(t *testing.T) {
	keys := []string{"up", "down", "left", "right", "shift+up", "shift+down", "shift+left", "shift+right", "enter", "enter", "m", "m", "x", "f", "d", "esc", "+", "-", "tab"}
	for seed := range uint64(60) {
		t.Run("", func(t *testing.T) {
			t.Parallel()
			r := rand.New(rand.NewPCG(seed, 1))
			m := demo(2)
			m.width, m.height = 30+r.IntN(80), 8+r.IntN(40)
			for n := range 400 {
				k := keys[r.IntN(len(keys))]
				if m.keep != nil {
					m.keep.ready = time.Now().Add(-2 * KeepGuard)
				}
				press(&m, k)
				if m.quit {
					m.quit = false
				}
				s := m.cur()
				p := s.places()
				if s.on() < 1 || !p.valid() {
					t.Fatalf("seed %d step %d %q: %v", seed, n, k, p)
				}
				for i, c := range s.Conf {
					if w, h := c.size(); c.On && (c.Pos.W != w || c.Pos.H != h) {
						t.Fatalf("seed %d step %d: monitor %d is %v, want %d×%d", seed, n, i, c.Pos, w, h)
					}
				}
				for _, l := range strings.Split(m.render(), "\n") {
					if lipgloss.Width(l) > m.width {
						t.Fatalf("seed %d: line %d wide in %d: %q", seed, lipgloss.Width(l), m.width, ansi.Strip(l))
					}
				}
				if got := strings.Count(m.render(), "\n") + 1; got > m.height {
					t.Fatalf("seed %d: %d lines in %d", seed, got, m.height)
				}
			}
		})
	}
}

func TestMove(t *testing.T) {
	m := demo(2) // ASUS, Dell, LG слева направо
	press(&m, "m", "right")
	if got := m.move.now.order(); !slices.Equal(got, []int{1, 0, 2}) {
		t.Fatalf("one step right: %v", got)
	}
	press(&m, "right", "enter")
	if got := m.cur().places().order(); !slices.Equal(got, []int{1, 2, 0}) {
		t.Fatalf("two steps right: %v", got)
	}
	was := m.cur().places()
	press(&m, "m", "up", "esc")
	if got := m.cur().places(); got[0] != was[0] {
		t.Fatal("esc did not bring the monitor back")
	}
}

func TestSlide(t *testing.T) {
	m := demo(3 - 2) // ноутбук 1440×900, Dell 2560×1440
	press(&m, "m", "shift+down")
	if p := m.move.now; p[0].Y != 270 {
		t.Fatalf("center: %v", p)
	}
	press(&m, "shift+down")
	if p := m.move.now; p[0].bottom() != p[1].bottom() {
		t.Fatalf("bottom: %v", p)
	}
}

func TestKeep(t *testing.T) {
	m := demo(0)
	was := m.cur().Conf[0]
	press(&m, "enter", "down", "enter")
	if m.keep == nil || m.cur().Conf[0].W != 2560 {
		t.Fatal("the change did not apply")
	}
	press(&m, "enter")
	if m.keep == nil {
		t.Fatal("a double enter confirmed")
	}
	m.keep.ready = time.Now().Add(-2 * KeepGuard)
	m.key("enter", true)
	if m.keep == nil {
		t.Fatal("a held enter confirmed")
	}
	press(&m, "x")
	if m.keep == nil {
		t.Fatal("another key answered")
	}
	now, _ := m.Update(pulseMsg(m.keep.since.Add(KeepWait)))
	m = now.(model)
	if m.keep != nil || m.cur().Conf[0] != was {
		t.Fatal("silence did not bring the old mode back")
	}
	press(&m, "enter", "down", "enter")
	m.keep.ready = time.Now().Add(-2 * KeepGuard)
	press(&m, "enter")
	if m.keep != nil || m.cur().Conf[0].W != 2560 {
		t.Fatal("enter did not keep")
	}
	press(&m, "x")
	if !m.cur().Conf[0].On || !m.isErr {
		t.Fatal("the last monitor went off")
	}
}

func TestDesks(t *testing.T) {
	for _, c := range []struct {
		size, b    int
		desk, keys string
	}{
		{5, 1, "6–10", "win + 6…0"},
		{5, 2, "11–15", "win + ctrl + 1…5"},
		{10, 3, "31–40", "win + ctrl + alt + 1…0"},
		{20, 0, "1–20", "win + 1…0, win + ctrl + 1…0"},
	} {
		if d, k := desksText(c.size, c.b), keysText(c.size, c.b); d != c.desk || k != c.keys {
			t.Errorf("%d/%d: %q %q", c.size, c.b, d, k)
		}
	}
	m := demo(1)
	press(&m, "d", "right", "down", "right", "enter", "down", "down", "enter") // fixed, блок 20 (→ у него ничего не меняет)
	if m.ws != (desks{true, 20}) {
		t.Fatalf("%+v", m.ws)
	}
	press(&m, "down", "enter", "down", "enter") // первому — второй блок: обмен
	if s := m.cur().share(m.ws); s[0] != 1 || s[1] != 0 {
		t.Fatalf("no swap: %v", s)
	}
	press(&m, "tab") // три монитора: блоков по 20 не хватает
	if got := m.ws.sizeFor(m.cur().on()); got != 10 || m.ws.Size != 20 {
		t.Fatalf("size %d, saved %d", got, m.ws.Size)
	}
	press(&m, "shift+tab")
	if s := m.cur().share(m.ws); s[0] != 1 {
		t.Fatalf("the choice is lost: %v", s)
	}
}

// Экраны для глаз: go test -run Screens -v ./cmd/monitortool
func TestScreens(t *testing.T) {
	show := func(name string, set, w, h int, keys ...string) {
		m := demo(set)
		m.width, m.height = w, h
		press(&m, keys...)
		t.Logf("%s\n%s", name, strings.TrimRight(ansi.Strip(m.render()), "\n "))
	}
	show("two", 1, 100, 50)
	show("three", 2, 100, 50, "down", "right")
	show("menu", 1, 100, 50, "down", "right", "right", "enter")
	show("keep", 1, 100, 50, "enter", "down", "enter")
	show("advanced", 2, 100, 50, "f")
	show("move", 2, 100, 50, "m", "right", "up")
	show("shared", 1, 100, 50, "d")
	show("fixed", 2, 100, 50, "d", "right", "down", "down", "down", "enter")
	show("block", 2, 100, 50, "d", "right", "down", "enter")
	show("off", 1, 100, 50, "x")
	show("narrow", 1, 50, 40, "down", "down")
	show("low", 1, 100, 14, "enter")
}
