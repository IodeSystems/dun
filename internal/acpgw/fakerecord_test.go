package acpgw

import (
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
)

// fakeRecordEnv names a file that stands in for dun's record
// (recordseq_test.go): the fake says in initialize that it loads by
// record seq; "rec ID" runs "call ID" with the person's message and
// appends ID to the file, its line number its record seq, sent after the
// turn's updates as the bridge sends it; a line "drop N" says entry N was
// dropped since. A session/load with _meta dun/afterSeq W that the file
// has replays the entries after W and answers W (and the drops at or
// below it); any other load replays them all and says nothing.
const fakeRecordEnv = "ACPGW_FAKE_RECORD"

func fakeRecordCaps(caps map[string]any) map[string]any {
	if os.Getenv(fakeRecordEnv) == "" {
		return caps
	}
	caps["loadSession"] = true
	meta, _ := caps["_meta"].(map[string]any)
	if meta == nil {
		meta = map[string]any{}
	}
	meta[loadAfterCapKey] = true
	caps["_meta"] = meta
	return caps
}

// fakeRecordLines are the record's entries (ids, by seq from 1) and its
// drops.
func fakeRecordLines() (ids []string, drops []uint64) {
	b, _ := os.ReadFile(os.Getenv(fakeRecordEnv))
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if n, ok := strings.CutPrefix(l, "drop "); ok {
			d, _ := strconv.ParseUint(n, 10, 64)
			drops = append(drops, d)
		} else if l != "" {
			ids = append(ids, l)
		}
	}
	return ids, drops
}

// fakeRecordEntry sends entry seq (id cid) as the bridge does: its
// updates, then its record seq. A replay has the person's message; live,
// the gateway logs the desk's prompt itself.
func fakeRecordEntry(send func(map[string]any), sid, cid string, seq int, replay bool) {
	user := ""
	if replay {
		user = "rec " + cid
	}
	fakeOneCall(send, sid, user, cid)
	send(map[string]any{"method": "session/update", "params": map[string]any{"sessionId": sid, "update": map[string]any{
		"sessionUpdate": "session_info_update", "_meta": map[string]any{recordSeqKey: seq}}}})
}

func fakeRecordPrompt(send func(map[string]any), id json.RawMessage, sid, text string) bool {
	cid, ok := strings.CutPrefix(text, "rec ")
	if !ok || os.Getenv(fakeRecordEnv) == "" {
		return false
	}
	f, err := os.OpenFile(os.Getenv(fakeRecordEnv), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err == nil {
		fmt.Fprintln(f, cid)
		f.Close()
	}
	ids, _ := fakeRecordLines()
	fakeRecordEntry(send, sid, cid, len(ids), false)
	send(map[string]any{"id": id, "result": map[string]any{"stopReason": "end_turn"}})
	return true
}

func fakeRecordLoad(send func(map[string]any), id json.RawMessage, sid string, params json.RawMessage) bool {
	if os.Getenv(fakeRecordEnv) == "" {
		return false
	}
	var p struct {
		Meta struct {
			After uint64 `json:"dun/afterSeq"`
			Max   int    `json:"dun/max"`
		} `json:"_meta"`
	}
	_ = json.Unmarshal(params, &p)
	ids, drops := fakeRecordLines()
	gone := map[int]bool{}
	for _, d := range drops {
		gone[int(d)] = true
	}
	after := int(p.Meta.After)
	part := after > 0 && after <= len(ids) && (p.Meta.Max == 0 || len(ids)-after <= p.Meta.Max)
	from := 0
	if part {
		from = after
	}
	for i := from; i < len(ids); i++ {
		if !gone[i+1] {
			fakeRecordEntry(send, sid, ids[i], i+1, true)
		}
	}
	res := map[string]any{"modes": map[string]any{"currentModeId": "code", "availableModes": []any{map[string]any{"id": "code", "name": "Code"}}}}
	if part {
		meta := map[string]any{afterSeqKey: after}
		var dropped []droppedEntry
		for _, d := range drops {
			if int(d) <= after {
				dropped = append(dropped, droppedEntry{Seq: d, Text: "rec " + ids[d-1]})
			}
		}
		if len(dropped) > 0 {
			meta[droppedKey] = dropped
		}
		res["_meta"] = meta
	}
	send(map[string]any{"id": id, "result": res})
	return true
}
