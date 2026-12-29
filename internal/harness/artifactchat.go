package harness

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/iodesystems/dun/proto"
)

// An artifact chat is a chat with a file linked from a chat in a parent
// session, owned through that parent session (feature CA): it is a
// sub-agent of the parent, not a detached conversation about the file.
// The child is spawned on the brief path (agentRunBrief, as dunctl agent
// run --brief), so it carries no plan step and is reached by child number.
// Its session id is <parent>.<n> (childid.go), which is the ownership
// chain: parent session -> sub-agent -> artifact chat. The recording of
// the chain as a session with its chats (session, chat[]) is the
// recording subtask's; this entry point spawns the child and returns
// the record of the spawn.

// ArtifactBriefPrefix opens every artifact chat's brief (its first
// line, the Title a sub-agent's session row carries). sesslist uses it
// to recognise an artifact chat among sub-agent rows, so the brief and
// the recording cannot drift apart.
const ArtifactBriefPrefix = "Chat with the artifact at "

// ArtifactChat is one artifact chat's ownership record: the parent
// session that carried the link, the sub-agent it spawned, and the
// file bound as its document.
type ArtifactChat struct {
	Parent  string // the parent session id
	Session string // the child session id: <parent>.<Agent>
	Agent   int    // the child number under the parent
	File    string // the linked file, resolved against the workspace
	Message string // the first message; "" when the caller gave none
	Queued  bool   // no sub-agent slot was free: the spawn waits for one, and Session/Agent are not assigned yet
}

// StartArtifactChat chats with file as an artifact under h: a sub-agent
// owned by h's session, whose brief binds it to the file and carries
// message as its first message. When no sub-agent slot is free the
// spawn is queued (Queued, no Session/Agent yet) and starts when one
// frees. h must be a parent session: a
// sub-agent cannot spawn, and a session with no id (in memory) has no
// parent to own the chat. file must be an existing regular file,
// relative to the workspace or absolute.
func (h *Harness) StartArtifactChat(file, message string) (ArtifactChat, error) {
	if h.parent != nil {
		return ArtifactChat{}, fmt.Errorf("artifact chat: a sub-agent cannot start an artifact chat: it is not a parent session")
	}
	parent := h.SessionID()
	if parent == "" {
		return ArtifactChat{}, fmt.Errorf("artifact chat: no parent session: chat with a linked file from a parent session")
	}
	if strings.TrimSpace(file) == "" {
		return ArtifactChat{}, fmt.Errorf("artifact chat: a file is needed (chat with a linked file)")
	}
	resolved := file
	if !filepath.IsAbs(resolved) {
		resolved = filepath.Join(h.Workspace(), resolved)
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return ArtifactChat{}, fmt.Errorf("artifact chat: %s: %w", file, err)
	}
	if info.IsDir() {
		return ArtifactChat{}, fmt.Errorf("artifact chat: %s is a directory, not a file", file)
	}
	if !info.Mode().IsRegular() {
		return ArtifactChat{}, fmt.Errorf("artifact chat: %s is not a regular file", file)
	}
	message = strings.TrimSpace(message)
	brief := fmt.Sprintf("%s%s. The file is the document this chat is about; read it before answering.", ArtifactBriefPrefix, resolved)
	if message != "" {
		brief += "\n\n" + message
	}
	// The child agentRunBrief starts; find the one this call added so
	// the returned chain names it, not a child from an earlier spawn.
	before := 0
	for _, sa := range h.agentList() {
		if sa.num > before {
			before = sa.num
		}
	}
	out, err := h.agentRunBrief(brief, stepDispatch{})
	if err != nil {
		return ArtifactChat{}, err
	}
	// At agents.max the spawn is queued, not started: agentRunBrief
	// reports that in its return string with a nil error and no child
	// on record yet. Surface the queue instead of claiming a start.
	if strings.HasPrefix(out, "queued:") {
		return ArtifactChat{Parent: parent, File: resolved, Message: message, Queued: true}, nil
	}
	for _, sa := range h.agentList() {
		if sa.num > before {
			return ArtifactChat{Parent: parent, Session: proto.ChildSession(parent, sa.num), Agent: sa.num, File: resolved, Message: message}, nil
		}
	}
	return ArtifactChat{}, fmt.Errorf("artifact chat: the sub-agent started but no child was recorded under %s", parent)
}
