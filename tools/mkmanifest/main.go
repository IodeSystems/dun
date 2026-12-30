// mkmanifest writes a release's dun-manifest.json (make dist): dun's and
// dun-acp's entries from the archives in -dist (dun_<os>_<arch>.tar.gz and
// dun-acp_<os>_<arch>.tar.gz, sha256 and size computed here, URL
// -url/<archive>), the tools' entries copied from
// -deps (release/deps.json, the same file the release builds embed), and
// key_next from -key-next when that file exists. It signs nothing: make
// release runs the minisign CLI on its output.
//
// -channel unstable writes the unstable channel's dun-unstable-manifest.json
// instead (make dist-unstable, ci.yml's unstable job; docs/relay.md
// "Channels"): the same schema, "channel": "unstable" and the -commit
// built, a dev version (vX.Y.Z-dev.N… or vX.Y.Z-rc.N.dev.M…), and no
// key_next. Nothing signs it; a client reads it only on channel unstable
// (internal/update/channels.go), and checks it with the same
// update.ParseUnstable this tool runs on its output. (The beta channel's
// manifest is a release's, an rc's: no -channel.)
//
// -commit is the commit built: each of dun's and dun-acp's artifacts names
// it ("commit", beside its "version", the tag the binary was built as:
// docs/notes/build-once-promote.md), and an unstable manifest names it at
// its top too.
//
// -promote writes a final's manifest from its rc's signed release instead,
// and copies the archives beside it (promote.go; release.yml's promote job).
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
	deps := flag.String("deps", "release/deps.json", "the tools manifest (raglit)")
	base := flag.String("url", "", "the release's download URL; each archive is <url>/<archive>")
	keyNext := flag.String("key-next", "release/key_next.json", "a next-key endorsement {key, signature}, when the file exists")
	summary := flag.String("summary", "", "one line on what changed")
	channel := flag.String("channel", "", "unstable: the unstable channel's unsigned manifest (a dev version, -commit)")
	commit := flag.String("commit", "", "the commit built (recorded in the manifest)")
	out := flag.String("o", "", "where to write the manifest")
	promoteDir := flag.String("promote", "", "a final from its rc: the rc release's signed manifest and archives in this folder (promote.go)")
	keys := flag.String("keys", "", "with -promote: the public key file the rc is verified with (release/minisign.pub)")
	rcVersion := flag.String("rc", "", "with -promote: the rc promoted; the signed manifest's version must be it")
	flag.Parse()
	if *promoteDir != "" {
		m, err := promote(promoteOpts{rcDir: *promoteDir, rc: *rcVersion, keys: *keys, version: *version, commit: *commit, base: *base, out: *out})
		if err != nil {
			fmt.Fprintln(os.Stderr, "mkmanifest -promote:", err)
			os.Exit(1)
		}
		fmt.Printf("promoted %s (built as %s, commit %s) to %s: %s\n", *promoteDir, m.Artifacts["dun"].Version, *commit, m.Version, *out)
		return
	}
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
	unstable := o.channel == update.ChannelUnstable
	switch {
	case o.channel != "" && !unstable:
		return fmt.Errorf("-channel %q: only unstable (a release, an rc's too, has none)", o.channel)
	case unstable && !update.IsUnstable(version):
		return fmt.Errorf("-channel unstable: %s is not a dev version (vX.Y.Z-dev.N… or vX.Y.Z-rc.N.dev.M…)", version)
	case !unstable && update.IsUnstable(version):
		return fmt.Errorf("%s is a dev version: -channel unstable", version)
	case unstable && o.commit == "":
		return errors.New("-channel unstable: -commit is required")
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
	if unstable {
		m.Channel, m.Commit = update.ChannelUnstable, o.commit
	}
	m.Published = time.Now().UTC().Format(time.RFC3339)
	if m.Artifacts == nil {
		m.Artifacts = map[string]update.Artifact{}
	}
	for _, prod := range Products {
		art := update.Artifact{Version: version, Commit: o.commit, Files: map[string]update.File{}}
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
	case unstable: // a key rotation is signed: a release's only, never an unstable build's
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
	if unstable {
		// What an unstable client will read: the manifest is served beside
		// the archives, at <url>/dun-unstable-manifest.json.
		if _, err := update.ParseUnstable(body, strings.TrimSuffix(base, "/")+"/"+update.UnstableManifestName); err != nil {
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
