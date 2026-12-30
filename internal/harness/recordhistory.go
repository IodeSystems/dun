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
