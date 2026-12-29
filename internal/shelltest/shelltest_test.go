// Package shelltest — тесты графического слоя (dist/quickshell): правила
// herald проверяются без экрана, штатным qmltestrunner из qt6-declarative.
package shelltest

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

const runner = "/usr/lib/qt6/bin/qmltestrunner"

func TestQML(t *testing.T) {
	if _, err := os.Stat(runner); err != nil {
		t.Skip("no qmltestrunner (qt6-declarative)")
	}
	// Файлы читает qmltestrunner, а не Go: без этого go test не заметил бы, что они
	// изменились, и показал бы прошлый результат из кеша.
	files, err := filepath.Glob("../../dist/quickshell/*/*.qml")
	if err != nil || len(files) == 0 {
		t.Fatal("no QML files", err)
	}
	for _, f := range files {
		if _, err := os.ReadFile(f); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command(runner, "-input", "../../dist/quickshell/test")
	cmd.Env = append(os.Environ(), "QT_QPA_PLATFORM=offscreen")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}
