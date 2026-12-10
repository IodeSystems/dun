package dundcli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/iodesystems/dun/internal/mcpserver"
	"github.com/iodesystems/dun/internal/procps"
	"github.com/iodesystems/dun/internal/pssample"
	"github.com/iodesystems/dun/proto"
	"github.com/iodesystems/dun/release"
)

// addPS adds `ps`: under `sessions` (dund sessions ps) and at the top (dund
// ps, and dun ps through cmd/dun).
func addPS(root *cobra.Command, l *loader) {
	for _, c := range root.Commands() {
		if c.Name() == "sessions" {
			c.AddCommand(psCmd(l))
		}
	}
	root.AddCommand(psCmd(l))
}

func psCmd(l *loader) *cobra.Command {
	var asJSON bool
	var watch string
	cmd := &cobra.Command{
		Use:   "ps [--json] [--watch [interval]]",
		Short: "every process dun runs, by session: CPU, memory, IO",
		Long: `Every process dun is responsible for on this machine, by session: each
engine and what it runs (its shell, poly-lsp proxy, tool servers, background
jobs), the language servers of the shared poly-lsp-mcp daemon by the session
whose tree is their root, and dun's processes left to pid 1.

Under dund's row: retrieval inside dund (its indexes' ingest and
embedding run in the dund process). The embed backend, then one line per
active index, "rag <project> <kind>  state  queue N  files/min  embeds/min
err", by the session whose workspace is that project; indexes idle for
10 minutes fold into one "N idle indexes" line. --json has every index
with its counters.

Under the table: where each of dun's tools comes from, as its engines
resolve it — pinned (dun's copy under $DUN_HOME/tools), your build (an
override) or not installed — and its path; --json has them as tools.

CPU% and IO are measured over one second, not averaged over the process's
life. SESSION (none) is a process no live session owns: an orphan, or a
language server for a root no session works in.

dun ps --watch on a terminal is interactive: enter folds a session or shows
a process in full, S cycles the sort (CPU, MEM, IO, AGE), k kills, s stops
the session, o opens it in dun, r restarts the poly-lsp daemon, q quits.
Piped, it redraws the table; --json prints one reading per interval.`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			l.load()
			if len(args) == 1 {
				if watch == "" {
					return fmt.Errorf("unexpected argument %q (an interval goes with --watch)", args[0])
				}
				watch = args[0]
			}
			out := cmd.OutOrStdout()
			if watch == "" {
				return psOnce(l, out, asJSON)
			}
			every, err := parseInterval(watch)
			if err != nil {
				return err
			}
			return psWatch(cmd.Context(), l, out, asJSON, every)
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "the rows as JSON, grouped by session")
	cmd.Flags().StringVar(&watch, "watch", "", "redraw every interval, like top (default 2s)")
	cmd.Flags().Lookup("watch").NoOptDefVal = "2s"
	return cmd
}

// parseInterval reads 2s, 500ms or a bare number of seconds.
func parseInterval(s string) (time.Duration, error) {
	if n, err := strconv.ParseFloat(s, 64); err == nil {
		s = fmt.Sprintf("%gs", n)
	}
	d, err := time.ParseDuration(s)
	if err != nil || d < 200*time.Millisecond {
		return 0, fmt.Errorf("--watch %q: give an interval of at least 200ms, as 2s or 2", s)
	}
	return d, nil
}

// PSView is one table's worth (pssample.View).
type PSView = pssample.View

// PSSampler reads `dun ps`'s table for a screen inside another program
// (the TUI's /ps), each reading rated against the one before.
type PSSampler = pssample.Sampler

// NewPSSampler is a sampler of the dund at DUN_HOME home.
func NewPSSampler(home string) *PSSampler {
	return pssample.NewSampler((&loader{home: home}).fetchProcs)
}

// toolLines are PSView.Tools as the table's footer: "tools: poly-lsp-mcp
// pinned v0.5.5 <path>", a line each.
func toolLines(ts []mcpserver.Resolved) string {
	var b strings.Builder
	for i, r := range ts {
		head := "       "
		if i == 0 {
			head = "tools: "
		}
		switch r.Source {
		case mcpserver.SourcePinned:
			fmt.Fprintf(&b, "%s%s pinned %s %s\n", head, r.Name, r.Version, r.Path)
		case mcpserver.SourceOverride:
			fmt.Fprintf(&b, "%s%s your build %s (from %s)\n", head, r.Name, r.Path, r.Via)
		default:
			why := ""
			if r.Why != "" {
				why = ": " + r.Why
			}
			fmt.Fprintf(&b, "%s%s not installed%s\n", head, r.Name, why)
		}
	}
	return b.String()
}

// managedTools is ResolveTool for each of dun's tools.
func managedTools() []mcpserver.Resolved {
	var out []mcpserver.Resolved
	for _, t := range release.Supported {
		out = append(out, mcpserver.ResolveTool(t.Name))
	}
	return out
}

