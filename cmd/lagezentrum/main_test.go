package main

import (
	"flag"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
)

// TestMain — все тесты пакета с пустым HOME и XDG_RUNTIME_DIR во
// временной папке: настройки, база в «архиве» и рабочая папка Neovim не
// попадают в настоящие ~/.config/mos и $XDG_RUNTIME_DIR.
func TestMain(m *testing.M) {
	flag.Parse()
	if whole() {
		os.Exit(inParts())
	}
	tmp, err := os.MkdirTemp("", "lagezentrum-test-")
	if err != nil {
		panic(err)
	}
	os.Setenv("HOME", tmp+"/home")
	os.Setenv("XDG_RUNTIME_DIR", tmp+"/run")
	os.Unsetenv(BaseEnv)
	code := m.Run()
	os.RemoveAll(tmp)
	os.Exit(code)
}

// Почти всё время тесты ждут: Neovim, автосохранение, проверку файлов. По
// очереди это минуты, поэтому весь набор идёт частями — несколькими
// процессами разом: у каждого свой HOME, а t.Parallel с ним не работает. Тесты
// на скорость (speed_test.go) — потом и по одному.

// maxParts — на сколько частей делить самое большее.
const maxParts = 8

// partEnv — этот процесс — уже часть.
const partEnv = "MOS_TEST_PART"

// whole — просят весь набор один раз: выбранные тесты, замеры, покрытие и
// профили идут как обычно.
func whole() bool {
	usual := map[string]bool{"test.testlogfile": true, "test.paniconexit0": true, "test.timeout": true, "test.v": true}
	ok := os.Getenv(partEnv) == ""
	flag.Visit(func(f *flag.Flag) {
		ok = ok && (usual[f.Name] || f.Name == "test.count" && f.Value.String() == "1")
	})
	return ok
}

// inParts — весь набор частями; вывод каждой — целиком, код — как у go test.
func inParts() int {
	list, err := exec.Command(os.Args[0], "-test.list=.").Output()
	if err != nil {
		panic(err)
	}
	n := min(max(runtime.NumCPU(), 2), maxParts)
	parts, i := make([][]string, n), 0
	for _, name := range strings.Fields(string(list)) {
		if !strings.HasPrefix(name, "Benchmark") && !slices.Contains(speedTests, name) {
			parts[i%n] = append(parts[i%n], name)
			i++
		}
	}
	args := slices.DeleteFunc(slices.Clone(os.Args[1:]), func(a string) bool { return strings.HasPrefix(a, "-test.testlogfile") })
	var wg sync.WaitGroup
	var mu sync.Mutex
	code := 0
	run := func(names []string) func() {
		return func() {
			c := exec.Command(os.Args[0], append(slices.Clone(args), "-test.run=^("+strings.Join(names, "|")+")$")...)
			c.Env = append(os.Environ(), partEnv+"=1")
			out, err := c.CombinedOutput()
			mu.Lock()
			defer mu.Unlock()
			os.Stdout.Write(out)
			if err != nil {
				code = 1
			}
		}
	}
	for _, names := range parts {
		wg.Go(run(names))
	}
	wg.Wait()
	run(speedTests)()
	return code
}
