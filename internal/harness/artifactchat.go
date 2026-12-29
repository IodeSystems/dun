package harness

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/iodesystems/dun/proto"
)

// An artifact chat is a chat with a file linked from a chat in a parent
// session, owned through that parent session (feature CA): a session dund
// spawns (6e; subject.go), SpawnedBy the parent, its subject
// "artifact:<the file>", not a detached conversation about the file. Its
// brief is its first message; its report at each turn's end reaches the
// parent as a message ("<chat> finished: …"), as a brief's child's does.
// One per (parent, file): a second chat with the same file is the first,
// told the new message.

// ArtifactBriefPrefix opens every artifact chat's brief (its first
// line, the Title a sub-agent's session row carries). sesslist uses it
// to recognise an artifact chat among sub-agent rows, so the brief and
// the recording cannot drift apart.
const ArtifactBriefPrefix = "Chat with the artifact at "

// ArtifactChat is one artifact chat's ownership record: the parent
// session that carried the link, the session dund spawned for it, and the
// file bound as its document.
type ArtifactChat struct {
	Parent  string // the parent session id
	Session string // the chat's session id
	Name    string // its name
	File    string // the linked file, resolved against the workspace
	Message string // the first message; "" when the caller gave none
	// Found: the chat with this file was open already; Message, if any,
	// was sent to it.
	Found bool
}

// StartArtifactChat chats with file as an artifact under h: a session
// SpawnedBy h's, whose brief binds it to the file and carries message.
// dund refuses it when h's children running are at agents.max (it would
// not start now). h must be a session dund runs; file an existing regular
// file, relative to the workspace or absolute.
func (h *Harness) StartArtifactChat(file, message string) (ArtifactChat, error) {
	if h.noSpawn() {
		return ArtifactChat{}, fmt.Errorf("artifact chat: %s", h.noSpawnWords("artifact chats", "it"))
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
	link, _ := h.cfg.Peers.(PlanOwnerLink)
	if link == nil {
		return ArtifactChat{}, errors.New("artifact chat: an artifact chat is a session dund starts, and this session runs without dund")
	}
	message = strings.TrimSpace(message)
	brief := fmt.Sprintf("%s%s. The file is the document this chat is about; read it before answering.", ArtifactBriefPrefix, resolved)
	if message != "" {
		brief += "\n\n" + message
	}
	ctx := context.Background()
	got, err := link.SpawnOwner(ctx, PlanSpawnRequest{Brief: brief, Subject: proto.ArtifactSubject + resolved, Folder: h.Workspace()})
	if err != nil {
		return ArtifactChat{}, fmt.Errorf("artifact chat: %w", err)
	}
	if got.Found && message != "" {
		if _, err := h.cfg.Peers.Send(ctx, 0, got.ID, message, true); err != nil {
			return ArtifactChat{}, fmt.Errorf("artifact chat: %w", err)
		}
	}
	return ArtifactChat{Parent: parent, Session: got.ID, Name: got.Name, File: resolved, Message: message, Found: got.Found}, nil
}
