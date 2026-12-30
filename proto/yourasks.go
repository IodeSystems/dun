package proto

import "time"

// Your asks (docs/asks.md "Your questions and requests: the other
// direction"): what the person asks agents, the mirror of Waiting on you.
// Each item quotes the person's words and the message they came from, has
// one state and one condensed resolution, and is kept by dund
// (internal/yourasks, <dund dir>/your-asks.json). The main agent records
// them as it reads each message (peer op "your_asks", YoursRecord); the
// person acts on them from a client (YourAsks, answered by YourAsksDone).
// Accept, drop and reopen are the person's alone: nothing an engine sends
// reaches them.

func init() {
	command[YourAsks]("your_asks")
	event[YourAsksDone]("your_asks")
}

// The kinds of an item.
const (
	YoursQuestion = "question" // closed by the agent's answer
	YoursRequest  = "request"  // closed when the work is done
	// An investigation (F19 intake) closes on its report, put on the item
	// (Report): ReportDoneWhen.
	YoursInvestigation = "investigation"
	// A meeting (F19 intake) is the parent record of what one intake list
	// started: Items, their addresses. MeetingDoneWhen.
	YoursMeeting = "meeting"
)

// The states of an item. heard, working, answered and done are the
// agent's to set; accepted and dropped the person's (they archive it).
const (
	YoursHeard    = "heard"
	YoursWorking  = "working"
	YoursAnswered = "answered" // a question's
	YoursDone     = "done"     // a request's
	YoursAccepted = "accepted"
	YoursDropped  = "dropped"
)

// Who changed an item.
const (
	YoursByAgent = "agent"
	YoursByYou   = "you"
)

// QuestionDoneWhen is a question's done when.
const QuestionDoneWhen = "answered"

// ReportDoneWhen is an investigation's done when; MeetingDoneWhen a
// meeting's (docs/notes/intake.md).
const (
	ReportDoneWhen  = "the report is in front of the person"
	MeetingDoneWhen = "each of its items is accepted or dropped"
)

// YourQuote is a message of the person's an item came from: its id, when,
// and its whole text.
type YourQuote struct {
	ID   string    `json:"id,omitempty"`
	At   time.Time `json:"at"`
	Text string    `json:"text"`
}

// YourAskChange is one change of an item: its state then, who, and what.
type YourAskChange struct {
	At    time.Time `json:"at"`
	State string    `json:"state"`
	By    string    `json:"by"`
	What  string    `json:"what,omitempty"`
}

