package acpgw

// What may be updated on this host, and how (docs/relay.md "Updating",
// "What the desk is told"): dun-acp itself and every dun detection found,
// each by the way it was installed, and each against the newest build of the
// channel it follows (docs/relay.md "Channels"): release (the newest signed
// release), beta (signed release candidates) or unstable (unsigned builds of
// dev that passed CI); the managed dun follows dun-acp's. Carl 2026-12-11:
// "I'd like for dun-acp upgrade to inform my service of dun upgrade
// opportunity."
//
//	GET  /updates               the answer below (a check runs in the
//	                            background when one is due)
//	POST /updates/check         check now (at most once a minute; the
//	                            other channels too once an install is on
//	                            one)
//	POST /updates/run  {"id"}   update that install now: the managed dun
//	                            with dun-acp's install, a release dun with
//	                            its own dun update, one from before dun
//	                            update with the release installed over it
//	                            (releaseinstall.go); nothing else
//	POST /updates/auto {"id", "on"}  a release dun's "Update automatically"
//	POST /updates/self          dun-acp's update timer, now
//	POST /updates/channel {"id", "channel"}  follow release, beta or unstable (rc and dev: the new names)
//	                            from now on: "self" dun-acp (its update.json,
//	                            then its update timer), a release dun by its
//	                            own dun update --channel; refused where the
//	                            channel has no build for this platform
//
// /agents carries a summary (updates.available) for the side bar's badge.
//
// One rule above the rest: dun-acp puts nothing over a dun that is not a
// release build. A release dun runs its own updater (dun update); one from
// before dun update gets the signed release installed over it, as its own
// daily check would, on a press of Update (or by Update automatically); a
// go install, a source build or Homebrew's is told, never touched.

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/iodesystems/dun/internal/dunconfig"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/iodesystems/dun/internal/dundask"
	"github.com/iodesystems/dun/internal/fsutil"
	"github.com/iodesystems/dun/internal/update"
)

// Updates is what EnableUpdates is given: where releases are, and how
// dun-acp's own update runs on this host (cmd/dun-acp).
type Updates struct {
	Checker *update.Checker
	// Beta and Unstable are those channels' checks (a Checker with Channel
	// beta, the signed rc manifest; unstable, the unsigned one): what an
	// install on that channel is compared with. Beta fetches only when one
	// is on beta; Unstable whenever /updates is asked, to say whether
	// unstable may be chosen here. nil: none is looked at, and those
	// installs say unknown.
	Beta     *update.Checker
	Unstable *update.Checker
	// DunHome is the user's dun home (DUN_HOME, else ~/.dun), whose
	// update.json says the channel the release duns follow.
	DunHome  string
	Platform string
	// Timer says whether dun-acp's update timer is installed, and how
	// often it runs ("every 1h"); nil: not known.
	Timer func() (bool, string)
	// Check is the last check of the build at dun-acp's path (docs/relay.md
	// "Checking an update"), nil for none; Rollback starts dun-acp update
	// --rollback for this gateway; CanRollback says why it cannot run
	// here ("" when it can). nil: not offered.
	Check       func() *SelfCheck
	Rollback    func() error
	CanRollback func() string
	// RunSelf starts dun-acp's update now (the timer's unit); nil: there
	// is no unit to start, and the desk shows the command instead.
	RunSelf func() error
	// Env is what dun update runs with (the detector's: cleanEnv).
	Env []string
	// AskDund asks a running dund to move to exe (build ver) at its next
	// quiet moment, after dun-acp installed a release over a dun
	// (AskDundUpgrade); nil asks none (tests: never the host's dund).
	AskDund func(exe, ver string) bool
	// ran is told of each run of an install's update when it is over and
	// the agents are detected again (tests wait on it).
	ran func(id string, run SelfUpdateRun)
}

// gwUpdates is the gateway's state: the release dun updates running now.
type gwUpdates struct {
	cfg  *Updates
	mu   sync.Mutex
	runs map[string]*SelfUpdateRun // by install id, while running and after
}

// EnableUpdates turns on /updates.
func (s *Server) EnableUpdates(u *Updates) {
	s.dmu.Lock()
	s.upd = &gwUpdates{cfg: u, runs: map[string]*SelfUpdateRun{}}
	s.dmu.Unlock()
}

func (s *Server) updates() *gwUpdates {
	s.dmu.Lock()
	defer s.dmu.Unlock()
	return s.upd
}

// UpdatesAnswer is GET /updates.
type UpdatesAnswer struct {
	Checked *time.Time `json:"checked,omitempty"` // the last check of the release
	Next    *time.Time `json:"next,omitempty"`
	Error   string     `json:"error,omitempty"`   // why there is no (fresh) release info
	Release string     `json:"release,omitempty"` // the newest release's version
	Beta    string     `json:"beta,omitempty"`    // the beta channel's (the newest rc, or a final newer than every rc)
	// Unstable is the newest unstable build's version.
	Unstable string `json:"unstable,omitempty"`
	// NoBeta and NoUnstable are why that channel cannot be chosen here ("no
	// unstable build for darwin/arm64"); "" when it can (or it is not known
	// yet). The beta is built wherever a release is.
	NoBeta     string          `json:"noBeta,omitempty"`
	NoUnstable string          `json:"noUnstable,omitempty"`
	Summary    string          `json:"summary,omitempty"`
	Self       SelfStatus      `json:"self"`
	Installs   []InstallUpdate `json:"installs"`
	Available  int             `json:"available"` // how many have an update the desk may offer
}

// UpdatesSummary is what /agents (and /hosts) carry for the badge.
type UpdatesSummary struct {
	Available int    `json:"available"`
	Release   string `json:"release,omitempty"`
}

