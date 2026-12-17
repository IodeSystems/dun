package harness

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/iodesystems/agentkit/agent"
)

// A finished session's transcript, for a reader outside the session (`dun
// transcripts check`, docs/transcripts.md): what /session-review reads
// (reviewLog), from a file.

// ReadTranscript is the log of the session in file: the file and its recap
// archives, by time, each entry once, without the person's commands and the
// messages delivered inside a result.
func ReadTranscript(file string) ([]agent.Entry, error) {
	if _, err := os.Stat(file); err != nil {
		return nil, err
	}
	s, err := openSessionStore(file)
	if err != nil {
		return nil, err
	}
	return logEntries(s.entries, file), nil
}

// logEntries is entries with file's recap archives added, sorted by time,
// each once, the commands and deliveries left out.
func logEntries(entries []agent.Entry, file string) []agent.Entry {
	if file != "" {
		archives, _ := filepath.Glob(strings.TrimSuffix(file, ".jsonl") + ".recap*.jsonl")
		for _, a := range archives {
			if s, err := openSessionStore(a); err == nil {
				entries = append(entries, s.entries...)
			}
		}
	}
	seen := map[string]bool{}
	out := entries[:0:0]
	for _, e := range entries {
		// The person's commands (a review among them) and the messages
		// delivered inside a result are not the session's work.
		if e.ID != "" && seen[e.ID] || e.Kind == kindCommand || e.Kind == kindDelivered {
			continue
		}
		seen[e.ID] = true
		out = append(out, e)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].CreatedAt < out[j].CreatedAt })
	return out
}

// SubSessionFiles are the transcripts of file's sub-agents
// (childSessionFile: <stem>.subN.jsonl beside it), by N.
func SubSessionFiles(file string) []string {
	stem := strings.TrimSuffix(filepath.Base(file), ".jsonl")
	re := regexp.MustCompile(`^` + regexp.QuoteMeta(stem) + `\.sub([0-9]+)\.jsonl$`)
	ents, _ := os.ReadDir(filepath.Dir(file))
	type sub struct {
		n    int
		path string
	}
	var subs []sub
	for _, e := range ents {
		if m := re.FindStringSubmatch(e.Name()); m != nil {
			n, _ := strconv.Atoi(m[1])
			subs = append(subs, sub{n, filepath.Join(filepath.Dir(file), e.Name())})
		}
	}
	sort.Slice(subs, func(i, j int) bool { return subs[i].n < subs[j].n })
	out := make([]string, len(subs))
	for i, s := range subs {
		out[i] = s.path
	}
	return out
}

// TurnStart says whether e starts a turn: a person's message, not one typed
// mid-turn (reviewCalls numbers turns so).
func TurnStart(e agent.Entry) bool { return e.Kind == agent.KindUser && !midTurnUser(e) }

// MidTurn says whether e is a message the person typed while a turn ran.
func MidTurn(e agent.Entry) bool { return midTurnUser(e) }

// FindSessionFile is session id's file in dir: the id, or a prefix only one
// id has (reviewFind's rule).
func FindSessionFile(dir, id string) (string, error) {
	return findSessionIn(dir, id)
}
