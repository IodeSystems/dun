package proto

import "encoding/json"

// Asks attached to a plan step (docs/sessions.md "Asks on plan steps"; aw4
// i_1ma0ssd3ea1nmnc05gctdc). `dunctl plan ask <step> "<question>"` blocks
// the step on the person and hands the ask to dund (peer op "plan_ask"),
// which keeps it, keyed by session and step, until the person answers it
// from a client (PlanAnswer) or it is cancelled: its step leaves [!]
// (closed, dropped, unblocked) or the session is forgotten. The call does
// not hold the turn: the session goes on with its other ready steps, and
// the answer reaches it as a message, which wakes an engine asleep.

func init() {
	command[PlanList]("plan_list")
	event[PlanListing]("plan_list")
	command[PlanAnswer]("plan_answer")
	event[PlanAnswered]("plan_answered")
	command[PlanFork]("plan_fork")
	event[PlanForked]("plan_forked")
}

// The kinds of a plan ask.
const (
	AskAnswer  = "answer"  // options, and the person's own words
	AskApprove = "approve" // a document to read: approve it, or ask for changes with a note
	AskChoose  = "choose"  // images side by side: pick one
	AskText    = "text"    // the person's words only
	AskOutbox  = "outbox"  // an outbox item: something that goes out as the person (approve, reject, discuss)
	AskClarify = "clarify" // an ambiguity: its readings, the one recommended, and whose call it is
)

// OutboxItem is what an outbox ask sends out (docs/sessions.md "The
// outbox"): a draft the system keeps (Mode "draft": its Link and its
// Version there) or a text with no draft (Mode "text": Text, sent as
// approved); To is where it goes, InReplyTo the original it answers (who
// and where, quoted).
type OutboxItem struct {
	Mode      string `json:"mode"`
	To        string `json:"to"`
	InReplyTo string `json:"in_reply_to,omitempty"`
	Link      string `json:"link,omitempty"`
	Version   string `json:"version,omitempty"`
	Text      string `json:"text,omitempty"`
}

// StepAskOption is one option of an answer ask: its label, as the answer
// names it, and its tradeoff.
type StepAskOption struct {
	Label  string `json:"label"`
	Detail string `json:"detail,omitempty"`
}

// StepAsk is one open ask on a plan step. The engine fills the question
// and its material; dund fills ID, Session and At as it keeps it.
//
// Doc is the document's path and DocText its text as it was when asked
// (what the person approves is what was shown, not a later edit); DocFormat
// is "markdown" or "text" (a mail draft, a plain file). Picks are the
// images' absolute paths, each in the session's folder or its plan dir
// (Roots): a client fetches them through its gateway, which serves only
// what is under Roots.
type StepAsk struct {
	ID        string          `json:"id"`
	Session   string          `json:"session"`
	Step      string          `json:"step"`
	StepTitle string          `json:"step_title,omitempty"`
	Goal      string          `json:"goal,omitempty"`
	Kind      string          `json:"kind"`
	Question  string          `json:"question"`
	Options   []StepAskOption `json:"options,omitempty"`
	Recommend string          `json:"recommend,omitempty"`
	Doc       string          `json:"doc,omitempty"`
	DocText   string          `json:"doc_text,omitempty"`
	DocFormat string          `json:"doc_format,omitempty"`
	Picks     []string        `json:"picks,omitempty"`
	Roots     []string        `json:"roots,omitempty"`
	At        string          `json:"at,omitempty"` // RFC3339, UTC
	// Why is the owner's reasoning: what it weighed, and what it recommends.
	Why string `json:"why,omitempty"`

	// The ask's discussion (PlanFork): Fork is the session forked from the
	// owner at the ask, Work the ask's working copy (that session's folder:
	// the document and the images, which the fork may revise). Rev counts
	// the revisions (0: as asked); with Rev > 0, DocText and Picks are the
	// working copy's, Original the document as asked and OriginalPicks the
	// images' names as asked. An answer is on the version shown.
	Fork          string   `json:"fork,omitempty"`
	Work          string   `json:"work,omitempty"`
	Rev           int      `json:"rev,omitempty"`
	Original      string   `json:"original,omitempty"`
	OriginalPicks []string `json:"original_picks,omitempty"`

	// Outbox: an outbox ask's item (Kind AskOutbox).
	Outbox *OutboxItem `json:"outbox,omitempty"`
	// A clarify ask's (Kind AskClarify; its readings are Options, each
	// Detail what it would do): whose call it is (findable, you,
	// requester, or a name), the owner's one line of why, and the original
	// request it is about (who and where, quoted).
	Decides    string `json:"decides,omitempty"`
	DecidesWhy string `json:"decides_why,omitempty"`
	InReplyTo  string `json:"in_reply_to,omitempty"`

	// Budget: dund's own ask, not the owner's: the plan's spend reached
	// its budget and the owner is paused (Step is BudgetStep). Its answer
	// is dund's to act on (add to the budget, stop the plan, or go on once).
	Budget bool `json:"budget,omitempty"`
}

