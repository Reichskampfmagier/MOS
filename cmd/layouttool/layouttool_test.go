package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"magicos/internal/layouts"
)

const sampleXML = `<xkbConfigRegistry><layoutList>
<layout><configItem><name>us</name><shortDescription>en</shortDescription><description>English (US)</description></configItem>
<variantList><variant><configItem><name>dvorak</name><description>English (Dvorak)</description></configItem></variant></variantList></layout>
<layout><configItem><name>ru</name><shortDescription>ru</shortDescription><description>Russian</description></configItem>
<variantList><variant><configItem><name>phonetic</name><description>Russian (phonetic)</description></configItem></variant></variantList></layout>
<layout><configItem><name>eu</name><shortDescription>eu</shortDescription><description>EurKEY (US)</description></configItem></layout>
</layoutList></xkbConfigRegistry>`

func catalog(t *testing.T) []layout {
	t.Helper()
	cat, err := layouts.ParseCatalog([]byte(sampleXML))
	if err != nil {
		t.Fatal(err)
	}
	return cat
}

func TestCatalog(t *testing.T) {
	cat := catalog(t)
	if len(cat) != 5 {
		t.Fatalf("got %d layouts", len(cat))
	}
	dv := cat[1]
	if dv.ID() != "us(dvorak)" || dv.Label() != "En" || dv.Desc != "English (Dvorak)" {
		t.Errorf("variant: %+v", dv)
	}
	if l, ok := layouts.ByDesc(cat, "EurKEY (US)"); !ok || l.Layout != "eu" {
		t.Errorf("byDesc: %+v %v", l, ok)
	}
	if !dv.Matches("dvo en") || dv.Matches("russian") {
		t.Error("matches")
	}
}

func TestApplyCmds(t *testing.T) {
	cat := catalog(t)
	got := applyCmds([]layout{cat[0], cat[3]}, 1)
	want := []string{
		`input type:keyboard xkb_variant ""`,
		`input type:keyboard xkb_layout "us,ru"`,
		`input type:keyboard xkb_variant ",phonetic"`,
		`input type:keyboard xkb_switch_layout 1`,
	}
	if !slices.Equal(got, want) {
		t.Errorf("got %q", got)
	}
	// Без вариантов — вариант только сбрасывается.
	if got := applyCmds([]layout{cat[0], cat[2]}, 0); len(got) != 3 {
		t.Errorf("got %q", got)
	}
}

func TestLayoutConf(t *testing.T) {
	cat := catalog(t)
	names, vars := parseLayoutConf(layoutConf([]layout{cat[4], cat[3]}, false))
	if !slices.Equal(names, []string{"eu", "ru"}) || !slices.Equal(vars, []string{"", "phonetic"}) {
		t.Errorf("%q %q", names, vars)
	}
}

func TestSwayError(t *testing.T) {
	if e := swayError([]byte(`[{"success":false,"error":"Failed to compile keymap"}]`)); e != "Failed to compile keymap" {
		t.Errorf("%q", e)
	}
	if e := swayError([]byte(`[{"success":true}]`)); e != "" {
		t.Errorf("%q", e)
	}
}

func press(m model, keys ...string) (model, tea.Cmd) {
	var cmd tea.Cmd
	for _, k := range keys {
		var msg tea.KeyPressMsg
		switch k {
		case "enter":
			msg = tea.KeyPressMsg{Code: tea.KeyEnter}
		case "esc":
			msg = tea.KeyPressMsg{Code: tea.KeyEscape}
		case "up":
			msg = tea.KeyPressMsg{Code: tea.KeyUp}
		case "down":
			msg = tea.KeyPressMsg{Code: tea.KeyDown}
		case "left":
			msg = tea.KeyPressMsg{Code: tea.KeyLeft}
		case "right":
			msg = tea.KeyPressMsg{Code: tea.KeyRight}
		case "backspace":
			msg = tea.KeyPressMsg{Code: tea.KeyBackspace}
		default:
			r := []rune(k)[0]
			msg = tea.KeyPressMsg{Code: r, Text: k}
		}
		var tm tea.Model
		tm, cmd = m.Update(msg)
		m = tm.(model)
	}
	return m, cmd
}

