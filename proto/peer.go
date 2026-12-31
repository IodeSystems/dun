package proto

import (
	"encoding/json"
	"strings"
)

// dun↔dun messaging (dunctl sessions, dunctl msg): one session's agent, or
// one of its sub-agents, messages any of the same owner's agents on the
// same dund, by address (ParseAddress) or name. The engine has one channel
// to dund, its stdio, so the request rides it:
//
//	engine A ──peer_request──▶ dund ──peer──▶ engine B
//	engine A ◀──peer_reply──── dund
//
// dund answers for the requester's owner only. A target whose engine is not
// running is started for the message, as a scheduled message starts it
// (docs/notes/coordinators-and-asks.md increment 5).

func init() {
	event[PeerRequest]("peer_request")
	command[PeerReply]("peer_reply")
	command[PeerMsg]("peer")
	command[ServersChanged]("servers")
	command[OAuthCmd]("oauth")
	event[OAuthResult]("oauth_result")
	command[McpNotify]("mcp_notify")
}

// PeerRequest is an engine asking dund to list the live sessions (Op
// "list"), to deliver Text to session To (Op "msg"), or to run a scheduler
// operation (Op "sched", schedule.go). RID pairs it with
// its PeerReply. dund does not log it: it is plumbing, and the tool call
// that made it is in the log already.
type PeerRequest struct {
	RID  string `json:"rid"`
	Op   string `json:"op"`
	To   string `json:"to,omitempty"`
	Text string `json:"text,omitempty"`
	Wake bool   `json:"wake,omitempty"`
	// Agent is, for Op "msg", the asking session's sub-agent that sends
	// it (its session <id>.<Agent>); 0 the session itself.
	Agent int `json:"agent,omitempty"`
	// Sched is the operation for Op "sched" (schedule.go).
	Sched *SchedReq `json:"sched,omitempty"`
	// OAuth is the operation for Op "oauth": dund holds every OAuth
	// server's token and is the one process that refreshes it or logs in
	// (internal/oauth/oauthbroker.go).
	OAuth *OAuthReq `json:"oauth,omitempty"`
	// Share is the operation for Op "mcp_share" (an endpoint of dund's MCP
	// gateway, dun/gateway.go) and "mcp_release" (a client given back).
	Share *McpShareReq `json:"share,omitempty"`
	// Spawn is the operation for Op "plan_spawn": a new session that owns
	// a plan (docs/sessions.md "Spawned plan owners"). Op "plan_report"
	// carries Text alone: the owner's word for whoever spawned it.
	Spawn *PlanSpawnReq `json:"spawn,omitempty"`
	// Ask is the operation for Op "plan_ask": an ask on a step of the
	// asking session's plan, for the person (planasks.go).
	Ask *StepAsk `json:"ask,omitempty"`
	// Answer is the operation for Op "ask_answer": the asking session's
	// answer to, or forward of, an ask that waits on it (StepAsk.To).
	Answer *PlanAnswer `json:"answer,omitempty"`
	// Move is the operation for Op "move_ask": a spawn's model move the
	// person decides (ModelMove).
	Move *ModelMove `json:"move,omitempty"`
	// Refs is the operation for Op "plan_refs": the asking session's plan,
	// its needs on other plans' steps to resolve (PlanRefsReq).
	Refs *PlanRefsReq `json:"refs,omitempty"`
	// Proposal is the operation for Op "proposal_status": one of the
	// asking session's proposals (planasks.go).
	Proposal *ProposalQuery `json:"proposal,omitempty"`
	// Yours is the operation for Op "your_asks": the asking session's
	// record of the person's asks (yourasks.go).
	Yours *YoursRecord `json:"yours,omitempty"`
	// Subject is the operation for Op "subject_end" and "subject_edit".
	Subject *SubjectReq `json:"subject,omitempty"`
	// Decision is the operation for Op "decide": a call the asking session
	// made for the person (F13; its ID, Session, At set by dund).
	Decision *Decision `json:"decision,omitempty"`
	// Op "query" carries Text alone: an address with its query
	// (ParseAddress; dunctl q).
}

