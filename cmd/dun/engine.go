package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/dun/internal/buildinfo"
	"github.com/iodesystems/dun/internal/dunconfig"
	"github.com/iodesystems/dun/internal/enginecmd"
	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/internal/mcpserver"
	"github.com/iodesystems/dun/internal/numfmt"
	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/internal/textfmt"
	"github.com/iodesystems/dun/proto"
)

// skillPoll is how often the engine looks for changed skill files.
var skillPoll = 3 * time.Second

func runProgrammatic(ctx context.Context, h *harness.Harness, em *emitter, in *inputStream, peers *peerLink, first firstTurn, cc closeCtx) (code int) {
	// Each command's time to its answer, in the rounds ledger (cmdtime.go).
	clock := &cmdClock{note: func(cmd string, d time.Duration) { h.NoteCmdTime(cmd, "engine", d) }}
	// The person's commands, written to the session with dun's replies,
	// from before any handler is installed: a command can run, and its
	// reply go out, as soon as its handler is in (the reader runs them).
	em.mu.Lock()
	em.stepRun = h.StepRun // a step's child's run on its turn's end (proto.Done.Step)
	keep := recordReplies(h)
	em.onReply = func(p any) { keep(p); clock.answered(p) }
	em.mu.Unlock()
	// Stop the turn in flight (proto.Interrupt, /interrupt). On the reader
	// goroutine: it only cancels a context, and the turn loop reports the end
	// with done{reason: interrupted}. Installed before ready, so a client that
	// has seen ready can count on it.
	interruptCmd := func(reason string) {
		if !h.Interrupt(reason) {
			// Between a run's turns (/until): the run stops.
			if reason == "" {
				if why := h.UntilInterrupt(); why != "" {
					em.emit(&proto.Notification{Kind: "until", Text: "until: stopped · " + why})
					return
				}
			}
			em.emit(&proto.ControlEvent{ID: "interrupt", Message: "nothing to interrupt: no turn is running"})
		} else if em.turn != nil {
			em.turn.interrupting()
		}
	}
	in.setInterrupt(interruptCmd)
	if h.NonInteractive() { // no one fixes a failed turn (emitter.halted)
		em.mu.Lock()
		em.halts = true
		em.mu.Unlock()
	}
	startLog := io.Writer(os.Stderr)
	if em.sink != nil { // `dun -p`: stderr is the person's, the ledger the log's
		startLog = timingsLog()
	}
	startup := startupDone(cc.sessionFile, em.emit, startLog) // the ledger: log, session file, clients (timings.go)
	em.emit(&proto.Ready{Version: buildinfo.Version, Tools: h.ToolNames(), Servers: enginecmd.ServersProto(h.Servers()),
		Hint: withToolWarnings(enginecmd.ServerHint(h.Servers())), Startup: startup, Caps: engineCaps})
	enginePull.start(h, em.emit)
	em.emit(catalogEvent(h))
	em.emit(settingsEvent())
	em.emit(commandsEvent(h))
	// Server commands (/rag, /lsp) are handled on the READER's goroutine, not
	// here: this loop is blocked inside a turn most of the time, and "turn the
	// docs server on" should not queue behind a five-minute agent run. The
	// harness defers the actual tool-set swap to a turn boundary.
	srvCmd := func(alias, action string) {
		run := func() {
			msg := runServerCmd(ctx, h, alias, action)
			em.emit(&proto.ServerEvent{ID: alias, Action: action, Message: msg,
				Servers: enginecmd.ServersProto(h.Servers()), Tools: h.ToolNames(), Builtins: enginecmd.ServersProto(h.BuiltinGroups())})
			em.emit(catalogEvent(h))
			em.emit(commandsEvent(h))
		}
		// Never on the reader goroutine, which answers asks and takes the
		// next message: a start takes up to its timeout (an OAuth one, a
		// person in a browser), and a switch changed while it starts (off)
		// must not wait behind it (USER 2026-10-25).
		go run()
	}
	in.setServerCmd(srvCmd)
	// A skill added, removed or edited on disk reaches the model's skill
	// list and every client's palette within a few seconds, not at the next
	// restart.
	h.CheckSkills() // records what is there now
	go func() {
		t := time.NewTicker(skillPoll)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
			if h.CheckSkills() {
				em.emit(catalogEvent(h))
				em.emit(commandsEvent(h))
			}
		}
	}()
	// /clear (clear.go): at once when no turn runs; otherwise the turn is
	// interrupted and the loop clears when it is over. First, with jobs
	// running or asks or plan items open and c not saying what becomes of
	// them, nothing is done but the question (clearQuestion).
	var clr clearing
	resetCmd := func(c clearChoice) {
		if q := clearQuestion(h, c); q != nil {
			em.emit(q)
			return
		}
		if c.jobs == "stop" {
			h.StopJobsForClear("user") // now: a turn waiting on one ends sooner
		}
		clk := newClear()
		waiting := em.turn.waitingFor()
		if clr.begin(clk, waiting, c, func() bool { return h.Interrupt("the conversation was cleared") }) {
			em.turn.interrupting()
			em.emit(&proto.Clearing{Waiting: waiting})
			return
		}
		clearNow(h, em, clk, c)
	}
	var ctrlCmd func(id, action, ticket, item string)
	var planCtlMu sync.Mutex // dund's plan controls, off the reader one at a time
	ctrlCmd = func(id, action, ticket, item string) {
		// dund's work item (pull.go): committed when its control is done.
		detached := false
		defer func() {
			if !detached {
				h.CommitItems(item)
			}
		}()
		// A slash line from a client that is not the TUI (web, phone): routed
		// here, by the same handlers the TUI's commands reach. See commands.go.
		if id == "slash" {
			at := time.Now()
			clock.start(ctrlCmdName(id, action), at, "slash")
			exts, _ := engineExtensions(h.Extensions())
			recordSlash(h, action)
			routeSlash(action, slashRoutes{
				server:  func(alias, act string) { clock.also("srv:"+alias, at); srvCmd(alias, act) },
				control: func(cid, act string) { clock.also(cid, at); ctrlCmd(cid, act, "", "") },
				reset:   resetCmd, exts: exts,
				// A /login line that may hold a key is not repeated
				// (login.go slashShown): the event goes to every client
				// and its line into the session.
				reply: func(msg string) { em.emit(&proto.ControlEvent{ID: "slash", Action: slashShown(action), Message: msg}) }})
			return
		}
		// /ext lists the extensions; "call <id> <command> <text>" is an
		// extension's slash command, a tool call — detached, as any server
		// round trip is. "watch|attach|detach <id> <args>" are the index
		// commands (extIndexCmd).
		if id == "ext" && action == "view" { // the /ext list (extview.go)
			go func() { em.emit(extensionsEvent(h)) }()
			return
		}
		if id == "ext" {
			go func() {
				msg := extListing(h)
				if f := strings.SplitN(action, " ", 3); len(f) >= 2 && (f[0] == "watch" || f[0] == "attach" || f[0] == "detach" || f[0] == "workspace") {
					rest := ""
					if len(f) == 3 {
						rest = f[2]
					}
					msg = extIndexCmd(ctx, h, f[0], f[1], rest)
				} else if f := strings.SplitN(action, " ", 4); len(f) >= 3 && f[0] == "call" {
					text := ""
					if len(f) == 4 {
						text = f[3]
					}
					out, err := h.RunExtCommand(ctx, f[1], f[2], text)
					if err != nil {
						out = "error: " + err.Error()
					}
					msg = "/" + f[1] + " " + f[2] + ": " + out
				}
				em.emit(&proto.ControlEvent{ID: id, Action: action, Message: msg})
			}()
			return
		}
		if id == "interrupt" {
			interruptCmd("")
			return
		}
		// End call (harness toolend.go; the ACP bridge's _dun/tool/end):
		// one running call ends with an error result, the turn goes on.
		// The answer's action is the call id, its message "ended" or why
		// not.
		if id == "tool-end" {
			em.emit(toolEndCmd(h, action))
			return
		}
		// Stop all (harness stopall.go; the ACP bridge's _dun/session/stop_all):
		// the turn, the sub-agents, the commands and the calls, or sub-agent
		// N's ("agent N"). Detached: it waits for the kills, and this is the
		// reader of interrupt and answer. The answer's action is the one asked.
		if id == "stop-all" {
			go func() { em.emit(stopAllCmd(h, action)) }()
			return
		}
		// Discuss one item (harness discuss.go; the ACP bridge's
		// _dun/discuss): the sub-agent that discusses a proposal or a kept
		// ask, started once per item. The answer's action is the one asked.
		if id == "discuss" {
			go func() { em.emit(discussCmd(h, action)) }()
			return
		}
		// A discussion's change to its item, from dund (harness subject.go):
		// made on this session's plan. Detached: it may ask dund. The
		// answer's action is dund's rid, its message {"text"} or {"error"}.
		if id == "subject-edit" {
			go func() { em.emit(subjectEditCmd(ctx, h, action)) }()
			return
		}
		// The session's name (harness name.go; the ACP bridge's
		// _dun/session/name): a side call, not a turn. Detached: it waits
		// for the model. The answer's message is {"title"} or {"error"}.
		if id == "name" {
			go func() { em.emit(nameCmd(h, action)) }()
			return
		}
		// The ACP bridge's own messages (editor.go): no reply event, so no
		// slash prompt of the editor's takes one for its answer.
		if id == "editor" {
			go editorCmd(ctx, h, em.fs, action)
			return
		}
		// /acp: what the ACP editor offered and what dun does with it.
		if id == "acp" {
			em.emit(&proto.ControlEvent{ID: id, Action: action, Message: h.EditorView()})
			return
		}
		// /until: the stop conditions (harness/until.go). The until event
		// follows from the harness (Config.OnUntil).
		if id == "until" {
			msg, err := h.UntilCmd(action)
			if err != nil {
				msg = "until: " + err.Error()
			}
			em.emit(&proto.ControlEvent{ID: id, Action: action, Message: msg})
			return
		}
		// /budget: the session's one budget, turns, time and cost
		// (harness/sessionbudget.go). Detached: its answer asks dund for the
		// tree's spend, whose reply comes in on this reader. A change sends
		// the spend event at once: dund checks a root's tree against its cost
		// (docs/sessions.md "A tree's").
		if id == "budget" {
			go func() {
				msg, err := h.BudgetCmd(action)
				if err != nil {
					msg = "budget: " + err.Error()
				}
				em.emit(&proto.ControlEvent{ID: id, Action: action, Message: msg})
				em.emit(untilEvent(h)) // the run's cap may have moved
				if strings.TrimSpace(action) != "" {
					em.emit(spendProto(h.Spend(), time.Now()))
				}
			}()
			return
		}
		// /limits: sub-agent and job limits for this session (harness/agentlimits.go).
		if id == "limits" {
			msg, err := h.LimitsCmd(action)
			if err != nil {
				msg = "limits: " + err.Error()
			}
			em.emit(&proto.ControlEvent{ID: id, Action: action, Message: msg})
			return
		}
		// /media: media in tool results (harness/toolmedia.go).
		if id == "media" {
			msg, err := h.MediaCmd(action)
			if err != nil {
				msg = "media: " + err.Error()
			}
			em.emit(&proto.ControlEvent{ID: id, Action: action, Message: msg})
			return
		}
		// /schedule and /loop (schedule.go): dund keeps them, so the answer
		// is a round-trip over the peer link — detached, because dund's reply
		// comes in on this reader goroutine.
		if id == "schedule" || id == "loop" {
			go func() {
				if peers == nil {
					em.emit(&proto.ControlEvent{ID: id, Action: action, Message: "/" + id + " " + noDund})
					return
				}
				if id == "loop" {
					em.emit(&proto.ControlEvent{ID: id, Action: action, Message: loopCmd(ctx, peers.sched, action, time.Now())})
					return
				}
				msg, edit := schedCmd(ctx, peers.sched, action, time.Now())
				if edit != "" {
					// The TUI that asked puts it in its composer (tui.go).
					em.emit(&proto.ControlEvent{ID: "schedule-edit", Action: edit, Message: msg})
					return
				}
				em.emit(&proto.ControlEvent{ID: id, Action: action, Message: msg})
			}()
			return
		}
		// /jobs: list or kill background jobs. Detached: a kill waits up to a
		// few seconds for the job's process group to be gone.
		if id == "jobs" {
			go func() { em.emit(&proto.ControlEvent{ID: id, Action: action, Message: jobsCmd(h, action)}) }()
			return
		}
		// /rephrase flips a pure engine-side toggle: no harness work, no asking,
		// so it does not go through runControlCmd. The TUI already echoed the
		// command to the user; this event keeps the engine's and the TUI's
		// knowledge in sync (a bare /rephrase from the TUI still round-trips).
		if id == "rephrase" && strings.HasPrefix(action, "prompt") {
			text := strings.TrimSpace(strings.TrimPrefix(action, "prompt"))
			var msg string
			switch text {
			case "":
				p, own := harness.RephrasePrompt()
				who := "dun's"
				if own {
					who = "yours"
				}
				msg = "rephrase prompt (" + who + "; /rephrase prompt <text> sets it, /rephrase prompt default goes back):\n" + strings.TrimSuffix(p, "\n\nUser's message:\n")
			case "default":
				if err := harness.SetRephrasePrompt(""); err != nil {
					msg = "rephrase prompt: " + err.Error()
				} else {
					msg = "rephrase prompt: dun's again"
				}
			default:
				if err := harness.SetRephrasePrompt(text); err != nil {
					msg = "rephrase prompt: " + err.Error()
				} else {
					msg = "rephrase prompt: saved (" + numfmt.Grouped(len(text)) + " chars); the user's message follows it"
				}
			}
			em.emit(&proto.ControlEvent{ID: id, Action: "prompt", Message: msg})
			return
		}
		// The person's mode switch (ACP session/set_mode; harness/mode.go):
		// a hint in the session's state. The settings event says the mode
		// (Config.OnMode on a change, here when it did not change).
		if id == "mode" {
			n, changed, err := h.SetMode(action)
			if err != nil {
				em.emit(&proto.ControlEvent{ID: id, Action: "error", Message: "mode: " + err.Error()})
				return
			}
			if !changed {
				em.emit(settingsEvent())
			}
			em.emit(&proto.ControlEvent{ID: id, Action: n, Message: "mode: " + n})
			return
		}
		if id == "rephrase" {
			enginecmd.RephraseOn = action == "on"
			em.emit(settingsEvent())
			em.emit(commandsEvent(h))
			return
		}
		// /close is handled here rather than in runControlCmd because it is
		// about the SESSION, not the harness: it needs the workspace root and
		// the session id, which only this scope has.
		if id == "close" {
			em.emit(&proto.ControlEvent{ID: id, Action: action,
				Message: closeSession(cc.workspace, cc.sessionID, cc.wt, cc.rag, strings.TrimSpace(action) == "--forget")})
			return
		}
		// /suggest: the ONLY thing that asks for suggestions now. The engine no
		// longer volunteers them at the end of a turn — the UI knows what the
		// engine cannot (whether anyone is typing), so it decides when to ask.
		//
		// Detached, for the same reason an asking command is: this is the reader
		// goroutine, and h.Suggestions is a full LLM round-trip. Running it here
		// blocked every `answer` and `user` event for the length of a model call.
		if id == "suggest" {
			switch action {
			case "on", "off", "auto":
				enginecmd.SuggestMode = action
				em.emit(settingsEvent())
				em.emit(commandsEvent(h))
			default:
				go emitSuggestions(ctx, h, em)
			}
			return
		}
		// /remember: the memory fork, a full LLM round-trip — detached for the
		// same reason as suggest. The action is the user's text, not a keyword.
		if id == "remember" {
			go func() {
				defer harness.RecoverSide("remember")
				msg, err := h.Remember(ctx, action)
				if err != nil {
					msg = "nothing saved: " + err.Error()
				}
				msg = "memory: " + msg
				em.emit(&proto.ControlEvent{ID: id, Action: action, Message: msg})
			}()
			return
		}
		// /mcp add and /mcp remove: detached, because starting a server is a
		// handshake and a tool listing over the network. The action carries
		// the spec — bearer token included — so the event echoes only the
		// verb, never the action itself.
		if id == "mcp" {
			go func() {
				verb, _, _ := strings.Cut(action, " ")
				msg := runMCPCmd(ctx, h, action)
				em.emit(&proto.ServerEvent{ID: "mcp", Action: verb, Message: msg,
					Servers: enginecmd.ServersProto(h.Servers()), Tools: h.ToolNames(), Builtins: enginecmd.ServersProto(h.BuiltinGroups())})
				em.emit(catalogEvent(h))
				em.emit(commandsEvent(h))
			}()
			return
		}
		// The model list, for a client's model picker: a network round trip
		// per provider, so off the reader goroutine.
		if id == "models" {
			go func() {
				providersMu.Lock()
				defer providersMu.Unlock()
				em.emit(modelsEvent())
			}()
			return
		}
		// /model add, edit, remove, use from the web or the phone: the action
		// is a providerOp, key included, so the event echoes only the verb.
		if id == "provider" {
			go func() {
				providersMu.Lock()
				defer providersMu.Unlock()
				var op dunconfig.ProviderOp
				msg := ""
				if err := json.Unmarshal([]byte(action), &op); err != nil {
					msg = "a provider operation is JSON: " + err.Error()
				} else if m, err := dunconfig.ApplyProviderOp(op); err != nil {
					msg = err.Error()
				} else {
					msg = m
				}
				em.emit(&proto.ControlEvent{ID: id, Action: op.Op, Message: msg})
				em.emit(modelsEvent())
			}()
			return
		}
		// /provider (bare: the providers as text), /logout and /provider
		// logout, /login rename (login.go). Detached: the list asks each
		// provider for its models.
		if id == "providers" {
			go func() {
				msg := providersControl(action)
				em.emit(&proto.ControlEvent{ID: id, Action: action, Message: msg})
				if action != "" {
					providersMu.Lock()
					defer providersMu.Unlock()
					em.emit(modelsEvent())
				}
			}()
			return
		}
		// /login [name]: the form question, the check and the save
		// (login.go). Detached: it asks. The action is the name; the key
		// is in no event.
		if id == "login" {
			go func() {
				msg := loginControl(ctx, h, action)
				em.emit(&proto.ControlEvent{ID: id, Action: action, Message: msg})
				providersMu.Lock()
				defer providersMu.Unlock()
				em.emit(modelsEvent())
			}()
			return
		}
		// /skill for a client with no TUI (skillcmd.go): the list, the
		// switches, or a skill used, sent back as the person's message (as
		// an MCP prompt is). Detached: a switch rebuilds the tool set,
		// which waits for a running turn.
		if id == "skill" {
			go func() {
				msg, use, changed := skillControl(h, action)
				if use != "" {
					em.emit(&proto.PromptText{Text: use})
					return
				}
				em.emit(&proto.ControlEvent{ID: id, Action: action, Message: msg})
				if changed {
					em.emit(catalogEvent(h)) // an ACP editor's command list follows
				}
			}()
			return
		}
		// /mcp info: the servers, their cost, the shell and what scripting
		// saves (mcpinfo.go). Detached, as /mcp tools is: the server list
		// waits on the server lock a start holds.
		if id == "mcpinfo" {
			go func() {
				bd := h.SystemParts()
				// The session's own speed, else the ledger's recent rounds'.
				usage := h.StatsSummary(time.Now().AddDate(0, 0, -mcpInfoDays))
				speed, n := h.PrefillSpeed()
				if n == 0 {
					speed, n = usage.Speed, usage.SpeedRounds
				}
				em.emit(&proto.ControlEvent{ID: id, Message: enginecmd.McpInfo(enginecmd.McpInfoIn{Servers: h.Servers(), Parts: bd.Parts,
					Counted: bd.Total > 0, Exact: bd.Exact, Window: h.Window().Window,
					Usage: usage, UsageDays: mcpInfoDays, Speed: speed, SpeedRounds: n})})
			}()
			return
		}
		// /mcpx: a tool called by hand (mcpxslash.go). Detached: the call
		// runs as long as the tool does.
		if id == "mcpx" {
			go func() {
				defer harness.RecoverSide("mcpx")
				em.emit(&proto.ControlEvent{ID: id, Action: action, Message: mcpxSlash(ctx, h, action)})
			}()
			return
		}
		// /mcp tools: one server's tools, hidden ones included, or a toggle.
		// Detached: a toggle writes a file and may rebuild the tool set.
		if id == "mcptools" {
			go func() { em.emit(mcpToolsEvent(h, action)) }()
			return
		}
		// A kind of scoped switches (skills): its view, after an operation
		// on it when the action has one (switches.go). Detached: a change
		// rebuilds the tool set, which waits for a running turn.
		if id == "switches" {
			go func() {
				em.emit(switchesEvent(h, action))
				// A skill switched on or off: the catalog says which are on,
				// and an ACP editor's command list follows it.
				if strings.HasPrefix(action, "skills ") {
					em.emit(catalogEvent(h))
				}
			}()
			return
		}
		// /rag projects: dund's project sets and their settings, after an
		// operation when the action has one (ragprojects.go). Detached: it
		// asks dund, and an index call can take a while.
		if id == "ragprojects" {
			go func() { em.emit(ragProjectsReply(ctx, h.Workspace(), action)) }()
			return
		}
		// One file of a skill, for the /skill browser (skillpane.go).
		// Detached: the skill list waits on the server lock.
		if id == "skillfile" {
			go func() { em.emit(skillFileEvent(ctx, h, action)) }()
			return
		}
		// The bare /context: the window, the system prompt, what shaped the
		// context and the settings, as text (contextview.go). The TUI opens
		// its screen and does not ask.
		if id == "context" {
			em.emit(&proto.ControlEvent{ID: id, Action: action, Message: contextView(h, &em.ctx)})
			return
		}
		// /context config [--max N] [--compact-buffer N] [--tool-lod N]
		// [--recap-nudge N] [--ceiling N]: saved for this model (dun/window.go);
		// bare, the settings in force.
		if id == "ctxconfig" {
			go func() {
				msg, _, err := contextConfigCmd(ctx, h, action)
				if err != nil {
					msg = "context config: " + err.Error()
				}
				em.emit(&proto.ControlEvent{ID: id, Action: action, Message: msg})
				em.emit(settingsEvent())
			}()
			return
		}
		// /session-review [id] | extract <n>|all (harness/sessionreview.go):
		// detached, a model call each. The wait is a notification, not a
		// control event: an ACP editor takes the first control event as the
		// command's one reply, and the review would come after it, unshown.
		if id == "sessionreview" {
			verb, rest, _ := strings.Cut(strings.TrimSpace(action), " ")
			wait := "session review: gathering the facts and asking the model…"
			if verb == "extract" {
				wait = "session review: drafting the skills…"
			}
			em.emit(&proto.Notification{Text: wait})
			go func() {
				defer harness.RecoverSide("review")
				em.emit(&proto.ControlEvent{ID: id, Action: action, Message: sessionReviewCmd(ctx, h, verb, rest)})
			}()
			return
		}
		// /journal: what the agent did, in time order (dun/journal.go).
		// "screen" is the TUI's data; now is detached, since it waits on
		// one model call.
		if id == "journal" {
			verb := strings.ToLower(strings.TrimSpace(action))
			switch verb {
			case "screen":
				em.emit(journalEvent(h))
				return
			case "now":
				em.emit(&proto.ControlEvent{ID: id, Action: action, Message: "journal: writing an entry…"})
				go func() {
					defer harness.RecoverSide("journal")
					e, n, err := h.JournalNow(ctx)
					msg := ""
					if err != nil {
						msg = "journal: " + err.Error()
					} else {
						msg = "journal: " + e.Line(n) + " · /journal view " + strconv.Itoa(n)
					}
					em.emit(&proto.ControlEvent{ID: id, Action: action, Message: msg})
					em.emit(journalEvent(h)) // an open screen refreshes
				}()
				return
			}
			msg, err := h.JournalCmd(action)
			if err != nil {
				msg = "journal: " + err.Error()
			}
			em.emit(&proto.ControlEvent{ID: id, Action: action, Message: msg})
			return
		}
		// /plan: the task plan (dun/plan.go). "view" is the screen's
		// data; the rest are the person's changes, answered with the plan
		// again so an open screen refreshes.
		if id == "plan" {
			if action == "view" {
				em.emit(planEvent(h, ""))
				return
			}
			// spawn: a new session that owns a plan (harness/planspawn.go),
			// detached: dund's reply comes in on this reader goroutine.
			if rest, ok := strings.CutPrefix(strings.TrimSpace(action), "spawn"); ok && (rest == "" || rest[0] == ' ') {
				go func() {
					msg, err := h.PlanSpawnCmd(ctx, rest, ticket)
					if err != nil {
						msg = "plan: " + err.Error()
					}
					em.emit(&proto.ControlEvent{ID: id, Action: action, Message: msg})
				}()
				return
			}
			// summary: one side call, detached, beside any turn
			// (dun/plansummary.go). The plan events it sends carry
			// "summarizing…" and then the summary; the reply is the text,
			// for a client with no screen.
			if strings.EqualFold(strings.TrimSpace(action), "summary") {
				go func() {
					s, err := h.SummarizePlan(ctx)
					msg := ""
					if err != nil {
						msg = "plan summary: " + err.Error()
					} else {
						msg = "plan summary · " + s.Made() + "\n\n" + s.Text
					}
					em.emit(&proto.ControlEvent{ID: id, Action: action, Message: msg})
				}()
				return
			}
			run := func() {
				msg, err := h.PlanCmd(ctx, action)
				if err != nil {
					msg = "plan: " + err.Error()
				}
				em.emit(&proto.ControlEvent{ID: id, Action: action, Message: msg})
				em.emit(planEvent(h, ""))
			}
			// tell: dund delivers it to a step's child (harness
			// planTellOwner), detached as spawn is.
			if verb, _, _ := strings.Cut(strings.TrimSpace(action), " "); strings.EqualFold(verb, "tell") {
				go run()
				return
			}
			run()
			return
		}
		// /file: paths outside the workspace the file tools may use, at a
		// scope, each read or write and indexed or not (dun/fileadd.go).
		// Detached: a change restarts the servers, and a shared one's start
		// asks dund (mcp_share), whose reply comes in on this reader.
		if id == "files" {
			go func() {
				msg, err := fileCmd(h, action)
				if err != nil {
					msg = "file: " + err.Error()
				} else if strings.TrimSpace(action) != "" {
					h.Aside(h.FilesAside()) // the model must know read from write
				}
				em.emit(&proto.ControlEvent{ID: id, Action: action, Message: msg})
			}()
			return
		}
		// A client's throttled sign that the person is here (the TUI, the
		// web client, the ACP bridge): a pending settle starts its delay
		// again (harness/settle.go). No reply: it is not news.
		if id == "presence" {
			h.SettlePresence()
			return
		}
		// Up with messages queued (the TUI): take back the ones the running
		// turn has not taken, for the composer.
		if id == "unqueue" {
			ids := []string{}
			for _, q := range h.Unqueue() {
				ids = append(ids, q.ID)
			}
			em.emit(&proto.Withdrawn{IDs: ids})
			em.emit(&proto.Queued{Count: h.Queued()})
			return
		}
		// /retry: bare says the settings; a preset or a knob is set on the
		// client at once and saved (retrycmd.go).
		if id == "retry" {
			c := h.LLMClient()
			if c == nil {
				em.emit(&proto.ControlEvent{ID: id, Action: action, Message: "retry: this session's model client has no retry settings"})
				return
			}
			msg, save, err := retryCmd(c, action)
			if err != nil {
				msg = "retry: " + err.Error()
			} else if save != nil {
				if err := dunconfig.SaveConfig(*save); err != nil {
					msg += " — but not saved: " + err.Error()
				}
			}
			em.emit(&proto.ControlEvent{ID: id, Action: action, Message: msg})
			return
		}
		// loops (/context config loops, a TUI command): bare says the settings
		// and what was found; a mode or a knob applies from the next reply and
		// is saved (loopscmd.go).
		if id == "loops" {
			msg, save, err := loopWatch.command(action)
			if err != nil {
				msg = "context config loops: " + err.Error()
			} else if save != nil {
				if err := dunconfig.SaveConfig(*save); err != nil {
					msg += " — but not saved: " + err.Error()
				}
			}
			em.emit(&proto.ControlEvent{ID: id, Action: action, Message: msg})
			return
		}
		// /usage spend: the Spend tab asks for the month's spend and the budget
		// (a spend_report), and reconcile and budget change them; the login
		// needs a terminal, so it says the command (spendcmd.go). Detached:
		// the billing report is a network read.
		if id == "spend" {
			go func() {
				if strings.TrimSpace(action) == "" {
					em.emit(&proto.SpendReport{Text: spendControl(ctx, "")})
					return
				}
				em.emit(&proto.ControlEvent{ID: id, Action: action, Message: spendControl(ctx, action)})
				em.emit(&proto.SpendReport{Text: spendControl(ctx, "")})
			}()
			return
		}
		// /model: bare, every role's model as text; caps | probe, what the
		// session's model is known to do, and the explicit check
		// (capscmd.go); the rest sets a model, and a switch of main asks
		// dund for a new engine on it (modelview.go). Detached: a probe is
		// requests.
		if id == "model" {
			go func() {
				msg, move := modelControl(ctx, h, action)
				em.emit(&proto.ControlEvent{ID: id, Action: action, Message: msg})
				if move != nil {
					em.emit(move)
				}
				if f := strings.Fields(action); len(f) > 0 && (strings.EqualFold(f[0], "bless") || strings.EqualFold(f[0], "unbless")) {
					providersMu.Lock() // the marks follow the blessing
					em.emit(modelsEvent())
					providersMu.Unlock()
				}
			}()
			return
		}
		// /usage: bare, this session's usage and the month's spend as text;
		// spend, repairs and perf likewise (usageview.go). Detached: the
		// month's spend is a network read, repairs a ledger read.
		if id == "usage" {
			go func() { em.emit(&proto.ControlEvent{ID: id, Action: action, Message: usageControl(ctx, h, action)}) }()
			return
		}
		// /config: bare, the session's model settings as text; reset and
		// effort save a role's or a tier's (configview.go). The TUI shows
		// and saves its own and does not ask.
		if id == "config" {
			em.emit(&proto.ControlEvent{ID: id, Action: action, Message: configControl(action)})
			return
		}
		// /status: this session as text (statusview.go). Detached: the
		// server and skill lists wait on the server lock.
		if id == "status" {
			go func() { em.emit(&proto.ControlEvent{ID: id, Action: action, Message: statusView(h)}) }()
			return
		}
		// /effort: bare says the value; a value on the scale (or a named
		// point, or default) is set, saved, and applies from the next
		// request (harness/effort.go). A provider level word is refused.
		if id == "effort" {
			msg := "effort: " + effortSaid(h, h.Effort())
			if action != "" {
				if err := h.SetEffort(action); err != nil {
					msg = "effort: " + err.Error()
				} else {
					enginecmd.EffortLevel = h.Effort()
					msg = "effort: " + effortSaid(h, enginecmd.EffortLevel) + " (saved; from the next request)"
					// Main on a tier's model, /effort naming another tier: the
					// engine restarts on that tier's model at its next idle
					// (dund, proto.MoveRequest); a tier with none keeps this one.
					if to, model, keep := h.MainTierMove(enginecmd.EffortLevel); model != "" {
						msg = fmt.Sprintf("effort: now on %s: %s, effort %s (saved; the model switches at the turn's end)", to, model, enginecmd.EffortLevel)
						em.emit(&proto.MoveRequest{Why: "effort names tier " + to + ": switching main to " + model})
					} else if keep != "" {
						msg += "; " + keep
					}
				}
			}
			// The value is kept; the level this model is sent is said beside it
			// when the clamp moved it.
			if eff, why := h.EffortSent(); why != "" {
				msg += "; sent as " + eff + ": " + why
			}
			em.emit(&proto.ControlEvent{ID: id, Action: action, Message: msg})
			em.emit(commandsEvent(h))
			em.emit(settingsEvent())
			return
		}
		// /rules: bare reports; "full|summary|index" saves the project's
		// mode (with a scope, that scope's); on|off|unset <file> and mode
		// <mode> [--scope] are the rules switches' (switchesengine.go).
		// Detached: summary is a model round trip, and every change rebuilds
		// the tool set, which waits for a running turn.
		if id == "rules" {
			go func() {
				defer harness.RecoverSide("rules")
				msg, err := rulesCmd(ctx, h, action)
				if err != nil {
					msg = "rules: " + err.Error()
				}
				em.emit(&proto.ControlEvent{ID: id, Action: action, Message: msg})
			}()
			return
		}
		// The session's instructions from an ACP systemPrompt (mode append,
		// internal/acp's open): the text is held at session scope
		// (harness.SetRuleText, the session's sidecar) and rendered into
		// every request's system prompt; a load carrying a systemPrompt
		// replaces the held text. Detached: the tool-set rebuild waits for
		// a running turn, as /rules is.
		if id == "rules-text" {
			go func() {
				defer harness.RecoverSide("rules-text")
				if err := h.SetRuleText(action); err != nil {
					em.emit(&proto.ControlEvent{ID: id, Action: "error", Message: "rules: " + err.Error()})
					return
				}
				em.emit(&proto.ControlEvent{ID: id, Message: "rules: session instructions held"})
			}()
			return
		}
		// /repaint report: the action is a capture directory; the model call
		// reads its prompt.txt and writes model-output.txt (repaint.go).
		// Detached: a model round trip. The event carries the directory or
		// the error, never the capture.
		if id == "repaint" {
			go func() {
				defer harness.RecoverSide("repaint")
				if err := h.RepaintReport(ctx, action); err != nil {
					em.emit(&proto.ControlEvent{ID: id, Action: "error", Message: "repaint report: " + err.Error()})
					return
				}
				em.emit(&proto.ControlEvent{ID: id, Action: "done", Message: "repaint report: model output in " + action})
			}()
			return
		}
		// /memories: the project's notes, strategies and constraints and
		// what has happened to them; add, rm, important, unimportant.
		if id == "memories" {
			if strings.TrimSpace(action) == "" {
				em.emit(&proto.ControlEvent{ID: id, Message: memoriesListing(h.Memories(), h.Remembering())})
				return
			}
			msg, err := h.MemoriesCommand(action)
			if err != nil {
				msg = "memories: " + err.Error()
			}
			em.emit(&proto.ControlEvent{ID: id, Message: msg})
			return
		}
		// /skill drafts|show|approve|reject: the drafts skill extraction
		// wrote, and the person's review of them (dun/skilldrafts.go).
		if id == "skilldrafts" {
			msg, err := h.SkillDraftsCommand(action)
			if err != nil {
				msg = "skill: " + err.Error()
			}
			em.emit(&proto.ControlEvent{ID: id, Action: action, Message: msg})
			return
		}
		// An MCP prompt, run as a slash command: rendered here, sent back for
		// the UI to submit as the user's message — so it is echoed, queued and
		// recorded exactly like one typed.
		if id == "prompt" {
			go func() {
				var p struct {
					Server string            `json:"server"`
					Name   string            `json:"name"`
					Args   map[string]string `json:"args"`
				}
				text, err := "", json.Unmarshal([]byte(action), &p)
				if err == nil {
					text, err = h.RenderPrompt(ctx, p.Server, p.Name, p.Args)
				}
				if err != nil {
					em.emit(&proto.ControlEvent{ID: id, Message: "prompt " + p.Server + ":" + p.Name + ": " + err.Error()})
					return
				}
				em.emit(&proto.PromptText{Text: text})
			}()
			return
		}
		// A control command that ASKS, or calls dund, cannot run here. This
		// callback is on the reader goroutine, which is the only reader of
		// `answer` events and of dund's replies — block it on either and the
		// reply can never arrive, so the session hangs. Detach it: the command
		// runs to completion on its own goroutine and emits when it is done,
		// which is also what lets the human keep typing while deciding.
		// dund's plan controls run one at a time (planCtlMu), in about the
		// order sent: each edits the one plan.
		//
		// The trade is that a `quit` arriving while the question is open can
		// outrun the reply. That is the right way round — the alternative is a
		// session that cannot be quit until someone answers — and the ask itself
		// unblocks on ctx, so nothing is left hanging.
		if ctrlCmdOffReader(id, action) {
			detached = true
			go func() {
				defer h.CommitItems(item)
				defer harness.RecoverSide("control " + id)
				if strings.HasPrefix(id, "plan-") {
					planCtlMu.Lock()
					defer planCtlMu.Unlock()
				}
				if isolateBuilds(id, action) {
					em.emit(&proto.ControlEvent{ID: id, Action: action, Message: "isolate: setting the docker image (a Dockerfile is built; this can take a while) ..."})
				}
				msg := runControlCmd(ctx, h, id, action)
				em.emit(&proto.ControlEvent{ID: id, Action: action, Message: msg})
			}()
			return
		}
		wsBefore, isoBefore := h.Workspace(), isolationMode(h)
		msg := runControlCmd(ctx, h, id, action)
		em.emit(&proto.ControlEvent{ID: id, Action: action, Message: msg})
		for _, ev := range isolateEvents(h, wsBefore, isoBefore) {
			em.emit(ev)
		}
	}
	in.setCtrlCmd(func(id, action, ticket, item string) {
		if id != "slash" && id != "editor" { // a slash line starts its own clock (above); editor is no command
			clock.start(ctrlCmdName(id, action), time.Now(), id)
		}
		ctrlCmd(id, action, ticket, item)
	})
	in.setResetCb(func() { resetCmd(clearChoice{}) }) // a bare reset command: as bare /clear
	// Agent scope: the human reading a child's conversation, or steering it.
	// `view` sends the scrollback (a stopped child's too) and starts the
	// watch that forwards its new entries; `leave` ends it.
	if peers != nil {
		// A global server change made here reaches the owner's other
		// sessions (proto.ServersChanged); not waited for.
		mcpserver.OnUserServersWritten = func() {
			go func() { _, _ = peers.call(context.Background(), proto.PeerRequest{Op: "servers"}) }()
		}
		// A plan loop bound to a step ends when the step is done: the
		// join's conformance pass ends the loops bound to it at dund
		// (harness.SetLoopEnd, peers.loopStepDone).
		h.SetLoopEnd(peers.loopStepDone)
	}
	in.setPeerFn(peerIn(h, em))
	if afterHandlers != nil {
		afterHandlers()
	}
	// An older client's or dund's word to an in-process child (proto.AgentCmd
	// tell, continue): none runs in this engine (6e). view and leave
	// open nothing, so they get no answer.
	in.setAgentFn(func(a proto.AgentCmd) {
		n, err := strconv.Atoi(a.ID)
		if err != nil || (a.Action != "tell" && a.Action != "continue") {
			return
		}
		em.emit(&proto.AgentTold{Agent: n, Message: fmt.Sprintf("no agent #%d: no child runs in this engine (6e); a child is a session of its own", n)})
	})
	// A plan firing (dund's LoopFire): bind the loop to its step (a loop
	// bound to a step ends when the step's done-when passes after its
	// join — skipped runs and all: the binding is the loop's, not the
	// run's), dispatch the ready steps with no model call — a ready step's
	// sub-agent starts, plan alone hands every ready agent: sub step to a
	// child, the gate's output riding their briefs — and answer with
	// LoopFireDone, so dund counts a skipped run as a gated one.
	//
	// Detached from the input loop, one firing at a time: a start can
	// spawn a sub-agent (a client build, a plan edit), and the input loop
	// is the only reader of answer and interrupt, so it must not wait on
	// one. A move that would ask the person is refused for a firing
	// instead (harness stepDispatch.unattended).
	var loopFireMu sync.Mutex
	in.setLoopFn(func(lf proto.LoopFire) {
		go func() {
			defer harness.RecoverSide("loopfire")
			loopFireMu.Lock()
			defer loopFireMu.Unlock()
			h.BindPlanLoop(lf.Loop, lf.Step)
			res := h.LoopFire(lf.Step, lf.Gate)
			em.emit(&proto.LoopFireDone{Loop: lf.Loop, Skipped: res.Skipped, Why: res.Why, Started: res.Started})
		}()
	})
	// A message that arrives while a turn is running does NOT wait for it. It is
	// buffered and lifted into the next tool result, so the model reads it inside
	// the turn it is already running — and several of them batch. Only when no turn
	// is in flight does a message start one (the channel path below). The gate
	// (harness/turngate.go) is the one a sub-agent's tell goes through too.
	in.setMidTurn(func(msg userMsg) bool {
		mid := harness.NewMessageID()
		um := harness.UserInput{ID: mid, Text: msg.content, Images: dunImages(msg.images), Item: msg.item}
		// Echo BEFORE Say: Say can release an exec wait, and the delivered
		// event that follows its result names this id.
		switch h.Gate().Offer(h, um, func() { em.emit(&proto.UserEcho{ID: mid, Content: msg.content, Queued: true}) }) {
		case harness.OfferHeld:
			em.emit(&proto.Notification{Text: "a message with images waits for this turn to end: an image cannot ride a tool result"})
			return true
		case harness.OfferQueued:
			em.emit(&proto.Queued{Text: msg.content, Count: h.Queued()})
			return true
		}
		return false
	})
	if first.task != "" {
		// A task given on the command line is the whole run: it waits for
		// the servers still starting, so it has every tool it was started
		// with. A person typing waits for nothing (harness.Start).
		h.WaitServers(ctx)
		if first.ready != nil {
			first.ready()
		}
		turn(ctx, h, em, first.task, first.images)
	}
	users := in.users
	// The plan, when there is one (kept from before a restart too): a
	// client that connects later reads it from the snapshot's state.
	if ev := startPlan(h); ev != nil {
		em.emit(ev)
	}
	if len(h.Until().Conds) > 0 { // kept from before a restart (until.go)
		em.emit(untilEvent(h))
	}
	// A turn that fails must not end the session — the user is still sitting
	// there and the conversation is still on disk. But the pending work that
	// turn was going to claim is still pending, so retrying it immediately would
	// spin: provider down, turn fails, still pending, turn fails… autoContinue
	// stops that. It is re-armed by anything NEW arriving (a message, a
	// background completion), which is exactly when a retry is worth making.
	autoContinue := true
	for {
		enginePull.at(false) // looking at its work (pull.go)
		// A /clear that waited for the turn just over: before anything runs.
		if clk, waited, c := clr.take(); clk != nil {
			clk.Mark("stopping " + waited)
			clearNow(h, em, clk, c)
		}
		// A question the last engine left open: asked again, and the turn
		// goes on with its answer (harness replay.go). Before /until: a
		// paused run waits on it.
		if h.PendingReplay() != nil && !enginePull.mayRun() {
			// pull: asked again once dund grants a slot
		} else if ran, ok := replayStep(ctx, h, em); ran {
			autoContinue = ok
			continue
		}
		// A stop condition's run (/until): its next turn, or why it stopped.
		if ran, ok := untilStep(ctx, h, em); ran {
			autoContinue = ok
			continue
		}
		// A message with images held during the last turn starts the next.
		if msg, ok := h.Gate().TakeHeld(); ok {
			turn(harness.WithItem(ctx, msg.Item), h, em, msg.Text, protoImages(msg.Images))
			autoContinue = true
			continue
		}
		// Anything buffered while the last turn ran (or after it failed on the
		// provider) is delivered now, in ONE turn — including a message the user
		// sent to nudge a dead session back to life. Not in a headless run
		// whose last turn failed (emitter.halted).
		if autoContinue && h.Pending() > 0 && !em.halted() {
			if !enginePull.mayRun() {
				// pull: it runs once dund grants a slot (pull.go)
			} else if !mayWake() { // dund is upgrading: kept for after the restart
				holdWakes(h, em)
			} else {
				autoContinue = continueTurn(ctx, h, em)
				continue
			}
		}
		// Nothing to run: a stopped /until run that has settled with its plan
		// done drops its conditions (until.go).
		untilSettledStep(ctx, h, em)
		if users == nil { // input is done; finish the background work, then leave
			if more, why := drainStep(ctx, h, em); !more {
				ex := &proto.Exit{Reason: why}
				em.emit(ex) // its End: how the last turn ended (emitter.end)
				// --non-interactive: a run whose last turn failed (a request
				// refused) exits non-zero, after its error event; the caller
				// has no one to read the event. The --timeout cut is not a
				// failure here (exitStatus).
				if h.NonInteractive() {
					code, _ = exitStatus(ex.End) // 3: the endpoint (headless_exit.go)
				}
				return code
			}
			continue
		}
		enginePull.at(true)
		select {
		case <-enginePull.poke:
			// the slot or the work changed: looked at from the top
		case <-h.Gate().Held():
			// taken at the top of the loop
		case msg, ok := <-users:
			if !ok {
				if in.stopped() {
					em.emit(&proto.Exit{Reason: "stopped"})
					return 0 // explicit stop: don't wait for background jobs
				}
				// A closed channel is always ready in select, so stop selecting
				// on it and hand the loop to drainStep.
				users = nil
				continue
			}
			enginePull.at(false)
			turn(harness.WithItem(ctx, msg.item), h, em, msg.content, msg.images)
			autoContinue = true
		case <-h.Wake():
			// A background job finished; run a turn to process its notification.
			if em.halted() { // kept for the script's next message, if any
				continue
			}
			if !enginePull.mayRun() {
				continue // it runs once dund grants a slot (the top of the loop)
			}
			if !mayWake() {
				holdWakes(h, em)
				continue
			}
			enginePull.at(false)
			autoContinue = continueTurn(ctx, h, em)
		case <-wakeHoldChanged:
			// Held: what is pending now is kept (the top of the loop). The
			// hold ended without a restart: what it kept runs now.
			autoContinue = true
		case <-ctx.Done():
			// Only ctrl-C reaches here now: --timeout bounds a turn, not the
			// session. Say so, rather than dying silently and leaving the TUI to
			// report a bare "engine exited".
			em.emit(&proto.Exit{Reason: "interrupted"})
			return 0
		}
	}
}

