package main

// Acting on sessions (Carl 2026-12-17: "why can't we control them with dun
// sessions …?"; docs/sessions.md "Stopping, restarting, archiving and
// deleting sessions"). One grammar: select sessions, then act.
//
//	dun session <sel> restart|stop          one session's engine
//	dun sessions stop [sel] [--prune|--archive]
//	dun sessions prune [sel]                delete saved sessions' files
//	dun sessions archive [sel]              move them to the archive
//	dun sessions restore <id>…              bring archived ones back
//	dun prune                               delete the archive
//
// A selection is session ids, unique id prefixes or "title words" (the
// words of its title or last request), --here (this folder's), --all, --idle
// (engines nothing needs: no client, turn, question, job, run, scheduled
// message, plan, persist), --older D. Engines are stopped through dund,
// never by pid: dund stops each with the engine's own stop, which suspends
// an open question for the next engine to ask again.

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/iodesystems/dun/internal/dunconfig"
	"github.com/iodesystems/dun/internal/dundcli"
	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/internal/sesslist"
	"github.com/iodesystems/dun/internal/textfmt"
	"github.com/iodesystems/dun/internal/tui"
	"github.com/iodesystems/dun/proto"
)

const sessionsActHelp = `dun sessions stop|prune|archive|restore — act on sessions

Select sessions, then act. A selection is any of:
  <id> | <prefix> | "title words"   one or more sessions, named (a prefix or
                                    the words of its title or last request
                                    that match one session)
  --here        this folder's sessions        --all   every folder's
  --idle        engines nothing needs: no client following, no turn,
                question, job or sub-agent, no run, scheduled message or
                plan, not persist
  --older D     last active more than D ago (30d, 12h, 90m)

  dun sessions stop <sel>     stop the engines (each with its own stop: an
                              open question is asked again when it starts
                              next); the conversations are kept
      --idle                  every idle engine (all folders unless --here)
      --here, --all           every engine there; busy ones are kept unless
                              named
      --prune                 then delete the same sessions (see prune)
      --archive               then archive them (see archive)
  dun sessions prune <sel>    delete saved sessions (no engine): transcript,
                              sidecars, plan, dund's record. Without ids:
                              --older 30d unless given. Cannot be undone.
  dun sessions archive <sel>  move them to ~/.dun/sessions-archive/<date>/;
                              dun sessions restore <id> brings one back;
                              dun prune deletes the archive.
  dun sessions restore <id>…  put archived sessions back

  --dry-run   list, do nothing      --yes   no y/N question (needed off a
                                            terminal)

A session with a question waiting or plan steps open is pruned or archived
only when named; the question says what is open. A session's own worktree
goes with it only when clean and merged; else it is kept, and said.

  dun sessions stop --idle               stop every idle engine
  dun sessions stop --here --prune       stop this folder's, then delete them
  dun sessions stop 2026121 --archive    stop that one, then archive it
  dun sessions prune --older 60d --dry-run
  dun session "which repos" restart      one session's engine, again`

// actEnv is what the actions read and call: replaced in tests.
type actEnv struct {
	ws   string    // the current folder, absolute
	now  time.Time // ages are measured at it
	home string    // dun's home
	// rows lists every session, every folder (the selection's source), and
	// whether dund answered.
	rows func() ([]sesslist.Row, bool)
	// call sends one command to dund and returns its answer.
	call func(session string, payload any) (proto.Event, error)
	in   io.Reader
	out  io.Writer
	errw io.Writer
	tty  bool
}

func defaultActEnv(out, errw io.Writer) (*actEnv, error) {
	ws, err := filepath.Abs(".")
	if err != nil {
		return nil, err
	}
	e := &actEnv{ws: ws, now: time.Now(), home: dunconfig.DunHome(), call: dundCall, in: os.Stdin, out: out, errw: errw, tty: stdinIsTTY()}
	e.rows = func() ([]sesslist.Row, bool) {
		rows, _, up := sesslist.Collect(sesslist.Opts{WS: e.ws, All: true, Dund: tui.DundSessions, Now: e.now})
		return rows, up
	}
	return e, nil
}

func (e *actEnv) archive() string { return filepath.Join(e.home, "sessions-archive") }