// BudgetStep is the Step of a budget ask: no step of the plan, the plan
// itself.
const BudgetStep = "budget"

// PlanList asks dund, as a client, for the plans of the caller's
// sessions: every session whose plan has a step not closed, with its
// steps, who spawned it, and the open asks. dun-acp asks it for the desk's
// Plans and Asks (internal/acpgw/plans.go).
type PlanList struct{}

// PlanListing answers PlanList.
type PlanListing struct {
	Plans []OpenPlan `json:"plans"`
	Asks  []StepAsk  `json:"asks"`
}

// OpenPlan is one session's open plan: its goal, its steps, how many
// are closed (done or dropped), the open asks on it, and who spawned the
// session to own it (SessionSummary.SpawnedBy).
type OpenPlan struct {
	Session       string `json:"session"`
	Name          string `json:"name,omitempty"`
	Workspace     string `json:"workspace"`
	SpawnedBy     string `json:"spawned_by,omitempty"`
	SpawnedByName string `json:"spawned_by_name,omitempty"`
	// SpawnedByWorkspace is the originator session's folder, when dund has it.
	SpawnedByWorkspace string         `json:"spawned_by_workspace,omitempty"`
	Goal               string         `json:"goal,omitempty"`
	Closed             int            `json:"closed"`
	Total              int            `json:"total"`
	Asks               int            `json:"asks,omitempty"`
	Steps              []OpenPlanStep `json:"steps"`
	At                 string         `json:"at,omitempty"` // the plan's last change, RFC3339 UTC

	// Its owner's run (dund planslots.go): Queued, it waits for a running
	// slot (plans.running) or for another owner in its folder; Paused,
	// "budget" (its spend reached Budget: an ask is open) or "stopped"
	// (the person stopped it at its budget).
	Queued bool   `json:"queued,omitempty"`
	Paused string `json:"paused,omitempty"`
	// Its spend in USD, as the gateway reported it (nil: no cost reported
	// yet), against Budget (0: none). SpendUnknown: calls were made and
	// none reported a cost (a local model): the budget cannot trip.
	Spend        *float64 `json:"spend,omitempty"`
	SpendUnknown bool     `json:"spend_unknown,omitempty"`
	Budget       float64  `json:"budget,omitempty"`
	// WaitingOn is what the plan waits on in other plans: the title of the
	// first plan an open step needs a step of that is not done ("" none;
	// docs/sessions.md "Plans that need other plans").
	WaitingOn string `json:"waiting_on,omitempty"`
	// Tracked is its tracked steps (a step with track:, or a delegated
	// one), in the plan's order: what the overview lists of it.
	Tracked []TrackedStep `json:"tracked,omitempty"`
}

// The moves a tracked step waits on (TrackedStep.Move): whose it is now.
const (
	MoveYou       = "you"       // the person's: an ask, or blocked on them
	MoveSomeone   = "someone"   // blocked by someone named, or waiting on another plan
	MoveChecking  = "checking"  // a watch: on it, which dun runs and wakes the owner on
	MoveScheduled = "scheduled" // its worker has a message or a loop scheduled into it, and is idle
	MoveAgent     = "agent"     // an agent's to work: the plan's session, a child, or its owner
)

// TrackedStep is one tracked step as the overview lists it: its step (in
// the plan the row is), the title it is tracked under, its status, whose
// move it is ("" closed: done or dropped), who works it, and the tracked
// step it nests under.
//
// Worker is the session that works it: a delegated step's owner (dund's
// session id, or the gateway's owner-N), else the plan's own session.
// Child is the engine child that works it ("child 2", in Worker's
// session) when one does. Parent is the tracked step above it, as
// "<plan session>#<step>": in its plan, the nearest tracked step that
// needs it (directly or through steps not tracked); for a top one in a
// delegated step's owner's plan, that delegated step ("" none: the top of
// its session's tree).
type TrackedStep struct {
	Step   string `json:"step"`
	Title  string `json:"title"`
	Status string `json:"status"`
	Move   string `json:"move,omitempty"`
	Worker string `json:"worker,omitempty"`
	Child  string `json:"child,omitempty"`
	Parent string `json:"parent,omitempty"`
}

// OpenOpenPlanStep is a step as a plan's summary shows it. Ask is the kind of
// the open ask on it ("" none).
type OpenPlanStep struct {
	ID        string   `json:"id"`
	Title     string   `json:"title"`
	Status    string   `json:"status"` // todo, doing, done, blocked, dropped
	BlockedBy string   `json:"blocked_by,omitempty"`
	ReadyWhen string   `json:"ready_when,omitempty"`
	Reason    string   `json:"reason,omitempty"`
	Needs     []string `json:"needs,omitempty"`
	Owner     string   `json:"owner,omitempty"`
	Ask       string   `json:"ask,omitempty"`
	// What a full view of an ask shows beside it: the check, the body, the
	// files it may touch (as written), the report's path.
	DoneWhen string   `json:"done_when,omitempty"`
	Body     string   `json:"body,omitempty"`
	Files    []string `json:"files,omitempty"`
	Result   string   `json:"result,omitempty"`
	// XNeeds are its needs on other plans' steps ("<plan>#<step>").
	XNeeds []OpenPlanXNeed `json:"xneeds,omitempty"`
}