// drainStep advances the post-input drain by one turn. more false: there is
// nothing left to wait for, and why is the exit event's reason ("input
// closed"; "jobs quiet" when every job left running went quiet).
//
// It only ever BLOCKS while a job is actually in flight. With nothing running it
// takes a queued wake (or a leftover notification) and finishes, so a pending
// entry that arrived without a wake — proactive RAG publishes straight to the
// inbox — can't strand the loop until --timeout.
func drainStep(ctx context.Context, h *harness.Harness, em *emitter) (more bool, why string) {
	const closed, quiet = "input closed", "jobs quiet"
	// A failed turn ends the drain rather than being retried. Unlike the
	// interactive loop there is nobody left to fix anything — stdin is closed —
	// so the pending work would fail identically forever; and the failure
	// stays the run's exit status (emitter.halted).
	if em.halted() {
		return false, closed
	}
	// A session's children (dunctl agent run) are waited for: their
	// reports are what the model ended its turn to wait on (docs/sessions.md).
	if h.ChildrenRunning() > 0 {
		select {
		case <-h.Wake():
		case <-ctx.Done():
			return false, closed
		}
		return continueTurn(ctx, h, em), closed
	}
	if h.BackgroundRunning() > 0 {
		if h.AllJobsQuiet(harness.QuietJobEnd) {
			return false, quiet
		}
		select {
		case <-h.Wake():
		case <-ctx.Done():
			return false, closed
		case <-time.After(h.QuietIn(harness.QuietJobEnd)):
			if h.AllJobsQuiet(harness.QuietJobEnd) {
				return false, quiet
			}
		}
		return continueTurn(ctx, h, em), closed
	}
	select {
	case <-h.Wake(): // a completion that raced the BackgroundRunning check
		return continueTurn(ctx, h, em), closed
	default:
	}
	if h.Pending() > 0 {
		return continueTurn(ctx, h, em), closed
	}
	return false, closed
}

