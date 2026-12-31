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
	"encoding/json"
	"os"
	"strconv"
	"time"
)

// The _meta keys (internal/acp loadafter.go).
const (
	recordSeqKey    = "dun/recordSeq"
	loadAfterCapKey = "dun/loadAfterSeq"
	afterSeqKey     = "dun/afterSeq"
	afterMaxKey     = "dun/max"
	droppedKey      = "dun/dropped"
	// promptKey names a prompt the gateway sent: on session/prompt's
	// _meta and on each user chunk it logged of it; the bridge says it
	// again on the message's record seq line. messageKey is dun's id of
	// a message from elsewhere: on the bridge's echo and on its seq line.
	promptKey  = "dun/prompt"
	messageKey = "dun/message"
	// steeredKey on a seq line is a steering message's desk id: its lines
	// are the user chunks whose metaSteered id it is (logSteered).
	steeredKey = "dun/steered"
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
// its record seq.
type droppedEntry struct {
	Seq uint64 `json:"seq"`
}

// withTombstones removes from log the entries in dropped, and reports
// whether it removed any. A dropped entry is a person's message the
// engine gave back (dropEntry), named by its record seq: what goes is
// the line that carries the seq and the user chunks that line names
// (promptKey: the gateway's own lines of the prompt; messageKey: the
// bridge's echo of a message from elsewhere; steeredKey: a steering
// message's lines, by their dunacp/steered id). A replayed message carries
// its seq itself. A seq the log no longer has is no change. No text
// match (docs/dun-acp.md "The incremental load", R4).
func (s *session) withTombstones(dropped []droppedEntry) bool {
	if len(dropped) == 0 {
		return false
	}
	at := map[uint64]int{} // record seq: its line
	for i, m := range s.log {
		if seq, ok := recordSeqOf(m); ok {
			at[seq] = i
		}
	}
	keep := make([]bool, len(s.log))
	for i := range keep {
		keep[i] = true
	}
	cut := false
	for _, d := range dropped {
		i, ok := at[d.Seq]
		if !ok {
			continue
		}
		keep[i], cut = false, true
		if s.log[i].updateKind() == "user_message_chunk" {
			continue // the seq is on the message itself (a replayed one)
		}
		for _, k := range []string{promptKey, messageKey, steeredKey} {
			name := updateMeta(s.log[i], k)
			if name == "" {
				continue
			}
			for j := range i {
				if keep[j] && s.log[j].updateKind() == "user_message_chunk" && lineName(s.log[j], k) == name {
					keep[j] = false
				}
			}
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

// lineName is a user chunk's name under a seq line's key k: its
// metaSteered id for steeredKey, else its _meta[k].
func lineName(m msg, k string) string {
	if k != steeredKey {
		return updateMeta(m, k)
	}
	if m.raw != nil && !bytes.Contains(m.raw, []byte(`"`+metaSteered+`"`)) {
		return ""
	}
	c := m.at != nil
	return stringOf(objectField(objectField(objectField(objectField(m.get("params"), "update", c), "_meta", c), metaSteered, c), "id", c))
}

// updateMeta is the string at update._meta[key] of a session/update, ""
// for none.
func updateMeta(m msg, key string) string {
	if m.raw != nil && !bytes.Contains(m.raw, []byte(`"`+key+`"`)) {
		return ""
	}
	c := m.at != nil
	return stringOf(objectField(objectField(objectField(m.get("params"), "update", c), "_meta", c), key, c))
}

// withPromptKey puts key on a session/prompt's _meta (promptKey).
func withPromptKey(m msg, key string) msg {
	var p map[string]json.RawMessage
	if json.Unmarshal(m.get("params"), &p) != nil || p == nil {
		return m
	}
	var meta map[string]json.RawMessage
	_ = json.Unmarshal(p["_meta"], &meta)
	if meta == nil {
		meta = map[string]json.RawMessage{}
	}
	meta[promptKey], _ = json.Marshal(key)
	p["_meta"], _ = json.Marshal(meta)
	out := m.withID(m.get("id"))
	out.f["params"], _ = json.Marshal(p)
	return out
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