// PlanSpawnReq is a session to start: the one spawn request (6b; docs/
// notes/coordinators-and-asks.md). The plan's text (checked by the engine
// that asks), the folder it works in, the engine flags it gets that are no
// grant's (--worktree, --deadline; a grant's flag here is dropped), its
// /until conditions, its spend budget in USD (nil: dund's plans.budget; 0:
// none), the model, and the grant asked: dund clamps it to the spawner's
// (grant.Clamp). dund writes the kickoff message. Ticket: the one-time
// ticket dund put on the person's /plan spawn (ControlCmd.Ticket), which
// the engine copies onto that command's spawn; dund takes the spawn as the
// person's only with a ticket it gave this session's engine and that is
// not used (internal/dund grants.go), else the originator is the asking
// session. An engine before the ticket sent "person": true, read by
// nothing now. There is no cap on open plans: dund
// caps the owners RUNNING at once (plans.running), and an owner asleep
// costs only its files.
type PlanSpawnReq struct {
	Text   string   `json:"text"`
	Folder string   `json:"folder"`
	Args   []string `json:"args,omitempty"`
	Until  string   `json:"until"`
	Budget *float64 `json:"budget,omitempty"`
	Ticket string   `json:"ticket,omitempty"`
	// Root is the owner's plan's root when it was handed one step (a
	// delegated step; plansvc.DelegatedStep): its close is held to the
	// root rule. The key stays "task" for the engines out there.
	Root string `json:"task,omitempty"`
	// Grant is what the spawn asks; dund clamps it.
	Grant SpawnGrant `json:"grant,omitzero"`
	// Model is the model asked ("" the spawner's, with its --url).
	Model string `json:"model,omitempty"`
	// A brief's child (6c; dund briefchild.go): Brief is its task, its
	// whole first message (Text is then empty: a plan or a brief). Provider
	// is a saved provider's name (dund sets its --url); Effort the call's
	// effort on the scale; Skills the skills it starts wearing; Rules
	// "workspace" loads its folder's rules files, "" leaves them out (the
	// brief names them). Step (6d) is the spawner's step it works, `S#N`:
	// a step's child. Subject (6e) is what a discussion or an artifact
	// chat is of, as its spawner keys it (a step id, "yours:<id>",
	// "item:<ref>", "review:<hex>", "artifact:<path>"): dund keeps one
	// open child per (spawner, Subject) and answers a second spawn with it
	// (SubjectMap). A discussion's Brief is its system prompt, Say its
	// first message ("" dun's kickoff line). Find: look the child up, start
	// none (PeerReply.ID "" none).
	Provider string   `json:"provider,omitempty"`
	Effort   string   `json:"effort,omitempty"`
	Brief    string   `json:"brief,omitempty"`
	Step     string   `json:"step,omitempty"`
	Subject  string   `json:"subject,omitempty"`
	Say      string   `json:"say,omitempty"`
	Find     bool     `json:"find,omitempty"`
	Skills   []string `json:"skills,omitempty"`
	Rules    string   `json:"rules,omitempty"`
}

// Subject keys (PlanSpawnReq.Subject): ArtifactSubject prefixes an
// artifact chat's; every other key is a discussion's.
const ArtifactSubject = "artifact:"

// IsDiscussion: subject is a discussion's key (not an artifact chat's,
// not empty).
func IsDiscussion(subject string) bool {
	return subject != "" && !strings.HasPrefix(subject, ArtifactSubject)
}