// continueTurn runs a turn with no new user message (to process a background
// job's completion notification, or a message buffered mid-turn) and emits its
// events.
func continueTurn(ctx context.Context, h *harness.Harness, em *emitter) bool {
	em.emit(&proto.Turn{Kind: "continue"})
	h.BeginTurnStats()
	tctx, end := beginTurn(ctx)
	defer end()
	mark := h.Gate().News()
	h.Gate().Begin()
	res, err := h.Continue(tctx)
	h.Gate().End()
	return endContinue(ctx, tctx, h, em, res, err, mark)
}

// endContinue ends a turn that had no new user message (continueTurn,
// replayStep). mark is the gate's News before the turn began: a failed
// turn reports false (no retry: the work it failed on would fail again)
// unless a message was queued while it ran. That message is news, the
// thing the loop's autoContinue waits for; without this it sat queued
// until yet another message arrived.
func endContinue(ctx, tctx context.Context, h *harness.Harness, em *emitter, res agent.TurnResult, err error, mark uint64) bool {
	if errors.Is(err, harness.ErrSuspended) { // the stop cut a question: the next engine asks it
		em.emit(&proto.Done{Reason: "suspended"})
		return true
	}
	// turnErr first: a budget cut arrives as an interrupt, and is an error.
	err = turnErr(tctx, err)
	if errors.Is(err, harness.ErrInterrupted) {
		emitInterrupted(h, em, res)
		return true // what was queued during it runs next
	}
	if err != nil {
		emitFailedUsage(h, em, res)
		emitTurnError(ctx, h, em, err)
		return h.Gate().News() != mark
	}
	em.emit(usageEvent(h, res.Usage)) // the reply's message went from its write (emitRecorded)
	em.emit(&proto.Done{})
	return true
}

