package proto

import (
	"encoding/json"
	"sort"
	"time"

	"github.com/iodesystems/dun/internal/procstat"
)

// The service's own frames: what a client says to dund rather than to one
// session's engine, and what dund says back. A command naming a session in
// its envelope goes to that session; the ones here are about sessions.

func init() {
	command[ListSessions]("sessions")
	command[Create]("create")
	command[Detach]("detach")
	command[UIGet]("ui_get")
	command[UIPut]("ui_put")
	command[Restart]("restart")
	command[MoveEngine]("move_engine")
	command[RestartEngine]("restart_engine")
	command[PruneEngines]("prune_engines")
	command[StopEngine]("stop_engine")
	command[StopTree]("stop_tree")
	command[SwitchModel]("switch_model")
	command[SwitchSandbox]("switch_sandbox")
	command[Forget]("forget")
	command[DeleteEmpty]("delete_empty")
	command[Persist]("persist")
	command[Leave]("leave")
	command[Hello]("hello")
	command[Upgrade]("upgrade")
	command[JobUsageReq]("job_usage")
	command[ServiceNotice]("service_notice")
	command[UpgradeHold]("upgrade_hold")
	command[WebSet]("web_set")
	command[ClientState]("client_state")

	event[SessionList]("sessions")
	event[EngineState]("engine")
	event[UIState]("ui_state")
	event[PersistState]("persist")
	event[DeletedEmpty]("deleted_empty")
	event[HelloReply]("hello")
	event[UpgradeStatus]("upgrade")
	event[JobUsage]("job_usage")
	event[WebState]("web")
	event[WakeHeld]("wake_held")
	event[Next]("next")
	event[MoveRequest]("move_request")
	event[PrunedEngines]("pruned_engines")
	event[StopAllResult]("stop_all")
	event[ConfigReload]("config_reload")
}

// UpgradeHold tells an engine that an upgrade is pending (On) or no longer
// is (USER 2026-11-17). While held, the engine starts no turn of its own
// accord — a finished job, a peer's dun_msg, a server's wake, an aside
// that escalates: everything that goes through its wake. It writes that
// news into the conversation instead (persisted, so the restart keeps it)
// and says so with WakeHeld; dund then wakes the session after the
// restart. A person's message still starts a turn, and so does a
// ServiceNotice that is not quiet (dund's one wake while pending). Off,
// what was held runs at once. dund sends it to every engine when an
// upgrade becomes pending, to each engine that starts while one is, and
// Off when the upgrade fails.
//
// Gen orders them: dund counts up at each change, and an engine ignores a
// hold older than one it has (an engine that starts as an upgrade fails
// may get the failure's Off before its own On).
type UpgradeHold struct {
	On  bool  `json:"on"`
	Gen int64 `json:"gen,omitempty"`
}

// WakeHeld is an engine saying that, held (UpgradeHold), it kept Count
// items of news that would have started a turn: they are in the
// conversation now, and the next turn reads them.
type WakeHeld struct {
	Count int `json:"count"`
}

// Next is a pull engine asking dund for work (docs/sessions.md "The
// queue"). dund answers with one work item, or the grant (ControlCmd
// "next" "grant") for OwnWake, when the queue gives the session a slot;
// a Mid one at once, with the head item or "none". A Next that is not Mid
// ends the slot the last answer gave, unless dund answers it at once.
type Next struct {
	// Seq numbers the engine's Nexts; Prev is the Seq of the last one
	// whose answer it had read. dund ignores a Next whose Prev is before
	// one it answered: the engine sent it before reading that answer.
	Seq  int64 `json:"n"`
	Prev int64 `json:"prev,omitempty"`
	// Last is the last work item the engine committed: dund drops the item
	// it names, wherever it is in the queue (the person's message goes in
	// ahead of one already handed).
	Last string `json:"last,omitempty"`
	// OwnWake: the engine has a turn of its own to run (a job's end, an
	// /until turn, a question asked again, news left pending).
	OwnWake bool `json:"own_wake,omitempty"`
	// Mid: a turn runs and asks for the next item dund said is due; it
	// keeps the turn's slot.
	Mid bool `json:"mid,omitempty"`
}

