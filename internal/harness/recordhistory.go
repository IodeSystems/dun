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
	"cmp"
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

// receivedAt is a received mark of the record (received.go) as a
// history read places it: its seq, the message's id and the person's
// words, and next and nextKey, the seq and key of the first entry line
// after it (0: none).
type receivedAt struct {
	seq, next         uint64
	id, text, nextKey string
}

// recordLines is the record's entry lines by key, for the transcript at
// path, nil when it has no record; and its received marks since its last
// cleared or gap mark, a dropped one left out.
func recordLines(path string) (map[string]recordAt, []receivedAt) {
	var out map[string]recordAt
	var recv []receivedAt
	open := map[int]bool{} // recv's indexes with no entry line after them yet
	scanRecord(path, func(seq uint64, line []byte, m *recordMark) {
		if m != nil {
			switch m.Mark {
			case markCleared, markGap:
				recv, open = nil, map[int]bool{}
			case markReceived:
				open[len(recv)] = true
				recv = append(recv, receivedAt{seq: seq, id: m.Entry, text: m.Text})
			case markDrop:
				recv = slices.DeleteFunc(recv, func(r receivedAt) bool { return r.id == m.Entry })
				open = map[int]bool{}
				for i, r := range recv {
					if r.next == 0 {
						open[i] = true
					}
				}
			}
			return
		}
		k, ok := lineKey(line)
		for i := range open {
			recv[i].next, recv[i].nextKey = seq, k
		}
		clear(open)
		if ok {
			if out == nil {
				out = map[string]recordAt{}
			}
			out[k] = recordAt{seq, line}
		}
	})
	return out, recv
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
// each entry's record seq by key (nil: no record) and the record's
// received marks (withReceived). A line is decoded only when its bytes
// differ from the transcript's.
func (st *sessionStore) withRecord(path string) (map[string]uint64, []receivedAt) {
	rec, recv := recordLines(path)
	if rec == nil {
		return nil, recv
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
	return seqs, recv
}

// withReceived puts the record's received messages in a full history's
// items (docs/dun-acp.md "The incremental load", the person's message is
// received first). A received message sits at its mark, with the mark's
// seq and the person's words: its entry's item (the model's copy, maybe
// rewritten) moves there, its parts with it; with no entry item (its
// turn failed or stopped before the entry, or the entry was written
// after the transcript was read) it is a new user item, unless it was
// folded away: its next entry line is not in the transcript (seqs, its
// entries' record seqs by key) and older than the transcript's newest
// entry (r). It returns the items and R with the seqs of the received
// messages it put in.
func withReceived(items []HistoryItem, recv []receivedAt, seqs map[string]uint64, r uint64) ([]HistoryItem, uint64) {
	maxR := r
	for _, rc := range recv {
		it := HistoryItem{Kind: "user", ID: rc.id}
		if i := slices.IndexFunc(items, func(it HistoryItem) bool { return it.Kind == "user" && it.ID == rc.id }); i >= 0 {
			it = items[i]
			items = slices.Delete(items, i, i+1)
		} else if _, kept := seqs[rc.nextKey]; rc.next != 0 && rc.next <= r && !kept {
			continue // folded
		}
		it.Content, it.RecordSeq = rc.text, rc.seq
		at := slices.IndexFunc(items, func(it HistoryItem) bool { return it.RecordSeq > rc.seq })
		if at < 0 {
			at = len(items)
		}
		items = slices.Insert(items, at, it)
		maxR = max(maxR, rc.seq)
	}
	return items, maxR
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

// RecordTail is the record after a record seq (HistoryAfter).
type RecordTail struct {
	// Items are the history items of the record's entries after the seq,
	// in the record's order, each with its seq.
	Items []HistoryItem
	// Dropped are the entries at or below it the record says were
	// dropped (a drop mark, before or after it), in seq order: the client
	// removes those it still has.
	Dropped []DroppedEntry
	// Open are the tool calls at or below it with no result in the
	// record: running as far as a client that has them knows. Its bridge
	// ends them when no turn runs (internal/acp orphans.go), as it does
	// for a full history's (Carl 2026-12-18: a call left running).
	Open []string
	// Last is the seq of the record's last line the read saw (R): an
	// entry event with a seq at or below it is in Items, or was before
	// the seq asked after.
	Last uint64
}

// DroppedEntry is an entry dropped from the session (dropEntry: a
// person's message the engine gave back), by its record seq: the client
// removes the line that carries the seq and the message it names
// (docs/dun-acp.md "The incremental load", R4).
type DroppedEntry struct {
	Seq uint64
}

// HistoryAfter is the record after record seq after: what entered the
// session since a client that has everything up to after (docs/dun-acp.md
// "The incremental load", I2c). An entry a fold or a drop took from the
// transcript since is here too, as it entered; a rehead's stub is its
// original. ok is false when the record cannot say what came after
// after: no record; after is not one of its seqs (the cap removed it, or
// another record); a gap or cleared mark after it (a fold it did not
// see, a /clear); or more than max entries after it. The caller then
// loads in full. Only the lines up to after are read for their keys (a
// tool call's or result's for its call id), not decoded whole.
func HistoryAfter(sessionFile string, after uint64, max int) (tail RecordTail, ok bool) {
	st := &sessionStore{path: sessionFile, onDisk: -1} // its blob and media readers
	var entries []agent.Entry
	seqs := map[string]uint64{}
	gone := map[string]bool{}        // ids dropped after after
	goneBefore := map[string]bool{}  // ids dropped at or before it
	openBelow := map[string][]byte{} // call id: the line of a call at or below after with no result yet
	received := map[string]int{}     // received messages' ids: their index in entries (-1: at or below after); each sits at its mark
	broken, seen := false, false
	scanRecord(sessionFile, func(seq uint64, line []byte, m *recordMark) {
		if broken {
			return
		}
		tail.Last = seq
		if m != nil {
			switch {
			case seq > after && (m.Mark == markGap || m.Mark == markCleared):
				broken = true
			case seq > after && m.Mark == markDrop:
				gone[m.Entry] = true
			case m.Mark == markDrop:
				goneBefore[m.Entry] = true
			case m.Mark == markReceived:
				received[m.Entry] = -1
				seqs[m.Entry] = seq // the message's seq: its entry's line, later, does not change it
				if seq <= after {
					seen = seen || seq == after // W may be a received message's seq (its echo's line)
				} else if len(entries) >= max {
					broken = true
				} else {
					received[m.Entry] = len(entries)
					entries = append(entries, agent.Entry{ID: m.Entry, Kind: agent.KindUser, Content: m.Text})
				}
			}
			return
		}
		if seq <= after {
			seen = seen || seq == after // W is an entry's seq
			if k, kok := lineKey(line); kok {
				if _, recv := received[k]; !recv {
					seqs[k] = seq
				}
			}
			if kind, call := callOf(line); call != "" {
				switch kind {
				case agent.KindToolCall:
					openBelow[call] = slices.Clone(line)
				case agent.KindToolResult:
					delete(openBelow, call)
				}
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
		if at, recv := received[e.ID]; recv && e.Kind == agent.KindUser {
			// The model's copy of a received message: the item stays at
			// its mark, with the mark's seq and words, and takes the
			// entry's parts. At or below after, the client has it.
			if at >= 0 {
				entries[at].Parts = st.loadMedia(e.Parts)
			}
			return
		}
		seqs[recordKey(e.ID, string(e.Kind), e.CreatedAt)] = seq
		e.Content, e.Parts = st.resolved(e.Content), st.loadMedia(e.Parts)
		entries = append(entries, e)
	})
	if broken || !seen {
		return RecordTail{}, false
	}
	// A recap's summary is the entry the store writes just before the
	// recap's citation (sessionStore.recap). It is left out: it replaces
	// entries the client has, no live update said it, and its commit is
	// not sent, so the client keeps the originals as it showed them.
	kept := entries[:0:0]
	answered := map[string]bool{} // calls with a result after after
	for i, e := range entries {
		if e.Kind == agent.KindToolResult {
			answered[e.ToolCallID] = true
		}
		summary := i+1 < len(entries) && entries[i+1].Kind == kindRecap
		if summary || e.Kind == kindRecap || e.Kind == kindTurnError || (e.ID != "" && gone[e.ID]) {
			continue
		}
		kept = append(kept, e)
	}
	for id := range gone {
		goneBefore[id] = true
	}
	for id := range goneBefore { // every drop of an entry at or below after
		if s, have := seqs[id]; have && s <= after {
			tail.Dropped = append(tail.Dropped, DroppedEntry{Seq: s})
		}
	}
	slices.SortFunc(tail.Dropped, func(a, b DroppedEntry) int { return cmp.Compare(a.Seq, b.Seq) })
	// The calls open at after go through the items too, so a result after
	// after is named as its call was (ask_user: clientNames), and are then
	// left out: the client has them.
	openAt := map[string]bool{}
	var calls []agent.Entry
	for id, line := range openBelow {
		var e agent.Entry
		if json.Unmarshal(line, &e) == nil {
			e.Content, e.Reasoning = st.resolved(e.Content), "" // its reasoning item would stay
			calls = append(calls, e)
			openAt[id] = true
			if !answered[id] {
				tail.Open = append(tail.Open, id)
			}
		}
	}
	slices.Sort(tail.Open)
	names := newClientNames(planFileOf(sessionFile))
	items := historyItemsSeq(append(calls, kept...), names, seqs)
	items = slices.DeleteFunc(items, func(it HistoryItem) bool { return it.Kind == "tool_call" && openAt[it.CallID] })
	tail.Items = attachEdits(withSpawns(items, agentSpawns(sessionFile)), st.edits())
	return tail, true
}

// callOf is a record line's kind and tool call id when it is a tool call
// or result, decoded only then.
func callOf(line []byte) (agent.EntryKind, string) {
	if !bytes.Contains(line, []byte(`"Kind":"tool_`)) {
		return "", ""
	}
	var e struct {
		Kind       agent.EntryKind
		ToolCallID string
	}
	if json.Unmarshal(line, &e) != nil || (e.Kind != agent.KindToolCall && e.Kind != agent.KindToolResult) {
		return "", ""
	}
	return e.Kind, e.ToolCallID
}
