package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/term"

	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/internal/sesslist"
	"github.com/iodesystems/dun/internal/textfmt"
	"github.com/iodesystems/dun/internal/tui"
	"github.com/iodesystems/dun/proto"
)

// `dun sessions`: the sessions of this workspace (--all: every workspace),
// newest first, one line each: id, directory, status, age, clients, pending
// prompts, last event, when the model last answered, the last file edited,
// last request.
//
// Live state comes from dund's session list (the call the TUI's picker
// makes): a running session's status is its engine's (busy, asking, idle),
// else stopped or saved; with dund down every session is saved. The last request is read from the end of the transcript
// (harness.LastAsk), and only for the rows shown.

const sessionsHelp = `dun sessions — the sessions dun keeps, newest first

  dun sessions [--all] [-n N] [--json] [--workspace DIR]

One line per session: id, [directory], status, age, clients, pending
prompts, last event, llm, edit, last request.

  --all            every workspace's sessions (adds the directory column)
  -n N             at most N rows (default 20; 0: all)
  --json           {"sessions": [...], "total": N, "dund": bool} for scripts (total: sessions found, not all checked)
  --workspace DIR  another workspace than the current directory

Status: busy (a turn runs), asking (a question or approval waits for
you), running (its engine runs, idle) — an engine runs it; saved (no
engine: it starts when you open it). Age is the
last activity. Clients are the ones attached (tui, acp and the editor's
name, headless). Pending is the editor prompts waiting for their answer and
the oldest's age; last event is the engine's last event and its age.
SPINNING marks a session whose editor waits on prompts while the engine is
not busy and has said nothing for 30s. llm is how long ago the model
last answered; edit is the last file a write, edit, move or delete named
(relative to the workspace; edits through bash are not seen). Both come
from the end of the transcript, "-" when it holds none; each column shows
when a row has it and the terminal leaves the request room. The request is the
last thing you asked, cut to the terminal width.

The last line counts this folder's sessions and every folder's, with the
engines running and what they do.

Acting on sessions (dun sessions stop --help):
  dun sessions stop <sel>|--idle|--here|--all [--prune|--archive]
  dun sessions prune|archive [sel]     delete or archive saved sessions
  dun sessions restore <id>            bring an archived one back
  dun session <sel> restart|stop       one session's engine
  dun prune                            delete the archive

dun --sessions is the same as dun sessions.`

const sessionsDefaultN = 20

type sessionsOpts struct {
	ws   string // the workspace, absolute
	all  bool
	n    int // rows; 0 = all
	json bool
	// dund lists dund's sessions; nil: tui.DundSessions.
	dund func() ([]proto.SessionSummary, error)
	now  time.Time // zero: time.Now()
	// width of the terminal; 0: read it.
	width int
}

func sessionsCmd(args []string, out, errw io.Writer) int {
	if len(args) > 0 && slices.Contains([]string{"stop", "prune", "archive", "restore"}, args[0]) {
		e, err := defaultActEnv(out, errw)
		if err != nil {
			fmt.Fprintln(errw, "dun sessions:", err)
			return 1
		}
		return sessionsActCmd(args[0], args[1:], e)
	}
	o := sessionsOpts{n: sessionsDefaultN}
	ws := "."
	for i := 0; i < len(args); i++ {
		name, inline, hasInline := strings.Cut(args[i], "=")
		// value is the flag's argument: after "=", else the next word.
		value := func() (string, bool) {
			if hasInline {
				return inline, true
			}
			if i+1 >= len(args) {
				return "", false
			}
			i++
			return args[i], true
		}
		switch name {
		case "-h", "--help", "help":
			fmt.Fprintln(out, sessionsHelp)
			return 0
		case "--all":
			o.all = true
		case "--json":
			o.json = true
		case "-n":
			v, ok := value()
			n, err := strconv.Atoi(v)
			if !ok || err != nil || n < 0 {
				fmt.Fprintln(errw, "dun sessions: -n needs a number of rows (0: all)")
				return 2
			}
			o.n = n
		case "--workspace":
			v, ok := value()
			if !ok || v == "" {
				fmt.Fprintln(errw, "dun sessions: --workspace needs a directory")
				return 2
			}
			ws = v
		default:
			fmt.Fprintf(errw, "dun sessions: unknown argument %q\n\n%s\n", args[i], sessionsHelp)
			return 2
		}
	}
	abs, err := filepath.Abs(ws)
	if err != nil {
		fmt.Fprintln(errw, "dun sessions:", err)
		return 1
	}
	o.ws = abs
	return sessionsRun(o, out, errw)
}

func sessionsRun(o sessionsOpts, out, errw io.Writer) int {
	if o.dund == nil {
		o.dund = tui.DundSessions
	}
	if o.now.IsZero() {
		o.now = time.Now()
	}
	// dund's list once: the rows and the footer both read it.
	list, listErr := o.dund()
	o.dund = func() ([]proto.SessionSummary, error) { return list, listErr }
	rows, total, dundUp := sesslist.Collect(sesslist.Opts{WS: o.ws, All: o.all, N: o.n, Dund: o.dund, Now: o.now})
	if o.json {
		if rows == nil {
			rows = []sesslist.Row{}
		}
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		if err := enc.Encode(map[string]any{"sessions": rows, "total": total, "dund": dundUp}); err != nil {
			fmt.Fprintln(errw, "dun sessions:", err)
			return 1
		}
		return 0
	}
	if !dundUp {
		fmt.Fprintln(errw, "dun sessions: dund is not running; every session shows as saved")
	}
	if len(rows) == 0 {
		fmt.Fprintln(out, "no sessions in this folder")
	} else {
		if o.width == 0 {
			o.width = sessionsWidth(out)
		}
		renderSessions(out, rows, total, o)
	}
	fmt.Fprintln(out, sessionsFooter(o, total, list))
	return 0
}

