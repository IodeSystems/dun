package proto

import (
	"encoding/json"
	"time"
)

// The host's model (docs/model.md; docs/product.md "Primitives" and
// "Phase 0, step by step"): every chat, task and artifact of one host as
// records, each with an id, an owner, a version and who changed it last,
// served from one read and kept current by deltas. dund keeps it
// (internal/hostmodel builds it; internal/dund/model.go serves it); the
// gateway serves it to the desk (/model) and pushes its deltas (_dun/model).
//
// A record is an envelope (Record) around a body drawn by its type and
// kind. The envelope is what every reader understands; the body is what a
// reader that knows the kind draws. A type or kind a reader does not know
// decodes and is passed through whole (Body stays raw JSON), so a newer
// host's records reach an older desk, which draws them as plain artifacts,
// and a store applying them never drops one.

func init() {
	command[ModelGet]("model_get")
	event[ModelReply]("model")
	command[ModelSubscribe]("model_subscribe")
	command[ModelPut]("model_put")
}

// ModelSchema is the version of the records' shapes (Record, and the
// bodies below). It is not the protocol's Version: a new field, type or
// kind is no bump (a reader passes through what it does not know); a field
// renamed, removed or retyped is one, and the reader of another schema
// reads the snapshot again rather than misread a delta.
const ModelSchema = 1

// The record types (Record.Type): the primitives that are records. A List
// is a filter and an order over them, not a record; the status light is a
// chat's Light.
const (
	RecChat     = "chat"
	RecTask     = "task"
	RecArtifact = "artifact"
)

// The artifact kinds (Record.Kind of an artifact). Open: a kind not here
// is drawn as a plain artifact, never refused.
const (
	ArtFile     = "file"
	ArtDocument = "document"
	ArtPlan     = "plan"
	ArtBrief    = "brief"
	ArtQuestion = "question"
	// ArtRequest is one of the person's asks to an agent (Your asks,
	// proto.YourAsk): what they asked, and how it stands.
	ArtRequest = "request"
)

// Principal is who owns a record or made a change: a person or an agent,
// never a bare string, so another person or a non-dun agent can be one
// later without a new shape. ID is the person's principal as the host
// knows it ("unix:1000", PersonYou when the host does not say which), or
// the agent's chat's record id; Host is the host that knows it ("" the
// record's own); Name how to say it.
type Principal struct {
	Kind string `json:"kind"` // PrincipalPerson or PrincipalAgent
	ID   string `json:"id"`
	Host string `json:"host,omitempty"`
	Name string `json:"name,omitempty"`
}

const (
	PrincipalPerson = "person"
	PrincipalAgent  = "agent"
	// PersonYou is the person the host serves, when it does not say which.
	PersonYou = "you"
)

// PersonPrincipal is the person p; AgentPrincipal the agent whose chat is chat.
func PersonPrincipal(p string) Principal   { return Principal{Kind: PrincipalPerson, ID: p} }
func AgentPrincipal(chat string) Principal { return Principal{Kind: PrincipalAgent, ID: chat} }
func (p Principal) IsZero() bool           { return p.Kind == "" && p.ID == "" }
func (p Principal) IsPerson() bool         { return p.Kind == PrincipalPerson }

// Ref names another record: its id, and its host when that is not the
// referring record's own ("" the same host).
type Ref struct {
	Host string `json:"host,omitempty"`
	ID   string `json:"id"`
}

// GlobalID is a record's id across hosts: "<host>/<id>". A model is
// served per host with Host "" (dund does not name itself); whoever serves
// it further stamps its name (the gateway), and a reader of many hosts
// keys by it, so two hosts' records never meet under one id.
func GlobalID(host, id string) string { return host + "/" + id }

