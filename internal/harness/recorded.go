package harness

// recorded.go — an entry's event from the store's write (docs/dun-acp.md
// "The incremental load", R1). The store calls its after-write hook for
// each entry it writes to the record, after the write, in record order,
// with the entry's seq (deliverCommits). Config.OnRecorded gets the items
// the history makes of the entry (historyItemsSeq, one entry), so a live
// event and its replayed item come from one mapping.

import (
	"sync"

	"github.com/iodesystems/agentkit/agent"
)

// Recorded is an entry the record took, as Config.OnRecorded gets it.
type Recorded struct {
	Entry     agent.Entry
	RecordSeq uint64
	// Items are what the history makes of the entry: its reasoning's item
	// first when it has one. None for an entry the history shows nothing
	// of (an empty reply).
	Items []HistoryItem
	// End is a tool result's dispatch notes (withToolEvents): the shown
	// result, the time, the edits, the call as its tool ran it. nil when
	// the dispatch noted none (a result dun wrote itself).
	End *ToolEnd
	// Queued: a user entry was a queued message (flushQueued, or lifted
	// by a tool result): a delivery, which Delivered's ids name. CallID
	// is a lifted one's carrying call (deliverLifted), else "".
	Queued bool
	CallID string
	// Received: the entry is a received mark (received.go): the person's
	// message as the turn took it, its item the person's words.
	Received bool
}

// recordedState is what the hook needs between a call's dispatch and its
// result's write. mu orders the hook's calls with the dispatch's notes.
type recordedState struct {
	mu sync.Mutex
	// names is the live clientNames: a result is named by its call.
	names *clientNames
	// ends are the dispatch's notes by call id, from the dispatch's end
	// until the result's write takes them.
	ends map[string]ToolEnd
	// carried is a queued message's carrying call ("" for a turn's
	// input), by entry id, from its flush or deliverLifted until the
	// message's write takes it.
	carried map[string]string
}

// noteEnd keeps a call's dispatch notes for its result's write.
func (h *Harness) noteEnd(e ToolEnd) {
	r := &h.recd
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ends == nil {
		r.ends = map[string]ToolEnd{}
	}
	r.ends[e.CallID] = e
}

// noteCarried keeps the call whose result lifts queued message id; ""
// for a queued message a turn takes as its input.
func (h *Harness) noteCarried(id, callID string) {
	r := &h.recd
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.carried == nil {
		r.carried = map[string]string{}
	}
	r.carried[id] = callID
}

// recorded is the store's after-write hook: entry e is at record line
// seq. Called in record order, outside the store's lock.
func (h *Harness) recorded(e agent.Entry, seq uint64) {
	on := h.cfg.OnRecorded
	if on == nil {
		return
	}
	if e.Kind == kindReceived {
		on(Recorded{Entry: e, RecordSeq: seq, Received: true,
			Items: []HistoryItem{{Kind: "user", ID: e.ID, Content: e.Content, RecordSeq: seq}}})
		return
	}
	r := &h.recd
	r.mu.Lock()
	if r.names == nil {
		r.names = newClientNames("")
		r.names.ask = h.askClient // as the live call was named (withToolEvents)
	}
	r.names.plan, r.names.native = h.planPath(), h.show.nativeSet()
	out := Recorded{Entry: e, RecordSeq: seq,
		Items: historyItemsSeq([]agent.Entry{e}, r.names, map[string]uint64{recordKey(e.ID, string(e.Kind), e.CreatedAt): seq})}
	switch e.Kind {
	case agent.KindToolResult:
		if end, ok := r.ends[e.ToolCallID]; ok {
			delete(r.ends, e.ToolCallID)
			out.End = &end
		}
	case agent.KindUser:
		if c, ok := r.carried[e.ID]; ok {
			delete(r.carried, e.ID)
			out.Queued, out.CallID = true, c
		}
	}
	r.mu.Unlock()
	on(out)
}
