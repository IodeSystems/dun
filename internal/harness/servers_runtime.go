package harness

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/agentkit/mcpmgr"
	"github.com/iodesystems/dun/internal/mcpserver"
	"github.com/iodesystems/dun/internal/oauth"
)

// Tool servers start and stop while a session runs.
//
// Two of the three (code = poly-lsp-mcp, docs = raglit) are opt-in: they cost
// seconds of startup and a chunk of the tool budget, and a session that never
// touches them should not pay. That makes the tool set MUTABLE, which is the
// whole difficulty here — an agent.Session's Tools, Dispatch, System and
// Preparer are all derived from which servers are up, so every start/stop ends
// in applyTools recomputing the four together. Anything that sets one of them
// directly will be silently reverted by the next /rag or /lsp.
//
// Failure is not fatal, ever. A missing binary or a server that refuses to run
// is reported (ServerState.Err) and the session carries on without that
// family — losing an in-flight conversation because raglit is misconfigured
// would be a worse outcome than losing search.

// filterTools applies per-server deny-lists. If a server's Disable field
// is non-empty, the tools it names are dropped; all others pass through.
// Mirrors Claude's --disable-tools: forward-compatible, new tools pass
// through by default. An entry is a tool name or a glob ("tts_*", path.Match).
//
// The deny-list is resolved per tool across the scopes (Server.toolState).
func filterTools(tools []mcpmgr.MCPTool, specs []mcpserver.Server) []mcpmgr.MCPTool {
	by := make(map[string]mcpserver.Server, len(specs))
	for _, s := range specs {
		by[s.ID] = s
	}
	out := make([]mcpmgr.MCPTool, 0, len(tools))
	for _, t := range tools {
		if on, _, _ := by[t.ServerID].ToolState(t.Name); on {
			out = append(out, t)
		}
	}
	return out
}

// ServerState is one tool server's state, for a UI.
type ServerState struct {
	ID      string `json:"id"`
	Running bool   `json:"running"`
	// Auto reports whether this server starts on its own next session.
	Auto  bool   `json:"auto"`
	Tools int    `json:"tools"`
	Err   string `json:"err,omitempty"` // why the last start attempt failed
	// Missing: Err is a MissingError — the command is not installed, a setup
	// step rather than a failure (mcpserver/tools.go).
	Missing bool `json:"missing,omitempty"`
	// Starting is a start in flight: launched, not yet answering with its
	// tools (Running may already be true: the handshake is done, discovery
	// is not). StartingSeconds is how long it has been at it.
	Starting        bool    `json:"starting,omitempty"`
	StartingSeconds float64 `json:"startingSeconds,omitempty"`
	StartSeconds    float64 `json:"startSeconds,omitempty"` // how long the last start took, in seconds
	// Log is the newest of its activity log (serverlog.go), oldest first.
	Log []ServerLogLine `json:"log,omitempty"`
	// Via is an added server's placement: ViaDirect or ViaShell; "" for a
	// built-in, which has no choice.
	Via string `json:"via,omitempty"`
	// For a shell-placed server: Hosted is true when the running shell
	// connected it (Tools is then its tool count, Err why it did not), and
	// Namespace is what the model calls it by.
	Hosted    bool   `json:"hosted,omitempty"`
	Namespace string `json:"namespace,omitempty"`
	// Cost is what the enabled tools' schemas cost in every request (see
	// toolTokens); Hidden is how many discovered tools Disable hides.
	Cost   int `json:"cost,omitempty"`
	Hidden int `json:"hidden,omitempty"`
	// For a hosted server, in tokens at the session's measured ratio:
	// Standalone is what its schemas would cost in every request were it not
	// scripted (what scripting saves), Help what help("<ns>") costs once,
	// when the model asks. 0 when the shell does not say (before mcpshell
	// v0.5.1).
	Standalone int `json:"standalone,omitempty"`
	Help       int `json:"help,omitempty"`
	// Global, Project and Session are the on/off switch at each scope
	// ("on", "off", "" unset; Global is never unset); From is the scope that
	// decided Auto. ViaGlobal, ViaProject and ViaSession are the placement at
	// each scope ("direct", "shell", ""), ViaFrom the scope that decided Via.
	// Proto is how dun reaches it: "stdio" (a command) or the URL's scheme.
	Proto      string `json:"proto,omitempty"`
	Global     string `json:"global,omitempty"`
	Project    string `json:"project,omitempty"`
	Session    string `json:"session,omitempty"`
	From       string `json:"from,omitempty"`
	ViaGlobal  string `json:"viaGlobal,omitempty"`
	ViaProject string `json:"viaProject,omitempty"`
	ViaSession string `json:"viaSession,omitempty"`
	ViaFrom    string `json:"viaFrom,omitempty"`
	// Lean: a lean session, whose servers are reached through mcpx; the
	// legacy mode (Via) does not apply.
	Lean bool `json:"lean,omitempty"`
	// LeanMode is a lean session's mode, mcpserver.LeanScripted or
	// LeanDirect, read from the Via switches (ViaFrom "default": unset,
	// scripted); "" in a legacy session.
	LeanMode string `json:"leanMode,omitempty"`
	// Instance is the resolved instance (InstanceShared, InstanceSession,
	// InstanceAgent; a built-in's fixed one), InstanceGlobal, InstanceProject
	// and InstanceSession the switch at each scope ("" unset), InstanceFrom
	// the scope that decided ("" for a built-in: it is fixed).
	Instance        string `json:"instance,omitempty"`
	InstanceGlobal  string `json:"instanceGlobal,omitempty"`
	InstanceProject string `json:"instanceProject,omitempty"`
	InstanceSession string `json:"instanceSession,omitempty"`
	InstanceFrom    string `json:"instanceFrom,omitempty"`
	// Auth is a remote server's credentials: its OAuth login state, "static
	// bearer", "static header" or "none"; "" for a local server.
	Auth string `json:"auth,omitempty"`
	// Ingest is the last workspace ingest's summary, on the server it went
	// to (a workspace.open extension): what was indexed and what was skipped
	// (IngestPlan.Summary). "" for every other server.
	Ingest string `json:"ingest,omitempty"`
	// Slash is the extension's slash command ("raglit"), "" for a server
	// that is not an extension or has none.
	Slash string `json:"slash,omitempty"`
	// Index is the index a server builds after its handshake
	// (indexstate.go): IndexBuilding, IndexReady, IndexFailed, or "" for a
	// server that builds none or says nothing of it (an older poly-lsp-mcp).
	// IndexSeconds is how long it has been building, or how long the build
	// took; IndexErr why it failed; IndexFiles the files it counted.
	// Exclude is the directories left out of it, for this project.
	Index        string  `json:"index,omitempty"`
	IndexSeconds float64 `json:"indexSeconds,omitempty"`
	IndexErr     string  `json:"indexErr,omitempty"`
	IndexFiles   int     `json:"indexFiles,omitempty"`
	// IndexLeftOut is what the index did not look into, and why.
	IndexLeftOut []IndexLeftOut `json:"indexLeftOut,omitempty"`
	// IndexLeftOutBy is each reason's true count and hint.
	IndexLeftOutBy []IndexLeftOutBy `json:"indexLeftOutBy,omitempty"`
	// IndexAnyway: this project indexes a root that is not a project
	// (ServerSpec.IndexAnyway).
	IndexAnyway bool     `json:"indexAnyway,omitempty"`
	Exclude     []string `json:"exclude,omitempty"`
	IndexBudget string   `json:"indexBudget,omitempty"` // the project's --index-budget, "" the default
	// Setup is the install-hint report the server sent (setupstate.go),
	// nil from one that sends none.
	Setup *SetupReport `json:"setup,omitempty"`
	// What the server is: Description is dun's own line for it (a built-in's
	// or an extension's manifest); Title, Version and Instructions are what
	// the server said about itself in the handshake (serverInfo, and its
	// instructions on what it is for), while it runs.
	Description  string `json:"description,omitempty"`
	Title        string `json:"title,omitempty"`
	Version      string `json:"version,omitempty"`
	Instructions string `json:"instructions,omitempty"`
}

