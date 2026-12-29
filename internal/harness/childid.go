package harness

import (
	"strconv"

	"github.com/iodesystems/dun/proto"
)

// A sub-agent is a session (Carl 2026-12-17; docs/sessions.md "Sub-agents
// are sessions"). Its session id is its parent's and its number,
// `<parent>.<n>` (built by proto.ChildSession, read by
// proto.ParseChildSession, the one read of the shape), and its transcript the file every child has had,
// `<parent>.sub<n>.jsonl` beside its parent's: a child from before the
// change is a session by the same id, with no file moved.
//
// One level: a sub-agent does not spawn, so an id has at most one dot.

// sessionFileName is id's transcript's name in its sessions directory.
func sessionFileName(id string) string {
	if p, n, ok := proto.ParseChildSession(id); ok {
		return p + ".sub" + strconv.Itoa(n) + ".jsonl"
	}
	return id + ".jsonl"
}

// sessionAddress is a session's address in a prompt: its id, or a
// placeholder for a session with no file (tests, in memory).
func sessionAddress(id string) string {
	if id == "" {
		return "<session>"
	}
	return id
}
