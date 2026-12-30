package harness

// items.go — dund's work items in a pull engine (docs/sessions.md "The
// queue"; docs/notes/work-queue-pull.md). The ledger is the session's
// record: an item's id is on the line of the entry it became, in the same
// write ("dunItems"), or on a mark line when it became none (CommitItems).
// The engine drops an id the ledger has, and names the newest in its Next.
// One write per commit: a crash before it hands the item again, after it
// the next engine's first Next names it. The transcript is written before
// the record (enterAppendLocked), no fsync: a crash between them leaves
// the entry without its id, so the item is handed and run again (a
// duplicate), never lost.

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"

	"github.com/iodesystems/agentkit/agent"
)

// withItems is an entry's record line with "dunItems" spliced in (none:
// line as is).
func withItems(line []byte, items []string) []byte {
	if len(items) == 0 || len(line) < 2 || line[len(line)-1] != '}' {
		return line
	}
	ids, _ := json.Marshal(items)
	out := make([]byte, 0, len(line)+len(ids)+13)
	out = append(out, line[:len(line)-1]...)
	if !bytes.HasSuffix(out, []byte("{")) {
		out = append(out, ',')
	}
	out = append(out, `"dunItems":`...)
	out = append(out, ids...)
	return append(out, '}')
}

// itemsOf is an entry line's "dunItems".
func itemsOf(line []byte) []string {
	if !bytes.Contains(line, []byte(`"dunItems"`)) {
		return nil
	}
	var x struct {
		Items []string `json:"dunItems"`
	}
	_ = json.Unmarshal(line, &x)
	return x.Items
}

// noteItemsLocked adds committed ids to the ledger. Caller holds mu.
func (s *sessionStore) noteItemsLocked(items []string) {
	if len(items) == 0 {
		return
	}
	if s.ledger == nil {
		s.ledger = map[string]bool{}
	}
	for _, id := range items {
		if id != "" {
			s.ledger[id] = true
			s.lastItem = id
			s.itemsOut = append(s.itemsOut, id)
		}
	}
}

// itemsDone tells onItems the ids committed since the last call. Called
// outside mu, by each path that may commit one.
func (s *sessionStore) itemsDone() {
	s.mu.Lock()
	out, fn := s.itemsOut, s.onItems
	s.itemsOut = nil
	s.mu.Unlock()
	if len(out) > 0 && fn != nil {
		fn(out)
	}
}

// markItems commits ids that became no entry: a mark line each.
func (s *sessionStore) markItems(ids []string) {
	s.mu.Lock()
	for _, id := range ids {
		if id == "" || s.ledger[id] {
			continue
		}
		s.markLocked(recordMark{Mark: markItem, Item: id})
		s.noteItemsLocked([]string{id})
	}
	s.mu.Unlock()
	s.itemsDone()
}

// ItemCommitted: the ledger has work item id.
func (h *Harness) ItemCommitted(id string) bool {
	h.store.mu.Lock()
	defer h.store.mu.Unlock()
	return h.store.ledger[id]
}

// LastItem is the newest work item the ledger has ("" none).
func (h *Harness) LastItem() string {
	h.store.mu.Lock()
	defer h.store.mu.Unlock()
	return h.store.lastItem
}

// SetOnItems sets what hears the work items committed, after each write.
func (h *Harness) SetOnItems(fn func(ids []string)) {
	h.store.mu.Lock()
	h.store.onItems = fn
	h.store.mu.Unlock()
}

// CommitItems commits work items whose content became no entry: a
// control done, a step's report the check sent back, a critic's verdict.
func (h *Harness) CommitItems(ids ...string) { h.store.markItems(ids) }

// CarryOnCall notes that the result of call id, still to be written,
// carries ids: its record line commits them (an answer's item, for the
// ask_user call it answers).
func (h *Harness) CarryOnCall(call string, ids ...string) { h.store.carryOnCall(call, ids) }

type itemKey struct{}

// WithItem is ctx carrying work item id: the user entry AskAs writes is it.
func WithItem(ctx context.Context, id string) context.Context {
	if id == "" {
		return ctx
	}
	return context.WithValue(ctx, itemKey{}, id)
}

// ItemOf is the work item ctx carries ("" none).
func ItemOf(ctx context.Context) string {
	id, _ := ctx.Value(itemKey{}).(string)
	return id
}

func itemFrom(ctx context.Context) []string {
	if id, _ := ctx.Value(itemKey{}).(string); id != "" {
		return []string{id}
	}
	return nil
}

// itemsCall is the work items a tool result carries (liftQueued): its
// entry is them (Append). Caller holds mu.
func (s *sessionStore) itemsForCallLocked(e agent.Entry) []string {
	if e.Kind != agent.KindToolResult || s.callItems == nil {
		return nil
	}
	ids := s.callItems[e.ToolCallID]
	delete(s.callItems, e.ToolCallID)
	return ids
}

// carryOnCall notes that the result of call id carries items.
func (s *sessionStore) carryOnCall(call string, items []string) {
	if len(items) == 0 {
		return
	}
	s.mu.Lock()
	if s.callItems == nil {
		s.callItems = map[string][]string{}
	}
	s.callItems[call] = append(s.callItems[call], items...)
	s.mu.Unlock()
}

// carries: a tool call's result to come carries work item id.
func (s *sessionStore) carries(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, ids := range s.callItems {
		if slices.Contains(ids, id) {
			return true
		}
	}
	return false
}

// itemList is item as a list ("" none).
func itemList(item string) []string {
	if item == "" {
		return nil
	}
	return []string{item}
}

// CommitLoose commits work item id ("" none) unless it is committed or
// something carries it still: a queued message, or a tool call's result
// to come. A turn's own item, at the turn's end.
func (h *Harness) CommitLoose(id string) {
	if id == "" || h.ItemCommitted(id) || h.itemCarried(id) {
		return
	}
	h.CommitItems(id)
}

// itemCarried: a queued message or a call's result to come carries id.
func (h *Harness) itemCarried(id string) bool {
	h.noteMu.Lock()
	for _, q := range h.queue {
		if slices.Contains(q.items, id) {
			h.noteMu.Unlock()
			return true
		}
	}
	h.noteMu.Unlock()
	return h.store.carries(id)
}
