package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"magicos/internal/safefile"
)

// Замки safefile — в своей папке, а не в настоящей папке сеанса.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "aliastool")
	if err != nil {
		panic(err)
	}
	os.Setenv("XDG_RUNTIME_DIR", dir)
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func fileOf(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func parse(text string) []entry { return parseAliases(splitLines([]byte(text))) }

// TestParseAliases — кавычки снимаются, чужие строки игнорируются;
// имена парсятся мягко (любое без пробела и '='), порядок — по файлу.
func TestParseAliases(t *testing.T) {
	got := parse("alias ls='ls --color=auto'\nalias qwen4=\"$HOME/bin/q.sh\"\nalias bare=htop\n  alias ind='x'\n# comment\nalias foo-bar='y'\nalias empty=\n")
	want := []entry{
		{name: "ls", value: "ls --color=auto", line: 1},
		{name: "qwen4", value: "$HOME/bin/q.sh", line: 2},
		{name: "bare", value: "htop", line: 3},
		{name: "ind", value: "x", line: 4},
		{name: "foo-bar", value: "y", line: 6},
		{name: "empty", value: "", line: 7},
	}
	if len(got) != len(want) {
		t.Fatalf("parseAliases: got %d entries %+v, want %d", len(got), got, len(want))
	}
	for i := range want {
		got[i].raw = ""
		if got[i] != want[i] {
			t.Errorf("entry %d: got %+v, want %+v", i, got[i], want[i])
		}
	}
}

// TestShellWord — значение по правилам оболочки. Каждая простая запись
// сверяется с настоящим bash: что он понял, то и мы. Непростые — ok = false.
func TestShellWord(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("no bash")
	}
	for raw, want := range map[string]string{
		`'echo hi'`:               "echo hi",
		`"echo \"hi\""`:           `echo "hi"`,
		`"echo \$USER \\ \d"`:     `echo $USER \ \d`,
		`echo\ hi`:                "echo hi",
		`'it'"'"'s'`:              "it's",
		`'it'\''s'`:               "it's",
		`a"b c"'d e'\"`:           `ab cd e"`,
		`a#b`:                     "a#b",
		`"a;b|c&d<e>(f) * ? # ~"`: "a;b|c&d<e>(f) * ? # ~",
		`'x'   `:                  "x",
		``:                        "",
		`"привет 'мир'"`:          "привет 'мир'",
	} {
		got, ok := shellWord(raw)
		if !ok || got != want {
			t.Errorf("%s: got %q %v, want %q", raw, got, ok, want)
		}
		// Свой опыт: чужих файлов оболочка не читает, строка — из этого теста.
		cmd := exec.Command(bash, "--norc", "--noprofile", "-c", "alias x="+raw+"\nprintf %s \"${BASH_ALIASES[x]}\"")
		cmd.Env = []string{"LC_ALL=C.UTF-8"}
		if out, err := cmd.Output(); err != nil || string(out) != want {
			t.Errorf("%s: bash %q %v, want %q", raw, out, err, want)
		}
	}
	for _, raw := range []string{
		`'echo hi' # note`, `'echo 1' y='echo 2'`, `'a'; echo b`, `'a' && b`, `'a';`, `'a'&`,
		`$'echo a\tb'`, `$"a"`, `"$(date)"`, "`date`", "\"`date`\"", `"cd $dir"`, `$dir`, `"${dir}"`, `"$HOMEDIR"`,
		`'one`, `"one`, `one\`, `echo hi`, `x*`, `{a,b}`, `~/bin`, `=ls`,
		`"echo '$HOME'"`, "'a'\r", "'a\tb'", "'\xff'",
	} {
		if got, ok := shellWord(raw); ok {
			t.Errorf("%s: must not be simple, got %q", raw, got)
		}
	}
	for _, raw := range []string{`"$HOME/bin/q.sh"`, `$HOME/bin/q.sh`, `"${HOME}/bin/q.sh"`} {
		if _, ok := shellWord(raw); !ok {
			t.Errorf("%s: must be simple", raw)
		}
	}
}

// TestLocked — непростые строки видны, но не меняются: ни set, ни remove
// файл не трогают.
func TestLocked(t *testing.T) {
	for _, text := range []string{
		"alias x='echo hi' # note\n",
		"alias x='echo 1' y='echo 2'\n",
		"alias x=$'echo a\\tb'\n",
		"alias x='one\ntwo'\n",
		"alias x=one\\\ntwo\n",
		"echo 'text\nalias x='y\n",
		"text='\nalias x=1\n'\n",
		"cat <<EOF\ndon't\nalias x='y'\nEOF\n",
		"foo \\\nalias x='y'\n",
		"alias a;x='y'\n",
	} {
		path := filepath.Join(t.TempDir(), ".bashrc")
		writeTestFile(t, path, text)
		s, err := loadStore(path)
		if err != nil {
			t.Fatal(err)
		}
		ents := s.entries()
		if len(ents) != 1 || !ents[0].locked || ents[0].value == "" {
			t.Errorf("%q: %+v", text, ents)
			continue
		}
		if err := s.set(ents[0], "new"); !errors.Is(err, ErrLocked) {
			t.Errorf("%q: set %v", text, err)
		}
		if err := s.remove(ents[0]); !errors.Is(err, ErrLocked) {
			t.Errorf("%q: remove %v", text, err)
		}
		if got := fileOf(t, path); got != text {
			t.Errorf("%q → %q", text, got)
		}
	}
}

// TestInnerLines — после чужих кавычек, here-документа, комментария с
// апострофом и сдвига в арифметике простые алиасы остаются простыми.
func TestInnerLines(t *testing.T) {
	for _, before := range []string{
		"# don't", "echo it\\'s", "echo \"it's\"", "echo 'a\nb'", "x=$'it\\'s'",
		"cat <<EOF\ndon't\nEOF", "cat <<-'E F'\n\tdon't\n\tE F", "echo $((1<<2))", "read x <<<\"it's\"", "n=${#x} # don't",
	} {
		ents := parse(before + "\nalias x='y'\n")
		if len(ents) != 1 || ents[0].locked || ents[0].value != "y" {
			t.Errorf("%q: %+v", before, ents)
		}
	}
}

// TestQuoteRoundTrip — значение переживает запись и чтение: повторные
// правки не накапливают escape-последовательности.
func TestQuoteRoundTrip(t *testing.T) {
	for _, v := range []string{"echo hi", "echo 'a b'", `echo "x"`, "$HOME/bin/q.sh", "a'b'c", "", "a b  c", `a\b $(date) !`} {
		got := parse("alias x=" + quoteValue(v) + "\n")
		if len(got) != 1 || got[0].value != v || got[0].locked {
			t.Errorf("parse(quote(%q)): %+v", v, got)
		}
	}
}

// TestValidName — имя алиаса: идентификатор шелла.
func TestValidName(t *testing.T) {
	for _, ok := range []string{"qwen4", "_x", "foo_bar", "a1", "A"} {
		if !validName(ok) {
			t.Errorf("validName(%q) = false", ok)
		}
	}
	for _, bad := range []string{"", "foo-bar", "1abc", "foo bar", "foo=x", "фук", "a.b", "if", "fi", "done", "function", "alias"} {
		if validName(bad) {
			t.Errorf("validName(%q) = true", bad)
		}
	}
}

// TestStorePath — путь к rc-файлу по $SHELL: bash → .bashrc, zsh → .zshrc,
// прочее и пустое — ошибка.
func TestStorePath(t *testing.T) {
	t.Setenv("HOME", "/home/x")
	t.Setenv("ZDOTDIR", "")
	for _, tc := range []struct{ shell, want string }{
		{"/bin/bash", "/home/x/.bashrc"},
		{"bash", "/home/x/.bashrc"},
		{"/bin/zsh", "/home/x/.zshrc"},
	} {
		t.Setenv("SHELL", tc.shell)
		p, err := storePath()
		if err != nil || p != tc.want {
			t.Errorf("SHELL=%q: path %q err %v, want %q", tc.shell, p, err, tc.want)
		}
	}
	t.Setenv("ZDOTDIR", "/home/x/.config/zsh") // zsh читает .zshrc оттуда, bash — нет
	for shell, want := range map[string]string{"zsh": "/home/x/.config/zsh/.zshrc", "bash": "/home/x/.bashrc"} {
		t.Setenv("SHELL", shell)
		if p, err := storePath(); err != nil || p != want {
			t.Errorf("ZDOTDIR, %s: path %q err %v", shell, p, err)
		}
	}
	for _, shell := range []string{"/bin/fish", "", "/usr/bin/sh"} {
		t.Setenv("SHELL", shell)
		if _, err := storePath(); err == nil {
			t.Errorf("SHELL=%q: must be an error", shell)
		}
	}
}

// TestLoadStoreMissing — нет файла: пустое хранилище, без ошибки.
func TestLoadStoreMissing(t *testing.T) {
	s, err := loadStore(filepath.Join(t.TempDir(), "nope"))
	if err != nil {
		t.Fatal(err)
	}
	if len(s.entries()) != 0 {
		t.Fatalf("entries: %+v", s.entries())
	}
}

// TestAddCreatesBlock — чужие строки сохраняются байт-в-байт, блок
// дописывается в конец файла.
func TestAddCreatesBlock(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".bashrc")
	writeTestFile(t, path, "alias ls='ls --color=auto'\n")
	s, err := loadStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.add("qwen4", "$HOME/bin/q.sh"); err != nil {
		t.Fatal(err)
	}
	want := "alias ls='ls --color=auto'\n# magicos alias: start\nalias qwen4='$HOME/bin/q.sh'\n# magicos alias: end\n"
	if got := fileOf(t, path); got != want {
		t.Fatalf("file:\n%q\nwant:\n%q", got, want)
	}
}

// TestAddDuplicate — дубль имени отклоняется, файл не меняется.
func TestAddDuplicate(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".bashrc")
	writeTestFile(t, path, "alias foo='1'\n")
	s, err := loadStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.add("foo", "2"); !errors.Is(err, ErrExists) {
		t.Fatalf("add duplicate: err = %v", err)
	}
	if got, want := fileOf(t, path), "alias foo='1'\n"; got != want {
		t.Fatalf("file:\n%q\nwant:\n%q", got, want)
	}
}

// TestSetInPlace — set меняет ровно ту строку, на которую указывает выбор.
func TestSetInPlace(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".bashrc")
	writeTestFile(t, path, "alias a='1'\nalias b='2'\nalias c='3'\n")
	s, err := loadStore(path)
	if err != nil {
		t.Fatal(err)
	}
	ents := s.entries()
	if err := s.set(ents[1], "new value"); err != nil {
		t.Fatal(err)
	}
	want := "alias a='1'\nalias b='new value'\nalias c='3'\n"
	if got := fileOf(t, path); got != want {
		t.Fatalf("file:\n%q\nwant:\n%q", got, want)
	}
}

// TestBlockInMiddle — блок в середине файла: set и remove правят на месте,
// блок не переезжает.
func TestBlockInMiddle(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".bashrc")
	writeTestFile(t, path, "alias first='1'\n# magicos alias: start\nalias in1='1'\nalias in2='2'\n# magicos alias: end\nalias last='3'\n")
	s, err := loadStore(path)
	if err != nil {
		t.Fatal(err)
	}
	ents := s.entries()
	if len(ents) != 4 {
		t.Fatalf("entries: %+v", ents)
	}
	if err := s.set(ents[1], "changed"); err != nil { // первая строка блока
		t.Fatal(err)
	}
	want := "alias first='1'\n# magicos alias: start\nalias in1='changed'\nalias in2='2'\n# magicos alias: end\nalias last='3'\n"
	if got := fileOf(t, path); got != want {
		t.Fatalf("file:\n%q\nwant:\n%q", got, want)
	}
}

// TestRemoveLastKillsBlock — удаление последнего алиаса блока убирает
// и маркеры: файл возвращается к прежнему виду.
func TestRemoveLastKillsBlock(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".bashrc")
	writeTestFile(t, path, "alias first='1'\n# magicos alias: start\nalias only='x'\n# magicos alias: end\nalias last='3'\n")
	s, err := loadStore(path)
	if err != nil {
		t.Fatal(err)
	}
	ents := s.entries()
	if err := s.remove(ents[1]); err != nil { // единственный алиас блока
		t.Fatal(err)
	}
	want := "alias first='1'\nalias last='3'\n" // блок ушёл вместе с маркерами
	if got := fileOf(t, path); got != want {
		t.Fatalf("file:\n%q\nwant:\n%q", got, want)
	}
}

// TestStaleLineSafe — в файле уже нет той строки, что на экране: remove и set
// не трогают чужую строку на её месте.
func TestStaleLineSafe(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".bashrc")
	writeTestFile(t, path, "alias a='1'\nalias b='2'\nalias c='3'\nalias c='3'\n")
	s, err := loadStore(path)
	if err != nil {
		t.Fatal(err)
	}
	ents := s.entries()
	stale := ents[0] // a, строка 1
	if err := s.remove(stale); err != nil {
		t.Fatal(err)
	}
	if err := s.remove(stale); !errors.Is(err, ErrChanged) {
		t.Fatalf("second remove: %v", err)
	}
	if err := s.set(stale, "x"); !errors.Is(err, ErrChanged) {
		t.Fatalf("set: %v", err)
	}
	lost := ents[3]
	lost.line = 9 // две одинаковые строки, и ни одна не на месте: непонятно, которая
	if err := s.remove(lost); !errors.Is(err, ErrChanged) {
		t.Fatalf("ambiguous remove: %v", err)
	}
	want := "alias b='2'\nalias c='3'\nalias c='3'\n"
	if got := fileOf(t, path); got != want {
		t.Fatalf("file:\n%q\nwant:\n%q", got, want)
	}
}

// TestKeepsOutsideChanges — пока окно открыто, файл дописали: правка
// ложится на свежий текст, чужое остаётся.
func TestKeepsOutsideChanges(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".bashrc")
	writeTestFile(t, path, "alias a='1'\nalias b='2'\n")
	s, err := loadStore(path)
	if err != nil {
		t.Fatal(err)
	}
	ents := s.entries()
	writeTestFile(t, path, "export X=1\nalias a='1'\nalias b='2'\nalias other='3'\n")
	if err := s.set(ents[0], "new"); err != nil {
		t.Fatal(err)
	}
	if err := s.remove(ents[1]); err != nil {
		t.Fatal(err)
	}
	if err := s.add("other", "4"); !errors.Is(err, ErrExists) {
		t.Fatalf("add: %v", err)
	}
	want := "export X=1\nalias a='new'\nalias other='3'\n"
	if got := fileOf(t, path); got != want {
		t.Fatalf("file:\n%q\nwant:\n%q", got, want)
	}
	if len(s.entries()) != 2 { // и на экране — то, что в файле
		t.Fatalf("entries: %+v", s.entries())
	}
}

// TestRefusesToBreak — после правки оболочка не прочла бы файл: он остаётся
// прежним, а в ошибке — что не так. Файл с ошибкой ещё до правки правится.
func TestRefusesToBreak(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".bashrc")
	text := "if true; then\n\talias a='1'\nfi\nexport X=1\n"
	writeTestFile(t, path, text)
	s, err := loadStore(path)
	if err != nil {
		t.Fatal(err)
	}
	e := s.entries()[0]
	if err := s.remove(e); err == nil || !strings.Contains(err.Error(), "would break .bashrc · line 2") {
		t.Fatalf("remove: %v", err)
	}
	if got := fileOf(t, path); got != text {
		t.Fatalf("file:\n%q", got)
	}
	if err := s.set(e, "it's"); err != nil { // отступ остаётся
		t.Fatal(err)
	}
	if got, want := fileOf(t, path), strings.Replace(text, "'1'", `'it'\''s'`, 1); got != want {
		t.Fatalf("file:\n%q\nwant:\n%q", got, want)
	}

	writeTestFile(t, path, "alias a='1'\nalias b='2'\nfi\n")
	if err := s.load(); err != nil {
		t.Fatal(err)
	}
	if err := s.remove(s.entries()[0]); err != nil {
		t.Fatal(err)
	}
}