// SubjectReq is the operation for Op "subject_end" and "subject_edit"
// (6e; docs/sessions.md "Discussions"). subject_end: the spawner ends its
// discussion of Key; Text is the end's message to it, whose reply is its
// report ("" closed with no report). subject_edit: a discussion's change
// to its item (Kind "revise", "withdraw", "interpret", "changed"; Params
// as its dunctl call sent them), which dund sends to the spawner's engine
// as the control subject-edit, with Child and ChildName the discussion's
// and RID pairing the engine's answer (a ControlEvent subject-edit whose
// Action is RID and Message {"text"} or {"error"}).
type SubjectReq struct {
	Key       string          `json:"key"`
	Text      string          `json:"text,omitempty"`
	Kind      string          `json:"kind,omitempty"`
	Params    json.RawMessage `json:"params,omitempty"`
	Child     string          `json:"child,omitempty"`
	ChildName string          `json:"child_name,omitempty"`
	RID       string          `json:"rid,omitempty"`
}

// SpawnGrant is the grant a spawn asks (internal/grant.Asked): a sandbox
// ref ("" the spawner's), the MCP server ids (nil the spawner's), a data
// policy and an outbox ("" the spawner's), and NoSpawn to withhold the
// spawn right. Asking looser than the spawner's gets the spawner's.
type SpawnGrant struct {
	Sandbox string   `json:"sandbox,omitempty"`
	MCP     []string `json:"mcp,omitempty"`
	Data    string   `json:"data,omitempty"`
	Outbox  string   `json:"outbox,omitempty"`
	NoSpawn bool     `json:"no_spawn,omitempty"`
}

// PlanOwnerOf is how SessionSummary.SpawnedBy and the plan-owner control
// name the person as a plan's originator.
const PlanOwnerOf = "you"

// PeerReply answers a PeerRequest. Error is set when it failed. For "list",
// Sessions; for "msg", ID and Name are the target's, and Busy and Started
// are what dund saw at delivery: the target was in a turn (it reads the
// message in it), or idle and woken (a turn starts there). For a
// "plan_spawn" with a Subject, Started: this call spawned it (false: the
// open child was found).
type PeerReply struct {
	RID      string        `json:"rid"`
	Error    string        `json:"error,omitempty"`
	Sessions []PeerSession `json:"sessions,omitempty"`
	ID       string        `json:"id,omitempty"`
	Name     string        `json:"name,omitempty"`
	Busy     bool          `json:"busy,omitempty"`
	Started  bool          `json:"started,omitempty"`
	// Queued: the target was idle and would have been woken, but an upgrade
	// is pending: it holds the message and reads it after the restart.
	Queued bool `json:"queued,omitempty"`
	// Unwoken: wake was asked and dund did not give it (a pair's hourly
	// wakes used, or a reply that would ping-pong), and why. Delivered.
	Unwoken string       `json:"unwoken,omitempty"`
	Sched   *SchedReply  `json:"sched,omitempty"`
	OAuth   *OAuthResult `json:"oauth,omitempty"`
	Share   *McpShareRep `json:"share,omitempty"`
	// Sent is, for "plan_spawn", dund's word on the owner's run (queued,
	// its budget).
	Sent string `json:"sent,omitempty"`
	// Graph is, for "plan_refs", the plan with its needs on other plans
	// resolved (the taskgraph graph as JSON).
	Graph json.RawMessage `json:"graph,omitempty"`
	// Proposal is, for "proposal_status", the host's record of it.
	Proposal *ProposalStatus `json:"proposal,omitempty"`
	// Yours is, for "your_asks", the items added or changed (or listed).
	Yours []YourAsk `json:"yours,omitempty"`
	// Query is, for "query", what the address reached.
	Query *QueryResult `json:"query,omitempty"`
	// Asked is the ask plan_ask kept, as kept: its id and whom it waits
	// on (StepAsk.To); Asks the record for Op "ask_record".
	Asked *StepAsk   `json:"asked,omitempty"`
	Asks  *AskRecord `json:"asks,omitempty"`
	// Spent is, for "tree_spend", the reported spend in USD of every
	// session under the asking one by SpawnedBy; nil none reported.
	Spent *float64 `json:"spent,omitempty"`
	// Move is, for "move_ask", dund's verdict on the move (ModelAllow,
	// ModelRefused, ModelWait), ID the model ask; Sent, after a deny, the
	// person's own words.
	Move string `json:"move,omitempty"`
}