// YourAsk is one item.
type YourAsk struct {
	ID    string `json:"id"`
	Owner string `json:"owner,omitempty"` // the principal
	// Session is where it was heard; Chain its parents, nearest first (a
	// hosted sub-agent's parent, a plan owner's spawner); Agent the
	// sub-agent of Session it was heard in, when one (a discussion). The
	// ask is tied to its root session, the coordinator: Chain's last, else
	// Session (docs/notes/coordinators-and-asks.md).
	Session   string   `json:"session"`
	Chain     []string `json:"chain,omitempty"`
	Agent     string   `json:"agent,omitempty"`
	Name      string   `json:"name,omitempty"`      // the session's name, as last known
	Workspace string   `json:"workspace,omitempty"` // its folder
	Kind      string   `json:"kind"`
	// Words are the person's words, exactly (the person may re-word them);
	// Message the message they came from; More the later messages that
	// refined it.
	Words   string      `json:"words"`
	Message YourQuote   `json:"message"`
	More    []YourQuote `json:"more,omitempty"`
	// DoneWhen is what makes it done: for a request a checkable condition
	// ("merged to dev and deployed on prod"; a `command` in it is run), for
	// a question "answered". DoneWhenBy is who wrote it last (the person's
	// edit stands against the agent's). Progress is what is met so far,
	// while it is not ("merged, not yet deployed"); Evidence what shows it
	// met (the commit on dev, the CI run, the deploy check), set with done.
	DoneWhen   string   `json:"done_when,omitempty"`
	DoneWhenBy string   `json:"done_when_by,omitempty"`
	Progress   string   `json:"progress,omitempty"`
	Evidence   []string `json:"evidence,omitempty"`
	State      string   `json:"state"`
	Resolution string   `json:"resolution,omitempty"`
	Sources    []string `json:"sources,omitempty"` // commits, links, files
	Steps      []string `json:"steps,omitempty"`   // plan steps on it: its edges into Session's plan
	Agents     []string `json:"agents,omitempty"`  // sub-agents on it
	From       string   `json:"from,omitempty"`    // the item it came from
	Merged     []string `json:"merged,omitempty"`  // items merged into it
	Into       string   `json:"into,omitempty"`    // the item it was merged into (it is archived)
	// Items are a meeting's: the address of each ask its intake list
	// started or sent to an owner (ask:ya7).
	Items []string `json:"items,omitempty"`
	// Report is an investigation's report, the file's path: set with done,
	// and shown with the item.
	Report string `json:"report,omitempty"`
	// Findings are an investigation's, read by dund from its report when
	// it is set (internal/findings); Folder is where the report was
	// written, the investigator's folder (F20, docs/notes/improve-process.md).
	Findings []Finding `json:"findings,omitempty"`
	Folder   string    `json:"folder,omitempty"`
	// Lessons are an investigation's: each rule change proposed for a
	// finding whose lesson was found before, and its outcome (F20 lessons).
	Lessons []LessonOutcome `json:"lessons,omitempty"`
	// Acts are what dund made of the person's decisions on asks whose
	// subject is this item, one per line, as dund recorded them: set by
	// dund only, never by a session's op (Act).
	Acts []Act `json:"acts,omitempty"`
	// Refused is why dun refused to start the work the person approved on
	// it (an investigation's picks, a meeting's list): dund's record of
	// the approval did not match the session's ("" none).
	Refused string `json:"refused,omitempty"`
	// Fixes is a fix's: the finding of its From (an investigation) it
	// fixes, by id (f1).
	Fixes    string          `json:"fixes,omitempty"`
	History  []YourAskChange `json:"history"`
	Created  time.Time       `json:"created"`
	Archived *time.Time      `json:"archived,omitempty"`
	// Suggestion is the change its discussion proposes (docs/asks.md "Discuss
	// on an item"), until the person applies or dismisses it: nothing of it
	// is the item's before their click.
	Suggestion *YourAskSuggestion `json:"suggestion,omitempty"`
	// Untold is why the session it was heard in was not told of the
	// person's last confirmation or correction (it is gone), "" it was.
	Untold string `json:"untold,omitempty"`
	// SaidTold is how many of the person's words in its discussion
	// (YourAsks.Said) were told already: each is told once.
	SaidTold int `json:"said_told,omitempty"`
	// Waiting is, as listed, the question of an open ask on one of its
	// steps (blocked by you): not kept.
	Waiting string `json:"waiting,omitempty"`
	// Watch is, as listed, the status line of the watch on its first step
	// that has one; Deadline the earliest open deadline of its steps
	// (RFC3339), and DeadlineDid what ran at it ("" not yet): not kept
	// (plansvc.Live.StepWatch).
	Watch       string `json:"watch,omitempty"`
	Deadline    string `json:"deadline,omitempty"`
	DeadlineDid string `json:"deadline_did,omitempty"`
}

// Finding is one finding of an investigation's report (F20): its id (f1),
// its claim, the evidence that shows it (a path, a command and its
// output, or a link), the suggested fix, and the measure, a command that
// prints a number or passes or fails. Lesson is its key, a short slug,
// the same in every report that finds it.
type Finding struct {
	ID       string   `json:"id"`
	Claim    string   `json:"claim"`
	Evidence []string `json:"evidence"`
	Fix      string   `json:"fix"`
	Measure  string   `json:"measure"`
	Lesson   string   `json:"lesson,omitempty"`
	// Seen is the first finding of the person's other investigations with
	// the same Lesson, set by dund as it reads the report: a lesson found
	// twice, which becomes a proposed rule change.
	Seen *FindingSeen `json:"seen,omitempty"`
}

