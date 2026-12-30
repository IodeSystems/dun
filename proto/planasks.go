package proto

import "encoding/json"

// Asks attached to a plan step (docs/sessions.md "Asks on plan steps"; aw4
// i_1ma0ssd3ea1nmnc05gctdc). An ask: on a step of the plan file blocks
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
	command[ProposalWithdraw]("proposal_withdraw")
	event[ProposalEdited]("proposal_edit")
}

// The kinds of an ask (docs/decisions.md "One ask"): three, whatever asks.
// Any kind may be rejected, with a reason or none.
const (
	AskChoose  = "choose"  // options (the person's own words too), or images side by side: pick one
	AskApprove = "approve" // a document to read, an action to allow, or a proposal (an artifact for a use): approve it, or reject it
	AskClarify = "clarify" // the person's words: an ambiguity's readings and whose call it is, or a plain question
	// AskModel is dund's own ask, not a session's: a spawn's move to a
	// costlier or unknown-price model, or one without ZDR (docs/dun-acp.md
	// "Model approvals (as built)"). Its options are ModelAllowOnce,
	// ModelAllowSession, ModelDeny; only the person answers it. A dund
	// before it drops it at load.
	AskModel = "model"
)

// A model ask's options (AskModel), as the person picks them.
const (
	ModelAllowOnce    = "Allow once"
	ModelAllowSession = "Allow for this session"
	ModelDeny         = "Deny"
)

// AskKind is kind in the three: the words of asks kept before 2026-12-17
// ("answer", options: a choose; "text", the person's words: a clarify
// with no readings) read as what they are now, so an old ask loads and
// answers. Anything else is kept as it is (and refused where it is
// checked).
func AskKind(kind string) string {
	switch kind {
	case "answer":
		return AskChoose
	case "text":
		return AskClarify
	}
	return kind
}

// Artifact is one of what a proposal asks approval of (docs/plan-format.md
// "Proposals"): a real draft, by its Link and its Version there (a PR's
// head sha, a page's version, a hash of a mail draft), or inline Text,
// with an optional Name and Mime, the text's MIME type ("text/markdown",
// "text/html", "text/plain"): how the desk shows it. One of Link and Text
// is set.
type Artifact struct {
	Name    string `json:"name,omitempty"`
	Link    string `json:"link,omitempty"`
	Version string `json:"version,omitempty"`
	Text    string `json:"text,omitempty"`
	Mime    string `json:"mime,omitempty"`
}

// Label is artifact i (0-based) of a proposal as a person reads it: its
// name, its link, or "text N".
func (a Artifact) Label(i int) string {
	switch {
	case a.Name != "":
		return a.Name
	case a.Link != "":
		return a.Link
	}
	return "text " + itoa(i+1)
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for ; n > 0; n /= 10 {
		b = append([]byte{byte('0' + n%10)}, b...)
	}
	return string(b)
}

// Proposed is the propose tool's answer: the proposal's id (its ask's)
// and its status, pending until the person answers; the answer arrives
// as a message, like any ask's.
type Proposed struct {
	ID     string `json:"id"`
	Status string `json:"status"`
	// Step is the proposal's step in the session's plan.
	Step string `json:"step,omitempty"`
	// To is the name of the session it waits on ("" the person): owner
	// first (StepAsk.To).
	To string `json:"to,omitempty"`
}

// A proposal's status (ProposalStatus): pending until the person
// answers; approved or rejected after; changed, approved but an artifact
// asked about is not one approved (changed since proposed); unknown, no
// proposal of the asking session has the id.
const (
	ProposalPending  = "pending"
	ProposalApproved = "approved"
	ProposalRejected = "rejected"
	ProposalChanged  = "changed"
	ProposalUnknown  = "unknown"
	// ProposalWithdrawn: its proposer, the proposer's parent or the person
	// withdrew it, with a reason; kept with its discussion, never erased
	// (docs/decisions.md "Correcting a proposal", Carl 2026-12-22).
	ProposalWithdrawn = "withdrawn"
	// ProposalDropped: its step was dropped (a plan import --replace, the
	// agent's own plan edit) while it waited, with no withdrawal.
	ProposalDropped = "dropped"
	// AskDecided: a question (not a proposal) whose asker closed its step
	// done with no answer from the person: decided for the person, its
	// account the decision, kept in the decision log and reversible by
	// replying in its chat (docs/product.md "What waits on the person").
	AskDecided = "decided"
	// AskAnswered: an ask the person (or the session it waited on)
	// answered, kept closed with its Answer (docs/asks.md "Closed asks").
	AskAnswered = "answered"
)