// OpenPlanXNeed is a step's need on another plan's step: that plan (a
// session id), its step, their titles, and the need's state (waiting,
// met, lost; "" not resolved).
type OpenPlanXNeed struct {
	Plan      string `json:"plan"`
	Step      string `json:"step"`
	Title     string `json:"title,omitempty"`
	StepTitle string `json:"step_title,omitempty"`
	State     string `json:"state,omitempty"`
}

// PlanAnswer is the person's answer to the open ask ID, from a client.
// By kind: answer, Choice (an option's label) or Note (their own words),
// or both; approve, Approve true (a Note optional); choose, Pick (an index
// into Picks), a Note optional; text, Note; outbox, Approve true; clarify,
// Choice (a reading) or Note (their own), or Ask (someone to ask: the
// requester, or a name). Any kind may be rejected instead: Reject (or
// Approve false), with a Note for the reason or none. dund records it on
// the step through the engine, sends the session the answer as a message
// (which wakes it), and the ask is gone.
type PlanAnswer struct {
	ID      string `json:"id"`
	Choice  string `json:"choice,omitempty"`
	Pick    *int   `json:"pick,omitempty"`
	Approve *bool  `json:"approve,omitempty"`
	Note    string `json:"note,omitempty"`
	// Reject: the person rejects it; Note is the reason ("" none: the
	// owner drops it or finds another way).
	Reject bool `json:"reject,omitempty"`
	// Ask: a clarify ask's route to someone: whom to ask (the requester's
	// name, or another's). The step is then blocked by them.
	Ask string `json:"ask,omitempty"`
	// An outbox approval's, set by the gateway that keeps it (acpgw
	// outbox.go): Item is the approved item's id, which the publishing
	// call carries; Text and Rev the text item's approved revision.
	Item string `json:"item,omitempty"`
	Text string `json:"text,omitempty"`
	Rev  int    `json:"rev,omitempty"`
	// Dry: say what the answer would send, send nothing (the fork's dunctl
	// plan answer shows it to the person to confirm first).
	Dry bool `json:"dry,omitempty"`
}

// PlanFork asks dund for the discussion of ask ID: a session forked from
// the owner's conversation at the moment of the ask, working in the ask's
// working copy. One per ask: asked again, the same session.
type PlanFork struct {
	ID string `json:"id"`
}

// PlanForked answers PlanFork.
type PlanForked struct {
	Session   string `json:"fork"` // "session" is the envelope's
	Name      string `json:"name,omitempty"`
	Workspace string `json:"workspace"`
}

// AskForkState is the fork's sidecar (<session>.askfork.json), written by
// dund before its engine starts: which ask it discusses, for whom. Its
// engine confines it (harness/askfork.go): bash runs only some dunctl
// verbs, writes stay in its folder (the working copy), and dunctl plan
// answer goes to the person to confirm.
type AskForkState struct {
	Ask   string `json:"ask"`
	Owner string `json:"owner"` // the owner session's id
	Step  string `json:"step"`
	Work  string `json:"work"`
}

// PlanAnswered answers PlanAnswer: the line the session was sent.
type PlanAnswered struct {
	Sent string `json:"sent"`
}

// PlanAnswerCtl is the control "plan-answer" dund sends the engine with
// an answer, ahead of the message that tells the model: the step it
// unblocks and the line it records in the step's body.
type PlanAnswerCtl struct {
	Step string `json:"step"`
	Line string `json:"line"`
	// BlockedBy: the step stays blocked, now by this one (a clarify asked
	// of someone), and ReadyWhen is what unblocks it.
	BlockedBy string `json:"blocked_by,omitempty"`
	ReadyWhen string `json:"ready_when,omitempty"`
}

// PlanXNeedCtl is the control "plan-xneed" the task layer sends a plan's
// engine when another plan's step its step needs moved (plansvc.XNeeds):
// the step, the need ("<plan>#<step>"), and the need's state now (met,
// with the other step's account in Why; lost, with what happened;
// waiting, reopened). The engine records it (planfile.ApplyX); a message
// that wakes the session follows, but for waiting from nothing.
type PlanXNeedCtl struct {
	Step      string `json:"step"`
	Ref       string `json:"ref"`
	Title     string `json:"title,omitempty"`
	StepTitle string `json:"step_title,omitempty"`
	State     string `json:"state"`
	Why       string `json:"why,omitempty"`
}

// PlanRefsReq is the operation of the peer op "plan_refs": the asking
// session's plan as it is to be kept, for dund to resolve its needs on
// other plans' steps (plansvc.XNeeds.Resolve). The reply's Graph is that
// plan with each need made the plan's id and each need's state set.
type PlanRefsReq struct {
	Graph json.RawMessage `json:"graph"`
}