// The answers to a Next that are no item (ControlCmd ID NextCtl).
const (
	NextCtl   = "next"
	NextGrant = "grant" // a slot for the engine's own wake
	NextNone  = "none"  // a Mid Next: nothing is queued
	NextDue   = "due"   // dund has an item for the running turn: send a Mid Next
	// NextOn turns pull on for an engine whose hello (the link) or Ready
	// (stdio) listed CapPull; a link attach turns it off until then.
	// Never a flag: an older engine refuses an unknown flag and exits.
	NextOn = "on"
)

// MoveRequest is an engine asking dund to restart it on the same flags and
// conversation, so it starts on the model its settings now name: /effort
// naming another tier moves a main with no model of its own to that tier's
// model. dund keeps it out of the log and moves the engine at its next idle
// (a running turn, question, job or sub-agent ends first). Why is the
// reason, shown in the stopping state.
//
// Model and URL, when set, are the new engine's --model and --url, its
// other flags kept, as SwitchModel's: /model from a client with no restart
// of its own (an editor, the web) switching main. Clients see a model
// switch.
//
// With a model, Data is the new engine's data policy as SwitchModel's: ""
// zero retention.
type MoveRequest struct {
	Why   string `json:"why"`
	URL   string `json:"url,omitempty"`
	Model string `json:"model,omitempty"`
	Data  string `json:"data,omitempty"`
}

// WebSet changes dund's HTTP listener while it runs (`dun dund enable|disable
// web`), the listener peer dunds dial (/peer, docs/multi-host.md): Enable
// starts or stops it, Addr moves it (host:port; "" keeps the one it has). A
// nil field is left as it is, so a WebSet with none set asks for the state.
// The change is saved (<home>/dund/web.json) and applies at every later
// start. Answered with WebState, or an ack with the error (a port that
// cannot be bound: the listener stays as it was).
type WebSet struct {
	Enable *bool  `json:"enable,omitempty"`
	Addr   string `json:"addr,omitempty"`
}

// WebState is dund's HTTP listener after a WebSet. Listening: it is serving
// now.
type WebState struct {
	Enabled   bool   `json:"enabled"`
	Addr      string `json:"addr"`
	Listening bool   `json:"listening,omitempty"`
}

// ServiceNotice is dund's word to a session's engine about the service
// itself (internal/dund/upgrade.go): an upgrade is coming and the session
// should wrap up its work, or the upgrade is done and it can resume. The
// engine hands it to the model, labelled as dun's, and wakes it if idle.
// Quiet: it wakes nothing — it reaches a running turn (in its next tool
// result, or by freeing a wait) or rides the next turn that starts for
// another reason; an idle session is not woken for it.
type ServiceNotice struct {
	Text  string `json:"text"`
	Quiet bool   `json:"quiet,omitempty"`
}

// JobUsageReq asks what background job Job's processes are doing: their
// state, CPU, memory, threads, open files, IO and where they wait. dund
// answers it for the session in the envelope (it samples the job's process
// group, from the session's jobs event). The answer goes to the asker only:
// it is not in the session's log. The model gets the same reading in its
// jobs replies (bgjob.go usage).
type JobUsageReq struct {
	Job int `json:"job"`
}

// JobUsage answers a JobUsageReq. Error is set when the job is not running
// or its processes cannot be read (a docker job). Verdict reads the sample:
// busy, waiting on IO, idle.
type JobUsage struct {
	Job     int            `json:"job"`
	Usage   procstat.Usage `json:"usage"`
	Verdict string         `json:"verdict,omitempty"`
	Error   string         `json:"error,omitempty"`
}

// ListSessions asks for the sessions the caller is a member of.
type ListSessions struct{}

