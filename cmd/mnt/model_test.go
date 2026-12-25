package main

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/godbus/dbus/v5"

	"magicos/internal/notify"
	"magicos/internal/theme"
)

func send(m model, msg tea.Msg) (model, tea.Cmd) {
	next, cmd := m.Update(msg)
	return next.(model), cmd
}

func press(m model, keys ...rune) model {
	for _, k := range keys {
		m, _ = send(m, tea.KeyPressMsg{Code: k})
	}
	return m
}

var ctrlC = tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}

func screen(m model) string { return strings.TrimRight(ansi.Strip(m.View().Content), " \n") }

func see(t *testing.T, m model, want ...string) {
	t.Helper()
	for _, s := range want {
		if !strings.Contains(screen(m), s) {
			t.Fatalf("no %q:\n%s", s, screen(m))
		}
	}
}

func hide(t *testing.T, m model, not ...string) {
	t.Helper()
	for _, s := range not {
		if strings.Contains(screen(m), s) {
			t.Fatalf("%q must be gone:\n%s", s, screen(m))
		}
	}
}

func stick(mounts ...string) device { return disk("sdb", 1, part("sdb1", "vfat", mounts...)) }

// finished — действие над строкой, о котором ответил udisks2.
func finished(m model, path string, err error, devs ...device) (model, tea.Cmd) {
	return send(m, opDoneMsg{question: m.jobs[path].question, err: err, devs: devs})
}

var errBusy = dbus.Error{Name: udisksErr + "DeviceBusy"}

// Повтор клавиши не выполняет действие, Esc и посторонняя клавиша снимают
// вопрос, выполняет только Enter.
func TestQuestion(t *testing.T) {
	m := newModel([]device{stick(), disk("sdc", 2, part("sdc1", "vfat"))})
	m = press(m, 'f', 'f')
	see(t, m, "mount?", "enter confirm")
	if len(m.jobs) != 0 {
		t.Fatal("double press acted")
	}
	hide(t, press(m, tea.KeyEscape), "mount?")
	hide(t, press(m, tea.KeyBackspace), "mount?")
	m = press(m, 'z')
	hide(t, m, "mount?")
	if m = press(m, 'f', tea.KeyDown); m.confirm.act != actNone || m.cursor != 1 {
		t.Fatal("an arrow drops the question and moves")
	}
	m = press(m, 'x')
	see(t, m, "eject?")
	see(t, press(m, 'f'), "mount?") // другое действие — другой вопрос
	m = press(m, tea.KeyEnter)
	if j := m.jobs["/dev/sdc1"]; j == nil || j.act != actEject {
		t.Fatal("enter must act")
	}
	see(t, m, "ejecting…")
	if m = press(m, tea.KeyEnter); len(m.jobs) != 1 {
		t.Fatal("enter without a question")
	}
	// Пока диск извлекается, с ним больше ничего не сделать.
	if m = press(m, 'f', 'x'); m.confirm.act != actNone {
		t.Fatal("asked about a disk being ejected")
	}
}

// Пока спрашивали, устройство стало другим — вопроса больше нет.
func TestQuestionDropped(t *testing.T) {
	for name, c := range map[string]struct {
		key rune
		now []device
	}{
		"mounted by another":   {'f', []device{stick("/mnt/a")}},
		"swapped":              {'f', []device{disk("sdb", 2, part("sdb1", "vfat"))}},
		"swapped, eject":       {'x', []device{disk("sdb", 2, part("sdb1", "vfat"))}},
		"neighbour mounted":    {'x', []device{disk("sdb", 1, part("sdb1", "vfat"), part("sdb2", "vfat", "/mnt/a"))}},
		"pulled out":           {'f', nil},
		"another disk instead": {'f', []device{disk("sdc", 2, part("sdc1", "vfat"))}},
	} {
		m := press(newModel([]device{stick()}), c.key)
		if m, _ = send(m, devsMsg{devs: []device{stick()}}); m.confirm.act == actNone {
			t.Errorf("%s: nothing changed, but the question is gone", name)
		}
		if m, _ = send(m, devsMsg{devs: c.now}); m.confirm.act != actNone {
			t.Errorf("%s: the question stayed", name)
		}
	}
	m := press(newModel([]device{stick("/mnt/a")}), 'f')
	see(t, m, "unmount?")
	if m, _ = send(m, usageMsg{"/mnt/a": {"nvim"}}); m.confirm.act != actNone {
		t.Error("busy: the question stayed")
	}
	see(t, m, "busy · nvim")
}