// FindingSeen is a finding of another investigation: its item, its id,
// its claim and its fix.
type FindingSeen struct {
	Item    string `json:"item"`
	Finding string `json:"finding"`
	Claim   string `json:"claim"`
	Fix     string `json:"fix"`
}

// Act is one act dund made of the person's decision, keyed by Approval
// (the decided ask, pa3) and Line (a finding, f1; a lesson's key; an
// intake line's number): its Kind (an ActFix…), the line as approved
// (Text: the fix line the person sees), the ask it made or changed (ya9),
// the child's task and folder, from the text approved (Task, Folder), the
// child dund spawned on it ("" none), its state (an Act… state), why when
// it did not start, and when. Recorded with its ask, before the spawn;
// the spawn writes the act's key (Approval/Line) on the child's registry
// record in the same step, so a restart finds the child, or starts the
// act once (docs/notes/improve-process.md "What is trusted").
type Act struct {
	Approval string    `json:"approval"`
	Line     string    `json:"line"`
	Kind     string    `json:"kind"`
	Text     string    `json:"text,omitempty"`
	Ask      string    `json:"ask,omitempty"`
	Task     string    `json:"task,omitempty"`
	Folder   string    `json:"folder,omitempty"`
	Child    string    `json:"child,omitempty"`
	To       string    `json:"to,omitempty"`
	State    string    `json:"state"`
	Why      string    `json:"why,omitempty"`
	At       time.Time `json:"at"`
}

// Key is the act's key, as the child's registry record names it.
func (a Act) Key() string { return a.Approval + "/" + a.Line }

// An Act's kinds.
const (
	ActFix         = "fix"         // a picked finding's fix ask
	ActRule        = "rule"        // a lesson's rule line, a fix ask
	ActNew         = "new"         // an intake line: a request
	ActInvestigate = "investigate" // an intake line: an investigation
	ActExtend      = "extend"      // an intake line: told to the ask's session
	ActRefine      = "refine"      // an intake line: a refinement of the ask
)

// An Act's states. Started is an act with its child, as dund recorded it.
const (
	ActPending  = "pending"  // written at the decision, before the answer's control went: never started; recorded once the control went; at dund's start, recorded if the engine took the control, else taken back and its ask reopened
	ActRecorded = "recorded" // the answer's control went: started next (its spawn)
	ActStarted  = "started"  // its child spawned (Child)
	ActSent     = "sent"     // an extend or refine, told to the ask's session
	ActUnknown  = "unknown"  // its child cannot be checked (its spawner gone from the registry, the registry not saved): the person checks
	ActRefused  = "refused"  // not made: Why
)

// LessonOutcome is a rule change proposed for an investigation's finding
// whose lesson was found before: its key, the finding, the fix it names,
// the proposal (ask id), its state (LessonProposed, LessonStarted,
// LessonRejected), the rule file and the line the person approved, and
// Item, the fix ask that writes it (ask:ya9).
type LessonOutcome struct {
	Key      string `json:"key"`
	Finding  string `json:"finding"`
	Fix      string `json:"fix,omitempty"`
	Proposal string `json:"proposal,omitempty"`
	State    string `json:"state"`
	File     string `json:"file,omitempty"`
	Line     string `json:"line,omitempty"`
	Item     string `json:"item,omitempty"`
}

// A LessonOutcome's states.
const (
	LessonProposed = "proposed"
	LessonStarted  = "started" // approved: its fix ask started
	LessonRejected = "rejected"
)

// YourAskSuggestion is a discussion's proposed refinement or correction
// of an item: its words, its condensed answer, its done when (each ""
// unchanged), and why. ID names the item (in YoursRecord.Suggest).
type YourAskSuggestion struct {
	ID         string    `json:"id,omitempty"`
	Words      string    `json:"words,omitempty"`
	Resolution string    `json:"resolution,omitempty"`
	DoneWhen   string    `json:"done_when,omitempty"`
	Why        string    `json:"why,omitempty"`
	Agent      string    `json:"agent,omitempty"` // the discussion's sub-agent
	At         time.Time `json:"at"`
}

