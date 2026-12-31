package harness

// received.go — the person's message, received before its entry
// (docs/dun-acp.md "The incremental load", the person's message is
// received first). A turn takes the message, then runs CompleteAsk,
// Rephrase and AskAs's preparation (the turn's block, asides, healed
// results), and only then writes the entry, whose text may be a rewrite:
// the transcript is the model's input and keeps only that. The record
// takes the message first, as a received mark with the person's words
// under the message's id. The model never reads the record. The echo
// goes from the mark's write, with its seq, in record order (the commit
// queue, as an entry's event).

import "github.com/iodesystems/agentkit/agent"

// kindReceived is a received mark as the commit queue carries it to the
// after-write hook (recorded): never an entry of the store.
const kindReceived agent.EntryKind = "dun-received"

// Received writes the person's message id, text their words, to the
// record as received, and sends its echo from the write (OnRecorded). A
// [loop] firing's bracket is in dunctl's words (loopText), as AskAs
// writes its entry: the echo and both history reads show that. It
// reports false when it sent none (no record, no hook): the caller echoes
// the message itself.
func (h *Harness) Received(id, text string) bool {
	if textOrigin(text) == originUserSet {
		text = loopText(text)
	}
	return h.store.received(id, text)
}

// received is Received on the store.
func (s *sessionStore) received(id, text string) bool {
	s.mu.Lock()
	if s.rec == nil || s.onCommit == nil {
		s.mu.Unlock()
		return false
	}
	seq := s.markLocked(recordMark{Mark: markReceived, Entry: id, Text: text})
	if s.receivedIDs == nil {
		s.receivedIDs = map[string]bool{}
	}
	s.receivedIDs[id] = true
	s.queueCommitLocked(agent.Entry{ID: id, Kind: kindReceived, Content: text}, seq)
	s.mu.Unlock()
	s.deliverCommits()
	return seq > 0
}
