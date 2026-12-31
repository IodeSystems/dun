package acpgw

// recordseq.go — the incremental load of a dun session (docs/dun-acp.md
// "The incremental load"). The bridge puts each entry's record seq on the
// entry's own update, _meta["dun/recordSeq"] (or on a session_info_update
// of its own for an entry whose update carries none); the newest one in
// the saved log is W. A load
// keeps the saved entries up to W's line, asks the agent for the
// record's entries after W, and appends them: the seqs continue, the
// file is cut at W's line and appended to.

import (
	"bytes"
	"cmp"
	"encoding/json"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The _meta keys (internal/acp loadafter.go).
const (
	recordSeqKey    = "dun/recordSeq"
	loadAfterCapKey = "dun/loadAfterSeq"
	afterSeqKey     = "dun/afterSeq"
	afterMaxKey     = "dun/max"
	droppedKey      = "dun/dropped"
)

var recordSeqMark = []byte(`"` + recordSeqKey + `"`)

// recordSeqOf is the record seq m carries, if it is an update that
// carries one.
func recordSeqOf(m msg) (uint64, bool) {
	if (m.raw != nil && !bytes.Contains(m.raw, recordSeqMark)) || m.updateKind() == "" {
		return 0, false
	}
	c := m.at != nil
	v := objectField(objectField(objectField(m.get("params"), "update", c), "_meta", c), recordSeqKey, c)
	seq, err := strconv.ParseUint(string(v), 10, 64)
	if err != nil || seq == 0 {
		return 0, false
	}
	return seq, true
}

// agentLoadsAfter reports whether the agent's initialize says it loads
// by record seq.
func agentLoadsAfter(initRes json.RawMessage) bool {
	var r struct {
		Caps struct {
			Meta map[string]json.RawMessage `json:"_meta"`
		} `json:"agentCapabilities"`
	}
	_ = json.Unmarshal(initRes, &r)
	return string(r.Caps.Meta[loadAfterCapKey]) == "true"
}

// loadedAfter is the agent's session/load answer's word: the replay was
// the record's entries after seq, and dropped the seqs of entries at or
// below it dropped since. 0: the replay was the whole conversation.
func loadedAfter(result json.RawMessage) (seq uint64, dropped []droppedEntry) {
	var r struct {
		Meta map[string]json.RawMessage `json:"_meta"`
	}
	if json.Unmarshal(result, &r) != nil {
		return 0, nil
	}
	_ = json.Unmarshal(r.Meta[afterSeqKey], &seq)
	_ = json.Unmarshal(r.Meta[droppedKey], &dropped)
	return seq, dropped
}

// droppedEntry is one of a load's dropped entries (_meta["dun/dropped"]):
// its record seq, and its text.
type droppedEntry struct {
	Seq   uint64 `json:"seq"`
	Text  string `json:"text,omitempty"`
	Later int    `json:"later,omitempty"`
}

// withTombstones removes from log the entries in dropped, at or below w,
// and reports whether it removed any. A dropped entry is a person's
// message the engine gave back (dropEntry): what goes is its seq line
// and its message, with the blocks that are not text right after it (its
// prompt's other blocks). Its message is found by its text, counted back
// from W's line: the user chunk of that text after Later others of it
// (dund counts them in the record). Not the chunks between the seq line
// before it and its own, nor the nearest of its text before its seq
// line: a turn's seqs come together at its end, after all its messages.
// A message not found is left.
func (s *session) withTombstones(dropped []droppedEntry, w uint64) bool {
	if len(dropped) == 0 {
		return false
	}
	at := map[uint64]int{} // record seq: its line
	wi := -1
	for i, m := range s.log {
		if seq, ok := recordSeqOf(m); ok {
			at[seq] = i
			if seq == w {
				wi = i
			}
		}
	}
	keep := make([]bool, len(s.log))
	for i := range keep {
		keep[i] = true
	}
	cut := false
	// Newest first: an older one's Later does not count a newer dropped
	// one, whose chunk is gone by then.
	slices.SortFunc(dropped, func(a, b droppedEntry) int { return cmp.Compare(b.Seq, a.Seq) })
	for _, d := range dropped {
		i, ok := at[d.Seq]
		if !ok {
			continue
		}
		keep[i], cut = false, true
		if m := s.log[i]; m.updateKind() == "user_message_chunk" {
			continue // the seq is on the message itself (a replayed one)
		}
		text, skip := strings.TrimSpace(d.Text), d.Later
		for j := max(wi, i); j >= 0 && text != ""; j-- {
			kind, t, ok := textChunkOf(s.log[j])
			if !keep[j] || !ok || kind != "user_message_chunk" || strings.TrimSpace(t) != text {
				continue
			}
			if skip > 0 {
				skip--
				continue
			}
			keep[j] = false
			for k := j + 1; k < len(s.log) && s.log[k].updateKind() == "user_message_chunk"; k++ {
				if _, _, isText := textChunkOf(s.log[k]); isText {
					break // the next message
				}
				keep[k] = false
			}
			break
		}
	}
	if !cut {
		return false
	}
	log, sizes, seqs, n := s.log[:0:0], s.logSizes[:0:0], s.logSeqs[:0:0], 0
	for i, k := range keep {
		if k {
			log, sizes, seqs = append(log, s.log[i]), append(sizes, s.logSizes[i]), append(seqs, s.logSeqs[i])
			n += s.logSizes[i]
		}
	}
	s.log, s.logSizes, s.logSeqs, s.logBytes = log, sizes, seqs, n
	return true
}

// cutLog cuts the log file at path to end and opens it for appending.
func cutLog(path string, end int64, logf func(string, ...any)) (*logFile, error) {
	if err := os.Truncate(path, end); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		return nil, err
	}
	return newLogFile(path, f, logf), nil
}

