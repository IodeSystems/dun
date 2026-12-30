package acpgw

// What runs in a session the gateway holds, for the desk's Background
// section (background.go; docs/desk-sections.md "Background"): its tool
// calls under way, each from when the gateway saw it start, and its
// background jobs as the agent last listed them (dun's
// session_info_update _meta.dun.jobs; docs/acp.md "Background jobs").
// Applied to each message the session records, as sideTrack is; a turn's
// end ends its calls (an agent that never said a call ended has ended it
// with its turn).

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"time"
)

// bgCall is a running tool call.
type bgCall struct {
	ID      string
	Name    string // the tool's name, when the agent says it (dun's)
	Title   string
	Kind    string // ACP's: read, edit, execute, …
	Args    string // the command, else the input as compact JSON, on one line, clipped
	Sub     bool   // a sub-agent's call (rawInput.subagent_type)
	Started time.Time
}

// bgJobRow is one row of _meta.dun.jobs (internal/acp jobs.go jobMeta).
type bgJobRow struct {
	ID      int    `json:"id"`
	Cmd     string `json:"cmd"`
	State   string `json:"state"`
	Started string `json:"started"`
	Owner   string `json:"owner"`
	Step    string `json:"step,omitempty"`
}

// bgArgsMax clips a call's arguments' summary, in bytes.
const bgArgsMax = 300

type bgTrack struct {
	calls map[string]*bgCall // by tool call id
	jobs  []bgJobRow         // the last list; nil none said
}

// bgFold is the background track of a log read, folded without decoding
// what does not count at its end (logs.read, docs/dun-acp.md "The
// incremental load"): the messages of each call still open, and the last
// jobs list. A call's end (its id and status, walked, not decoded) drops
// its messages; a turn's end drops them all. track applies what is left.
type bgFold struct {
	open map[string][]msg // by tool call id, in order
	ids  []string         // open's keys, in the order they opened
	jobs msg              // the last session_info_update that may carry jobs
}

func (f *bgFold) add(m msg) {
	if m.method() == notePromptDone {
		f.open, f.ids = nil, nil
		return
	}
	jobs := m.raw == nil || bytes.Contains(m.raw, jobsKey)
	if !m.mayBeUpdate("tool_call") && !(jobs && m.mayBeUpdate("session_info_update")) {
		return // text, a seq line: not walked
	}
	c := m.at != nil
	u := objectField(m.get("params"), "update", c)
	switch stringOf(objectField(u, "sessionUpdate", c)) {
	case "session_info_update":
		if j := objectField(objectField(objectField(u, "_meta", c), "dun", c), "jobs", c); jobs && j != nil && string(j) != "null" {
			f.jobs = m // apply takes the list; a null it skips
		}
	case "tool_call", "tool_call_update":
		id := stringOf(objectField(u, "toolCallId", c))
		if id == "" {
			return
		}
		if st := stringOf(objectField(u, "status", c)); st == "completed" || st == "failed" {
			if _, ok := f.open[id]; ok {
				delete(f.open, id)
				f.ids = slices.DeleteFunc(f.ids, func(x string) bool { return x == id })
			}
			return
		}
		if f.open == nil {
			f.open = map[string][]msg{}
		}
		if _, ok := f.open[id]; !ok {
			f.ids = append(f.ids, id)
		}
		f.open[id] = append(f.open[id], m)
	}
}

var jobsKey = []byte(`"jobs"`)

// clone is f with its own map and lists.
func (f bgFold) clone() bgFold {
	c := bgFold{ids: slices.Clone(f.ids), jobs: f.jobs}
	if len(f.open) > 0 {
		c.open = make(map[string][]msg, len(f.open))
		for k, v := range f.open {
			c.open[k] = slices.Clone(v)
		}
	}
	return c
}

// track is the background track f folds: its messages applied, at now.
func (f bgFold) track(now time.Time) bgTrack {
	var t bgTrack
	if !f.jobs.isNil() {
		t.apply(f.jobs, now)
	}
	for _, id := range f.ids {
		for _, m := range f.open[id] {
			t.apply(m, now)
		}
	}
	return t
}

// clone is t with its own calls: apply changes a call in place.
func (t bgTrack) clone() bgTrack {
	c := bgTrack{jobs: t.jobs} // apply replaces jobs whole
	if len(t.calls) > 0 {
		c.calls = make(map[string]*bgCall, len(t.calls))
		for k, v := range t.calls {
			cv := *v
			c.calls[k] = &cv
		}
	}
	return c
}

// apply takes one of the session's messages, seen at now.
func (t *bgTrack) apply(m msg, now time.Time) {
	switch m.method() {
	case notePromptDone:
		t.calls = nil
		return
	case "session/update":
	default:
		return
	}
	if !m.mayBeUpdate("session_info_update", "tool_call") {
		return // text, mostly: not decoded
	}
	switch m.updateKind() {
	case "session_info_update", "tool_call", "tool_call_update":
	default:
		return
	}
	var p struct {
		Update struct {
			Kind       string          `json:"sessionUpdate"`
			ToolCallID string          `json:"toolCallId"`
			Title      *string         `json:"title"`
			ToolKind   string          `json:"kind"`
			Name       string          `json:"name"`
			Status     string          `json:"status"`
			RawInput   json.RawMessage `json:"rawInput"`
			Meta       struct {
				Dun *struct {
					Jobs *[]bgJobRow `json:"jobs"`
				} `json:"dun"`
			} `json:"_meta"`
		} `json:"update"`
	}
	if json.Unmarshal(m.get("params"), &p) != nil {
		return
	}
	u := p.Update
	switch u.Kind {
	case "session_info_update":
		if u.Meta.Dun != nil && u.Meta.Dun.Jobs != nil {
			t.jobs = *u.Meta.Dun.Jobs
		}
	case "tool_call", "tool_call_update":
		if u.ToolCallID == "" {
			return
		}
		if u.Status == "completed" || u.Status == "failed" {
			delete(t.calls, u.ToolCallID)
			return
		}
		c := t.calls[u.ToolCallID]
		if c == nil {
			if u.Kind == "tool_call_update" && u.Status != "in_progress" && u.Status != "pending" {
				return // an update of a call not seen to start, that says nothing of running
			}
			if t.calls == nil {
				t.calls = map[string]*bgCall{}
			}
			c = &bgCall{ID: u.ToolCallID, Started: now}
			t.calls[u.ToolCallID] = c
		}
		if u.Title != nil {
			c.Title = oneLine(*u.Title, 200)
		}
		if u.ToolKind != "" {
			c.Kind = u.ToolKind
		}
		if u.Name != "" {
			c.Name = u.Name
		}
		if len(u.RawInput) > 0 && string(u.RawInput) != "null" {
			c.Args, c.Sub = argsSummary(u.RawInput)
		}
	}
}

// argsSummary is a call's input on one line: its command when it has one,
// else its JSON; and whether it starts a sub-agent.
func argsSummary(raw json.RawMessage) (string, bool) {
	var in map[string]any
	if json.Unmarshal(raw, &in) != nil {
		return oneLine(string(raw), bgArgsMax), false
	}
	_, sub := in["subagent_type"].(string)
	if c, ok := in["command"].(string); ok && strings.TrimSpace(c) != "" {
		return oneLine(c, bgArgsMax), sub
	}
	if sub {
		for _, k := range []string{"title_for_user", "description", "prompt"} {
			if v, ok := in[k].(string); ok && strings.TrimSpace(v) != "" {
				return oneLine(v, bgArgsMax), true
			}
		}
	}
	b, _ := json.Marshal(in)
	return oneLine(string(b), bgArgsMax), sub
}