// dundCall sends one command to dund on a connection of its own and waits
// for its answer. It does not start dund: with none, no engine runs.
func dundCall(session string, payload any) (proto.Event, error) {
	c, err := net.DialTimeout("unix", dundcli.Socket(dunconfig.DunHome()), time.Second)
	if err != nil {
		return proto.Event{}, errors.New("dund is not running")
	}
	defer c.Close()
	cmd := proto.NewCommand("act1", payload)
	cmd.Session = session
	if err := json.NewEncoder(c).Encode(cmd); err != nil {
		return proto.Event{}, err
	}
	// A stop waits for its engine (a hung one is killed after a bound);
	// --idle stops many.
	_ = c.SetReadDeadline(time.Now().Add(10 * time.Minute))
	dec := json.NewDecoder(bufio.NewReader(c))
	for {
		var ev proto.Event
		if err := dec.Decode(&ev); err != nil {
			return ev, err
		}
		if ev.Re != cmd.CID {
			continue
		}
		if a, ok := ev.Payload.(*proto.Ack); ok && a.Error != "" {
			return ev, errors.New(a.Error)
		}
		return ev, nil
	}
}

// parseAge is a duration with days: 30d, 12h, 90m, 1h30m.
func parseAge(s string) (time.Duration, error) {
	if d, ok := strings.CutSuffix(s, "d"); ok {
		n, err := strconv.Atoi(d)
		if err != nil || n < 0 {
			return 0, fmt.Errorf("%q is not an age (30d, 12h, 90m)", s)
		}
		return time.Duration(n) * 24 * time.Hour, nil
	}
	d, err := time.ParseDuration(s)
	if err != nil || d < 0 {
		return 0, fmt.Errorf("%q is not an age (30d, 12h, 90m)", s)
	}
	return d, nil
}

// match finds the session arg names among rows: its id, a unique id
// prefix, else the rows whose title or last request holds every word of it.
func match(rows []sesslist.Row, arg string) []sesslist.Row {
	for _, r := range rows {
		if r.ID == arg {
			return []sesslist.Row{r}
		}
	}
	var pre []sesslist.Row
	for _, r := range rows {
		if strings.HasPrefix(r.ID, arg) {
			pre = append(pre, r)
		}
	}
	if len(pre) > 0 {
		return pre
	}
	words := strings.Fields(strings.ToLower(arg))
	if len(words) == 0 {
		return nil
	}
	var out []sesslist.Row
	for _, r := range rows {
		text := strings.ToLower(r.Title + " " + r.Last)
		if !slices.ContainsFunc(words, func(w string) bool { return !strings.Contains(text, w) }) {
			out = append(out, r)
		}
	}
	return out
}

// resolve is the one session arg names; else it says why to errw (none, or
// the candidates) and ok is false.
func (e *actEnv) resolve(rows []sesslist.Row, arg, name string) (sesslist.Row, bool) {
	m := match(rows, arg)
	switch len(m) {
	case 1:
		return m[0], true
	case 0:
		fmt.Fprintf(e.errw, "%s: no session matches %q (dun sessions --all lists them)\n", name, arg)
	default:
		fmt.Fprintf(e.errw, "%s: %d sessions match %q; name one by its id:\n", name, len(m), arg)
		for _, r := range m {
			fmt.Fprintln(e.errw, "  "+e.rowLine(r))
		}
	}
	return sesslist.Row{}, false
}

// rowLine is a session in a line: id, status, folder, age, last request.
func (e *actEnv) rowLine(r sesslist.Row) string {
	ask := textfmt.OneLine(r.Title)
	if ask == "" {
		ask = textfmt.OneLine(r.Last)
	}
	return fmt.Sprintf("%s  %-7s  %s  %s  %s", r.ID, r.StatusText(), sesslist.TildeDir(r.Workspace),
		sesslist.Age(r.LastActive, e.now), textfmt.ClipRune(ask, 60))
}

