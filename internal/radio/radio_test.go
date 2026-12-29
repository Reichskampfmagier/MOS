package radio

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestRead(t *testing.T) {
	defer func(r string) { Root = r }(Root)
	Root = t.TempDir()
	for path, v := range map[string]string{
		"hci0/rfkill1/soft": "1\n", "hci0/rfkill1/hard": "0\n", "hci1/rfkill2/soft": "0\n", "hci1/rfkill2/hard": "1\n",
	} {
		p := filepath.Join(Root, "class/bluetooth", path)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(v), 0o644)
	}
	if got := Read("bluetooth"); !reflect.DeepEqual(got, map[string]State{"hci0": {Soft: true}, "hci1": {Hard: true}}) {
		t.Errorf("%+v", got)
	}
	if got := Read("ieee80211"); len(got) != 0 {
		t.Errorf("wifi: %+v", got)
	}
}

func TestBlocked(t *testing.T) {
	defer func(r string) { Root = r }(Root)
	Root = t.TempDir()
	if _, ok := Blocked("bluetooth"); ok {
		t.Error("found nothing, said yes")
	}
	for path, v := range map[string]string{
		"rfkill0/type": "bluetooth\n", "rfkill0/soft": "1\n", "rfkill0/hard": "0\n",
		"rfkill1/type": "wlan\n", "rfkill1/soft": "0\n", "rfkill1/hard": "1\n",
	} {
		p := filepath.Join(Root, "class/rfkill", path)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(v), 0o644)
	}
	if s, ok := Blocked("bluetooth"); !ok || s != (State{Soft: true}) {
		t.Errorf("%+v %v", s, ok)
	}
}

func TestBlockBluetooth(t *testing.T) {
	defer func(d string) { Dev = d }(Dev)
	Dev = filepath.Join(t.TempDir(), "rfkill")
	for _, on := range []bool{true, false} {
		os.WriteFile(Dev, nil, 0o644)
		if err := BlockBluetooth(on); err != nil {
			t.Fatal(err)
		}
		want := []byte{0, 0, 0, 0, 2, 3, 0, 0}
		if on {
			want[6] = 1
		}
		if b, _ := os.ReadFile(Dev); !reflect.DeepEqual(b, want) {
			t.Errorf("on %v: % x", on, b)
		}
	}
	Dev = "/nonexistent"
	if BlockBluetooth(true) == nil {
		t.Error("no device, no error")
	}
}