func testModel(t *testing.T) model {
	cat := catalog(t)
	ls := []layout{cat[4], cat[2]} // eu, ru
	return newModel(cat, ls, swayKeyboard{Type: "keyboard", Names: []string{"EurKEY (US)", "Russian"}, Active: 1}, false, false, nil)
}

func TestStartsOnActive(t *testing.T) {
	m := testModel(t)
	if m.cursor != 1 || m.active != 1 {
		t.Errorf("cursor %d active %d", m.cursor, m.active)
	}
}

func TestRemoveAsks(t *testing.T) {
	m := testModel(t)
	m, _ = press(m, "x")
	if m.ask != 1 {
		t.Fatal("x must ask")
	}
	m, _ = press(m, "x") // повторное X ничего не делает
	if m.ask != 1 || len(m.ls) != 2 {
		t.Fatal("second x changed something")
	}
	m, _ = press(m, "esc")
	if m.ask != -1 || m.quit {
		t.Fatal("esc must only drop the question")
	}
	m, _ = press(m, "ч") // X на русской раскладке
	if m.ask != 1 {
		t.Fatal("russian x must ask")
	}
	m, _ = press(m, "down") // любая другая клавиша снимает вопрос
	if m.ask != -1 {
		t.Fatal("other key must drop the question")
	}
	m, _ = press(m, "x")
	m, cmd := press(m, "enter")
	if len(m.ls) != 1 || m.ls[0].Layout != "eu" || cmd == nil || !m.busy {
		t.Fatalf("enter must remove: %+v", m.ls)
	}
}

func TestLastCannotBeRemoved(t *testing.T) {
	m := testModel(t)
	m.ls = m.ls[:1]
	m.cursor = 0
	m, _ = press(m, "x")
	if m.ask != -1 {
		t.Error("last layout must not be removable")
	}
}

func TestReorder(t *testing.T) {
	m := testModel(t)
	var tm tea.Model
	tm, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyUp, Mod: tea.ModAlt})
	m = tm.(model)
	if m.ls[0].Layout != "ru" || m.cursor != 0 {
		t.Errorf("alt+up: %+v cursor %d", m.ls, m.cursor)
	}
}

// fakeSway — вместо swaymsg: записывает команды, отвечает по refuse (какую
// команду отклонить) и отдаёт keyboards на get_inputs.
type fakeSway struct {
	sent      []string
	refuse    string
	keyboards []swayKeyboard
}

func newFakeSway(t *testing.T) *fakeSway {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	f := &fakeSway{}
	run, start := runSway, startShell
	t.Cleanup(func() { runSway, startShell = run, start })
	startShell = func() error { return nil }
	runSway = func(args ...string) ([]byte, error) {
		if args[0] == "-t" {
			return json.Marshal(f.keyboards)
		}
		f.sent = append(f.sent, args[0])
		if f.refuse != "" && strings.Contains(args[0], f.refuse) {
			return []byte(`[{"success":true},{"success":false,"error":"no such thing"},{"success":true}]`), errors.New("exit status 2")
		}
		return []byte(`[{"success":true}]`), nil
	}
	return f
}

// finish выполняет команду модели и отдаёт ей ответ sway.
func finish(t *testing.T, m model, cmd tea.Cmd) model {
	t.Helper()
	if cmd == nil {
		t.Fatal("no command")
	}
	msg := cmd()
	if batch, ok := msg.(tea.BatchMsg); ok {
		msg = batch[len(batch)-1]() // первая — мигание
	}
	tm, _ := m.Update(msg.(appliedMsg))
	return tm.(model)
}

func TestRadialToggle(t *testing.T) {
	newFakeSway(t)
	m := testModel(t)
	step := func(key string, want bool) {
		t.Helper()
		var cmd tea.Cmd
		m, cmd = press(m, key)
		m = finish(t, m, cmd)
		if m.radial != want || loadFlag(RadialFile) != want || m.isErr {
			t.Errorf("%s: radial %v file %v status %q", key, m.radial, loadFlag(RadialFile), m.status)
		}
	}
	m, _ = press(m, "up", "up", "up")
	step("enter", true)
	step("left", false)
	if _, cmd := press(m, "left"); cmd != nil { // уже off — остаётся off
		t.Error("← twice must do nothing")
	}
	step("right", true)
}