// sessionOneCmd is `dun session <sel> restart|stop`.
func sessionOneCmd(sel, verb string, e *actEnv) int {
	name := "dun session " + verb
	rows, up := e.rows()
	r, ok := e.resolve(rows, sel, name)
	if !ok {
		return 2
	}
	if !up {
		fmt.Fprintf(e.errw, "%s: dund is not running, so no engine runs session %s\n", name, r.ID)
		return 1
	}
	var payload any = &proto.RestartEngine{}
	if verb == "stop" {
		if r.Status != "running" {
			fmt.Fprintf(e.out, "%s has no engine running; nothing to stop\n", r.ID)
			return 0
		}
		payload = &proto.StopEngine{}
	}
	if _, err := e.call(r.ID, payload); err != nil {
		fmt.Fprintf(e.errw, "%s: %v\n", name, err)
		return 1
	}
	if verb == "stop" {
		fmt.Fprintf(e.out, "stopped %s; the conversation is kept (an open question is asked again when it starts)\n", r.ID)
	} else {
		fmt.Fprintf(e.out, "restarted %s; the conversation is kept, an open question is asked again\n", r.ID)
	}
	return 0
}

// sessionStopTreeCmd is `dun session <sel> stop-tree [--json]`
// (proto.StopTree): the sessions under sel stopped. --json prints dund's
// answer (proto.StopAllResult), as the gateway's Stop all reads it.
func sessionStopTreeCmd(sel string, args []string, e *actEnv) int {
	name := "dun session stop-tree"
	asJSON := false
	for _, a := range args {
		if a != "--json" {
			fmt.Fprintf(e.errw, "usage: dun session <sel> stop-tree [--json]\n")
			return 2
		}
		asJSON = true
	}
	rows, up := e.rows()
	r, ok := e.resolve(rows, sel, name)
	if !ok {
		return 2
	}
	if !up {
		fmt.Fprintf(e.errw, "%s: dund is not running, so no engine runs under session %s\n", name, r.ID)
		return 1
	}
	ev, err := e.call(r.ID, &proto.StopTree{})
	if err != nil {
		fmt.Fprintf(e.errw, "%s: %v\n", name, err)
		return 1
	}
	res, ok := ev.Payload.(*proto.StopAllResult)
	if !ok {
		fmt.Fprintf(e.errw, "%s: dund answered %s, not what it stopped (an older dund?)\n", name, ev.Type)
		return 1
	}
	if asJSON {
		b, _ := json.Marshal(res)
		fmt.Fprintln(e.out, string(b))
		return 0
	}
	switch len(res.Agents) {
	case 0:
		fmt.Fprintf(e.out, "nothing ran under %s\n", r.ID)
	default:
		fmt.Fprintf(e.out, "stopped %d under %s: %s\n", len(res.Agents), r.ID, strings.Join(res.Agents, ", "))
	}
	for _, f := range res.Failed {
		fmt.Fprintln(e.out, "not ended: "+f)
	}
	return 0
}

// actOpts is a parsed `dun sessions <verb> …`.
type actOpts struct {
	verb            string
	ids             []string
	here, all, idle bool
	older           time.Duration
	olderSet        bool
	prune, archive  bool
	dry, yes        bool
}

func parseAct(verb string, args []string) (actOpts, error) {
	o := actOpts{verb: verb}
	for i := 0; i < len(args); i++ {
		a := args[i]
		name, inline, hasInline := strings.Cut(a, "=")
		switch name {
		case "--here":
			o.here = true
		case "--all":
			o.all = true
		case "--idle":
			o.idle = true
		case "--prune":
			o.prune = true
		case "--archive":
			o.archive = true
		case "--dry-run":
			o.dry = true
		case "--yes", "-y":
			o.yes = true
		case "--older":
			v := inline
			if !hasInline {
				if i+1 >= len(args) {
					return o, errors.New("--older needs an age (30d, 12h, 90m)")
				}
				i++
				v = args[i]
			}
			d, err := parseAge(v)
			if err != nil {
				return o, err
			}
			o.older, o.olderSet = d, true
		default:
			if strings.HasPrefix(a, "-") {
				return o, fmt.Errorf("unknown flag %s", a)
			}
			o.ids = append(o.ids, a)
		}
	}
	switch {
	case o.here && o.all:
		return o, errors.New("--here or --all, not both")
	case o.prune && o.archive:
		return o, errors.New("--prune deletes, --archive moves: one of them")
	case verb != "stop" && (o.idle || o.prune || o.archive):
		return o, fmt.Errorf("--idle, --prune and --archive go with stop (dun sessions stop --idle --prune)")
	case verb == "restore" && len(o.ids) == 0:
		return o, errors.New("restore: which sessions? give their ids")
	}
	return o, nil
}