// SelfStatus is dun-acp's own.
type SelfStatus struct {
	Current string `json:"current"`
	Latest  string `json:"latest,omitempty"`
	// State: current, available, newer (a development build ahead of the
	// release), unknown.
	State   string `json:"state"`
	Release bool   `json:"release"` // a signed release's build (one that updates itself)
	// Channel is the channel dun-acp update follows: release, beta or
	// unstable (docs/relay.md "Channels").
	Channel string `json:"channel,omitempty"`
	// CanChannel: POST /updates/channel {"id": "self"} switches it (a
	// release's build, an rc's included, or an unstable one, with a home).
	CanChannel bool   `json:"canChannel,omitempty"`
	Auto       bool   `json:"auto"` // the update timer is installed
	Every      string `json:"every,omitempty"`
	// From update.json and update.log, which dun-acp update writes.
	LastCheck *time.Time `json:"lastCheck,omitempty"`
	LastError string     `json:"lastError,omitempty"`
	LastLog   string     `json:"lastLog,omitempty"`
	LastLogAt *time.Time `json:"lastLogAt,omitempty"`
	CanRun    bool       `json:"canRun,omitempty"` // POST /updates/self starts the timer's unit
	Command   string     `json:"command,omitempty"`
	Note      string     `json:"note,omitempty"`
	// Check is the last check of the build at dun-acp's path; CanRollback:
	// POST /updates/rollback puts dun-acp.prev back (else RollbackWhy).
	Check       *SelfCheck `json:"check,omitempty"`
	CanRollback bool       `json:"canRollback,omitempty"`
	RollbackWhy string     `json:"rollbackWhy,omitempty"`
}

// SelfCheck is one check of an installed dun-acp. State: checking, proved,
// failed (Reason).
type SelfCheck struct {
	At      time.Time `json:"at"`
	State   string    `json:"state"`
	Version string    `json:"version,omitempty"`
	Reason  string    `json:"reason,omitempty"`
}

// Origins of a dun install, as the desk is told.
const (
	OriginManaged   = "managed"
	OriginRelease   = "release"
	OriginGoInstall = "go install"
	OriginSource    = "source"
	OriginHomebrew  = "homebrew"
	OriginLauncher  = "launcher"
	OriginUnknown   = "unknown"
)

// InstallUpdate is one dun on the host.
type InstallUpdate struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	Path     string `json:"path,omitempty"`
	Origin   string `json:"origin"`
	Revision string `json:"revision,omitempty"` // a source build's commit
	Modified bool   `json:"modified,omitempty"` // … with changes not committed
	SrcDir   string `json:"srcDir,omitempty"`
	Current  string `json:"current,omitempty"`
	Latest   string `json:"latest,omitempty"`
	// State: current, available, newer, unknown (can't tell), source,
	// against the newest build of Channel.
	State string `json:"state"`
	// Channel is the channel it follows: release, beta or unstable (the
	// managed dun follows the gateway's).
	Channel string `json:"channel,omitempty"`
	// CanChannel: POST /updates/channel switches it (a release dun with dun
	// update; the managed dun follows dun-acp's, and is not switched alone).
	CanChannel bool `json:"canChannel,omitempty"`
	// Action is what POST /updates/run does for it: "install" (the managed
	// dun, dun-acp's install) or "self-update" (dun update); "" none.
	Action  string `json:"action,omitempty"`
	Command string `json:"command,omitempty"` // what to run by hand
	Note    string `json:"note,omitempty"`
	// Update automatically (a release dun only): the timer runs dun update.
	AutoEligible bool           `json:"autoEligible,omitempty"`
	Auto         bool           `json:"auto,omitempty"`
	Run          *SelfUpdateRun `json:"run,omitempty"` // running, or the last result
}

// SelfUpdateRun is one run of an install's update.
type SelfUpdateRun struct {
	At    time.Time `json:"at"`
	State string    `json:"state"` // running, done (updated), current (nothing newer), failed
	From  string    `json:"from,omitempty"`
	To    string    `json:"to,omitempty"`
	Error string    `json:"error,omitempty"`
	Note  string    `json:"note,omitempty"`
	Auto  bool      `json:"auto,omitempty"` // run by the timer
	Done  int64     `json:"done,omitempty"` // the managed install's bytes
	Total int64     `json:"total,omitempty"`
	// Prev is where the build a release install replaced was kept
	// (<path>.prev), for one dun-acp installed over a dun.
	Prev string `json:"prev,omitempty"`
	// Channel is the channel the run looked at: "current" is that
	// channel's newest.
	Channel string `json:"channel,omitempty"`
}

// DunUpdateSince is the first dun release with dun update (cmd/dun
// updatecmd.go). An older release dun updates itself at its TUI's daily
// check only; the desk says so instead of offering a button.
const DunUpdateSince = "v0.20.0"

// hasDunUpdate: a release dun at version has dun update.
func hasDunUpdate(version string) bool {
	return update.Compare(version, DunUpdateSince) != "available"
}

// dunModule is where go install finds dun.
const dunModule = "github.com/iodesystems/dun"

// classify's answers, by file (path, size, mtime): /agents asks often.
var (
	classMu    sync.Mutex
	classCache = map[string]classified{}
)

type classified struct {
	origin string
	o      update.Origin
}

// classify says where the dun at path came from (without running it).
func classify(r Detected) (origin string, o update.Origin) {
	if r.Source == SourceManaged {
		return OriginManaged, o
	}
	p := r.Path
	if st := fileState(p); st != "" {
		key := p + "\x00" + st
		classMu.Lock()
		c, ok := classCache[key]
		classMu.Unlock()
		if ok {
			return c.origin, c.o
		}
		defer func() {
			classMu.Lock()
			if len(classCache) > 256 {
				clear(classCache)
			}
			classCache[key] = classified{origin, o}
			classMu.Unlock()
		}()
	}
	if strings.Contains(p, "/Cellar/") || strings.HasPrefix(p, "/opt/homebrew/") || strings.HasPrefix(p, "/home/linuxbrew/") {
		return OriginHomebrew, o
	}
	if update.IsLauncher(p) {
		return OriginLauncher, o
	}
	o, err := update.OfFile(p)
	switch {
	case err != nil:
		return OriginUnknown, o
	case o.Kind == update.Release:
		return OriginRelease, o
	case o.SrcDir != "" || o.Kind == update.Checkout:
		return OriginSource, o
	case o.Kind == update.GoInstall:
		return OriginGoInstall, o
	}
	return OriginUnknown, o
}

// installChannel is the channel row r's dun follows: the managed dun the
// gateway's (Managed.channel: update.json in its home, else the gateway
// build's); any other what dun update follows (cmd/dun updatecmd.go): the
// channel dun's update.json in dunHome records (dun update --channel; read,
// never rewritten: it is that dun's), else its build's own
// (update.BuildChannel). A dun from before three channels knows no rc
// channel: its "beta" is unstable (update.ReadChannel reads it so), and
// its rc builds follow release.
func installChannel(r Detected, m *Managed, dunHome string) string {
	if r.Source == SourceManaged && m != nil {
		return m.channel()
	}
	// By the release name: the record beside the install, else update.json
	// (docs/notes/build-once-promote.md).
	name := update.ChannelName(r.Path, dunHome, r.Version, "")
	ch := update.BuildChannel(name)
	if dunHome != "" {
		ch = update.ReadChannel(dunHome, name)
	}
	if ch == update.ChannelBeta && !threeChannels(r.Version) {
		ch = update.ChannelRelease
	}
	return ch
}