// Create starts a session in a workspace. Args are engine flags from an
// allowlist (dund rejects the rest). The ack's envelope names the new
// session; the caller is its owner and only member.
//
// Resume adopts an existing conversation (a session file in the workspace)
// under that id; a session dund already has is answered with its id.
type Create struct {
	Workspace string   `json:"workspace"`
	Args      []string `json:"args,omitempty"`
	Resume    string   `json:"resume,omitempty"`
	// ReuseIdle (with no Resume) answers with the caller's most recent
	// session in Workspace that no client is attached to, created with the
	// same Args, and creates one only when there is none. The ack's Reused
	// says which. The pick is dund's, so two clients starting at once never
	// get the same session.
	ReuseIdle bool `json:"reuse_idle,omitempty"`
	// ID (with no Resume) is the new session's id, made by the client
	// (sessionid.go): the engine starts under it. One not of that shape,
	// or taken (a session dund has, or one starting, or a transcript in
	// the workspace), is refused (ErrSessionTaken's text). None: the
	// engine names the session, as ever.
	ID string `json:"id,omitempty"`
	// Env and Exe are the client's environment and its dun binary: dund
	// starts this session's engine as Exe with Env (and dund's DUN_CHILD,
	// DUN_DUND), not with its own. Taken only from a local client of
	// dund's own uid (the socket's peer credentials); refused from any
	// other. Kept in dund's memory, never written: values may hold keys.
	// Needs CapClientRun in the hello (an older dund ignores them).
	Env []string `json:"env,omitempty"`
	Exe string   `json:"exe,omitempty"`
	// ClientOwned: the session lives as long as the connection that
	// created it. When that connection closes, dund stops every session
	// under it (StopTree), stops its engine and drops it from its
	// registry; its transcript stays. No persist, no resume after a
	// restart, no move to another engine. `dun -p` creates one.
	ClientOwned bool `json:"client_owned,omitempty"`
}

// CapClientRun is the hello capability (HelloReply.Caps) of a dund that
// takes Create's Env, Exe and ClientOwned, sends TreeSettled, and makes
// a Create from inside a session's process tree that session's spawn.
const CapClientRun = "client_run"

// ClientRunFlags are the engine flags a client run passes raw, as
// `--name=value`, that dund's allowlist takes from no other client: an
// engine the client runs as its own exe (Create.Exe, same uid) is the
// client's, so its knobs are the client's to set (cmd/dun
// headless_dund.go; docs/sessions-and-dund.md "Client-run sessions").
var ClientRunFlags = []string{"child-model", "child-provider", "child-effort", "tier-low", "tier-medium",
	"tier-high", "default-tier", "no-spawn", "effort", "skill", "workspace-rules", "mcp-servers",
	"tool-call-turn-limit", "non-interactive", "aside-escalate-ms"}

// CapQuietJobs, in Hello's caps: dund's tree check counts a session whose
// jobs are quiet (Jobs.Quiet) as having nothing left, as a standalone
// `dun -p` ends once its jobs are quiet. A client run ends on it.
const CapQuietJobs = "quiet_jobs"

// ErrClientRunUpgrade is the Ack error of a client-owned Create while an
// upgrade is pending: the upgrade waits for every client run, so a stream
// of them would hold it off without bound. The client runs standalone.
const ErrClientRunUpgrade = "an upgrade is pending: dund starts no client run until it restarts"

// ErrServiceClosing is the error of a request dund takes while it shuts
// down (a stop, an upgrade's restart). A client run's Create given it runs
// standalone.
const ErrServiceClosing = "service is shutting down"

// ErrClientRunNested is the Ack error of a client-owned Create from a
// process in one of dund's sessions (its engine's process tree, or an
// ancestor's environment naming a session), whatever its own environment
// says (a hook, an MCP server, env -i): as that session's spawn the run
// would wait on the folder lock or a spent budget while the parent's turn
// waits on it. The client runs standalone.
const ErrClientRunNested = "this process runs inside a session: dund starts no client run for it"

// ClientRunEnv marks the engine of a client-owned session (`dun -p`
// through dund) in its environment: its main agent's questions are asked
// in the turn (harness AsksInTurn). dund sets it from Create.ClientOwned
// alone; a client's Env never carries it.
const ClientRunEnv = "DUN_P_CLIENT"

// ErrSessionTaken is the text dund refuses a Create whose ID is taken
// with; a client matches it (the bridge's -32053, the desk's "taken").
const ErrSessionTaken = "session id is taken"

// Restart restarts the envelope's session's engine with new flags (same
// allowlist as create) on the same conversation: a model switch.
type Restart struct {
	Args []string `json:"args"`
}

