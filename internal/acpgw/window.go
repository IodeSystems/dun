package acpgw

// window.go — windowed session fetches (docs/dun-acp.md "Session windows").
//
// A session/load replays the whole log: a 50k-entry session sends 50k
// messages over the wire before the desk shows anything, and the desk renders
// every one of them. A desk on the relay drains slower than the replay fills,
// which is how the endless reconnect loop started (fixed by the byte-bound
// queue, server.go connQueueBytes) — and even when it does not loop, it is
// slow.
//
// The fix: every log entry carries a sequence number; the desk asks for the
// newest window (and pages older ones by sequence), and the window's head
// carries a compacted snapshot of the session's state — the last plan, the
// title, the loop's note, a review's mark, a prompt in progress — so the desk
// reaches the final state from the snapshot plus one window, not the whole
// log. Chunks are coalesced: consecutive text chunks of one kind in a window
// become one entry.

import (
	"encoding/json"
	"strconv"
)

// The desk's window request: {"sessionId":…, "before": seq (optional: the
// newest window when absent), "count": entries (optional, windowEntries)}
// answered with the entries (as sent, coalesced), their seq range, whether
// older entries exist, and — for the newest window — the snapshot.
const methodSessionWindow = "_dun/session_window"

// The session/load _meta key that asks for the newest window instead of the
// whole replay: {"_dun/window": count}. The desk that sends it renders the
// window and pages older entries with _dun/session_window.
const windowMetaKey = "_dun/window"

// The note that tells the desk a windowed load's seq range: sent before the
// load's answer, so the desk knows what "older" means for paging.
const noteWindow = "_dunacp/window"

var (
	// windowEntries is the newest window's default size, coalesced.
	windowEntries = 400
	// maxWindowEntries bounds one request.
	maxWindowEntries = 5000
)

// windowResult is _dun/session_window's answer.
type windowResult struct {
	SessionID string `json:"sessionId"`
	// Entries are the window's messages as the desk would see them in a
	// replay, coalesced.
	Entries []msg `json:"entries"`
	// First and Last are the entries' seq range; First is 0 for an empty
	// window.
	First    int64 `json:"first"`
	Last     int64 `json:"last"`
	HasOlder bool  `json:"hasOlder"`
	// Snapshot is the newest window's head: the state the entries above it
	// would have folded to, as notes. Nil for an older page.
	Snapshot []msg `json:"snapshot,omitempty"`
	// Info is the session's session/new result less sessionId, for the
	// newest window (the desk's applyInfo).
	Info json.RawMessage `json:"info,omitempty"`
}

// sessionWindow answers the desk's _dun/session_window. a.mu is held.
func (a *Agent) sessionWindow(c peer, m msg) {
	sid := m.sessionID()
	s := a.sessions[sid]
	if s == nil || s.info == nil {
		c.send(errorResponse(m.f["id"], codeInvalidParams, "no session "+sid+" on "+a.Name))
		return
	}
	var p struct {
		Before int64 `json:"before"`
		Count  int   `json:"count"`
	}
	if len(m.f["params"]) > 0 {
		_ = json.Unmarshal(m.f["params"], &p)
	}
	if p.Count <= 0 {
		p.Count = windowEntries
	}
	if p.Count > maxWindowEntries {
		p.Count = maxWindowEntries
	}
	entries, first, last, hasOlder := s.windowEntries(p.Before, p.Count)
	res := windowResult{SessionID: sid, Entries: entries, First: first, Last: last, HasOlder: hasOlder}
	if p.Before <= 0 { // the newest window: the state the whole log folds to
		res.Snapshot = a.windowSnapshot(s)
		res.Info = s.info
	}
	c.send(response(m.f["id"], res))
}

// sendWindow sends the newest window's head to c: its coalesced entries,
// the snapshot (the state the whole log folds to, last, so its plan, title
// and prompt-in-progress outrank anything in the window), and the seq-range
// note. The load's result follows from the caller — a cold restore answers
// its result when the session is back (restore.go).
func (a *Agent) sendWindow(c peer, s *session, w int) {
	if w > maxWindowEntries {
		w = maxWindowEntries
	}
	entries, first, last, hasOlder := s.windowEntries(0, w)
	for _, e := range entries {
		c.send(e)
	}
	for _, e := range a.windowSnapshot(s) {
		c.send(e)
	}
	c.send(notification(noteWindow, map[string]any{"sessionId": s.id, "first": first, "last": last, "hasOlder": hasOlder}))
}

// windowEntries returns up to count coalesced entries: the newest window when
// before is 0, else the count entries below before's seq, with their seq
// range and whether older entries exist below the window.
func (s *session) windowEntries(before int64, count int) (msgs []msg, first, last int64, hasOlder bool) {
	n := len(s.log)
	if n == 0 {
		return nil, 0, 0, false
	}
	hi := n // exclusive end of the window's raw entries
	if before > 0 {
		// The entries below before's seq: the ring is in seq order.
		for hi > 0 && s.logSeqs[hi-1] >= before {
			hi--
		}
	}
	lo := hi - count
	if lo < 0 {
		lo = 0
	}
	hasOlder = lo > 0
	msgs = coalesceChunks(s.log[lo:hi])
	if hi > lo {
		first = s.logSeqs[lo]
		// The window's last raw entry's own seq, not a coalesced run's: the
		// page below starts under it.
		last = s.logSeqs[hi-1]
	}
	return msgs, first, last, hasOlder
}

