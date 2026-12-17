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
	"github.com/iodesystems/dun/internal/planfile"
)

// The session's control socket (docs/sessions.md "Control socket"): the
// root opens it at <isoTmp>/ctl.sock (else $DUN_HOME/run/<sid>.sock), and
// every harness of the process, the root and its children, has a token on
// it. The parent's token may change the plan and run sub-agents; a child's
// may only ask (v1: no plan changes, no grandchildren).

// controlState is a harness's: its token, and on the root the socket, the
// plan's last valid text and which child works which step.
type controlState struct {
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
	// announcing is the mCPAnnounce runs in flight: they write the lib
	// dir, so Close waits for them (close).
	announcing sync.WaitGroup

	mu sync.Mutex
	// checks are the done-when checks running, by step (check.go).
	checks map[string]*checkFlight
	// lastText is the plan file's text as dun last wrote or kept it
	// (planfile.go); the plan itself is the session's plan store.
	lastText string
	// preamble is the plan file's free text before its first step
	// (setPreamble).
	preamble string
	// bashing counts each child's bash calls running, and notes is a
	// plan file notice for a writer that another check found its change
	// (planCheckLocked; root).
	bashing map[*Harness]int
	notes   map[*Harness]string
	// steps maps a step id to the child working it (root).
	steps map[string]int
	// tells are changes of a step a child works, for that child, sent once
	// control.mu is let go (plantell.go; root).
	tells []tell
	// The step-up (effortctl.go): failed results in a row, levels up, and
	// the step they count for.
	fails, bump int
	bumpStep    string
	// recap is a `dunctl recap` waiting for its bash call to return (recapctl.go).
	recap *recapParams
	// Auto-advance (advance.go, root): the parent's step, whether the
	// model started it, the level saved when it was given, the last notice
	// and the last effort event (each said once).
	mine        string
	mineByModel bool
	saved       string
	lastNotice  string
	lastEffort  EffortNote
	// mineAt is rootRounds when mine was given (go.go: a step dun gave
	// and the parent has not worked yet can still go to a sub-agent).
	mineAt int
	// goSaid is the steps the last plan-go notice named (goNotice).
	goSaid map[string]bool
	// lastStuck is the last stuck-steps notice (stuckText), said once
	// per change.
	lastStuck string
	// The steps' records (conduct.go, root): each step's runs, reopens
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
	// importPath is the file the plan was imported from (import.go);
	// endWritten: the session's end wrote the result file.
	importPath string
	endWritten bool
	// linted: the plan-check warnings already said (lint.go), so a
	// step that did not change is not warned about again.
	linted map[string]bool
	// linkMu orders the writes into this harness's mcpx lib dir (mcpctl.go).
	linkMu sync.Mutex
	// The prompt's MCP section, made once (mCPSection), and the lines
	// the model was last told.
	mcpDone    bool
	mcpSection string
	mcpLines   map[string]string
	// directTools is the direct servers' tools in the model's list at the
	// last rebuild, by server (direct.go); directInit: one was made.
	directTools map[string][]string
	directInit  bool
	// jsByPath: bash's node does not take NODE_OPTIONS's --import, so the
	// prompt says to import by $DUN_MCP_JS (mCPEnv); nodeVersions is a
	// container image's `node --version` ("" none), probed once (root).
	jsByPath     bool
	nodeVersions map[string]string
}

// root is the harness that owns the socket and the plan.
func (h *Harness) root() *Harness {
	r := h
	for r.parent != nil {
		r = r.parent
	}
	return r
}

