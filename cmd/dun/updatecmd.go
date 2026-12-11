package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/iodesystems/dun/internal/buildinfo"
	"github.com/iodesystems/dun/internal/relswitch"
	"github.com/iodesystems/dun/internal/tui"
	"github.com/iodesystems/dun/internal/update"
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

// updateCmdHelp is dun update --help. dun-acp looks for no marker in it; it
// knows dun update by the version that added it (internal/acpgw/updates.go).
const updateCmdHelp = `dun update — install the newest signed release over this dun (a release build)

  --check   say this version and the newest release's; install nothing
  --json    one JSON object: origin, current, latest, available, updated, to, path, dund, how, note, error

Exit: 0 done (or nothing newer), 1 failed or refused, 2 usage, 3 not a release build (how says how it updates).
`

// updateResult is dun update --json's answer.
type updateResult struct {
	Origin    string `json:"origin"` // release, go install, checkout, go build
	Current   string `json:"current"`
	Latest    string `json:"latest,omitempty"`
	Available bool   `json:"available"`
	Updated   bool   `json:"updated"`
	To        string `json:"to,omitempty"`
	Path      string `json:"path,omitempty"`
	Dund      bool   `json:"dund,omitempty"` // a running dund will move to it
	How       string `json:"how,omitempty"`  // how a build that is not a release updates
	Note      string `json:"note,omitempty"`
	Error     string `json:"error,omitempty"`
}

// The world dun update acts on; tests replace it.
var (
	updIsRelease  = buildinfo.IsRelease
	updOrigin     = buildinfo.SelfOrigin
	updExe        = buildinfo.SelfExe
	updNewUpdater = relswitch.NewSwitcher
	updAskDund    = tui.AskDundUpgrade
)

func updateCmd(args []string, stdout, stderr io.Writer) int {
	check, asJSON := false, false
	for _, a := range args {
		switch a {
		case "--check", "-check":
			check = true
		case "--json", "-json":
			asJSON = true
		case "-h", "--help", "help":
			fmt.Fprint(stdout, updateCmdHelp)
			return 0
		default:
			fmt.Fprintf(stderr, "dun update: unknown argument %q\n%s", a, updateCmdHelp)
			return 2
		}
	}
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
		case res.How != "":
			fmt.Fprintf(w, "dun %s is %s: it does not update from releases; %s\n", res.Current, o.String(), res.How)
		case res.Updated:
			fmt.Fprintf(w, "installed dun %s over %s at %s (signed manifest verified, sha256 matched)\n", res.To, res.Current, res.Path)
		case check && res.Available:
			fmt.Fprintf(w, "this: dun %s\nnewest: dun %s (dun update installs it)\n", res.Current, res.Latest)
		default:
			fmt.Fprintf(w, "dun %s is the newest release\n", res.Current)
		}
		if res.Note != "" {
			fmt.Fprintln(w, res.Note)
		}
		return code
	}
	if !updIsRelease() {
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
	if r.Staged {
		res.Updated, res.To, res.Latest = true, r.To, r.To
		res.Dund = updAskDund(exe, r.To)
		res.Note = "running sessions keep the build they started on; new ones start on " + r.To
		if res.Dund {
			res.Note += "; dund moves to it at its next quiet moment"
		}
	} else {
		res.Latest = res.Current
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
