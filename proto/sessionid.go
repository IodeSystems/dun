package proto

import (
	"crypto/rand"
	"regexp"
	"time"
)

// A session id made on the device (Carl 2026-12-23: "new chats get ids
// made on the device"; docs/product.md tenet 9 and Phase 0 step 5): the
// desk names a new chat as the person asks for it, opens its screen at
// once, and the session starts behind it under that id. Its shape is the
// engine's own ids' ("20060102-150405", harness.NewSessionFile), so a
// listing by id is still by creation time, and a random part after, so two
// devices asking in the same second never name the same session:
//
//	20261223-101502-k3x9qa7m
//
// The random part is eight of [0-9a-z], never all digits: an engine id
// with a collision counter ("20261223-101502-2") is never device-made.
// desk/src/sessionid.ts makes them; dund (Create.ID) and the gateway
// check the shape and refuse an id that is taken.
var deviceSessionID = regexp.MustCompile(`^[0-9]{8}-[0-9]{6}-[0-9a-z]{8}$`)

// ValidDeviceSessionID reports whether id has a device-made id's shape.
func ValidDeviceSessionID(id string) bool {
	if !deviceSessionID.MatchString(id) {
		return false
	}
	for _, c := range id[16:] {
		if c < '0' || c > '9' {
			return true
		}
	}
	return false
}

const idAlphabet = "0123456789abcdefghijklmnopqrstuvwxyz"

// NewDeviceSessionID is a device-made session id for a session asked for
// at t (Go's side: tests, and a client in Go).
func NewDeviceSessionID(t time.Time) string {
	for {
		b := make([]byte, 8)
		_, _ = rand.Read(b)
		for i := range b {
			b[i] = idAlphabet[int(b[i])%len(idAlphabet)]
		}
		id := t.Format("20060102-150405") + "-" + string(b)
		if ValidDeviceSessionID(id) {
			return id
		}
	}
}
