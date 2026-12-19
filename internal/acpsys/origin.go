package acpsys

import (
	"encoding/base64"
	"encoding/json"
	"strings"

	"github.com/iodesystems/dun/internal/sysorigin"
	"github.com/iodesystems/dun/internal/webauthn"
)

// Where an approval came from (Approval.From), as the verifying host
// classes it: recorded, enforced nowhere (docs/desk-integrity.md,
// increment 1).
const (
	FromOwn     = "own"     // a passkey at this host's own desk: <label>.localhost:<its gateway's port>
	FromHosted  = "hosted"  // a passkey at any other origin the check let through: a hosted desk, a relay's apex, --origin
	FromShell   = "shell"   // a command at the host's shell (dun-acp pair's code)
	FromUnknown = "unknown" // a TOTP code: the host cannot tell which page it was typed into
)

// fromLocked classes an approval this host verified by its method and
// proof.
func (h *Host) fromLocked(method string, proof []byte) string {
	if method != ApprovePasskey {
		return FromUnknown
	}
	o := ProofOrigin(proof)
	switch {
	case o == "":
		return FromUnknown
	case sysorigin.OwnDesk(o, h.labelLocked(), h.desk):
		return FromOwn
	}
	return FromHosted
}

// ProofOrigin is the page origin a passkey approval's proof was made at
// (clientDataJSON.origin, which the browser writes): the log's own proof
// (a webauthn.Assertion), or a split-key ceremony's (trustkp.Proof, its
// assertion as the browser sent it). "" when the proof names none.
func ProofOrigin(proof []byte) string {
	var a webauthn.Assertion
	if json.Unmarshal(proof, &a) == nil && len(a.ClientDataJSON) > 0 {
		return clientOrigin(a.ClientDataJSON)
	}
	var kp struct {
		Assertion struct {
			Response struct {
				ClientDataJSON string `json:"clientDataJSON"`
			} `json:"response"`
		} `json:"assertion"`
	}
	if json.Unmarshal(proof, &kp) != nil || kp.Assertion.Response.ClientDataJSON == "" {
		return ""
	}
	s := strings.TrimRight(kp.Assertion.Response.ClientDataJSON, "=")
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		if b, err = base64.RawStdEncoding.DecodeString(s); err != nil {
			return ""
		}
	}
	return clientOrigin(b)
}

func clientOrigin(cdj []byte) string {
	var cd webauthn.ClientData
	if json.Unmarshal(cdj, &cd) != nil {
		return ""
	}
	return cd.Origin
}
