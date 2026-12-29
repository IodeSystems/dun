package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/iodesystems/dun/internal/buildinfo"
	"github.com/iodesystems/dun/internal/relswitch"
	"github.com/iodesystems/dun/internal/tui"
	"github.com/iodesystems/dun/internal/update"
	"github.com/iodesystems/dun/release"
)

// `dun update [--check] [--json]`: a release build's daily update, now and
// without a terminal (docs/relay.md "Updating": dun-acp's desk runs it for a
// release dun it found on its host). It is the daily check's own code: the
// newest release's manifest, verified with the key compiled in (and a
// key_next it endorsed), a replay or a downgrade refused, the archive's
// sha256 and size checked, the binary renamed over this one; then a running
// dund is asked to move to it at its next quiet moment, as the TUI asks.
// Running processes keep the file they started (a session on the old build
// runs on). An explicit run: /upgrade off (no daily check) does not stop it.
//
// Any other build installs nothing and says how it updates (exit 3): a go
// install build with go install, a source build by rebuilding its checkout.
//
// The channel (docs/relay.md "Channels"): dun update follows the one dun's
// update.json records, else the build's own (an unstable build unstable,
// an rc beta, a release release). --channel release|beta|unstable records
// it first, as dun-acp update --channel does for dun-acp, so the desk's
// Updates can switch an install: release is the newest signed release,
// beta signed release candidates, unstable CI's unsigned build of each dev
// that passed. On a more stable channel the channel's newest installs even
// when its version is lower than this build's (the one downgrade allowed).
// A switch is refused, and nothing recorded, when the channel has no build
// for this platform (or its manifest does not verify).

// updateCmdHelp is dun update --help. dun-acp looks for no marker in it; it
// knows dun update by the version that added it (internal/acpgw/updates.go).
const updateCmdHelp = `dun update — install the newest signed release over this dun (a release build)

  --check            say this version and the newest's; install nothing
  --channel CHANNEL  follow release (the newest signed release), rc or beta (signed release candidates) or dev or unstable (unsigned builds of dev that passed CI) from now on, then update; with --check, only look at it
  --json             one JSON object: origin, channel, current, latest, available, updated, to, path, dund, how, note, error

Exit: 0 done (or nothing newer), 1 failed or refused, 2 usage, 3 not a release build (how says how it updates).
`

// updateResult is dun update --json's answer.
type updateResult struct {
	Origin    string `json:"origin"`            // release, go install, checkout, go build
	Channel   string `json:"channel,omitempty"` // the channel followed: release, beta or unstable
	Current   string `json:"current"`           // this build (its build tag, what dun --version prints first)
	Release   string `json:"release,omitempty"` // its release name, when that is not Current (docs/notes/build-once-promote.md)
	Latest    string `json:"latest,omitempty"`
	Available bool   `json:"available"`
	Updated   bool   `json:"updated"`
	To        string `json:"to,omitempty"`
	Path      string `json:"path,omitempty"`
	Dund      bool   `json:"dund,omitempty"` // a running dund will move to it
	How       string `json:"how,omitempty"`  // how a build that is not a release updates
	Note      string `json:"note,omitempty"`
	Error     string `json:"error,omitempty"`
	Named     string `json:"named,omitempty"` // this build was renamed that release, nothing downloaded
}

// The world dun update acts on; tests replace it.
var (
	updIsRelease  = buildinfo.IsRelease
	updIsUnstable = buildinfo.IsUnstable
	updVersion    = func() string { return buildinfo.Version }
	updRCURL      = release.RCManifestURL
	updUnstURL    = release.UnstableManifestURL
	updOrigin     = buildinfo.SelfOrigin
	updExe        = buildinfo.SelfExe
	updNewUpdater = relswitch.NewSwitcher
	updAskDund    = tui.AskDundUpgrade
)