// Record is one record of the model. ID is unique within its host and
// never reused for another record; Version counts its changes from 1, and a
// version once published is never changed (a change is the next version,
// with its By and At). Source is the adapter it came from ("dund",
// "gateway", later aw4): records of two sources never share an id.
//
// Body is the type's and kind's own fields, raw: Chat(), Task(),
// ArtifactBody(), Plan() and Question() decode it. A reader keeps Body as it came and
// sends it on as it came, whatever it knows of it.
type Record struct {
	ID      string          `json:"id"`
	Host    string          `json:"host,omitempty"`
	Type    string          `json:"type"`
	Kind    string          `json:"kind,omitempty"`
	Version int             `json:"version"`
	Owner   Principal       `json:"owner"`
	By      Principal       `json:"by"`
	At      time.Time       `json:"at"`
	Source  string          `json:"source,omitempty"`
	Body    json.RawMessage `json:"body,omitempty"`
	// Access is who may see and change it: none yet (the host's person
	// only); the slot is here so sharing is no new shape (docs/model.md).
	Access []Principal `json:"access,omitempty"`
	// State is how far the record holds (docs/model.md "Pending and
	// loading"): "" confirmed, RecPending (asked for, its owner has not
	// confirmed it yet: Pending says what and by whom), RecFailed (asked
	// for and refused: Pending.Error says why; asking again retries it) or
	// RecLoading (known to exist, its content not in yet: drawn in its
	// shape, never as empty or done). A reader that meets another word
	// draws the record as confirmed.
	State string `json:"state,omitempty"`
	// Pending is the change asked for while State is pending or failed.
	Pending *Pending `json:"pending,omitempty"`
}

// The record states (Record.State); "" is confirmed.
const (
	RecPending = "pending"
	RecFailed  = "failed"
	RecLoading = "loading"
)

// Pending is a change asked for and not confirmed yet: what kind
// (PendAnswer …), in a few words, by whom and when, the command as asked
// (so any reader can ask again: a retry), and, failed, why.
type Pending struct {
	Kind  string          `json:"kind"`
	What  string          `json:"what,omitempty"`
	By    Principal       `json:"by"`
	At    time.Time       `json:"at"`
	Op    json.RawMessage `json:"op,omitempty"`
	Error string          `json:"error,omitempty"`
}

// The kinds of change a record can be pending on (Pending.Kind). Open: a
// reader that meets another draws "pending" with What.
const (
	PendAnswer   = "answer"   // a question answered (PlanAnswer: Op is it)
	PendWithdraw = "withdraw" // a proposal withdrawn (ProposalWithdraw)
	PendYours    = "yours"    // one of the person's asks changed (YourAsks)
	PendRename   = "rename"   // a chat renamed
)

// Settled is whether r is confirmed: no state, or one this build does not
// know (drawn as confirmed).
func (r Record) Settled() bool {
	switch r.State {
	case RecPending, RecFailed, RecLoading:
		return false
	}
	return true
}

// Known is whether this build knows r's type and kind: one it does not is
// passed through and drawn as a plain artifact.
func (r Record) Known() bool {
	switch r.Type {
	case RecChat, RecTask:
		return true
	case RecArtifact:
		switch r.Kind {
		case ArtFile, ArtDocument, ArtPlan, ArtBrief, ArtQuestion, ArtRequest:
			return true
		}
	}
	return false
}

func decodeBody[T any](r Record) (*T, error) {
	var v T
	if len(r.Body) == 0 {
		return &v, nil
	}
	if err := json.Unmarshal(r.Body, &v); err != nil {
		return nil, err
	}
	return &v, nil
}

// RecordBody is v as a record's body.
func RecordBody(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err) // the bodies here always marshal
	}
	return b
}

func (r Record) Chat() (*Chat, error)                 { return decodeBody[Chat](r) }
func (r Record) Task() (*Task, error)                 { return decodeBody[Task](r) }
func (r Record) ArtifactBody() (*ArtifactBody, error) { return decodeBody[ArtifactBody](r) }
func (r Record) Plan() (*PlanBody, error)             { return decodeBody[PlanBody](r) }
func (r Record) Question() (*Question, error)         { return decodeBody[Question](r) }