// SwitchModel restarts the envelope's session's engine on another model and
// provider URL, its other flags kept: the HTTP API's switchModel, for a
// socket client that does not know the session's flags (dun acp). URL and
// Model come from the models event. Answered with an ack.
//
// Data is the new engine's data policy (its --data flag; docs/dun-acp.md
// "The data policy"): "" is zero retention, always asked; "off" only when
// the person confirmed this model without it ("Use it without ZDR"). Every
// switch sets it, so a switch to a model that honours ZDR is back on it.
type SwitchModel struct {
	URL   string `json:"url"`
	Model string `json:"model"`
	Data  string `json:"data,omitempty"`
}

// SwitchSandbox restarts the envelope's session's engine at another
// sandbox (its --sandbox; docs/dun-acp.md "Sandboxes"),
// its other flags kept, the same conversation. Sandbox is a ref
// ("secure", "secure@v0.51") or "none". Whoever sends it has checked it:
// dun acp's gateway asks the person before a loosening. Answered with an
// ack.
type SwitchSandbox struct {
	Sandbox string `json:"sandbox"`
}

// MoveEngine restarts the envelope's session's engine, same flags, same
// conversation, on the build dund starts engines on: /upgrade now on a
// session whose engine is of another build. An engine a turn, question,
// job or sub-agent holds is not moved: the ack's error says what holds it,
// and it moves when they finish. Force moves it now and ends them.
type MoveEngine struct {
	Force bool `json:"force,omitempty"`
}

// RestartEngine stops the envelope's session's engine and starts it again
// at once, same flags, same conversation (`dun session <id> restart`, the
// desk's Restart engine): the way out of a wedged turn. Unlike MoveEngine
// it is not held by what the engine is doing: it ends it. The stop is the
// engine's own, so a question open in a replayable call is asked again by
// the new engine with the same ask id; an engine that does not stop is
// killed after a bound. Answered with an ack; refused for an unknown
// session and for a sub-agent's (it runs in its parent's engine).
type RestartEngine struct{}

// StopEngine stops the envelope's session's engine (`dun session <id>
// stop`): the conversation is kept, and a question open in a replayable
// call is asked again when it next starts. It does not cascade: the
// sessions it spawned go on (StopTree stops them). Refused for a
// sub-agent's session. Answered with an ack once the engine is gone.
type StopEngine struct{}

// StopTree stops every session under the envelope's session by
// SpawnedBy, every level, deepest first (Stop all's sessions; docs/
// sessions.md "The cascade"): each is marked stopped (its plan paused
// "stopped", its queued commands dropped, out of the queue), so none
// starts again and none spawns, then its engine's stop-all runs (turn,
// commands, calls) and its engine is stopped. The session itself is not:
// its own engine's stop-all is its client's to send (internal/acp
// stopall.go). Answered with StopAllResult: Agents the sessions stopped
// (running or queued), Jobs and Calls what their engines ended.
type StopTree struct{}

// StopAllResult is what a Stop all ended: the engine's stop-all control's
// answer (harness StopAll, JSON in the ControlEvent's Message) and dund's
// answer to StopTree. Jobs is one line per command killed; Calls the tool
// names of the calls ended; Failed what did not end, each with why.
// Agents is the spawned sessions StopTree stopped, by id; an older
// engine's answer names its in-process children there ("#N <its task>").
type StopAllResult struct {
	Turn   bool     `json:"turn,omitempty"`
	Agents []string `json:"agents,omitempty"`
	Jobs   []string `json:"jobs,omitempty"`
	Calls  []string `json:"calls,omitempty"`
	Failed []string `json:"failed,omitempty"`
}

// PruneEngines stops the engines of the caller's sessions that nothing
// needs running: no client following, no turn, question, job or sub-agent,
// no /until run, no scheduled message, no plan owned, not persist (`dun
// sessions stop --idle`). DryRun lists them and stops nothing. Workspace, when
// set, limits it to that folder's sessions, and IDs, when set, to those
// sessions. Answered with PrunedEngines.
type PruneEngines struct {
	DryRun    bool     `json:"dry_run,omitempty"`
	Workspace string   `json:"workspace,omitempty"`
	IDs       []string `json:"ids,omitempty"`
}

