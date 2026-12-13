package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"syscall"
	"time"

	"github.com/iodesystems/dun/internal/acpgw"
	"github.com/iodesystems/dun/internal/update"
)

// dun-acp agents: the host's ACP agents as the gateway finds them
// (docs/dun-acp.md "Agents on a host (as built)"), and the dun dun-acp
// manages.

// managedDun is the managed dun with this build's release source: dun's
// signed releases and the key compiled in (updateSource). A development
// build installs from them too: the check is the key's, not the build's.
func managedDun(dir string) *acpgw.Managed {
	md, err := acpgw.ManagedDir()
	if err != nil {
		return nil
	}
	m := &acpgw.Managed{Dir: md, Home: dir, Platform: update.Platform(runtime.GOOS, runtime.GOARCH)}
	keyFile, manifestURL, allowHTTP := updateSource()
	if keys, err := update.ParseKeys(keyFile); err == nil && len(keys) > 0 {
		m.Keys, m.ManifestURL = keys, manifestURL
	}
	m.Fetch = &update.Fetcher{AllowHTTP: allowHTTP}
	m.BetaURL, m.Stamp = betaSource(), channel
	return m
}

// newDetector is the detector serve and dun-acp agents use. DUN_ACP_AGENT_DIRS
// (a PATH-style list) replaces the install folders searched beside PATH.
func newDetector(dir string, m *acpgw.Managed) *acpgw.Detector {
	d := acpgw.NewDetector(dir, m, nil)
	if v, ok := os.LookupEnv("DUN_ACP_AGENT_DIRS"); ok {
		d.Dirs = filepath.SplitList(v)
	}
	if v := os.Getenv("DUN_ACP_PROBE_TIMEOUT"); v != "" {
		if t, err := time.ParseDuration(v); err == nil && t > 0 {
			d.Timeout = t
		}
	}
	return d
}

const agentsUsage = `dun-acp agents                  the agents found on this host (agents.json, the managed dun, PATH)
dun-acp agents install dun      install dun from the newest signed release, for dun-acp's own use
dun-acp agents rollback dun     go back to the managed dun the last update replaced
dun-acp agents default [ID]     the agent New session starts with (no ID: back to the managed dun, else the first)`