// sessionsFooter says how much is going on, whatever the folder (Carl
// 2026-12-17: "knowing HOW much is going on is hard"): this folder's
// sessions and engines, then every folder's.
//
//	here: 3 (1 engine idle) · everywhere: 145 sessions, 31 engines running (1 busy, 30 idle) — dun sessions --all
func sessionsFooter(o sessionsOpts, here int, list []proto.SessionSummary) string {
	_, everywhere, _ := sesslist.Collect(sesslist.Opts{WS: o.ws, All: true, N: 1, Dund: o.dund, Now: o.now})
	local := harness.RootDir(o.ws)
	dirs := map[string]string{}
	type tally struct{ running, busy, asking, idle int }
	var all, loc tally
	for _, s := range list {
		if s.Parent != "" { // a sub-agent: in its parent's session and engine
			everywhere--
			continue
		}
		if !s.Running {
			continue
		}
		d, ok := dirs[s.Workspace]
		if !ok {
			d = harness.RootDir(s.Workspace)
			dirs[s.Workspace] = d
		}
		for _, t := range []*tally{&all, &loc} {
			if t == &loc && d != local {
				continue
			}
			t.running++
			switch s.State {
			case proto.SessionBusy:
				t.busy++
			case proto.SessionAsking:
				t.asking++
			default:
				t.idle++
			}
		}
	}
	states := func(t tally) string {
		var p []string
		for _, x := range []struct {
			n    int
			word string
		}{{t.busy, "busy"}, {t.asking, "asking"}, {t.idle, "idle"}} {
			if x.n > 0 {
				p = append(p, fmt.Sprintf("%d %s", x.n, x.word))
			}
		}
		return strings.Join(p, ", ")
	}
	line := ""
	if !o.all {
		line = fmt.Sprintf("here: %d", here)
		if loc.running > 0 {
			line += fmt.Sprintf(" (%s: %s)", textfmt.Plural(loc.running, "engine"), states(loc))
		}
		line += " · "
	}
	line += fmt.Sprintf("everywhere: %s, %s running", textfmt.Plural(everywhere, "session"), textfmt.Plural(all.running, "engine"))
	if all.running > 0 {
		line += " (" + states(all) + ")"
	}
	if !o.all && everywhere > here {
		line += " — dun sessions --all"
	}
	if all.idle > 0 {
		line += " · dun sessions stop --idle"
	}
	return line
}

func sessionsWidth(out io.Writer) int {
	if f, ok := out.(*os.File); ok {
		if w, _, err := term.GetSize(int(f.Fd())); err == nil && w > 0 {
			return w
		}
	}
	if w, err := strconv.Atoi(os.Getenv("COLUMNS")); err == nil && w > 0 {
		return w
	}
	return 80
}

// sessionsAskMin is the width the request keeps before the llm and edit
// columns are dropped.
const sessionsAskMin = 24

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

func renderSessions(out io.Writer, rows []sesslist.Row, total int, o sessionsOpts) {
	const dirW = 28
	const clientW, eventW, editW = 20, 16, 24
	idW := 0
	live := false // the live columns, only when a row has them
	llm, edit := false, false
	for _, r := range rows {
		idW = max(idW, len(r.ID))
		live = live || r.State != "" || len(r.Clients) > 0 || r.LastEvent != ""
		llm, edit = llm || !r.LastLLM.IsZero(), edit || r.LastEdit != ""
	}
	// llm and edit, only when a row has them, and only while the request
	// keeps sessionsAskMin: edit goes first, then llm.
	fixed := idW + 2 + 7 + 2 + 8 + 2
	if o.all {
		fixed += dirW + 2
	}
	if live {
		fixed += clientW + 2 + 8 + 2 + eventW + 2
	}
	if edit && o.width-fixed-(10*b2i(llm))-(5+editW+2) < sessionsAskMin {
		edit = false
	}
	if llm && o.width-fixed-10 < sessionsAskMin {
		llm = false
	}
	for _, r := range rows {
		line := textfmt.Pad(r.ID, idW)
		if o.all {
			line += "  " + textfmt.Pad(sesslist.ClipLeft(sesslist.TildeDir(r.Workspace), dirW), dirW)
		}
		line += "  " + textfmt.Pad(r.StatusText(), 7) + "  " + textfmt.Pad(sesslist.Age(r.LastActive, o.now), 8)
		if live {
			line += "  " + textfmt.Pad(textfmt.ClipRune(sesslist.ClientsText(r.Clients), clientW), clientW) +
				"  " + textfmt.Pad(sesslist.PendingText(r.Pending, r.PendingSince, o.now), 8) +
				"  " + textfmt.Pad(textfmt.ClipRune(sesslist.EventText(r.LastEvent, r.LastEventAt, o.now), eventW), eventW)
			if r.Spinning {
				line += "  SPINNING"
			}
		}
		if llm {
			line += "  " + textfmt.Pad(sesslist.LLMText(r.LastLLM, o.now), 8)
		}
		if edit {
			line += "  edit " + textfmt.Pad(sesslist.ClipLeft(sesslist.EditText(r.LastEdit, r.Workspace), editW), editW)
		}
		line += "  "
		ask := textfmt.OneLine(r.Last)
		if ask == "" {
			ask = "-"
		}
		room := max(o.width-len([]rune(line)), 10)
		fmt.Fprintln(out, line+textfmt.ClipRune(ask, room-1))
	}
	if total > len(rows) {
		fmt.Fprintf(out, "…%d more (-n 0 for all)\n", total-len(rows))
	}
}
