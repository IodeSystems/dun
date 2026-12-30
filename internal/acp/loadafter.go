package acp

// loadafter.go — the incremental load and the order of record seqs
// (docs/dun-acp.md "The incremental load"). A session/load that carries
// _meta["dun/afterSeq"] (W) asks dund for the record's entries after W
// only; the answer says W back when dund gave them. A committed entry's
// seq goes out only after the entry's own update, so the gateway's line
// that carries W comes after every update of the entries up to W.

import (
	"encoding/json"
	"strconv"

	sdk "github.com/coder/acp-go-sdk"
	"github.com/iodesystems/dun/proto"
)

// The _meta keys of the incremental load: initialize's capability, and
// session/load's request and answer.
const (
	loadAfterCapKey = "dun/loadAfterSeq"
	afterSeqKey     = "dun/afterSeq"
	afterMaxKey     = "dun/max"
	droppedKey      = "dun/dropped"
)

var loadAfterCaps = sdk.Meta{loadAfterCapKey: json.RawMessage(`true`)}

// loadAfter is a session/load's ask: the record's entries after Seq, at
// most Max (0: dund's choice). The zero value: the whole conversation.
type loadAfter struct {
	Seq uint64
	Max int
}

// loadAfterOf reads a session/load's _meta.
func loadAfterOf(m sdk.Meta) loadAfter {
	var la loadAfter
	if raw, ok := m[afterSeqKey]; ok {
		_ = json.Unmarshal(raw, &la.Seq)
	}
	if raw, ok := m[afterMaxKey]; ok {
		_ = json.Unmarshal(raw, &la.Max)
	}
	return la
}

// loadAfterMeta is the answer's _meta for a load dund answered with the
// record's entries after seq: the seq, and the dropped entries ({seq,
// text}). nil when it answered with the whole conversation.
func loadAfterMeta(seq uint64, dropped []proto.DroppedEntry) sdk.Meta {
	if seq == 0 {
		return nil
	}
	m := sdk.Meta{afterSeqKey: json.RawMessage(strconv.FormatUint(seq, 10))}
	if len(dropped) > 0 {
		b, _ := json.Marshal(dropped)
		m[droppedKey] = b
	}
	return m
}

// heldCommit is a committed entry's seq waiting for the entry's update.
type heldCommit struct {
	wait string // waitsFor's key; "" for none
	seq  uint64
}

// commits orders record seqs after their entries' updates: held are the
// commits not sent yet, in record order; sent the entries whose update
// went out with no commit yet. Owned by the session's event loop.
type commits struct {
	held []heldCommit
	sent map[string]bool // kind + " " + id
}

// waitsFor is the key of the update a committed entry waits for, "" for
// an entry with none (it goes when those before it have).
func waitsFor(kind, id, callID string) string {
	switch kind {
	case "user", "assistant":
		if id != "" {
			return kind + " " + id
		}
	case "tool_call", "tool_result":
		if callID != "" {
			return kind + " " + callID
		}
	}
	return ""
}

// commit takes a committed event and returns the seqs to send now.
func (c *commits) commit(p *proto.Committed, seq uint64) []uint64 {
	k := waitsFor(p.Kind, p.ID, p.CallID)
	c.held = append(c.held, heldCommit{wait: k, seq: seq})
	return c.release()
}

// passed says an entry's update went out, and returns the seqs to send.
func (c *commits) passed(kind, id string) []uint64 {
	if id == "" {
		return nil
	}
	if c.sent == nil {
		c.sent = map[string]bool{}
	}
	c.sent[kind+" "+id] = true
	return c.release()
}

// release pops the held commits whose updates went out, in order.
func (c *commits) release() []uint64 {
	var out []uint64
	for len(c.held) > 0 {
		h := c.held[0]
		if h.wait != "" && !c.sent[h.wait] {
			break
		}
		delete(c.sent, h.wait)
		out = append(out, h.seq)
		c.held = c.held[1:]
	}
	return out
}

// flush returns every held seq: the turn ended (or a gap), so the
// entries' updates went out or never will.
func (c *commits) flush() []uint64 {
	out := make([]uint64, len(c.held))
	for i, h := range c.held {
		out[i] = h.seq
	}
	c.held, c.sent = nil, nil
	return out
}

// recordSeqs sends each seq as its update (recordSeqUpdate).
func (s *session) recordSeqs(seqs []uint64) {
	for _, seq := range seqs {
		s.update(recordSeqUpdate(seq))
	}
}
