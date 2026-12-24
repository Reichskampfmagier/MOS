package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Килл-свич (dist/vpn/vpn-killswitch) — с заглушками iptables, ip6tables, ip
// и wg: они записывают вызовы и падают на вызове, где есть FAIL_ON.
// Удаление правил (-D и rule del) у заглушки всегда не удаётся — правил нет.
func killswitch(t *testing.T, failOn, mark string, args ...string) (calls []string, code int) {
	t.Helper()
	bin, log := t.TempDir(), filepath.Join(t.TempDir(), "log")
	stub := `#!/bin/sh
echo "${0##*/} $*" >> "$LOG"
case " $* " in *" -D "* | *" rule del "*) exit 1 ;; esac
[ -n "$FAIL_ON" ] && case "${0##*/} $*" in *"$FAIL_ON"*) exit 1 ;; esac
exit 0
`
	for _, n := range []string{"iptables", "ip6tables", "ip"} {
		os.WriteFile(filepath.Join(bin, n), []byte(stub), 0o755)
	}
	os.WriteFile(filepath.Join(bin, "wg"), []byte("#!/bin/sh\necho "+mark+"\n"), 0o755)
	script, _ := filepath.Abs("../../dist/vpn/vpn-killswitch")
	cmd := exec.Command("/bin/sh", append([]string{script}, args...)...)
	cmd.Env = []string{"PATH=" + bin + ":/usr/bin:/bin", "LOG=" + log, "FAIL_ON=" + failOn}
	err := cmd.Run()
	if ee, ok := err.(*exec.ExitError); ok {
		code = ee.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(log)
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if l != "" {
			calls = append(calls, l)
		}
	}
	return calls, code
}

func has(calls []string, want string) bool {
	for _, c := range calls {
		if c == want {
			return true
		}
	}
	return false
}

func TestKillSwitchUp(t *testing.T) {
	calls, code := killswitch(t, "", "0xca6c", "up", "nl-124")
	if code != 0 {
		t.Fatalf("exit %d:\n%s", code, strings.Join(calls, "\n"))
	}
	for _, want := range []string{
		"iptables -w -A MAGICOS-O-nl-124 -o nl-124 -j RETURN",
		"iptables -w -A MAGICOS-O-nl-124 -m mark --mark 0xca6c -j RETURN",
		"iptables -w -A MAGICOS-O-nl-124 -o virbr+ -j RETURN",
		"iptables -w -A MAGICOS-O-nl-124 -j REJECT",
		"iptables -w -I OUTPUT 1 -j MAGICOS-O-nl-124",
		"ip6tables -w -A MAGICOS-O-nl-124 -j REJECT",
		"ip6tables -w -I OUTPUT 1 -j MAGICOS-O-nl-124",
		"iptables -w -A MAGICOS-F-nl-124 -i virbr+ ! -o virbr+ -j REJECT",
		"iptables -w -A MAGICOS-F-nl-124 -i nl-124 -m conntrack --ctstate RELATED,ESTABLISHED -j ACCEPT",
		"iptables -w -t nat -A MAGICOS-N-nl-124 -o nl-124 -j MASQUERADE",
		"ip -4 rule add not fwmark 0xca6c table main suppress_prefixlength 1",
		"ip -6 rule add not fwmark 0xca6c table main suppress_prefixlength 1",
	} {
		if !has(calls, want) {
			t.Errorf("no %q", want)
		}
	}
	// REJECT — последним в цепочке: всё разрешённое — до него.
	last := map[string]int{}
	for i, c := range calls {
		if strings.HasPrefix(c, "iptables -w -A MAGICOS-O-") {
			last[c] = i
		}
	}
	rej := last["iptables -w -A MAGICOS-O-nl-124 -j REJECT"]
	for c, i := range last {
		if i > rej {
			t.Errorf("after REJECT: %q", c)
		}
	}
}