// PrunedEngines answers PruneEngines: the engines stopped (or, dry, that
// would be).
type PrunedEngines struct {
	Engines []PrunedEngine `json:"engines"`
	DryRun  bool           `json:"dry_run,omitempty"`
}

// PrunedEngine is one session PruneEngines stopped.
type PrunedEngine struct {
	ID         string `json:"id"`
	Workspace  string `json:"workspace"`
	LastActive string `json:"last_active,omitempty"`
}

// Forget removes the envelope's session from the service: its engine is
// stopped and its registry entry and members' UI state are deleted. The
// transcript is the engine's to delete (the close control command).
type Forget struct{}

// DeleteEmpty deletes the envelope's session if nothing was ever asked in
// it: no user message in its transcript or an archive of it, none sent to
// its engine, no turn, question, job or sub-agent, no message scheduled
// into it, and persist off. Then its engine is stopped, the files it wrote
// for the session are removed (harness.RemoveUnaskedSession) and the
// session is forgotten as Forget does. dund decides under the lock a
// message to the engine takes, so a message from another client either
// reaches the engine first (and the delete is refused) or is refused
// itself. Answered with DeletedEmpty, or an ack whose error says why it
// was kept. dun acp's _dun/session/delete (docs/dun-acp.md "Closing an
// empty session").
type DeleteEmpty struct{}

// DeletedEmpty answers DeleteEmpty: the files removed, relative to the
// workspace's session directory.
type DeletedEmpty struct {
	Removed []string `json:"removed"`
}

// Detach ends the caller's subscription to the envelope's session. The
// session keeps running.
type Detach struct{}

// Persist sets or reports whether the envelope's session keeps running when
// its last client leaves (and past the idle stop). Mode is "on", "off",
// "status", or "" — on if it is off, else status. Answered with a persist
// event.
type Persist struct {
	Mode string `json:"mode,omitempty"`
}

// PersistState is a session's persist setting; Changed says this command
// changed it.
type PersistState struct {
	On      bool `json:"on"`
	Changed bool `json:"changed,omitempty"`
}

// Hello is a client saying which build it is. dund answers with its own, so
// a client can tell that the service it reached is a different build.
type Hello struct {
	Version string `json:"version"`
	Exe     string `json:"exe,omitempty"`
}

// HelloReply is dund's build. Upgradable: an Upgrade will be honoured — a
// dund a client started re-execs into the new binary; one a service manager
// runs copies it over the binary the service starts, and exits for the
// manager to restart it. NoUpgrade is why a service's dund cannot ("" when it
// can, or when an older dund would not say).
type HelloReply struct {
	Version    string `json:"version"`
	Exe        string `json:"exe,omitempty"`
	Upgradable bool   `json:"upgradable,omitempty"`
	NoUpgrade  string `json:"no_upgrade,omitempty"`
	// Busy: a turn, a question, a job or a sub-agent is running somewhere, so
	// an upgrade waits for it.
	Busy bool `json:"busy,omitempty"`
	// Coordinated: this dund broadcasts its upgrades (UpgradeStatus) and
	// resumes the work a restart cuts short. An older dund leaves it unset.
	Coordinated bool `json:"coordinated,omitempty"`
	// Upgrade is the pending upgrade, if there is one.
	Upgrade *UpgradeStatus `json:"upgrade,omitempty"`
	// Commands are dund's own slash commands (dundcmd.go), run with
	// DundCommand. An older dund lists none: a client offers none.
	Commands []CommandSpec `json:"commands,omitempty"`
	// PID is dund's process, and Started when it started: dund's
	// watchdog tells its own answer from another dund's by it, and a
	// client names the process it reached. An older dund leaves them unset.
	PID     int    `json:"pid,omitempty"`
	Started string `json:"started,omitempty"`
	// Caps are what this dund does that an older one does not
	// (CapClientRun): a newer client falls back by capability, not by
	// version. An older dund lists none.
	Caps []string `json:"caps,omitempty"`
}

