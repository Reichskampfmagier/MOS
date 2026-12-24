package wifi

import (
	"errors"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/godbus/dbus/v5"

	"magicos/internal/theme"
	"magicos/internal/wg"
)

// longNames — снимок, где у известных сетей имена по n знаков.
func longNames(n int) snapshot {
	s := withKnown()
	for id, c := range map[string]string{"home": "h", "work": "w", "far": "f"} {
		k := s.Known["/net/connman/iwd/"+dbus.ObjectPath(id)]
		k.Name = strings.Repeat(c, n)
		s.Known[k.Path] = k
		if net, ok := s.Networks[dev+"/"+dbus.ObjectPath(id)]; ok {
			net.Name = k.Name
			s.Networks[net.Path] = net
		}
	}
	return s
}

// resized — та же модель в терминале w на h (window — в своём окне).
func resized(m model, w, h int, window bool) model {
	m.window = window
	mm, _ := m.Update(tea.WindowSizeMsg{Width: w, Height: h})
	return mm.(model)
}

// Вопрос виден всегда: Enter его подтверждает, поэтому пропасть за краем он
// не может — ни у длинного имени, ни в узком терминале. И видно, про что он.
func TestQuestionVisible(t *testing.T) {
	ww, wh := windowSize(t)
	for _, size := range []struct {
		w, h   int
		window bool
	}{{120, 40, false}, {80, 24, false}, {50, 24, false}, {ww, wh, true}} {
		for _, n := range []int{4, 15, 24, 32} {
			for k, want := range askText {
				m := resized(loaded(&fake{}, longNames(n)), size.w, size.h, size.window)
				m, _ = press(m, tea.KeyRight)
				m, _ = key(m, 'j')
				m, _ = key(m, rune(k[0]))
				text := screenText(m)
				if m.ask == "" || !strings.Contains(text, " "+want+" ") {
					t.Errorf("%dx%d, name of %d: no %q:\n%s", size.w, size.h, n, want, text)
				}
				if !strings.Contains(text, " hhh") {
					t.Errorf("%dx%d, name of %d: %q about what?\n%s", size.w, size.h, n, want, text)
				}
			}
		}
		for _, name := range []string{"us", "proton-us-223ab"} {
			f := &fake{vpns: []vpnConf{{name, "node-us-223.protonvpn.net:51820"}}, vpnState: map[string]string{name: "inactive"}}
			m := resized(vpnTab(t, f, name), size.w, size.h, size.window)
			m, _ = key(m, 'x')
			if text := screenText(m); !strings.Contains(text, " delete? ") || !strings.Contains(text, " "+name[:2]) {
				t.Errorf("%dx%d, %s: no delete?\n%s", size.w, size.h, name, text)
			}
		}
	}
}

// Причина ошибки не обрезается: длинное имя, адрес сервера и прочее уступают.
func TestErrorVisible(t *testing.T) {
	name := "proton-us-223ab" // самое длинное имя — 15 знаков
	f := &fake{vpns: []vpnConf{{name, "node-us-223.protonvpn.net:51820"}}, vpnState: map[string]string{name: "failed"}}
	m := resized(vpnTab(t, f, name), 80, 40, false)
	reason := "failed · journalctl -u wg-quick@" + name
	m.vpn.errs[name] = reason
	if text := screenText(m); !strings.Contains(text, "! "+reason) || !strings.Contains(text, " "+name) {
		t.Errorf("vpn error is cut:\n%s", text)
	}

	m = resized(loaded(&fake{}, longNames(24)), 80, 40, false)
	m.errs[dev+"/work"] = "open and secured networks share this name"
	if text := screenText(m); !strings.Contains(text, "! open and secured networks share this name") || !strings.Contains(text, " wwww") {
		t.Errorf("network error is cut:\n%s", text)
	}
	m, _ = press(m, tea.KeyRight)
	m.errs["/net/connman/iwd/work"] = "no access to iwd · join group network"
	if text := screenText(m); !strings.Contains(text, "! no access to iwd · join group network") {
		t.Errorf("known network error is cut:\n%s", text)
	}
}