// Chat is a conversation with one agent (the Chat primitive): a session.
// Its id is the session's id on its host. Parent is the chat that started
// it (its row's SpawnedBy): the chats with no parent are the asks. Open is
// how the gateway opens it (its agent and its session id there, when not
// the record's id).
type Chat struct {
	Title  string `json:"title,omitempty"`
	Words  string `json:"words,omitempty"` // its first message's start
	Last   string `json:"last,omitempty"`  // its last message's start
	Cwd    string `json:"cwd"`
	Agent  string `json:"agent,omitempty"`
	OpenID string `json:"open_id,omitempty"`
	Parent *Ref   `json:"parent,omitempty"`
	// Spawned: it has an engine of its own (not an in-process sub-agent).
	// Rollback (6g): written by hostmodel on every child chat for a desk
	// of v0.26.x, which tells a sub-agent from a plan owner by it
	// (model/asks.ts rowOf). This build's desk reads Parent alone. Goes
	// after v0.27.x.
	Spawned bool `json:"spawned,omitempty"`
	// Plan is its plan artifact's id ("" none).
	Plan  string `json:"plan,omitempty"`
	Light Light  `json:"light"`
	// Ask is set on an ask's chat (a root): the ask as Lists show it.
	Ask      *AskView    `json:"ask,omitempty"`
	Updated  time.Time   `json:"updated,omitzero"`
	Archived *ChatClosed `json:"archived,omitempty"`
	// The side bar's facts (docs/dun-acp.md "The side bar's data"), the
	// gateway source's. Attached: the gateway has the session attached
	// (its agent's process runs it through the gateway), and Cost, Line,
	// Activity and Next are what the gateway knows of it now: one absent
	// is none (a loop stopped: no Next). Not attached: the four are
	// absent, and say nothing (the gateway's /sessions row has what the
	// log's end says).
	Attached bool      `json:"attached,omitempty"`
	Cost     *ChatCost `json:"cost,omitempty"`
	Line     string    `json:"line,omitempty"`     // the last tool call's title_for_user (else its title), on one line
	Activity string    `json:"activity,omitempty"` // waiting, working, plan-working, scheduled, done, your-turn, stopped
	Next     *Firing   `json:"next,omitempty"`
	// Loops are its loops and scheduled messages, the gateway's and
	// dund's, soonest first, the idle ones last; on any chat a loop names,
	// attached or not. Every chat's Loops together are the host's.
	Loops []ChatLoop `json:"loops,omitempty"`
}

// ChatCost is a session's spend so far: its last usage_update's cost.
// Estimate: the agent priced it itself (the cost's _meta.estimate, dun's).
type ChatCost struct {
	Amount   float64 `json:"amount"`
	Currency string  `json:"currency,omitempty"`
	Estimate bool    `json:"estimate,omitempty"`
}

// Firing is a session's next scheduled firing, or a loop's. At is when;
// zero with Idle: a self-paced loop that fires when the session's turn
// ends, or an idle loop that fires when it goes quiet. Every is the pace:
// "5m", "self", "cron <expr>", "idle [after]"; "" for a message scheduled
// once. Gate is the command that must exit 0 first. From says whose:
// "gateway" (dun_loop) or "dund" (/loop and /schedule, dund's scheduler).
type Firing struct {
	From   string    `json:"from"`
	At     time.Time `json:"at,omitzero"`
	Idle   bool      `json:"idle,omitempty"`
	Every  string    `json:"every,omitempty"`
	Gate   string    `json:"gate,omitempty"`
	Prompt string    `json:"prompt,omitempty"`
}

// ChatLoop is one loop or scheduled message of a chat: its firing, dund's
// entry id and the session's name there for one of dund's, runs so far,
// and for a gateway loop with a count the firings left.
type ChatLoop struct {
	Firing
	ID   int    `json:"id,omitempty"`
	Name string `json:"name,omitempty"`
	Runs int    `json:"runs,omitempty"`
	Left int    `json:"left,omitempty"`
}

// ChatClosed is a chat closed by the person: why, a note, when.
type ChatClosed struct {
	Reason string    `json:"reason,omitempty"`
	Note   string    `json:"note,omitempty"`
	At     time.Time `json:"at,omitzero"`
}