// picked is a selected session; named: by the person's id or words.
type picked struct {
	sesslist.Row
	named bool
}

// selectRows applies a selection to rows. ok false: an id matched no
// session or several (said to errw).
func (e *actEnv) selectRows(o actOpts, rows []sesslist.Row, name string) ([]picked, bool) {
	if len(o.ids) > 0 {
		var out []picked
		for _, a := range o.ids {
			r, ok := e.resolve(rows, a, name)
			if !ok {
				return nil, false
			}
			if !slices.ContainsFunc(out, func(p picked) bool { return p.ID == r.ID }) {
				out = append(out, picked{r, true})
			}
		}
		return out, true
	}
	var out []picked
	for _, r := range rows {
		if o.here && !r.Local {
			continue
		}
		if o.olderSet && e.now.Sub(r.LastActive) < o.older {
			continue
		}
		if o.idle && (r.Status != "running" || r.State != proto.SessionIdle || len(r.Clients) > 0 || r.Attached > 0) {
			continue
		}
		out = append(out, picked{Row: r})
	}
	return out, true
}

// sessionsActCmd is `dun sessions stop|prune|archive|restore …`.
func sessionsActCmd(verb string, args []string, e *actEnv) int {
	name := "dun sessions " + verb
	for _, a := range args {
		if a == "-h" || a == "--help" {
			fmt.Fprintln(e.out, sessionsActHelp)
			return 0
		}
	}
	o, err := parseAct(verb, args)
	if err != nil {
		fmt.Fprintf(e.errw, "%s: %v\n\n%s\n", name, err, sessionsActHelp)
		return 2
	}
	if verb == "restore" {
		return e.restore(o, name)
	}
	if verb == "stop" && len(o.ids) == 0 && !o.idle && !o.here && !o.all {
		fmt.Fprintf(e.errw, "%s: which engines? name sessions, or --idle (the ones nothing needs), or --here or --all (every engine there)\n", name)
		return 2
	}
	// prune and archive alone, with no ids: a month idle unless said.
	if verb != "stop" && len(o.ids) == 0 && !o.olderSet {
		o.older, o.olderSet = 30*24*time.Hour, true
	}
	rows, up := e.rows()
	sel, ok := e.selectRows(o, rows, name)
	if !ok {
		return 2
	}
	stopped := map[string]bool{}
	if verb == "stop" {
		var code int
		sel, code = e.stop(o, sel, up, stopped, name)
		if code != 0 || (!o.prune && !o.archive) {
			return code
		}
	}
	mode := "prune"
	if verb == "archive" || o.archive {
		mode = "archive"
	}
	return e.remove(o, withChildren(sel, rows), stopped, mode, up, name)
}

// withChildren is sel with the sessions under each by SpawnedBy, every
// level, each before its parent (the cascade, docs/sessions.md): a prune
// or an archive takes a session's children with it, and the y/N lists
// them. A child is named when its parent is.
func withChildren(sel []picked, rows []sesslist.Row) []picked {
	kids := map[string][]sesslist.Row{}
	for _, r := range rows {
		if r.SpawnedBy != "" {
			kids[r.SpawnedBy] = append(kids[r.SpawnedBy], r)
		}
	}
	// A selected child is walked from its parent, so it comes before it
	// (until 2026-12-29 it came after, and a kept child did not keep its
	// parent in a prune by age); named stays the person's.
	seen := map[string]bool{}
	isNamed := map[string]bool{}
	for _, p := range sel {
		isNamed[p.ID] = p.named
	}
	var out []picked
	var walk func(id string, named bool, depth int)
	walk = func(id string, named bool, depth int) {
		if depth >= 32 {
			return
		}
		for _, r := range kids[id] {
			if !seen[r.ID] {
				seen[r.ID] = true
				n := named || isNamed[r.ID]
				walk(r.ID, n, depth+1)
				out = append(out, picked{Row: r, named: n})
			}
		}
	}
	for _, p := range sel {
		if seen[p.ID] {
			continue
		}
		seen[p.ID] = true
		walk(p.ID, p.named, 0)
		out = append(out, p)
	}
	return out
}

