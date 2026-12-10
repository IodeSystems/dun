package proto

func init() {
	command[DundCommand]("dund_command")
	event[DundReply]("dund_reply")
}

// dund's own slash commands (docs/acp.md "dund's commands"). The engine's
// command list (Commands) is what its own control "slash" carries out; a
// few commands are about dund's state, not one engine's: the sessions it
// runs, whether one persists. dund lists those in HelloReply.Commands, a
// client offers them beside the engine's, and runs one with DundCommand
// instead of control "slash". A dund older than them lists none, and a
// client then offers none: nothing is sent that it would not know.

// DundCommand runs one of dund's commands (HelloReply.Commands) in the
// envelope's session: Line is the command as typed, without its slash
// ("persist off"). Answered with DundReply, or an ack with the error (no
// such session, a name dund does not have).
type DundCommand struct {
	Line string `json:"line"`
}

// DundReply is a DundCommand's answer, as text for the person: a client
// shows it as it shows the reply to an engine's command.
//
// Open, when set, names a session for the asking client to open instead
// of this one (/new, /resume <id>): a client that can switch sessions
// (the TUI, the web app) opens it; one that cannot (an ACP editor: the
// protocol has no agent-initiated switch) shows Text, which says how, and
// stays on its session. An older client ignores the field, and Text still
// names the session.
type DundReply struct {
	Text string `json:"text"`
	Open string `json:"open,omitempty"`
}