// shellDescription is the shell's line: it is a built-in with no manifest.
const shellDescription = "sandboxed scripting (mcpshell): one eval tool for calculations, data, files and SQL, and the host for scripted servers"

// Servers reports every configured server and whether it is up, in config
// order. Servers a config file disabled outright are not listed — they are not
// something a session can turn on.
//
// The auth column can take a dund round trip (an OAuth server's status), so
// it is filled after srvMu is released, for all servers at once, and kept for
// authTTL: a bare /mcp asks for the list several times in a row.
func (h *Harness) Servers() []ServerState {
	h.srvMu.Lock()
	out, specs := h.serversLocked()
	h.srvMu.Unlock()
	h.fillAuth(out, specs)
	return out
}

// serversLocked is Servers' snapshot, Auth not yet set; srvMu is held.
func (h *Harness) serversLocked() ([]ServerState, []mcpserver.Server) {
	counts, cost, hidden := map[string]int{}, map[string]int{}, map[string]int{}
	by := map[string]mcpserver.Server{}
	for _, s := range h.specs {
		by[s.ID] = s
	}
	for _, t := range h.mgr.GetTools() {
		if on, _, _ := by[t.ServerID].ToolState(t.Name); !on {
			hidden[t.ServerID]++
			continue
		}
		counts[t.ServerID]++
		cost[t.ServerID] += h.toolTokens(t)
	}
	shellUp := h.mgr.ServerStarted(mcpserver.ServerShell)
	out := make([]ServerState, 0, len(h.specs))
	for _, s := range h.specs {
		st := ServerState{
			ID:           s.ID,
			Running:      h.mgr.ServerStarted(s.ID),
			Auto:         s.Autostart,
			Tools:        counts[s.ID],
			Err:          h.lastErr[s.ID],
			Missing:      h.missing[s.ID],
			StartSeconds: h.lastStart[s.ID].Seconds(),
			Cost:         cost[s.ID],
			Hidden:       hidden[s.ID],
			Proto:        serverProto(s),
			Global:       mcpserver.OnOffWord(s.Scopes.GlobalOn(s.Via)),
			Project:      tri(s.Scopes.Project),
			Session:      tri(s.Scopes.Session),
			From:         s.Scopes.OnFrom,
			ViaGlobal:    s.Scopes.ViaGlobal,
			ViaProject:   s.Scopes.ViaProject,
			ViaSession:   s.Scopes.ViaSession,
			ViaFrom:      s.Scopes.ViaFrom,
			Lean:         true,
			LeanMode:     s.LeanMode,

			Instance:        s.Instance,
			InstanceGlobal:  s.Scopes.InstanceGlobal,
			InstanceProject: s.Scopes.InstanceProject,
			InstanceSession: s.Scopes.InstanceSession,
			InstanceFrom:    s.Scopes.InstanceFrom,
		}
		st.Description = h.describe(s.ID)
		st.Log = h.serverLogTail(s.ID, serverLogShown)
		if info, ok := h.mgr.ServerInfo(s.ID); ok && st.Running {
			st.Title, st.Version, st.Instructions = info.Title, info.Version, strings.TrimSpace(info.Instructions)
		}
		if m, ok := h.starting[s.ID]; ok {
			st.Starting, st.StartingSeconds = true, time.Since(m.since).Seconds()
		}
		if s.ID == h.ingestID {
			st.Ingest = h.ingestNote
		}
		if e, ok := h.extension(s.ID); ok {
			st.Slash = e.SlashName()
		}
		if st.Running {
			h.indexOf(s.ID, &st)
			st.Setup = h.setup[s.ID]
		}
		st.Exclude, st.IndexBudget, st.IndexAnyway = s.Exclude, s.IndexBudget, s.IndexAnyway
		switch {
		case s.Via == mcpserver.ViaShell:
			st.Via, st.Namespace, st.Err, st.Tools = mcpserver.ViaShell, ShellNamespace(s.ID), "", 0
			if hs, ok := h.hosted[s.ID]; ok && shellUp {
				st.Hosted, st.Tools, st.Err = hs.Connected, hs.Tools, hs.Err
				st.Standalone, st.Help = h.bytesToTokens(hs.SchemaBytes), h.bytesToTokens(hs.HelpBytes)
			}
		case !mcpserver.IsBuiltin(s.ID):
			st.Via = mcpserver.ViaDirect
		}
		out = append(out, st)
	}
	return out, append([]mcpserver.Server(nil), h.specs...)
}