// stop stops the selected engines and returns the selection that goes on
// to --prune or --archive: the stopped ones, and the ones with no engine.
func (e *actEnv) stop(o actOpts, sel []picked, up bool, stopped map[string]bool, name string) ([]picked, int) {
	var live []picked
	var rest []picked
	for _, p := range sel {
		if p.Status == "running" {
			live = append(live, p)
		} else {
			rest = append(rest, p)
		}
	}
	if len(live) == 0 {
		fmt.Fprintln(e.out, "no engine to stop")
		return rest, 0
	}
	if !up {
		fmt.Fprintf(e.errw, "%s: dund is not running\n", name)
		return nil, 1
	}
	verb := "stopped"
	if o.dry {
		verb = "would stop"
	}
	n := 0
	if o.idle {
		// dund decides: it looks again at what needs each engine.
		ids := make([]string, len(live))
		for i, p := range live {
			ids[i] = p.ID
		}
		ev, err := e.call("", &proto.PruneEngines{DryRun: o.dry, IDs: ids})
		if err != nil {
			fmt.Fprintf(e.errw, "%s: %v\n", name, err)
			return nil, 1
		}
		pr, _ := ev.Payload.(*proto.PrunedEngines)
		var done []picked
		for _, p := range live {
			if pr != nil && slices.ContainsFunc(pr.Engines, func(x proto.PrunedEngine) bool { return x.ID == p.ID }) {
				fmt.Fprintln(e.out, verb+" "+e.rowLine(p.Row))
				stopped[p.ID] = true
				done = append(done, p)
				n++
			}
		}
		fmt.Fprintf(e.out, "%s %s\n", verb, textfmt.Plural(n, "idle engine"))
		return append(done, rest...), 0
	}
	var done []picked
	for _, p := range live {
		if !p.named && (p.State == proto.SessionBusy || p.State == proto.SessionAsking) {
			fmt.Fprintf(e.out, "kept %s: %s (name it to stop it)\n", e.rowLine(p.Row), p.State)
			continue
		}
		if !o.dry {
			if _, err := e.call(p.ID, &proto.StopEngine{}); err != nil {
				fmt.Fprintf(e.errw, "%s: %s: %v\n", name, p.ID, err)
				continue
			}
		}
		fmt.Fprintln(e.out, verb+" "+e.rowLine(p.Row))
		stopped[p.ID] = true
		done = append(done, p)
		n++
	}
	fmt.Fprintf(e.out, "%s %s; the conversations are kept\n", verb, textfmt.Plural(n, "engine"))
	return append(done, rest...), 0
}

// removal is one session a prune or an archive takes, and what it says.
type removal struct {
	picked
	stop     bool     // its engine runs: stopped after the y/N (named only)
	open     []string // what is open in it (named only)
	worktree string   // its own worktree, to remove after (clean, merged)
	keepWT   string   // its worktree kept, and why
}