// Не удалось поставить защиту — убрать всё и выйти с ошибкой: wg-quick
// тогда туннель не поднимет.
func TestKillSwitchFailsClosed(t *testing.T) {
	calls, code := killswitch(t, "ip6tables -w -t mangle -N", "0xca6c", "up", "wg0")
	if code != 1 {
		t.Fatalf("exit %d", code)
	}
	if !has(calls[len(calls)-1:], "ip6tables -w -t mangle -X MAGICOS-M-wg0") {
		t.Errorf("no cleanup after failure:\n%s", strings.Join(calls, "\n"))
	}
	// Правило маршрутов не добавилось — тоже отказ, и тоже всё убрать.
	calls, code = killswitch(t, "ip -6 rule add", "0xca6c", "up", "wg0")
	if code != 1 || !has(calls[len(calls)-1:], "ip6tables -w -t mangle -X MAGICOS-M-wg0") {
		t.Errorf("ip rule failed: exit %d:\n%s", code, strings.Join(calls, "\n"))
	}
	// Без метки wg-quick (не весь трафик в туннель) — не включаемся.
	if _, code := killswitch(t, "", "off", "up", "wg0"); code != 1 {
		t.Errorf("no fwmark: exit %d", code)
	}
}

// verdict — что цепочки OUTPUT из вызовов iptables calls (в порядке
// вставки) решат про пакет в интерфейс oif с меткой mark. Условия, которых
// здесь нет (DHCP, свой адрес), считаются несовпавшими: проверяем обычный
// трафик в интернет.
func verdict(calls []string, oif, mark string) string {
	rules := map[string][][]string{}
	var output []string
	for _, c := range calls {
		f := strings.Fields(c)
		if f[0] != "iptables" || f[2] == "-t" {
			continue
		}
		switch f[2] {
		case "-A":
			rules[f[3]] = append(rules[f[3]], f[4:])
		case "-I":
			if f[3] == "OUTPUT" {
				output = append([]string{f[len(f)-1]}, output...) // -I OUTPUT 1 — первой
			}
		}
	}
	for _, chain := range output {
	chain:
		for _, r := range rules[chain] {
			target, match := r[len(r)-1], true
			for i := 0; i < len(r)-2; i++ {
				switch r[i] {
				case "-o":
					match = match && r[i+1] == oif
				case "--mark":
					match = match && r[i+1] == mark
				case "--dst-type", "-p":
					match = false
				}
			}
			switch {
			case !match:
			case target == "REJECT":
				return "reject"
			case target == "RETURN":
				break chain
			}
		}
	}
	return "pass"
}

// Смена подключения: сначала поднимается новый туннель, потом опускается
// прежний. Ни до, ни во время, ни после наружу мимо туннеля не выходит
// ничего, а пока подняты оба — не выходит вообще ничего.
func TestSwitchDoesNotLeak(t *testing.T) {
	old, _ := killswitch(t, "", "0xca6c", "up", "old")
	new, _ := killswitch(t, "", "0xca6d", "up", "new")
	for _, c := range []struct {
		when      string
		calls     []string
		oif, mark string
		want      string
	}{
		{"old only: through the tunnel", old, "old", "", "pass"},
		{"old only: the tunnel itself", old, "wlan0", "0xca6c", "pass"},
		{"old only: past the tunnel", old, "wlan0", "", "reject"},
		{"both: past the tunnel", append(old, new...), "wlan0", "", "reject"},
		{"both: through old", append(old, new...), "old", "", "reject"},
		{"both: through new", append(old, new...), "new", "", "reject"},
		{"both: old itself", append(old, new...), "wlan0", "0xca6c", "reject"},
		{"both: new itself", append(old, new...), "wlan0", "0xca6d", "reject"},
		{"new only: through the tunnel", new, "new", "", "pass"},
		{"new only: the tunnel itself", new, "wlan0", "0xca6d", "pass"},
		{"new only: past the tunnel", new, "wlan0", "", "reject"},
	} {
		if got := verdict(c.calls, c.oif, c.mark); got != c.want {
			t.Errorf("%s: %s, want %s", c.when, got, c.want)
		}
	}
}

