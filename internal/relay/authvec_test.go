package relay

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"

	"github.com/iodesystems/dun/internal/acpsys"
)

// The bytes a device signs to the relay, pinned: desk/src/relay/admit.test.ts
// checks the browser's against the same values.
func TestAuthBytesVectors(t *testing.T) {
	sys := make([]byte, 16)
	for i := range sys {
		sys[i] = byte(i)
	}
	key, m := make([]byte, 32), make([]byte, 32)
	for i := range key {
		key[i], m[i] = byte(0x40+i), byte(0x80+i)
	}
	h := func(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }
	rs := acpsys.RelaySystemID(sys)
	for name, got := range map[string]string{
		"sys":    rs,
		"redeem": h(RedeemBytes("abcd-EFGH 2345", rs, key, 1765400000123, [][]byte{m})),
		"vouch":  h(VouchBytes(rs, key, 1765400000123, [][]byte{m, key})),
		"pair":   h(PairAuthBytes(m, key)),
	} {
		if want := authVectors[name]; got != want {
			t.Errorf("%s: %s, want %s", name, got, want)
		}
	}
}

var authVectors = map[string]string{
	"sys":    "8d69f274fbd881fa6e81809919718729",
	"redeem": "2390672d04f557a3d74591c3e23490c6ef0416fa21319e77c048ded44978bde2",
	"vouch":  "1d7843a0d501d46d594b19c1d727163024e394c343b13e22e9640285f06dc492",
	"pair":   "85bf2f177779df805069932b9d701668fe8418efe62c4f89909729d59a7c1090",
}