// remove deletes (mode prune) or archives the selected sessions that have
// no engine (or that stop stopped), after a y/N. A named session's engine
// that runs, and one in the tree under it, is stopped after the y/N:
// dund's stop-tree on each named root, then its own engine.
func (e *actEnv) remove(o actOpts, sel []picked, stopped map[string]bool, mode string, up bool, name string) int {
	var take []removal
	kept := map[string]bool{} // a kept child keeps its parent: dund's forget cascades
	keep := func(p picked) {
		for id := p.SpawnedBy; id != "" && !kept[id]; {
			kept[id] = true
			next := ""
			for _, q := range sel {
				if q.ID == id {
					next = q.SpawnedBy
				}
			}
			id = next
		}
	}
	for _, p := range sel {
		if kept[p.ID] {
			fmt.Fprintf(e.out, "kept %s: a session it started is kept\n", p.ID)
			keep(p)
			continue
		}
		rm := removal{picked: p}
		if p.Status == "running" && !stopped[p.ID] {
			if !p.named || !up {
				fmt.Fprintf(e.out, "kept %s: its engine runs (dun sessions stop %s --%s)\n", p.ID, p.ID, mode)
				keep(p)
				continue
			}
			rm.stop = true
		}
		if open := harness.SessionOpenWork(p.Workspace, p.ID); len(open) > 0 {
			if !p.named {
				fmt.Fprintf(e.out, "kept %s: %s (name it to %s it)\n", p.ID, strings.Join(open, "; "), mode)
				keep(p)
				continue
			}
			rm.open = open
		}
		rm.worktree, rm.keepWT = ownWorktree(p.Workspace, p.ID)
		take = append(take, rm)
	}
	if len(take) == 0 {
		fmt.Fprintf(e.out, "nothing to %s\n", mode)
		return 0
	}
	for _, rm := range take {
		line := "  " + e.rowLine(rm.Row)
		if rm.SpawnedBy != "" && slices.ContainsFunc(take, func(x removal) bool { return x.ID == rm.SpawnedBy }) {
			line += "  [started by " + rm.SpawnedBy + "]"
		}
		if len(rm.open) > 0 {
			line += "  [open: " + strings.Join(rm.open, "; ") + "]"
		}
		fmt.Fprintln(e.out, line)
		if rm.keepWT != "" {
			fmt.Fprintln(e.out, "    keeps "+rm.keepWT)
		}
	}
	what := textfmt.Plural(len(take), "session")
	running := 0
	for _, rm := range take {
		if rm.stop {
			running++
		}
	}
	stops := ""
	if running > 0 {
		stops = "stops " + textfmt.Plural(running, "running engine") + " first, then "
	}
	question := stops + "deletes " + what + "; this cannot be undone. Delete them?"
	if mode == "archive" {
		question = stops + "archives " + what + " to " + e.archive() + " (dun sessions restore <id> brings one back). Archive them?"
	}
	if o.dry {
		verb := "delete"
		if mode == "archive" {
			verb = "archive"
		}
		if running > 0 {
			verb = "stop " + textfmt.Plural(running, "running engine") + ", then " + verb
		}
		fmt.Fprintf(e.out, "dry run: would %s %s\n", verb, what)
		return 0
	}
	if !e.confirm(o, question, name) {
		return 1
	}
	if running > 0 {
		if !e.stopTrees(take, name) {
			return 1
		}
		fmt.Fprintf(e.out, "stopped %s\n", textfmt.Plural(running, "running engine"))
	}
	n := 0
	for _, rm := range take {
		if up {
			// Its record and UI state; a session dund does not know is fine.
			_, _ = e.call(rm.ID, &proto.Forget{})
		}
		var err error
		if mode == "archive" {
			_, err = harness.ArchiveSession(e.archive(), e.home, rm.Workspace, rm.ID, e.now)
		} else {
			_, err = harness.DeleteSession(rm.Workspace, rm.ID)
		}
		if err != nil {
			fmt.Fprintf(e.errw, "%s: %s: %v\n", name, rm.ID, err)
			continue
		}
		if rm.worktree != "" {
			if err := harness.RemoveWorktree(rm.Workspace, rm.worktree, harness.LoadSessionMeta(rm.Workspace, rm.ID).Branch); err != nil {
				fmt.Fprintf(e.errw, "%s: %s: its worktree %s: %v\n", name, rm.ID, rm.worktree, err)
			}
		}
		n++
	}
	if mode == "archive" {
		fmt.Fprintf(e.out, "archived %s to %s; dun sessions restore <id> brings one back, dun prune deletes the archive\n", textfmt.Plural(n, "session"), e.archive())
	} else {
		fmt.Fprintf(e.out, "deleted %s\n", textfmt.Plural(n, "session"))
	}
	return 0
}

