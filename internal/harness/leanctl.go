package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/ctl"
	"github.com/iodesystems/dun/internal/leanplan"
)

// The lean session's control socket (docs/lean.md "Control socket"): the
// root opens it at <isoTmp>/ctl.sock (else $DUN_HOME/run/<sid>.sock), and
// every harness of the process, the root and its children, has a token on
// it. The parent's token may change the plan and run sub-agents; a child's
// may only ask (v1: no plan changes, no grandchildren).

// leanState is a lean harness's: its token, and on the root the socket, the
// plan's last valid text and which child works which step.
type leanState struct {
	srv   *ctl.Server // the root's
	token string
	sock  string
	// person is the root's person token (ctl.RolePerson) and the file it
	// is in, for `dun mcp … --session` from the person's shell: never in
	// an exec env, never under a container mount.
	person, personFile string
	// ownDir is an in-memory session's socket dir (ctlPaths), removed at
	// Close: the socket, the dunctl link and the mcpx lib are in it.
	ownDir string
	// listChanged coalesces this harness's servers' tools/list_changed (coalesce.go).
	listChanged coalescer
	// announcing is the leanMCPAnnounce runs in flight: they write the lib
	// dir, so Close waits for them (leanClose).
	announcing sync.WaitGroup

	mu sync.Mutex
	// checks are the done-when checks running, by step (leancheck.go).
	checks map[string]*checkFlight
	// lastText is the plan file's text as dun last wrote or kept it
	// (leanplanfile.go); the plan itself is the session's plan store.
	lastText string
	// preamble is the plan file's free text before its first step
	// (leanSetPreamble).
	preamble string
	// bashing counts each child's bash calls running, and notes is a
	// plan file notice for a writer that another check found its change
	// (leanPlanCheckLocked; root).
	bashing map[*Harness]int
	notes   map[*Harness]string
	// steps maps a step id to the child working it (root).
	steps map[string]int
	// tells are changes of a step a child works, for that child, sent once
	// lean.mu is let go (leanplantell.go; root).
	tells []leanTell
	// The step-up (leaneffort.go): failed results in a row, levels up, and
	// the step they count for.
	fails, bump int
	bumpStep    string
	// recap is a `dunctl recap` waiting for its bash call to return (leanrecap.go).
	recap *recapParams
	// Auto-advance (leanadvance.go, root): the parent's step, whether the
	// model started it, the level saved when it was given, the last notice
	// and the last effort event (each said once).
	mine        string
	mineByModel bool
	saved       string
	lastNotice  string
	lastEffort  EffortNote
	// mineAt is rootRounds when mine was given (leango.go: a step dun gave
	// and the parent has not worked yet can still go to a sub-agent).
	mineAt int
	// goSaid is the steps the last plan-go notice named (leanGoNotice).
	goSaid map[string]bool
	// lastStuck is the last stuck-steps notice (leanStuckText), said once
	// per change.
	lastStuck string
	// The steps' records (leanconduct.go, root): each step's runs, reopens
	// and join; the root's last usage (its rounds count toward its own
	// step); joins in flight; whether every step closed was said.
	stats     map[string]*stepStat
	rootUsage agent.TokenUsage
	// closeMark is the root's usage and round count at the last step close
	// (or the import): the next close's since_prev counts from it.
	closeMark   StepTokens
	rootRounds  int
	closeRounds int
	joining     int
	finished    bool
	tickAgain   bool
	conductMu   sync.Mutex
	// importPath is the file the plan was imported from (leanimport.go);
	// endWritten: the session's end wrote the result file.
	importPath string
	endWritten bool
	// linted: the plan-check warnings already said (leanlint.go), so a
	// step that did not change is not warned about again.
	linted map[string]bool
	// linkMu orders the writes into this harness's mcpx lib dir (leanmcp.go).
	linkMu sync.Mutex
	// The prompt's MCP section, made once (leanMCPSection), and the lines
	// the model was last told.
	mcpDone    bool
	mcpSection string
	mcpLines   map[string]string
	// directTools is the direct servers' tools in the model's list at the
	// last rebuild, by server (leandirect.go); directInit: one was made.
	directTools map[string][]string
	directInit  bool
	// jsByPath: bash's node does not take NODE_OPTIONS's --import, so the
	// prompt says to import by $DUN_MCP_JS (leanMCPEnv); nodeVersions is a
	// container image's `node --version` ("" none), probed once (root).
	jsByPath     bool
	nodeVersions map[string]string
}

