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
		"sys":        rs,
		"redeem":     h(RedeemBytes("abcd-EFGH 2345", rs, key, 1765400000123, [][]byte{m})),
		"vouch":      h(VouchBytes(rs, key, 1765400000123, [][]byte{m, key})),
		"pair":       h(PairAuthBytes(m, key)),
		"redeemUser": h(RedeemUserBytes("abcd-EFGH 2345", rs, key, 1765400000123, "pat@example.com", "Pat Ö", [][]byte{m})),
		"admitted":   h(AdmittedBytes(rs, key, 1765400000123)),
		"verify":     h(VerifyBytes(rs, key, 1765400000123, "send", "pat@example.com", "Pat Ö", "")),
		"confirm":    h(VerifyBytes(rs, key, 1765400000123, "confirm", "", "", "012345")),
		"drop":       h(DropBytes(rs, key, 1765400000123, [][]byte{m})),
		"seen":       h(SeenBytes(rs, key, 1765400000123, []string{acpsys.MailboxID(m), acpsys.MailboxID(key)})),
	} {
		if want := authVectors[name]; got != want {
			t.Errorf("%s: %s, want %s", name, got, want)
		}
	}
}

var authVectors = map[string]string{
	"sys":        "8d69f274fbd881fa6e81809919718729",
	"redeem":     "2390672d04f557a3d74591c3e23490c6ef0416fa21319e77c048ded44978bde2",
	"vouch":      "1d7843a0d501d46d594b19c1d727163024e394c343b13e22e9640285f06dc492",
	"pair":       "85bf2f177779df805069932b9d701668fe8418efe62c4f89909729d59a7c1090",
	"redeemUser": "44363ad3d42ff6e6684cdd023af177643a5cc77538b41cb85f4e0a1aed9006d9",
	"admitted":   "10d282d1559385008e1e71ab9ff12c177289943074d5569980f1d25de04bc63f",
	"verify":     "a77c74f8a6e394d971833d9886c15e7a1d72cf59e242c9eec9a8340c277babf9",
	"confirm":    "3b3600cf0629e45865a773d73b150cc15dc43acc2c373dc629f0e83187bcd535",
	"drop":       "a9f2f2fc60510a575d1187011351279d19249ded5f10b0d61baafa5072b0708a",
	"seen":       "ca28fc915688c9510cf1b6dbc1a2555e38f3fa7c859743bcc0f083ef01443bd2",
}
