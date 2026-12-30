package harness

// recordhistory.go — a reader's history with the record's seqs and texts
// (docs/dun-acp.md "The incremental load", I2b). SessionHistory's span is
// the transcript's entries. Each item carries the record seq of its
// entry's line, and an entry the transcript changed in place (a rehead's
// stub, a clip, setText) has the record's text: what entered the store,
// what the person saw live. An entry the record does not have yet (its
// line comes after the transcript's) has seq 0 and the transcript's text.

import (
	"bytes"
	"encoding/json"
	"os"
	"slices"
	"strings"

	"github.com/iodesystems/agentkit/agent"
)

// recordAt is an entry's line in the record and its seq.
type recordAt struct {
	seq  uint64
	line []byte
}

// lineKey is the recordKey of an entry line: its ID read off the line's
// start when encodeLocked wrote one there (`{"ID":"<id>",`, no escape),
// else from a decode of the line's key fields.
func lineKey(line []byte) (string, bool) {
	const pre = `{"ID":"`
	if rest, ok := bytes.CutPrefix(line, []byte(pre)); ok {
		if i := bytes.IndexByte(rest, '"'); i > 0 && bytes.IndexByte(rest[:i], '\\') < 0 {
			return string(rest[:i]), true
		}
	}
	var e lightEntry
	if json.Unmarshal(line, &e) != nil {
		return "", false
	}
	return e.key(), true
}

// recordLines is the record's entry lines by key, for the transcript at
// path; nil when it has no record.
func recordLines(path string) map[string]recordAt {
	var out map[string]recordAt
	scanRecord(path, func(seq uint64, line []byte, m *recordMark) {
		if m != nil {
			return
		}
		if k, ok := lineKey(line); ok {
			if out == nil {
				out = map[string]recordAt{}
			}
			out[k] = recordAt{seq, line}
		}
	})
	return out
}

// linesByKey is the transcript at path's lines by key.
func linesByKey(path string) map[string][]byte {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	out := map[string][]byte{}
	for len(data) > 0 {
		line := data
		if i := bytes.IndexByte(data, '\n'); i >= 0 {
			line, data = data[:i], data[i+1:]
		} else {
			data = nil
		}
		if k, ok := lineKey(line); ok {
			out[k] = line
		}
	}
	return out
}

// sameLine says the record's line is the transcript's for the entry: the
// same bytes, or with "dunItems" before the closing brace (enterLocked).
func sameLine(rec, tr []byte) bool {
	if bytes.Equal(rec, tr) {
		return true
	}
	n := len(tr) - 1
	return n > 0 && len(rec) > n && bytes.Equal(rec[:n], tr[:n]) && rec[n] == ','
}

// withRecord gives st's entries, read from the transcript at path, the
// record's text where the transcript changed them in place, and returns
// each entry's record seq by key (nil: no record). A line is decoded only
// when its bytes differ from the transcript's.
func (st *sessionStore) withRecord(path string) map[string]uint64 {
	rec := recordLines(path)
	if rec == nil {
		return nil
	}
	tr := linesByKey(path)
	seqs := make(map[string]uint64, len(rec))
	for i, e := range st.entries {
		k := recordKey(e.ID, string(e.Kind), e.CreatedAt)
		at, ok := rec[k]
		if !ok {
			continue
		}
		seqs[k] = at.seq
		if sameLine(at.line, tr[k]) {
			continue
		}
		var orig agent.Entry
		if json.Unmarshal(at.line, &orig) != nil || orig.Kind != e.Kind {
			continue
		}
		st.entries[i].Content, st.entries[i].Parts = st.resolved(orig.Content), st.loadMedia(orig.Parts)
	}
	return seqs
}

// resolved is content as the store holds it in memory: a blob ref read.
func (st *sessionStore) resolved(content string) string {
	if !strings.HasPrefix(content, blobMarker) {
		return content
	}
	if full, ok := st.readBlob(content); ok {
		return full
	}
	return "[dun: session blob missing]"
}

// HistoryAfter is the history items of the record's entries after record
// seq after, in the record's order, each with its seq: what entered the
// session since a client that has everything up to after (docs/dun-acp.md
// "The incremental load", I2c). An entry a fold or a drop took from the
// transcript since is here too, as it entered; a rehead's stub is its
// original. dropped are the seqs, at or below after, of entries dropped
// since (a drop mark): the client removes them. ok is false when the
// record cannot say what came after after: no record; after is not one
// of its seqs (the cap removed it, or another record); a gap or cleared
// mark after it (a fold it did not see, a /clear); or more than max
// entries after it. The caller then loads in full. Only the lines up
// to after are read for their keys, not decoded whole.
func HistoryAfter(sessionFile string, after uint64, max int) (items []HistoryItem, dropped []uint64, ok bool) {
	st := &sessionStore{path: sessionFile, onDisk: -1} // its blob and media readers
	var entries []agent.Entry
	seqs := map[string]uint64{}
	gone := map[string]bool{} // ids dropped after after
	broken, seen := false, false
	scanRecord(sessionFile, func(seq uint64, line []byte, m *recordMark) {
		if broken {
			return
		}
		if m != nil {
			switch {
			case seq > after && (m.Mark == markGap || m.Mark == markCleared):
				broken = true
			case seq > after && m.Mark == markDrop:
				gone[m.Entry] = true
			}
			return
		}
		if seq <= after {
			seen = seen || seq == after // W is an entry's seq
			if k, kok := lineKey(line); kok {
				seqs[k] = seq
			}
			return
		}
		if len(entries) >= max {
			broken = true
			return
		}
		var e agent.Entry
		if json.Unmarshal(line, &e) != nil {
			return
		}
		e.Content, e.Parts = st.resolved(e.Content), st.loadMedia(e.Parts)
		entries = append(entries, e)
		seqs[recordKey(e.ID, string(e.Kind), e.CreatedAt)] = seq
	})
	if broken || !seen {
		return nil, nil, false
	}
	kept := entries[:0]
	for _, e := range entries {
		if e.Kind == kindRecap || e.Kind == kindTurnError || (e.ID != "" && gone[e.ID]) {
			continue
		}
		kept = append(kept, e)
	}
	for id := range gone {
		if s, have := seqs[id]; have && s <= after {
			dropped = append(dropped, s)
		}
	}
	slices.Sort(dropped)
	names := newClientNames(planFileOf(sessionFile))
	items = attachEdits(withSpawns(historyItemsSeq(kept, names, seqs), agentSpawns(sessionFile)), st.edits())
	return items, dropped, true
}