// replayStep runs the turn a question the last engine left open continues
// (harness replay.go): asked again, its answer the call's result, the turn
// going on from there. ran false: no such question.
func replayStep(ctx context.Context, h *harness.Harness, em *emitter) (ran, ok bool) {
	if h.PendingReplay() == nil {
		return false, false
	}
	em.emit(&proto.Turn{Kind: "continue"})
	h.BeginTurnStats()
	tctx, end := beginTurn(ctx)
	defer end()
	mark := h.Gate().News()
	h.Gate().Begin()
	res, ran, err := h.Replay(tctx)
	h.Gate().End()
	if !ran { // gone since the check (answered, cleared): end the turn opened
		em.emit(&proto.Done{})
		return true, true
	}
	return true, endContinue(ctx, tctx, h, em, res, err, mark)
}

// suggestEnabled mirrors --no-suggest (inverted); the `suggest` control command emits next-message
// suggestions after `done` when set. On by default.
var suggestEnabled bool

// engineModel, engineURL and engineProvider are what this engine runs on, for
// the settings event. Set once at start.
var engineModel, engineURL, engineProvider string

// settingsEvent is the session's shared toggles.
func settingsEvent() *proto.Settings {
	ev := &proto.Settings{Model: engineModel, Provider: engineProvider, URL: engineURL,
		Rephrase: enginecmd.RephraseOn, Suggest: enginecmd.SuggestMode, Effort: enginecmd.EffortLevel, Data: dataName(engineData), Box: sandboxEvent()}
	ev.EffortWords = enginecmd.EffortWords(enginecmd.EffortLevel)
	var roles []harness.RoleChoice
	h, _ := enginecmd.EngineHarness.Load().(*harness.Harness)
	if h != nil {
		roles = h.Roles()
	}
	ev.Tiers, ev.DefaultTier = tiersProto(engineTiers, roles), engineTiers.Default
	if h != nil {
		ev.Profile, ev.Mode = h.Profile(), h.Mode() // mode.go
		max, from, buf, lod, nudge, ceil, ttl, budget := h.ContextSettings()
		ev.Context = &proto.ContextSettings{Max: max, MaxFrom: from, CompactBuffer: buf, ToolLOD: lod, RecapNudge: nudge, Ceiling: ceil, CacheTTL: ttl, Budget: budget}
	}
	return ev
}

