package proto

import "encoding/json"

// Watches and living artifacts (docs/sessions.md "Watches and artifacts";
// plansvc.Live). The desk reaches a dun session's through its gateway,
// which asks dund on its socket, as it does for plan_list: PlanLive
// carries one of the desk's operations on a plan's items, and PlanLived
// answers it. The gateway's own plans answer the same operations itself
// (plansvc.LiveOp, the one implementation).

func init() {
	command[PlanLive]("plan_live")
	event[PlanLived]("plan_lived")
}

// The operations of PlanLive.
const (
	LiveList       = "list"        // the plan's items
	LiveItem       = "item"        // one item
	LiveFile       = "file"        // an artifact's file
	LivePoke       = "poke"        // run it now
	LiveRuns       = "runs"        // its history, newest first
	LiveRun        = "run"         // one entry's output (N)
	LiveScript     = "script"      // its script: the file's text, or the inline command
	LiveEditScript = "edit_script" // set its script to Text
	LivePause      = "pause"       // pause (Paused) or resume it
	LiveRaw        = "raw"         // write a raw artifact's file (Text), from Version
)

// PlanLive is one desk operation on session Session's plan's item Key,
// by the person.
type PlanLive struct {
	Op      string `json:"op"`
	Session string `json:"plan"` // the plan's session: "session" is the envelope's key
	Key     string `json:"key,omitempty"`
	Text    string `json:"text,omitempty"`
	Version string `json:"version,omitempty"`
	Paused  bool   `json:"paused,omitempty"`
	N       int    `json:"n,omitempty"`
}

// PlanLived answers PlanLive: JSON for the operations that answer with a
// value, Data and Name (the file's, for its type) for file and run.
type PlanLived struct {
	JSON json.RawMessage `json:"json,omitempty"`
	Data []byte          `json:"data,omitempty"`
	Name string          `json:"name,omitempty"`
}

// PlanFieldCtl is the control "plan-field" dund sends a dun session's
// engine when the person edits a watch's or a render's command written
// inline in the plan (planfile.SetLivingField): the item, the field and
// its new value.
type PlanFieldCtl struct {
	Key   string `json:"key"`
	Field string `json:"field"`
	Value string `json:"value"`
}

// PlanDeadlineCtl is the control "plan-deadline" dund sends a dun
// session's engine when a step's deadline passes with on deadline:
// alternate, or the person chose its fallback (plansvc.SwitchToFallback):
// the step drops, its fallback opens, and the steps that needed the step
// need the fallback. The engine answers with the control's event, its
// Action this one (RID names the request) and its Message
// PlanDeadlineOK or PlanDeadlineRefused and the reason.
type PlanDeadlineCtl struct {
	Step     string `json:"step"`
	Fallback string `json:"fallback"`
	RID      string `json:"rid,omitempty"`
}

// The engine's answers to plan-deadline: the switch made, or refused (the
// reason follows).
const (
	PlanDeadlineOK      = "plan-deadline: ok: "
	PlanDeadlineRefused = "plan-deadline: refused: "
)