// AskAnswer is a closed ask's answer, as its host recorded it: who, when,
// the words its owner was told, and what was picked or written.
type AskAnswer struct {
	By       string `json:"by,omitempty"` // "" the person; else the session it waited on, by name
	At       string `json:"at"`           // RFC3339, UTC
	Words    string `json:"words"`        // "step 18: you approved proposal pa80 (…)"
	Choice   string `json:"choice,omitempty"`
	Pick     *int   `json:"pick,omitempty"`
	Note     string `json:"note,omitempty"`
	Ask      string `json:"ask,omitempty"` // a clarify's route: whom the person wanted asked
	Rejected bool   `json:"rejected,omitempty"`
}

// AskOutcome is what happened after a closed ask: its step as the plan has
// it now, its status and the account its owner closed it with.
type AskOutcome struct {
	Status  string `json:"status"`
	Account string `json:"account,omitempty"`
}

// ProposalEdit is one change to a pending proposal, as the desk shows it
// in the item's chat (a row: "revised v1 → v2: title old → new") and as
// the parent is told it: a revision (Kind "revised": Before and After its
// face at the two versions) or a withdrawal (Kind "withdrawn", Reason).
// Each is kept on the proposal's ask (StepAsk.Edits), in order, and the
// host emits it when it happens.
type ProposalEdit struct {
	ID      string        `json:"id"` // the proposal's (its ask's) id
	Session string        `json:"session"`
	Step    string        `json:"step"`
	Kind    string        `json:"kind"`    // revised | withdrawn
	Version int           `json:"version"` // the version after it (a withdrawal: the version withdrawn)
	By      string        `json:"by"`      // "agent" (the proposer), "parent", "discussion" or "person"
	At      string        `json:"at"`      // RFC3339, UTC
	Reason  string        `json:"reason,omitempty"`
	Before  *ProposalFace `json:"before,omitempty"`
	After   *ProposalFace `json:"after,omitempty"`
}

// ProposalEdited is the event of edit Edit, on its session's log (its
// clients say it to the desk). Wrapped: an edit's session is no envelope
// key.
type ProposalEdited struct {
	Edit ProposalEdit `json:"edit"`
}

// The kinds of ProposalEdit.
const (
	EditRevised   = "revised"
	EditWithdrawn = "withdrawn"
)

// ProposalFace is what the person reads of a proposal or a question at
// one version: its title, use, why, briefing and artifacts; a question's
// text and its options' labels.
type ProposalFace struct {
	Title     string     `json:"title"`
	Use       string     `json:"use,omitempty"`
	Why       string     `json:"why,omitempty"`
	TLDR      string     `json:"tldr,omitempty"`
	Risks     string     `json:"risks,omitempty"`
	Artifacts []Artifact `json:"artifacts,omitempty"`
	Question  string     `json:"question,omitempty"`
	Options   []string   `json:"options,omitempty"`
}

// ProposalQuery asks the host for proposal ID's status (peer op
// "proposal_status"), and whether Artifacts, the artifacts as they are
// now (none: not asked), are the ones approved.
type ProposalQuery struct {
	ID        string     `json:"id"`
	Artifacts []Artifact `json:"artifacts,omitempty"`
	// Withdraw (peer op "proposal_withdraw"): the reason, and who withdraws
	// it (ProposalEdit.By).
	Withdraw string `json:"withdraw,omitempty"`
	By       string `json:"by,omitempty"`
	// Interpret (peer op "proposal_interpret"): what the proposal's chat
	// took the person's words to mean.
	Interpret *Interpretation `json:"interpret,omitempty"`
}