// stopTrees stops the engines take runs: dund's stop-tree on each root of
// take (a session whose spawner take does not hold) with one running under
// it, then each running root's own engine. false: one did not stop (said
// to errw), and nothing is removed.
func (e *actEnv) stopTrees(take []removal, name string) bool {
	in := map[string]bool{}
	for _, rm := range take {
		in[rm.ID] = true
	}
	rootOf := func(rm removal) string {
		id := rm.ID
		for depth := 0; depth < 32; depth++ {
			i := slices.IndexFunc(take, func(x removal) bool { return x.ID == id })
			if i < 0 || !in[take[i].SpawnedBy] {
				return id
			}
			id = take[i].SpawnedBy
		}
		return id
	}
	treeOf := map[string]bool{} // roots with a running session under them
	for _, rm := range take {
		if r := rootOf(rm); rm.stop && r != rm.ID {
			treeOf[r] = true
		}
	}
	ok := true
	for _, rm := range take {
		if !treeOf[rm.ID] {
			continue
		}
		if _, err := e.call(rm.ID, &proto.StopTree{}); err != nil {
			fmt.Fprintf(e.errw, "%s: the sessions under %s: %v\n", name, rm.ID, err)
			ok = false
		}
	}
	for _, rm := range take {
		if rm.stop && rootOf(rm) == rm.ID {
			if _, err := e.call(rm.ID, &proto.StopEngine{}); err != nil {
				fmt.Fprintf(e.errw, "%s: %s: %v\n", name, rm.ID, err)
				ok = false
			}
		}
	}
	return ok
}

// ownWorktree is a session's own worktree to remove with it (clean, its
// branch merged), or why it is kept; both "" when it has none.
func ownWorktree(ws, id string) (remove, keep string) {
	m := harness.LoadSessionMeta(ws, id)
	if m.WorktreePath == "" {
		return "", ""
	}
	if _, err := os.Stat(m.WorktreePath); err != nil {
		return "", ""
	}
	for _, w := range harness.ScanWorktrees(ws) {
		if filepath.Clean(w.Path) != filepath.Clean(m.WorktreePath) {
			continue
		}
		if w.HoldsWork() {
			return "", "its worktree " + m.WorktreePath + ": " + strings.Join(strings.Fields(w.Summary()), " ")
		}
		return m.WorktreePath, ""
	}
	return "", "its worktree " + m.WorktreePath + ": git does not list it"
}

// confirm asks y/N on a terminal; --yes is the answer off one.
func (e *actEnv) confirm(o actOpts, question, name string) bool {
	if o.yes {
		return true
	}
	if !e.tty {
		fmt.Fprintf(e.errw, "%s: not on a terminal: --yes to go ahead, --dry-run to list\n", name)
		return false
	}
	fmt.Fprint(e.out, question+" [y/N] ")
	line, _ := bufio.NewReader(e.in).ReadString('\n')
	if a := strings.ToLower(strings.TrimSpace(line)); a == "y" || a == "yes" {
		return true
	}
	fmt.Fprintln(e.out, "nothing done")
	return false
}

// restore puts archived sessions back.
func (e *actEnv) restore(o actOpts, name string) int {
	all := harness.ArchivedSessions(e.archive())
	code := 0
	for _, id := range o.ids {
		var m []harness.ArchivedSession
		for _, a := range all {
			if a.Manifest.ID == id {
				m = []harness.ArchivedSession{a}
				break
			}
			if strings.HasPrefix(a.Manifest.ID, id) {
				m = append(m, a)
			}
		}
		switch len(m) {
		case 0:
			fmt.Fprintf(e.errw, "%s: no archived session %q in %s\n", name, id, e.archive())
			code = 2
			continue
		case 1:
		default:
			fmt.Fprintf(e.errw, "%s: %d archived sessions start %q; give more of the id\n", name, len(m), id)
			code = 2
			continue
		}
		if o.dry {
			fmt.Fprintf(e.out, "would restore %s to %s\n", m[0].Manifest.ID, sesslist.TildeDir(m[0].Manifest.Workspace))
			continue
		}
		man, err := harness.RestoreSession(m[0].Dir)
		if err != nil {
			fmt.Fprintf(e.errw, "%s: %s: %v\n", name, id, err)
			code = 1
			continue
		}
		fmt.Fprintf(e.out, "restored %s to %s: dun --resume %s there opens it\n", man.ID, sesslist.TildeDir(man.Workspace), man.ID)
	}
	return code
}