// serverProto is "stdio" for a command, else the URL's scheme.
func serverProto(s mcpserver.Server) string {
	if s.URL == "" {
		return "stdio"
	}
	if scheme, _, ok := strings.Cut(s.URL, "://"); ok {
		return strings.ToLower(scheme)
	}
	return "http"
}

// tri is a switch as shown: "on", "off", or "" unset.
func tri(b *bool) string {
	if b == nil {
		return ""
	}
	return mcpserver.OnOffWord(*b)
}

// StartServer spawns a configured server by id and rebuilds the tool set.
// Starting one that is already running is a no-op, not a restart: a restart
// would drop whatever state the server has built up (raglit's index, the LSP's
// analysis) for a command the user meant as "make sure this is on".
func (h *Harness) StartServer(ctx context.Context, id string) error {
	h.srvMu.Lock()
	spec, ok := h.spec(id)
	h.srvMu.Unlock()
	if !ok {
		return fmt.Errorf("dun: no server %q (have %s)", id, strings.Join(mcpserver.IDs(h.specs), ", "))
	}
	if h.mgr.ServerStarted(id) || h.isStarting(id) {
		return nil
	}
	return h.startServer(ctx, spec)
}

// waitGrace waits for wg, or for d, whichever is first. The goroutines it
// stops waiting for keep running.
func waitGrace(wg *sync.WaitGroup, d time.Duration) {
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(d):
	}
}

// cancelStart stops a start of id in flight, saying why; false when none is.
func (h *Harness) cancelStart(id string, why error) bool {
	h.srvMu.Lock()
	e, ok := h.startStop[id]
	h.srvMu.Unlock()
	if ok {
		e.stop(why)
	}
	return ok
}

// isStartOwner reports whether gen still owns id's marker: the start that
// set it has not been replaced by a restart.
func (h *Harness) isStartOwner(id string, gen uint64) bool {
	h.srvMu.Lock()
	defer h.srvMu.Unlock()
	m, ok := h.starting[id]
	return ok && m.gen == gen
}

// errSwitchedOff is why a start stops when its server is switched off.
var errSwitchedOff = errors.New("switched off while it started")

// errRestarted is why a start stops when its server is restarted while it
// runs: the in-flight start is cancelled and a fresh one takes its place, so
// the old one is not a failure to report.
var errRestarted = errors.New("restarted while it started")

// startMark is a start in flight: when it began, and the token that owns it.
// A token is the start's generation: a start that is cancelled and replaced
// (a restart while it runs) is stale, and its late delete of the marker must
// not clear the marker the new start set.
type startMark struct {
	since time.Time
	gen   uint64
}

// startStopEntry is the cancel of a start in flight, owned by the token that
// set it.
type startStopEntry struct {
	gen  uint64
	stop context.CancelCauseFunc
}

// markStarting records that a start of id is in flight, from now unless one
// already was. It returns the token that owns the marker it set, for the
// start to match at the end.
func (h *Harness) markStarting(id string) uint64 {
	h.srvMu.Lock()
	if h.starting == nil {
		h.starting = map[string]startMark{}
	}
	if _, ok := h.starting[id]; !ok {
		h.starting[id] = startMark{since: time.Now(), gen: h.startGen.Add(1)}
	}
	gen := h.starting[id].gen
	h.srvMu.Unlock()
	return gen
}

// markStartingFresh records a start of id in flight with a NEW token,
// replacing any marker already set. Used by a restart of a server whose
// start is in flight: the cancelled start's token may still be set (its
// unwind is async), and the fresh start must own a token the old start's
// late delete cannot match.
func (h *Harness) markStartingFresh(id string) uint64 {
	h.srvMu.Lock()
	if h.starting == nil {
		h.starting = map[string]startMark{}
	}
	h.starting[id] = startMark{since: time.Now(), gen: h.startGen.Add(1)}
	gen := h.starting[id].gen
	h.srvMu.Unlock()
	return gen
}

// unmarkStarting clears id's marker, only if the start that set it (gen)
// still owns it. A cancelled start's gen is stale: its marker was replaced
// by the start that restarted the server.
func (h *Harness) unmarkStarting(id string, gen uint64) {
	h.srvMu.Lock()
	if m, ok := h.starting[id]; ok && m.gen == gen {
		delete(h.starting, id)
	}
	h.srvMu.Unlock()
}

