package sandbox

// The paths a session's box must not reach (docs/dun-acp.md "Sandboxes
// (as built)", Secrets): the gateway's home (its HTTP token: a propose's
// approval is only unforgeable while the agent cannot read it), dun's home
// (its credential files), and the common CLI credential stores.
//
// agentkit's bwrap box already empties /home, /run, /tmp, /mnt, /media,
// /srv, /var/tmp and $HOME (fs.hide-host-data, which every profile from
// loose up requires), so each of these under them is unreadable in the
// box. One outside them (a $DUN_HOME or $DUN_ACP_HOME in /var/lib, an
// $XDG_CONFIG_HOME elsewhere) is added to the box's Spec.Hide. One INSIDE
// the box's tree is not hidden by either (the tree is bound after them),
// so a tree that holds one is refused from balanced up.

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/iodesystems/agentkit/isolation"

	"github.com/iodesystems/dun/internal/dunhome"
)

// bwrapHidden is what agentkit's bwrap box empties (bwrap.go's
// hiddenDirs), $HOME beside them.
var bwrapHidden = []string{"/home", "/run", "/tmp", "/mnt", "/media", "/srv", "/var/tmp"}

// Protected is the paths a session's box must not read or write, those
// that exist: the gateway's home (every dun-acp* one: a second gateway's
// too), dun's home, and the CLI credential stores (ssh, gh, gcloud, aws,
// git's, docker's, kube's, netrc, gnupg).
func Protected() []string {
	home, _ := os.UserHomeDir()
	cfg := os.Getenv("XDG_CONFIG_HOME")
	if cfg == "" && home != "" {
		cfg = filepath.Join(home, ".config")
	}
	var cands []string
	add := func(p ...string) {
		for _, x := range p {
			if x != "" && filepath.IsAbs(x) {
				cands = append(cands, filepath.Clean(x))
			}
		}
	}
	add(os.Getenv("DUN_ACP_HOME"), dunhome.Dir())
	if cfg != "" {
		gw, _ := filepath.Glob(filepath.Join(cfg, "dun-acp*"))
		add(gw...)
		add(filepath.Join(cfg, "gh"), filepath.Join(cfg, "gcloud"), filepath.Join(cfg, "git", "credentials"))
	}
	if home != "" {
		gw, _ := filepath.Glob(filepath.Join(home, ".config", "dun-acp*"))
		add(gw...)
		for _, p := range []string{".ssh", ".aws", ".git-credentials", ".netrc", ".docker", ".kube", ".gnupg", ".config/gh", ".config/gcloud", ".config/git/credentials", ".dun"} {
			add(filepath.Join(home, p))
		}
	}
	var out []string
	seen := map[string]bool{}
	for _, p := range cands {
		if seen[p] {
			continue
		}
		seen[p] = true
		if _, err := os.Lstat(p); err == nil {
			out = append(out, p)
		}
	}
	return out
}

// Within reports whether p is dir or under it (by path).
func Within(p, dir string) bool {
	rel, err := filepath.Rel(dir, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// hiddenByBox reports whether agentkit's bwrap box already empties p.
func hiddenByBox(p string) bool {
	home, _ := os.UserHomeDir()
	for _, d := range append(bwrapHidden, home) {
		if d != "" && Within(p, d) {
			return true
		}
	}
	return false
}

// hidden is the box's Spec.Hide: each protected directory the box would
// otherwise see. A protected FILE outside the hidden directories has no
// directory of its own to empty; none of Protected's is one (they are
// all under $HOME but the two homes, which are directories).
func hidden() []string {
	var out []string
	for _, p := range Protected() {
		if hiddenByBox(p) {
			continue
		}
		if fi, err := os.Stat(p); err == nil && fi.IsDir() {
			out = append(out, p)
		}
	}
	return out
}

// TreeHoldsProtected refuses, from balanced up, a box tree that holds a
// protected path: the tree is bound read-write over what the box hides,
// so the box would read it. Looser sandboxes (open, loose) allow the
// host's data by agentkit's tables, and are not refused here.
func TreeHoldsProtected(s Stamp, tree string) error {
	if IsNone(s) || !AtLeastBalanced(s) {
		return nil
	}
	for _, p := range Protected() {
		if Within(p, tree) {
			return fmt.Errorf("the session's folder %s holds %s, which a box at %s must not read (credentials); start the session in a folder that does not hold it", tree, p, Name(s))
		}
	}
	return nil
}

// AtLeastBalanced reports whether s loosens nothing balanced denies
// (agentkit's CompareProfiles, by content): the secrets rule's floor.
func AtLeastBalanced(s Stamp) bool {
	b, err := isolation.LookupProfile(isolation.ProfileBalanced)
	if err != nil || IsNone(s) {
		return false
	}
	return !Loosens(b, s)
}