// Самое длинное поле ввода: видно, где каретка, и что не так.
func TestCaretVisible(t *testing.T) {
	m := resized(loaded(&fake{}, around()), 80, 40, false)
	m.field = &field{kind: fPassword, path: dev + "/cafe", net: dev + "/cafe", text: []rune(strings.Repeat("x", passMax)), err: "8–63 characters"}
	if l := row(t, m, "cafe"); !strings.Contains(l, "•"+theme.GlyphCaret+"  ! 8–63 characters") || !strings.Contains(l, "password …•") {
		t.Errorf("password: %q", l)
	}
	m.field = &field{kind: fHiddenPass, name: strings.Repeat("n", ssidMax), text: []rune(strings.Repeat("x", passMax))}
	if text := screenText(m); !strings.Contains(text, "•"+theme.GlyphCaret) {
		t.Errorf("hidden password:\n%s", text)
	}
	m = resized(vpnTab(t, vpnFake(), "nl"), 80, 40, false)
	m.vpn.add = &vpnAdd{stage: addPath, path: []rune(strings.Repeat("long/", 30) + "end.conf"), err: "no such file"}
	if text := screenText(m); !strings.Contains(text, "end.conf"+theme.GlyphCaret+"  ! no such file") {
		t.Errorf("path:\n%s", text)
	}
}

// Строка — всегда ровно в заданную ширину.
func TestLineWidth(t *testing.T) {
	st := theme.New()
	segs := []seg{{t: " имя сети  "}, {t: strings.Repeat("•", 40), tail: true}, caretSeg(st, time.Time{}, time.Time{}), {t: "  日本語 адрес"}}
	segs = append(segs, askSegs(st, "delete?")...)
	segs = append(segs, errSeg(st, "очень длинная причина ошибки, которая не влезет"))
	for w := range 120 {
		if n := ansi.StringWidth(line(st, segs, w, false, nil)); n != w {
			t.Errorf("width %d, want %d", n, w)
		}
	}
}

// QR — на всё окно и целиком: в штатном окне влезает даже самое длинное имя
// с самым длинным паролем.
func TestQRFits(t *testing.T) {
	ww, wh := windowSize(t)
	for _, c := range []struct{ name, pass string }{
		{"work", "hunter22"}, {strings.Repeat("n", ssidMax), strings.Repeat("p", passMax)},
	} {
		for _, window := range []bool{true, false} {
			m := resized(knownTab(t, &fake{}, "work"), ww, wh, window)
			m.secret = &secretView{path: "/net/connman/iwd/work", kind: showQR, name: c.name, hidden: true, gen: 1}
			mm, _ := m.Update(secretMsg{gen: 1, pass: []byte(c.pass)})
			m = mm.(model)
			f := frame(m)
			if len(f) > wh {
				t.Fatalf("window %v: %d rows in a %d-row terminal", window, len(f), wh)
			}
			rows, first := 0, ""
			for _, l := range f {
				if ansi.StringWidth(l) > ww {
					t.Errorf("window %v: a line is wider than the window", window)
				}
				if strings.Contains(l, "▀▀▀▀") {
					rows++
					first = l
				}
			}
			if cols := strings.Count(first, "▀"); rows != (cols+1)/2 || rows < 15 {
				t.Errorf("window %v, %s: %d rows for a qr %d wide — it is cut:\n%s", window, c.name, rows, cols, screenText(m))
			}
			if text := screenText(m); !strings.Contains(text, "scan to join "+c.name) || !strings.Contains(text, "any key hide") {
				t.Errorf("window %v: no title or hint:\n%s", window, text)
			}
			if m, _ = key(m, 'j'); m.secret != nil || strings.Contains(screenText(m), "▀▀") {
				t.Error("any key must hide the qr")
			}
		}
	}
}

// Места мало — не обрезок, а чего не хватает; окно стало больше — QR.
func TestQRTooBig(t *testing.T) {
	m := resized(knownTab(t, &fake{}, "work"), 100, 15, false)
	m.secret = &secretView{path: "/net/connman/iwd/work", kind: showQR, name: "work", gen: 1}
	mm, _ := m.Update(secretMsg{gen: 1, pass: []byte("hunter22")})
	m = mm.(model)
	if text := screenText(m); strings.Contains(text, "▀▀") || !strings.Contains(text, "qr needs 16 rows · make the window taller") {
		t.Fatalf("15 rows:\n%s", text)
	}
	if text := screenText(resized(m, 20, 60, false)); strings.Contains(text, "▀▀") {
		t.Fatalf("20 columns:\n%s", text)
	}
	if text := screenText(resized(m, 100, 30, false)); !strings.Contains(text, "▀▀") {
		t.Fatalf("no qr in a bigger window:\n%s", text)
	}
}

// Причина сбоя VPN — без лишнего: иначе не влезает в строку.
func TestVPNFailedReason(t *testing.T) {
	f, w := newSystemd(t)
	f.breaks("start nl", "failed")
	err := w.vpnStart("nl", nil)
	if err == nil || err.Error() != "failed · journalctl -u wg-quick@nl" {
		t.Fatalf("%v", err)
	}
	if errors.Is(err, errCanceled) || !strings.HasPrefix(wg.Unit("nl"), "wg-quick@nl") {
		t.Fatal("wrong unit")
	}
}