// Закрыть посреди действия: окно ждёт конца; ошибка его удерживает.
func TestLeave(t *testing.T) {
	start := func() model { return press(newModel([]device{stick("/mnt/a")}), 'f', tea.KeyEnter) }
	for _, k := range []tea.KeyPressMsg{{Code: 'q'}, {Code: tea.KeyEscape}, ctrlC} {
		m, cmd := send(start(), k)
		if m.quit || cmd != nil {
			t.Fatal("closed in the middle of unmounting")
		}
		see(t, m, "closing when done…", "esc stay", "ctrl+c close now")
		if m = press(m, 'q', 'f', 'x'); m.quit || m.confirm.act != actNone {
			t.Fatal("a key worked while closing")
		}
		ok, cmd := finished(m, "/dev/sdb1", nil, stick())
		if !ok.quit || cmd == nil {
			t.Fatal("must close when done")
		}
		m = press(newModel(nil), 'q')
		if !m.quit {
			t.Fatal("nothing goes on: q closes")
		}
	}

	m, _ := finished(press(start(), 'q'), "/dev/sdb1", errBusy, stick("/mnt/a"))
	if m.quit || m.leaving {
		t.Fatal("an error must keep the window")
	}
	see(t, m, "busy · in use")

	m, _ = finished(press(start(), 'q', tea.KeyEscape), "/dev/sdb1", nil, stick())
	if m.quit {
		t.Fatal("esc must keep the window")
	}
	see(t, m, "unmounted")

	m, _ = send(press(start(), 'q'), ctrlC)
	if !m.quit || len(m.jobs) != 1 {
		t.Fatal("second ctrl+c closes at once and leaves the job to finish")
	}

	// Курсор ушёл на другую флешку — ошибка всё равно видна.
	m = press(newModel([]device{stick("/mnt/a"), disk("sdc", 2, part("sdc1", "vfat"))}), 'f', tea.KeyEnter, tea.KeyDown, 'q')
	m, _ = finished(m, "/dev/sdb1", errBusy, stick("/mnt/a"), disk("sdc", 2, part("sdc1", "vfat")))
	see(t, m, "busy · in use")
}

type noTerminal struct{}

func (noTerminal) Write([]byte) (int, error) { return 0, errors.New("gone") }

// Окна уже нет: начатое доведено до конца, итог — в терминал, а без терминала
// ошибка — уведомлением.
func TestFinish(t *testing.T) {
	w := &world{devs: []device{stick("/mnt/a")}}
	w.bus(t, true)
	devs, _ := loadDevices()
	m := press(newModel(devs), 'f', tea.KeyEnter)
	var out bytes.Buffer
	if !m.finish(&out) || !strings.Contains(out.String(), "sdb1 · unmounting… do not unplug yet") ||
		!strings.Contains(out.String(), "sdb1 · unmounted") {
		t.Fatal(out.String())
	}
	m.finish(&out) // второй раз действие не выполняется
	if w.log() != "unmount /dev/sdb1" {
		t.Fatal(w.log())
	}

	w.set(stick("/mnt/a"))
	w.fail = map[string]*dbus.Error{"unmount /dev/sdb1": &errBusy}
	var note []string
	defer func(f func(string, ...string) error) { notify.Run = f }(notify.Run)
	notify.Run = func(_ string, args ...string) error { note = args; return nil }
	devs, _ = loadDevices()
	if press(newModel(devs), 'f', tea.KeyEnter).finish(noTerminal{}) || !strings.Contains(strings.Join(note, " "), "sdb1 · busy") {
		t.Fatalf("note %q", note)
	}
}

// Отметка об ошибке уходит, когда причины больше нет.
func TestFailureGoes(t *testing.T) {
	fail := func() model {
		m := press(newModel([]device{stick("/mnt/a")}), 'f', tea.KeyEnter)
		m, _ = finished(m, "/dev/sdb1", errBusy, stick("/mnt/a"))
		if m.state(m.rows[0]) != theme.Busy {
			t.Fatal("no mark")
		}
		see(t, m, "busy · in use")
		return m
	}
	m, _ := send(fail(), devsMsg{devs: []device{stick()}}) // отмонтировали без нас
	if m.state(m.rows[0]) != theme.Inactive {
		t.Error("unmounted, but the mark stayed")
	}
	hide(t, m, "in use")
	m, _ = send(fail(), devsMsg{devs: []device{disk("sdb", 2, part("sdb1", "vfat", "/mnt/a"))}}) // другая флешка
	if m.state(m.rows[0]) != theme.Active {
		t.Error("another stick got the mark")
	}
	m, _ = send(fail(), usageMsg{}) // держит чужой процесс: его не видно
	if m.state(m.rows[0]) != theme.Busy {
		t.Error("the holder was never seen: the mark must stay")
	}
	m, _ = send(m, usageMsg{"/mnt/a": {"nvim"}})
	m, _ = send(m, usageMsg{})
	if m.state(m.rows[0]) != theme.Active {
		t.Error("released, but the mark stayed")
	}
}