// coalesceChunks merges consecutive text chunks of one kind into one entry:
// a long answer arrives as many small chunks, and the desk folds them into
// one item anyway (session.ts appends each chunk's text). Only pure-text
// chunks merge; a resource, image or any other update stands alone. The
// merged entry keeps the first chunk's position and the last chunk's shape.
func coalesceChunks(ms []msg) []msg {
	if len(ms) == 0 {
		return nil
	}
	out := make([]msg, 0, len(ms))
	for i := 0; i < len(ms); i++ {
		kind, text, ok := textChunkOf(ms[i])
		if !ok {
			out = append(out, ms[i])
			continue
		}
		// Merge while the next entries are chunks of the same kind.
		j := i + 1
		for j < len(ms) {
			k2, t2, ok2 := textChunkOf(ms[j])
			if !ok2 || k2 != kind {
				break
			}
			text += t2
			j++
		}
		if j == i+1 {
			out = append(out, ms[i])
			continue
		}
		out = append(out, mergedChunk(ms[i], kind, text))
		i = j - 1
	}
	return out
}

// textChunkOf is a pure-text message or thought chunk's kind and text, and false
// for anything else (a tool call, a plan, a resource block, a non-session
// notification).
func textChunkOf(m msg) (kind, text string, ok bool) {
	if m.method() != "session/update" {
		return "", "", false
	}
	var p struct {
		Update struct {
			Kind    string          `json:"sessionUpdate"`
			Content json.RawMessage `json:"content"`
		} `json:"update"`
	}
	if json.Unmarshal(m.f["params"], &p) != nil {
		return "", "", false
	}
	switch p.Update.Kind {
	case "agent_message_chunk", "agent_thought_chunk", "user_message_chunk":
	default:
		return "", "", false
	}
	var block struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(p.Update.Content, &block) != nil {
		return "", "", false
	}
	if block.Type != "" && block.Type != "text" {
		return "", "", false
	}
	return p.Update.Kind, block.Text, true
}

// mergedChunk is one chunk update carrying text: the first chunk's envelope
// (its id, meta, every other key) with the merged text as its content.
func mergedChunk(m msg, kind, text string) msg {
	raw := map[string]json.RawMessage{}
	_ = json.Unmarshal(m.f["params"], &raw)
	u := map[string]json.RawMessage{}
	_ = json.Unmarshal(raw["update"], &u)
	block, _ := json.Marshal(map[string]any{"type": "text", "text": text})
	u["content"] = block
	ub, _ := json.Marshal(u)
	raw["update"] = ub
	pb, err := json.Marshal(raw)
	if err != nil {
		return m
	}
	out := msg{f: fields{}}
	for k, v := range m.f {
		out.f[k] = v
	}
	out.f["params"] = pb
	return out
}

// windowSnapshot is the newest window's head: the state the log's entries
// above the window would have folded to, as the notes the desk applies. The
// last plan (a full replacement), the gateway's title, the loop's note and a
// review's mark — what replayExtras sends, without recording it again — and
// a prompt in progress. a.mu is held.
func (a *Agent) windowSnapshot(s *session) []msg {
	var out []msg
	// The last plan update in the log: plan entries replace the whole plan.
	for i := len(s.log) - 1; i >= 0; i-- {
		m := s.log[i]
		if m.method() != "session/update" {
			continue
		}
		var p struct {
			Update struct {
				Kind string `json:"sessionUpdate"`
			} `json:"update"`
		}
		if json.Unmarshal(m.f["params"], &p) == nil && p.Update.Kind == "plan" {
			out = append(out, m)
			break
		}
	}
	ms := a.gatewayTitle(s.id)
	if a.loopNote != nil {
		if n := a.loopNote(s.id); n.f != nil {
			ms = append(ms, n)
		}
	}
	if a.markOf != nil {
		if n := a.markOf(s.id); n.f != nil {
			ms = append(ms, n)
		}
	}
	out = append(out, ms...)
	if s.prompting {
		out = append(out, notification(notePromptStarted, map[string]string{"sessionId": s.id}))
	}
	return out
}

// windowMeta reads a request's _dun/window: the newest window's size, 0 when
// the desk asked for the whole replay.
func windowMeta(m msg) int {
	if len(m.f["_meta"]) == 0 {
		return 0
	}
	var meta map[string]json.RawMessage
	if json.Unmarshal(m.f["_meta"], &meta) != nil {
		return 0
	}
	v, ok := meta[windowMetaKey]
	if !ok {
		return 0
	}
	var n any
	if json.Unmarshal(v, &n) != nil {
		return 0
	}
	switch f := n.(type) {
	case float64:
		return int(f)
	case string:
		i, _ := strconv.Atoi(f)
		return i
	}
	return 0
}