const pruneHelp = `dun prune — delete the session archive

  dun prune [--older D] [--dry-run] [--yes]

Lists ~/.dun/sessions-archive (what dun sessions archive moved there), each
day with its sessions and size, then asks before it deletes them. Nothing
outside the archive is touched.

  --older D   only the days archived more than D ago (30d, 12h)
  --dry-run   list, delete nothing
  --yes       no y/N question (needed off a terminal)`

// pruneCmd is `dun prune`: the archive, deleted.
func pruneCmd(args []string, e *actEnv) int {
	o := actOpts{verb: "prune"}
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "-h" || a == "--help":
			fmt.Fprintln(e.out, pruneHelp)
			return 0
		case a == "--dry-run":
			o.dry = true
		case a == "--yes" || a == "-y":
			o.yes = true
		case a == "--older" && i+1 < len(args), strings.HasPrefix(a, "--older="):
			v, ok := strings.CutPrefix(a, "--older=")
			if !ok {
				i++
				v = args[i]
			}
			d, err := parseAge(v)
			if err != nil {
				fmt.Fprintln(e.errw, "dun prune:", err)
				return 2
			}
			o.older, o.olderSet = d, true
		default:
			fmt.Fprintf(e.errw, "dun prune: unknown argument %q\n\n%s\n", a, pruneHelp)
			return 2
		}
	}
	days, _ := os.ReadDir(e.archive())
	type day struct {
		name     string
		n        int
		bytes    int64
		old, new time.Time
	}
	var take []day
	for _, d := range days {
		t, err := time.ParseInLocation("2006-01-02", d.Name(), time.Local)
		if !d.IsDir() || err != nil {
			continue
		}
		if o.olderSet && e.now.Sub(t) < o.older {
			continue
		}
		dd := day{name: d.Name()}
		dir := filepath.Join(e.archive(), d.Name())
		mans, _ := filepath.Glob(filepath.Join(dir, "*", "*", harness.ManifestName))
		dd.n = len(mans)
		_ = filepath.WalkDir(dir, func(p string, de os.DirEntry, err error) error {
			if err != nil || de.IsDir() {
				return nil
			}
			if info, err := de.Info(); err == nil {
				dd.bytes += info.Size()
				if strings.HasSuffix(p, ".jsonl") && strings.Count(filepath.Base(p), ".") == 1 {
					if dd.old.IsZero() || info.ModTime().Before(dd.old) {
						dd.old = info.ModTime()
					}
					if info.ModTime().After(dd.new) {
						dd.new = info.ModTime()
					}
				}
			}
			return nil
		})
		take = append(take, dd)
	}
	if len(take) == 0 {
		fmt.Fprintf(e.out, "nothing archived to delete in %s\n", e.archive())
		return 0
	}
	n, size := 0, int64(0)
	for _, d := range take {
		span := ""
		if !d.old.IsZero() {
			span = "  sessions from " + d.old.Format("2006-01-02") + " to " + d.new.Format("2006-01-02")
		}
		fmt.Fprintf(e.out, "  %s  %s  %s%s\n", d.name, textfmt.Plural(d.n, "session"), mib(d.bytes), span)
		n += d.n
		size += d.bytes
	}
	question := fmt.Sprintf("delete %s archived (%s)? this cannot be undone", textfmt.Plural(n, "session"), mib(size))
	if o.dry {
		fmt.Fprintln(e.out, "dry run: would "+question[:strings.Index(question, "?")])
		return 0
	}
	if !e.confirm(o, question, "dun prune") {
		return 1
	}
	for _, d := range take {
		if err := os.RemoveAll(filepath.Join(e.archive(), d.name)); err != nil {
			fmt.Fprintln(e.errw, "dun prune:", err)
			return 1
		}
	}
	fmt.Fprintf(e.out, "deleted %s, freed %s\n", textfmt.Plural(n, "archived session"), mib(size))
	return 0
}

func mib(b int64) string {
	if b < 1<<20 {
		return fmt.Sprintf("%d KB", (b+1023)/1024)
	}
	return fmt.Sprintf("%.1f MB", float64(b)/(1<<20))
}