// Запертое и пустое только извлекаются.
func TestLockedAndBlank(t *testing.T) {
	m := newModel([]device{disk("sdb", 1, part("sdb1", "crypto_LUKS")), disk("sdc", 2)})
	see(t, m, "locked", "no filesystem", "x eject")
	hide(t, m, "f mount")
	m = press(m, 'f')
	see(t, m, "can't mount · locked")
	hide(t, m, "mount?")
	see(t, press(m, 'x'), "eject?")

	// Открытое заперлось, а питание не отключилось: ошибка — у запертого.
	m = press(newModel([]device{disk("sdb", 1, with(part("sdb1", "crypto_LUKS"), crypt("luks-1")))}), 'x', tea.KeyEnter)
	closed := disk("sdb", 1, part("sdb1", "crypto_LUKS"))
	m, _ = send(m, devsMsg{devs: []device{closed}})
	see(t, m, "locked", "ejecting…")
	if m = press(m, 'x'); m.confirm.act != actNone {
		t.Fatal("asked again while ejecting")
	}
	m, _ = finished(m, "/dev/mapper/luks-1", errors.New("no power"), closed)
	see(t, m, "failed · no power")
	if m.state(m.rows[0]) != theme.Error {
		t.Fatal("no mark on the locked row")
	}
}

// Итог «ejected» не достаётся следующей флешке.
func TestEjectedStatus(t *testing.T) {
	m, _ := finished(press(newModel([]device{stick()}), 'x', tea.KeyEnter), "/dev/sdb1", nil)
	see(t, m, "nothing to mount", "ejected · safe to remove")
	m, _ = send(m, devsMsg{devs: []device{disk("sdb", 2, part("sdb1", "vfat"))}})
	hide(t, m, "safe to remove")
}

// lsblk не ответил: список старый, и об этом сказано.
func TestListError(t *testing.T) {
	m, _ := send(newModel([]device{stick()}), devsMsg{err: errors.New("lsblk: broken")})
	see(t, m, "sdb1", "list is old · lsblk: broken")
	m, _ = send(m, devsMsg{devs: []device{stick()}})
	hide(t, m, "broken")
}

// Любой размер: кадр не выше и не шире терминала, выбранная строка и вопрос
// видны всегда.
func TestSizes(t *testing.T) {
	var devs []device
	for i, n := range []string{"sdb", "sdc", "sdd", "sde", "sdf", "sdg"} {
		p := part(n+"1", "vfat")
		p.Label = ptr("a very long label of the stick")
		devs = append(devs, disk(n, i+1, p))
	}
	for h := 1; h <= 30; h++ {
		for w := 10; w <= 120; w += 5 {
			m, _ := send(newModel(devs), tea.WindowSizeMsg{Width: w, Height: h})
			m = press(m, tea.KeyDown, tea.KeyDown, tea.KeyDown, tea.KeyDown, tea.KeyDown, 'x')
			frame := m.View().Content
			if lipgloss.Height(frame) > h || lipgloss.Width(frame) > w {
				t.Fatalf("%dx%d: frame %dx%d", w, h, lipgloss.Width(frame), lipgloss.Height(frame))
			}
			see(t, m, "eject?")
			if w >= 30 {
				see(t, m, "› ○ sdg1")
			}
		}
	}
}

func TestHelp(t *testing.T) {
	m, _ := send(newModel([]device{stick()}), tea.WindowSizeMsg{Width: 20, Height: 20})
	m, _ = send(m, tea.KeyboardEnhancementsMsg{Flags: ansi.KittyReportEventTypes})
	see(t, m, "h help")
	m = press(m, 'h')
	see(t, m, "eject", "quit")
	hide(t, m, "sdb1")
	m, _ = send(m, tea.KeyReleaseMsg{Code: 'h'})
	see(t, m, "sdb1")
}