// sway отказал: переключатель, его файл и layout.conf — прежние.
func TestRadialRefused(t *testing.T) {
	f := newFakeSway(t)
	m := testModel(t)
	if err := saveLayouts(m.ls, false); err != nil {
		t.Fatal(err)
	}
	f.refuse = "layoutmenu open"
	m, _ = press(m, "up", "up", "up")
	m, cmd := press(m, "enter")
	m = finish(t, m, cmd)
	p, _ := confPath(LayoutFile)
	conf, _ := os.ReadFile(p)
	if m.radial || loadFlag(RadialFile) || !m.isErr || strings.Contains(string(conf), "layoutmenu") {
		t.Errorf("radial %v file %v status %q conf:\n%s", m.radial, loadFlag(RadialFile), m.status, conf)
	}
}

// Больше четырёх раскладок клавиатура не держит — и без кругового меню.
func TestMaxLayouts(t *testing.T) {
	m := testModel(t)
	m.ls = catalog(t)[:MaxLayouts]
	m.cursor = 0
	m, _ = press(m, "a")
	if m.add != nil || m.status != "4 layouts max" {
		t.Errorf("picker %v status %q", m.add, m.status)
	}
	m.ls = m.ls[:MaxLayouts-1]
	if m, _ = press(m, "a"); m.add == nil {
		t.Error("a must open the picker with 3 layouts")
	}
}

// Экранная клавиатура со своей раскладкой, даже первая в списке, не
// подменяет свой список, а её события не сбивают включённую раскладку.
func TestVirtualKeyboard(t *testing.T) {
	cat := catalog(t)
	ls := []layout{cat[4], cat[2]}
	virtual := swayKeyboard{Type: "keyboard", Names: []string{"English (US)"}}
	other := swayKeyboard{Type: "keyboard", Names: []string{"English (US)", "German"}}
	mine := swayKeyboard{Type: "keyboard", Names: []string{"EurKEY (US)", "Russian"}, Active: 1}
	mouse := swayKeyboard{Type: "pointer"}
	if k, ok := keyboard([]swayKeyboard{mouse, virtual, other, mine}, ls); !ok || k.Active != 1 {
		t.Errorf("own list: %+v", k)
	}
	if k, _ := keyboard([]swayKeyboard{virtual, mine}, nil); k.Active != 1 { // файла ещё нет
		t.Errorf("no list: %+v", k)
	}
	if _, ok := keyboard([]swayKeyboard{mouse}, ls); ok {
		t.Error("mouse is not a keyboard")
	}
	tm, _ := testModel(t).Update(kbdMsg{k: virtual})
	if m := tm.(model); m.active != 1 {
		t.Errorf("active %d after a foreign event", m.active)
	}
	mine.Active = 0
	tm, _ = testModel(t).Update(kbdMsg{k: mine})
	if m := tm.(model); m.active != 0 {
		t.Errorf("active %d after own event", m.active)
	}
}

// Имя в карте клавиатуры бывает не таким, как в каталоге: своему файлу
// верим, если число раскладок то же.
func TestCurrentTrustsFile(t *testing.T) {
	f := newFakeSway(t)
	cat := catalog(t)
	if err := saveLayouts([]layout{cat[4], cat[3]}, false); err != nil {
		t.Fatal(err)
	}
	f.keyboards = []swayKeyboard{{Type: "keyboard", Names: []string{"EurKEY (US)", "English (US)"}}}
	ls, _, err := current(cat)
	if err != nil || len(ls) != 2 || ls[1].ID() != "ru(phonetic)" {
		t.Errorf("%+v %v", ls, err)
	}
	f.keyboards[0].Names = []string{"Russian"} // sway настроен иначе
	if ls, _, _ = current(cat); len(ls) != 1 || ls[0].ID() != "ru" {
		t.Errorf("%+v", ls)
	}
}

// sway не принял новый список: прежний ставится заново (варианты уже
// сброшены), на экране и в файле — тоже прежний.
func TestRefusedRestores(t *testing.T) {
	f := newFakeSway(t)
	cat := catalog(t)
	ls := []layout{cat[1], cat[2]} // dvorak, ru
	k := swayKeyboard{Type: "keyboard", Names: []string{"English (Dvorak)", "Russian"}, Active: 1}
	f.keyboards = []swayKeyboard{k}
	m := newModel(cat, ls, k, false, false, nil)
	f.refuse = `"us,ru,eu"`
	m, _ = press(m, "a", "e", "u", "r")
	m, cmd := press(m, "enter")
	m = finish(t, m, cmd)
	if len(f.sent) != 2 || f.sent[1] != strings.Join(applyCmds(ls, 1), "; ") {
		t.Errorf("sent %q", f.sent)
	}
	if len(m.ls) != 2 || m.cursor != 1 || m.active != 1 || m.status != "no such thing" || !m.isErr {
		t.Errorf("%+v cursor %d active %d status %q", m.ls, m.cursor, m.active, m.status)
	}
	if _, ok, _ := loadLayouts(cat); ok {
		t.Error("refused list was saved")
	}
}

