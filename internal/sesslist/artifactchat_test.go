package sesslist

import (
	"testing"

	"github.com/iodesystems/dun/internal/harness"
)

// An artifact chat records its ownership chain as a session with its
// chats: parent -> sub-agent -> artifact chat, in order, with the
// artifact chat in chat[]. A chat with no parent records no chain.
func TestArtifactChatRecordedAsSessionWithChatsUnderParent(t *testing.T) {
	const parent, child = "1m9aaa", "1m9aaa.1"
	rows := []Row{
		{ID: parent, Workspace: "/src/dun", Status: "running"},
		// The artifact chat's sub-agent session: dund gives its parent
		// and its brief's first line (Row.Live), the brief StartArtifactChat
		// built around harness.ArtifactBriefPrefix.
		{ID: child, Workspace: "/src/dun", Status: "running", SpawnedBy: parent, Agent: 1, Title: harness.ArtifactBriefPrefix + "/src/dun/linked.md. The file is the document this chat is about; read it before answering."},
		// An ordinary sub-agent of the same parent, after it.
		{ID: "1m9aaa.2", Workspace: "/src/dun", Status: "running", SpawnedBy: parent, Agent: 2, Title: "Write the parser"},
	}

	got := SessionsWithChats(rows)
	if len(got) != 1 {
		t.Fatalf("%d sessions, want 1: %+v", len(got), got)
	}
	s := got[0]
	if s.Session.ID != parent {
		t.Fatalf("session %q, want parent %q", s.Session.ID, parent)
	}
	if len(s.Chat) != 3 {
		t.Fatalf("chat[] = %+v, want sub-agent, artifact chat, sub-agent", s.Chat)
	}
	// In order: the sub-agent, the artifact chat it hosts, then the
	// next sub-agent.
	sub, art, other := s.Chat[0], s.Chat[1], s.Chat[2]
	if sub.ID != child || sub.Parent != parent || sub.Agent != 1 || sub.Artifact || sub.File != "" {
		t.Errorf("sub-agent chat %+v, want %q under %q, agent 1, no file", sub, child, parent)
	}
	if !art.Artifact || art.ID != child || art.Parent != child || art.Agent != 1 {
		t.Errorf("artifact chat %+v, want artifact %q hosted by %q, agent 1", art, child, child)
	}
	if art.File != "/src/dun/linked.md" {
		t.Errorf("artifact file %q, want /src/dun/linked.md", art.File)
	}
	if other.ID != "1m9aaa.2" || other.Parent != parent || other.Artifact {
		t.Errorf("other chat %+v, want ordinary sub-agent 2 under %q", other, parent)
	}

	// Detached: a chat with no parent records no chain — a session of
	// its own, with no chats under it, even when its brief names a file.
	detached := SessionsWithChats([]Row{
		{ID: "1m9bbb", Workspace: "/src/dun", Status: "saved", Title: harness.ArtifactBriefPrefix + "/src/dun/linked.md. The file is the document."},
	})
	if len(detached) != 1 || detached[0].Session.ID != "1m9bbb" || len(detached[0].Chat) != 0 {
		t.Errorf("detached: %+v, want one parentless session with no chat", detached)
	}

	// The brief prefix is the harness's, so a brief built by
	// StartArtifactChat is recognised: same prefix, same file.
	if got, ok := artifactFile(harness.ArtifactBriefPrefix + "doc.md. The file"); !ok || got != "doc.md" {
		t.Errorf("artifactFile = %q, %v; want doc.md, true", got, ok)
	}
}