// contextConfigCmd is /context config's engine side: "" the settings in
// force; "--max 256k --compact-buffer 32k --tool-lod 4k --recap-nudge 20k",
// any of them, each a number of tokens (characters for --tool-lod), or
// default.
func contextConfigCmd(ctx context.Context, h *harness.Harness, action string) (string, bool, error) {
	f := strings.Fields(action)
	if len(f) == 0 {
		return h.ContextStatus(), false, nil
	}
	changes := map[string]float64{}
	for i := 0; i < len(f); i++ {
		k, v, hasEq := strings.Cut(strings.TrimLeft(f[i], "-"), "=")
		if !strings.HasPrefix(f[i], "--") || !slices.Contains(harness.ContextKeys, k) {
			return "", false, fmt.Errorf("%q: want --%s", f[i], strings.Join(harness.ContextKeys, ", --"))
		}
		if !hasEq {
			if i+1 >= len(f) {
				return "", false, fmt.Errorf("--%s needs a value (a number like 128k, or default)", k)
			}
			i++
			v = f[i]
		}
		if v == "default" || v == "auto" {
			changes[k] = 0
			continue
		}
		if k == "budget" {
			// The budget is money, not tokens: 20, 20.5, not 20k.
			n, err := strconv.ParseFloat(v, 64)
			if err != nil || n < 0 {
				return "", false, fmt.Errorf("--%s: %q wants a number (money, e.g. 20)", k, v)
			}
			changes[k] = n
			continue
		}
		n, err := harness.ParseTokens(v)
		if err != nil {
			return "", false, fmt.Errorf("--%s: %v", k, err)
		}
		changes[k] = float64(n)
	}
	msg, err := h.ConfigureContext(ctx, changes)
	return msg, true, err
}

