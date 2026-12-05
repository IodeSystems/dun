// Package foldfix is the fold fixture: a session's history just before a fold,
// with the numbers the fold was shaped by and the state a fold is told
// (harness.foldTask), so a change to the fold can be run on real sessions
// offline and scored before it meets a benchmark.
//
// One file per case, JSON, gzip-compressed when the name ends in .gz. Two
// sources write them:
//
//   - FromEvents cuts one from a trial's engine event log (agent/dun.jsonl).
//     The log is not the session store, so the cut is a reconstruction; the
//     fixture's Trimmed lists what it could not carry (see FromEvents).
//   - The engine writes one at every fold when DUN_FOLD_DUMP names a
//     directory (harness/foldfixdump.go): the store's own entries, exact.
//
// The runner is in harness (foldfix_test.go): offline with a fake summarizer
// in CI, live against an endpoint when DUN_FOLD_EVAL_URL is set.
package foldfix

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/iodesystems/agentkit/agent"
)

// Version is the fixture format's version.
const Version = 1

// Fixture is one case.
type Fixture struct {
	V      int    `json:"v"`
	Name   string `json:"name"`
	Source string `json:"source,omitempty"` // where it was cut from
	// At is the event the fixture stops before (an RFC 3339 time), and Note
	// what happened there in the source run.
	At   string `json:"at,omitempty"`
	Note string `json:"note,omitempty"`

	// The numbers the fold was shaped by, in tokens.
	Window int `json:"window"`
	// Budget is the Shaper's BudgetTokens: the window less the response's
	// reserve and the measured per-request overhead.
	Budget                int     `json:"budget"`
	Reserve               int     `json:"reserve,omitempty"`
	Overhead              int     `json:"overhead,omitempty"`
	CharsPerToken         float64 `json:"chars_per_token"`
	FoldKeepPct           int     `json:"fold_keep_pct,omitempty"`
	PreserveLastMessages  int     `json:"preserve_last_messages,omitempty"`
	PreserveLastToolCalls int     `json:"preserve_last_tool_calls,omitempty"`
	LODChars              int     `json:"lod_chars,omitempty"`

	// What a fold is told (harness.foldTask).
	System string    `json:"system,omitempty"`
	Ask    string    `json:"ask,omitempty"`
	Later  []string  `json:"later,omitempty"` // mid-turn corrections
	Plan   []PlanRow `json:"plan,omitempty"`
	// Effort is the fold's effort in the source run ("none", "low"), for a
	// live run that wants to reproduce it.
	Effort string `json:"effort,omitempty"`

	// Entries are the session's history, oldest first.
	Entries []Entry `json:"entries"`
	// Trimmed says what the fixture does not carry as it was.
	Trimmed []string `json:"trimmed,omitempty"`
}

// PlanRow is one plan node.
type PlanRow struct {
	Title    string `json:"title"`
	Status   string `json:"status,omitempty"`
	DoneWhen string `json:"done_when,omitempty"`
}

// Entry is one history entry: agent.Entry's fields a fold reads.
type Entry struct {
	ID         string `json:"id"`
	Kind       string `json:"kind"`
	Content    string `json:"content"`
	ToolName   string `json:"tool_name,omitempty"`
	ToolCallID string `json:"tool_call_id,omitempty"`
	Tag        string `json:"tag,omitempty"`
	CreatedAt  int64  `json:"created_at"`
}

// Agent is e as agentkit's entry.
func (e Entry) Agent() agent.Entry {
	return agent.Entry{ID: e.ID, Kind: agent.EntryKind(e.Kind), Content: e.Content, ToolName: e.ToolName,
		ToolCallID: e.ToolCallID, Tag: e.Tag, CreatedAt: e.CreatedAt}
}

// FromAgent is agentkit's entry as a fixture entry (media parts are not kept).
func FromAgent(e agent.Entry) Entry {
	return Entry{ID: e.ID, Kind: string(e.Kind), Content: e.Content, ToolName: e.ToolName,
		ToolCallID: e.ToolCallID, Tag: e.Tag, CreatedAt: e.CreatedAt}
}

// Chars is the history's size in characters.
func (f *Fixture) Chars() int {
	n := 0
	for _, e := range f.Entries {
		n += len(e.Content)
	}
	return n
}

// Load reads a fixture; a name ending in .gz is gunzipped.
func Load(path string) (*Fixture, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if strings.HasSuffix(path, ".gz") {
		zr, err := gzip.NewReader(bytes.NewReader(b))
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		if b, err = io.ReadAll(zr); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
	}
	var f Fixture
	if err := json.Unmarshal(b, &f); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if f.V != Version {
		return nil, fmt.Errorf("%s: fixture version %d, want %d", path, f.V, Version)
	}
	if f.CharsPerToken <= 0 {
		f.CharsPerToken = 4
	}
	return &f, nil
}

// LoadGlob loads every fixture pattern matches, in name order.
func LoadGlob(pattern string) ([]*Fixture, error) {
	paths, err := filepath.Glob(pattern)
	if err != nil {
		return nil, err
	}
	sort.Strings(paths)
	var out []*Fixture
	for _, p := range paths {
		f, err := Load(p)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, nil
}

// Save writes f to path, gzipped when the name ends in .gz.
func (f *Fixture) Save(path string) error {
	f.V = Version
	b, err := json.Marshal(f)
	if err != nil {
		return err
	}
	if strings.HasSuffix(path, ".gz") {
		var buf bytes.Buffer
		zw, _ := gzip.NewWriterLevel(&buf, gzip.BestCompression)
		if _, err := zw.Write(b); err != nil {
			return err
		}
		if err := zw.Close(); err != nil {
			return err
		}
		b = buf.Bytes()
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o644)
}

// RatioEstimator estimates tokens at a fixed characters-per-token ratio: the
// source run's measured one, so the fixture's budget arithmetic is the run's.
type RatioEstimator float64

// Estimate is len(s) / the ratio, rounded up.
func (r RatioEstimator) Estimate(s string) int {
	if len(s) == 0 {
		return 0
	}
	cpt := float64(r)
	if cpt <= 0 {
		cpt = 4
	}
	return int(float64(len(s))/cpt) + 1
}
