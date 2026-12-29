package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/iodesystems/dun/internal/buildinfo"
	"github.com/iodesystems/dun/internal/fsutil"
	"github.com/iodesystems/dun/internal/update"
	"golang.org/x/term"
)

// dun-acp update: a release build installs the newest signed release of
// itself (docs/relay.md "Updating"), and any build updates the dun it
// manages (agentscmd.go) from the same release, first. It is dun's own update
// (internal/update): the manifest dun's releases publish, its minisign
// signature checked with the key compiled in (and a key_next it endorsed),
// a replayed or older manifest refused, the platform's dun-acp archive
// checked against the manifest's sha256 and size, and the binary renamed
// over this one, the old one kept beside it as dun-acp.prev. Then the
// running gateway is restarted onto it (restarter). No root: the binary is
// the user's, in ~/.local/bin.

// exitUpdated is the exit code of --restart exit: a new build is in place,
// and the supervisor (a systemd unit with Restart=on-failure, or anything
// that restarts on a non-zero exit) starts it. EX_TEMPFAIL.
const exitUpdated = 75

// defaultEvery is --watch's interval when none is given, and the update
// timer's (service install).
const defaultEvery = time.Hour

// watchFlag is --watch [DURATION]: a flag that may stand alone.
type watchFlag struct {
	on    bool
	every time.Duration
}

func (w *watchFlag) String() string   { return w.every.String() }
func (w *watchFlag) IsBoolFlag() bool { return true }
func (w *watchFlag) Set(v string) error {
	switch v {
	case "true":
		w.on = true
		return nil
	case "false":
		w.on = false
		return nil
	}
	d, err := time.ParseDuration(v)
	if err != nil || d < time.Minute {
		return fmt.Errorf("--watch %q: a duration of a minute or more (30m, 6h)", v)
	}
	w.on, w.every = true, d
	return nil
}

// joinWatch turns "--watch 6h" into "--watch=6h" (a bool-like flag takes no
// separate value).
func joinWatch(args []string) []string {
	out := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		a := args[i]
		if (a == "--watch" || a == "-watch") && i+1 < len(args) {
			if _, err := time.ParseDuration(args[i+1]); err == nil {
				out = append(out, a+"="+args[i+1])
				i++
				continue
			}
		}
		out = append(out, a)
	}
	return out
}

