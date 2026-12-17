package proto

import "time"

// Scheduled messages and loops (/schedule, /loop, the loop_ctl tool): dund
// keeps the entries and fires them (internal/dund/schedule.go,
// docs/scheduling.md). A client's slash command reaches dund the way
// dun_msg does, through its engine, as a peer_request with Op "sched"; the
// answer is a peer_reply carrying Sched. dund tells an engine how many loops
// its session has with a loops command, which is what lists loop_ctl.

func init() {
	command[SchedList]("sched_list")
	event[SchedListing]("sched_list")
	command[LoopFire]("loopfire")
	event[LoopFireDone]("loopfire_done")
}

// SchedList asks dund, as a client (no session), for every scheduled
// message and loop of the caller's: what /schedule lists, for every
// session of theirs at once. dun-acp asks it for the desk's Scheduled
// section (internal/acpgw/sidebar.go). A dund before it answers with an
// Ack error ("sched_list needs a session").
type SchedList struct{}

// SchedListing answers SchedList: the entries by when they fire, a
// waiting self-paced loop (no At yet) last.
type SchedListing struct {
	Entries []SchedEntry `json:"entries"`
}

// SelfPaced is an Every that means "a loop the model paces with loop_ctl".
const SelfPaced time.Duration = -1

// SchedReq is one scheduler operation, asked by an engine for its session.
//
// Action:
//   - "add": a message (Every 0) or a loop (Every > 0, or SelfPaced, or Cron
//     set, or Idle set) of Text, at At, to session To (a name or id; empty:
//     the asking session); a loop may have a Gate. An idle loop has no At of
//     its own: dund fires it when its session goes idle.
//   - "list": every entry of the asking session's owner.
//   - "get": entry ID.
//   - "push": entry ID to At, or (Shift set) Shift past its current time.
//   - "edit": entry ID's text becomes Text (when set), and its gate *Gate
//     (when set; "" clears it).
//   - "cancel": entry ID goes.
//   - "loop_ctl": the asking session's last-fired loop: Stop it, fire it
//     next NextIn from now, or carry its own gate (Gate, "" clears it) —
//     dund records that as the model's. Reason is the model's, for the
//     person. A loop the person set stands against all of it: the call is
//     refused and the loop fires on as it is.
//   - "loop_set": a new loop of the asking session's own, set by the model
//     (dunctl loop set): the trigger (Every — SelfPaced for none —, Cron
//     or Idle), Text (a prompt, or a plan firing with Plan and Step) and
//     optionally a Gate, as "add" takes them. dund records it against the
//     session as the model's (SetBy); it never replaces a person's loop.
type SchedReq struct {
	Action string        `json:"action"`
	ID     int           `json:"id,omitempty"`
	At     time.Time     `json:"at,omitzero"`
	Shift  time.Duration `json:"shift,omitempty"`
	Every  time.Duration `json:"every,omitempty"`
	// Cron is an "add" for a loop whose trigger is a 5-field cron
	// expression in dund's zone, beside Every (which stays zero): dund
	// parses it, refuses it when it names no instant, and keeps At as
	// the next instant it names, recomputing At after each run.
	Cron string `json:"cron,omitempty"`
	// Idle marks an "add" for a loop whose trigger is the session's own
	// idleness: dund fires it once the session has been out of a turn for
	// *Idle (nil or 0: as soon as a turn ends) and no child of it is
	// running or waiting. Beside it Every stays 0 and Cron stays empty.
	Idle   *time.Duration `json:"idle,omitempty"`
	To     string         `json:"to,omitempty"`
	Text   string         `json:"text,omitempty"`
	NextIn time.Duration  `json:"next_in,omitempty"`
	Stop   bool           `json:"stop,omitempty"`
	Reason string         `json:"reason,omitempty"`
	// Gate is a loop's gate: a bash command dund runs before each run, which
	// goes only when it exits 0 (docs/scheduling.md "Gates"). A person sets
	// one with /loop or /schedule edit; loop_ctl carries the asking
	// session's own gate (dunctl loop gate), which dund records against
	// that loop as the model's. A loop whose gate is the person's: the
	// model's loop_ctl carrying a gate for it is refused; the person's
	// gate stands.
	Gate *string `json:"gate,omitempty"`
	// Plan marks an "add" whose action is a plan firing, not a prompt:
	// dund delivers the firing to the engine as a LoopFire command, and
	// the engine starts ready steps with no model call. With Step:
	// plan <step> starts that step's sub-agent when the step is ready;
	// without it (""), plan alone starts every ready step with
	// agent: sub, up to agents.max. Text stays what the person typed
	// ("plan 4"), for the list; the firing itself carries Step.
	Plan bool   `json:"plan,omitempty"`
	Step string `json:"step,omitempty"`
}

