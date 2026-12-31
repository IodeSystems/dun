package acp

// loadafter.go — the incremental load and the order of record seqs
// (docs/dun-acp.md "The incremental load"). A session/load that carries
// _meta["dun/afterSeq"] (W) asks dund for the record's entries after W
// only; the answer says W back when dund gave them. An entry's seq goes
// on its own update (withRecordSeq), so the gateway's line that carries W
// is the entry's last.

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

// recordSeq sends an entry's seq alone, for an entry whose own update
// carries none (a streamed reply, a delivered message). 0: none.
func (s *session) recordSeq(seq uint64) {
	if seq > 0 {
		s.update(recordSeqUpdate(seq))
	}
}