// ModelMove is a spawn's move to another model, as the engine asks dund
// (peer op "move_ask"). Asker is what spawns: "step:<id>", or
// "brief:<hash of the brief>". From and To are the models (provider/model);
// Question and Why are the ask's words, the engine's. Fingerprint is
// dund's, on the ask it keeps (StepAsk.Move).
type ModelMove struct {
	Fingerprint string `json:"fingerprint,omitempty"`
	Asker       string `json:"asker"`
	From        string `json:"from"`
	To          string `json:"to"`
	Question    string `json:"question"`
	Why         string `json:"why,omitempty"`
	// FromName and ToName are the models in words ("big on local"), for
	// the ask's options; "" From and To.
	FromName string `json:"from_name,omitempty"`
	ToName   string `json:"to_name,omitempty"`
	// Stopped is dund's, on the ask it keeps: the person pressed Stop in
	// the session after the spawn asked, so the answer starts no turn.
	Stopped bool `json:"stopped,omitempty"`
}

// dund's verdicts on a ModelMove (PeerReply.Move).
const (
	ModelAllow   = "allow" // the person allowed it: once (spent now) or for the session
	ModelRefused = "deny"  // the person said no to this move
	ModelWait    = "wait"  // the ask is open (PeerReply.ID): wait for the model-answer control
)

// ModelAnswer is dund's control "model-answer" to the engine: the person
// answered model ask Ask, for the move Asker From→To, with Choice (a
// Model* option) and Note. Quiet: the person pressed Stop after the spawn
// asked: the model is told at its next turn, and no turn starts.
type ModelAnswer struct {
	Ask    string `json:"ask"`
	Asker  string `json:"asker"`
	From   string `json:"from"`
	To     string `json:"to"`
	Choice string `json:"choice"`
	Note   string `json:"note,omitempty"`
	Quiet  bool   `json:"quiet,omitempty"`
}

// McpShareReq asks dund's gateway for a shared server's endpoint: Request
// is harness.ShareRequest as JSON (the resolved spec, the instance, the agent
// number). For "mcp_release", Release is the bearer given back.
type McpShareReq struct {
	Request string `json:"request,omitempty"`
	Release string `json:"release,omitempty"`
}

// McpShareRep is the endpoint: its URL, this client's bearer, and the
// upstream's key, which McpNotify names.
type McpShareRep struct {
	URL    string `json:"url"`
	Bearer string `json:"bearer"`
	Key    string `json:"key"`
}

// McpNotify is a notification a shared upstream sent (notifications/*),
// for every engine attached to it: the engine hands it to the servers it
// reaches through Key as if each had sent it.
type McpNotify struct {
	Key    string         `json:"key"`
	Method string         `json:"method"`
	Params map[string]any `json:"params,omitempty"`
}

// OAuthReq asks dund for an OAuth server's token (Op "token"), for one
// after a login if it has none ("ensure"), for a new one because the
// server refused the last ("unauthorized"), or to log in, log out or say
// the login's state ("login", "logout", "status"). Spec is the server's
// oauth block as oauth.Spec, its client secret resolved. A login's URL
// goes to the asking session as an mcp_login event.
type OAuthReq struct {
	Op  string `json:"op"`
	ID  string `json:"id"`
	URL string `json:"url"`
	WWW string `json:"www,omitempty"` // the 401's WWW-Authenticate
	// Rejected is, for "unauthorized", the Authorization the server
	// refused; dund refreshes only when it is still dund's current one.
	Rejected string `json:"rejected,omitempty"`
	Spec     string `json:"spec"` // JSON
}

// OAuthResult answers an OAuthReq: the Authorization header value ("" for
// none), the login's state as oauth.Status, and for "logout" whether a
// token was revoked.
type OAuthResult struct {
	Authorization string `json:"authorization,omitempty"`
	Status        string `json:"status,omitempty"` // JSON
	Revoked       bool   `json:"revoked,omitempty"`
	Error         string `json:"error,omitempty"`
}

