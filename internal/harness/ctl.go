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
	"sync/atomic"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/dun/internal/ctl"
	"github.com/iodesystems/dun/internal/plansvc"
)

// The session's control socket (docs/sessions.md "Control socket"): the
// root opens it at <SockRoot>/<sid>/ctl.sock ($XDG_RUNTIME_DIR/dun, else
// the isolation tmp; else $DUN_HOME/run/<sid>.sock), and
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
	// sockDir is the root's socket dir when it is not the isolation tmp
	// ($XDG_RUNTIME_DIR/dun/<id>), removed at Close when empty; mounted
	// into a container (DockerExec.SockDir).
	sockDir string
	// listChanged coalesces this harness's servers' tools/list_changed (coalesce.go).
	listChanged coalescer
	// announcing is the mCPAnnounce runs in flight: they write the lib
	// dir, so Close waits for them (close).
	announcing sync.WaitGroup

	mu sync.Mutex
	// checks are the done-when checks running, by step (check.go).
	checks plansvc.Flights
	// lastText is the plan file's text as dun last wrote or kept it
	// (planfile.go); the plan itself is the session's plan store.
	lastText string
	// preamble is the plan file's free text before its first step
	// (setPreamble).
	preamble string
	// heldNote is a plan file notice a check for dun's own change found,
	// for the session's next look (planCheckLocked).
	heldNote string
	// moves are a file edit's closes, drops and reopens, made by the verbs
	// once control.mu is let go (planfile.go runMoves; root).
	moves    []plansvc.Move
	moveNote string
	// steps maps a step id to the spawned child working it (root;
	// stepchild.go).
	steps map[string]*stepKid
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
	// resolving: a resolve of needs on other plans runs (xneeds.go);
	// resolveAgain: a change came while it ran, so it goes again.
	resolving, resolveAgain atomic.Bool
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
	// briefRefused is the hash of the last brief the completeness check
	// refused (completeask.go briefGaps): the same brief again spawns.
	briefRefused string
	// rewriteMu makes the ask-rewrite record's read and write one step
	// (completeask.go): the turn and the plan-answer control race.
	rewriteMu sync.Mutex
	// intakeMu makes the intake record's read and write one step
	// (intake.go); intakeRunning are the lists being carried out now.
	intakeMu      sync.Mutex
	intakeRunning map[int]bool
	// findingsMu makes the findings record's read and write one step
	// (findings.go); findingsRunning are the picks being started now, by
	// investigation.
	findingsMu      sync.Mutex
	findingsRunning map[string]bool
	// dundFindings are dund's findings notices as its frame brought them
	// (Notice), not yet read by a turn: the only ones findingsTurn acts on.
	// A line in a peer's message that reads the same is the peer's words.
	dundFindings []string
	// critics are the critics reviewing a step's change, by the critic's
	// session id (critic.go).
	critics   map[string]*criticRun
	tickAgain bool
	// planLoops are the plan loops bound to a step, and loopEnd how a
	// bound loop ends (loopfire.go): a loop's plan action binds its step
	// (BindPlanLoop, from dund's LoopFire), and the join's conformance
	// pass ends every loop bound to the step — dund's sched cancel, as
	// cmd/dun wires loopEnd.
	planLoops map[string][]int
	loopEnd   func(loop int, step string)
	conductMu sync.Mutex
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

// start opens the socket and gives this harness its token.
// Before the exec backend's environment is set (withExecEnv).
func (h *Harness) start() error {
	h.control.token = ctl.NewToken()
	srv, err := ctl.Listen(h.ctlPaths()...)
	if err != nil {
		return err
	}
	h.control.srv = srv
	h.handlers(srv)
	h.planInit()
	h.control.sock = srv.Path()
	srv.Allow(h.control.token, ctl.Caller{Session: h.SessionID(), Role: ctl.RoleParent, Ref: h})
	if h.cfg.SessionFile != "" {
		tok := ctl.NewToken()
		if p, err := ctl.WritePersonToken(h.SessionID(), DunHome(), tok); err != nil {
			log.Printf("dun: no person token (dun mcp … --session will not work): %v", err)
		} else {
			h.control.person, h.control.personFile = tok, p
			srv.Allow(tok, ctl.Caller{Session: h.SessionID(), Role: ctl.RolePerson, Ref: h})
		}
	}
	if err := h.mCPLib(); err != nil { // dun_mcp and @iodesystems/dun-mcp (mcplib.go)
		log.Printf("dun: the mcpx runtimes not written: %v", err)
	}
	return nil
}