// TestCheckRunsNothing — проверка только читает текст: команды из файла и из
// BASH_ENV не выполняются.
func TestCheckRunsNothing(t *testing.T) {
	dir := t.TempDir()
	env := filepath.Join(dir, "env")
	writeTestFile(t, env, "touch "+dir+"/env-ran\n")
	t.Setenv("BASH_ENV", env)
	if msg := syntaxError(".bashrc", []byte("touch "+dir+"/ran\n: $(touch "+dir+"/ran)\n")); msg != "" {
		t.Fatal(msg)
	}
	if left, _ := os.ReadDir(dir); len(left) != 1 {
		t.Fatalf("something ran: %v", left)
	}
}

// TestSameValueKeepsFile — команда та же: файл не переписывается, даже если
// алиас в нём записан иначе.
func TestSameValueKeepsFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".bashrc")
	text := "alias a=\"echo \\\"hi\\\"\"" // и без перевода строки в конце
	writeTestFile(t, path, text)
	s, err := loadStore(path)
	if err != nil {
		t.Fatal(err)
	}
	e := s.entries()[0]
	if e.value != `echo "hi"` {
		t.Fatalf("value %q", e.value)
	}
	if err := s.set(e, e.value); err != nil {
		t.Fatal(err)
	}
	if got := fileOf(t, path); got != text {
		t.Fatalf("file: %q", got)
	}
}