// Upgrade asks dund to restart into Exe (engines too), as soon as nothing is
// busy. The executable must be a regular file owned by dund's user. A dund
// run by a service manager copies Exe over the binary its service starts,
// then exits for the manager to restart it; one that cannot (HelloReply's
// NoUpgrade) refuses.
type Upgrade struct {
	Exe string `json:"exe"`
	// Version is the build Exe is, when the client knows it (its own).
	Version string `json:"version,omitempty"`
	// Now: restart into the pending upgrade at once (Exe is then optional),
	// interrupting what it waits for; those sessions resume afterwards.
	Now bool `json:"now,omitempty"`
}

// UpgradeStatus is dund's restart into a new build, sent to every
// connection, whatever it follows, with no session in the envelope: when the
// upgrade becomes pending (a new binary is in place, or a client asked), each
// time what it waits for changes, and once more as "restarting" just before
// dund restarts. A connection made while one is pending gets it at once; a
// session stream over HTTP carries it too.
//
// State: "pending" (waiting for Waiting to end), "restarting", or "failed":
// the new binary could not be put in place (Error says why), nothing was
// replaced, and dund runs on with no upgrade pending. Version is the target
// build, "" when dund could not tell.
type UpgradeStatus struct {
	State   string        `json:"state"`
	Version string        `json:"version,omitempty"`
	Exe     string        `json:"exe,omitempty"`
	Waiting []UpgradeWait `json:"waiting,omitempty"`
	// Deadline (unix seconds) is when dund restarts anyway, interrupting
	// what it still waits for; those sessions resume after the restart.
	Deadline int64  `json:"deadline,omitempty"`
	Error    string `json:"error,omitempty"`
}

// UpgradeWait is one thing a pending upgrade waits for. What: "turn",
// "question", "job" (ID is the job's, Detail its command) or "agent" (ID is
// the sub-agent's, Detail its prompt). Hint is how to end it, in words a
// client may replace with its own keys.
type UpgradeWait struct {
	Session string `json:"session"`
	What    string `json:"what"`
	ID      int    `json:"id,omitempty"`
	Detail  string `json:"detail,omitempty"`
	Hint    string `json:"hint,omitempty"`
}

// Leave is a client exiting (/exit): its subscription ends, and the engine
// stops unless the session persists or another client is attached. A
// session with no messages is then forgotten.
type Leave struct {
	// KeepJobs, from a client-owned session's own client: its end leaves
	// the tree's background jobs running, as every standalone `dun -p`
	// exit does. Without it (and on a dropped connection), the end's Stop
	// all kills them.
	KeepJobs bool `json:"keep_jobs,omitempty"`
}

// UIGet asks for the caller's UI state in the envelope's session.
type UIGet struct{}

// UIPut replaces the caller's UI state in the envelope's session. Its other
// connections to the session get it as a ui_state event; other members never
// see it.
type UIPut struct {
	State map[string]any `json:"state"`
}

// SessionList answers sessions.
type SessionList struct {
	Items []SessionSummary `json:"items"`
}

// StateQueued is SessionSummary.State for a spawned session waiting in
// dund's queue for a running slot.
const StateQueued = "queued"

