package dund

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/iodesystems/dun/internal/buildinfo"
	"github.com/iodesystems/dun/internal/relswitch"
	"github.com/iodesystems/dun/internal/textfmt"
	"github.com/iodesystems/dun/proto"
)

// /upgrade as dund's command (docs/acp.md "dund's commands"), so an editor
// has it: what the TUI's /upgrade says (internal/tui/upgradetools.go), from
// dund's side. dund knows its pending upgrade, its own build and each
// session's engine build, and reads the tools with `dun tools --json` as
// the TUI does. It acts on its own upgrade: now restarts into the pending
// one (UpgradeNow) or moves this session's older engine (MoveEngine);
// off|on and --channel are the TUI's (internal/relswitch), on dund's
// binary.
//
// Installing the tools stays a client's step (`dun tools --upgrade`, `dun
// doctor --fix`, the TUI's /upgrade now): a download or a go install runs
// for minutes, in the person's terminal where its errors are read, and
// dund restarting under it would cut the editor's link.

const upgradeUsage = "[now [--force] | off | on | --channel=release|source]"

// Variables for the tests.
var (
	upgradeNow       = (*Service).UpgradeNow
	moveEngineNow    = (*Service).MoveEngine
	readTools        = runToolsJSON
	channelIsRelease = buildinfo.IsRelease
	switchRelease    = func(exe string) (relswitch.Switched, error) { return relswitch.ToRelease(exe, relswitch.NewSwitcher) }
	setUpdates       = relswitch.Updates
)

// toolRow is one row of `dun tools --json` (cmd/dun/toolscmd.go), the
// fields /upgrade says.
type toolRow struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	Origin  string `json:"origin"`
	Target  string `json:"target"`
	Note    string `json:"note"`
	Fix     string `json:"fix"`
	Can     bool   `json:"can"`
	Error   string `json:"error"`
	Missing bool   `json:"missing"`
}

// runToolsJSON is `<exe> tools --json`, exe being dund's own binary.
func runToolsJSON(exe string) ([]toolRow, error) {
	if exe == "" {
		var err error
		if exe, err = buildinfo.SelfExe(); err != nil {
			return nil, err
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, exe, "tools", "--json").Output()
	var rows []toolRow
	if jerr := json.Unmarshal(out, &rows); jerr != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) && len(ee.Stderr) > 0 {
			return nil, errors.New(textfmt.OneLine(string(ee.Stderr)))
		}
		if err != nil {
			return nil, err
		}
		return nil, jerr
	}
	return rows, nil
}