// Light is the status light's inputs (docs/product.md "The status light"):
// the chat's own run (the ring), its sub-agents' (the centre dot), and how
// it stands (the colour). Each is a word from the sets below; a reader that
// meets another word draws it as idle.
type Light struct {
	Run     string `json:"run"`               // RunWorking, RunAsking, RunIdle, RunStopped
	Subs    string `json:"subs,omitempty"`    // "" none; RunWorking, RunIdle
	Outcome string `json:"outcome,omitempty"` // "" none; OutDone, OutFailed, OutBlockedYou, OutBlockedOther
}

const (
	RunWorking = "working"
	RunAsking  = "asking" // a question or a permission waits on the person, mid-turn
	RunIdle    = "idle"
	RunStopped = "stopped" // its last turn ended short (an error, a cancel)

	OutDone         = "done"
	OutFailed       = "failed"
	OutBlockedYou   = "blocked-you"
	OutBlockedOther = "blocked-other"
)

// AskView is an ask as its List shows it, decided on the host (the desk
// derives nothing): its state, its one line of signal, what it needs in a
// few words, the records that wait on the person (questions and tasks, in
// order), and its tree, every chat under it, the root first.
type AskView struct {
	State  string   `json:"state"` // AskNeeds, AskWorking, AskPlanning, AskDone
	Signal string   `json:"signal,omitempty"`
	Need   string   `json:"need,omitempty"`
	Needs  []string `json:"needs,omitempty"`
	Tree   []string `json:"tree"`
	// Waits are the chats it started that keep it from Done, by id: a
	// child whose normal-priority work is open, or whose subproject's
	// outcome is not done (phase e).
	Waits []string `json:"waits,omitempty"`
}

const (
	AskNeeds    = "needs"
	AskWorking  = "working"
	AskPlanning = "planning"
	AskDone     = "done"
)

// Task is a DAG node (the Task primitive): one step of a plan. Its id is
// "<plan's chat>#<step>"; Owner on the record is who works it (the person
// when it waits on them). Mark is how it stands for the person: done,
// doing, you (waits on them), other, todo, dropped.
type Task struct {
	Plan      string   `json:"plan"` // its plan artifact's id
	Step      string   `json:"step"`
	Title     string   `json:"title"`
	Status    string   `json:"status"`
	Mark      string   `json:"mark"`
	DoneWhen  string   `json:"done_when,omitempty"`
	Needs     []string `json:"needs,omitempty"`
	XNeeds    []string `json:"xneeds,omitempty"` // "<session>#<step>"
	BlockedBy string   `json:"blocked_by,omitempty"`
	Owner     string   `json:"owner,omitempty"` // the plan's owner line, as written
	// Worker is the chat that works it ("" the plan's own).
	Worker string   `json:"worker,omitempty"`
	Files  []string `json:"files,omitempty"`
	Result string   `json:"result,omitempty"`
	// Started and BoxAt are a running task's clock: when it started
	// running and when its time box ends (RFC3339; "" not running). The
	// desk shows its time against its box from these, nothing derived.
	Started string `json:"started,omitempty"`
	BoxAt   string `json:"box_at,omitempty"`
	// Priority is "low" for a step of low priority ("" normal), From the
	// person's message it came from: the low-priority list is every open
	// task of priority low, across every plan (docs/product.md "Low
	// priority, for what comes up on the way").
	Priority string `json:"priority,omitempty"`
	From     string `json:"from,omitempty"`
	// Step is the plan's own step, whole, for the panes that draw it today.
	Source *OpenPlanStep `json:"source,omitempty"`
}

// ArtifactBody is the body of an artifact the model knows only as a thing to
// open: a file, a document, a brief. Its owner (on the record) is the
// agent in charge of it, chattable through Chat.
type ArtifactBody struct {
	Title string `json:"title"`
	Ref   string `json:"ref,omitempty"` // a file's absolute path, a link
	Chat  string `json:"chat,omitempty"`
	Task  string `json:"task,omitempty"` // the task that made it
	Text  string `json:"text,omitempty"`
}