// Раскладка, кода которой нет, никуда не отправляется; убрать её можно.
func TestUnknownLayout(t *testing.T) {
	f := newFakeSway(t)
	cat := catalog(t)
	k := swayKeyboard{Type: "keyboard", Names: []string{"My layout", "Russian"}, Active: 1}
	f.keyboards = []swayKeyboard{k}
	m := newModel(cat, fromSway(cat, k.Names), k, false, false, nil)
	for _, keys := range [][]string{{"a"}, {"up", "up", "enter"}, {"up", "up", "up", "right"}} {
		if keys[0] == "up" {
			m.infield = true // Enter на in-field hint раскладок не касается
		}
		n, _ := press(m, keys...)
		if keys[len(keys)-1] != "enter" && (n.busy || n.add != nil || !n.isErr) {
			t.Errorf("%q: busy %v status %q", keys, n.busy, n.status)
		}
	}
	tm, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyUp, Mod: tea.ModAlt})
	if n := tm.(model); cmd != nil || n.cursor != 1 || !n.isErr {
		t.Errorf("reorder: cursor %d status %q", n.cursor, n.status)
	}
	if err := saveLayouts(m.ls, false); err == nil {
		t.Error("saved")
	}
	if len(f.sent) != 0 {
		t.Errorf("sent %q", f.sent)
	}
	m, cmd = press(m, "up", "x", "enter")
	if m = finish(t, m, cmd); len(m.ls) != 1 || m.isErr {
		t.Errorf("remove: %+v %q", m.ls, m.status)
	}
}

// Быстрые alt+↑: пока sway занят, курсор не уходит от своей раскладки.
func TestReorderBusy(t *testing.T) {
	cat := catalog(t)
	m := newModel(cat, cat[:3], swayKeyboard{Names: make([]string, 3), Active: 2}, false, false, nil)
	for range 2 {
		tm, _ := m.Update(tea.KeyPressMsg{Code: tea.KeyUp, Mod: tea.ModAlt})
		m = tm.(model)
	}
	if m.cursor != 1 || m.ls[1].ID() != cat[2].ID() {
		t.Errorf("cursor %d ls %+v", m.cursor, m.ls)
	}
}

// Настройки — ссылка (dotfiles): она остаётся, меняется файл за ней.
func TestSaveKeepsLink(t *testing.T) {
	newFakeSway(t)
	p, _ := confPath(LayoutFile)
	real := filepath.Join(t.TempDir(), "layout.conf")
	os.WriteFile(real, nil, 0o644)
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.Symlink(real, p); err != nil {
		t.Fatal(err)
	}
	if err := saveLayouts(catalog(t)[:1], false); err != nil {
		t.Fatal(err)
	}
	if to, err := os.Readlink(p); err != nil || to != real {
		t.Errorf("link %q %v", to, err)
	}
	if b, _ := os.ReadFile(real); !strings.Contains(string(b), `xkb_layout "us"`) {
		t.Errorf("target %q", b)
	}
}

// Вставка — в поле поиска, а вне его ничего не делает.
func TestPastePicker(t *testing.T) {
	paste := func(m model, s string) model {
		tm, _ := m.Update(tea.PasteMsg{Content: s})
		return tm.(model)
	}
	m := paste(testModel(t), "x")
	if m.ask != -1 {
		t.Error("paste outside a field")
	}
	m, _ = press(m, "a")
	if m = paste(m, "dvorak\n"); string(m.add.Query) != "dvorak" || len(m.candidates()) != 1 {
		t.Errorf("query %q", string(m.add.Query))
	}
	if m = paste(m, strings.Repeat("x", 100)); string(m.add.Query) != "dvorak" || m.status != "too long" {
		t.Errorf("query %q status %q", string(m.add.Query), m.status)
	}
}

