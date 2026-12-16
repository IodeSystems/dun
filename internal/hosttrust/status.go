package hosttrust

import (
	"bufio"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/iodesystems/dun/internal/acpsys"
)

// The system's half of a run's approval: a change in the system's log
// (op set, subject Subject(host), value Approval), signed by the device
// and approved with its passkey or the code, which History shows. The
// device then signs the grant itself; Service.Approve takes the signature
// only when the log has this change (ApprovedIn).

// Subject is the subject of host's run approvals: "trust." and the first
// 16 hex of its HostID (one subject per host: a later approval replaces
// the setting; History keeps each).
func Subject(hostSignPub []byte) string { return "trust." + acpsys.HostID(hostSignPub)[:16] }

// Approval is a run approval change's value.
type Approval struct {
	Request string `json:"request"` // the trust request id
	Grant   string `json:"grant"`   // the hex sha256 of the grant's canonical bytes the device signs
	Step    string `json:"step,omitempty"`
	Summary string `json:"summary,omitempty"`
}

// ApprovedIn reports whether log has the approved change of subject
// naming request id and grant sha, signed by device.
func ApprovedIn(log *acpsys.LogCopy, subject, id, sha string, device []byte) bool {
	if log == nil {
		return false
	}
	for _, c := range log.Entries {
		if c.Op != acpsys.OpSet || c.Subject != subject || !bytes.Equal(c.By, device) || len(c.Approvals) == 0 {
			continue
		}
		var a Approval
		if json.Unmarshal(c.Value, &a) == nil && a.Request == id && a.Grant == sha {
			return true
		}
	}
	return false
}

// hardeningKeys are the [Service] settings the security overview lists.
var hardeningKeys = []string{"User", "Group", "NoNewPrivileges", "ProtectSystem", "ProtectHome", "ReadWritePaths", "PrivateTmp",
	"ProtectKernelTunables", "ProtectKernelModules", "ProtectControlGroups", "RestrictSUIDSGID", "LockPersonality", "UMask"}

// Machine is what the machine says of the service (its files are
// world-readable): the folders granted and the unit's sandbox.
type Machine struct {
	Folders   []string `json:"folders"`
	Hardening []string `json:"hardening"`
	Installed bool     `json:"installed"` // the unit file is there
}

// ReadMachine reads unit's files under root ("" is /).
func ReadMachine(root, unit string) Machine {
	m := Machine{Folders: []string{}, Hardening: []string{}}
	d := filepath.Join(root, "/etc/systemd/system")
	if b, err := os.ReadFile(filepath.Join(d, unit+".service")); err == nil {
		m.Installed = true
		sc := bufio.NewScanner(bytes.NewReader(b))
		for sc.Scan() {
			l := strings.TrimSpace(sc.Text())
			k, _, ok := strings.Cut(l, "=")
			if !ok {
				continue
			}
			for _, h := range hardeningKeys {
				if k == h {
					m.Hardening = append(m.Hardening, l)
				}
			}
		}
	}
	if b, err := os.ReadFile(filepath.Join(d, unit+".service.d", "grants.conf")); err == nil {
		for _, l := range strings.Split(string(b), "\n") {
			if p, ok := strings.CutPrefix(strings.TrimSpace(l), "BindPaths="); ok && p != "" {
				m.Folders = append(m.Folders, p)
			}
		}
	}
	return m
}
