package proto

import (
	"testing"
	"time"
)

func TestDeviceSessionIDShape(t *testing.T) {
	at := time.Date(2026, 12, 23, 10, 15, 2, 0, time.UTC)
	seen := map[string]bool{}
	for range 200 {
		id := NewDeviceSessionID(at)
		if !ValidDeviceSessionID(id) || id[:16] != "20261223-101502-" || seen[id] {
			t.Fatalf("made %q", id)
		}
		seen[id] = true
	}
	for _, id := range []string{"", "20261223-101502", "20261223-101502-2", "20261223-101502-12345678", "20261223-101502-abcdefg", "20261223-101502-abcdefghi", "20261223-101502-ABCDEFGH", "x20261223-101502-abcdefgh", "20261223-101502-abcd.efg"} {
		if ValidDeviceSessionID(id) {
			t.Errorf("%q valid", id)
		}
	}
	if !ValidDeviceSessionID("20261223-101502-k3x9qa7m") {
		t.Error("the documented example is not valid")
	}
}