// RequestBody is a request artifact's body: one of the person's asks to
// an agent, its words, the chat it was asked in, how it stands (State:
// proto.YoursHeard …), and Waiting, what it waits on the person for ("" not
// waiting).
type RequestBody struct {
	Title   string   `json:"title"`
	Chat    string   `json:"chat"`
	State   string   `json:"state"`
	Waiting string   `json:"waiting,omitempty"`
	Source  *YourAsk `json:"source,omitempty"`
}

// PlanBody is a plan artifact's body: the chat whose plan it is, its goal,
// its tasks (ids, in the plan's order) and how far it is.
type PlanBody struct {
	Chat     string   `json:"chat"`
	Goal     string   `json:"goal,omitempty"`
	Tasks    []string `json:"tasks"`
	Closed   int      `json:"closed"`
	Total    int      `json:"total"`         // its steps but the open low-priority ones
	Low      int      `json:"low,omitempty"` // its open low-priority steps, counted apart
	Finished bool     `json:"finished,omitempty"`
	Queued   bool     `json:"queued,omitempty"`
	Paused   string   `json:"paused,omitempty"`
	// Source is the listing's plan, whole, for the panes that draw it today.
	Source *OpenPlan `json:"source,omitempty"`
}

// Question is a question or a decision put to the person (docs/product.md
// "What waits on the person"): an artifact of kind question, owned by the
// agent that asked it. Its body is one of Options, Fields or Calls, by
// what it needs; Answers keeps every answer, in order.
type Question struct {
	Title string `json:"title"`
	Size  string `json:"size"`  // SizeDirection … SizeDecided
	State string `json:"state"` // QOpen, QAnswered, QDecided, QProvisional, QWithdrawn
	// Asking is the message that asked it: its chat, and the message there
	// ("" not known: the chat is the link).
	Asking  MessageRef `json:"asking"`
	Task    string     `json:"task,omitempty"` // the task it blocks or decides
	Context string     `json:"context,omitempty"`
	// Recommend is the option, value or call recommended.
	Recommend string    `json:"recommend,omitempty"`
	Options   []QOption `json:"options,omitempty"`
	Fields    []QField  `json:"fields,omitempty"`
	Calls     []QCall   `json:"calls,omitempty"`
	Answers   []QAnswer `json:"answers,omitempty"`
	Need      string    `json:"need,omitempty"` // what it needs, in a few words: approve, answer, review 3 items
	// Ask is the step ask it is today, whole, for the panes that answer it
	// (AskCard, the choice bar) until phase 4 draws questions themselves.
	Ask *StepAsk `json:"ask,omitempty"`
	// Live is a request a running turn waits on (a permission, a form),
	// the gateway's: its method, and its row as the gateway lists it.
	Live    string          `json:"live,omitempty"`
	LiveRow json.RawMessage `json:"live_row,omitempty"`
}

// The sizes (Question.Size): how much attention it deserves.
const (
	SizeDirection = "direction"
	SizeReview    = "review"
	SizeInput     = "input"
	SizeDetails   = "details"
	SizeQuick     = "quick"
	SizeDecided   = "decided"
)

// The states (Question.State). QWithdrawn: taken back by who asked, with
// no answer (a withdrawn or dropped proposal).
const (
	QOpen        = "open"
	QAnswered    = "answered"
	QDecided     = "decided"
	QProvisional = "provisional"
	QWithdrawn   = "withdrawn"
)

// MessageRef is one message of a chat: the chat's record id, and the
// message's id there ("" the chat as a whole).
type MessageRef struct {
	Chat    string `json:"chat"`
	Message string `json:"message,omitempty"`
}

// QOption is one option of a Direction or a Review.
type QOption struct {
	Label      string   `json:"label"`
	Detail     string   `json:"detail,omitempty"`
	Pros       []string `json:"pros,omitempty"`
	Cons       []string `json:"cons,omitempty"`
	Risks      []string `json:"risks,omitempty"`
	Confidence string   `json:"confidence,omitempty"` // high, medium, low
	Impact     string   `json:"impact,omitempty"`     // what follows: the tasks it adds, changes or drops
}