func updateCmd(dir string, args []string) error {
	fs := flag.NewFlagSet("update", flag.ExitOnError)
	check := fs.Bool("check", false, "print this version and the newest release's; install nothing")
	w := &watchFlag{every: defaultEvery}
	fs.Var(w, "watch", "check again every DURATION (default 1h), for ever: for a host with no systemd timer")
	mode := fs.String("restart", "auto", "after installing: auto, systemd, launchd, exit (code 75 for a supervisor), or none")
	unit := fs.String("unit", "dun-acp", "the gateway's service: the systemd user unit (dun-acp.service) or launchd agent (com.iodesystems.dun-acp)")
	rollback := fs.Bool("rollback", false, "put back the build the last update replaced (dun-acp.prev), and restart onto it")
	channelFlag := fs.String("channel", "", "follow this channel from now on, kept in update.json for the timer: release (the newest signed release), rc or beta (signed release candidates) or dev or unstable (unsigned builds of dev that passed CI; refused where there is no build for this platform); with --check, only look at it")
	checkAccepts := fs.String("check-accepts", "", "install nothing: say whether this build's updater would take VERSION, the next build's (with --manifest, that manifest as it would be published), on --channel or the channel followed; exit 0 when it would, 1 when not (the publish check, tools/check-accepts.sh)")
	manifestFile := fs.String("manifest", "", "with --check-accepts: the manifest file to check, as if fetched from the channel's URL")
	home := fs.String("home", "", "the gateway's home (default DUN_ACP_HOME, else ~/.config/dun-acp): its update.json, running.json and token")
	prove := fs.Bool("prove", false, "install nothing: check the installed build serves a desk, and record proved or failed in the home's update.json (docs/relay.md \"Checking an update\")")
	within := fs.Duration("check-within", defaultCheckWithin, "how long a check waits for the build to serve a desk")
	_ = fs.Parse(joinWatch(args))
	if *home != "" {
		dir = *home
	}
	unitSet := ""
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "unit" {
			unitSet = *unit
		}
	})
	// This home's own gateway (gateway.go): --unit, else what service
	// install recorded, else dun-acp.
	gw := resolveGateway(dir, unitSet, false, thisWorld())
	*unit = gw.Unit
	if *channelFlag != "" && !update.ValidChannel(*channelFlag) {
		return fmt.Errorf("--channel %q: %s", *channelFlag, update.ChannelWords)
	}
	// rc is beta's new name and dev unstable's (update.CanonicalChannel);
	// only "beta" is an old update unit's word for the dev builds.
	oldBetaWord := *channelFlag == update.ChannelBeta
	*channelFlag = update.CanonicalChannel(*channelFlag)
	if *checkAccepts != "" {
		return checkAcceptsCmd(dir, *checkAccepts, *manifestFile, *channelFlag)
	}
	if oldBetaWord && !fromTerminal() && update.OldBetaUnit(dir) {
		// An update unit from before three channels (--channel beta
		// --restart …, as tools/hz/staging's were; no terminal): its beta
		// is the dev builds, unstable now. Typed in a terminal, beta is the
		// release candidates. It follows the channel kept (unstable), and
		// stays marked so, for its next run.
		*channelFlag = ""
	}

	exe, err := buildinfo.SelfExe()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	gw.Exe = exe
	if *prove {
		pctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		return newChecker(gw, *within).run(pctx)
	}
	rs := newRestarter()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if *rollback {
		if err := update.Rollback(exe); err != nil {
			return err
		}
		note(dir, "rolled back %s to the previous build (kept: the one rolled back from, at %s%s); an update timer installs the newest release again on its next run", exe, exe, update.PrevSuffix)
		return rs.after(dir, *mode, *unit)
	}
	if *channelFlag != "" && *channelFlag != update.ChannelRelease && updatable() {
		// Never a channel that can never install: the unstable builds are
		// for some platforms only (Makefile UNSTABLE_TARGETS), and a beta
		// that does not verify is none. (A development build installs
		// nothing anyway: it records the channel, then refuses.)
		u, err := newAcpUpdater(dir, exe, *channelFlag)
		if err == nil {
			err = u.CheckChannel(ctx, *channelFlag)
		}
		if err != nil {
			return fmt.Errorf("channel %s refused: %w", *channelFlag, err)
		}
	}
	if *channelFlag != "" && !*check {
		was := update.ChannelOf(dir, update.ChannelName(exe, dir, version, commit))
		if err := update.SetChannel(dir, *channelFlag); err != nil {
			return err
		}
		if was != *channelFlag {
			note(dir, "following channel %s from now on (was %s)%s", *channelFlag, was, channelWords(*channelFlag))
		}
	}
	// The channel by the release name (docs/notes/build-once-promote.md): a
	// final built as an rc follows release.
	ch := update.ChannelOf(dir, update.ChannelName(exe, dir, version, commit))
	if *channelFlag != "" {
		ch = *channelFlag
	}
	// The managed dun first: a restart onto a new dun-acp may end this
	// process (--restart exit). It follows the gateway's channel.
	updateManaged(ctx, dir, ch, *check)
	// Then each release dun whose Update automatically is on: its own
	// dun update (acpgw.AutoUpdates); --check lists every dun install.
	if *check {
		checkInstalls(ctx, dir)
	} else {
		autoUpdates(ctx, dir)
	}
	u, err := acpUpdater(dir, exe, ch)
	if err != nil {
		return err
	}
	if *check {
		v, newer, err := u.Available(ctx)
		if err != nil {
			return err
		}
		state := "up to date"
		if newer {
			state = "newer: dun-acp update installs it"
		}
		if u.Channel != update.ChannelRelease {
			v = u.Channel + " " + v
		}
		fmt.Printf("this:   %s\nnewest: dun-acp %s (%s; channel %s)\n", versionLine(), v, state, ch)
		return nil
	}
	for {
		// One update at a time in this home: the desk's Update now runs one
		// itself (updates.go startUpdate) while the timer's may be running;
		// the second waits, then finds the first's install the newest.
		unlock, err := fsutil.LockFileContext(ctx, filepath.Join(dir, "update.lock"))
		if err != nil {
			return err
		}
		res, err := u.RunNow(ctx)
		switch {
		case err != nil && !w.on:
			record(dir, "update refused or failed: "+err.Error()) // main prints it
			return err
		case err != nil:
			note(dir, "update refused or failed: %v (again in %s)", err, w.every)
		case res.Named != "":
			note(dir, "dun-acp %s at %s is release %s: the same build, nothing downloaded", u.Current, exe, res.Named)
		case res.Staged:
			note(dir, "installed dun-acp %s over %s at %s (%s); the previous build is at %s", res.To, res.From, exe, installedHow(u.Channel), res.Previous)
			// A gateway that lives in this home is checked after its
			// restart; one that does not (app.dun's updater) is checked by
			// its own start (proof.go).
			ck := newChecker(gw, *within)
			canCheck := ck.canCheck()
			old, _ := readRunning(dir)
			wasRunning := old.PID != 0 && ck.alive(old.PID)
			if err := rs.after(dir, *mode, *unit); err != nil {
				if !w.on {
					return err
				}
				note(dir, "restart: %v", err)
			}
			u.Current, u.Commit = res.To, "" // the new build's commit is in its record
			switch m := rs.resolve(*mode, *unit); {
			case canCheck != nil:
				note(dir, "%v (the gateway's own start checks the new build)", canCheck)
			case m == "none" || m == "exit" || !wasRunning:
				// Not restarted here (or not running): its start checks it.
			default:
				_ = ck.run(ctx)
			}
		default:
			log.Printf("dun-acp: %s is the newest %s", u.Current, newestWord(u.Channel))
		}
		unlock()
		if !w.on {
			return nil
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(w.every):
		}
		// The channel again: dun-acp update --channel may have changed it.
		ch = update.ChannelOf(dir, u.ChannelName())
		u.Channel = ch
		updateManaged(ctx, dir, ch, false)
		autoUpdates(ctx, dir)
	}
}