// PSSource is what the interactive view (Interactive) reads and acts with.
type PSSource struct {
	// Sample is the next reading, rated against the one before it (the
	// first waits pssample.Window), with the table it was read from.
	Sample func() (PSView, procps.Snapshot, error)
	// StopSession stops a session's engine through dund.
	StopSession func(id string) error
	// Every is the refresh interval.
	Every time.Duration
}

// Interactive is `ps --watch` on a terminal: the bubbletea view in
// internal/psview. cmd/dun sets it; dundcli cannot import it, because
// internal/tui (whose styles it uses) imports dundcli. Nil (dund's own
// binary): the redrawn table.
var Interactive func(ctx context.Context, src PSSource) error

func psOnce(l *loader, w io.Writer, asJSON bool) error {
	v, _, err := pssample.Read(l.fetchProcs, procps.Snapshot{}, &pssample.Cache{})
	if err != nil {
		return err
	}
	v.Tools = managedTools()
	if asJSON {
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		return enc.Encode(v)
	}
	width, _ := termSize(w)
	_, err = io.WriteString(w, pssample.Render(v, width, 0)+"\n"+toolLines(v.Tools))
	return err
}

func psWatch(ctx context.Context, l *loader, w io.Writer, asJSON bool, every time.Duration) error {
	if ctx == nil {
		ctx = context.Background()
	}
	var prev procps.Snapshot
	rc := &pssample.Cache{}
	if !asJSON && Interactive != nil && isTTY(w) && isTTY(os.Stdin) {
		return Interactive(ctx, PSSource{
			Sample: func() (PSView, procps.Snapshot, error) {
				v, cur, err := pssample.Read(l.fetchProcs, prev, rc)
				if err == nil {
					prev = cur
				}
				return v, cur, err
			},
			StopSession: func(id string) error { return stopSession(l, id) },
			Every:       every,
		})
	}
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt)
	defer stop()
	for {
		v, cur, err := pssample.Read(l.fetchProcs, prev, rc)
		if err != nil {
			return err
		}
		prev = cur
		if asJSON {
			if err := json.NewEncoder(w).Encode(v); err != nil {
				return err
			}
		} else {
			width, height := termSize(w)
			// Home, clear, the table: a redraw in place, as top does.
			fmt.Fprint(w, "\x1b[H\x1b[2J"+pssample.Render(v, width, height))
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(every):
		}
	}
}

// termSize is w's terminal size, else $COLUMNS wide; 0, 0 when w is not a
// terminal (piped output is not cut).
func termSize(w io.Writer) (int, int) {
	f, ok := w.(*os.File)
	if !ok || !term.IsTerminal(int(f.Fd())) {
		return 0, 0
	}
	if cw, ch, err := term.GetSize(int(f.Fd())); err == nil && cw > 0 {
		return cw, ch
	}
	if c, err := strconv.Atoi(os.Getenv("COLUMNS")); err == nil {
		return c, 0
	}
	return 80, 0
}

func isTTY(v any) bool {
	f, ok := v.(*os.File)
	return ok && term.IsTerminal(int(f.Fd()))
}

// stopSession asks dund to stop session id's engine (proto.Stop), and
// waits for its answer.
func stopSession(l *loader, id string) error {
	c, err := net.DialTimeout("unix", l.socket(), 2*time.Second)
	if err != nil {
		return fmt.Errorf("no service at %s", l.socket())
	}
	defer c.Close()
	cmd := proto.NewCommand("stop", &proto.Stop{})
	cmd.Session = id
	if err := json.NewEncoder(c).Encode(cmd); err != nil {
		return err
	}
	_ = c.SetReadDeadline(time.Now().Add(10 * time.Second))
	dec := json.NewDecoder(c)
	for {
		var ev proto.Event
		if err := dec.Decode(&ev); err != nil {
			return err
		}
		if a, ok := ev.Payload.(*proto.Ack); ok && ev.Re == "stop" {
			if a.Error != "" {
				return errors.New(a.Error)
			}
			return nil
		}
	}
}

// fetchProcs asks dund for its running sessions.
func (l *loader) fetchProcs() (*proto.ProcsList, error) { return FetchProcs(l.socket()) }

// FetchProcs asks the dund at socket for its running sessions and its
// retrieval's state (what dun ps shows).
func FetchProcs(socket string) (*proto.ProcsList, error) {
	c, err := net.DialTimeout("unix", socket, 2*time.Second)
	if err != nil {
		return nil, fmt.Errorf("no service at %s", socket)
	}
	defer c.Close()
	if err := json.NewEncoder(c).Encode(proto.NewCommand("ps", &proto.Procs{})); err != nil {
		return nil, err
	}
	_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
	dec := json.NewDecoder(c)
	for {
		var ev proto.Event
		if err := dec.Decode(&ev); err != nil {
			return nil, err
		}
		if ev.Re != "ps" {
			continue
		}
		switch p := ev.Payload.(type) {
		case *proto.Ack:
			if p.Error != "" {
				// A dund from before ps takes procs for a session's command.
				return nil, errors.New("dund refused it (" + p.Error + "); a dund older than this dun does not answer ps: dun dund service restart")
			}
		case *proto.ProcsList:
			return p, nil
		}
	}
}