// ThreeChannelsSince is the first dun release whose dun update knows three
// channels (release, beta = rcs, unstable = dev builds). Before it, its
// --channel took release or beta, and beta named the dev builds.
const ThreeChannelsSince = "v0.26.0-rc.2"

// threeChannels: the dun at version has a dun update that knows three
// channels: an unstable build of now (vX.Y.Z-dev.N), or a release or rc of
// ThreeChannelsSince or later (v0.26.0-rc.1 predates them; rc.2 has them).
func threeChannels(version string) bool {
	if update.IsUnstable(version) {
		return !update.IsLegacyUnstable(version)
	}
	return update.Compare(version, ThreeChannelsSince) != "available"
}

// dunChannelArg is dun update's --channel for a switch of the dun at
// version to channel: the word its dun update knows it by (before three
// channels, "beta" for unstable), or why it cannot be switched there.
func dunChannelArg(version, channel string) (string, error) {
	if threeChannels(version) {
		return channel, nil
	}
	switch channel {
	case update.ChannelUnstable:
		return "beta", nil
	case update.ChannelBeta:
		return "", fmt.Errorf("this dun (%s) predates the beta channel of release candidates: update it, then switch", version)
	}
	return channel, nil
}

// DunHomeOf is the dun home dun finds with env: DUN_HOME, else ~/.dun.
func DunHomeOf(env []string) string {
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, "DUN_HOME="); ok && v != "" {
			return v
		}
	}
	if h, err := os.UserHomeDir(); err == nil {
		return filepath.Join(h, ".dun")
	}
	return ""
}

// installUpdate is row r's update, on channel, against latest (that
// channel's dun; "" when there is no verified info). canInstall: the
// gateway can install a release over a release dun without dun update
// (releaseinstall.go).
func installUpdate(r Detected, channel, latest string, auto map[string]AutoInstall, canInstall bool) InstallUpdate {
	origin, o := classify(r)
	cur := r.Version
	if cur == "" && o.Version != "(devel)" {
		cur = o.Version
	}
	if channel == "" {
		channel = update.ChannelRelease
	}
	u := InstallUpdate{ID: r.ID, Label: r.Label, Path: r.Path, Origin: origin, Current: cur, Latest: latest,
		Revision: o.Revision, Modified: o.Modified, SrcDir: o.SrcDir, Channel: channel}
	u.State = update.Compare(cur, latest)
	running := "Running sessions keep the version they started on; new sessions start on the new one."
	switch {
	case origin == OriginManaged:
		u.Note = "Installed by dun-acp: it follows dun-acp's channel (" + channel + ") and updates with dun-acp's update."
		u.Action = "install"
	case origin == OriginRelease && channel == update.ChannelUnstable:
		// dun update follows the channel dun's update.json records; an
		// unstable build is never moved to a release unless switched back.
		u.CanChannel = hasDunUpdate(cur)
		u.Action = "self-update"
		u.Command = r.Path + " update"
		u.Note = "On channel unstable: Update runs its own updater (dun update), which installs the newest unstable build."
	case origin == OriginRelease:
		u.AutoEligible = true
		u.Auto = auto[r.ID].On
		switch {
		case hasDunUpdate(cur):
			u.CanChannel = true
			u.Action = "self-update"
			u.Command = r.Path + " update"
			u.Note = "A release install: Update runs its own updater (dun update)."
			if channel == update.ChannelBeta {
				u.Note = "On channel beta: Update runs its own updater (dun update), which installs the newest release candidate."
			}
		case canInstall:
			u.Action = ActionReleaseInstall
			u.Note = "A release install from before dun update: Update has dun-acp install the newest signed release over it, checked as dun-acp's own install is (the old one kept as " + filepath.Base(r.Path) + update.PrevSuffix + ")."
		default:
			u.Note = "This dun has no dun update (added in " + DunUpdateSince + "): it installs a new release at its own daily check when its TUI starts, or install it again."
			u.Command = "dun"
		}
	case origin == OriginGoInstall:
		mod := o.Module
		if mod == "" {
			mod = dunModule
		}
		v := latest
		if v == "" {
			v = "latest"
		}
		u.Command = "go install " + mod + "/cmd/dun@" + v
		u.Note = "Installed with go install: run the command to update it."
	case origin == OriginSource:
		u.State = "source"
		rev := o.Revision
		if rev == "" {
			rev = "a checkout"
		}
		if o.Modified {
			rev += ", modified"
		}
		u.Note = "Built from source (" + rev + "): pull and rebuild."
		if o.SrcDir != "" {
			u.Command = "cd " + o.SrcDir + " && git pull && make install"
		}
	case origin == OriginLauncher:
		u.State = "source"
		u.Note = "The launcher: it rebuilds dun from its checkout at each start."
	case origin == OriginHomebrew:
		u.Command = "brew upgrade dun"
		u.Note = "Installed with Homebrew (likely): update it with brew."
	default:
		u.Note = "Update it the way you installed it."
	}
	if u.State == "available" && (u.Action != "" || u.Command != "") {
		u.Note += " " + running
	}
	if latest == "" && u.State != "source" {
		u.State = "unknown"
	}
	return u
}

// InstallUpdates is each dun among rows against the newest dun of the
// channel it follows (latestOn; m is the managed dun, nil for none), with
// home's settings: what dun-acp update --check prints.
func InstallUpdates(rows []Detected, m *Managed, latestOn func(channel string) string, home string) []InstallUpdate {
	st := loadUpdateSettings(home)
	var out []InstallUpdate
	for _, r := range rows {
		if r.Kind == "dun" && r.Path != "" && r.OK() {
			ch := installChannel(r, m, DunHomeOf(os.Environ()))
			out = append(out, installUpdate(r, ch, latestOn(ch), st.Auto, false))
		}
	}
	return out
}