// Interpretation is what a proposal's own chat took the person's words
// about it to mean (docs/product.md "A proposal's answer is read by its
// own chat", Carl 2026-12-24): As (InterpretApproved, …), the person's
// Words as quoted from their Message (its id), a Note, who read it (By,
// "agent #3") and when. The host keeps it on the proposal's record only
// when the words are among what the person said to the session (dund's
// heard record), so an approval cannot be made without a real message.
type Interpretation struct {
	As      string `json:"as"`
	Message string `json:"message"`
	Words   string `json:"words"`
	Note    string `json:"note,omitempty"`
	By      string `json:"by,omitempty"`
	At      string `json:"at,omitempty"`
}

// The readings an Interpretation takes.
const (
	InterpretApproved   = "approved"
	InterpretRevised    = "revised"
	InterpretRetargeted = "retargeted"
	InterpretWithdrawn  = "withdrawn"
	// InterpretAnswered is a question's: the person's words are its
	// answer (Carl 2026-12-28).
	InterpretAnswered = "answered"
)

// ProposalStatus is the host's record of a proposal: its status, the
// person's note, the artifacts as asked or approved, and the labels of
// the artifacts asked about that the approval does not cover.
type ProposalStatus struct {
	ID     string `json:"id"`
	Status string `json:"status"`
	// Step is the proposal's plan step (revise and withdraw take the id
	// for it); an answered approve ask's too.
	Step      string     `json:"step,omitempty"`
	Note      string     `json:"note,omitempty"`
	Use       string     `json:"use,omitempty"`
	Artifacts []Artifact `json:"artifacts,omitempty"`
	Uncovered []string   `json:"uncovered,omitempty"`
	// Hash is an approved document's ("sha256:<hex>" of the text shown):
	// an engine starts the version approved only when its copy has it.
	Hash string `json:"hash,omitempty"`
	// Subject is the answered ask's (StepAsk.Subject), as dund checked it
	// at the ask: what the approval is for.
	Subject *AskSubject `json:"subject,omitempty"`
}

// AskSubject is what an approve ask is for: a Your asks item of the
// asking session's (ya3) and its folder. dund checks it when the ask is
// made and copies it onto its decision, so an engine acts on the item
// the person approved, never one its own records name
// (docs/notes/improve-process.md "What is trusted").
type AskSubject struct {
	Item   string `json:"item"`
	Folder string `json:"folder"`
	// Acts is the kind of acts dund makes of the person's approval of the
	// text shown (ActsPick, ActsLesson, ActsIntake; "" none): it reads the
	// text with that kind's parser and makes one Act per line.
	Acts string `json:"acts,omitempty"`
}

// The kinds of acts an approval makes (AskSubject.Acts).
const (
	ActsPick   = "pick"   // a ticked finding: its fix ask and child
	ActsLesson = "lesson" // the rule line: its fix ask and child
	ActsIntake = "intake" // each line: a new or investigate ask and child, an extend or refine
)

// Brief is an ask's briefing (docs/asks.md, Carl 2026-12-17: "tldr;
// pros/cons/risks recommendations, relevant links and files"): what the
// owner researched and compiled before the ask reaches the person. The
// ask tools refuse an ask without one (plansvc.CheckBrief).
type Brief struct {
	// TLDR is the decision in two lines.
	TLDR string `json:"tldr,omitempty"`
	// Options are the choices, each with its pros, cons and risks, in the
	// ask's order (a proposal has none: its risks are Risks).
	Options []BriefOption `json:"options,omitempty"`
	// Recommend names the option recommended; Why is why.
	Recommend string `json:"recommend,omitempty"`
	Why       string `json:"why,omitempty"`
	// Risks are a proposal's: what could go wrong if it is approved.
	Risks string `json:"risks,omitempty"`
	// Links (URLs: PRs, issues, runs) and Files (paths) that matter.
	Links []string `json:"links,omitempty"`
	Files []string `json:"files,omitempty"`
}

// BriefOption is one option of a briefing.
type BriefOption struct {
	Label string `json:"label"`
	Pros  string `json:"pros,omitempty"`
	Cons  string `json:"cons,omitempty"`
	Risks string `json:"risks,omitempty"`
}

