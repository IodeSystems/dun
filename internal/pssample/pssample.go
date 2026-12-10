// Package pssample reads `dun ps`'s table: dund's sessions and the process
// table, attributed and rated (internal/procps). The CLI (dun ps, its
// --watch), the TUI's /ps screen and dund's own /ps for any client
// (internal/dund commands.go) take their readings here; they differ only
// in how they ask dund for its sessions (Fetch).
package pssample

import (
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/internal/mcpserver"
	"github.com/iodesystems/dun/internal/numfmt"
	"github.com/iodesystems/dun/internal/procps"
	"github.com/iodesystems/dun/proto"
)

// Window is how long CPU and IO are measured over for one table.
const Window = time.Second

// Fetch is dund's answer to Procs: its running sessions and its
// retrieval's state.
type Fetch func() (*proto.ProcsList, error)

// View is one table's worth: what it shows and what it says about it.
type View struct {
	At       time.Time      `json:"at"`
	Window   float64        `json:"window_sec"`
	Groups   []procps.Group `json:"groups"`
	Sessions int            `json:"sessions"`
	Note     string         `json:"note,omitempty"`
	// List is dund's answer (nil: dund did not answer); the interactive
	// view reads each session's workspace from it.
	List *proto.ProcsList `json:"-"`
	// Tools is where each of dun's tools comes from (pinned, override,
	// missing) and its path, as dund's engines resolve it: the same code, in
	// the same DUN_HOME (mcpserver.ResolveTool). One reading, not watched.
	Tools []mcpserver.Resolved `json:"tools,omitempty"`
}

// Read reads dund's sessions (fetch) and the table, rated against prev (or
// against a reading Window before, when prev is empty).
func Read(fetch Fetch, prev procps.Snapshot, rc *Cache) (View, procps.Snapshot, error) {
	if prev.Procs == nil {
		s, err := procps.Read()
		if err != nil {
			return View{}, prev, err
		}
		prev = s
		time.Sleep(Window)
	}
	list, lerr := fetch()
	cur, err := procps.Read()
	if err != nil {
		return View{}, prev, err
	}
	rows := procps.Attribute(cur, list, procps.Cwd)
	procps.Apply(rows, procps.Rates(prev, cur))
	if d := procps.PolyDaemon(cur); d != nil {
		roots, rerr := rc.get(d, cur.At)
		procps.AttachRoots(rows, d.PID, roots, rerr, list)
	}
	var sessions []proto.ProcSession
	if list != nil {
		sessions = list.Sessions
		procps.AttachRag(rows, list.DundPID, list.Rag, sessions, cur.At)
	}
	// The raglit daemon's indexes: `raglit status --json --all` with dun's
	// login token, at most every RootsEvery.
	if d := procps.RaglitDaemon(cur); d != nil {
		r, rerr := rc.getRaglit(d, cur.At)
		procps.AttachRaglit(rows, d.PID, r, rerr, sessions, cur.At)
	}
	v := View{At: cur.At, Window: cur.At.Sub(prev.At).Seconds(), Groups: procps.Groups(rows), List: list}
	if list != nil {
		v.Sessions = len(list.Sessions)
	}
	var notes []string
	if lerr != nil {
		notes = append(notes, "sessions unknown, only the shared daemons and orphans are shown: "+lerr.Error())
	}
	if procps.IONote != "" {
		notes = append(notes, procps.IONote)
	}
	v.Note = strings.Join(notes, "; ")
	return v, cur, nil
}

// RootsEvery is the least time between two `poly-lsp-mcp status` runs in
// --watch: it walks the daemon's status files.
const RootsEvery = 10 * time.Second

// Cache holds the last reading of the daemon's roots (or its failure), and
// of the raglit daemon's status. The zero Cache is ready.
type Cache struct {
	at    time.Time
	pid   int
	roots []procps.Root
	err   error
	read  func(*procps.Proc) ([]procps.Root, error) // procps.ReadRoots; tests replace it

	ragAt   time.Time
	ragPID  int
	rag     *procps.RaglitReading
	ragErr  error
	readRag func(*procps.Proc, time.Time) (*procps.RaglitReading, error) // tests replace it
}

// getRaglit is the raglit daemon's last status, read at most every RootsEvery.
func (c *Cache) getRaglit(d *procps.Proc, now time.Time) (*procps.RaglitReading, error) {
	if c.ragPID != d.PID || c.ragAt.IsZero() || now.Sub(c.ragAt) >= RootsEvery {
		read := c.readRag
		if read == nil {
			read = func(d *procps.Proc, now time.Time) (*procps.RaglitReading, error) {
				return procps.ReadRaglit(d, harness.RaglitTokenEnv(), now)
			}
		}
		c.rag, c.ragErr = read(d, now)
		c.ragAt, c.ragPID = now, d.PID
	}
	return c.rag, c.ragErr
}

func (c *Cache) get(d *procps.Proc, now time.Time) ([]procps.Root, error) {
	if c.pid != d.PID || c.at.IsZero() || now.Sub(c.at) >= RootsEvery {
		read := c.read
		if read == nil {
			read = procps.ReadRoots
		}
		c.roots, c.err = read(d)
		c.at, c.pid = now, d.PID
	}
	return c.roots, c.err
}

// Render is the table and its footer, cut to height lines (0: all), width
// columns wide at most (0: no limit).
func Render(v View, width, height int) string {
	body := procps.Table(v.Groups, width)
	foot := v.Footer()
	if height > 0 {
		lines := strings.Split(strings.TrimRight(body, "\n"), "\n")
		room := height - 1 - strings.Count(foot, "\n") - 1
		if room > 0 && len(lines) > room {
			lines = append(lines[:room-1], fmt.Sprintf("… %d more lines", len(lines)-room+1))
		}
		body = strings.Join(lines, "\n") + "\n"
	}
	return body + "\n" + foot + "\n"
}

// Footer is the line under the table (and the note, when there is one).
func (v View) Footer() string {
	n := 0
	for _, g := range v.Groups {
		n += len(g.Rows)
	}
	foot := fmt.Sprintf("%s, %s running; CPU%% and IO over %.1fs; %s",
		numfmt.Plural(n, "process", "processes"), numfmt.Plural(v.Sessions, "session", "sessions"), v.Window, v.At.Format("15:04:05"))
	if v.Note != "" {
		foot += "\n" + v.Note
	}
	return foot
}

// Sampler reads the table for a screen inside another program (the TUI's
// /ps), each reading rated against the one before. Sample may block (the
// first waits Window to measure); call it off the UI loop.
type Sampler struct {
	mu    sync.Mutex
	fetch Fetch
	prev  procps.Snapshot
	rc    Cache
}

// NewSampler is a sampler that asks dund with fetch.
func NewSampler(fetch Fetch) *Sampler { return &Sampler{fetch: fetch} }

// Sample is the next reading.
func (s *Sampler) Sample() (View, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, cur, err := Read(s.fetch, s.prev, &s.rc)
	if err == nil {
		s.prev = cur
	}
	return v, err
}
