package dundcli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/iodesystems/dun/proto"
)

// `dun dund version`: which build each running dun process is, beside the
// installed binary's (Carl 2026-12-09: after make install, nothing said
// which processes still ran the old build). Three kinds outlive an install:
// dund itself, each live session's engine (an engine on the engine link
// keeps running across a dund restart), and the clients — an editor keeps
// its `dun acp` bridge alive until the agent is restarted. dund reports its
// own build in hello, each engine's and each client's in the session list
// (SessionSummary.Engine, ClientState.Version).

// versionReport is what `dun dund version` says; --json prints it as is.
type versionReport struct {
	Installed string `json:"installed"`
	Exe       string `json:"exe,omitempty"`
	// Dund is nil when no dund answers; Down says why.
	Dund     *buildRow       `json:"dund,omitempty"`
	Down     string          `json:"down,omitempty"`
	Sessions []sessionBuilds `json:"sessions,omitempty"`
}

// buildRow is one process's build. Stale: it differs from the installed
// build (an unknown build is not stale: an older peer that does not say).
// Fix is the one line that moves it.
type buildRow struct {
	Kind  string `json:"kind"` // dund, engine, acp, tui
	Name  string `json:"name,omitempty"`
	Build string `json:"build,omitempty"`
	Pid   int    `json:"pid,omitempty"`
	Stale bool   `json:"stale,omitempty"`
	Fix   string `json:"fix,omitempty"`
	// Note: dund's pending upgrade, said whether or not it is stale.
	Note string `json:"note,omitempty"`
}

// sessionBuilds is one live session: its engine (nil when none runs) and
// the clients that said what they are.
type sessionBuilds struct {
	ID        string     `json:"id"`
	Workspace string     `json:"workspace"`
	Engine    *buildRow  `json:"engine,omitempty"`
	Clients   []buildRow `json:"clients,omitempty"`
}

func versionCmd(l *loader) *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "version",
		Short: "the installed build, and the build dund, each live session's engine and each connected client run (stale: not the installed one)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			l.load()
			exe, _ := os.Executable()
			if p, err := filepath.EvalSymlinks(exe); err == nil {
				exe = p
			}
			pid, _ := Running(l.home)
			hello, list, err := askBuilds(l.socket())
			var down string
			if err != nil {
				down = dundDown(l.socket(), pid, err)
				hello, list = nil, nil
			}
			r := buildReport(Version, exe, hello, pid, list)
			r.Down = down
			out := cmd.OutOrStdout()
			if asJSON {
				enc := json.NewEncoder(out)
				enc.SetIndent("", "  ")
				return enc.Encode(r)
			}
			return formatReport(out, r)
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print the report as JSON")
	return cmd
}

// dundDown is why no build came from dund, as statusCmd says it.
func dundDown(sock string, pid int, err error) string {
	if pid == 0 {
		return "dund is not running"
	}
	return fmt.Sprintf("dund (pid %d) does not answer on %s (%v): still starting (rag warm-up), or hung", pid, sock, err)
}

// askBuilds asks the dund at sock for its build (hello) and the session list.
func askBuilds(sock string) (*proto.HelloReply, []proto.SessionSummary, error) {
	c, err := net.DialTimeout("unix", sock, 2*time.Second)
	if err != nil {
		return nil, nil, err
	}
	defer c.Close()
	enc := json.NewEncoder(c)
	if err := enc.Encode(proto.NewCommand("v-hello", &proto.Hello{Version: Version})); err != nil {
		return nil, nil, err
	}
	if err := enc.Encode(proto.NewCommand("v-ls", &proto.ListSessions{})); err != nil {
		return nil, nil, err
	}
	_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
	dec := json.NewDecoder(c)
	var hello *proto.HelloReply
	var list []proto.SessionSummary
	gotList := false
	for hello == nil || !gotList {
		var ev proto.Event
		if err := dec.Decode(&ev); err != nil {
			return nil, nil, err
		}
		if a, ok := ev.Payload.(*proto.Ack); ok && a.Error != "" && (ev.Re == "v-hello" || ev.Re == "v-ls") {
			return nil, nil, errors.New(a.Error)
		}
		switch p := ev.Payload.(type) {
		case *proto.HelloReply:
			if ev.Re == "v-hello" {
				hello = p
			}
		case *proto.SessionList:
			if ev.Re == "v-ls" {
				list, gotList = p.Items, true
			}
		}
	}
	return hello, list, nil
}