// AskBrief is an ask owner's question as kept beside its plan: the
// question, its options, its briefing and its owner, and when it asked.
type AskBrief struct {
	Question string    `json:"question"`
	Options  []string  `json:"options,omitempty"`
	Brief    *Brief    `json:"brief,omitempty"`
	Owner    *AskOwner `json:"owner,omitempty"`
	At       string    `json:"at,omitempty"`
}

// AskOwner is who owns an ask (docs/asks.md "The shape"): the plan step,
// not a process. Session is the owner's session (the one that asks), Plan
// its plan file and Step its step there (the root it was handed); Parent
// is the session whose plan delegated the step, and ParentStep that step.
type AskOwner struct {
	Session    string `json:"session,omitempty"`
	Plan       string `json:"plan,omitempty"`
	Step       string `json:"step,omitempty"`
	Parent     string `json:"parent,omitempty"`
	ParentStep string `json:"parent_step,omitempty"`
}

// StepAskOption is one option of an answer ask: its label, as the answer
// names it, and its tradeoff.
type StepAskOption struct {
	Label  string `json:"label"`
	Detail string `json:"detail,omitempty"`
}

// StepAsk is the one ask object (docs/decisions.md "One ask"): a question
// for the person, of one of the three kinds, that belongs to the session
// that asked (Session) and shows as a card in its chat, in the Asks and on
// the phone; an answer on any of them clears it on all. A plan's ask is on
// a step (Step); a budget ask is on the plan (BudgetStep). The engine fills
// the question and its material; the host fills ID, Session and At as it
// keeps it.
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

	// A proposal's (Kind AskApprove): the artifacts to approve (one or
	// more, in order: each one's index is its place), and its use, what
	// will be done with them (free text: where, and in reply to what). The
	// ask's id is the proposal's, and one answer covers it whole.
	Artifacts []Artifact `json:"artifacts,omitempty"`
	Use       string     `json:"use,omitempty"`
	// Subject is what an approve ask is for (AskSubject), "" none.
	Subject *AskSubject `json:"subject,omitempty"`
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

	// Deadline: dund's own ask, not the owner's: the step's deadline
	// passed with on deadline: escalate (plansvc.DeadlineAsk). It is open
	// while the step is; its answer is told to the step's owner, which
	// carries it out.
	Deadline bool `json:"deadline,omitempty"`

	// Node: the main agent's own ask or proposal call made this step
	// (docs/asks.md "The main chat never blocks itself"): the person's
	// answer resolves it, closing the step, and the agent is told.
	Node bool `json:"node,omitempty"`

	// Move is a model ask's move (AskModel): its asker, from and to
	// models, and its Fingerprint (plansvc.MoveFingerprint). One open ask
	// per fingerprint. Its Question and Why are the ask's own.
	Move *ModelMove `json:"move,omitempty"`

	// A proposal's version: 1 as proposed, one more at each revision (0
	// reads as 1). An approval names the version it was shown
	// (PlanAnswer.Version); Edits are its revisions, in order. Revises,
	// sent with plan_ask, is the id of the open proposal this ask revises:
	// the host keeps that id and bumps the version (Asks.Put).
	Version int            `json:"version,omitempty"`
	Edits   []ProposalEdit `json:"edits,omitempty"`
	Revises string         `json:"revises,omitempty"`
	// RevisedBy is who made the revision Revises names (ProposalEdit.By).
	RevisedBy string `json:"revised_by,omitempty"`
	// Status is a closed ask's (PlanListing.Closed): a proposal's
	// ProposalWithdrawn, or ProposalDropped when its step was dropped
	// without a withdrawal; a question's AskDecided, when its asker closed
	// its step with no answer from the person. "" for an open ask.
	Status string `json:"status,omitempty"`
	// Account is an AskDecided ask's decision: the account its asker
	// closed the step with, the call made for the person.
	Account string `json:"account,omitempty"`
	// Answer is an AskAnswered ask's answer; Outcome its step now, added
	// by a listing (never stored).
	Answer  *AskAnswer  `json:"answer,omitempty"`
	Outcome *AskOutcome `json:"outcome,omitempty"`
	// Interpreted is what the proposal's own chat took the person's words
	// about it to mean, each citing their message (Interpretation).
	Interpreted []Interpretation `json:"interpreted,omitempty"`

	// Brief is the owner's briefing, and Owner who owns the ask (the
	// step, its session, the parent that delegated it): docs/asks.md.
	Brief *Brief    `json:"brief,omitempty"`
	Owner *AskOwner `json:"owner,omitempty"`

	// To is the session the ask waits on ("" the person): owner first, a
	// session-spawned owner's ask goes to its spawner (docs/asks.md "Owner
	// first"). Only To answers it, or forwards it up (PlanAnswer.Forward),
	// which changes To; an approval of a proposal is the person's only.
	// ToName is To's name as listed; ToWhy says how it came to To: the
	// hops passed over, a forward's reason.
	To     string `json:"to,omitempty"`
	ToName string `json:"to_name,omitempty"`
	ToWhy  string `json:"to_why,omitempty"`
}