// turnTimeout is --timeout applied PER TURN (interactive engine only; 0 = none).
// See the comment where it is set.
var turnTimeout time.Duration

// A turn that hangs is cut off without taking the session with it — the next
// message starts a fresh turn against a live context. See beginTurn.

// wakeHold is dund's proto.UpgradeHold: while on, the engine starts no turn
// of its own (a wake, or news left pending after a turn); it writes the news
// into the conversation and reports wake_held, and dund wakes the session
// after its restart (USER 2026-11-17). A person's message is not held.
// wakePass lets one wake through: dund's waking ServiceNotice, its one wake
// while an upgrade is pending. wakeHoldChanged pokes the loop.
var (
	wakeHold        atomic.Bool
	wakePass        atomic.Bool
	wakeHoldChanged = make(chan struct{}, 1)
	wakeHoldGen     atomic.Int64 // the newest hold taken; older ones are ignored
)

// setWakeHold takes dund's hold of generation gen, unless a newer one was
// taken (0: an unnumbered one, always taken). One caller, the input reader.
func setWakeHold(on bool, gen int64) {
	if gen != 0 {
		if gen < wakeHoldGen.Load() {
			return
		}
		wakeHoldGen.Store(gen)
	}
	wakeHold.Store(on)
	wakePass.Store(false)
	select {
	case wakeHoldChanged <- struct{}{}:
	default:
	}
}