// updatesAnswer is GET /updates' answer, from the last check (and a check
// in the background when one is due).
func (s *Server) updatesAnswer(ctx context.Context) (UpdatesAnswer, bool) {
	g := s.updates()
	if g == nil {
		return UpdatesAnswer{}, false
	}
	g.cfg.Checker.Kick()
	c := g.cfg.Checker.Last()
	ans := UpdatesAnswer{Installs: []InstallUpdate{}}
	if !c.At.IsZero() {
		at := c.At
		ans.Checked = &at
	}
	if !c.Next.IsZero() {
		n := c.Next
		ans.Next = &n
	}
	if c.Err != nil {
		ans.Error = c.Err.Error()
	}
	var latestDun, latestAcp string
	if m := c.Manifest; m != nil {
		ans.Release, ans.Summary = m.Version, m.Summary
		latestDun, latestAcp = artifactVersion(m, "dun", g.cfg.Platform), artifactVersion(m, "dun-acp", g.cfg.Platform)
	} else if ans.Error == "" {
		ans.Error = "not checked yet"
	}
	// The other channels': what an install on one is compared with, and
	// whether it may be chosen here (the unstable builds are for some
	// platforms only). Unstable is looked at always, beta only once
	// something follows it (or a check of it was made).
	var unstableDun, unstableAcp string
	if g.cfg.Unstable != nil {
		g.cfg.Unstable.Kick()
		if m := g.cfg.Unstable.Last().Manifest; m != nil {
			ans.Unstable = m.Version
			unstableDun, unstableAcp = artifactVersion(m, "dun", g.cfg.Platform), artifactVersion(m, "dun-acp", g.cfg.Platform)
			if err := update.NoBuildFor(m, update.ChannelUnstable, "dun-acp", g.cfg.Platform); err != nil {
				ans.NoUnstable = err.Error()
			} else if err := update.NoBuildFor(m, update.ChannelUnstable, "dun", g.cfg.Platform); err != nil {
				ans.NoUnstable = err.Error()
			}
		}
	}
	var betaDun, betaAcp string
	betaKicked := false
	beta := func() {
		if g.cfg.Beta == nil || betaKicked {
			return
		}
		betaKicked = true
		g.cfg.Beta.Kick()
	}
	betaLast := func() {
		if g.cfg.Beta == nil {
			return
		}
		if m := g.cfg.Beta.Last().Manifest; m != nil {
			ans.Beta = m.Version
			betaDun, betaAcp = artifactVersion(m, "dun", g.cfg.Platform), artifactVersion(m, "dun-acp", g.cfg.Platform)
			ans.NoBeta = ""
			if err := update.NoBuildFor(m, update.ChannelBeta, "dun-acp", g.cfg.Platform); err != nil {
				ans.NoBeta = err.Error()
			}
		}
	}
	s.dmu.Lock()
	managed := s.managed
	s.dmu.Unlock()
	rows, _, _ := s.detected(ctx)
	// A dun whose probe failed transiently (it did not answer in time on a
	// busy box) keeps its row, at the version its last answer said; the
	// next background look probes it again.
	rows = slices.Clone(rows)
	for i, r := range rows {
		if unanswered(r) {
			rows[i].Version = r.last
		}
	}
	selfCh := s.selfChannel()
	channels := make([]string, len(rows))
	for i, r := range rows {
		if r.Kind == "dun" && r.Path != "" {
			channels[i] = installChannel(r, managed, g.cfg.DunHome)
		}
		if channels[i] == update.ChannelBeta {
			beta()
		}
	}
	if selfCh == update.ChannelBeta {
		beta()
	}
	betaLast()
	ans.Self = s.selfStatus(g, func(ch string) string {
		switch ch {
		case update.ChannelBeta:
			return betaAcp
		case update.ChannelUnstable:
			return unstableAcp
		}
		return latestAcp
	})
	settings := loadUpdateSettings(s.Home)
	hidden := HiddenAgents(s.Home)
	for i, r := range rows {
		if r.Kind != "dun" || r.Path == "" || (!r.OK() && r.Source != SourceManaged && !unanswered(r)) {
			continue
		}
		if hidden[r.ID] {
			continue // turned off on this host (docs/dun-acp.md "A window per host"): not offered an update, and not counted
		}
		ch, latest := channels[i], latestDun
		switch ch {
		case update.ChannelBeta:
			latest = betaDun
		case update.ChannelUnstable:
			latest = unstableDun
		}
		u := installUpdate(r, ch, latest, settings.Auto, s.managed.canInstallRelease())
		if unanswered(r) {
			u.Note = "Not answering (" + r.Error + "): " + r.last + " is its last known version. " + u.Note
		}
		g.mu.Lock()
		if run := g.runs[r.ID]; run != nil {
			c := *run
			u.Run = &c
		}
		g.mu.Unlock()
		if u.Run == nil {
			if a, ok := settings.Auto[r.ID]; ok && a.Last != nil {
				u.Run = a.Last
			}
		}
		if u.Origin == OriginManaged {
			var in InstallStatus
			s.dmu.Lock()
			if s.det != nil {
				in = s.det.install
			}
			s.dmu.Unlock()
			if in.State != "" {
				st := in.State
				if st == "done" && in.Version == r.Version {
					st = "current"
				}
				u.Run = &SelfUpdateRun{At: in.At, State: st, To: in.Version, Error: in.Error, Done: in.Done, Total: in.Total, Channel: ch}
			}
		}
		ans.Installs = append(ans.Installs, u)
	}
	for _, u := range ans.Installs {
		if u.State == "available" && (u.Action != "" || u.Command != "") {
			ans.Available++
		}
	}
	if ans.Self.State == "available" {
		ans.Available++
	}
	return ans, true
}

// unanswered reports whether r is a row whose probe failed transiently
// after an earlier answer: its row stays, at that answer's version.
func unanswered(r Detected) bool { return !r.OK() && r.transient && r.last != "" }

// artifactVersion is m's version of name for plat, "" when it has none.
func artifactVersion(m *update.Manifest, name, plat string) string {
	if a, _, ok := m.File(name, plat); ok {
		return a.Version
	}
	return ""
}