// AskRecord is a session's asks as its host keeps them (peer op
// ask_record): the open ones, and the steps whose approve ask was
// approved. The engine reads it to close a step (plansvc.CloseRule): the
// record, not its plan file's words, says whether a step waits.
type AskRecord struct {
	Open     []StepAsk `json:"open,omitempty"`
	Approved []string  `json:"approved,omitempty"`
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
	// Closed are the asks that closed, each with its Status (answered,
	// withdrawn, dropped with its step, decided) and its Outcome: kept
	// apart from Asks, since nothing of them waits on the person, so a
	// surface can show one on its step with its answer, edits and
	// discussion (docs/asks.md "Closed asks").
	Closed []StepAsk `json:"closed,omitempty"`
	// Finished are the plans every step of which is closed (done or
	// dropped), newest first, the most recent MaxFinishedPlans: kept apart
	// from Plans, since nothing of them is open or waits on the person, so
	// a surface can show what a finished ask did (its steps, their files).
	Finished []OpenPlan `json:"finished,omitempty"`
	// Low is the low-priority list (docs/product.md "Low priority, for
	// what comes up on the way"): every open low-priority step of every
	// plan listed, open or finished, the newest plan's first and each
	// plan's in its order. Each opens its context (its plan, its from:).
	Low []LowStep `json:"low,omitempty"`
	// Decisions are the calls agents made for the person (Decision, F13),
	// the caller's sessions', newest first: apart from Closed, a closed
	// ask decided for the person is one of them too (DecisionAsk).
	Decisions []ListedDecision `json:"decisions,omitempty"`
}

// ListedDecision is a decision as a listing gives it: with its deciding
// session's name and folder as the host has them, so a surface names the
// session that has no plan to name it by. The record kept is the
// Decision; these two are the listing's.
type ListedDecision struct {
	Decision
	SessionName string `json:"session_name,omitempty"`
	Workspace   string `json:"workspace,omitempty"`
}

// LowStep is a row of the low-priority list: the plan's session, name and
// folder, and the step.
type LowStep struct {
	Session   string       `json:"session"`
	Name      string       `json:"name,omitempty"`
	Workspace string       `json:"workspace,omitempty"`
	Step      OpenPlanStep `json:"step"`
}

