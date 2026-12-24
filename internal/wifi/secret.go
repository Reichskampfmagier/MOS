package wifi

import (
	"errors"
	"fmt"
	"image/color"
	"os/exec"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/godbus/dbus/v5"
	"rsc.io/qr"

	"magicos/internal/polkit"
	"magicos/internal/theme"
)

// Пароль и QR известной сети. Сохранённые пароли iwd лежат в /var/lib/iwd,
// их читает только root, поэтому их читает помощник wifi-pass, запущенный
// через pkexec по своему polkit-правилу: пароль системы спрашивается
// каждый раз (dist/polkit-1/actions/org.magicos.wifi.policy) — в поле под
// строкой, через нашего агента polkit (polkit.go). Пароль сети приходит
// через канал из вывода помощника, показывается под строкой и сам
// скрывается через RevealFor или по любой клавише; после этого затирается.

// helperPath — помощник (cmd/wifi-pass, ставится пакетом).
const helperPath = "/usr/lib/magicos/wifi-pass"

// RevealFor — сколько показывать пароль или QR.
const RevealFor = 30 * time.Second

// Коды выхода помощника (cmd/wifi-pass) и pkexec.
const (
	exitNotFound     = 2
	exitNoPassphrase = 3
	pkexecDismissed  = 126 // окно пароля закрыли
	pkexecDenied     = 127 // не разрешено или пароль неверный
)

var (
	errNoHelper     = errors.New("helper is not installed")
	errNoPassphrase = errors.New("no original password stored — only a derived key")
)

// revealKind — что показываем.
type revealKind int

const (
	showPassword revealKind = iota
	showQR
)

// secretView — показанный под строкой пароль или QR.
type secretView struct {
	path   dbus.ObjectPath
	kind   revealKind
	name   string
	hidden bool       // скрытая сеть — для QR
	open   bool       // открытая сеть: пароля нет
	pass   []byte     // пароль; затирается, когда скрываем
	qr     []string   // QR (в нём тоже пароль) под размер окна (fit)
	big    string     // QR не влезает в окно — что нужно; "" — влез
	err    string     // не вышло — почему
	auth   *authField // ждём пароль системы (polkit); nil — не ждём
	gen    int        // номер показа: таймер скрытия старого показа не трогает новый
}

// wipe затирает пароль и QR с ним.
func (v *secretView) wipe() {
	for i := range v.pass {
		v.pass[i] = 0
	}
	v.pass, v.qr = nil, nil
}

// fit — пароль пришёл или окно сменило размер: QR строится под место в w на
// h знаков (0 — неизвестно, хватит).
func (v *secretView) fit(st theme.Styles, w, h int) {
	if v.kind != showQR || v.err != "" || v.pass == nil && !v.open {
		return
	}
	var err error
	if v.qr, v.big, err = fitQR(st, wifiQR(v.name, v.pass, v.open, v.hidden), w, h); err != nil {
		v.err = "qr: " + err.Error()
	}
}

// secretMsg — помощник закончил.
type secretMsg struct {
	gen  int
	pass []byte
	err  error
}

// hideMsg — пора скрыть показ gen.
type hideMsg struct{ gen int }

// helperErr — коротко, почему не вышло.
func helperErr(err error) error {
	var ee *exec.ExitError
	if err == nil || !errors.As(err, &ee) {
		return err
	}
	switch ee.ExitCode() {
	case pkexecDismissed:
		return errors.New("canceled")
	case pkexecDenied:
		return errors.New("not allowed")
	case exitNotFound:
		return errors.New("no saved password")
	case exitNoPassphrase:
		return errNoPassphrase
	}
	return fmt.Errorf("helper failed (exit %d)", ee.ExitCode())
}