// TestDangling — ссылка в никуда (диск с настройками не открыт): это
// ошибка, и ни ссылка, ни файл на её месте не появляются.
func TestDangling(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".bashrc")
	if err := os.Symlink(filepath.Join(dir, "closed", "bashrc"), path); err != nil {
		t.Fatal(err)
	}
	s, err := loadStore(path)
	if !errors.Is(err, safefile.ErrDangling) {
		t.Fatalf("load: %v", err)
	}
	if err := s.ensureHook(); !errors.Is(err, safefile.ErrDangling) {
		t.Fatalf("ensure: %v", err)
	}
	if fi, err := os.Lstat(path); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("link: %v %v", fi, err)
	}
	if left, _ := os.ReadDir(dir); len(left) != 1 {
		t.Fatalf("left: %v", left)
	}
}

// TestSaveKeepsForeignLines — файл без завершающего перевода строки и
// с дублями имён: правка оставляет остальное как есть, права сохраняются.
func TestSaveKeepsForeignLines(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".bashrc")
	writeTestFile(t, path, "alias dup='1'\nalias dup='2'\n# note")
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := loadStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.entries()) != 2 { // дубли видны обеими строками
		t.Fatalf("entries: %+v", s.entries())
	}
	if err := s.set(s.entries()[1], "3"); err != nil {
		t.Fatal(err)
	}
	want := "alias dup='1'\nalias dup='3'\n# note\n" // завершающий \n добавлен (как у defapp)
	if got := fileOf(t, path); got != want {
		t.Fatalf("file:\n%q\nwant:\n%q", got, want)
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode: %v", fi.Mode().Perm())
	}
}