// mayWake reports whether a turn of the engine's own may start now, using up
// the pass if that is what lets it.
func mayWake() bool { return !wakeHold.Load() || wakePass.Swap(false) }

// holdWakes keeps the pending news for after dund's restart: into the
// conversation, and dund is told.
func holdWakes(h *harness.Harness, em *emitter) {
	if n := h.HoldPending(); n > 0 {
		em.emit(&proto.WakeHeld{Count: n})
	}
}

// afterCompleteAsk, when set, runs after a turn's CompleteAsk, before its
// message is written (a test's: the gap a load meets, docs/dun-acp.md
// "The incremental load", the person's message is received first).
var afterCompleteAsk func()

// afterHandlers, when set, runs once runProgrammatic has installed the
// command handlers, before the rest of its setup (a test's: a command
// runs and replies while the setup waits).
var afterHandlers func()

// turn runs one user message to completion. It reports whether the turn
// succeeded — NOT whether the engine should stop. A failed turn never ends the
// session: the conversation is on disk and the next message picks up from it.
func turn(ctx context.Context, h *harness.Harness, em *emitter, task string, imgs []proto.Image) bool {
	// pull: the turn's own item is done when the turn is, written or not
	// (images refused, a vision path that writes no entry, a failure):
	// committed then unless something still carries it (harness items.go).
	defer h.CommitLoose(harness.ItemOf(ctx))
	// Known to be refused (no vision, nothing to describe the images): the
	// message goes back to the user before it is shown as sent.
	if len(imgs) > 0 {
		if why := h.ImagesRefused(); why != "" {
			refuseImages(em, why, task, imgs)
			return true
		}
	}
	// What the user typed, before any rephrase: every client renders the
	// message from this, not from what it sent itself.
	mid := harness.NewMessageID()
	if !h.Received(mid, task) { // the record takes it first; its echo goes from the write
		em.emit(&proto.UserEcho{ID: mid, Content: task})
	}
	em.emit(&proto.Turn{Kind: "user"})
	h.BeginTurnStats()
	tctx, end := beginTurn(ctx)
	defer end()
	// While the turn runs the input router queues a message for it
	// (harness.TurnGate) instead of handing it to the loop as a new one.
	h.Gate().Begin()
	if len(imgs) > 0 {
		// Not rephrased: a rewrite would move or drop the labels the images
		// are placed by.
		res, err := h.AskImages(tctx, mid, task, dunImages(imgs))
		h.Gate().End()
		var refused *harness.ImageRefusedError
		if errors.As(err, &refused) {
			refuseImages(em, refused.Msg, task, imgs)
			return true
		}
		return endTurn(ctx, tctx, h, em, res, err)
	}
	// A complete ask (harness completeask.go, docs/product.md F22): the
	// person's first ask that lacks a part runs on its rewrite, and they see
	// one line saying so; only a blocking open question holds the turn for
	// their answer, whose wake runs on the brief.
	c := h.CompleteAsk(tctx, task)
	if f := afterCompleteAsk; f != nil {
		f() // a test's: a load between the echo and the entry's write
	}
	if c.Note != "" {
		em.emit(&proto.Notification{Kind: "brief", Text: c.Note})
	}
	if c.Held {
		h.CommitItems(harness.ItemOf(ctx)) // held for an answer: the message is the ask's now
		h.Gate().End()
		em.emit(&proto.Done{})
		return true
	}
	task = c.Text
	if enginecmd.RephraseOn {
		// Rephrase BEFORE Ask: the store publishes the message it is passed, so
		// the rephrased text is what the session records and the model acts on.
		// The TUI still shows what the user typed. Best-effort — a failure
		// falls back to the original (see Rephrase).
		if r, err := h.Rephrase(tctx, task); err == nil {
			task = r
		}
	}
	res, err := h.AskAs(tctx, mid, task)
	h.Gate().End()
	return endTurn(ctx, tctx, h, em, res, err)
}

// endTurn reports how a user turn ended (see turn).
func endTurn(ctx, tctx context.Context, h *harness.Harness, em *emitter, res agent.TurnResult, err error) bool {
	if errors.Is(err, harness.ErrSuspended) { // the stop cut a question: the next engine asks it
		em.emit(&proto.Done{Reason: "suspended"})
		return true
	}
	// turnErr first: a budget cut arrives as an interrupt, and is an error.
	err = turnErr(tctx, err)
	if errors.Is(err, harness.ErrInterrupted) {
		emitInterrupted(h, em, res)
		return true
	}
	if err != nil {
		emitFailedUsage(h, em, res)
		emitTurnError(ctx, h, em, err)
		return false
	}
	em.emit(usageEvent(h, res.Usage)) // the reply's message went from its write (emitRecorded)
	em.emit(&proto.Done{})
	return true
}

// emitInterrupted ends a turn the user stopped. Not an error: the transcript
// holds what the turn produced and a marker, and the next message continues
// from there. The partial reply has already streamed as tokens, so there is
// no message event; done's reason tells clients to close the turn as cut.
func emitInterrupted(h *harness.Harness, em *emitter, res agent.TurnResult) {
	em.emit(usageEvent(h, res.Usage))
	em.emit(&proto.Done{Reason: "interrupted", Detail: h.InterruptedJobs()})
}

// emitFailedUsage reports what a failed turn cost. A turn that ends on an
// error (max turns, a provider failure) has still spent its rounds: without
// this its turn_stats and spend are in no usage event.
func emitFailedUsage(h *harness.Harness, em *emitter, res agent.TurnResult) {
	if res.Usage.Turns > 0 {
		em.emit(usageEvent(h, res.Usage))
	}
}

// emitTurnError reports a failed turn, and says whether the SESSION is over.
//
// Those are different facts and conflating them is what made a 30-minute
// deadline look like a crash: fatal is true only when the session context
// itself is gone (ctrl-C), in which case no message can help. Otherwise the
// turn is what died — the conversation is on disk, and the next message pairs
// off whatever was interrupted and continues from there.
//
// It also RECORDS the error in the session log, before emitting it. The UI is
// a scrollback: it shows the error once, to whoever is watching at that second,
// and then the failure is gone — which left the log with a turn that stopped
// mid-tool-call and no statement of why. Both turn paths funnel through here so
// the record cannot be attached to one of them and not the other; they had
// already drifted apart once.
func emitTurnError(sessionCtx context.Context, h *harness.Harness, em *emitter, err error) {
	end := turnEnd(err) // the run's exit class, on the event (headless_exit.go)
	h.RecordTurnError(err)
	if e := dunconfig.SetupMissing(err); e != nil {
		err = e
	}
	em.emit(&proto.Error{Error: err.Error(), Fatal: sessionCtx.Err() != nil, End: end})
}