// leanRoot is the harness that owns the socket and the plan.
func (h *Harness) leanRoot() *Harness {
	r := h
	for r.parent != nil {
		r = r.parent
	}
	return r
}

// leanStart opens the socket (root) and gives this harness its token.
// Before the exec backend's environment is set (withExecEnv).
func (h *Harness) leanStart() error {
	h.lean.token = ctl.NewToken()
	root := h.leanRoot()
	role := ctl.RoleParent
	if h.parent != nil {
		role = ctl.RoleChild
	} else {
		srv, err := ctl.Listen(h.ctlPaths()...)
		if err != nil {
			return err
		}
		root.lean.srv = srv
		h.leanHandlers(srv)
		h.leanPlanInit()
	}
	if root.lean.srv == nil {
		return errors.New("lean: no control socket")
	}
	h.lean.sock = root.lean.srv.Path()
	root.lean.srv.Allow(h.lean.token, ctl.Caller{Session: h.SessionID(), Role: role, Ref: h})
	if h.parent == nil && h.cfg.SessionFile != "" {
		tok := ctl.NewToken()
		if p, err := ctl.WritePersonToken(h.SessionID(), DunHome(), tok); err != nil {
			log.Printf("dun: lean: no person token (dun mcp … --session will not work): %v", err)
		} else {
			h.lean.person, h.lean.personFile = tok, p
			root.lean.srv.Allow(tok, ctl.Caller{Session: h.SessionID(), Role: ctl.RolePerson, Ref: h})
		}
	}
	if err := h.leanMCPLib(); err != nil { // dun_mcp and @iodesystems/dun-mcp (leanmcplib.go)
		log.Printf("dun: lean: the mcpx runtimes not written: %v", err)
	}
	return nil
}

// leanClose revokes the token, and on the root closes the socket.
func (h *Harness) leanClose() {
	h.lean.announcing.Wait() // a relink in flight writes the lib dir
	root := h.leanRoot()
	if root.lean.srv == nil {
		return
	}
	root.lean.srv.Revoke(h.lean.token)
	if h.parent == nil {
		if st := h.BoostStats(); st.Searches > 0 {
			log.Printf("dun: search boost: %+v", st)
		}
		if h.lean.person != "" {
			root.lean.srv.Revoke(h.lean.person)
			_ = os.Remove(h.lean.personFile)
		}
		root.lean.srv.Close()
		if h.lean.ownDir != "" {
			_ = os.RemoveAll(h.lean.ownDir)
		}
	}
}

// ctlPaths are where the root's socket may go, in order.
func (h *Harness) ctlPaths() []string {
	var out []string
	if t := h.isoTmp(); t != "" {
		out = append(out, filepath.Join(t, "ctl.sock"))
	}
	if id := h.SessionID(); id != "" {
		out = append(out, filepath.Join(DunHome(), "run", id+".sock"))
	}
	// An in-memory session: a dir of its own.
	if len(out) == 0 {
		if d, err := os.MkdirTemp("", "dun-ctl-"); err == nil {
			out = append(out, filepath.Join(d, "ctl.sock"))
			h.lean.ownDir = d
		}
	}
	return out
}

// leanEnv is the lean part of bash's environment: the session, the socket,
// this harness's token and the plan file.
func (h *Harness) leanEnv() []string {
	if h.lean.token == "" {
		return nil
	}
	return []string{"DUN_SESSION=" + h.SessionID(), "DUN_CTL=" + h.lean.sock, "DUN_SESSION_TOKEN=" + h.lean.token,
		"DUN_PLAN=" + h.leanPlanPath()}
}

// leanBinary is the dun binary bash runs as dunctl (`dunctl plan …`):
// this one. A test sets a dun it built.
var leanBinary = os.Executable

// leanBin is Config.LeanBin, else leanBinary.
func (h *Harness) leanBin() (string, error) {
	if h.cfg.LeanBin != "" {
		return h.cfg.LeanBin, nil
	}
	return leanBinary()
}