// wifiQR — текст QR для подключения: WIFI:T:WPA;S:<имя>;P:<пароль>;;
// Знаки \ ; , : " экранируются обратной косой.
func wifiQR(name string, pass []byte, open, hidden bool) string {
	esc := strings.NewReplacer(`\`, `\\`, `;`, `\;`, `,`, `\,`, `:`, `\:`, `"`, `\"`)
	var b strings.Builder
	if open {
		b.WriteString("WIFI:T:nopass;S:" + esc.Replace(name) + ";")
	} else {
		b.WriteString("WIFI:T:WPA;S:" + esc.Replace(name) + ";P:" + esc.Replace(string(pass)) + ";")
	}
	if hidden {
		b.WriteString("H:true;")
	}
	b.WriteString(";")
	return b.String()
}

// qrTries — как рисовать QR, от лучшего к самому маленькому: запас на
// ошибки (M — больше, L — меньше) и светлое поле вокруг в модулях, по
// которому сканеры находят код. На экране, где нет ни грязи, ни сгибов,
// запас важен меньше поля.
var qrTries = []struct {
	level qr.Level
	quiet int
}{{qr.M, 2}, {qr.L, 2}, {qr.L, 1}}

// qrRows — строк окна, занятых не QR: заголовок и подсказка.
const qrRows = 2

// fitQR — QR с текстом text, который влезает в w на h знаков (0 — не
// ограничено). Не влезает и самый маленький — big говорит, что нужно:
// обрезанный QR не прочесть.
func fitQR(st theme.Styles, text string, w, h int) (lines []string, big string, err error) {
	for _, t := range qrTries {
		code, err := qr.Encode(text, t.level)
		if err != nil {
			return nil, "", err
		}
		cols := code.Size + 2*t.quiet
		rows := (cols + 1) / 2
		switch {
		case h > 0 && rows > h:
			big = "qr needs " + strconv.Itoa(rows+qrRows) + " rows · make the window taller"
		case w > 0 && cols > w:
			big = "qr needs " + strconv.Itoa(cols) + " columns · make the window wider"
		default:
			return qrLines(st, code, t.quiet), "", nil
		}
	}
	return nil, big, nil
}

// qrLines — QR полублоками: знак — два модуля один над другим (▀: верх —
// цветом знака, низ — цветом фона). Тёмные модули на светлом поле, как
// ждут сканеры: поле — яркий серый, модули — цвет фона.
func qrLines(st theme.Styles, code *qr.Code, quiet int) []string {
	light, dark := st.Gray[3], st.Bg
	n := code.Size + 2*quiet
	black := func(x, y int) bool { return code.Black(x-quiet, y-quiet) }
	col := func(b bool) color.Color {
		if b {
			return dark
		}
		return light
	}
	var out []string
	for y := 0; y < n; y += 2 {
		var b strings.Builder
		for x := 0; x < n; x++ {
			top, bottom := black(x, y), y+1 < n && black(x, y+1)
			if y+1 >= n {
				bottom = false // нижняя половина последней строки — поле
			}
			b.WriteString(lipgloss.NewStyle().Foreground(col(top)).Background(col(bottom)).Render("▀"))
		}
		out = append(out, b.String())
	}
	return out
}

// authField — поле пароля системы под строкой сети: его просит polkit,
// чтобы показать пароль сети.
type authField struct {
	req      authRequest
	what     string // что подтверждает: «show password», «delete us»
	text     []rune
	picked   time.Time
	checking bool   // пароль отправили — ждём ответ
	err      string // прошлая попытка не удалась
}

// wipe затирает введённое.
func (a *authField) wipe() {
	clear(a.text[:cap(a.text)])
	a.text = a.text[:0]
}

// of — поле a — для запроса req; нет поля — нет.
func (a *authField) of(req authRequest) bool { return a != nil && a.req.Done == req.Done }

// watch ждёт конца запроса: поле на экране живёт столько же. Без этого поле
// отменённого запроса висело бы, а введённый в него пароль никто не ждал бы.
func (a *authField) watch() tea.Cmd {
	req := a.req
	return func() tea.Msg { <-req.Done; return authGoneMsg{req} }
}

// refuse — пароля не будет: polkit ответит отказом.
func (a *authField) refuse() {
	a.wipe()
	go a.req.Cancel()
}

// key — клавиша в поле; paste — вставка из буфера обмена.
func (a *authField) key(msg tea.KeyPressMsg) {
	if text, ok, err := editText(msg, a.text, checkSysPass); ok {
		a.text = text
		a.say(err)
	}
}

func (a *authField) paste(s string) {
	if a.checking {
		return
	}
	var err error
	a.text, err = pasteText(s, a.text, checkSysPass)
	a.say(err)
}

func (a *authField) say(err error) {
	a.err = ""
	if err != nil {
		a.err = firstLine(err.Error())
	}
}

// submit отправляет пароль на проверку. Копия для polkit — одна, и её
// затирает агент.
func (a *authField) submit() tea.Cmd {
	if len(a.text) == 0 {
		return nil
	}
	pass := make([]byte, 0, len(a.text)*utf8.UTFMax)
	for _, r := range a.text {
		pass = utf8.AppendRune(pass, r)
	}
	a.wipe()
	a.checking, a.err = true, ""
	req := a.req
	return func() tea.Msg { return authResultMsg{req, req.Answer(pass)} }
}

// result — итог проверки пароля. Запрос отменили — поле уберёт authGoneMsg.
func (a *authField) result(err error) {
	a.checking, a.picked = false, time.Now()
	if !errors.Is(err, polkit.ErrCanceled) {
		a.say(err)
	}
}

// authLine — поле пароля системы под строкой шириной w.
func authLine(st theme.Styles, a *authField, w int, now time.Time) string {
	what := a.what
	if what != "" {
		what += " · "
	}
	segs := []seg{{t: "     "}, {t: what + "password for " + a.req.User + "  ", c: st.Gray[1]},
		{t: strings.Repeat("•", len(a.text)), c: st.Gray[3], tail: true}, caretSeg(st, now, a.picked)}
	switch {
	case a.checking:
		segs = append(segs, seg{t: "  checking…", c: st.Gray[1], keep: true})
	case a.err != "":
		segs = append(segs, errSeg(st, a.err))
	}
	return line(st, segs, w, false, nil)
}

// secretLines — строки показа под строкой сети шириной w. QR, который
// влез, — не здесь: ему отдано всё окно (qrScreen).
func secretLines(st theme.Styles, v *secretView, w int, now time.Time) []string {
	text := func(segs ...seg) []string {
		return []string{line(st, append([]seg{{t: "     "}}, segs...), w, false, nil)}
	}
	switch {
	case v == nil:
		return nil
	case v.auth != nil:
		return []string{authLine(st, v.auth, w, now)}
	case v.err == errNoPassphrase.Error():
		return text(seg{t: v.err, c: st.Gray[1]}) // не ошибка — так хранит iwd
	case v.err != "":
		return text(seg{t: theme.GlyphError + " " + v.err, c: st.Color(theme.Error)})
	case v.pass == nil && !v.open:
		return text(seg{t: "authenticating…", c: st.Gray[1]})
	case v.kind == showPassword:
		return text(seg{t: "password  ", c: st.Gray[1]}, seg{t: string(v.pass), c: st.Gray[3]},
			seg{t: "   any key hides", c: st.Gray[0]})
	case v.big != "":
		return text(seg{t: v.big, c: st.Gray[1]})
	}
	return nil
}

// qrScreen — QR на всё окно: сверху — к какой сети он подключит, снизу —
// подсказка, а всё между ними — код. Рядом со списком в 24 строках окна он
// не помещается, а обрезанный не прочесть.
func qrScreen(st theme.Styles, v *secretView, sc screen) string {
	title := "scan to join " + theme.Safe(v.name)
	hints := hintLine(st, sc.hints)
	if sc.window {
		w, h := max(sc.width, WindowMargin), max(sc.height-qrRows, 0)
		left := strings.Repeat(" ", max((w-2-lipgloss.Width(v.qr[0]))/2, 0))
		rows := make([]string, max((h-len(v.qr))/2, 0), h)
		for _, l := range v.qr {
			rows = append(rows, left+l)
		}
		for len(rows) < h {
			rows = append(rows, "")
		}
		return st.Panel(w, windowTop(st, title, w-2), rows[:min(len(rows), h)], st.FrameLabel(w-2, " "+hints+" "))
	}
	label := lipgloss.NewStyle().Foreground(st.Gray[1])
	in := strings.Repeat(" ", labelIn)
	out := []string{in + lipgloss.NewStyle().Foreground(st.Gray[3]).Render("wifi") + label.Render(" · "+title)}
	for _, l := range v.qr {
		out = append(out, in+l)
	}
	out = append(out, in+hints)
	if sc.width > 0 {
		for i := range out {
			out[i] = ansi.Truncate(out[i], sc.width, "…")
		}
	}
	return strings.Join(out, "\n") + theme.GapIn(sc.height, len(out))
}