// OAuthCmd is OAuthReq from a client of dund's socket: `dun oauth token`,
// which prints an OAuth server's bearer. Session, when
// set, is where a login's URL is shown.
type OAuthCmd struct {
	OAuthReq
}

// PeerSession is one live session, as dun_list shows it. Name is its
// address beside the id: "<folder>:<hhmmss>" — the workspace's folder (with
// parent folders when two listed workspaces share one) and the time part of
// the id — or the id itself when that is still ambiguous. State is "idle" or
// "busy"; Task is the session's status or goal, else its last user message,
// clipped. You marks the requester's own session.
type PeerSession struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Workspace string `json:"workspace"`
	Branch    string `json:"branch,omitempty"`
	// Worktree is the dun worktree the session works in, on Branch; empty
	// when it works in place. Name is always the source workspace's.
	Worktree string `json:"worktree,omitempty"`
	State    string `json:"state"`
	Attached int    `json:"attached"`
	Task     string `json:"task,omitempty"`
	You      bool   `json:"you,omitempty"`
	// LastActive is as SessionSummary's (RFC3339, UTC; "" unknown).
	LastActive string `json:"last_active,omitempty"`
	// Shared: another principal owns it and shared it with the asker
	// (a member). `dunctl sessions` lists only the asker's own.
	Shared bool `json:"shared,omitempty"`
	// SpawnedBy is the session that spawned it (SessionSummary's), "" a
	// root: `dunctl agent ls` and `dunctl session parent` read it.
	SpawnedBy string `json:"spawned_by,omitempty"`
}

// PeerMsg is a message from another agent, delivered by dund. From is the
// sender's address (a session's id, a sub-agent's <id>.<n>, a listener's
// msg:<name>): the receiver replies to it. Wake: start a turn if the
// session is idle; otherwise it waits for the next turn. dund sends it on
// a sub-agent's parent's engine with the sub-agent's session id.
type PeerMsg struct {
	From     string `json:"from"`
	FromName string `json:"from_name"`
	Text     string `json:"text"`
	Wake     bool   `json:"wake,omitempty"`
	// Human: a person sent it (`dun msg` from a shell), not another
	// session's agent. Its wake is not held by an upgrade (UpgradeHold).
	Human bool `json:"human,omitempty"`
	// Step is a step's child's settle report (6d; dund briefchild.go): the
	// receiver's step it works, its last reply and its run. The receiver
	// joins it instead of reading Text (which says the same in words, for
	// an older engine).
	Step *StepReport `json:"step_report,omitempty"`
	// Reverses: the person's reversal of this session's decision (F13,
	// DecisionReverse), their words in Words. The receiver reads Text, which
	// says the same in words for an older engine.
	Reverses *DecisionRef `json:"reverses,omitempty"`
}

// StepReport is a step's child's turn end, as dund sends it to the
// spawner: Step is the spawner's step id, Reply the child's last reply
// (its report), Run what its engine counted (nil: an engine before 6d).
// Ended is how a turn that brought no report ended ("its turn failed:
// <error>", Reply ""); "" for a turn that ended on its own.
type StepReport struct {
	Step  string   `json:"step"`
	Reply string   `json:"reply"`
	Run   *StepRun `json:"run,omitempty"`
	Ended string   `json:"ended,omitempty"`
}

// ServersChanged tells an engine that another session of its owner wrote the
// global server file (~/.dun/mcp.json): an on/off, a mode, a tool switch, a
// server added or removed. The engine sends a PeerRequest with Op "servers"
// after the write; dund forwards this to the owner's other loaded sessions. An
// idle one re-reads its servers now; a busy one does at its next turn, as it
// would anyway (USER 2026-10-28: a global mode change reaches every session).
type ServersChanged struct{}