// leanBinDir is a dir with only `dunctl` in it (a link to this binary: run
// by that name it is the model-facing CLI alone), for bash's PATH on the
// host. dun itself is not put on the model's PATH.
func (h *Harness) leanBinDir() string {
	exe, err := h.leanBin()
	if err != nil {
		return ""
	}
	base := h.leanRoot().isoTmp()
	if base == "" {
		base = filepath.Dir(h.lean.sock)
	}
	dir := filepath.Join(base, "bin")
	if os.MkdirAll(dir, 0o700) != nil {
		return ""
	}
	// dunctl only: a link an older dun left here (bin/dun) is removed.
	if ents, err := os.ReadDir(dir); err == nil {
		for _, e := range ents {
			if e.Name() != ctl.Cmd {
				_ = os.Remove(filepath.Join(dir, e.Name()))
			}
		}
	}
	link := filepath.Join(dir, ctl.Cmd)
	if cur, err := os.Readlink(link); err != nil || cur != exe {
		_ = os.Remove(link)
		if os.Symlink(exe, link) != nil {
			return ""
		}
	}
	return dir
}

// text is a handler's answer for the reader.
func text(s string) ctl.Text { return ctl.Text{Text: s} }

type planParams struct {
	ID        string   `json:"id"`
	Title     string   `json:"title"`
	Effort    string   `json:"effort"`
	Agent     string   `json:"agent"`
	Isolation string   `json:"isolation"`
	Needs     []string `json:"needs"`
	DoneWhen  string   `json:"done_when"`
	Report    string   `json:"report"`
	Files     []string `json:"files"`
	Risks     string   `json:"risks"`
	Body      string   `json:"body"`
	Account   string   `json:"account"`
	Reason    string   `json:"reason"`
	Step      string   `json:"step"`
	Message   string   `json:"message"`
	Question  string   `json:"question"`
	Set       []string `json:"set"`
	Text      string   `json:"text"`
	Path      string   `json:"path"`
	Replace   bool     `json:"replace"`
	Tier      string   `json:"tier"`
	Model     string   `json:"model"`
	Dry       bool     `json:"dry"`
	// CheckTimeout bounds plan.close's done-when check (a Go duration or seconds).
	CheckTimeout string `json:"check_timeout"`
	// ctx is the request's: it ends when the client goes (not from JSON).
	ctx context.Context
	N   string `json:"n"`
}

// parentOnly refuses a child's token on a parent's operation.
func parentOnly(c ctl.Caller) (*Harness, error) {
	h, _ := c.Ref.(*Harness)
	if h == nil {
		return nil, errors.New("no session for this token")
	}
	if c.Role != ctl.RoleParent {
		return nil, errors.New("not allowed: " + depthRefusal() + ". A sub-agent edits only the details of its own step " +
			"in the plan file; to ask, dunctl ask \"<question>\"")
	}
	return h, nil
}