// start opens the socket (root) and gives this harness its token.
// Before the exec backend's environment is set (withExecEnv).
func (h *Harness) start() error {
	h.control.token = ctl.NewToken()
	root := h.root()
	role := ctl.RoleParent
	if h.parent != nil {
		role = ctl.RoleChild
	} else {
		srv, err := ctl.Listen(h.ctlPaths()...)
		if err != nil {
			return err
		}
		root.control.srv = srv
		h.handlers(srv)
		h.planInit()
	}
	if root.control.srv == nil {
		return errors.New("no control socket")
	}
	h.control.sock = root.control.srv.Path()
	root.control.srv.Allow(h.control.token, ctl.Caller{Session: h.SessionID(), Role: role, Ref: h})
	if h.parent == nil && h.cfg.SessionFile != "" {
		tok := ctl.NewToken()
		if p, err := ctl.WritePersonToken(h.SessionID(), DunHome(), tok); err != nil {
			log.Printf("dun: no person token (dun mcp … --session will not work): %v", err)
		} else {
			h.control.person, h.control.personFile = tok, p
			root.control.srv.Allow(tok, ctl.Caller{Session: h.SessionID(), Role: ctl.RolePerson, Ref: h})
		}
	}
	if err := h.mCPLib(); err != nil { // dun_mcp and @iodesystems/dun-mcp (mcplib.go)
		log.Printf("dun: the mcpx runtimes not written: %v", err)
	}
	return nil
}

// close revokes the token, and on the root closes the socket.
func (h *Harness) close() {
	h.control.announcing.Wait() // a relink in flight writes the lib dir
	root := h.root()
	if root.control.srv == nil {
		return
	}
	root.control.srv.Revoke(h.control.token)
	if h.parent == nil {
		if st := h.BoostStats(); st.Searches > 0 {
			log.Printf("dun: search boost: %+v", st)
		}
		if h.control.person != "" {
			root.control.srv.Revoke(h.control.person)
			_ = os.Remove(h.control.personFile)
		}
		root.control.srv.Close()
		if h.control.ownDir != "" {
			_ = os.RemoveAll(h.control.ownDir)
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
			h.control.ownDir = d
		}
	}
	return out
}

// env is the dun part of bash's environment: the session, the socket,
// this harness's token and the plan file.
func (h *Harness) env() []string {
	if h.control.token == "" {
		return nil
	}
	return []string{"DUN_SESSION=" + h.SessionID(), "DUN_CTL=" + h.control.sock, "DUN_SESSION_TOKEN=" + h.control.token,
		"DUN_PLAN=" + h.planPath()}
}

// dunctlBinary is the dun dunctlBinary bash runs as dunctl (`dunctl plan …`):
// this one. A test sets a dun it built.
var dunctlBinary = os.Executable

// bin is Config.Bin, else dunctlBinary.
func (h *Harness) bin() (string, error) {
	if h.cfg.Bin != "" {
		return h.cfg.Bin, nil
	}
	return dunctlBinary()
}