// TestEnsureHookCreatesBlock — блока нет: блок из одной строки подключения
// в конец файла, чужие строки как есть; повторный вызов ничего не меняет.
func TestEnsureHookCreatesBlock(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".bashrc")
	writeTestFile(t, path, "alias ls='ls --color=auto'\n")
	s, err := loadStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ensureHook(); err != nil {
		t.Fatal(err)
	}
	before, _ := os.Stat(path)
	if err := s.ensureHook(); err != nil {
		t.Fatal(err)
	}
	if after, _ := os.Stat(path); !os.SameFile(before, after) {
		t.Fatal("second ensureHook rewrote the file")
	}
	want := "alias ls='ls --color=auto'\n# magicos alias: start\n" + hookLine + "\n# magicos alias: end\n"
	if got := fileOf(t, path); got != want {
		t.Fatalf("file:\n%q\nwant:\n%q", got, want)
	}
	if n := len(s.entries()); n != 1 { // строка подключения — не алиас
		t.Fatalf("entries: %+v", s.entries())
	}
}

// TestEnsureHookMissingFile — файла нет: появляется файл из одного блока.
func TestEnsureHookMissingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".bashrc")
	s, err := loadStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ensureHook(); err != nil {
		t.Fatal(err)
	}
	want := "# magicos alias: start\n" + hookLine + "\n# magicos alias: end\n"
	if got := fileOf(t, path); got != want {
		t.Fatalf("file:\n%q\nwant:\n%q", got, want)
	}
}

