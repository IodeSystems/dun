package harness

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/iodesystems/dun/internal/fsutil"
)

// A fork is a branch of the conversation only: the parent's transcript,
// copied byte-for-byte into a freshly claimed session file. Nothing else
// goes with it — no worktree, asks, ledger, file grants or plan, all of
// which are keyed to the parent's id and workspace. The parent is
// untouched and stays resumable. The fork link is a sidecar beside the
// fork's transcript, so the file scan that builds the session picker
// reads it with no dund change, and the dot in its name keeps it out of
// session listing (scanIDsIn). SessionPaths picks it up with the rest
// of the session's <id>.* files, so archive, restore and delete take
// it along.

// ForkLink is the <id>.fork.json sidecar of a forked session.
type ForkLink struct {
	ForkOf string    `json:"fork_of"` // the parent session's id
	At     time.Time `json:"at"`      // when the fork was made
}

// ForkFile returns the path for the .fork.json sidecar of session id.
func ForkFile(root, id string) string {
	return filepath.Join(RootDir(root), id+".fork.json")
}

// LoadForkLink reads the fork link of session id, or the zero ForkLink
// when the session is not a fork or its sidecar cannot be read.
func LoadForkLink(root, id string) ForkLink {
	data, err := os.ReadFile(ForkFile(root, id))
	if err != nil {
		return ForkLink{}
	}
	var link ForkLink
	if json.Unmarshal(data, &link) != nil || link.ForkOf == "" {
		return ForkLink{}
	}
	return link
}

// ForkSession copies the transcript of parentID under root into a
// freshly claimed session file and writes the fork's .fork.json sidecar
// naming the parent. It returns the fork's path and id.
//
// A parent with no transcript yet (a missing or empty file) is
// refused before anything is claimed, so a refused fork leaves no
// empty session behind.
func ForkSession(root, parentID string) (path, id string, err error) {
	if parentID == "" {
		return "", "", errors.New("no session to fork")
	}
	src := SessionFile(root, parentID)
	data, err := os.ReadFile(src)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", "", fmt.Errorf("session %s has no transcript", parentID)
		}
		return "", "", fmt.Errorf("read session %s: %w", parentID, err)
	}
	if len(data) == 0 {
		return "", "", fmt.Errorf("session %s has no transcript yet", parentID)
	}
	path, id = NewSessionFile(root)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		_ = os.Remove(path) // undo the claim: a failed fork is no session
		return "", "", fmt.Errorf("write fork %s: %w", id, err)
	}
	side, err := json.Marshal(ForkLink{ForkOf: parentID, At: time.Now().UTC()})
	if err != nil {
		_ = os.Remove(path)
		return "", "", err
	}
	if err := fsutil.WriteAtomic(ForkFile(root, id), side, 0o600); err != nil {
		_ = os.Remove(path)
		return "", "", fmt.Errorf("write fork link %s: %w", id, err)
	}
	return path, id, nil
}