// runUpgrade is /upgrade.
func runUpgrade(c cmdCall, args []string) (string, error) {
	if ch, ok := channelOf(args); ok {
		return upgradeChannel(c, ch)
	}
	if len(args) == 0 {
		return upgradeReport(c)
	}
	switch strings.ToLower(args[0]) {
	case "off", "on":
		if len(args) > 1 {
			break
		}
		line, err := setUpdates(strings.EqualFold(args[0], "on"))
		if err != nil {
			return "updates: not saved: " + err.Error(), nil
		}
		return line, nil
	case "now":
		rest := args[1:]
		force := slices.Contains(rest, "--force")
		if len(rest) > b2i(force) {
			break
		}
		return upgradeNowCmd(c, force)
	}
	return "usage: /upgrade " + upgradeUsage, nil
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// channelOf is --channel=X or --channel X in args.
func channelOf(args []string) (string, bool) {
	for i, a := range args {
		if v, ok := strings.CutPrefix(a, "--channel="); ok {
			return v, true
		}
		if a == "--channel" {
			if i+1 < len(args) {
				return args[i+1], true
			}
			return "", true
		}
	}
	return "", false
}

// engineBuild is the build this session's engine said in its ready ("":
// none yet).
func engineBuild(ses *session) string {
	v := ""
	for _, ev := range ses.log.State() {
		if r, ok := ev.Payload.(*proto.Ready); ok {
			v = r.Version
		}
	}
	return v
}

// upgradeReport is bare /upgrade: the builds, the pending upgrade and the
// tools.
func upgradeReport(c cmdCall) (string, error) {
	ses, err := c.svc.Get(c.who, c.session)
	if err != nil {
		return "", err
	}
	var lines []string
	dundV, engV := c.srv.version, engineBuild(ses)
	show := func(v string) string {
		if v == "" {
			return "unknown"
		}
		return v
	}
	line := "versions: dund " + show(dundV) + " · this session's engine " + show(engV)
	if dundV != "" && engV != "" && engV != dundV {
		line += " — not dund's build: /upgrade now moves it"
	}
	lines = append(lines, line)
	if st := c.svc.UpgradeStatus(); st != nil {
		lines = append(lines, upgradeText(*st, c.session))
	} else {
		l := "no dund upgrade is pending"
		if !channelIsRelease() {
			l += " · a source build: dund keeps the build it started with until a TUI of another build asks it to move (the TUI's /upgrade now)"
		}
		lines = append(lines, l)
	}
	rows, err := readTools(c.srv.exe)
	if err != nil {
		lines = append(lines, "tools: not checked: "+err.Error())
	} else {
		lines = append(lines, "tools — against the versions this dun pins:")
		for _, r := range rows {
			lines = append(lines, "  "+toolText(r))
		}
	}
	lines = append(lines, "installing a tool is a client's step: `dun tools --upgrade` (or `dun doctor --fix`, or /upgrade now in the TUI); an engine takes the new tool when it starts again (/reconnect)")
	return strings.Join(lines, "\n"), nil
}

// toolText is one tool's line, as the TUI's toolLine says it, unstyled.
func toolText(r toolRow) string {
	name := r.Name + ": "
	switch {
	case r.Missing:
		s := "not installed"
		if r.Fix != "" {
			s += " (" + r.Fix + ")"
		}
		return name + s
	case r.Error != "":
		return name + "the update to " + r.Target + " failed: " + textfmt.Clip(r.Error, 120)
	}
	s := r.Origin
	if r.Note != "" {
		s += "; " + r.Note
	}
	switch {
	case r.Target == "" || r.Fix == "":
		return name + s
	case r.Can:
		return name + s + " — `dun tools --upgrade` installs it"
	}
	return name + s + " — " + r.Fix
}

// upgradeText is a pending upgrade as the TUI's upgradeDetail says it, in
// words for any client.
func upgradeText(st proto.UpgradeStatus, session string) string {
	build := st.Version
	if build == "" {
		build = "a new build"
	}
	if st.State == "restarting" {
		return "dund is restarting into " + build + "; this client reconnects when it is back"
	}
	head := "dund is upgrading to " + build + "."
	if len(st.Waiting) == 0 {
		return head + " Nothing is running; it is restarting now."
	}
	when := "It restarts when nothing below is running"
	if st.Deadline > 0 {
		when += ", and at " + time.Unix(st.Deadline, 0).Format("15:04") + " at the latest"
	}
	lines := []string{head, when + ". Waiting for:"}
	for _, w := range st.Waiting {
		lines = append(lines, "  · "+waitText(w, session))
	}
	lines = append(lines, "/upgrade now restarts it now; the work it cuts resumes after.")
	return strings.Join(lines, "\n")
}

// waitText is one thing dund waits for.
func waitText(w proto.UpgradeWait, session string) string {
	where := "in session " + w.Session
	if w.Session == session {
		where = "in this session"
	}
	s := w.What + " " + where
	switch w.What {
	case "turn", "question":
		s = "a " + s
	case "job":
		s = fmt.Sprintf("job #%d %s %s", w.ID, textfmt.OneLine(w.Detail), where)
	case "agent":
		s = fmt.Sprintf("sub-agent #%d %s", w.ID, where)
	}
	if w.Hint != "" {
		s += " (" + w.Hint + ")"
	}
	return s
}

// upgradeNowCmd is /upgrade now [--force]. A pending upgrade restarts
// dund, after the reply is queued (cmdOut.after): every client, an
// editor's bridge too, reconnects to the new dund. With none pending,
// this session's engine on another build than dund's is moved to it
// (MoveEngine; --force though busy). Otherwise nothing is restarted.
func upgradeNowCmd(c cmdCall, force bool) (string, error) {
	if st := c.svc.UpgradeStatus(); st != nil {
		if st.State == "restarting" {
			return upgradeText(*st, c.session), nil
		}
		build := st.Version
		if build == "" {
			build = "a new build"
		}
		svc := c.svc
		c.out.after = func() { _ = upgradeNow(svc) }
		return "dund restarts into " + build + " now — running turns are interrupted and resume after; this client reconnects when it is back", nil
	}
	ses, err := c.svc.Get(c.who, c.session)
	if err != nil {
		return "", err
	}
	dundV, engV := c.srv.version, engineBuild(ses)
	if dundV != "" && engV != "" && engV != dundV {
		if err := moveEngineNow(c.svc, c.who, c.session, force); err != nil {
			return "upgrade: " + err.Error(), nil
		}
		if force {
			return "restarting this session's engine (" + engV + ") into dund's build (" + dundV + ") now — its running turn, jobs and sub-agents end, the conversation is kept", nil
		}
		return "restarting this session's engine (" + engV + ") into dund's build (" + dundV + ") — the conversation is kept", nil
	}
	return "nothing to restart: no dund upgrade is pending and this session's engine is dund's build (" + dundV +
		") · a tool behind its pin is installed by `dun tools --upgrade` (or the TUI's /upgrade now), then /reconnect", nil
}

// upgradeChannel is /upgrade --channel=ch, as the TUI's channelSlash, on
// dund's binary: release on a source build installs the newest release
// over it (relswitch.ToRelease) and makes dund's move to it pending.
func upgradeChannel(c cmdCall, ch string) (string, error) {
	switch ch {
	case "release":
		if channelIsRelease() {
			return "already on the release channel (" + c.srv.version + ")", nil
		}
		exe := c.srv.exe
		if exe == "" {
			var err error
			if exe, err = buildinfo.SelfExe(); err != nil {
				return "channel: not switched: " + err.Error() + " — nothing was installed", nil
			}
		}
		sw, err := switchRelease(exe)
		if err != nil {
			return "channel: not switched: " + textfmt.PlainLine(err.Error()) + " — nothing was installed", nil
		}
		when := "it takes over when dund next starts"
		if c.srv.upgrade != nil {
			if err := c.srv.upgrade(sw.Target, sw.To); err == nil {
				when = "dund moves to it at the next quiet moment (/upgrade now: at once)"
			} else {
				when = "dund did not take it (" + err.Error() + "); it takes over when dund next starts"
			}
		}
		return strings.Join(append(sw.Lines, when+" · /upgrade --channel=source says how to go back"), "\n"), nil
	case "source":
		if channelIsRelease() {
			return "this dund is release " + c.srv.version + ": to switch to source, run `make install` in your dun checkout (nothing was downloaded or built)", nil
		}
		return "already on the source channel (" + c.srv.version + ")", nil
	}
	return "unknown channel \"" + textfmt.PlainLine(ch) + "\": --channel=release or --channel=source", nil
}