// keepSaved starts s's log as the restore's saved log's first n entries
// (n-1 is W's), their seqs kept: the replay is appended after them. The
// background track is the read's as of W (savedLog.bgAtW); the side bar
// seeds from the log (sideSeed).
func (s *session) keepSaved(n int) {
	saved := s.restoring.saved
	s.bg = saved.bgAtW.clone()
	s.log = append([]msg(nil), saved.log[:n]...)
	s.logSizes = append([]int(nil), saved.sizes[:n]...)
	s.logSeqs = append([]int64(nil), saved.seqs[:n]...)
	s.logBytes = 0
	for _, z := range s.logSizes {
		s.logBytes += z
	}
	s.nextSeq = saved.seqs[n-1] + 1
}

// dropSaved takes keepSaved's first n entries off s's log again: the
// agent replayed the whole conversation, which is the log. The
// background track starts over from the replay.
func (s *session) dropSaved(n int) {
	s.bg = bgTrack{}
	now := time.Now()
	s.log, s.logSizes, s.logSeqs = s.log[n:], s.logSizes[n:], s.logSeqs[n:]
	s.logBytes = 0
	for i, z := range s.logSizes {
		s.logBytes += z
		s.bg.apply(s.log[i], now)
	}
}

// withLoadAfter is session/load m asking for the record's entries after
// seq, at most max (the bridge's _meta, internal/acp loadafter.go).
func withLoadAfter(m msg, seq uint64, max int) msg {
	var p map[string]json.RawMessage
	if json.Unmarshal(m.get("params"), &p) != nil || p == nil {
		p = map[string]json.RawMessage{}
	}
	var meta map[string]json.RawMessage
	if json.Unmarshal(p["_meta"], &meta) != nil || meta == nil {
		meta = map[string]json.RawMessage{}
	}
	meta[afterSeqKey], _ = json.Marshal(seq)
	meta[afterMaxKey], _ = json.Marshal(max)
	return setIn(m, "params", p, "_meta", meta)
}

// samePin says two pins name the same install.
func samePin(a, b *agentPin) bool {
	ja, _ := json.Marshal(a)
	jb, _ := json.Marshal(b)
	return bytes.Equal(ja, jb)
}

// appendLog keeps s's file as the saved log's up to W's line and appends
// the replay (s.log past the kept entries): no whole-file rewrite. A
// file that cannot be cut is written afresh.
func (a *Agent) appendLog(s *session, saved *savedLog) {
	if !a.logs.on() {
		return
	}
	s.disk.close()
	s.disk = nil
	keep := saved.wAt + 1
	lf, err := cutLog(a.logs.path(s.id), saved.ends[saved.wAt], a.logf)
	if err != nil {
		a.logf("dun-acp: %s: session %s's log: %v; written afresh", a.Name, s.id, err)
		a.startLog(s)
		return
	}
	lf.entries, lf.bytes = keep, saved.ends[saved.wAt]
	for _, m := range s.log[keep:] {
		if err := lf.add(m.bytes()); err != nil {
			lf.close()
			a.logf("dun-acp: %s: session %s's log: %v; written afresh", a.Name, s.id, err)
			a.startLog(s)
			return
		}
	}
	s.disk = lf
}