// leanHandlers are the socket's methods.
func (h *Harness) leanHandlers(srv *ctl.Server) {
	h.leanRecapHandler(srv) // dunctl recap (leanrecap.go)
	plan := func(f func(h *Harness, p planParams) (string, error)) ctl.Handler {
		return func(ctx context.Context, c ctl.Caller, raw json.RawMessage) (any, error) {
			ph, err := parentOnly(c)
			if err != nil {
				return nil, err
			}
			var p planParams
			if len(raw) > 0 {
				if err := json.Unmarshal(raw, &p); err != nil {
					return nil, err
				}
			}
			p.ctx = ctx
			out, err := f(ph, p)
			if err != nil {
				return nil, err
			}
			return text(out), nil
		}
	}
	srv.Handle("plan.add", plan(func(h *Harness, p planParams) (string, error) {
		var added *taskgraph.Node
		err := h.leanPlanEdit(func(pl *taskgraph.Graph) error {
			s, err := leanplan.Add(pl, p.Title, p.Effort, p.Needs, p.DoneWhen, p.Report, p.Body)
			if err == nil {
				leanplan.SetMeta(s, leanplan.MetaAgent, strings.ToLower(strings.TrimSpace(p.Agent)))
				leanplan.SetMeta(s, leanplan.MetaIsolation, strings.ToLower(strings.TrimSpace(p.Isolation)))
				leanplan.SetMeta(s, leanplan.MetaFiles, strings.Join(leanplan.List(strings.Join(p.Files, ",")), ", "))
				leanplan.SetMeta(s, leanplan.MetaRisks, strings.Join(strings.Fields(p.Risks), " "))
			}
			added = s
			return err
		})
		if err != nil {
			return "", err
		}
		h.leanSettle() // the first ready step is the parent's (leanadvance.go)
		return fmt.Sprintf("Added step %s [ ] %s.", added.ID, added.Title) + h.leanLint(), nil
	}))
	status := func(to taskgraph.Status, why func(planParams) string, done string) ctl.Handler {
		return plan(func(h *Harness, p planParams) (string, error) {
			// Starting the parent's own [>] step (one dun gave it) is taking it.
			// Under conduct the main session does not work steps: a blocked
			// one is its to decide, and that one it may start.
			if n := h.leanPlanNow().Get(p.ID); to == taskgraph.Doing && n != nil && n.Status == taskgraph.Todo && h.leanConductOn() {
				return "", fmt.Errorf("conductor mode: dun gives ready steps to sub-agents and the main session does not work them; "+
					"a step is yours to start only when it is blocked (dunctl agent run --step %s gives it to a sub-agent now)", p.ID)
			}
			if n := h.leanPlanNow().Get(p.ID); to == taskgraph.Doing && n != nil && n.Status == taskgraph.Doing &&
				!childOwned(n) && !h.leanStepHasChild(p.ID) {
				h.leanStartByModel(p.ID)
				return fmt.Sprintf("Step %s is %s.", p.ID, done), nil
			}
			ran := false
			if to == taskgraph.Done {
				timeout, err := checkTimeoutFor(p.CheckTimeout)
				if err != nil {
					return "", err
				}
				if p.ctx == nil {
					p.ctx = context.Background()
				}
				ran, err = h.leanCloseCheck(p.ctx, p.ID, timeout)
				if err != nil {
					return "", err
				}
			}
			// Another close that waited on the same check may apply it first:
			// the step is closed by that check, and this close succeeded too.
			already := false
			err := h.leanPlanEdit(func(pl *taskgraph.Graph) error {
				if n := pl.Get(p.ID); ran && n != nil && n.Status == taskgraph.Done {
					already = true
					return nil
				}
				// Closing a todo step starts it first (the pilot's model closed
				// todo steps 5 times in 3 of 5 trials); a child's is refused.
				if n := pl.Get(p.ID); n != nil && to == taskgraph.Done && n.Status == taskgraph.Todo {
					if strings.HasPrefix(n.Owner, "child ") {
						return fmt.Errorf("step %s is %s's; its report arrives as a notice", p.ID, n.Owner)
					}
					if err := leanplan.SetStatus(pl, p.ID, taskgraph.Doing, ""); err != nil {
						return err
					}
				}
				return leanplan.SetStatus(pl, p.ID, to, why(p))
			})
			if err != nil {
				return "", err
			}
			if already {
				return fmt.Sprintf("Step %s is %s.", p.ID, done) + h.leanReadyLine(), nil
			}
			released := ""
			if to == taskgraph.Done || to == taskgraph.Dropped {
				released = h.leanStepRelease(p.ID) // its child is dismissed (agentlimits.go)
			}
			if to == taskgraph.Done {
				h.leanMarkClosed(p.ID)
			}
			if to == taskgraph.Doing {
				h.leanStartByModel(p.ID) // the model's choice wins
			}
			h.leanSettle()
			return fmt.Sprintf("Step %s is %s.", p.ID, done) + released + h.leanReadyLine(), nil
		})
	}
	none := func(planParams) string { return "" }
	srv.Handle("plan.start", status(taskgraph.Doing, none, "[>] doing"))
	srv.Handle("plan.close", status(taskgraph.Done, func(p planParams) string { return p.Account }, "[x] done"))
	srv.Handle("plan.block", status(taskgraph.Blocked, func(p planParams) string { return p.Reason }, "[!] blocked"))
	srv.Handle("plan.drop", status(taskgraph.Dropped, func(p planParams) string { return p.Reason }, "[-] dropped"))
	srv.Handle("plan.needs", plan(func(h *Harness, p planParams) (string, error) {
		needs := p.Set
		if len(needs) == 1 && strings.EqualFold(needs[0], "none") {
			needs = nil
		}
		err := h.leanPlanEdit(func(pl *taskgraph.Graph) error {
			return leanplan.SetNeeds(pl, p.ID, needs)
		})
		if err != nil {
			return "", err
		}
		h.leanSettle()
		list := "none"
		if len(needs) > 0 {
			list = strings.Join(needs, ",")
		}
		return fmt.Sprintf("Step %s needs: %s.", p.ID, list) + h.leanReadyLine(), nil
	}))
	// What a close of step N is about to run, for dunctl to say on stderr
	// before the close (ctl.Verb.Announce): a close ran its check for
	// minutes with no word that it ran anything, and the agent ran the same
	// command beside it (a server on one fixed port). "" when the close
	// runs no check.
	srv.Handle("plan.check_command", plan(func(h *Harness, p planParams) (string, error) {
		n := h.leanPlanNow().Get(p.ID)
		if !h.leanCloseRuns(n) {
			return "", nil
		}
		cmd := leanplan.CheckCommand(n.DoneWhen)
		if cmd == "" {
			return "", nil
		}
		timeout, err := checkTimeoutFor(p.CheckTimeout)
		if err != nil {
			return "", err
		}
		h.lean.mu.Lock()
		f := h.lean.checks[p.ID]
		h.lean.mu.Unlock()
		if f != nil {
			return fmt.Sprintf("waiting on step %s's done-when check, running %s: `%s` (do not run it yourself too)",
				p.ID, time.Since(f.start).Round(time.Second), cmd), nil
		}
		return fmt.Sprintf("running step %s's done-when: `%s` (up to %s; do not run it yourself too)", p.ID, cmd, timeout), nil
	}))
	srv.Handle("plan.show", plan(func(h *Harness, p planParams) (string, error) {
		pl := h.leanPlanNow()
		if p.ID == "" {
			return leanplan.Show(pl), nil
		}
		if pl.Get(p.ID) == nil {
			return "", fmt.Errorf("no step %s", p.ID)
		}
		return leanplan.Section(pl, p.ID), nil
	}))
	srv.Handle("plan.import", plan(func(h *Harness, p planParams) (string, error) {
		return h.LeanPlanImport(p.Text, p.Path, p.Replace)
	}))
	srv.Handle("plan.result", plan(func(h *Harness, p planParams) (string, error) {
		path, err := h.LeanWriteResult("command", p.Path)
		if err != nil {
			return "", err
		}
		return "Wrote " + path + ".", nil
	}))
	srv.Handle("plan.reopen", plan(func(h *Harness, p planParams) (string, error) {
		return h.leanReopen(p.ID, p.Reason)
	}))
	srv.Handle("agent.run", plan(func(h *Harness, p planParams) (string, error) {
		out, err := h.leanAgentRunWith(p.Step, stepDispatch{tier: p.Tier, model: p.Model, effort: p.Effort})
		if err == nil {
			h.leanSettle() // the parent's own step handed off: its level back, the next step
		}
		return out, err
	}))
	srv.Handle("plan.go", plan(func(h *Harness, p planParams) (string, error) {
		return h.leanGo(p.Dry) // leango.go
	}))
	srv.Handle("plan.set-agent-max", plan(func(h *Harness, p planParams) (string, error) {
		return h.leanSetAgentMax(p.N) // leango.go
	}))
	srv.Handle("agent.tell", plan(func(h *Harness, p planParams) (string, error) {
		sa, err := h.leanAgentOn(p.Step)
		if err != nil {
			return "", err
		}
		if strings.TrimSpace(p.Message) == "" {
			return "", errors.New(`a message: dunctl agent tell N "<msg>"`)
		}
		return sa.tell(p.Message), nil
	}))
	srv.Handle("agent.stop", plan(func(h *Harness, p planParams) (string, error) {
		if h.unqueueStep(p.Step) {
			h.leanSettle()
			return "Step " + p.Step + "'s queued sub-agent will not start. Step " + p.Step + " stays as it is.", nil
		}
		sa, err := h.leanAgentOn(p.Step)
		if err != nil {
			return "", err
		}
		h.leanStepEnded(p.Step)
		out := sa.quit() + " Step " + p.Step + " stays as it is."
		h.leanSettle()
		return out, nil
	}))
	h.leanAskHandler(srv)      // dunctl ask (leanask.go)
	h.leanLsHandlers(srv)      // agent.ls, bash.* (leanls.go)
	h.leanSkillHandlers(srv)   // skill.ls, skill.show (leanskill.go)
	h.leanMCPHandlers(srv)     // mcp.* (leanmcp.go, docs/mcpx-protocol.md)
	h.leanMemoryHandlers(srv)  // memory.* (leanmemory.go)
	h.leanSearchHandler(srv)   // search (leansearch.go)
	h.leanLoopHandlers(srv)    // loop.* (leanloop.go)
	h.leanSessionHandlers(srv) // session.*, sessions (leansession.go)
}

// leanReadyLine is " Ready: 3, 4." after a change, "" for none.
func (h *Harness) leanReadyLine() string {
	ready := leanplan.Ready(h.leanPlanNow())
	if len(ready) == 0 {
		return ""
	}
	return " Ready: " + strings.Join(ready, ", ") + "."
}