// selfStatus is dun-acp's own update state, against latestOn(its channel):
// the newest dun-acp of that channel.
func (s *Server) selfStatus(g *gwUpdates, latestOn func(channel string) string) SelfStatus {
	st := SelfStatus{Current: s.Version, Release: s.Release}
	if g.cfg.Timer != nil {
		st.Auto, st.Every = g.cfg.Timer()
	}
	if s.Home != "" {
		us := update.LoadState(update.StateFile(s.Home))
		if !us.Checked.IsZero() {
			t := us.Checked
			st.LastCheck = &t
		}
		st.LastError = us.Error
		if at, line := lastLogLine(filepath.Join(s.Home, "update.log")); line != "" {
			st.LastLog = line
			if !at.IsZero() {
				st.LastLogAt = &at
			}
		}
	}
	if g.cfg.Check != nil {
		st.Check = g.cfg.Check()
	}
	if g.cfg.CanRollback != nil {
		st.RollbackWhy = g.cfg.CanRollback()
		st.CanRollback = st.RollbackWhy == "" && g.cfg.Rollback != nil
	}
	st.Channel = s.selfChannel()
	st.Latest = latestOn(st.Channel)
	updatable := s.Release || update.IsUnstable(s.Version)
	st.CanChannel = s.Home != "" && updatable
	st.State = update.Compare(s.Version, st.Latest)
	switch {
	case st.Channel == update.ChannelUnstable && updatable:
		// Against the newest unstable build, which the update timer
		// installs.
		st.Note = "Channel unstable: CI's unsigned build of each dev that passed; the update timer installs the newest. dun-acp update --channel release goes back to releases."
		st.CanRun = st.Auto && g.cfg.RunSelf != nil
		if !st.Auto {
			st.Command = "dun-acp update"
		}
	case st.Channel == update.ChannelBeta && s.Release:
		st.Note = "Channel beta: signed release candidates; the update timer installs the newest. dun-acp update --channel release goes back to releases."
		st.CanRun = st.Auto && g.cfg.RunSelf != nil
		if !st.Auto {
			st.Command = "dun-acp update"
		}
	case !s.Release:
		st.Note = "A development build: it does not update itself from releases."
		if st.State == "available" {
			st.State = "unknown" // nothing to offer it
		}
	case st.Auto:
		st.Note = "Updates automatically: the update timer installs a new release and restarts dun-acp."
		st.CanRun = g.cfg.RunSelf != nil
	default:
		st.Note = "No update timer: run the command, or dun-acp service install --update-timer."
		st.Command = "dun-acp update"
	}
	return st
}

// selfChannel is the channel dun-acp follows: its update.json's, else its
// build's own.
func (s *Server) selfChannel() string {
	name := s.Version
	if s.ChannelName != nil {
		name = s.ChannelName()
	}
	if s.Home == "" {
		return update.BuildChannel(name)
	}
	return update.ChannelOf(s.Home, name)
}

// lastLogLine is update.log's last line and its time.
func lastLogLine(path string) (time.Time, string) {
	f, err := os.Open(path)
	if err != nil {
		return time.Time{}, ""
	}
	defer f.Close()
	if fi, err := f.Stat(); err == nil && fi.Size() > 64<<10 {
		_, _ = f.Seek(fi.Size()-64<<10, io.SeekStart)
	}
	var last string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if t := strings.TrimSpace(sc.Text()); t != "" {
			last = t
		}
	}
	ts, rest, ok := strings.Cut(last, " ")
	if t, err := time.Parse(time.RFC3339, ts); ok && err == nil {
		return t, rest
	}
	return time.Time{}, last
}

// updatesSummary is /agents' line for the badge; nil with updates off.
func (s *Server) updatesSummary(ctx context.Context) *UpdatesSummary {
	ans, on := s.updatesAnswer(ctx)
	if !on {
		return nil
	}
	return &UpdatesSummary{Available: ans.Available, Release: ans.Release}
}

func (s *Server) serveUpdates(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.gate(w, r); !ok {
		return
	}
	ans, on := s.updatesAnswer(r.Context())
	if !on {
		http.Error(w, "update checks are off on this gateway", http.StatusNotFound)
		return
	}
	writeJSON(w, http.StatusOK, ans)
}

func (s *Server) serveUpdatesAction(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.gate(w, r); !ok {
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "POST", http.StatusMethodNotAllowed)
		return
	}
	if s.updates() == nil {
		http.Error(w, "update checks are off on this gateway", http.StatusNotFound)
		return
	}
	var body updateAct
	b, _ := io.ReadAll(io.LimitReader(r.Body, 4096))
	if len(bytes.TrimSpace(b)) > 0 && json.Unmarshal(b, &body) != nil {
		http.Error(w, "a JSON object", http.StatusBadRequest)
		return
	}
	act := strings.TrimPrefix(r.URL.Path, "/updates/")
	if !slices.Contains(updateActs, act) {
		http.NotFound(w, r)
		return
	}
	ans, e := s.updatesDo(r.Context(), act, body)
	if e != nil {
		e.write(w)
		return
	}
	writeJSON(w, http.StatusOK, ans)
}

// updateActs are POST /updates/<act>'s acts, each a mutation too
// (apiops.go).
var updateActs = []string{"check", "run", "channel", "auto", "self", "rollback"}

// updateAct is an act's body: id (an install, or "self") for run,
// channel and auto; channel's channel; auto's on.
type updateAct struct {
	ID      string `json:"id,omitempty"`
	On      bool   `json:"on,omitempty"`
	Channel string `json:"channel,omitempty"`
}

// updatesDo does act, then answers what GET /updates answers.
func (s *Server) updatesDo(ctx context.Context, act string, body updateAct) (UpdatesAnswer, *opErr) {
	g := s.updates()
	if g == nil {
		return UpdatesAnswer{}, &opErr{http.StatusNotFound, "update checks are off on this gateway"}
	}
	switch act {
	case "check":
		g.cfg.Checker.Force(ctx)
		for _, c := range []*update.Checker{g.cfg.Beta, g.cfg.Unstable} {
			if c != nil && (c != g.cfg.Beta || s.anyOnBeta(ctx)) {
				c.Force(ctx)
			}
		}
	case "run":
		if err := s.runUpdate(ctx, body.ID); err != nil {
			return UpdatesAnswer{}, &opErr{http.StatusConflict, err.Error()}
		}
	case "channel":
		if err := s.setChannel(ctx, body.ID, body.Channel); err != nil {
			return UpdatesAnswer{}, &opErr{http.StatusConflict, err.Error()}
		}
	case "auto":
		if err := s.setAuto(ctx, body.ID, body.On); err != nil {
			return UpdatesAnswer{}, &opErr{http.StatusBadRequest, err.Error()}
		}
	case "self":
		if g.cfg.RunSelf == nil {
			return UpdatesAnswer{}, &opErr{http.StatusConflict, "no update timer to start here: run dun-acp update"}
		}
		if err := g.cfg.RunSelf(); err != nil {
			return UpdatesAnswer{}, &opErr{http.StatusInternalServerError, err.Error()}
		}
	case "rollback":
		// dun-acp.prev back, and a restart: the desk's Roll back after a
		// failed check (docs/relay.md "Checking an update").
		if g.cfg.Rollback == nil {
			return UpdatesAnswer{}, &opErr{http.StatusConflict, "no rollback here: dun-acp update --rollback"}
		}
		if g.cfg.CanRollback != nil {
			if why := g.cfg.CanRollback(); why != "" {
				return UpdatesAnswer{}, &opErr{http.StatusConflict, why}
			}
		}
		if err := g.cfg.Rollback(); err != nil {
			return UpdatesAnswer{}, &opErr{http.StatusInternalServerError, err.Error()}
		}
		recordUpdateLog(s.Home, "rolling back to the previous build, from the desk")
	default:
		return UpdatesAnswer{}, &opErr{http.StatusNotFound, "no update act " + act}
	}
	ans, _ := s.updatesAnswer(ctx)
	return ans, nil
}