// QField is one field of a Details question: the proposed value, why, and
// whether the person has answered it. Secret: never shown to a model or
// logged (docs/product.md "Known future").
type QField struct {
	Name     string `json:"name"`
	Label    string `json:"label,omitempty"`
	Value    string `json:"value,omitempty"`
	Why      string `json:"why,omitempty"`
	Answered bool   `json:"answered,omitempty"`
	Secret   bool   `json:"secret,omitempty"`
}

// QCall is one small call of a Quick calls question.
type QCall struct {
	Text      string `json:"text"`
	Recommend string `json:"recommend,omitempty"`
	Answer    string `json:"answer,omitempty"`
}

// QAnswer is one answer, as given: what, by whom, when. A reversal is the
// next answer; none is ever changed.
type QAnswer struct {
	Answer string    `json:"answer"`
	By     Principal `json:"by"`
	At     time.Time `json:"at"`
	Note   string    `json:"note,omitempty"`
}

// ---- the wire: reading the model, following it, and a source registering into it

// ModelGet asks for the model: a snapshot, or the deltas after Since when
// Epoch is the model's and it still keeps them (else a snapshot).
type ModelGet struct {
	Since uint64 `json:"since,omitempty"`
	Epoch string `json:"model_epoch,omitempty"`
}

// ModelReply answers ModelGet and opens a ModelSubscribe. Snapshot: the
// records are every record (the reader replaces what it had); else Deltas
// are the changes after the asked seq, in order. Seq is the model's last.
type ModelReply struct {
	Schema   int          `json:"schema"`
	Epoch    string       `json:"model_epoch"`
	Seq      uint64       `json:"model_seq"`
	Snapshot bool         `json:"snapshot,omitempty"`
	Records  []Record     `json:"records,omitempty"`
	Deltas   []ModelDelta `json:"deltas,omitempty"`
	// ReadsFactsOnly: this model derives ModelSession.FactsOnly (a chat
	// record, no ask) and the side bar's facts on a chat (Chat.Attached,
	// Loops). Set on every reply of a dund that does; an older one leaves
	// it unset, and a source sends it no FactsOnly row (the gateway:
	// docs/dun-acp.md "The side bar's data").
	ReadsFactsOnly bool `json:"reads_facts_only,omitempty"`
}

// ModelSubscribe follows the model on this connection: a ModelReply (as
// to ModelGet, its re the command's cid), then a ModelReply with the
// Deltas of each change as it is made (no re): one derivation's deltas
// come in one reply, so a reader applies them together and never draws
// half a change. A subscriber that falls behind is dropped (an ack with
// the error, no re); it subscribes again after its last seq.
type ModelSubscribe struct {
	Since uint64 `json:"since,omitempty"`
	Epoch string `json:"model_epoch,omitempty"`
}

// ModelDelta is one change: the record put (a new one, or its next
// version), or Gone, the id of a record that no longer is. Seq numbers the
// model's changes from 1 with no gap, in Epoch; a reader applies only the
// one after its last, and on a gap or another epoch reads a snapshot.
type ModelDelta struct {
	Epoch  string  `json:"model_epoch"`
	Seq    uint64  `json:"model_seq"`
	Put    *Record `json:"put,omitempty"`
	Gone   string  `json:"gone,omitempty"`
	Schema int     `json:"schema,omitempty"`
}

// ModelPut registers a source's input into the host's model, replacing
// what that source said before (the gateway's own tasks, its view of the
// sessions it holds: internal/acpgw/model.go). The host derives the
// records from every source's input together; it acks.
type ModelPut struct {
	Source string     `json:"source"`
	Input  ModelInput `json:"input"`
}

// ModelInput is what a source knows, in the listing shapes the host
// already speaks: its sessions, its plans and asks (as PlanListing), the
// person's asks (YourAsk). A source adapter fills it; nothing in it
// assumes a dun engine.
type ModelInput struct {
	Sessions []ModelSession `json:"sessions,omitempty"`
	Listing  PlanListing    `json:"listing"`
	Yours    []YourAsk      `json:"yours,omitempty"`
	// Live are the requests a running turn waits on (a permission, a
	// form): the gateway's, of the sessions it holds.
	Live []ModelLive `json:"live,omitempty"`
	// Agent is the agent a session with none is opened with (the
	// gateway's dun agent).
	Agent string `json:"agent,omitempty"`
	// Loops are the host's loops and scheduled messages, each by its
	// session's id: the gateway's. A loop whose session no listing names
	// comes with a FactsOnly row of that session, so it is on a chat.
	Loops []ModelLoop `json:"loops,omitempty"`
}