// WaitServers waits until no server start is in flight, or ctx ends. For a
// one-shot run, whose single task should have every tool it was started
// with; an interactive session never waits.
func (h *Harness) WaitServers(ctx context.Context) {
	for {
		h.srvMu.Lock()
		n := len(h.starting)
		h.srvMu.Unlock()
		if n == 0 {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// isStarting reports whether a start of id is in flight.
func (h *Harness) isStarting(id string) bool {
	h.srvMu.Lock()
	defer h.srvMu.Unlock()
	_, ok := h.starting[id]
	return ok
}

// StopServer shuts a server down and rebuilds the tool set without it.
func (h *Harness) StopServer(id string) error {
	h.srvMu.Lock()
	_, ok := h.spec(id)
	h.srvMu.Unlock()
	if !ok {
		return fmt.Errorf("dun: no server %q", id)
	}
	if !h.mgr.ServerStarted(id) {
		return nil
	}
	h.mgr.StopServer(id)
	h.noteServer(id, "stopped")
	h.markIndexBuilding(id, false)
	h.applyTools()
	return nil
}

// spec finds a configured server by id. Caller holds srvMu.
func (h *Harness) spec(id string) (mcpserver.Server, bool) {
	for _, s := range h.specs {
		if s.ID == id {
			return s, true
		}
	}
	return mcpserver.Server{}, false
}

// startServer spawns one server, waits for its tools, and rebuilds the tool
// set. The error it returns is also recorded, so a UI can show why a family is
// missing long after the attempt.
func (h *Harness) startServer(ctx context.Context, s mcpserver.Server) error {
	if s.Via == mcpserver.ViaShell {
		return fmt.Errorf("%s is scripted — the model calls it through eval as %s; /mcp mode %s standalone to run it on its own",
			s.ID, ShellNamespace(s.ID), s.ID)
	}
	t0 := time.Now()
	h.churn.starts.Add(1)
	mgr := h.mgrFor(s.ID) // a child's own instance is in its own manager
	gen := h.markStarting(s.ID)
	// A start can be stopped (cancelStart): switched off while it starts,
	// it does not hold anything up for the rest of its timeout.
	parent := ctx
	ctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	h.srvMu.Lock()
	if h.startStop == nil {
		h.startStop = map[string]startStopEntry{}
	}
	h.startStop[s.ID] = startStopEntry{gen: gen, stop: stop}
	h.srvMu.Unlock()
	timeout := time.Duration(s.Timeout) * time.Second
	if timeout <= 0 {
		timeout = 90 * time.Second
	}
	// The activity log (serverlog.go): each step as it happens, its stderr
	// as it comes, and "still …" while a step takes its time.
	phase := &startPhase{}
	phase.set("starting")
	done := make(chan struct{})
	defer close(done)
	go h.watchStart(s.ID, phase, timeout, done)
	ext, isExt := h.extension(s.ID)
	// A local command is resolved by mcpserver/tools.go before anything runs
	// it (raglitAuth runs raglit): dun's own tools are its pinned copies
	// under DUN_HOME, and a release build fetches a missing one here, saying
	// so in the log and as a quiet line; any other command is looked for on
	// PATH, then beside dun. One that is not installed is not started at all.
	command, cmdErr := s.Command, error(nil)
	if s.URL == "" && command != "" {
		command, cmdErr = mcpserver.EnsureCommand(ctx, command, func(line string) {
			h.noteServer(s.ID, "%s", line)
			if cb := h.cfg.OnServerSetup; cb != nil {
				cb(s.ID, line)
			}
		})
	}
	// A raglit with keys starts with the session's key, or not at all
	// (raglitauth.go).
	var ragEnv []string
	authErr := cmdErr
	if cmdErr == nil {
		ragEnv, authErr = h.raglitAuth(ctx, s)
	}
	// raglit answers nothing until the workspace is in its index, so ingest
	// belongs to STARTING the server (hook workspace.open), not to starting
	// dun: a session that never turns rag on never pays for it.
	//
	// The guard used to be `RaglitHome != ""`, which silently became "never"
	// the moment the per-session temp home was removed — the ingest was still
	// called, from a branch that could no longer be taken.
	//
	// With the code and docs search through dund (codesearch.go), the
	// workspace is dund's to index, and raglit keeps its own corpora only.
	if indexed, _ := h.WorkspaceIndexed(); isExt && ext.Subscribes(mcpserver.HookWorkspaceOpen) && indexed && authErr == nil && h.codeLink() == nil {
		dir := h.cfg.ConfigDir
		if dir == "" {
			dir = h.cfg.Workspace
		}
		note := ingestWorkspace(h.indexSink(ext), h.cfg.Workspace, mcpserver.LoadRag(dir))
		h.srvMu.Lock()
		h.ingestNote, h.ingestID = note, s.ID
		h.srvMu.Unlock()
	}
	env := append(slices.Clone(s.Env), ragEnv...) // appended to below; never the spec's own slice
	args := s.Args
	roots := false             // the shell asks dun for its file roots (shellroots.go)
	var hostFns []hostFunction // the functions eval calls as Host.<name> (hostfuncs.go)
	if s.ID == mcpserver.ServerShell {
		h.shareHosted(ctx, s.ID, phase) // before the login: a shared one is dund's to log in
		h.loginHosted(ctx, s.ID, phase)
		args = h.shellArgs(s) // + --mcp <file> when servers are placed in it
		env = h.shellEnv(s, env)
		if cmdErr == nil {
			args, roots = withClientRoots(s, command, args)
			args, hostFns = withHostFunctions(s, command, args, h.hostFunctions(), h.cfg.ShellCommands)
		}
		h.restartOwner(s.ID).setShellRoots(roots)
		h.restartOwner(s.ID).setShellHost(hostFns)
	}
	err := authErr // a missing command, or a raglit login that failed
	switch {
	case err != nil:
		h.noteServer(s.ID, "%s", oneLine(err.Error(), 400))
	case s.URL != "":
		h.noteServer(s.ID, "connecting to %s (timeout %s)", logURL(s.URL), secs(timeout))
	}
	// A poly-lsp-mcp that builds its index after the handshake is
	// "indexing" from its spawn until it says how the build went, and takes
	// the project's excludes. An older one would refuse --exclude: it gets
	// none, and no index state.
	indexes, sup := false, IndexSupport{}
	if s.URL == "" && err == nil {
		indexes, sup = h.speaksIndex(s, command)
	}
	// dun's root guard (rootguard.go): a root of many repositories or too
	// many files is not indexed whole.
	excludes := s.Exclude
	if s.URL == "" && err == nil && asksIndex(s) {
		args, excludes = h.guardCodeRoot(s, args, excludes)
	}
	if indexes {
		args = append(slices.Clone(args), excludeArgs(excludes)...)
		// The project's startup budget, to a build that has one.
		if sup.Budget && s.IndexBudget != "" {
			args = append(args, "--index-budget", s.IndexBudget)
		}
		// The project's yes to indexing a root that is not a project, to a
		// build that knows the flag; an older one would refuse it.
		if sup.Anyway && s.IndexAnyway {
			args = append(args, "--index-anyway")
		}
	}
	// The /lsp language switches, to a build that takes them (lspkind.go).
	if sup.LSP && s.ID == mcpserver.ServerCode {
		args = append(slices.Clone(args), h.codeLSPArgs()...)
	}
	// One shared poly-lsp daemon for every session (USER 2026-10-24): one
	// index and one child-LSP fleet per root instead of one per session
	// (two sessions on this repo held 1.1 GB each). The process dun runs is
	// then a proxy: it stops with the engine, and the daemon releases the
	// root's LSPs and index after its last client (its --root-lsp-grace,
	// --idle-roots-mb, --idle-exit). The options above travel with the
	// proxy's open; different ones rebuild the root. A daemon before
	// AnyRoot serves roots under its --allow alone (default $HOME) and
	// answers any other with 403: such a build gets --daemon only for a
	// workspace under $HOME.
	if sup.Daemon && (sup.AnyRoot || underHome(h.cfg.Workspace)) && !slices.Contains(args, "--daemon") {
		args = append(slices.Clone(args), "--daemon")
	}
	// Safe child-LSP limits, to a build that takes them (lspSafeArgs).
	if safe := lspSafeArgs(s, sup); len(safe) > 0 {
		args = append(slices.Clone(args), safe...)
	}
	h.markIndexBuilding(s.ID, indexes)
	if s.URL == "" && err == nil {
		h.noteServer(s.ID, "running %s (timeout %s)", commandLine(command, args), secs(timeout))
	}
	mcfg := mcpmgr.MCPConfig{
		ID: s.ID, Name: s.ID, Command: command, Args: args,
		Env: env, Timeout: int(timeout / time.Second),
		URL: s.URL, Headers: s.Headers,
		OnStderr: func(line string) { h.addServerLines(s.ID, []string{line}, true) },
	}
	if caps := shellCapabilities(roots, hostFns); caps != nil {
		mcfg.ClientCapabilities = caps
	}
	// A shared server is one connection in dund for every session
	// (servers_share.go): the engine connects to dund's endpoint for it,
	// and dund logs in.
	shared := err == nil && h.shareable(s)
	if shared {
		phase.set("asking dund for the shared connection")
		err = h.shareStart(ctx, s, &mcfg, timeout)
	} else {
		h.unshare(s.ID, false)
	}
	// An OAuth server logs in BEFORE it connects: a login takes as long as
	// the person does, and must not run inside the handshake's timeout.
	if oc := h.oauthFor(s); err == nil && oc != nil && !shared {
		phase.set("logging in (OAuth)")
		h.noteServer(s.ID, "OAuth: checking the login")
		err = oc.Ensure(ctx)
		mcfg.Authorization, mcfg.OnUnauthorized = oc.Authorization, oc.OnUnauthorized
	}
	// A TokenCmd server runs its command to get a bearer token: on connect,
	// and again after a 401, when the token is stale. The command's stdout
	// is the token; a fresh run gives a fresh value.
	if s.TokenCmd != "" && err == nil && !shared {
		phase.set("running the token command")
		h.noteServer(s.ID, "token_cmd: running")
		var (
			mu    sync.Mutex
			token string
		)
		runTokenCmd := func(ctx context.Context) (string, error) {
			cmd := exec.CommandContext(ctx, "sh", "-c", s.TokenCmd)
			out, err := cmd.Output()
			if err != nil {
				return "", fmt.Errorf("token command: %w", err)
			}
			return strings.TrimSpace(string(out)), nil
		}
		tok, err2 := runTokenCmd(ctx)
		if err2 != nil {
			err = err2
		} else {
			token = tok
			mcfg.Authorization = func(ctx context.Context) (string, error) {
				mu.Lock()
				defer mu.Unlock()
				return "Bearer " + token, nil
			}
			mcfg.OnUnauthorized = func(ctx context.Context, wwwAuthenticate string) error {
				fresh, err := runTokenCmd(ctx)
				if err != nil {
					return err
				}
				mu.Lock()
				token = fresh
				mu.Unlock()
				h.noteServer(s.ID, "token_cmd: refreshed after a 401")
				return nil
			}
		}
	}
	if err == nil {
		phase.set("waiting for the handshake")
		th := time.Now()
		mcfg.Authorization = mcpserver.RecordAuth(s.ID, mcfg.Authorization)
		err = mgr.StartServer(ctx, mcfg)
		if err != nil && shared {
			h.unshare(s.ID, true)
		} else if err != nil {
			err = explainStartErr(ctx, s, err)
		} else {
			who := ""
			if info, ok := mgr.ServerInfo(s.ID); ok && (info.Name != "" || info.Version != "") {
				who = " · " + strings.TrimSpace(info.Name+" "+info.Version)
			}
			h.noteServer(s.ID, "handshake done · %s%s", secs(time.Since(th)), who)
		}
	}
	if err == nil {
		phase.set("waiting for its tools")
		err = waitServerTools(ctx, mgr, s.ID, timeout)
		if err != nil && h.isStartOwner(s.ID, gen) {
			mgr.StopServer(s.ID) // half-started is worse than not started
		}
		// Not the owner: a restart replaced this start, and its process is
		// the new one's to keep — this start's failure is the cancel.
	}
	// Skills and prompts are read once, at start, so the tool rebuild below
	// can list them. Only for an added server: the built-ins serve neither.
	if err == nil && !mcpserver.IsBuiltin(s.ID) && h.parent == nil { // a child's catalog is its parent's
		h.discoverCatalog(ctx, s.ID)
	}
	if err == nil && s.ID == mcpserver.ServerShell {
		h.readHosted()
	}
	if why := context.Cause(ctx); err != nil && parent.Err() == nil && why != nil && why != context.Canceled {
		err = fmt.Errorf("start stopped: %w", why)
	}
	h.srvMu.Lock()
	if e, ok := h.startStop[s.ID]; ok && e.gen == gen {
		delete(h.startStop, s.ID)
	}
	if h.missing == nil {
		h.missing = map[string]bool{}
	}
	var miss *mcpserver.MissingError
	h.missing[s.ID] = errors.As(err, &miss)
	if err != nil {
		h.lastErr[s.ID] = err.Error()
	} else {
		delete(h.lastErr, s.ID)
		h.lastStart[s.ID] = time.Since(t0)
	}
	h.srvMu.Unlock()
	h.noteStartDone(ctx, s.ID, t0, err)
	// The tools join before the start stops counting as in flight: WaitServers
	// returns once nothing is starting, and its caller wants the tools in.
	h.applyTools()
	h.unmarkStarting(s.ID, gen)
	return err
}

// waitServerTools blocks until the named server has reported at least one tool,
// its discovery has failed, or timeout. Discovery is async — StartServer
// returning nil only means the handshake worked.
func waitServerTools(ctx context.Context, mgr *mcpmgr.Manager, id string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		if err := mgr.ServerReadyErr(id); err != nil {
			return err
		}
		// A server that serves only resources or prompts has no tools to wait
		// for: discovery finishing is the whole signal.
		if mgr.ServerReady(id) {
			return nil
		}
		for _, t := range mgr.GetTools() {
			if t.ServerID == id {
				return nil
			}
		}
		if time.Now().After(deadline) {
			msg := fmt.Sprintf("dun: %s: no tools discovered after %s", id, timeout)
			if tail := mgr.ServerStderr(id); tail != "" {
				msg += " — server stderr:\n" + tail
			}
			return fmt.Errorf("%s", msg)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
}

// applyTools rebuilds the Session's tool set, deferring to the end of the
// current turn if one is running. Safe from any goroutine: server commands
// arrive on the --engine reader while a turn may be mid-flight, and rewriting
// Session.Tools under a running turn is a data race.
func (h *Harness) applyTools() {
	h.applyPending.Store(true)
	// Again while one is pending: a rebuild asked for while another rebuild
	// held the lock is this caller's to run, not the next turn's — a server
	// that comes up while the session is idle joins now.
	for h.applyPending.Load() {
		if !h.turnMu.TryLock() {
			return // a turn, or another rebuild, holds it; it applies on the way out
		}
		if h.applyPending.Swap(false) {
			h.rebuildTools()
		}
		h.turnMu.Unlock()
	}
}

// rebuildTools recomputes everything derived from the running servers: the tool
// definitions the model sees, the dispatcher that routes calls, the system
// prompt's tool-family list, and the proactive-docs preparer. Callers hold
// turnMu (or are in Start, before any turn can run).
func (h *Harness) rebuildTools() {
	if h.Session == nil {
		return // autostart runs before the Session exists; Start applies it after
	}
	if h.cfg.NoTools {
		h.useNoTools()
		return
	}
	h.rebuildLean() // bash, read, write (leantools.go)
}

// toolSetDelta describes what appeared and disappeared, grouped by server, or
// "" when nothing changed.
//
// Names, not schemas: the schemas themselves ride every request in the tools
// block, so repeating them here would pay for the same bytes twice. What the
// model cannot see there is that the set CHANGED — it reasoned two turns ago
// about not having search, and will keep acting on that until told otherwise.
//
// moved maps a server now hosted in the shell to its namespace: its tools
// leaving the list is a move, not "turned off".
func toolSetDelta(before, after []mcpmgr.MCPTool, moved map[string]string) string {
	was := toolsByServer(before)
	now := toolsByServer(after)
	var lines []string
	for _, id := range serverOrder(was, now) {
		added := missing(now[id], was[id])
		removed := missing(was[id], now[id])
		ns, isMoved := moved[id]
		switch {
		case isMoved && len(now[id]) == 0 && len(removed) > 0:
			lines = append(lines, fmt.Sprintf("%s moved into the shell — call it through eval as %s.<tool>(…); help(%q) lists its commands; no longer callable directly: %s",
				id, ns, ns, strings.Join(removed, ", ")))
		case len(was[id]) == 0 && len(added) > 0:
			lines = append(lines, fmt.Sprintf("%s is now available: %s", id, strings.Join(added, ", ")))
		case len(now[id]) == 0 && len(removed) > 0:
			lines = append(lines, fmt.Sprintf("%s was turned off; no longer callable: %s", id, strings.Join(removed, ", ")))
		default:
			if len(added) > 0 {
				lines = append(lines, fmt.Sprintf("%s gained: %s", id, strings.Join(added, ", ")))
			}
			if len(removed) > 0 {
				lines = append(lines, fmt.Sprintf("%s lost: %s", id, strings.Join(removed, ", ")))
			}
		}
	}
	if len(lines) == 0 {
		return ""
	}
	return "your tools changed — " + strings.Join(lines, "; ") +
		". Use what is there now; do not call what is gone."
}

func toolsByServer(tools []mcpmgr.MCPTool) map[string][]string {
	out := map[string][]string{}
	for _, t := range tools {
		out[t.ServerID] = append(out[t.ServerID], modelToolName(t)) // the name the model calls
	}
	for id := range out {
		sort.Strings(out[id])
	}
	return out
}

// serverOrder is every server mentioned by either side, deterministically.
func serverOrder(a, b map[string][]string) []string {
	seen := map[string]bool{}
	var ids []string
	for _, m := range []map[string][]string{a, b} {
		for id := range m {
			if !seen[id] {
				seen[id] = true
				ids = append(ids, id)
			}
		}
	}
	sort.Strings(ids)
	return ids
}

// missing returns the entries of want that have are absent from have.
func missing(want, have []string) []string {
	in := make(map[string]bool, len(have))
	for _, s := range have {
		in[s] = true
	}
	var out []string
	for _, s := range want {
		if !in[s] {
			out = append(out, s)
		}
	}
	return out
}

// ingestWorkspace lexically indexes the workspace through sink (best-effort)
// and returns the summary the user sees (IngestPlan.Summary), "" when nothing
// was ingested. The index is raglitIndex(workspace), in the store the serve
// args name (raglit's --project) — the same as the serve command's, or the
// agent searches an index nothing was ingested into. A nil sink (a server
// that is not raglit, with no index tools) is left alone.
func ingestWorkspace(sink *mcpDocsSink, workspace string, cfg *mcpserver.RagConfig) string {
	if sink == nil {
		return ""
	}
	// The root guard (rootguard.go), as for dund's code index.
	if scan := scanRootCached(workspace); scan.TooBig() {
		note := fmt.Sprintf("workspace ingest: %s holds %s: not ingested (dun's root guard)", workspace, scanSummary(scan))
		log.Printf("dun: %s", note)
		return note
	}
	plan := planIngest(workspace, cfg)
	if len(plan.Files) == 0 {
		return ""
	}
	summary := plan.Summary()
	log.Printf("dun: %s", summary)
	// The sink chunks, so a large repository cannot overflow argv. Each call
	// queues and the daemon drains them.
	if err := sink.ingest(mcpserver.RaglitIndex(workspace), plan.Files); err != nil {
		// Best-effort: proactive RAG simply has less to ping without it.
		// Worth logging, since "search finds nothing" is otherwise
		// unexplained.
		log.Printf("dun: workspace ingest failed: %v", err)
		return summary + " · ingest failed: " + err.Error()
	}
	return summary
}

// ingestBatch bounds one ingest's argv. Far under ARG_MAX anywhere dun runs; a
// repo bigger than this simply queues more than once.
const ingestBatch = 500

func chunkArgs(all []string, n int) [][]string {
	var out [][]string
	for len(all) > n {
		out, all = append(out, all[:n]), all[n:]
	}
	if len(all) > 0 {
		out = append(out, all)
	}
	return out
}

// ingestTargets lists what raglit should index under the default rules;
// planIngest (rag_ingest.go) has them.
//
// It used to hand over the workspace's top-level entries, which meant handing
// over build output. Measured in this repo: a 27 MB `dun` executable and a 25 MB
// `dun.test`, both gitignored, both sent to a pipeline that extracts, segments
// and embeds. Inside git the list is `git ls-files --cached --others
// --exclude-standard` (tracked files plus untracked ones .gitignore does not
// exclude); outside git, a walk that honors .gitignore. Both are then filtered
// by the junk, size and binary rules.
func ingestTargets(workspace string) []string {
	return planIngest(workspace, nil).Files
}

// AddServer saves spec to the user server list ($DUN_HOME/mcp.json, every
// workspace) with autostart on, and starts it — restarting it when one of
// that id is running. It returns the file written; a server that saved but
// did not start returns both the path and the error.
func (h *Harness) AddServer(ctx context.Context, spec mcpserver.Spec) (string, error) {
	return h.AddServerAt(ctx, spec, mcpserver.ScopeGlobal)
}

// PrepareAddSpec checks a server definition before it is saved and fills
// in what saving it implies: the mode and instance as stored, and an
// oauth block for a remote server that answers with an OAuth challenge
// (internal/oauth/oauthauto.go). `/mcp add` and `dun mcp add` both use it.
func PrepareAddSpec(ctx context.Context, spec mcpserver.Spec) (mcpserver.Spec, error) {
	if !mcpserver.IDPattern.MatchString(spec.ID) {
		return spec, fmt.Errorf("an id is lowercase letters, digits, - and _ (got %q)", spec.ID)
	}
	if mcpserver.IsBuiltin(spec.ID) {
		return spec, fmt.Errorf("%q is a built-in server; pick another id", spec.ID)
	}
	if (spec.URL == "") == (spec.Command == "") {
		return spec, fmt.Errorf("a server has a url or a command, not both")
	}
	// A value the spec names stays explicit ("direct", "shared"): empty
	// means unspecified, and keeps the stored entry's (PutUserServer).
	via, err := mcpserver.NormalizeVia(spec.Via)
	if err != nil {
		return spec, err
	}
	named := strings.TrimSpace(spec.Via) != ""
	if spec.Via = via; named && via == "" {
		spec.Via = mcpserver.ViaDirect
	}
	namedInstance := strings.TrimSpace(spec.Instance) != ""
	if spec.Instance, err = mcpserver.NormalizeInstance(spec.Instance); err != nil {
		return spec, err
	}
	if namedInstance && spec.Instance == "" {
		spec.Instance = mcpserver.InstanceShared
	}
	// Validate what will be stored: the spec with the old entry's switches
	// filled in.
	merged, err := mcpserver.KeepSwitches(spec)
	if err != nil {
		return spec, err
	}
	if mv, _ := mcpserver.NormalizeVia(merged.Via); merged.Instance == mcpserver.InstanceAgent && mv == mcpserver.ViaShell {
		return spec, fmt.Errorf("instance agent is for a standalone server: a scripted one runs in the session's shell, which a sub-agent shares")
	}
	// A remote server with no credentials that answers with an OAuth
	// challenge logs in with OAuth; dun picks the client (internal/oauth/oauthauto.go).
	if spec.OAuth == nil && wantsOAuth(ctx, spec) {
		spec.OAuth = &oauth.Spec{}
	}
	if err := mcpserver.CheckOAuth(spec, via); err != nil {
		return spec, err
	}
	return spec, nil
}

// AddServerAt is AddServer at scope: global (the user list), project
// (this workspace's machine state) or session (this session's sidecar, a
// server only it has).
func (h *Harness) AddServerAt(ctx context.Context, spec mcpserver.Spec, scope string) (string, error) {
	spec, err := PrepareAddSpec(ctx, spec)
	if err != nil {
		return "", err
	}
	var path string
	switch scope {
	case mcpserver.ScopeGlobal, mcpserver.ScopeProject:
		path, err = mcpserver.PutServerAt(h.configDir(), scope, spec)
	case mcpserver.ScopeSession:
		on := true
		def := spec
		def.Autostart = nil
		path, err = h.editSession(spec.ID, func(s *mcpserver.SessionServer) { s.Def, s.On = &def, &on })
		if err == nil && path == "" {
			path = "this session"
		}
	default:
		return "", fmt.Errorf("scope %q: want global, project or session", scope)
	}
	if err != nil {
		return "", err
	}
	// Same id replaces: bounce it (or the shell hosting it) for the new
	// definition. The other scopes' switches for it still apply.
	h.srvMu.Lock()
	old, had := h.spec(spec.ID)
	h.srvMu.Unlock()
	restart := map[string]bool{spec.ID: true}
	if had && old.Via == mcpserver.ViaShell {
		restart[mcpserver.ServerShell] = true
	}
	if err := h.reloadServers(ctx, true, restart); err != nil {
		return path, err
	}
	if s, err := h.knownServer(spec.ID); err == nil && s.Autostart && s.Via != mcpserver.ViaShell && !h.mgr.ServerStarted(s.ID) && !h.isStarting(s.ID) {
		return path, h.startServer(ctx, s)
	}
	return path, nil
}

// RemoveServerAt takes id away at scope: global is RemoveServer; project
// drops its entry in this workspace's state; session drops this session's
// entry (a server only it had, and its switches). It returns the files
// changed.
func (h *Harness) RemoveServerAt(ctx context.Context, id, scope string) ([]string, error) {
	var changed []string
	switch scope {
	case mcpserver.ScopeGlobal:
		return h.RemoveServer(id)
	case mcpserver.ScopeProject:
		var err error
		if changed, err = mcpserver.RemoveAt(h.configDir(), scope, id); err != nil {
			return changed, err
		}
	case mcpserver.ScopeSession:
		h.srvMu.Lock()
		_, in := h.sessSw[id]
		h.srvMu.Unlock()
		if !in {
			return nil, fmt.Errorf("this session has no entry for %q", id)
		}
		path, err := h.editSession(id, func(s *mcpserver.SessionServer) { *s = mcpserver.SessionServer{} })
		if err != nil {
			return nil, err
		}
		if path != "" {
			changed = append(changed, path)
		}
	default:
		return nil, fmt.Errorf("scope %q: want global, project or session", scope)
	}
	if err := h.reloadServers(ctx, true, nil); err != nil {
		return changed, err
	}
	if _, err := h.knownServer(id); err != nil && h.mgr.ServerStarted(id) {
		h.mgr.StopServer(id)
		h.applyTools()
	}
	return changed, nil
}

// RemoveServer stops a server /mcp add saved and deletes it from the user
// server list. A server some other file declares is not this command's to
// remove. Its entries in the current project's state and in this session's
// sidecar go too, and are returned; other projects' files are not read.
func (h *Harness) RemoveServer(id string) ([]string, error) {
	ok, err := mcpserver.RemoveUserServer(id)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fmt.Errorf("no server %q in %s — a server from dun.json is removed there", id, mcpserver.UserServersFile())
	}
	// Its stored login goes with it: a token for a server dun no longer
	// knows is a secret with no owner.
	_ = os.Remove(filepath.Join(oauth.Dir(), id+".json"))
	h.oauthMu.Lock()
	delete(h.oauth, id)
	h.oauthMu.Unlock()
	cleared, err := mcpserver.RemoveLocalServer(h.configDir(), id)
	if err != nil {
		return cleared, fmt.Errorf("removed, but its project entry stays: %w", err)
	}
	h.srvMu.Lock()
	_, inSession := h.sessSw[id]
	h.srvMu.Unlock()
	if inSession {
		path, err := h.editSession(id, func(s *mcpserver.SessionServer) { *s = mcpserver.SessionServer{} })
		if err != nil {
			return cleared, fmt.Errorf("removed, but its session entry stays: %w", err)
		}
		if path != "" {
			cleared = append(cleared, path)
		}
	}
	if err := h.reloadServers(context.Background(), true, nil); err != nil {
		return cleared, fmt.Errorf("removed, but %w", err)
	}
	if h.mgr.ServerStarted(id) { // a project file still defines it; removed is removed
		h.mgr.StopServer(id)
		h.applyTools()
	}
	return cleared, nil
}

// underHome reports whether dir is inside the home directory, symlinks
// resolved on both sides: where poly-lsp's daemon serves roots by default.
func underHome(dir string) bool {
	home, err := os.UserHomeDir()
	if err != nil || home == "" || dir == "" {
		return false
	}
	real := func(p string) string {
		if r, err := filepath.EvalSymlinks(p); err == nil {
			return r
		}
		return filepath.Clean(p)
	}
	rel, err := filepath.Rel(real(home), real(dir))
	return err == nil && rel != ".." && !strings.HasPrefix(rel, "../")
}

// describe is dun's own line for a server: the shell's, or its extension
// manifest's description; "" for a server added with /mcp add (what it says
// about itself in the handshake is its description then).
func (h *Harness) describe(id string) string {
	if id == mcpserver.ServerShell {
		return shellDescription
	}
	for _, e := range h.exts {
		if e.ID == id {
			return e.Description
		}
	}
	return ""
}

// noToolsSystem is the system prompt of a --no-tools session.
const noToolsSystem = "You are dun (" + Icon + "), in a plain chat: this session has no tools. You cannot run commands, read or " +
	"change files, or search; answer from what you know and from what the user tells or pastes."

// useNoTools is rebuildTools for --no-tools: nothing is offered to the model
// (no built-ins, no servers, no agent, no recap) and a call that arrives
// anyway is refused. Callers hold turnMu, as for rebuildTools.
func (h *Harness) useNoTools() {
	h.toolsInit = true
	h.Tools = nil
	sys := h.cfg.System
	if sys == "" {
		sys = noToolsSystem + h.identityLine()
		if !h.cfg.NonInteractive {
			sys += replyFormatSystem
			sys += h.formatPromptSystem()
		}
		sys += h.cfg.SystemNote
	}
	h.Session.Tools = nil
	h.Session.Dispatch = func(_ context.Context, tc llm.ToolCall) (llm.ToolResult, error) {
		return llm.TextResult(""), fmt.Errorf("no tool %q: this session has no tools", tc.Function.Name)
	}
	h.Session.System = sys
	names := []string{}
	h.toolNames.Store(&names)
	h.docsPrep = nil
	h.Session.Preparer = h.withBudgetNotice(nil)
	h.setSystemBreakdown(measureSystem(context.Background(), nil, sys, "", "", nil, nil))
}
