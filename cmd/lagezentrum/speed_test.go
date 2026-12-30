package main

import (
	"os"
	"slices"
	"testing"
	"time"
)

// Тесты на скорость: их числа зависят от того, чем ещё занят компьютер.
// Поэтому во всём наборе они идут последними и по одному (inParts), а при
// сборке пакета время только пишется: чужой занятый компьютер — не ошибка в коде.

// speedTests — такие тесты.
var speedTests = []string{"TestLatency", "TestLatencyTitle", "TestLatencySplit", "TestTreeBig", "TestTableBig", "TestBoardFast", "TestSideBig", "TestFollowLinksBig", "TestFollowBig"}

// buildEnv — идёт сборка пакета (check в PKGBUILD).
const buildEnv = "MOS_BUILD"

// inTime — what заняло d; дольше limit — ошибка, кроме сборки пакета.
func inTime(t *testing.T, what string, d, limit time.Duration) {
	t.Helper()
	if !slices.Contains(speedTests, t.Name()) {
		t.Errorf("%s меряет скорость, но его нет в speedTests", t.Name())
	}
	switch {
	case d <= limit:
	case os.Getenv(buildEnv) != "":
		t.Logf("%s: %v — дольше %v", what, d, limit)
	default:
		t.Errorf("%s: %v — дольше %v", what, d, limit)
	}
}
