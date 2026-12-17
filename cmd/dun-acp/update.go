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
	channelFlag := fs.String("channel", "", "follow this channel from now on, kept in update.json for the timer: release (signed releases) or beta (unsigned builds of dev that passed CI: staging; refused where the beta has no build for this platform); with --check, only look at it")
	_ = fs.Parse(joinWatch(args))
	unitSet := false
	fs.Visit(func(f *flag.Flag) { unitSet = unitSet || f.Name == "unit" })
	if u := serviceUnit(dir); !unitSet && u != "" {
		*unit = u // this home's own gateway (service install recorded it), not dun-acp's
	}
	if *channelFlag != "" && !update.ValidChannel(*channelFlag) {
		return fmt.Errorf("--channel %q: release or beta", *channelFlag)
	}

	exe, err := buildinfo.SelfExe()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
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
	if *channelFlag == update.ChannelBeta {
		// Never a channel that can never install: the beta is built for some
		// platforms only (Makefile BETA_TARGETS).
		_, _, allowHTTP := updateSource()
		if err := update.CheckBeta(ctx, &update.Fetcher{AllowHTTP: allowHTTP}, betaSource(), "dun-acp", update.Platform(runtime.GOOS, runtime.GOARCH)); err != nil {
			return fmt.Errorf("channel beta refused: %w", err)
		}
	}
	if *channelFlag != "" && !*check {
		was := update.ChannelOf(dir, channel)
		if err := update.SetChannel(dir, *channelFlag); err != nil {
			return err
		}
		if was != *channelFlag {
			note(dir, "following channel %s from now on (was %s)%s", *channelFlag, was, channelWords(*channelFlag))
		}
	}
	ch := update.ChannelOf(dir, channel)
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
		if u.Channel == update.ChannelBeta {
			v = "beta " + v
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
		case res.Staged:
			how := "signed manifest verified, sha256 matched"
			if u.Channel == update.ChannelBeta {
				how = "channel beta: unsigned manifest from the beta release, sha256 and size matched"
			}
			note(dir, "installed dun-acp %s over %s at %s (%s); the previous build is at %s", res.To, res.From, exe, how, res.Previous)
			if err := rs.after(dir, *mode, *unit); err != nil {
				if !w.on {
					return err
				}
				note(dir, "restart: %v", err)
			}
			u.Current = res.To
		default:
			log.Printf("dun-acp: %s is the newest release", u.Current)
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
		ch = update.ChannelOf(dir, channel)
		u.Channel = ch
		updateManaged(ctx, dir, ch, false)
		autoUpdates(ctx, dir)
	}
}

// channelWords says what following a channel means.
func channelWords(ch string) string {
	if ch == update.ChannelBeta {
		return ": unsigned builds of dev that passed CI (" + betaSource() + ")"
	}
	return ": signed releases; the next update installs the newest, even if older than this beta"
}

// acpUpdater is the update of this binary on channel ch, a release's or a
// beta's build only.
func acpUpdater(dir, exe, ch string) (*update.Updater, error) {
	if !updatable() {
		return nil, fmt.Errorf("this is a development build (%s): it does not update from releases; install a release (install.sh, or make dist's archive)", version)
	}
	keyFile, manifestURL, allowHTTP := updateSource()
	keys, err := update.ParseKeys(keyFile)
	if err != nil {
		return nil, fmt.Errorf("no release key in this build: %w", err)
	}
	return &update.Updater{
		ManifestURL:  manifestURL,
		Keys:         keys,
		Current:      version,
		Exe:          exe,
		Home:         dir,
		Platform:     update.Platform(runtime.GOOS, runtime.GOARCH),
		Fetch:        &update.Fetcher{AllowHTTP: allowHTTP},
		Artifact:     "dun-acp",
		KeepPrevious: true,
		Channel:      ch,
		BetaURL:      betaSource(),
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
