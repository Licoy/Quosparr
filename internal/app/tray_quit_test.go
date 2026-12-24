package app

import (
	"runtime"
	"testing"
)

func TestTrayKeepsItsPlaceAcrossLaunches(t *testing.T) {
	for _, tc := range []struct {
		goos, id string
		destroys bool
	}{
		{"darwin", "quosparr", false},
		{"windows", "", true},
		{"linux", "", true},
	} {
		if id, destroys := trayID(tc.goos), destroysTrayOnQuit(tc.goos); id != tc.id || destroys != tc.destroys {
			t.Fatalf("%s: ID %q destroys %t, want %q %t", tc.goos, id, destroys, tc.id, tc.destroys)
		}
	}
	if got := trayOptions().ID; got != trayID(runtime.GOOS) {
		t.Fatalf("tray ID = %q", got)
	}
}