func updateCmd(args []string, stdout, stderr io.Writer) int {
	check, asJSON, channel := false, false, ""
	for i := 0; i < len(args); i++ {
		a := args[i]
		if v, ok := strings.CutPrefix(a, "--channel="); ok {
			channel = v
			continue
		}
		switch a {
		case "--check", "-check":
			check = true
		case "--json", "-json":
			asJSON = true
		case "--channel", "-channel":
			if i+1 < len(args) {
				i++
				channel = args[i]
			}
		case "-h", "--help", "help":
			fmt.Fprint(stdout, updateCmdHelp)
			return 0
		default:
			fmt.Fprintf(stderr, "dun update: unknown argument %q\n%s", a, updateCmdHelp)
			return 2
		}
	}
	if channel != "" && !update.ValidChannel(channel) {
		fmt.Fprintf(stderr, "dun update: --channel %q: %s\n", channel, update.ChannelWords)
		return 2
	}
	channel = update.CanonicalChannel(channel) // dev, rc: the new names
	o := updOrigin()
	res := updateResult{Origin: o.Kind, Current: buildinfo.Version}
	out := func(code int) int {
		if asJSON {
			_ = json.NewEncoder(stdout).Encode(res)
			return code
		}
		w := stdout
		if code != 0 {
			w = stderr
		}
		switch {
		case res.Error != "":
			fmt.Fprintf(w, "dun update: %s\n", res.Error)
		case res.Named != "":
			fmt.Fprintf(w, "dun %s is release %s (the same build; nothing downloaded)\n", res.Current, res.Named)
		case res.How != "":
			fmt.Fprintf(w, "dun %s is %s: it does not update from releases; %s\n", res.Current, o.String(), res.How)
		case res.Updated:
			fmt.Fprintf(w, "installed dun %s over %s at %s (signed manifest verified, sha256 matched)\n", res.To, res.Current, res.Path)
		case check && res.Available:
			fmt.Fprintf(w, "this: dun %s\nnewest: dun %s (dun update installs it)\n", res.Current, res.Latest)
		case res.Channel == update.ChannelBeta:
			fmt.Fprintf(w, "dun %s is the newest beta\n", res.Current)
		case res.Channel == update.ChannelUnstable:
			fmt.Fprintf(w, "dun %s is the newest unstable build\n", res.Current)
		default:
			fmt.Fprintf(w, "dun %s is the newest release\n", res.Current)
		}
		if res.Note != "" {
			fmt.Fprintln(w, res.Note)
		}
		return code
	}
	if !updIsRelease() && !updIsUnstable() {
		res.How = howToUpdate(o)
		return out(3)
	}
	exe, err := updExe()
	if err != nil {
		res.Error = err.Error()
		return out(1)
	}
	res.Path = exe
	u, err := updNewUpdater(exe)
	if err != nil {
		res.Error = err.Error()
		return out(1)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	if u.RCURL == "" {
		u.RCURL = updRCURL
	}
	if u.UnstableURL == "" {
		u.UnstableURL = updUnstURL
	}
	// The release name shown (the record's), and the default channel by
	// ChannelName (names.go): a final built as an rc follows release.
	if rel := update.ReleaseName(exe, updVersion(), buildinfo.Commit); rel != updVersion() {
		res.Release = rel
	}
	u.Channel = update.ChannelOf(u.Home, update.ChannelName(exe, u.Home, updVersion(), buildinfo.Commit))
	if channel != "" {
		if err := u.CheckChannel(ctx, channel); err != nil {
			res.Channel, res.Error = u.Channel, "channel "+channel+" refused: "+err.Error()
			return out(1)
		}
		if !check {
			if err := update.SetChannel(u.Home, channel); err != nil {
				res.Error = err.Error()
				return out(1)
			}
		}
		u.Channel = channel
	}
	res.Channel = u.Channel
	if check {
		v, newer, err := u.Available(ctx)
		res.Latest, res.Available = v, newer
		if err != nil {
			res.Error = err.Error()
			return out(1)
		}
		return out(0)
	}
	r, err := u.RunNow(ctx)
	if err != nil {
		res.Error = err.Error()
		return out(1)
	}
	// Latest is the newest release by name, as --check says it (Available).
	res.Latest = r.Latest
	if res.Latest == "" {
		res.Latest = res.Current
	}
	if r.Staged {
		res.Updated, res.To = true, r.To
		res.Dund = updAskDund(exe, r.To)
		res.Note = "running sessions keep the build they started on; new ones start on " + r.To
		if res.Dund {
			res.Note += "; dund moves to it at its next quiet moment"
		}
	} else {
		res.Named = r.Named
		if r.Named != "" {
			res.Release = r.Named
		}
	}
	return out(0)
}

// howToUpdate is how a build that is not a release updates.
func howToUpdate(o update.Origin) string {
	switch {
	case o.SrcDir != "":
		return "pull and rebuild it: make install in " + o.SrcDir
	case o.Kind == update.Checkout:
		return "pull and rebuild it from its checkout"
	case o.Kind == update.GoInstall:
		return "go install " + dunPackage(o) + "@latest"
	}
	return "update it the way it was installed"
}

// dunPackage is cmd/dun's import path in o's module.
func dunPackage(o update.Origin) string {
	m := o.Module
	if m == "" {
		m = "github.com/iodesystems/dun"
	}
	return m + "/cmd/dun"
}