// close revokes the tokens and closes the socket.
func (h *Harness) close() {
	h.control.announcing.Wait() // a relink in flight writes the lib dir
	srv := h.control.srv
	if srv == nil {
		return
	}
	srv.Revoke(h.control.token)
	if st := h.BoostStats(); st.Searches > 0 {
		log.Printf("dun: search boost: %+v", st)
	}
	if h.control.person != "" {
		srv.Revoke(h.control.person)
		_ = os.Remove(h.control.personFile)
	}
	srv.Close()
	if h.control.ownDir != "" {
		_ = os.RemoveAll(h.control.ownDir)
	}
	if h.control.sockDir != "" {
		_ = os.Remove(h.control.sockDir) // empty once its socket is gone
	}
}

// ctlPaths are where the root's socket may go, in order.
func (h *Harness) ctlPaths() []string {
	var out []string
	if id := h.SessionID(); h.cfg.SessionFile != "" && id != "" {
		// <SockRoot>/<id>/ctl.sock: $XDG_RUNTIME_DIR/dun/<id>, else the
		// isolation tmp (ctl rundir.go).
		if d, err := ctl.MkSockDir(id); err == nil {
			out = append(out, filepath.Join(d, ctl.SockName))
			if d != IsoTmpDir(h.cfg.SessionFile) {
				h.control.sockDir = d
			}
		} else {
			log.Printf("dun: the control socket is not in its private dir: %v", err)
		}
	}
	if id := h.SessionID(); id != "" {
		out = append(out, filepath.Join(DunHome(), "run", id+".sock"))
	}
	// An in-memory session: a dir of its own, in the private temp root.
	if len(out) == 0 {
		if root, err := ctl.TmpDir(); err != nil {
			log.Printf("dun: no control socket dir: %v", err)
		} else if d, err := os.MkdirTemp(root, "ctl-"); err == nil {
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

// dunctlBinary is the binary bash runs as dunctl (`dunctl plan …`): this
// one. Run by that name, dun is dunctl (internal/ctlmain), and so is a
// test binary of this package (its TestMain).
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
	base := h.isoTmp()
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
	ID       string   `json:"id"`
	Title    string   `json:"title"`
	Effort   string   `json:"effort"`
	DoneWhen string   `json:"done_when"`
	Step     string   `json:"step"`
	Brief    string   `json:"brief"` // agent run: a brief, with no step
	Child    string   `json:"child"` // agent stop: a child number, with no step
	Message  string   `json:"message"`
	Text     string   `json:"text"`
	Path     string   `json:"path"`
	Replace  bool     `json:"replace"`
	Tier     string   `json:"tier"`
	Sandbox  string   `json:"sandbox"` // agent run, plan spawn: its sandbox, the session's or stricter
	Model    string   `json:"model"`
	Skill    []string `json:"skill"`
	Dry      bool     `json:"dry"`
	Folder   string   `json:"folder"`   // plan spawn: the owner's folder
	Budget   string   `json:"budget"`   // plan spawn: its spend budget ("$2"; 0 none)
	Worktree bool     `json:"worktree"` // ctx is the request's: it ends when the client goes (not from JSON).
	ctx      context.Context
	N        string `json:"n"`
	Time     string `json:"time"` // plan box: the new box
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
	srv.Handle("plan.show", plan(func(h *Harness, p planParams) (string, error) {
		return h.planVerbs().Show(p.ID)
	}))
	srv.Handle("plan.import", plan(func(h *Harness, p planParams) (string, error) {
		return h.PlanImport(p.Text, p.Path, p.Replace)
	}))
	srv.Handle("plan.spawn", plan(func(h *Harness, p planParams) (string, error) {
		// The model's: the originator is this session (planspawn.go).
		return h.PlanSpawn(p.ctx, PlanSpawnOpts{Text: p.Text, Path: p.Path, Folder: p.Folder, Model: p.Model, Sandbox: p.Sandbox,
			Budget: p.Budget, Worktree: p.Worktree})
	}))
	srv.Handle("plan.result", plan(func(h *Harness, p planParams) (string, error) {
		path, err := h.WriteResult("command", p.Path)
		if err != nil {
			return "", err
		}
		return "Wrote " + path + ".", nil
	}))
	srv.Handle("agent.run", plan(func(h *Harness, p planParams) (string, error) {
		d := stepDispatch{tier: p.Tier, model: p.Model, effort: p.Effort, skills: p.Skill, sandbox: p.Sandbox}
		// Its budget is its spawn's (internal/budget): cost and time; what
		// it spends counts toward this session's, and so its plan's.
		if b, err := plansvc.ParseLimits(p.Budget); err != nil {
			return "", err
		} else if b != nil {
			if b.Turns != nil && *b.Turns > 0 {
				return "", errors.New("--budget turns: a sub-agent runs until its step is done; give it time or cost (--budget \"time 20m cost $1\")")
			}
			if b.Cost != nil {
				d.budget = *b.Cost
			}
			if b.Wall != nil {
				d.wall = *b.Wall
			}
		}
		switch {
		case p.Step != "" && strings.TrimSpace(p.Brief) != "":
			return "", errors.New("give --step N or --brief \"…\", not both")
		case strings.TrimSpace(p.Brief) != "":
			return h.agentRunBrief(p.Brief, d)
		case p.Step == "":
			return "", errors.New("give --step N or --brief \"…\" (a brief on stdin counts)")
		}
		out, err := h.agentRunWith(p.Step, d)
		if err == nil {
			h.settlePlan() // the parent's own step handed off: its level back, the next step
		}
		return out, err
	}))
	srv.Handle("plan.box", plan(func(h *Harness, p planParams) (string, error) {
		return h.planBox(p.ID, p.Time) // box.go
	}))
	srv.Handle("plan.go", plan(func(h *Harness, p planParams) (string, error) {
		return h.planGo(p.Dry) // go.go
	}))
	srv.Handle("plan.set-agent-max", plan(func(h *Harness, p planParams) (string, error) {
		return h.setAgentMax(p.N) // go.go
	}))
	srv.Handle("agent.stop", plan(func(h *Harness, p planParams) (string, error) {
		switch {
		case p.Step != "" && p.Child != "":
			return "", fmt.Errorf("give --step %s or --child %s, not both", p.Step, p.Child)
		case p.Step != "":
			return h.stepStop(p.Step) // a step's child is a session: dund stops it (stepchild.go)
		case p.Child == "":
			return "", errors.New("give --step N (dunctl agent ls lists children)")
		}
		// --child N named an in-process child; none runs since 6e.
		return "", fmt.Errorf("--child %s: no child runs in this engine; a brief's child is a session that ends with its turn: dunctl msg <its id> tells it (dunctl agent ls lists them)", p.Child)
	}))
	h.askHandler(srv)        // dunctl ask (askctl.go)
	h.answerHandler(srv)     // dunctl answer (parentfirst.go)
	h.msgHandler(srv)        // dunctl msg (msg.go)
	h.lsHandlers(srv)        // agent.ls, bash.* (ls.go)
	h.skillHandlers(srv)     // skill.ls, skill.show (skill.go)
	h.mCPHandlers(srv)       // mcp.* (mcpctl.go, docs/mcpx-protocol.md)
	h.memoryHandlers(srv)    // memory.* (memoryctl.go)
	h.searchHandler(srv)     // search (search.go)
	h.loopHandlers(srv)      // loop.* (loop.go)
	h.sessionHandlers(srv)   // session.*, sessions (sessionctl.go)
	h.queryHandlers(srv)     // q (query.go)
	h.modeHandler(srv)       // mode (mode.go)
	h.proposeHandler(srv)    // propose (propose.go)
	h.reviseHandlers(srv)    // revise, withdraw (revise.go)
	h.interpretHandlers(srv) // interpret, discuss (interpret.go)
	h.yourAsksHandlers(srv)  // asks.* (yourasks.go)
	h.decideHandler(srv)     // decide (decide.go)
}

// readyLine is " Ready: 3, 4." after a change, "" for none.
func (h *Harness) readyLine() string { return plansvc.ReadyLine(h.currentPlan()) }
