package proto

// dun msg (cmd/dun/msgcmd.go): messages between dun sessions and anything
// outside them — a shell, a script, another agent — through dund (USER
// 2026-11-04). A listener is a name a client holds while it listens: dund
// gives it a token, streams it what is sent to the name, and forgets both
// when the client stops. A dund restart does not end it: the name, the token
// and the unread messages are on disk, and the client listens again with its
// token and the last seq it read (Carl 2026-12-09, docs/decisions.md).
// Sessions see listeners in dun_list and reach them with dun_msg.

func init() {
	command[MsgListen]("msg_listen")
	command[MsgWho]("msg_who")
	command[MsgSend]("msg_send")
	command[MsgAck]("msg_ack")
	event[MsgToken]("msg_token")
	event[MsgIn]("msg_in")
	event[MsgWhoList]("msg_who")
	event[MsgSent]("msg_sent")
}

// MsgListen claims Name for this connection. Answered with a MsgToken, then
// a MsgIn for each message sent to the name, until the connection closes. A
// name another listener holds, or a live session's, is refused.
//
// A name no connection holds, kept by a dund restart, is its owner's to
// take again; with its Token, the messages up to After (a MsgIn.Seq the
// client read) are dropped and the rest sent. Ack: the client sends MsgAck
// for what it read, and dund keeps each message until then; without it (a
// client before it) a message is dropped once queued to the connection.
type MsgListen struct {
	Name  string `json:"name"`
	Token string `json:"token,omitempty"`
	After int64  `json:"after,omitempty"`
	Ack   bool   `json:"ack,omitempty"`
}

// MsgToken is a listener's: the token sends as its name (MsgSend.Token).
// Resumed: the name was kept across a dund restart, and its token.
type MsgToken struct {
	Name    string `json:"name"`
	Token   string `json:"token"`
	Resumed bool   `json:"resumed,omitempty"`
}

// MsgIn is one message to a listener. From is the sender's name: a
// session's (as dun_list names it), a listener's, or "cli". Seq numbers the
// listener's messages, rising; 0 from a dund before it.
type MsgIn struct {
	From string `json:"from"`
	Text string `json:"text"`
	Seq  int64  `json:"msg_seq,omitempty"` // "seq" is the envelope's
}

// MsgAck says listener Name read its messages up to Seq: dund drops them.
// Unanswered unless it has a cid.
type MsgAck struct {
	Name string `json:"name"`
	Seq  int64  `json:"seq"`
}

// MsgWho asks for everything a message can go to.
type MsgWho struct{}

// MsgWhoList answers MsgWho: the caller's live sessions, and the listeners.
type MsgWhoList struct {
	Sessions  []PeerSession `json:"sessions"`
	Listeners []string      `json:"listeners"`
}

// MsgSend sends Text to To (a session's name or id, or a listener's name),
// as the listener Token names, else as "cli". An idle session is woken unless
// NoWake.
type MsgSend struct {
	Token  string `json:"token,omitempty"`
	To     string `json:"to"`
	Text   string `json:"text"`
	NoWake bool   `json:"no_wake,omitempty"`
}

// MsgSent answers MsgSend: who it reached, and what happened there.
type MsgSent struct {
	To     string `json:"to"`
	Detail string `json:"detail"`
}