// MaxFinishedPlans is how many finished plans a listing keeps.
const MaxFinishedPlans = 100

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
	Total              int            `json:"total"`         // its steps but the open low-priority ones
	Low                int            `json:"low,omitempty"` // its open low-priority steps, counted apart
	Asks               int            `json:"asks,omitempty"`
	Steps              []OpenPlanStep `json:"steps"`
	At                 string         `json:"at,omitempty"` // the plan's last change, RFC3339 UTC

	// Its owner's run (dund planslots.go): Queued, it waits for a running
	// slot (plans.running) or for another owner in its folder; Paused,
	// "budget" (its spend reached Budget: an ask is open) or "stopped"
	// (the person stopped it at its budget).
	Queued bool   `json:"queued,omitempty"`
	Paused string `json:"paused,omitempty"`
	// Brief is an ask owner's latest briefing, kept beside its plan when
	// it asked (plansvc.BriefName): what the queue shows of an ask whose
	// owner stopped or ended, and what the step's parent takes it over
	// with (docs/asks.md "Stale asks").
	Brief *AskBrief `json:"brief,omitempty"`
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
// session id, or the gateway's owner-N), else the plan's own session, or
// the sub-agent that works it: its session, <plan session>.<n>
// (ChildSession; a sub-agent is a session of its own). Parent is the tracked step above it, as
// "<plan session>#<step>": in its plan, the nearest tracked step that
// needs it (directly or through steps not tracked); for a top one in a
// delegated step's owner's plan, that delegated step ("" none: the top of
// its session's tree).
//
// A watch follows the outcome (docs/decisions.md "A watch follows the
// outcome"): Watch is the step's watch: command now ("" none); for a
// delegated step, its owner's root's (or, with none there, the first open
// step's that has one). Title is then the owner's root's title when the
// owner renamed it, and Was the title the delegating plan still has ("" the
// same). Retargeted is the watch's latest change of command, as kept beside
// the plan (plansvc.Retargets; nil none).
type TrackedStep struct {
	Step       string    `json:"step"`
	Title      string    `json:"title"`
	Was        string    `json:"was,omitempty"`
	Status     string    `json:"status"`
	Move       string    `json:"move,omitempty"`
	Worker     string    `json:"worker,omitempty"`
	Parent     string    `json:"parent,omitempty"`
	Watch      string    `json:"watch,omitempty"`
	Retargeted *Retarget `json:"retargeted,omitempty"`
}

// Retarget is one change of a step's watch: command, as a save made it:
// the command before (From) and after (To), when it was seen (At, RFC3339
// UTC), and the step body's last paragraph then (Note: the account of why,
// as the rule asks the owner to write it; "" no body).
type Retarget struct {
	From string `json:"from"`
	To   string `json:"to"`
	At   string `json:"at"`
	Note string `json:"note,omitempty"`
}

// StepOutcome is a step's report's outcome, kept beside the report
// (<step>.outcome.json, plansvc.ReadOutcome): its resolution line
// (docs/plan-format.md "Sub-agent report") and done when's last check.
// The desk leads a report with it: "Done: <summary>. Check `<command>`
// passed." (desk/src/plans/ReportView.tsx).
type StepOutcome struct {
	Summary string     `json:"summary,omitempty"`
	Check   *StepCheck `json:"check,omitempty"`
}