type SessionSummary struct {
	ID        string   `json:"id"`
	Workspace string   `json:"workspace"`
	Owner     string   `json:"owner"`
	Members   []string `json:"members"`
	Running   bool     `json:"running"`
	LastSeq   uint64   `json:"last_seq"`
	// Epoch is the epoch LastSeq was numbered in (see Log): a seq a client
	// kept means this log's event only beside this epoch. "" from a dund
	// older than it.
	Epoch   string `json:"epoch,omitempty"`
	Persist bool   `json:"persist,omitempty"`
	// Attached is how many clients follow the session right now.
	Attached int `json:"attached"`
	// LastActive is the session's last activity, RFC3339 in UTC: the
	// transcript's modification time (it survives a dund restart), else the
	// moment dund last touched the session. "" when neither is known.
	LastActive string `json:"last_active,omitempty"`
	// State is what the engine does, from its turn_state: busy (a turn
	// runs), asking (a question or approval waits for a person) or idle.
	// With no engine running: StateQueued, a spawned session dund's queue
	// holds for a slot (plans.running, agents.max); else "".
	State string `json:"state,omitempty"`
	// LastEvent is the type of the engine's last event and LastEventAt when
	// dund read it (RFC3339, UTC). "" when no event came since dund started.
	LastEvent   string `json:"last_event,omitempty"`
	LastEventAt string `json:"last_event_at,omitempty"`
	// Clients are the clients attached now: each one's own client_state, and
	// a "headless" entry for each attached client that sent none.
	Clients []ClientState `json:"clients,omitempty"`
	// Engine is the running engine's build: its ready's Version, else its
	// link hello's. "" when no engine runs or it has not said (`dun dund
	// version` marks one that differs from the installed binary).
	Engine string `json:"engine,omitempty"`
	// Origin is the client the session started from: the first client
	// that said what it is (client_state: tui, or acp and the editor's
	// name), or web for one the HTTP API created. Kept across restarts;
	// nil when no client said (a session from before origins, or a
	// headless one).
	Origin *ClientState `json:"origin,omitempty"`
	// SpawnedBy is the session's one parent link (increment 6a): the
	// session that started it, or PlanOwnerOf ("you") when the person
	// spawned a plan owner. A plan owner's is its registry record's
	// (dunctl plan spawn, /plan spawn); an in-process sub-agent's is the
	// session whose engine hosts it, set by dund on its row. "" for a root.
	// A row with a SpawnedBy is a child; nothing else says so.
	SpawnedBy string `json:"spawned_by,omitempty"`
	// Agent is an in-process sub-agent's number (its id is
	// <SpawnedBy>.<Agent>): its engine was its parent's. Title is its
	// brief's first line, AgentState its state as its parent's agents event
	// said it (running, waiting-job, waiting-on-ask, idle, stopped,
	// dismissed). Rollback (6g): this dund writes none; a dund of v0.26.x
	// writes them on a hosted child's row, and this build's sesslist and
	// hostmodel read them from it (a gateway or `dun sessions` beside an
	// older dund). They go after v0.27.x. The wire's "parent" went in 6g:
	// this build never wrote it.
	Agent      int    `json:"agent,omitempty"`
	Title      string `json:"title,omitempty"`
	AgentState string `json:"agent_state,omitempty"`
	// Done: a child whose work is over, dund's run "done" (SessionFacts):
	// its step or discussion ended it, or it sent its report to its
	// spawner and its engine stopped. False for a root, and for a child
	// whose engine runs again.
	Done bool `json:"done,omitempty"`
}

// UnmarshalJSON decodes a row through LoadChildRow: a row from an older
// dund gets its SpawnedBy from its id.
func (s *SessionSummary) UnmarshalJSON(b []byte) error {
	type row SessionSummary
	var r row
	if err := json.Unmarshal(b, &r); err != nil {
		return err
	}
	*s = SessionSummary(r)
	LoadChildRow(s.ID, &s.SpawnedBy, &s.Agent)
	return nil
}

// Session states (SessionSummary.State).
const (
	SessionBusy   = "busy"
	SessionAsking = "asking"
	SessionIdle   = "idle"
)

// ClientState says what client a connection is, for one session, and for an
// ACP bridge how many editor prompts wait for their answer. A client sends
// it after it subscribes and again whenever it changes; dund keeps the last
// one per connection and session, drops it when the connection detaches,
// leaves or closes, and shows it in the session list
// (SessionSummary.Clients). No answer unless it has a cid.
type ClientState struct {
	// Kind is tui, acp or headless (a client that says nothing).
	Kind string `json:"kind"`
	// Name is an ACP editor's clientInfo, "name version".
	Name string `json:"name,omitempty"`
	// Pending is how many editor prompts wait for their answer;
	// PendingSince is when the oldest was sent (RFC3339, UTC).
	Pending      int    `json:"pending,omitempty"`
	PendingSince string `json:"pending_since,omitempty"`
	// Version is the client's own build, from the hello its connection
	// sent; dund fills it in the session list ("" when it sent none). An
	// editor keeps an ACP bridge alive across `make install`, so this is
	// how `dun dund version` finds one on the old build.
	Version string `json:"version,omitempty"`
}