// ModelLoop is one loop of session Session's (Chat.Loops).
type ModelLoop struct {
	Session string `json:"session"`
	ChatLoop
}

// ModelLive is one request a running turn waits on: its id, its session,
// the ACP method (session/request_permission, elicitation/create) and its
// question in a line.
type ModelLive struct {
	ID       string `json:"id"`
	Session  string `json:"session"`
	Method   string `json:"method"`
	Question string `json:"question,omitempty"`
	// Row is the gateway's row of it, whole, for the panes that answer it
	// today (the desk's live ask card).
	Row json.RawMessage `json:"row,omitempty"`
}

// ModelSession is one session as a source knows it. A field "" is not
// known to this source: two sources' rows of one id merge, field by field,
// and the run state (State, AgentState) of the source that runs the
// session wins (Runs).
type ModelSession struct {
	ID        string `json:"id"`
	Agent     string `json:"agent,omitempty"`
	OpenID    string `json:"open_id,omitempty"`
	Workspace string `json:"workspace,omitempty"`
	Title     string `json:"title,omitempty"`
	Prompt    string `json:"prompt,omitempty"`
	Last      string `json:"last,omitempty"`
	// Runs: this source runs it, so its State is the truth.
	Runs     bool   `json:"runs,omitempty"`
	State    string `json:"state,omitempty"`    // SessionBusy, SessionAsking, SessionIdle
	Activity string `json:"activity,omitempty"` // the side bar's (waiting, working, done, stopped, …)
	// Attached: this source (the gateway) has the session attached, and
	// Cost, Line, Activity and Next are its current ones (Chat.Attached).
	Attached   bool      `json:"attached,omitempty"`
	Cost       *ChatCost `json:"cost,omitempty"`
	Line       string    `json:"line,omitempty"`
	Next       *Firing   `json:"next,omitempty"`
	AgentState string    `json:"agent_state,omitempty"` // a hosted sub-agent's, as its parent said it
	// SpawnedBy is the row's parent (SessionSummary.SpawnedBy), a hosted
	// sub-agent's too. A source older than it names a hosted one's only by
	// its id: hostmodel reads that through proto.ParseChildSession.
	SpawnedBy string      `json:"spawned_by,omitempty"`
	Updated   time.Time   `json:"updated,omitzero"`
	Archived  *ChatClosed `json:"archived,omitempty"`
	// Listed: not one of the host's asks (an agent's own list, a review).
	Listed bool `json:"listed,omitempty"`
	// FactsOnly: this source names the session only for the side bar's
	// facts (Attached) or a loop of it (ModelInput.Loops), because no
	// listing of its has it (a review, a log past the gateway's 200
	// newest). Unlike Listed, the session is a chat record; it is no ask
	// unless another source's row of it, not FactsOnly, makes it one.
	FactsOnly bool `json:"facts_only,omitempty"`
	// Starting: its engine is starting and has said nothing yet (the
	// source that runs it says so): its chat is loading.
	Starting bool `json:"starting,omitempty"`
	// Outcome is the state of the subproject this session was started for,
	// as its projects.json entry says it: OutcomeActive (none told yet),
	// OutcomeOpen, OutcomeBlocked (dun_project_status), OutcomeDone (told,
	// or the person's Done); "" when it was started for none, or by a
	// source from before (docs/notes/stream-children.md, phase e).
	Outcome string `json:"outcome,omitempty"`
	// Done: a child's work is over, as the source that runs it says it
	// (SessionSummary.Done). Its light's outcome is done (hostmodel lightOf).
	Done bool `json:"done,omitempty"`
}

// A subproject session's Outcome.
const (
	OutcomeActive  = "active"
	OutcomeOpen    = "open"
	OutcomeBlocked = "blocked"
	OutcomeDone    = "done"
)