// StepCheck is done when's check as it last ran: its command, its exit,
// and whether the join or the close found no problem (a passing exit and
// a conforming change). Command "": done when names no command, so no
// check ran ("No check." on the desk).
type StepCheck struct {
	Command string `json:"command"`
	Exit    int    `json:"exit"`
	OK      bool   `json:"ok"`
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
	// Summary and Check are its report's outcome (StepOutcome), never the
	// report's text: the first line of the report, and done when's last
	// check. Absent: no report, or a dun from before them.
	Summary string     `json:"summary,omitempty"`
	Check   *StepCheck `json:"check,omitempty"`
	// XNeeds are its needs on other plans' steps ("<session>#<step>").
	XNeeds []OpenPlanXNeed `json:"xneeds,omitempty"`
	// Watch is its watch: command ("" none), and Retargeted that watch's
	// latest change of command (TrackedStep): what a delegated step's
	// tracked row takes from its owner's plan (plansvc.NestTracked).
	Watch      string    `json:"watch,omitempty"`
	Retargeted *Retarget `json:"retargeted,omitempty"`
	// Delegate is its delegate: line (spawn, or the owner's session id),
	// and AskStep, for an ask step (an ask: on a delegated step), its
	// ask: the decision its owner briefs the person on (docs/asks.md).
	Delegate string `json:"delegate,omitempty"`
	AskStep  string `json:"ask_step,omitempty"`
	// Started and BoxAt are a running step's clock (docs/product.md
	// "Every task is time-boxed"; planfile box.go): when it started
	// running and when its time box ends, RFC3339; "" when it is not
	// running. Its time against its box is now against these.
	Started string `json:"started,omitempty"`
	BoxAt   string `json:"box_at,omitempty"`
	// Critic is a step for review's latest critic verdict line (planfile
	// review.go: "pass (round 1)", "2 findings, sent back (round 1)"),
	// "" none.
	Critic string `json:"critic,omitempty"`
	// Priority is its priority: "low", or "" normal (planfile priority.go);
	// From, Why and See its context: the person's message it came from,
	// why it matters, what it is about.
	Priority string `json:"priority,omitempty"`
	From     string `json:"from,omitempty"`
	Why      string `json:"why,omitempty"`
	See      string `json:"see,omitempty"`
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
// By kind: choose, Choice (an option's label) or Note (their own words),
// or both, or for images Pick (an index into Picks), a Note optional;
// approve, Approve true (a Note optional); clarify,
// Choice (a reading) or Note (their own), or Ask (someone to ask: the
// requester, or a name); one with no readings, Note. Any kind may be
// rejected instead: Reject (or Approve false), with a Note for the reason
// or none. The host records it on the step through the engine, sends the
// session the answer as a message (which wakes it), and the ask is gone.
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
	// Version is the proposal's version the person was shown
	// (StepAsk.Version): an approval of another is refused, with what
	// changed. 0, a surface from before versions, is taken as 1.
	Version int `json:"version,omitempty"`
	// DocHash is the hash of an approve ask's document as the client
	// showed it (plansvc.DocHash of StepAsk.DocText, "sha256:<hex>"): an
	// approval of another text is refused, the text changed since the
	// person read it. "" a client from before it: refused on an ask that
	// makes acts (StepAsk.Subject.Acts), else taken at the ask's text.
	DocHash string `json:"doc_hash,omitempty"`
	// Forward, from the session an ask waits on (StepAsk.To), is why it
	// hands the ask up its chain unanswered: To becomes the next hop, the
	// person at the top. Nothing is copied.
	Forward string `json:"forward,omitempty"`
}

// ProposalWithdraw is the person's withdrawal of their pending proposal
// ID, from a client, with a one-line Reason (docs/decisions.md
// "Correcting a proposal", Carl 2026-12-22): the host keeps it withdrawn,
// the owner's engine drops the step "withdrawn: <reason>" and the session
// is told. Answered with PlanAnswered.
type ProposalWithdraw struct {
	ID     string `json:"id"`
	Reason string `json:"reason"`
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
	// Closes: the answer closes the step, "done" (a proposal approved) or
	// "dropped" (rejected); "" unblocks it.
	Closes string `json:"closes,omitempty"`
	// By is who answered, for the paragraph's words ("" the person; a
	// session's name: owner first).
	By string `json:"by,omitempty"`
}

// PlanBlockCtl is the control "plan-block" dund sends the asking engine
// when its ask moves (owner first: forwarded, or a gone hop passed over):
// the step stays blocked, now by who has the ask. The engine reads that
// from the ask record (op ask_record), so two moves delivered out of order
// end the same; By ("you" the person, else a session's name) is used only
// when the record cannot be read.
type PlanBlockCtl struct {
	Step string `json:"step"`
	By   string `json:"by"`
}

// PlanXNeedCtl is the control "plan-xneed" the task layer sends a plan's
// engine when another plan's step its step needs moved (plansvc.XNeeds):
// the step, the need ("<session>#<step>"), and the need's state now (met,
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

// PlanRaiseCtl is the control "plan-raise" the task layer sends a plan's
// engine when another plan's step needs one of its low-priority steps
// (docs/product.md "A plan that comes to need one raises it"): Step is
// raised to normal priority, By is the step that needs it
// ("<session>#<step>") and ByTitle that plan's title and step's.
type PlanRaiseCtl struct {
	Step    string `json:"step"`
	By      string `json:"by"`
	ByTitle string `json:"by_title,omitempty"`
}

// PlanRefsReq is the operation of the peer op "plan_refs": the asking
// session's plan as it is to be kept, for dund to resolve its needs on
// other plans' steps (plansvc.XNeeds.Resolve). The reply's Graph is that
// plan with each need made the plan's id and each need's state set.
type PlanRefsReq struct {
	Graph json.RawMessage `json:"graph"`
}