// TestEnsureHookExistingBlock — блок с алиасами: строка встаёт первой в нём;
// уже стоит (даже с отступом) — второй раз не дописывается.
func TestEnsureHookExistingBlock(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".bashrc")
	writeTestFile(t, path, "alias first='1'\n# magicos alias: start\nalias in='x'\n# magicos alias: end\nalias last='3'\n")
	s, err := loadStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ensureHook(); err != nil {
		t.Fatal(err)
	}
	want := "alias first='1'\n# magicos alias: start\n" + hookLine + "\nalias in='x'\n# magicos alias: end\nalias last='3'\n"
	if got := fileOf(t, path); got != want {
		t.Fatalf("file:\n%q\nwant:\n%q", got, want)
	}

	writeTestFile(t, path, "# magicos alias: start\nalias in='x'\n  "+hookLine+"\n# magicos alias: end\n")
	s, err = loadStore(path)
	if err != nil {
		t.Fatal(err)
	}
	before, _ := os.Stat(path)
	if err := s.ensureHook(); err != nil {
		t.Fatal(err)
	}
	if after, _ := os.Stat(path); !os.SameFile(before, after) {
		t.Fatal("hook already in block: file rewritten")
	}
}

// TestEnsureHookOutsideBlock — строка подключения вне блока не считается:
// блок — свой, строка ставится в него.
func TestEnsureHookOutsideBlock(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".bashrc")
	writeTestFile(t, path, hookLine+"\n")
	s, err := loadStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ensureHook(); err != nil {
		t.Fatal(err)
	}
	if !hooked(splitLines([]byte(fileOf(t, path)))) {
		t.Fatalf("file:\n%s", fileOf(t, path))
	}
}