func agentsCmd(dir string, args []string) error {
	if len(args) == 0 {
		return listAgents(dir)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	m := managedDun(dir)
	switch {
	case args[0] == "install" && len(args) == 2 && args[1] == "dun":
		if m == nil || len(m.Keys) == 0 {
			return acpgw.ErrNoRelease
		}
		last := time.Time{}
		res, err := m.Install(ctx, func(done, total int64) {
			if time.Since(last) > 500*time.Millisecond || done == total {
				last = time.Now()
				fmt.Fprintf(os.Stderr, "\rdownloading dun: %d of %d KiB", done>>10, total>>10)
			}
		})
		fmt.Fprintln(os.Stderr)
		if err != nil {
			return err
		}
		if !res.Staged {
			v, p, _ := m.Current()
			fmt.Printf("the managed dun %s is the newest release (%s)\n", v, p)
			return nil
		}
		fmt.Printf("installed dun %s at %s (signed manifest verified, sha256 matched)\n", res.To, m.DunPath(res.To))
		if res.Previous != "" {
			fmt.Printf("kept %s for a rollback (dun-acp agents rollback dun)\n", res.Previous)
		}
		fmt.Println("a running gateway serves it as", acpgw.ManagedDunID, "at its next /agents")
		return nil
	case args[0] == "rollback" && len(args) == 2 && args[1] == "dun":
		if m == nil {
			return errors.New("no managed dun")
		}
		from, to, err := m.Rollback()
		if err != nil {
			return err
		}
		fmt.Printf("the managed dun is %s again (was %s; a second rollback goes back)\n", to, from)
		fmt.Println("dun-acp update installs the newest release again; sessions keep the version they started on while it is kept")
		return nil
	case args[0] == "default" && len(args) <= 2:
		id := ""
		if len(args) == 2 {
			id = args[1]
		}
		rows := newDetector(dir, m).Detect(ctx, loadConfigOrEmpty(dir), false)
		if err := acpgw.SaveDefaultSetting(dir, id, rows); err != nil {
			return err
		}
		if id == "" {
			fmt.Println("New session starts with the managed dun, else the first agent found")
		} else {
			fmt.Printf("New session starts with %s\n", id)
		}
		return nil
	}
	return errors.New("usage:\n" + agentsUsage)
}

func loadConfigOrEmpty(dir string) acpgw.Config {
	cfg, err := acpgw.LoadConfig(filepath.Join(dir, "agents.json"))
	if err != nil {
		log.Printf("dun-acp: %v", err)
		return acpgw.Config{Agents: map[string]acpgw.AgentConfig{}}
	}
	return cfg
}

// listAgents prints what serve would serve: each agent verified, with its
// label, source and file, what it needs, and what failed and why.
func listAgents(dir string) error {
	p := filepath.Join(dir, "agents.json")
	cfg, err := acpgw.LoadConfig(p)
	if err != nil {
		return err
	}
	m := managedDun(dir)
	d := newDetector(dir, m)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	rows := d.Detect(ctx, cfg, true)
	def := acpgw.DefaultAgent(acpgw.DefaultSetting(dir), rows)
	fmt.Printf("agents.json: %s\n", p)
	if m != nil {
		where := filepath.Join(m.Dir, "dun")
		if v, _, ok := m.Current(); ok {
			prev, _ := m.Previous()
			fmt.Printf("managed dun: %s (current %s%s)\n", where, v, map[bool]string{true: ", previous " + prev, false: ""}[prev != ""])
		} else {
			fmt.Printf("managed dun: none (dun-acp agents install dun puts it in %s)\n", where)
		}
	}
	var ok, failed []acpgw.Detected
	for _, r := range rows {
		if r.OK() {
			ok = append(ok, r)
		} else {
			failed = append(failed, r)
		}
	}
	if len(ok) == 0 {
		fmt.Println("\nno ACP agents here: dun-acp agents install dun installs dun from its signed release")
	} else {
		fmt.Println()
	}
	w := 16 // the id column: as wide as the widest id
	for _, r := range rows {
		w = max(w, len(r.ID))
	}
	for _, r := range ok {
		mark := " "
		if r.ID == def {
			mark = "*"
		}
		fmt.Printf("%s %-*s %-12s %s\n", mark, w, r.ID, r.Source, r.Label)
		fmt.Printf("  %-*s %-12s %s\n", w, "", "", r.Path)
		if r.Setup != "" {
			fmt.Printf("  %-*s %-12s ! %s\n", w, "", "", r.Setup)
		}
	}
	if len(failed) > 0 {
		fmt.Println("\nfound, but not an ACP agent that answers:")
		for _, r := range failed {
			where := r.Path
			if where == "" {
				where = r.Found
			}
			fmt.Printf("  %-*s %-12s %s: %s\n", w, r.ID, r.Source, where, r.Error)
		}
	}
	if def != "" {
		fmt.Printf("\n* New session's default (dun-acp agents default ID)\n")
	}
	return nil
}

// updateManaged is dun-acp update's part for the managed dun: when one is
// installed, the newest signed release's dun goes beside it (the old one
// kept for a rollback and for the sessions on it). check only prints.
func updateManaged(ctx context.Context, dir, ch string, check bool) {
	m := managedDun(dir)
	cur, _, ok := m.Current()
	if !ok {
		return
	}
	if len(m.Keys) == 0 {
		note(dir, "the managed dun %s: no release key in this build to update it with", cur)
		return
	}
	if check {
		u := &update.Updater{ManifestURL: m.ManifestURL, Keys: m.Keys, Current: cur, Home: dir, Platform: m.Platform, Fetch: m.Fetch, Artifact: "dun",
			Channel: ch, BetaURL: m.BetaURL}
		v, newer, err := u.Available(ctx)
		switch {
		case err != nil:
			fmt.Printf("managed dun %s: %v\n", cur, err)
		case newer:
			fmt.Printf("managed dun %s, newest %s (newer: dun-acp update installs it)\n", cur, v)
		default:
			fmt.Printf("managed dun %s (up to date)\n", cur)
		}
		return
	}
	m.Channel = ch
	res, err := m.Install(ctx, nil)
	switch {
	case err != nil:
		note(dir, "the managed dun: update refused or failed: %v", err)
	case res.Staged:
		how := "signed manifest verified, sha256 matched"
		if ch == update.ChannelBeta {
			how = "channel beta: unsigned manifest from the beta release, sha256 and size matched"
		}
		note(dir, "installed the managed dun %s at %s (%s); %s is kept for a rollback and for the sessions that started on it", res.To, m.DunPath(res.To), how, res.From)
	}
}