// Правила маршрутов при смене подключения — настоящие, в отдельной сети
// (unshare): подняты два туннеля, прежний опускается так, как это делает
// wg-quick, — у нового его правило остаётся и стоит раньше туннеля. Нет
// прав на отдельную сеть — тест пропускается.
func TestSwitchKeepsLocalRoutes(t *testing.T) {
	script, _ := filepath.Abs("../../dist/vpn/vpn-killswitch")
	bin := t.TempDir()
	for _, n := range []string{"iptables", "ip6tables"} {
		os.WriteFile(filepath.Join(bin, n), []byte("#!/bin/sh\ncase \" $* \" in *\" -D \"*) exit 1 ;; esac\n"), 0o755)
	}
	os.WriteFile(filepath.Join(bin, "wg"), []byte("#!/bin/sh\ncase $2 in old) echo 0xca6c ;; new) echo 0xca6d ;; esac\n"), 0o755)
	sh := `set -e
up() { # как add_default в wg-quick
	for v in -4 -6; do
		ip $v rule add not fwmark $2 table $2
		ip $v rule add table main suppress_prefixlength 0
	done
	"$KS" up $1
}
down() { # как cmd_down и del_if в wg-quick
	"$KS" down $1
	for v in -4 -6; do
		while [[ $(ip $v rule show) == *"lookup $2"* ]]; do ip $v rule delete table $2; done
		while [[ $(ip $v rule show) == *"from all lookup main suppress_prefixlength 0"* ]]; do
			ip $v rule delete table main suppress_prefixlength 0
		done
	done
}
up old 51820
up new 51821
down old 51820
ip -4 rule show; echo --; ip -6 rule show; echo --
down new 51821
ip -4 rule show; echo --; ip -6 rule show
`
	probe := exec.Command("unshare", "-rn", "ip", "rule", "show")
	if err := probe.Run(); err != nil {
		t.Skip("no separate network namespace: ", err)
	}
	cmd := exec.Command("unshare", "-rn", "/bin/bash", "-c", sh)
	cmd.Env = []string{"PATH=" + bin + ":/usr/bin:/bin", "KS=" + script}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	parts := strings.Split(string(out), "--\n")
	if len(parts) != 4 {
		t.Fatalf("output:\n%s", out)
	}
	for i, p := range parts[:2] {
		local := strings.Index(p, "not from all fwmark 0xca6d lookup main suppress_prefixlength 1")
		tunnel := strings.Index(p, "not from all fwmark 0xca6d lookup 51821")
		if local < 0 || tunnel < 0 || local > tunnel || strings.Contains(p, "0xca6c") {
			t.Errorf("after the switch (%d):\n%s", i, p)
		}
	}
	for i, p := range parts[2:] {
		if strings.Contains(p, "fwmark") {
			t.Errorf("rules left after vpn is off (%d):\n%s", i, p)
		}
	}
}

// down не падает никогда — иначе wg-quick не опустит туннель.
func TestKillSwitchDown(t *testing.T) {
	calls, code := killswitch(t, "-X", "", "down", "wg0")
	if code != 0 || !has(calls, "iptables -w -t filter -D OUTPUT -j MAGICOS-O-wg0") {
		t.Fatalf("exit %d:\n%s", code, strings.Join(calls, "\n"))
	}
	for _, bad := range [][]string{{"up", "a;b"}, {"up", "a b"}, {"up", ""}, {"up", "abcdefghijklmnop"}, {"sideways", "wg0"}} {
		if calls, code := killswitch(t, "", "0x1", bad...); code != 2 || len(calls) != 0 {
			t.Errorf("%q: exit %d, calls %v", bad, code, calls)
		}
	}
}
