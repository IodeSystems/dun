package sandbox

import (
	"encoding/json"

	"github.com/iodesystems/dun/internal/acpsys"
)

// Confirmed is a loosening the system's log has approved: who signed it
// (the device's name and key) and when (its clock, shown only).
type Confirmed struct {
	Loosening
	By    string `json:"by"`    // the device's name
	ByKey []byte `json:"byKey"` // its Ed25519 key
	At    int64  `json:"at"`    // unix ms, the signer's clock
	// Method is how the approval was checked: passkey or totp.
	Method string `json:"method"`
}

// ConfirmedIn finds the approved change of subject whose value is a
// Loosening for request, and checks that it confirms exactly want's
// session, agent and sandbox (its Ref and hash). ok is false when there
// is none, or when it confirms something else. state names the device
// (nil: its key alone).
func ConfirmedIn(log *acpsys.LogCopy, state *acpsys.LogState, subject string, want Loosening) (Confirmed, bool) {
	if log == nil || want.Request == "" {
		return Confirmed{}, false
	}
	for _, c := range log.Entries {
		if c.Op != acpsys.OpSet || c.Subject != subject || len(c.Approvals) == 0 {
			continue
		}
		var l Loosening
		if json.Unmarshal(c.Value, &l) != nil || l.Request != want.Request {
			continue
		}
		l = l.Normal()
		if l.Session != want.Session || l.Agent != want.Agent || l.Sandbox != want.Sandbox || l.Hash != want.Hash {
			return Confirmed{}, false
		}
		out := Confirmed{Loosening: l, ByKey: c.By, At: c.At, Method: c.Approvals[0].Method}
		if state != nil {
			m, ok := state.Find(c.By)
			if !ok || m.Kind != acpsys.KindDevice {
				return Confirmed{}, false // a person's word is a device's
			}
			out.By = m.Name
		}
		return out, true
	}
	return Confirmed{}, false
}
