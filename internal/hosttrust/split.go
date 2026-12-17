package hosttrust

import (
	"crypto/ed25519"
	"encoding/json"

	"github.com/iodesystems/agentkit/trust"
	"github.com/iodesystems/dun/internal/acpsys"
)

// SettingSplit is the system setting that names the system's split key
// and the host holding its part 1 (SplitSetting's JSON; internal/trustkp
// serves its ceremonies). Approved by the split's own proof tap, so it is
// in the log before the key signs anything.
const SettingSplit = "trust.keypart"

// SplitSetting is SettingSplit's value.
type SplitSetting struct {
	Host  string `json:"host"`   // acpsys.HostID of the primary's signing key
	KeyID string `json:"key_id"` // the split key's trust key ID
	Group []byte `json:"group"`  // its Ed25519 public key (base64 in JSON)
}

// SplitOf is the system's split key in ls (nil: none, or a setting that
// does not hold together).
func SplitOf(ls *acpsys.LogState) *SplitSetting {
	if ls == nil {
		return nil
	}
	v, ok := ls.Settings[SettingSplit]
	if !ok || len(v) == 0 {
		return nil
	}
	var k SplitSetting
	if json.Unmarshal(v, &k) != nil || len(k.Group) != ed25519.PublicKeySize || k.KeyID != trust.KeyID(ed25519.PublicKey(k.Group)) {
		return nil
	}
	return &k
}