// setChannel has install id ("self": dun-acp) follow channel from now on.
// A switch is refused when the channel has no build for this platform
// (unstable's are for some only), or its newest is not known. dun-acp's is
// recorded in its update.json (as dun-acp update --channel records it),
// then its update timer runs (when installed), which installs that
// channel's newest: on a more stable channel even below the build it runs.
// A release dun's is its own dun update --channel, run as Update runs it.
func (s *Server) setChannel(ctx context.Context, id, channel string) error {
	g := s.updates()
	if !update.ValidChannel(channel) {
		return fmt.Errorf("channel %q: %s", channel, update.ChannelWords)
	}
	channel = update.CanonicalChannel(channel) // dev, rc: the new names
	if c := map[string]*update.Checker{update.ChannelBeta: g.cfg.Beta, update.ChannelUnstable: g.cfg.Unstable}[channel]; channel != update.ChannelRelease {
		if c == nil {
			return fmt.Errorf("this gateway has no %s channel", channel)
		}
		m := c.Get(ctx).Manifest
		if m == nil {
			err := c.Last().Err
			if err == nil {
				err = errors.New("not checked yet")
			}
			return fmt.Errorf("no %s info: %w", channel, err)
		}
		artifact := "dun"
		if id == "self" {
			artifact = "dun-acp"
		}
		if err := update.NoBuildFor(m, channel, artifact, g.cfg.Platform); err != nil {
			return err
		}
	}
	if id == "self" {
		st := s.selfStatus(g, func(string) string { return "" })
		if !st.CanChannel {
			return errors.New("dun-acp is a development build: it follows no channel")
		}
		if st.Channel == channel {
			return nil
		}
		if err := update.SetChannel(s.Home, channel); err != nil {
			return err
		}
		recordUpdateLog(s.Home, fmt.Sprintf("following channel %s from now on (was %s), from the desk", channel, st.Channel))
		if g.cfg.RunSelf != nil && st.Auto {
			return g.cfg.RunSelf()
		}
		return nil
	}
	u, err := s.findInstall(ctx, id)
	if err != nil {
		return err
	}
	if u.Origin == OriginManaged {
		return errors.New("the managed dun follows dun-acp's channel: switch dun-acp's")
	}
	if !u.CanChannel {
		return fmt.Errorf("dun-acp does not switch %s (%s): %s", u.Label, u.Origin, u.Note)
	}
	if _, err := dunChannelArg(u.Current, channel); err != nil {
		return err
	}
	return s.startDunUpdate(u, false, channel)
}

// anyOnBeta: dun-acp or a dun on this host follows the beta channel.
func (s *Server) anyOnBeta(ctx context.Context) bool {
	if s.selfChannel() == update.ChannelBeta {
		return true
	}
	s.dmu.Lock()
	managed := s.managed
	s.dmu.Unlock()
	g := s.updates()
	rows, _, _ := s.detected(ctx)
	for _, r := range rows {
		if r.Kind == "dun" && r.Path != "" && installChannel(r, managed, g.cfg.DunHome) == update.ChannelBeta {
			return true
		}
	}
	return false
}

// findInstall is id's row in the last /updates computation.
func (s *Server) findInstall(ctx context.Context, id string) (InstallUpdate, error) {
	ans, _ := s.updatesAnswer(ctx)
	for _, u := range ans.Installs {
		if u.ID == id {
			return u, nil
		}
	}
	return InstallUpdate{}, fmt.Errorf("%w: %q", ErrNoSuchAgent, id)
}

// runUpdate updates install id now, as its origin allows.
func (s *Server) runUpdate(ctx context.Context, id string) error {
	u, err := s.findInstall(ctx, id)
	if err != nil {
		return err
	}
	switch u.Action {
	case "install":
		return s.startInstall()
	case "self-update":
		return s.startDunUpdate(u, false, "")
	case ActionReleaseInstall:
		return s.startReleaseInstall(u)
	}
	if u.Command != "" {
		return fmt.Errorf("dun-acp does not update %s (%s): run %s", u.Label, u.Origin, u.Command)
	}
	return fmt.Errorf("dun-acp does not update %s (%s): %s", u.Label, u.Origin, u.Note)
}

// startReleaseInstall installs the release over a release dun without dun
// update (releaseinstall.go), in the background, after the checks that
// need no download: a refusal is the press's answer.
func (s *Server) startReleaseInstall(u InstallUpdate) error {
	g := s.updates()
	r, ok := s.describe(u.ID)
	if !ok || r.Found == "" {
		return fmt.Errorf("%w: %q", ErrNoSuchAgent, u.ID)
	}
	if _, _, err := s.managed.replaceTarget(r.Found); err != nil {
		return err
	}
	g.mu.Lock()
	if run := g.runs[u.ID]; run != nil && run.State == "running" {
		g.mu.Unlock()
		return errors.New("an update of it is already running")
	}
	g.runs[u.ID] = &SelfUpdateRun{At: time.Now().UTC(), State: "running", From: u.Current, Channel: u.Channel}
	g.mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
		defer cancel()
		progress := func(done, total int64) {
			g.mu.Lock()
			if run := g.runs[u.ID]; run != nil {
				run.Done, run.Total = done, total
			}
			g.mu.Unlock()
		}
		res, err := s.managed.ReplaceRelease(ctx, r.Found, u.Current, progress)
		if err == nil && res.Staged {
			// What it put there is known: a probe that does not answer
			// in time shows the row at it, not at the old file's version.
			if rec, ok := update.ReadInstalled(r.Path); ok {
				s.dmu.Lock()
				if s.det != nil {
					s.det.d.Installed(r.Path, rec.Build)
				}
				s.dmu.Unlock()
			}
		}
		run := releaseRun(res, err, u.Current)
		run.At, run.Channel = time.Now().UTC(), update.ChannelRelease
		if run.State == "done" && g.cfg.AskDund != nil && g.cfg.AskDund(u.Path, run.To) {
			run.Note += "; dund moves to it at its next quiet moment"
		}
		line := fmt.Sprintf("release install %s (%s): %s", u.ID, u.Path, describeRun(run))
		s.Logf("dun-acp: %s", line)
		recordUpdateLog(s.Home, line)
		_ = saveLastRun(s.Home, u.ID, u.Path, run)
		g.mu.Lock()
		g.runs[u.ID] = &run
		g.mu.Unlock()
		s.RefreshAgents(ctx, LookAnswer) // the new version, for new sessions
		if g.cfg.ran != nil {
			g.cfg.ran(u.ID, run)
		}
	}()
	return nil
}