// fromTerminal: dun-acp update was typed in a terminal, not run by a unit
// or a timer (a variable for the tests).
var fromTerminal = func() bool { return term.IsTerminal(int(os.Stdin.Fd())) }

// channelWords says what following a channel means.
func channelWords(ch string) string {
	rcURL, unstableURL := channelSources()
	switch ch {
	case update.ChannelUnstable:
		return ": unsigned builds of dev that passed CI (" + unstableURL + ")"
	case update.ChannelBeta:
		return ": signed release candidates (" + rcURL + "); the next update installs the newest, even if older than this unstable build"
	}
	return ": the newest signed release; the next update installs it, even if older than this rc or unstable build"
}

// installedHow is how an install on channel ch was checked.
func installedHow(ch string) string {
	if ch == update.ChannelUnstable {
		return "channel unstable: unsigned manifest from the unstable release, sha256 and size matched"
	}
	if ch == update.ChannelBeta {
		return "channel beta: signed rc manifest verified, sha256 matched"
	}
	return "signed manifest verified, sha256 matched"
}

// newestWord is what the newest build of channel ch is called.
func newestWord(ch string) string {
	switch ch {
	case update.ChannelUnstable:
		return "unstable build"
	case update.ChannelBeta:
		return "beta"
	}
	return "release"
}

// acpUpdater is the update of this binary on channel ch, a release's
// (an rc's included) or an unstable build only.
func acpUpdater(dir, exe, ch string) (*update.Updater, error) {
	if !updatable() {
		return nil, fmt.Errorf("this is a development build (%s): it does not update from releases; install a release (install.sh, or make dist's archive)", version)
	}
	return newAcpUpdater(dir, exe, ch)
}

// newAcpUpdater is acpUpdater whatever this build is (what a channel
// switch asks the channel with).
func newAcpUpdater(dir, exe, ch string) (*update.Updater, error) {
	keyFile, manifestURL, allowHTTP := updateSource()
	keys, err := update.ParseKeys(keyFile)
	if err != nil {
		return nil, fmt.Errorf("no release key in this build: %w", err)
	}
	rcURL, unstableURL := channelSources()
	return &update.Updater{
		ManifestURL:  manifestURL,
		Keys:         keys,
		Current:      version,
		Commit:       commit,
		Exe:          exe,
		Home:         dir,
		Platform:     update.Platform(runtime.GOOS, runtime.GOARCH),
		Fetch:        &update.Fetcher{AllowHTTP: allowHTTP},
		Artifact:     "dun-acp",
		KeepPrevious: true,
		Channel:      ch,
		RCURL:        rcURL,
		UnstableURL:  unstableURL,
	}, nil
}

// note logs what update did, to stderr (the journal, under systemd) and to
// update.log in the gateway's home.
func note(dir, format string, args ...any) {
	line := fmt.Sprintf(format, args...)
	log.Printf("dun-acp: %s", line)
	record(dir, line)
}

