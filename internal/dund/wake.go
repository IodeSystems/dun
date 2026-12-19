package dund

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// RecordedWork is what a stopped dund left for the next one, read from its
// state directory (dir, <home>/dund) without starting it: the sessions
// whose cut turn, question, sub-agents or held messages wait for a start
// (the registry's resume record, upgrade.go; or a transcript a crash cut
// mid-turn, which the next start resumes too), and the engines an earlier
// dund left running for the next to adopt (a live pid's socket in
// engines/). `dun dund wake` starts dund when either is not zero, so what
// a stop cut resumes with no client attached (Carl 2026-12-18: an upgrade
// needed a poke).
func RecordedWork(dir string) (sessions, engines int, err error) {
	b, err := os.ReadFile(filepath.Join(dir, "sessions.json"))
	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		return 0, 0, err
	default:
		var recs []record
		if err := json.Unmarshal(b, &recs); err != nil {
			return 0, 0, fmt.Errorf("registry %s: %w", filepath.Join(dir, "sessions.json"), err)
		}
		for _, r := range recs {
			// A crash leaves no record: a transcript cut mid-turn within
			// crashWindow is what the next start resumes (upgrade.go).
			if r.waits() || r.Workspace != "" && crashedMidTurn(r.Workspace, r.ID) {
				sessions++
			}
		}
	}
	ents, _ := os.ReadDir(filepath.Join(dir, "engines"))
	for _, e := range ents {
		pid, err := strconv.Atoi(strings.TrimSuffix(e.Name(), ".sock"))
		if err != nil || !strings.HasSuffix(e.Name(), ".sock") || pid <= 0 {
			continue
		}
		if syscall.Kill(pid, 0) == nil || errors.Is(syscall.Kill(pid, 0), syscall.EPERM) {
			engines++
		}
	}
	return sessions, engines, nil
}

// waits: the record holds something only a start delivers.
func (r record) waits() bool {
	return r.Resume != "" || r.Ask != nil || len(r.Agents) > 0 || len(r.Queued) > 0 || len(r.Held) > 0 || r.Fallback != nil
}