// SchedEntry is one pending message or loop, as a client lists it. Name is
// the target session's name (as dun_list names it), ByName the scheduling
// session's. At is zero while a self-paced loop waits for its turn to end
// (Awaiting), and is not a firing time on an idle loop, which waits for its
// session to go idle (Idle).
type SchedEntry struct {
	ID      int           `json:"id"`
	Session string        `json:"session"`
	Name    string        `json:"name,omitempty"`
	At      time.Time     `json:"at,omitzero"`
	Every   time.Duration `json:"every,omitempty"`
	// Cron is a loop's trigger as a 5-field cron expression (minute
	// hour day-of-month month day-of-week) in dund's zone: At holds
	// the next instant it names, and after each run dund replaces
	// that instant by evaluating the expression again, so the
	// expression's wall-clock minutes outlive a sleep and a DST
	// change. Empty on an entry that does not carry one, so a
	// schedule.json saved before cron loops existed loads unchanged.
	Cron string `json:"cron,omitempty"`
	// Idle is an idle loop's after: nil on an entry that does not carry
	// one, so a schedule.json saved before idle loops existed loads
	// unchanged. The loop fires once its session has been out of a turn
	// for Idle (nil reads as 0: as soon as a turn ends) and no child of
	// it is running or waiting.
	Idle      *time.Duration `json:"idle,omitempty"`
	Text      string         `json:"text"`
	By        string         `json:"by,omitempty"`
	ByName    string         `json:"by_name,omitempty"`
	Created   time.Time      `json:"created"`
	Iteration int            `json:"iteration,omitempty"`
	Awaiting  bool           `json:"awaiting,omitempty"`
	// Gate is a loop's gate command, Gated the runs it held back since the
	// loop last fired, GateLast its last run, GateBy who set it: "person"
	// (/loop, /schedule edit) — the person's gate stands against the
	// model's loop_ctl — or "model" (loop_ctl, dunctl loop gate). Empty
	// with a gate set means a save from before provenance: the person's.
	Gate     string   `json:"gate,omitempty"`
	Gated    int      `json:"gated,omitempty"`
	GateLast *GateRun `json:"gate_last,omitempty"`
	GateBy   string   `json:"gate_by,omitempty"`
	// SetBy is who set the loop: "person" (/loop, /schedule add) or
	// "model" (loop_set, dunctl loop set). Empty reads as the person's —
	// a save from before SetBy existed — the safe reading, as GateBy's.
	// A person's loop stands against the model's loop_ctl: stop, next,
	// gate and set on it are refused, and the loop fires on as it is.
	SetBy string `json:"set_by,omitempty"`
	// Plan is a loop whose action is a plan firing (not a prompt): dund
	// delivers each firing to the engine as a LoopFire carrying Step (""
	// is plan alone — every ready agent: sub step), and the engine starts
	// the steps with no model call. A firing the engine skips (nothing
	// ready, the step running) counts in Gated like a gated run.
	Plan bool   `json:"plan,omitempty"`
	Step string `json:"step,omitempty"`
}

// LoopFire is dund's delivery of one plan firing to the engine: the firing
// of loop Loop (the entry's id, so the engine's answer names it back), of
// step Step ("": plan alone — every ready agent: sub step, up to
// agents.max), with the gate's output Gate ("" when the loop has no gate
// or it has not run). The engine dispatches it with no model call: a
// ready step's sub-agent starts (dunctl agent run --step), plan alone
// hands every ready agent: sub step to a child. The answer is a
// LoopFireDone on the session's stream: Skipped with Why when the run
// could not go (nothing ready, the step already running), which dund
// counts as a gated run.
type LoopFire struct {
	Loop int    `json:"loop"`
	Step string `json:"step,omitempty"`
	Gate string `json:"gate,omitempty"`
}

// LoopFireDone is the engine's answer to a LoopFire: the run of loop
// Loop went — Started names the steps its sub-agents started — or it
// skipped (Skipped, Why saying why), and dund counts a skipped run as a
// gated one.
type LoopFireDone struct {
	Loop    int      `json:"loop"`
	Skipped bool     `json:"skipped,omitempty"`
	Why     string   `json:"why,omitempty"`
	Started []string `json:"started,omitempty"`
}

// GateRun is one run of a loop's gate: its exit code (-1: it did not start,
// or was killed), whether it ran out of time, and its output's first line.
type GateRun struct {
	At       time.Time `json:"at"`
	Exit     int       `json:"exit"`
	TimedOut bool      `json:"timed_out,omitempty"`
	First    string    `json:"first,omitempty"`
}

// Passed reports whether the run lets the loop fire.
func (g GateRun) Passed() bool { return g.Exit == 0 && !g.TimedOut }

// Loop reports whether the entry repeats: an interval, a cron expression
// or an idle trigger.
func (e SchedEntry) Loop() bool { return e.Every != 0 || e.Cron != "" || e.Idle != nil }

// SchedReply answers a SchedReq: Entry is the one it made or changed (for
// cancel and a stop, as it was), Entries the list. Self is the asking
// session's id.
type SchedReply struct {
	Entry   *SchedEntry  `json:"entry,omitempty"`
	Entries []SchedEntry `json:"entries,omitempty"`
	Self    string       `json:"self"`
}