// TestHookKeepsBlock — удаление последнего алиаса не убирает блок, пока в нём
// строка подключения; новый алиас встаёт после неё.
func TestHookKeepsBlock(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".bashrc")
	writeTestFile(t, path, "# magicos alias: start\n"+hookLine+"\nalias only='x'\n# magicos alias: end\n")
	s, err := loadStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.remove(s.entries()[0]); err != nil {
		t.Fatal(err)
	}
	if err := s.add("next", "y"); err != nil {
		t.Fatal(err)
	}
	want := "# magicos alias: start\n" + hookLine + "\nalias next='y'\n# magicos alias: end\n"
	if got := fileOf(t, path); got != want {
		t.Fatalf("file:\n%q\nwant:\n%q", got, want)
	}
}

// TestSaveKeepsSymlink — rc-файл — ссылка: сохранение пишет в файл, на который
// она указывает, а ссылка остаётся ссылкой.
func TestSaveKeepsSymlink(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "dotfiles", "bashrc")
	writeTestFile(t, real, "alias a='1'\n")
	link := filepath.Join(dir, ".bashrc")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	s, err := loadStore(link)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ensureHook(); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Lstat(link)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode()&os.ModeSymlink == 0 {
		t.Fatal("link replaced by a regular file")
	}
	want := "alias a='1'\n# magicos alias: start\n" + hookLine + "\n# magicos alias: end\n"
	if got := fileOf(t, real); got != want {
		t.Fatalf("file:\n%q\nwant:\n%q", got, want)
	}
}