// emitSuggestions asks for likely next user messages and emits them
// (best-effort). No-op unless suggestions are enabled.
//
// Called ONLY from the `suggest` control command now. It used to run at the end
// of every turn, which put a full LLM call between a tool result and the next
// thing the model did, and fired on autonomous turns nobody asked for. The UI
// decides when to ask, because the trigger depends on facts the engine cannot
// see: whether the input box is empty, and how long the person has sat still.
func emitSuggestions(ctx context.Context, h *harness.Harness, em *emitter) {
	defer harness.RecoverSide("suggest") // a goroutine root (the suggest control command)
	if !suggestEnabled {
		return
	}
	sugs, err := h.IdleSuggestions(ctx) // once per idle, for every client (suggest.go)
	if err != nil || len(sugs) == 0 {
		return
	}
	items := make([]proto.Suggestion, len(sugs))
	for i, s := range sugs {
		items[i] = proto.Suggestion{Text: s.Text, Prob: s.Prob}
	}
	em.emit(&proto.Suggestions{Items: items})
}

// closeSession discards this session for good: its worktree, its branch, and
// its transcript, so /resume cannot offer it back.
//
// Deliberately destructive and deliberately explicit — it is the counterpart to
// the startup prune, which refuses to delete anything holding work. This is how
// a human says "that work is finished with", which is the only way that call
// can safely be made.
func closeSession(workspace, sessionID string, wt *harness.Worktree, rag harness.RagLink, forget bool) string {
	var parts []string
	if wt != nil && wt.Branch != "" {
		root := harness.RepoRoot(workspace)
		if err := harness.RemoveWorktree(root, wt.Path, wt.Branch); err != nil {
			parts = append(parts, "worktree NOT removed: "+err.Error())
		} else {
			parts = append(parts, "removed worktree "+wt.Branch)
		}
	}
	if sessionID != "" {
		if forget {
			// Its folded history's documents first: ForgetSession removes the
			// files that name them.
			if err := harness.ForgetSessionFolds(rag, workspace, sessionID); err != nil {
				parts = append(parts, "folded history not yet removed from dund: "+err.Error())
			}
			harness.ForgetSession(workspace, sessionID)
			parts = append(parts, "forgot session "+sessionID)
		} else {
			// The folded history stays for 30 days, searchable from the
			// project's other sessions (--forget removes it now).
			if err := harness.KeepSessionFolds(rag, workspace, sessionID); err != nil {
				parts = append(parts, "folded history not sent to dund: "+err.Error())
			}
			harness.CloseSession(workspace, sessionID, time.Now())
			parts = append(parts, "closed session "+sessionID+" (folded history kept 30 days; /discard --forget removes it now)")
		}
	}
	if len(parts) == 0 {
		return "nothing to close — this session has no worktree and no transcript"
	}
	return "closed: " + strings.Join(parts, "; ")
}

// reportHousekeeping says what was cleaned and, more importantly, what was not.
// An abandoned worktree is the one thing here a human has to decide about.
func reportHousekeeping(res harness.PruneResult, sessions []string) {
	if n := len(res.Pruned); n > 0 {
		fmt.Fprintf(os.Stderr, "dun: pruned %s (%s)\n", textfmt.Plural(n, "stale worktree"), numfmt.HumanBytes(res.Freed))
	}
	if n := len(sessions); n > 0 {
		fmt.Fprintf(os.Stderr, "dun: pruned %s\n", textfmt.Plural(n, "old session"))
	}
	if n := len(res.Abandoned); n > 0 {
		fmt.Fprintf(os.Stderr, "dun: %s still hold work —\n", textfmt.Plural(n, "abandoned worktree"))
		for _, w := range res.Abandoned {
			fmt.Fprintf(os.Stderr, "  %s\n", w.Summary())
		}
		fmt.Fprintf(os.Stderr, "  (resume one with --resume, or discard it from the TUI with /close)\n")
	}
}

// effortSaid is main effort value v for /effort's reply: "2.5 (medium) —
// tier medium, .5: high on m".
func effortSaid(h *harness.Harness, v string) string {
	said := v
	if n := planfile.PointName(v); n != "" {
		said += " (" + n + ")"
	}
	return said + " — " + h.EffortWords(v)
}

// stopAllCmd is Stop all for the session (""). An older gateway's "agent
// N" named an in-process child: none runs in this engine (6e).
func stopAllCmd(h *harness.Harness, action string) *proto.ControlEvent {
	ev := &proto.ControlEvent{ID: "stop-all", Action: action}
	var res proto.StopAllResult
	if _, ok := strings.CutPrefix(action, "agent "); ok {
		res.Failed = []string{"stop-all: " + strconv.Quote(action) + ": no child runs in this engine (6e)"}
	} else {
		res = h.StopAll()
	}
	b, _ := json.Marshal(res)
	ev.Message = string(b)
	return ev
}

// nameCmd answers the control name: the session's name for the task at
// hand, as {"title"}, or {"error"}.
func nameCmd(h *harness.Harness, action string) *proto.ControlEvent {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	out := map[string]string{}
	if t, err := h.NameSession(ctx); err != nil {
		out["error"] = err.Error()
	} else {
		out["title"] = t
	}
	b, _ := json.Marshal(out)
	return &proto.ControlEvent{ID: "name", Action: action, Message: string(b)}
}

// discussCmd answers the control discuss ({"step", "ask", "start", "say"};
// {"step": "item:<path or url>", "item", "start"}: a file or link a
// message named; {"yours", "start"}: one of the person's asks; {"review", "item",
// "start"} or {"review", "end"}: a session review, from the gateway): its
// message is harness.DiscussResult as JSON, or {"error"}; a review's end
// is {} (its discussion dismissed).
func discussCmd(h *harness.Harness, action string) *proto.ControlEvent {
	ev := &proto.ControlEvent{ID: "discuss", Action: action}
	var a struct {
		Step   string `json:"step"`
		Yours  string `json:"yours"`
		Review string `json:"review"`
		Item   string `json:"item"`
		End    bool   `json:"end"`
		Ask    string `json:"ask"`
		Start  bool   `json:"start"`
		Say    string `json:"say"` // the person's first message (harness startDiscussion)
	}
	var out any
	switch {
	case json.Unmarshal([]byte(action), &a) != nil || strings.TrimSpace(a.Step) == "" && strings.TrimSpace(a.Yours) == "" && strings.TrimSpace(a.Review) == "":
		out = map[string]string{"error": "discuss: a step, one of your asks or a review is required"}
	case strings.TrimSpace(a.Review) != "" && a.End:
		h.ReviewClosed(a.Review)
		out = map[string]any{}
	case strings.TrimSpace(a.Review) != "":
		if r, err := h.DiscussReview(a.Review, a.Item, a.Start, a.Say); err != nil {
			out = map[string]string{"error": err.Error()}
		} else {
			out = r
		}
	case strings.TrimSpace(a.Yours) != "":
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		r, err := h.DiscussYours(ctx, a.Yours, a.Start, a.Say)
		cancel()
		if err != nil {
			out = map[string]string{"error": err.Error()}
		} else {
			out = r
		}
	case strings.HasPrefix(strings.TrimSpace(a.Step), "item:"): // a file or link a message named (harness discussitem.go)
		if r, err := h.DiscussItem(a.Step, a.Item, a.Start, a.Say); err != nil {
			out = map[string]string{"error": err.Error()}
		} else {
			out = r
		}
	default:
		if r, err := h.Discuss(a.Step, a.Ask, a.Start, a.Say); err != nil {
			out = map[string]string{"error": err.Error()}
		} else {
			out = r
		}
	}
	b, _ := json.Marshal(out)
	ev.Message = string(b)
	return ev
}

// subjectEditCmd answers the control subject-edit (proto.SubjectReq).
func subjectEditCmd(ctx context.Context, h *harness.Harness, action string) *proto.ControlEvent {
	var r proto.SubjectReq
	out := map[string]string{}
	if err := json.Unmarshal([]byte(action), &r); err != nil {
		out["error"] = "subject-edit: " + err.Error()
	} else if text, err := h.SubjectEdit(ctx, r); err != nil {
		out["error"] = err.Error()
	} else {
		out["text"] = text
	}
	b, _ := json.Marshal(out)
	return &proto.ControlEvent{ID: "subject-edit", Action: r.RID, Message: string(b)}
}

// toolEndCmd ends the call the tool-end action names ({"call", "reason"}):
// the answer the bridge waits for.
func toolEndCmd(h *harness.Harness, action string) *proto.ControlEvent {
	var a struct {
		Call   string `json:"call"`
		Reason string `json:"reason"`
	}
	if json.Unmarshal([]byte(action), &a) != nil || a.Call == "" {
		return &proto.ControlEvent{ID: "tool-end", Message: "tool-end: a call id is required"}
	}
	ev := &proto.ControlEvent{ID: "tool-end", Action: a.Call, Message: "ended"}
	if err := h.EndCall(a.Call, a.Reason); err != nil {
		ev.Message = err.Error()
	}
	return ev
}