// startDunUpdate runs dun update for a release dun, in the background;
// with channel, dun update --channel channel (that channel from now on).
func (s *Server) startDunUpdate(u InstallUpdate, auto bool, channel string) error {
	g := s.updates()
	g.mu.Lock()
	if r := g.runs[u.ID]; r != nil && r.State == "running" {
		g.mu.Unlock()
		return errors.New("an update of it is already running")
	}
	runCh := u.Channel
	if channel != "" {
		runCh = channel
	}
	g.runs[u.ID] = &SelfUpdateRun{At: time.Now().UTC(), State: "running", From: u.Current, Auto: auto, Channel: runCh}
	g.mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
		defer cancel()
		var extra []string
		if channel != "" {
			arg, _ := dunChannelArg(u.Current, channel) // setChannel refused what it cannot say
			extra = []string{"--channel", arg}
		}
		run := RunDunUpdate(ctx, u.Path, g.cfg.Env, extra...)
		run.Auto = auto
		if run.Channel == "beta" && !threeChannels(u.Current) {
			run.Channel = update.ChannelUnstable // its word for the dev builds
		}
		if run.Channel == "" {
			run.Channel = runCh
		}
		if run.State == "failed" && strings.HasPrefix(run.Error, "not a release build") && update.IsUnstable(u.Current) {
			run.Error = "this unstable build's dun update predates updating an unstable build: install the newest unstable build again"
		}
		if run.From == "" {
			run.From = u.Current
		}
		s.Logf("dun-acp: dun update for %s (%s): %s", u.ID, u.Path, describeRun(run))
		recordUpdateLog(s.Home, fmt.Sprintf("dun update %s (%s): %s", u.ID, u.Path, describeRun(run)))
		_ = saveLastRun(s.Home, u.ID, u.Path, run)
		g.mu.Lock()
		g.runs[u.ID] = &run
		g.mu.Unlock()
		s.RefreshAgents(ctx, LookAnswer) // the new version, for new sessions
		if g.cfg.ran != nil {
			g.cfg.ran(u.ID, run)
		}
	}()
	return nil
}

func describeRun(r SelfUpdateRun) string {
	switch r.State {
	case "done":
		return fmt.Sprintf("updated %s to %s", r.From, r.To)
	case "current":
		switch r.Channel {
		case update.ChannelBeta:
			return r.From + " is the newest beta"
		case update.ChannelUnstable:
			return r.From + " is the newest unstable build"
		}
		return r.From + " is the newest release"
	}
	return "failed: " + r.Error
}

// RunDunUpdate is dun's own updater for the release dun at path: `path
// update --json` (cmd/dun updatecmd.go) with extra (--channel X), as the
// user, with env.
func RunDunUpdate(ctx context.Context, path string, env []string, extra ...string) SelfUpdateRun {
	run := SelfUpdateRun{At: time.Now().UTC()}
	cmd := exec.CommandContext(ctx, path, append(append([]string{"update"}, extra...), "--json")...)
	cmd.Env = env
	cmd.Stdin = nil
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	var res struct {
		Current string `json:"current"`
		Updated bool   `json:"updated"`
		To      string `json:"to"`
		Note    string `json:"note"`
		How     string `json:"how"`
		Error   string `json:"error"`
		Channel string `json:"channel"`
	}
	if jerr := json.Unmarshal(stdout.Bytes(), &res); jerr != nil {
		why := strings.TrimSpace(stderr.String())
		if strings.Contains(why, `unknown command "update"`) {
			why = "this dun has no dun update (added in " + DunUpdateSince + ")"
		} else if strings.Contains(why, `unknown argument "--channel"`) {
			why = "this dun's dun update has no --channel: update it first, then switch"
		}
		if why == "" && err != nil {
			why = err.Error()
		}
		if why == "" {
			why = "dun update did not answer in JSON"
		}
		run.State, run.Error = "failed", clipTo(lastLine(why), 300)
		return run
	}
	run.From, run.Note, run.Channel = res.Current, res.Note, res.Channel
	switch {
	case res.Error != "":
		run.State, run.Error = "failed", res.Error
	case res.How != "":
		run.State, run.Error = "failed", "not a release build: "+res.How
	case res.Updated:
		run.State, run.To = "done", res.To
	default:
		run.State = "current"
	}
	return run
}

