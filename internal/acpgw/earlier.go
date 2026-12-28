package acpgw

// The earlier conversation across a reload (docs/dun-acp.md "Long
// sessions", "Session logs as built"; Carl 2026-12-28: "Why can't I scroll
// back"). An agent that loads sessions (dun) replays its own store, and
// dun's store has only what its last compaction kept: the turns it folded
// are gone from it. The gateway's saved log recorded them live. So the log
// after a reload is the saved log up to the newest entry the replay also
// has, then the replay from that entry on: what the gateway saw stays, and
// what the agent did while the gateway was away comes from the replay.

import "encoding/json"

// keepEarlier puts the saved log's entries older than the agent's replay
// (s.log, just recorded) above it. The two are cut at one entry both have:
// the newest tool call of the saved log the replay has (by toolCallId),
// else its newest person's message the replay has (by text). With neither,
// the replay is the log, as before. Seqs are numbered again from 1: the
// file is started over after this (restored's startLog), and a desk asks
// its window afresh.
func (s *session) keepEarlier(saved []msg) {
	k, j, ok := spliceAt(saved, s.log)
	if !ok || k == 0 {
		return
	}
	joined := append(append([]msg{}, saved[:k]...), s.log[j:]...)
	s.log, s.logSizes, s.logSeqs, s.logBytes, s.nextSeq = nil, nil, nil, 0, 0
	for _, m := range joined {
		s.remember(m, len(m.bytes()))
	}
}

// spliceAt is where saved and replay meet: saved[:k] then replay[j:].
func spliceAt(saved, replay []msg) (k, j int, ok bool) {
	calls := map[string]int{}
	users := map[string]int{} // a message's text: its last place in the replay
	for i, m := range replay {
		if id := toolCallStart(m); id != "" {
			if _, seen := calls[id]; !seen {
				calls[id] = i
			}
		}
		if t, ok := userText(m); ok {
			users[t] = i
		}
	}
	for i := len(saved) - 1; i >= 0; i-- {
		if id := toolCallStart(saved[i]); id != "" {
			if r, ok := calls[id]; ok {
				return i, r, true
			}
		}
	}
	for i := len(saved) - 1; i >= 0; i-- {
		if t, ok := userText(saved[i]); ok {
			if r, ok := users[t]; ok {
				return i, r, true
			}
		}
	}
	return 0, 0, false
}

// toolCallStart is a tool_call update's toolCallId, "" for anything else.
func toolCallStart(m msg) string {
	if m.method() != "session/update" {
		return ""
	}
	var p struct {
		Update struct {
			Kind string `json:"sessionUpdate"`
			ID   string `json:"toolCallId"`
		} `json:"update"`
	}
	if json.Unmarshal(m["params"], &p) != nil || p.Update.Kind != "tool_call" {
		return ""
	}
	return p.Update.ID
}

// userText is a person's text message chunk's text.
func userText(m msg) (string, bool) {
	kind, text, ok := textChunkOf(m)
	if !ok || kind != "user_message_chunk" || text == "" {
		return "", false
	}
	return text, true
}