// Client kinds (ClientState.Kind).
const (
	ClientTUI      = "tui"
	ClientACP      = "acp"
	ClientHeadless = "headless"
	// ClientWeb is an origin only: a session the HTTP API created (the web
	// app, the phone app). No connection sends it.
	ClientWeb = "web"
)

// SpinAfter is how long a session with prompts pending, an engine not busy
// and no event may go before it counts as spinning (Spinning).
const SpinAfter = 30 * time.Second

// Pending is the prompts the session's clients wait on, and since when the
// oldest waits (zero when unknown).
func (s SessionSummary) Pending() (n int, since time.Time) {
	for _, c := range s.Clients {
		n += c.Pending
		if t, err := time.Parse(time.RFC3339, c.PendingSince); err == nil && (since.IsZero() || t.Before(since)) {
			since = t
		}
	}
	return n, since
}

// Spinning: a client waits on prompts while the engine is neither busy nor
// asking, and nothing came from it for SpinAfter. The editor shows a turn
// that dun does not run.
func (s SessionSummary) Spinning(now time.Time) bool {
	if n, _ := s.Pending(); n == 0 || s.State == SessionBusy || s.State == SessionAsking {
		return false
	}
	t, err := time.Parse(time.RFC3339, s.LastEventAt)
	return err != nil || now.Sub(t) >= SpinAfter
}

// SessionBefore is the one session order: running first, then the most
// recently active, then the greater id. dund lists in it and the TUI's
// picker merges with it; clients show it and do not re-derive it.
func SessionBefore(a, b SessionSummary) bool {
	if a.Running != b.Running {
		return a.Running
	}
	// UTC RFC3339 compares as text; "" (unknown) sorts last.
	if a.LastActive != b.LastActive {
		return a.LastActive > b.LastActive
	}
	return a.ID > b.ID
}

// SortSessions orders items by SessionBefore.
func SortSessions(items []SessionSummary) {
	sort.SliceStable(items, func(i, j int) bool { return SessionBefore(items[i], items[j]) })
}

// ConfigReload is dund's word to a session on an edit of the config files
// its engine read at start (docs/sessions-and-dund.md "Config edits"; Carl
// 2026-12-18). Waiting: the files changed while the engine was busy, and
// it restarts when it is next idle. Restarted: it was restarted on the
// change, on the same conversation. Error: a file does not parse, and no
// engine restarts ("config.json does not parse: …; sessions keep their
// config"). None set: nothing waits, and nothing is wrong (a fixed file, a
// restart for another reason). A state type: a late client gets the last.
type ConfigReload struct {
	Waiting bool `json:"waiting,omitempty"`
	// Asking: it waits on a question to the person that the restart
	// cannot carry (a mount question, an older engine's): it restarts
	// after their answer. One the engine keeps is carried, and holds
	// nothing.
	Asking    bool   `json:"asking,omitempty"`
	Restarted bool   `json:"restarted,omitempty"`
	Error     string `json:"error,omitempty"`
}

// EngineState is the session's engine process: started, exited, restarting
// (with how many restarts this window), gave_up (its restarts ran out),
// start_failed (a start did not go: Reason says why; what waits for it
// stays queued, and the next start delivers it), or stopped on request.
type EngineState struct {
	State  string `json:"state"`
	Reason string `json:"reason,omitempty"`
	// Person, on start_failed: the item at the head of the queue, the one
	// that waits for the start, is the person's own message or answer (a
	// client says why under it; else at the end of the conversation).
	Person   bool `json:"person,omitempty"`
	Restarts int  `json:"restarts,omitempty"`
	// Move: a stopping that moves the session to a new engine (dund's
	// moveEngine): a start follows; the engine's stopped after it is the
	// move's, not an exit.
	Move bool `json:"move,omitempty"`
}

// TreeStopWait bounds dund's wait for an engine's stop-all answer (Stop
// all, a client-owned session's end); a client waiting on that end waits
// this long, and a grace, before it gives up.
const TreeStopWait = time.Minute

// UIState is one user's UI state for one session: opaque to dund, owned by
// the clients.
type UIState struct {
	State map[string]any `json:"state"`
}