// YourAskAdd is a new item, or (Refines) a later message that refines one.
// From links it to the item it came from: an id, or "#N", the Nth add of
// the same record (1-based).
type YourAskAdd struct {
	Kind    string    `json:"kind"`
	Words   string    `json:"words"`
	Message YourQuote `json:"message"`
	Refines string    `json:"refines,omitempty"`
	From    string    `json:"from,omitempty"`
	// DoneWhen is what makes it done (a request's: required; a question's
	// is "answered").
	DoneWhen string `json:"done_when,omitempty"`
	// Fixes, on a request From an investigation: the finding it fixes
	// (F20, a picked finding's ask).
	Fixes string `json:"fixes,omitempty"`
}

// YourAskSet is the agent's change of an item: its state, resolution,
// sources and the steps and sub-agents on it (each list adds to the
// item's).
type YourAskSet struct {
	ID         string   `json:"id"`
	State      string   `json:"state,omitempty"`
	Resolution string   `json:"resolution,omitempty"`
	Sources    []string `json:"sources,omitempty"`
	Steps      []string `json:"steps,omitempty"`
	Agents     []string `json:"agents,omitempty"`
	Progress   string   `json:"progress,omitempty"`
	Evidence   []string `json:"evidence,omitempty"`
	DoneWhen   string   `json:"done_when,omitempty"`
	// Items add to a meeting's; Report is an investigation's report, its
	// path (required to set one done).
	Items  []string `json:"items,omitempty"`
	Report string   `json:"report,omitempty"`
	// Lessons, on an investigation: each lesson's outcome, merged by
	// finding (a field left "" keeps the one kept).
	Lessons []LessonOutcome `json:"lessons,omitempty"`
	// Refused, by the item's own session: why dun refused to start the
	// work approved on it.
	Refused string `json:"refused,omitempty"`
}

// YoursRecord is the operation of peer op "your_asks": an engine's adds
// and sets, from Agent ("" the session's own agent), or List: the
// session's open items.
type YoursRecord struct {
	Agent string       `json:"agent,omitempty"`
	Adds  []YourAskAdd `json:"adds,omitempty"`
	Sets  []YourAskSet `json:"sets,omitempty"`
	List  bool         `json:"list,omitempty"`
	// All, with List: every open item of the principal, every session's
	// (intake's search for its targets), not this session's alone.
	All bool `json:"all,omitempty"`
	// Archived, with List and All: the archived items too (F20: a lesson's
	// outcome, a fix the person accepted, are on items they archived).
	Archived bool `json:"archived,omitempty"`
	// Suggest is a discussion's suggestion for its item (Agent: the
	// discussion's sub-agent): kept on the item for the person to apply.
	Suggest *YourAskSuggestion `json:"suggest,omitempty"`
}

// The person's operations (YourAsks.Op).
const (
	YoursList            = "list"             // every item
	YoursAccept          = "accept"           // Item: accepted, archived
	YoursDrop            = "drop"             // Item: dropped (Note: why), archived
	YoursReopen          = "reopen"           // Item: open again, its history kept
	YoursArchiveAnswered = "archive_answered" // every answered item of Of ("" every session)
	YoursReword          = "reword"           // Item's words to Words[0]
	YoursSplit           = "split"            // Item into Words: it keeps the first, a new item each other
	YoursMerge           = "merge"            // Item into Into
	YoursDoneWhen        = "done_when"        // Item's done when to Words[0]
	YoursApply           = "apply"            // Item's suggestion applied (its discussion's)
	YoursDismiss         = "dismiss"          // Item's suggestion set aside
)

// YourAsks is the person's operation on their items, from a client.
type YourAsks struct {
	Op    string   `json:"op"`
	Item  string   `json:"item,omitempty"`
	Of    string   `json:"of,omitempty"`
	Words []string `json:"words,omitempty"`
	Into  string   `json:"into,omitempty"`
	Note  string   `json:"note,omitempty"`
	// Said is the person's own words about the item (their messages in its
	// discussion), told to its session with a confirmation or correction.
	Said []string `json:"said,omitempty"`
}

// YourAsksDone answers YourAsks: every item (for list) or the ones changed.
type YourAsksDone struct {
	Items []YourAsk `json:"items"`
}
