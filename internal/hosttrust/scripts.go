// Package hosttrust is dun-acp's trust plumbing for a separate-user host
// (docs/dun-acp.md "Trust: the one elevation"; decisions.md "A separate
// user's privileged steps are trust runs of scripts the release ships").
//
// The install's one elevation (scripts/trust-setup.sh) installs
// agentkit's `trust exec` as root, pinned to the person's device key, and
// the separate user's hardened service. Every privileged step after it
// (granting a folder, restarting the service, installing a build,
// removing the user) is a trust run of one of the scripts here, sha256
// pinned in the grant: the gateway embeds a trust Authority (Service),
// asks for the run, the person approves it in the desk (the system's
// approval, then the device's signature over the grant), and root's
// `trust exec` checks the grant and runs the script.
package hosttrust

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

//go:embed scripts/*.sh
var scriptFS embed.FS

// Script is one shipped script: its text and the sha256 a grant pins.
type Script struct {
	Name   string `json:"name"`
	Text   string `json:"-"`
	SHA256 string `json:"sha256"`
	// Run: a trust run may run it (the setup and the drain are run by the
	// one elevation and by the drain's unit, never as a run).
	Run bool `json:"run"`
}

// notRuns are the scripts no trust run runs.
var notRuns = map[string]bool{"trust-setup.sh": true, "trust-drain.sh": true}

// Scripts are the shipped scripts, by name.
func Scripts() []Script {
	es, _ := scriptFS.ReadDir("scripts")
	var out []Script
	for _, e := range es {
		b, err := scriptFS.ReadFile("scripts/" + e.Name())
		if err != nil {
			continue
		}
		h := sha256.Sum256(b)
		out = append(out, Script{Name: e.Name(), Text: string(b), SHA256: hex.EncodeToString(h[:]), Run: !notRuns[e.Name()]})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// ByName is the shipped script name.
func ByName(name string) (Script, bool) {
	for _, s := range Scripts() {
		if s.Name == name {
			return s, true
		}
	}
	return Script{}, false
}

// RunScriptBySHA is the run script whose sha256 is sha (a request's).
func RunScriptBySHA(sha string) (Script, bool) {
	for _, s := range Scripts() {
		if s.Run && s.SHA256 == sha {
			return s, true
		}
	}
	return Script{}, false
}

// WriteScripts writes every script into dir (dun-acp trust scripts DIR:
// install.sh hands them to the one elevation).
func WriteScripts(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	for _, s := range Scripts() {
		if err := os.WriteFile(filepath.Join(dir, s.Name), []byte(s.Text), 0o644); err != nil {
			return fmt.Errorf("%s: %w", s.Name, err)
		}
	}
	return nil
}

// Denied are the folders under a home never granted (folder-grant.sh's
// list; TestDeniedMatchesTheScript keeps them one list).
var Denied = []string{
	".ssh", ".gnupg", ".aws", ".azure", ".kube", ".docker", ".password-store", ".pki", ".mozilla", ".thunderbird", ".netrc", ".git-credentials",
	".config/gcloud", ".config/gh", ".config/google-chrome", ".config/chromium", ".config/BraveSoftware", ".config/dun-acp", ".config/dun", ".config/op",
	".local/share/keyrings", ".local/share/dun-acp", "Library",
}

// CheckFolderForm is the gateway's early word on a folder to grant: the
// script's form rules and its deny list (the script checks again, with
// the ownership and links the gateway, sandboxed, cannot see).
func CheckFolderForm(p, personHome string) error {
	if !strings.HasPrefix(p, "/") || p == "/" || strings.HasSuffix(p, "/") || strings.Contains(p, "//") {
		return fmt.Errorf("%s: an absolute path, no trailing /", p)
	}
	for _, r := range p {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '_' || r == '-' || r == '/') {
			return fmt.Errorf("%s: plain path characters only (letters, digits, . _ - /)", p)
		}
	}
	for _, part := range strings.Split(p[1:], "/") {
		if part == ".." || part == "." {
			return fmt.Errorf("%s: no . or .. in it", p)
		}
	}
	if personHome != "" {
		if p == personHome {
			return fmt.Errorf("not the whole home: pick a folder in it")
		}
		if rel, ok := strings.CutPrefix(p, personHome+"/"); ok {
			for _, d := range Denied {
				if rel == d || strings.HasPrefix(rel, d+"/") {
					return fmt.Errorf("%s holds credentials or dun-acp's own config: it is never granted", p)
				}
			}
		}
	}
	return nil
}