// Низкий терминал: отступ снизу сжимается, верх окна не теряется.
func TestLowTerminal(t *testing.T) {
	m := testModel(t)
	m.height = 9
	if n := strings.Count(m.render(), "\n") + 1; n > 9 {
		t.Errorf("%d lines", n)
	}
}

func TestWinSpace(t *testing.T) {
	if !strings.Contains(layoutConf(catalog(t)[:1], true), "bindsym --no-repeat --no-warn --to-code Mod4+space nop magicos-layoutmenu open\nbindsym --release Mod4+space nop magicos-layoutmenu release") {
		t.Error("radial on: win+space must open the menu")
	}
	if !strings.Contains(layoutConf(catalog(t)[:1], false), "xkb_switch_layout next") {
		t.Error("radial off: win+space must switch")
	}
}

func TestPicker(t *testing.T) {
	m := testModel(t)
	m, _ = press(m, "a", "d", "v")
	if m.add == nil || string(m.add.Query) != "dv" {
		t.Fatal("letters must go into the field")
	}
	if c := m.candidates(); len(c) != 1 || c[0].ID() != "us(dvorak)" {
		t.Fatalf("candidates %+v", c)
	}
	m, _ = press(m, "backspace") // в поле Backspace стирает знак
	if m.add == nil || string(m.add.Query) != "d" {
		t.Fatal("backspace must erase in the field")
	}
	m, cmd := press(m, "v", "enter")
	if m.add != nil || len(m.ls) != 3 || m.ls[2].ID() != "us(dvorak)" || cmd == nil {
		t.Fatalf("enter must add: %+v", m.ls)
	}
}

func TestRender(t *testing.T) {
	m := testModel(t)
	out := strings.Split(ansi.Strip(m.render()), "\n")
	want := []string{
		"  active layout:  ● Ru  Russian",
		"  radial menu      off   on ",
		"  in-field hint    off   on ",
		"─ available layouts ────────────────────────────────────",
		"  ○ Eu  EurKEY (US)",
		"› ● Ru  Russian                                         ",
		"  a add · x remove · alt+↑↓ order · q quit", // курсор на включённой — enter не нужен
	}
	for i, w := range want {
		if out[i] != w {
			t.Errorf("line %d:\n got %q\nwant %q", i, out[i], w)
		}
	}
}

// Данные меню: не больше MaxLayouts, включённая — только если sway про тот же список.
func TestMenuData(t *testing.T) {
	cat := catalog(t)
	d := newMenuData(cat[:5], swayKeyboard{Names: make([]string, 5), Active: 4})
	if len(d.Layouts) != MaxLayouts || d.Active != -1 || d.Layouts[1].Label != "En" {
		t.Errorf("%+v", d)
	}
	d = newMenuData(cat[:2], swayKeyboard{Names: make([]string, 2), Active: 1})
	if d.Active != 1 || d.Layouts[1].Desc != "English (Dvorak)" {
		t.Errorf("%+v", d)
	}
}

// in-field hint: ←→ и Enter, как radial menu; сохраняется в файл.
func TestInfieldToggle(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	m := testModel(t)
	m, _ = press(m, "up", "up", "right")
	if !m.infield || !loadFlag(InfieldFile) || m.radial {
		t.Error("→ on in-field hint must turn it on")
	}
	m, _ = press(m, "enter")
	if m.infield || loadFlag(InfieldFile) {
		t.Error("enter must turn it off")
	}
}

func TestHintText(t *testing.T) {
	cases := map[string]string{"show Ru 1": "● Ru", "show En 0": "○ En", "hide": ""}
	for in, want := range cases {
		if got, _, ok := hintText(in); !ok || got != want {
			t.Errorf("%q → %q", in, got)
		}
	}
	if _, _, ok := hintText("show Ru"); ok {
		t.Error("bad command accepted")
	}
}

// После stop процесс swaymsg не остаётся ждать следующего события.
func TestSubscribeStops(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "swaymsg"), []byte("#!/bin/sh\nexec sleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	ch, stop, err := subscribe("input")
	if err != nil {
		t.Fatal(err)
	}
	stop()
	select {
	case <-ch: // поток закрыт — процесс закончился
	case <-time.After(5 * time.Second):
		t.Fatal("swaymsg is still running")
	}
}
