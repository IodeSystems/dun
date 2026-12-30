package proto

// Command payloads. As with events, the names are the ones the engine reads
// today (cmd/dun inputstream.go).

func init() {
	command[User]("user")
	command[Answer]("answer")
	command[ServerCmd]("server")
	command[ControlCmd]("control")
	command[AgentCmd]("agent")
	command[Reset]("reset")
	command[Stop]("stop") // "quit" is accepted as an alias
	command[Interrupt]("interrupt")
	command[Subscribe]("subscribe")
}

// User is a message from the human. Mid-turn, it is queued (see Queued).
// Images are files on the engine's machine attached to it; each one's Label
// stands for it in Content, so a client that cannot show images still reads
// where it was.
type User struct {
	Content string  `json:"content"`
	Images  []Image `json:"images,omitempty"`
	// Auto: no person typed it; a program sent it (dun mcp's dun_start and
	// dun_send). While an upgrade is pending dund queues an automatic
	// message for after the restart instead of starting its turn now; a
	// person's message starts at once (USER 2026-11-17).
	Auto bool `json:"auto,omitempty"`
}

// Image is one image attached to a user message: a file the engine reads,
// and the text that stands for it in the message ("[image 1: a.png 640×480]").
type Image struct {
	Path  string `json:"path"`
	Label string `json:"label"`
}

// Answer replies to the open ask or mount.
//
// AskID names the question it answers (the ask's ask_id): an answer to a
// question no longer open is dropped, not taken by the next one. Empty
// answers whatever is open (an older client). By is who answered: dund sets
// it from the sender's principal, whatever the client put there.
type Answer struct {
	Value string `json:"value"`
	AskID string `json:"ask_id,omitempty"`
	By    string `json:"by,omitempty"`
	// Skip: the person skipped the question (Ask.Skip); Value is ignored.
	// An engine older than it reads an empty answer.
	Skip bool `json:"skip,omitempty"`
}

// ServerCmd turns a tool server on, off, auto or manual (/rag, /lsp).
type ServerCmd struct {
	ID     string `json:"id"`
	Action string `json:"action"`
}

// ControlCmd is a slash command the engine runs: /isolate, /worktree, /mcp, …
type ControlCmd struct {
	ID     string `json:"id"`
	Action string `json:"action"`
	// Ticket is dund's one-time ticket on the person's /plan spawn (dund
	// grants.go personTicket): the engine puts it on the plan_spawn that
	// command makes (PlanSpawnReq.Ticket). No client sets it.
	Ticket string `json:"ticket,omitempty"`
}

// AgentCmd views or steers an in-process sub-agent. ID is its number, as
// a string. Rollback (6g): a client or dund of v0.26.x sends it; this
// engine refuses tell and continue (AgentTold) and ignores the rest. Goes
// after v0.27.x.
type AgentCmd struct {
	ID string `json:"id"`
	// view | leave | tell | continue (an older dund after a restart)
	Action  string `json:"action"`
	Content string `json:"content,omitempty"`
	// Images are a tell's attached images, as User's.
	Images []Image `json:"images,omitempty"`
}

// Reset clears the conversation.
type Reset struct{}

// Interrupt stops the turn in flight and keeps the session. What the turn
// had produced stays in the transcript, with a marker the model reads; the
// turn ends with done (reason "interrupted"). Messages queued during it start
// the next turn at once. With no turn running it is answered by a control
// event that says so. Reason names what stopped it when that is not the
// user (dund restarting): the marker the model reads says so.
type Interrupt struct {
	Reason string `json:"reason,omitempty"`
}

// Stop ends the engine without waiting for background jobs.
type Stop struct{}

// Subscribe asks for every event after seq After (0: from the start), then
// the live stream. See Log.Subscribe. Epoch is the epoch After was numbered
// in (empty: this log's). After a service restart it is not the log's, and
// the answer starts with a snapshot.
type Subscribe struct {
	After uint64 `json:"after"`
	Epoch string `json:"epoch,omitempty"`
	// RecordAfter, when set, asks that a snapshot's items be only the
	// record's entries after this record seq, at most RecordMax of them
	// (docs/dun-acp.md "The incremental load"). The snapshot says
	// RecordAfter back when they are; otherwise its items are the whole
	// conversation. A dund that predates it ignores it.
	RecordAfter uint64 `json:"record_after,omitempty"`
	RecordMax   int    `json:"record_max,omitempty"`
}
