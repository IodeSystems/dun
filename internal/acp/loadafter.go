package acp

// loadafter.go — the incremental load and the order of record seqs
// (docs/dun-acp.md "The incremental load"). A session/load that carries
// _meta["dun/afterSeq"] (W) asks dund for the record's entries after W
// only; the answer says W back when dund gave them. An entry's seq goes
// on its own update (withRecordSeq), so the gateway's line that carries W
// is the entry's last.

import (
	"encoding/json"
	"slices"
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
	// promptKey names a prompt's lines in the gateway's log (on
	// session/prompt's _meta); messageKey is dun's id of a message the
	// bridge echoed; steeredKey is the client's id of a steering message
	// (dun/steeringId), which the gateway's steered lines carry as
	// dunacp/steered's id. One goes on the message's record seq line.
	promptKey  = "dun/prompt"
	messageKey = "dun/message"
	steeredKey = "dun/steered"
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
// record's entries after seq: the seq, and the dropped entries ({seq}).
// nil when it answered with the whole conversation.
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

// promptKeyOf is a session/prompt's promptKey, "" for none.
func promptKeyOf(m sdk.Meta) string {
	var k string
	_ = json.Unmarshal(m[promptKey], &k)
	return k
}

// jsonString is s as a JSON string.
func jsonString(s string) json.RawMessage {
	b, _ := json.Marshal(s)
	return b
}

// deliveredSeq sends a delivered message's record seq alone, naming its
// lines: the gateway's prompt (promptKey) when the message is one of this
// client's prompts with a key, else dun's id (messageKey, as its echo
// says). 0: none.
func (s *session) deliveredSeq(d *proto.Delivered, seq uint64) {
	if seq == 0 {
		return
	}
	u := recordSeqUpdate(seq)
	m, _ := u.SessionInfoUpdate.Meta.Value()
	for _, id := range append(slices.Clone(d.IDs), d.Entry) {
		if id == "" {
			continue
		}
		s.mu.Lock()
		key, steer := "", ""
		for _, p := range s.prompts {
			if p.id == id {
				key = p.key
				if p.steer {
					steer = p.steerID
				}
			}
		}
		s.mu.Unlock()
		switch {
		case key != "":
			m[promptKey] = jsonString(key)
		case steer != "":
			m[steeredKey] = jsonString(steer) // the gateway's steered lines name it (dunacp/steered id)
		default:
			m[messageKey] = jsonString(id)
		}
	}
	u.SessionInfoUpdate.Meta = sdk.PatchSet(m)
	s.update(u)
}

// recordSeq sends an entry's seq alone, for an entry whose own update
// carries none (a streamed reply, a delivered message). 0: none.
func (s *session) recordSeq(seq uint64) {
	if seq > 0 {
		s.update(recordSeqUpdate(seq))
	}
}