// recordUpdateLog appends a line to update.log, as dun-acp update does.
func recordUpdateLog(home, line string) {
	if home == "" {
		return
	}
	f, err := os.OpenFile(filepath.Join(home, "update.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "%s %s\n", time.Now().UTC().Format(time.RFC3339), line)
}

// ---- Update automatically (a release dun): updates-settings.json

// updatesFile is the per-install settings in the gateway's home.
const updatesFile = "updates-settings.json"

type updateSettings struct {
	Auto map[string]AutoInstall `json:"auto,omitempty"`
}

// AutoInstall is one install's setting, by its stable id: the file it was
// (the timer runs nothing at another path), whether it is on, and its last
// run.
type AutoInstall struct {
	Path string         `json:"path"`
	On   bool           `json:"on"`
	Last *SelfUpdateRun `json:"last,omitempty"`
}

var updatesMu sync.Mutex // the gateway and its own timer's run, in one process

func loadUpdateSettings(home string) updateSettings {
	var st updateSettings
	if home != "" {
		if b, err := os.ReadFile(filepath.Join(home, updatesFile)); err == nil {
			_ = json.Unmarshal(b, &st)
		}
	}
	if st.Auto == nil {
		st.Auto = map[string]AutoInstall{}
	}
	return st
}

func editUpdateSettings(home string, f func(*updateSettings)) error {
	if home == "" {
		return errors.New("the gateway has no home to keep it in")
	}
	updatesMu.Lock()
	defer updatesMu.Unlock()
	unlock, err := lockFile(filepath.Join(home, updatesFile+".lock"))
	if err != nil {
		return err
	}
	defer unlock()
	st := loadUpdateSettings(home)
	f(&st)
	b, _ := json.MarshalIndent(st, "", "  ")
	return fsutil.WriteAtomic(filepath.Join(home, updatesFile), append(b, '\n'), 0o600)
}

func saveLastRun(home, id, path string, run SelfUpdateRun) error {
	return editUpdateSettings(home, func(st *updateSettings) {
		a := st.Auto[id]
		if a.Path == "" {
			a.Path = path
		}
		r := run
		a.Last = &r
		st.Auto[id] = a
	})
}

// setAuto turns Update automatically on or off for install id: a release
// dun's only.
func (s *Server) setAuto(ctx context.Context, id string, on bool) error {
	u, err := s.findInstall(ctx, id)
	if err != nil {
		return err
	}
	if !u.AutoEligible {
		return fmt.Errorf("%s is a %s install: dun-acp tells of its updates, and does not run them", u.Label, u.Origin)
	}
	return editUpdateSettings(s.Home, func(st *updateSettings) {
		a := st.Auto[id]
		a.Path, a.On = u.Path, on
		st.Auto[id] = a
	})
}

// AutoUpdates is what the update timer (dun-acp update) runs after the
// managed dun: dun update for each release dun whose Update automatically
// is on, when the release's dun (latest) is newer than it. Each run is
// logged (logf) and kept as the install's last result. The world it acts
// on is in its fields; tests replace them.
type AutoUpdates struct {
	Home   string
	Latest string // the newest release's dun
	Env    []string
	Logf   func(string, ...any)
	// VersionOf is the dun at path's version (`path --version`).
	VersionOf func(ctx context.Context, path string) (string, error)
	// Run is dun update (RunDunUpdate).
	Run func(ctx context.Context, path string, env []string) SelfUpdateRun
	// Off is dun's /upgrade off (the user's dun config's no_updates): Update
	// automatically then runs nothing. A button press still does: it asks.
	Off func() bool
	// Install puts the release over a release dun from before dun update
	// (InstallRelease); nil: such a dun is left to its own daily check.
	Install func(ctx context.Context, path, current string) SelfUpdateRun
}

// InstallRelease is AutoUpdates.Install with m's releases: the release
// installed over the dun at path (Managed.ReplaceRelease), then a running
// dund asked to move to it (ask; nil asks none).
func InstallRelease(m *Managed, ask func(exe, ver string) bool) func(ctx context.Context, path, current string) SelfUpdateRun {
	return func(ctx context.Context, path, current string) SelfUpdateRun {
		res, err := m.ReplaceRelease(ctx, path, current, nil)
		run := releaseRun(res, err, current)
		run.At = time.Now().UTC()
		if run.State == "done" && ask != nil && ask(path, run.To) {
			run.Note += "; dund moves to it at its next quiet moment"
		}
		return run
	}
}

// AskDundUpgrade asks this user's running dund, if any, to move to exe
// (build ver) at its next quiet moment: what dun update asks after it
// installs (internal/dundask).
func AskDundUpgrade(exe, ver string) bool {
	sock := dundMainSocket()
	if sock == "" {
		return false
	}
	return dundask.Upgrade(sock, exe, ver, "dun-acp")
}

// AnyAutoUpdate: some install in home has Update automatically on.
func AnyAutoUpdate(home string) bool {
	for _, a := range loadUpdateSettings(home).Auto {
		if a.On {
			return true
		}
	}
	return false
}

// Do runs them; it returns what ran, by id.
func (a *AutoUpdates) Do(ctx context.Context) map[string]SelfUpdateRun {
	if a.VersionOf == nil {
		a.VersionOf = DunVersion
	}
	if a.Run == nil {
		a.Run = func(ctx context.Context, path string, env []string) SelfUpdateRun {
			return RunDunUpdate(ctx, path, env)
		}
	}
	if a.Logf == nil {
		a.Logf = func(string, ...any) {}
	}
	if a.Off == nil {
		a.Off = func() bool { return dunconfig.LoadConfig().NoUpdates }
	}
	out := map[string]SelfUpdateRun{}
	if a.Off() {
		a.Logf("dun installs: /upgrade off in dun's config; Update automatically runs nothing")
		return out
	}
	for id, in := range loadUpdateSettings(a.Home).Auto {
		if !in.On || in.Path == "" {
			continue
		}
		if o, err := update.OfFile(in.Path); err != nil || o.Kind != update.Release || o.SrcDir != "" {
			a.Logf("dun update %s: %s is no longer a release dun; not run", id, in.Path)
			continue
		}
		cur, err := a.VersionOf(ctx, in.Path)
		if err != nil {
			a.Logf("dun update %s: %s: %v", id, in.Path, err)
			continue
		}
		if update.IsUnstable(cur) || update.IsRC(cur) {
			// Against the release only: dun-acp does not move a dun off
			// unstable or beta (its own dun update follows its channel).
			continue
		}
		if update.Compare(cur, a.Latest) != "available" {
			continue
		}
		var run SelfUpdateRun
		if hasDunUpdate(cur) {
			run = a.Run(ctx, in.Path, a.Env)
			run.Channel = update.ChannelRelease
		} else if a.Install != nil {
			run = a.Install(ctx, in.Path, cur) // dun-acp installs the release over it
		} else {
			a.Logf("dun update %s: %s %s has no dun update; it updates itself at its daily check", id, in.Path, cur)
			continue
		}
		run.Auto = true
		if run.From == "" {
			run.From = cur
		}
		a.Logf("dun update %s (%s, automatically): %s", id, in.Path, describeRun(run))
		_ = saveLastRun(a.Home, id, in.Path, run)
		out[id] = run
	}
	return out
}

var versionWord = regexp.MustCompile(`\bv[0-9]+\.[0-9]+\.[0-9]+[0-9A-Za-z.+-]*`)

// DunVersion is `path --version`'s version (dun's first line: "dun
// v0.20.0").
func DunVersion(ctx context.Context, path string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "--version")
	cmd.Env = append(cleanEnv(os.Environ()), "DUN_NO_AUTOBUILD=1")
	out, err := cmd.Output()
	if v := versionWord.FindString(string(out)); v != "" {
		return v, nil
	}
	if err != nil {
		return "", err
	}
	return "", errors.New("no version in its --version")
}
