package acpgw

import "encoding/json"

// orphanEnd reports whether m is dun-acp's end of a call its turn left
// running (internal/acp orphans.go: a tool_call_update whose
// _meta.dun.ended is "turn"). A woken session's load drops the updates it
// replays, which the log already has; this one is not in the log (the
// call shows running there), so it goes through: before 2026-12-18 a
// woken bridge's end of such a call could be lost with the replay.
func orphanEnd(m msg) bool {
	var p struct {
		Update struct {
			Kind string `json:"sessionUpdate"`
			Meta struct {
				Dun struct {
					Ended string `json:"ended"`
				} `json:"dun"`
			} `json:"_meta"`
		} `json:"update"`
	}
	return json.Unmarshal(m.get("params"), &p) == nil && p.Update.Kind == "tool_call_update" && p.Update.Meta.Dun.Ended == "turn"
}