// buildReport compares what dund said with installed, this binary's build.
// hello nil: no dund answered.
func buildReport(installed, exe string, hello *proto.HelloReply, pid int, list []proto.SessionSummary) versionReport {
	r := versionReport{Installed: installed, Exe: exe}
	if hello == nil {
		return r
	}
	stale := func(b string) bool { return b != "" && b != installed }
	d := &buildRow{Kind: "dund", Build: hello.Version, Pid: pid, Stale: stale(hello.Version)}
	up := hello.Upgrade
	pending := up != nil && up.State == "pending"
	switch {
	case pending && up.Version == installed:
		d.Note = "upgrade to " + installed + " pending: it restarts once nothing is busy"
		d.Fix = "`/upgrade now` in any session restarts it now"
	case pending:
		d.Note = "upgrade to " + orUnknown(up.Version) + " pending (not the installed build)"
	}
	if d.Stale && d.Fix == "" {
		switch {
		case hello.Upgradable:
			d.Fix = "start `dun` from this build (it asks dund to move to it), then `/upgrade now`"
		case hello.NoUpgrade != "":
			d.Fix = "`dun dund service restart` (it cannot upgrade itself: " + hello.NoUpgrade + ")"
		default:
			d.Fix = "`dun dund service restart`"
		}
	}
	r.Dund = d
	for _, s := range list {
		sb := sessionBuilds{ID: s.ID, Workspace: s.Workspace}
		if s.Running {
			e := &buildRow{Kind: "engine", Build: s.Engine, Stale: stale(s.Engine)}
			if e.Stale {
				e.Fix = "`/upgrade now` in this session, or a new session"
				if d.Stale {
					e.Fix = "once dund is " + installed + ": " + e.Fix
				}
			}
			sb.Engine = e
		}
		for _, c := range s.Clients {
			if c.Kind == proto.ClientHeadless {
				continue
			}
			row := buildRow{Kind: c.Kind, Name: c.Name, Build: c.Version, Stale: stale(c.Version)}
			if row.Stale {
				switch c.Kind {
				case proto.ClientACP:
					row.Fix = "restart the agent in the editor"
				case proto.ClientTUI:
					row.Fix = "quit it and run `dun` again"
				default:
					row.Fix = "restart it"
				}
			}
			sb.Clients = append(sb.Clients, row)
		}
		if sb.Engine != nil || len(sb.Clients) > 0 {
			r.Sessions = append(r.Sessions, sb)
		}
	}
	return r
}

func orUnknown(b string) string { return orStr(b, "unknown") }

func orStr(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

// formatReport writes r as a table: a line a process, its build, and STALE
// with the fix for one that is not the installed build. Each live session
// heads its engine and clients.
func formatReport(out io.Writer, r versionReport) error {
	var b strings.Builder
	each := func(f func(buildRow)) {
		if r.Dund != nil {
			f(*r.Dund)
		}
		for _, s := range r.Sessions {
			if s.Engine != nil {
				f(*s.Engine)
			}
			for _, c := range s.Clients {
				f(c)
			}
		}
	}
	wb := len(orUnknown(r.Installed))
	each(func(x buildRow) { wb = max(wb, len(orUnknown(x.Build))) })
	line := func(label, build string, tail ...string) {
		l := fmt.Sprintf("%-10s %-*s  %s", label, wb, build, strings.Join(tail, "; "))
		b.WriteString(strings.TrimRight(l, " ") + "\n")
	}
	line("installed", orUnknown(r.Installed), r.Exe)
	if r.Dund == nil {
		line("dund", "-", orStr(r.Down, "dund is not running"))
		_, err := io.WriteString(out, b.String())
		return err
	}
	line("dund", orUnknown(r.Dund.Build), tail(*r.Dund)...)
	for _, s := range r.Sessions {
		b.WriteString("session " + s.ID + "  " + s.Workspace + "\n")
		if s.Engine != nil {
			line("  engine", orUnknown(s.Engine.Build), tail(*s.Engine)...)
		}
		for _, c := range s.Clients {
			line("  "+c.Kind, orUnknown(c.Build), tail(c)...)
		}
	}
	if len(r.Sessions) == 0 {
		b.WriteString("no live session (an editor's bridge shows once it opens one)\n")
	}
	stale := 0
	each(func(x buildRow) {
		if x.Stale {
			stale++
		}
	})
	if stale == 0 {
		b.WriteString("every process runs the installed build\n")
	} else {
		fmt.Fprintf(&b, "%d not on the installed build (%s)\n", stale, orUnknown(r.Installed))
	}
	_, err := io.WriteString(out, b.String())
	return err
}

// tail is what follows a process's build: its pid, name, note, and STALE
// with the fix.
func tail(b buildRow) []string {
	var t []string
	if b.Pid > 0 {
		t = append(t, fmt.Sprintf("pid %d", b.Pid))
	}
	if b.Name != "" {
		t = append(t, b.Name)
	}
	if b.Note != "" {
		t = append(t, b.Note)
	}
	if b.Stale {
		t = append(t, "STALE: "+b.Fix)
	}
	return t
}