// binDir is a dir with only `dunctl` in it (a link to this binary: run
// by that name it is the model-facing CLI alone), for bash's PATH on the
// host. dun itself is not put on the model's PATH.
func (h *Harness) binDir() string {
	exe, err := h.bin()
	if err != nil {
		return ""
	}
	base := h.root().isoTmp()
	if base == "" {
		base = filepath.Dir(h.control.sock)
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
	BlockedBy string   `json:"blocked_by"`
	ReadyWhen string   `json:"ready_when"`
	Step      string   `json:"step"`
	Message   string   `json:"message"`
	Question  string   `json:"question"`
	Set       []string `json:"set"`
	Text      string   `json:"text"`
	Path      string   `json:"path"`
	Replace   bool     `json:"replace"`
	Tier      string   `json:"tier"`
	Profile   string   `json:"profile"` // agent run: its isolation profile, the session's or stricter
	Model     string   `json:"model"`
	Skill     []string `json:"skill"`
	Skills    []string `json:"skills"` // plan add: the step's skills field
	Dry       bool     `json:"dry"`
	Folder    string   `json:"folder"` // plan spawn: the owner's folder
	// plan ask (planask.go): the options and their details, the one
	// recommended, the document, the images, the kind.
	Options   []string `json:"options"`
	Details   []string `json:"details"`
	Recommend string   `json:"recommend"`
	Doc       string   `json:"doc"`
	Picks     []string `json:"picks"`
	Kind      string   `json:"kind"`
	Why       string   `json:"why"`
	// plan answer (askfork.go): an ask's discussion answering for the person.
	Choice  string `json:"choice"`
	Pick    string `json:"pick"`
	Approve bool   `json:"approve"`
	Changes bool   `json:"changes"`
	Note    string `json:"note"`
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

// handlers are the socket's methods.
func (h *Harness) handlers(srv *ctl.Server) {
	h.recapHandler(srv) // dunctl recap (recapctl.go)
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
			// The plan file first: an edit not yet checked (a bash edit, its
			// check due at the call's end) is taken in or put back now, so a
			// dunctl plan show right after it reads the edit, not the plan
			// before it (i_1m9y3zcy86t1bfjysv1tmp). An edit put back says so.
			note := ph.planCheck()
			out, err := f(ph, p)
			if note != "" {
				if err != nil {
					return nil, fmt.Errorf("%s\n\n%w", note, err)
				}
				out = note + "\n\n" + out
			}
			if err != nil {
				return nil, err
			}
			return text(out), nil
		}
	}
	srv.Handle("plan.add", plan(func(h *Harness, p planParams) (string, error) {
		var added *taskgraph.Node
		// The skills its sub-agent will wear: each one in reach and on
		// now, or the step is not added (planfile.MetaSkills).
		skills, err := h.stepSkills(planfile.List(strings.Join(p.Skills, ",")))
		if err != nil {
			return "", err
		}
		err = h.planEdit(func(pl *taskgraph.Graph) error {
			s, err := planfile.Add(pl, p.Title, p.Effort, p.Needs, p.DoneWhen, p.Report, p.Body)
			if err == nil {
				planfile.SetMeta(s, planfile.MetaAgent, strings.ToLower(strings.TrimSpace(p.Agent)))
				planfile.SetMeta(s, planfile.MetaIsolation, strings.ToLower(strings.TrimSpace(p.Isolation)))
				planfile.SetMeta(s, planfile.MetaFiles, strings.Join(planfile.List(strings.Join(p.Files, ",")), ", "))
				planfile.SetMeta(s, planfile.MetaRisks, strings.Join(strings.Fields(p.Risks), " "))
				planfile.SetMeta(s, planfile.MetaSkills, strings.Join(skills, ", "))
			}
			added = s
			return err
		})
		if err != nil {
			return "", err
		}
		h.settlePlan() // the first ready step is the parent's (advance.go)
		return fmt.Sprintf("Added step %s [ ] %s.", added.ID, added.Title) + h.lint(), nil
	}))
	status := func(to taskgraph.Status, why func(planParams) string, done string) ctl.Handler {
		return plan(func(h *Harness, p planParams) (string, error) {
			// Starting the parent's own [>] step (one dun gave it) is taking it.
			// Under conduct the main session does not work steps: a blocked
			// one is its to decide, and that one it may start.
			if n := h.currentPlan().Get(p.ID); to == taskgraph.Doing && n != nil && n.Status == taskgraph.Todo && h.conductOn() {
				return "", fmt.Errorf("conductor mode: dun gives ready steps to sub-agents and the main session does not work them; "+
					"a step is yours to start only when it is blocked (dunctl agent run --step %s gives it to a sub-agent now)", p.ID)
			}
			if n := h.currentPlan().Get(p.ID); to == taskgraph.Doing && n != nil && n.Status == taskgraph.Doing &&
				!childOwned(n) && !h.stepHasChild(p.ID) {
				h.startByModel(p.ID)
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
				ran, err = h.closeCheck(p.ctx, p.ID, timeout)
				if err != nil {
					return "", err
				}
			}
			// Another close that waited on the same check may apply it first:
			// the step is closed by that check, and this close succeeded too.
			already := false
			err := h.planEdit(func(pl *taskgraph.Graph) error {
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
					if err := planfile.SetStatus(pl, p.ID, taskgraph.Doing, ""); err != nil {
						return err
					}
				}
				if err := planfile.SetStatus(pl, p.ID, to, why(p)); err != nil {
					return err
				}
				if n := pl.Get(p.ID); n != nil {
					// The blocker fields are a blocked step's: set with the block,
					// cleared when it leaves blocked (i_1m9y3x3xp65t1qjcac5hfs).
					by, rw := strings.Join(strings.Fields(p.BlockedBy), " "), strings.Join(strings.Fields(p.ReadyWhen), " ")
					if to != taskgraph.Blocked {
						by, rw = "", ""
					}
					planfile.SetMeta(n, planfile.MetaBlockedBy, by)
					planfile.SetMeta(n, planfile.MetaReadyWhen, rw)
				}
				return nil
			})
			if err != nil {
				return "", err
			}
			if already {
				return fmt.Sprintf("Step %s is %s.", p.ID, done) + h.readyLine(), nil
			}
			released := ""
			if to == taskgraph.Done || to == taskgraph.Dropped {
				released = h.stepRelease(p.ID) // its child is dismissed (agentlimits.go)
			}
			if to == taskgraph.Done {
				h.markStepClosed(p.ID)
			}
			if to == taskgraph.Doing {
				h.startByModel(p.ID) // the model's choice wins
			}
			h.settlePlan()
			return fmt.Sprintf("Step %s is %s.", p.ID, done) + released + h.readyLine(), nil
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
		err := h.planEdit(func(pl *taskgraph.Graph) error {
			return planfile.SetNeeds(pl, p.ID, needs)
		})
		if err != nil {
			return "", err
		}
		h.settlePlan()
		list := "none"
		if len(needs) > 0 {
			list = strings.Join(needs, ",")
		}
		return fmt.Sprintf("Step %s needs: %s.", p.ID, list) + h.readyLine(), nil
	}))
	// What a close of step N is about to run, for dunctl to say on stderr
	// before the close (ctl.Verb.Announce): a close ran its check for
	// minutes with no word that it ran anything, and the agent ran the same
	// command beside it (a server on one fixed port). "" when the close
	// runs no check.
	srv.Handle("plan.check_command", plan(func(h *Harness, p planParams) (string, error) {
		n := h.currentPlan().Get(p.ID)
		if !h.closeRuns(n) {
			return "", nil
		}
		cmd := planfile.CheckCommand(n.DoneWhen)
		if cmd == "" {
			return "", nil
		}
		timeout, err := checkTimeoutFor(p.CheckTimeout)
		if err != nil {
			return "", err
		}
		h.control.mu.Lock()
		f := h.control.checks[p.ID]
		h.control.mu.Unlock()
		if f != nil {
			return fmt.Sprintf("waiting on step %s's done-when check, running %s: `%s` (do not run it yourself too)",
				p.ID, time.Since(f.start).Round(time.Second), cmd), nil
		}
		return fmt.Sprintf("running step %s's done-when: `%s` (up to %s; do not run it yourself too)", p.ID, cmd, timeout), nil
	}))
	srv.Handle("plan.show", plan(func(h *Harness, p planParams) (string, error) {
		pl := h.currentPlan()
		if p.ID == "" {
			return planfile.Show(pl), nil
		}
		if pl.Get(p.ID) == nil {
			return "", fmt.Errorf("no step %s", p.ID)
		}
		return planfile.Section(pl, p.ID), nil
	}))
	srv.Handle("plan.import", plan(func(h *Harness, p planParams) (string, error) {
		return h.PlanImport(p.Text, p.Path, p.Replace)
	}))
	srv.Handle("plan.spawn", plan(func(h *Harness, p planParams) (string, error) {
		// The model's: the originator is this session (planspawn.go).
		return h.PlanSpawn(p.ctx, PlanSpawnOpts{Text: p.Text, Path: p.Path, Folder: p.Folder, Model: p.Model, Profile: p.Profile})
	}))
	planAsk := plan(func(h *Harness, p planParams) (string, error) {
		// The person's answer comes later, as a message: the turn goes on (planask.go).
		return h.PlanAsk(p.ctx, PlanAskOpts{Step: p.ID, Question: p.Question, Options: p.Options, Details: p.Details,
			Recommend: p.Recommend, Doc: p.Doc, Picks: p.Picks, Kind: p.Kind, Why: p.Why})
	})
	srv.Handle("plan.answer", plan(func(h *Harness, p planParams) (string, error) {
		raw, _ := json.Marshal(planAnswerParams{Choice: p.Choice, Pick: p.Pick, Approve: p.Approve, Changes: p.Changes, Note: p.Note})
		return h.planAnswerHandler(p.ctx, raw)
	}))
	srv.Handle("plan.ask", func(ctx context.Context, c ctl.Caller, raw json.RawMessage) (any, error) {
		if c.Role == ctl.RoleChild {
			return nil, errPlanAskChild // its own words, not parentOnly's (planask.go)
		}
		return planAsk(ctx, c, raw)
	})
	srv.Handle("plan.result", plan(func(h *Harness, p planParams) (string, error) {
		path, err := h.WriteResult("command", p.Path)
		if err != nil {
			return "", err
		}
		return "Wrote " + path + ".", nil
	}))
	srv.Handle("plan.reopen", plan(func(h *Harness, p planParams) (string, error) {
		return h.reopen(p.ID, p.Reason)
	}))
	srv.Handle("agent.run", plan(func(h *Harness, p planParams) (string, error) {
		out, err := h.agentRunWith(p.Step, stepDispatch{tier: p.Tier, model: p.Model, effort: p.Effort, skills: p.Skill, profile: p.Profile})
		if err == nil {
			h.settlePlan() // the parent's own step handed off: its level back, the next step
		}
		return out, err
	}))
	srv.Handle("plan.go", plan(func(h *Harness, p planParams) (string, error) {
		return h.planGo(p.Dry) // go.go
	}))
	srv.Handle("plan.set-agent-max", plan(func(h *Harness, p planParams) (string, error) {
		return h.setAgentMax(p.N) // go.go
	}))
	srv.Handle("agent.tell", plan(func(h *Harness, p planParams) (string, error) {
		sa, err := h.agentOn(p.Step)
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
			h.settlePlan()
			return "Step " + p.Step + "'s queued sub-agent will not start. Step " + p.Step + " stays as it is.", nil
		}
		sa, err := h.agentOn(p.Step)
		if err != nil {
			return "", err
		}
		h.stepEnded(p.Step)
		out := sa.quit() + " Step " + p.Step + " stays as it is."
		h.settlePlan()
		return out, nil
	}))
	h.askHandler(srv)      // dunctl ask (askctl.go)
	h.lsHandlers(srv)      // agent.ls, bash.* (ls.go)
	h.skillHandlers(srv)   // skill.ls, skill.show (skill.go)
	h.mCPHandlers(srv)     // mcp.* (mcpctl.go, docs/mcpx-protocol.md)
	h.memoryHandlers(srv)  // memory.* (memoryctl.go)
	h.searchHandler(srv)   // search (search.go)
	h.loopHandlers(srv)    // loop.* (loop.go)
	h.sessionHandlers(srv) // session.*, sessions (sessionctl.go)
}

// readyLine is " Ready: 3, 4." after a change, "" for none.
func (h *Harness) readyLine() string {
	ready := planfile.Ready(h.currentPlan())
	if len(ready) == 0 {
		return ""
	}
	return " Ready: " + strings.Join(ready, ", ") + "."
}