// record appends line to update.log in the gateway's home.
func record(dir, line string) {
	f, err := os.OpenFile(filepath.Join(dir, "update.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "%s %s\n", time.Now().UTC().Format(time.RFC3339), line)
}

// restarter moves the running gateway onto a new build. Its fields are the
// world it acts on, so a test fakes them.
type restarter struct {
	goos      string
	getenv    func(string) string
	run       func(name string, args ...string) error
	spawn     func(name string, args ...string) error // started and left running, in its own session
	exe       func() (string, error)
	exit      func(code int)
	unitDir   string // systemd user units
	agentsDir string // launchd agents
	uid       int
}

func newRestarter() *restarter {
	home, _ := os.UserHomeDir()
	return &restarter{
		goos:   runtime.GOOS,
		getenv: os.Getenv,
		run: func(name string, args ...string) error {
			out, err := exec.Command(name, args...).CombinedOutput()
			if err != nil {
				return fmt.Errorf("%s %s: %v: %s", name, strings.Join(args, " "), err, strings.TrimSpace(string(out)))
			}
			return nil
		},
		spawn:     spawnDetached,
		exe:       os.Executable,
		exit:      os.Exit,
		unitDir:   userUnitDir(),
		agentsDir: filepath.Join(home, "Library", "LaunchAgents"),
		uid:       os.Getuid(),
	}
}

// serviceName is unit's systemd name (dun-acp → dun-acp.service).
func serviceName(unit string) string {
	if strings.Contains(unit, ".") {
		return unit
	}
	return unit + ".service"
}

// agentLabel is unit's launchd label (dun-acp → com.iodesystems.dun-acp).
func agentLabel(unit string) string {
	if strings.Contains(unit, ".") {
		return unit
	}
	return "com.iodesystems." + unit
}

// resolve picks how to restart for mode auto: the gateway's systemd user
// unit or launchd agent when one is installed; else, when this process
// runs under systemd itself (INVOCATION_ID: dun-acp update --watch as its
// own unit), exit for the unit to restart it; else nothing.
func (r *restarter) resolve(mode, unit string) string {
	if mode != "auto" {
		return mode
	}
	if r.goos == "darwin" {
		if _, err := os.Stat(filepath.Join(r.agentsDir, agentLabel(unit)+".plist")); err == nil {
			return "launchd"
		}
	} else if _, err := os.Stat(filepath.Join(r.unitDir, serviceName(unit))); err == nil {
		return "systemd"
	}
	if r.getenv("INVOCATION_ID") != "" {
		return "exit"
	}
	return "none"
}

// after restarts the gateway onto the build just installed.
func (r *restarter) after(dir, mode, unit string) error {
	switch m := r.resolve(mode, unit); m {
	case "systemd":
		// try-restart: a gateway that is stopped (a disabled unit) stays
		// down; the new build runs when it is started.
		if err := r.run("systemctl", "--user", "try-restart", serviceName(unit)); err != nil {
			return err
		}
		note(dir, "restarted %s if it was running (systemctl --user)", serviceName(unit))
	case "launchd":
		target := fmt.Sprintf("gui/%d/%s", r.uid, agentLabel(unit))
		if err := r.run("launchctl", "kickstart", "-k", target); err != nil {
			return err
		}
		note(dir, "restarted %s (launchctl)", target)
	case "exit":
		note(dir, "exiting %d for the supervisor to start the new build", exitUpdated)
		r.exit(exitUpdated)
	case "none":
		note(dir, "no service to restart: the new build runs at the next start of dun-acp")
	default:
		return errors.New("--restart: auto, systemd, launchd, exit or none")
	}
	return nil
}

// checkAcceptsCmd is dun-acp update --check-accepts NEXT [--manifest
// FILE] [--channel CH]: whether this build's updater would take the build
// NEXT (update.Updater.Accepts), on ch or else the channel this home
// follows (read, not rewritten). FILE+".minisig", when there, is the
// manifest's signature, checked with the key compiled in. It fetches,
// installs and records nothing; refused, it exits 1 (main prints why).
func checkAcceptsCmd(dir, next, manifestFile, ch string) error {
	if ch == "" {
		ch = update.ReadChannel(dir, update.ChannelName("", dir, version, commit))
	}
	u, err := newAcpUpdater(dir, "", ch)
	if err != nil {
		return err
	}
	var body []byte
	var sig string
	if manifestFile != "" {
		if body, err = os.ReadFile(manifestFile); err != nil {
			return err
		}
		if b, err := os.ReadFile(manifestFile + ".minisig"); err == nil {
			sig = string(b)
		}
	}
	if err := u.Accepts(next, body, sig); err != nil {
		return fmt.Errorf("dun-acp %s on channel %s refuses %s: %w", version, ch, next, err)
	}
	fmt.Printf("dun-acp %s on channel %s accepts %s\n", version, ch, next)
	return nil
}
