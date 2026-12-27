package main

import (
	"reflect"
	"testing"

	"mos/internal/power"
)

// Прежняя служба останавливается до запуска новой и до конца (без
// --no-block): каталог отсчёта у них общий.
func TestUnitCommands(t *testing.T) {
	cases := map[power.Autosleep][][]string{
		power.AutosleepAlways: {{"stop", power.AutosleepOnceUnit}, {"enable", "--now", power.AutosleepUnit}},
		power.AutosleepOnce:   {{"disable", "--now", power.AutosleepUnit}, {"start", "--no-block", power.AutosleepOnceUnit}},
		power.AutosleepOff:    {{"disable", "--now", power.AutosleepUnit}, {"stop", power.AutosleepOnceUnit}},
	}
	for s, want := range cases {
		if got := unitCommands(s); !reflect.DeepEqual(got, want) {
			t.Errorf("%v: %v, want %v", s.Name(), got, want)
		}
	}
}

func TestBlocksSleep(t *testing.T) {
	for what, want := range map[string]bool{
		"": false, "shutdown": false, "shutdown:sleep:idle:handle-lid-switch": true, "idle": true, "handle-lid-switch": false,
	} {
		if got := blocksSleep(what); got != want {
			t.Errorf("%q: %v", what, got)
		}
	}
}

func TestParseAutosleep(t *testing.T) {
	for _, s := range []string{"off", "once", "always"} {
		if a, err := parseAutosleep(s); err != nil || a.Name() != s {
			t.Errorf("%q: %v %v", s, a, err)
		}
	}
	if _, err := parseAutosleep("sometimes"); err == nil {
		t.Error("accepted unknown mode")
	}
}
