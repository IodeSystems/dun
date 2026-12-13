// mkmanifest writes a release's dun-manifest.json (make dist): dun's and
// dun-acp's entries from the archives in -dist (dun_<os>_<arch>.tar.gz and
// dun-acp_<os>_<arch>.tar.gz, sha256 and size computed here, URL
// -url/<archive>), the tools' entries copied from
// -deps (release/deps.json, the same file the release builds embed), and
// key_next from -key-next when that file exists. It signs nothing: make
// release runs the minisign CLI on its output.
//
// -channel beta writes the beta channel's dun-beta-manifest.json instead
// (make dist-beta, ci.yml's beta job; docs/relay.md "The beta channel"):
// the same schema, "channel": "beta" and the -commit built, a beta version
// (vX.Y.Z-beta.N…), and no key_next. Nothing signs it; a client reads it
// only on channel beta (internal/update/beta.go), and checks it with the
// same update.ParseBeta this tool runs on its output.
//
// The URL comes from the Makefile, not from here: no Go source outside a
// release-tagged file names a download location (owner, item 47).
package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/iodesystems/dun/internal/update"
)

func main() {
	version := flag.String("version", "", "the release version, vX.Y.Z")
	dist := flag.String("dist", "", "the directory holding dun_<os>_<arch>.tar.gz")
	deps := flag.String("deps", "release/deps.json", "the tools manifest (poly-lsp-mcp, raglit)")
	base := flag.String("url", "", "the release's download URL; each archive is <url>/<archive>")
	keyNext := flag.String("key-next", "release/key_next.json", "a next-key endorsement {key, signature}, when the file exists")
	summary := flag.String("summary", "", "one line on what changed")
	channel := flag.String("channel", "", "beta: the beta channel's unsigned manifest (a beta version, -commit)")
	commit := flag.String("commit", "", "the commit built (recorded in the manifest)")
	out := flag.String("o", "", "where to write the manifest")
	flag.Parse()
	if err := run(opts{*version, *dist, *deps, *base, *keyNext, *summary, *channel, *commit, *out}); err != nil {
		fmt.Fprintln(os.Stderr, "mkmanifest:", err)
		os.Exit(1)
	}
}

// Products are the binaries a dun release builds, each <name>_<os>_<arch>.tar.gz
// holding the binary <name>: dun, and dun-acp (the gateway, with the desk
// built in; docs/relay.md "Updating"). Each is an artifact of the one
// manifest, at the release's version.
var Products = []string{"dun", "dun-acp"}

type opts struct {
	version, dist, deps, base, keyNext, summary, channel, commit, out string
}

func run(o opts) error {
	version, dist, deps, base, keyNext, summary, out := o.version, o.dist, o.deps, o.base, o.keyNext, o.summary, o.out
	if _, err := update.ParseVersion(version); err != nil {
		return err
	}
	if dist == "" || base == "" || out == "" {
		return errors.New("-dist, -url and -o are required")
	}
	beta := o.channel == update.ChannelBeta
	switch {
	case o.channel != "" && !beta:
		return fmt.Errorf("-channel %q: only beta (a release has none)", o.channel)
	case beta && !update.IsBeta(version):
		return fmt.Errorf("-channel beta: %s is not a beta version (vX.Y.Z-beta.N…)", version)
	case !beta && update.IsBeta(version):
		return fmt.Errorf("%s is a beta version: -channel beta", version)
	case beta && o.commit == "":
		return errors.New("-channel beta: -commit is required")
	}
	b, err := os.ReadFile(deps)
	if err != nil {
		return err
	}
	m, err := update.ParseManifest(b)
	if err != nil {
		return fmt.Errorf("%s: %w", deps, err)
	}
	m.Version, m.Summary = version, summary
	if beta {
		m.Channel, m.Commit = update.ChannelBeta, o.commit
	}
	m.Published = time.Now().UTC().Format(time.RFC3339)
	if m.Artifacts == nil {
		m.Artifacts = map[string]update.Artifact{}
	}
	for _, prod := range Products {
		art := update.Artifact{Version: version, Files: map[string]update.File{}}
		archives, _ := filepath.Glob(filepath.Join(dist, prod+"_*_*.tar.gz"))
		if len(archives) == 0 {
			return fmt.Errorf("no %s_<os>_<arch>.tar.gz in %s", prod, dist)
		}
		for _, a := range archives {
			name := filepath.Base(a)
			plat := strings.TrimSuffix(strings.TrimPrefix(name, prod+"_"), ".tar.gz")
			sum, size, err := hashFile(a)
			if err != nil {
				return err
			}
			art.Files[plat] = update.File{URL: strings.TrimSuffix(base, "/") + "/" + name, SHA256: sum, Size: size}
		}
		m.Artifacts[prod] = art
	}
	kb, err := os.ReadFile(keyNext)
	switch {
	case beta: // a key rotation is signed: a release's only, never a beta's
	case err == nil:
		var e update.Endorsement
		if err := json.Unmarshal(kb, &e); err != nil {
			return fmt.Errorf("%s: %w", keyNext, err)
		}
		m.KeyNext = &e
	case !errors.Is(err, os.ErrNotExist):
		return err
	}
	body, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	if _, err := update.ParseManifest(body); err != nil { // what clients will read
		return err
	}
	if beta {
		// What a beta client will read: the manifest is served beside the
		// archives, at <url>/dun-beta-manifest.json.
		if _, err := update.ParseBeta(body, strings.TrimSuffix(base, "/")+"/"+update.BetaManifestName); err != nil {
			return err
		}
	}
	return os.WriteFile(out, append(body, '\n'), 0o644)
}

func hashFile(p string) (string, int64, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	return hex.EncodeToString(h.Sum(nil)), n, err
}
