package harness

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/agentkit/taskgraph"
)

// clearwork.go — what /clear asks about before it clears (USER 2026-11-24:
// "/clear should confirm with the user about background operations if
// running: stop, keep (new agent will be notified about them) — same with
// plan items"). Reset clears the conversation only: background jobs run on,
// and the asks and the plan are sidecars kept under the same session id. So
// the engine (cmd/dun clear.go) asks first, and does what the person chose
// with these: StopJobsForClear, DropOpenWork, or ClearKept to tell the new
// conversation what it carries over.

// ClearItem is one open ask or plan item /clear asks about.
type ClearItem struct {
	Kind  string // "ask", "node"
	ID    string // the ask's number, the node's id
	Title string
}

// ClearDroppedWhy is the reason an ask or plan node dropped by /clear gives.
const ClearDroppedWhy = "the conversation was cleared"

// ClearItems is the open plan nodes of the conversation current when
// called — the pre-clear one, as clearNow asks before Reset bumps the
// conversation id. The successor's plan is its own (plan.go), so
// after the bump this lists the successor's, not these. The fold's
// ask node is not one: it is the cleared conversation's, and Reset
// drops it.
func (h *Harness) ClearItems() []ClearItem {
	if h.isChild() {
		return nil
	}
	var out []ClearItem
	g, err := planStore{h}.View(context.Background())
	if err != nil {
		return out
	}
	for _, n := range g.Nodes {
		if planOpen(n) && !strings.Contains(n.Details, askTag) {
			out = append(out, ClearItem{Kind: "node", ID: n.ID, Title: n.Title})
		}
	}
	return out
}

// DropOpenWork drops what ClearItems lists: each open plan node, with
// why, in the conversation current when called. clearNow calls it
// before Reset bumps the conversation id, so the drop lands in the
// cleared conversation's own sidecar (plan.go) and leaves the
// successor's plan empty of its own accord — the successor is not
// offered these nodes whether they were kept or dropped.
func (h *Harness) DropOpenWork(why string) {
	if h.isChild() {
		return
	}
	dropped := 0
	err := h.planNow().store.Update(context.Background(), func(g *taskgraph.Graph) error {
		for _, n := range g.Nodes {
			if planOpen(n) && g.SetStatus(n.ID, taskgraph.Dropped, why) == nil {
				dropped++
			}
		}
		return nil
	})
	if err != nil {
		log.Printf("dun: clear: plan nodes not dropped: %v", err)
	}
	if dropped > 0 {
		h.planChanged()
	}
}

// StopJobsForClear kills every job still running without waiting for it,
// and mutes it first: its completion notice would land in the cleared
// conversation, about a job it never started. It returns how many it
// stopped. The jobs pane still shows each one end (finish pushes the list).
func (h *Harness) StopJobsForClear(by string) int {
	n := 0
	for _, j := range h.liveJobs() {
		j.mu.Lock()
		j.mon.Mute = true
		j.mu.Unlock()
		if j.kill(by) {
			n++
		}
	}
	return n
}

// holdChildReport files a sub-agent's report under the conversation that
// spawned it (subagent.conv), for a child that settled after that
// conversation was cleared. The successor is not offered it: it never
// entered the queue, so no lift, flush or wake carries it into the new
// conversation. It is kept in memory under its own conversation id, and
// appended to that conversation's cleared transcript when Reset moved one
// aside, so the report survives as part of the conversation that asked
// for it. Jobs kept over a clear are not held this way: their notices
// belong to the successor, as ClearKept says.
func (h *Harness) holdChildReport(conv string, num int, text string) {
	if conv == "" {
		return
	}
	h.noteMu.Lock()
	if h.heldReports == nil {
		h.heldReports = map[string][]string{}
	}
	h.heldReports[conv] = append(h.heldReports[conv], text)
	path := h.clearedFiles[conv]
	h.noteMu.Unlock()
	if path == "" {
		return
	}
	e, err := json.Marshal(agent.Entry{
		ID: uuid.New().String(), Kind: agent.KindNotification,
		Content: text, CreatedAt: time.Now().UnixNano(),
	})
	if err != nil {
		return
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY|os.O_CREATE, 0o600)
	if err != nil {
		return
	}
	_, _ = f.Write(append(e, '\n'))
	_ = f.Close()
}

// ReportsForConversation is the sub-agent reports held under conversation
// id: those whose child was spawned in that conversation and settled
// after a /clear moved the conversation aside. A conversation that is
// still live holds none here — its reports go through the queue as
// usual — so the successor of a clear is offered none of the cleared
// conversation's reports.
func (h *Harness) ReportsForConversation(id string) []string {
	if id == "" {
		return nil
	}
	h.noteMu.Lock()
	defer h.noteMu.Unlock()
	return append([]string(nil), h.heldReports[id]...)
}

// ClearKept tells the cleared conversation what it carries over from the
// one before: the jobs still running (their notices arrive later) and the
// open asks and plan items. An aside: it rides the first turn after the
// clear and wakes none. Nothing kept, nothing said.
func (h *Harness) ClearKept(jobs []JobInfo, items []ClearItem) {
	if text := ClearKeptNote(jobs, items); text != "" {
		h.fired(nudgeClearKept)
		h.AsideWith(text, AsideOpts{Key: "clear-kept", Tag: "clear"})
	}
}

// ClearKeptNote is ClearKept's text, "" with nothing kept.
func ClearKeptNote(jobs []JobInfo, items []ClearItem) string {
	if len(jobs) == 0 && len(items) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("[clear] The person cleared the conversation and kept these from before it.")
	if len(jobs) > 0 {
		b.WriteString("\nBackground jobs still running (each one's completion notice arrives here as usual):")
		for _, j := range jobs {
			fmt.Fprintf(&b, "\n- #%d `%s` (started %s)", j.ID, ShortCommand(j.Command, 80),
				time.Unix(j.Started, 0).Local().Format("15:04"))
		}
	}
	if len(items) > 0 {
		b.WriteString("\nOpen asks and plan items carried over (the [asks] and [plan] blocks have them):")
		for _, it := range items {
			fmt.Fprintf(&b, "\n- %s", ClearItemLine(it))
		}
	}
	return b.String()
}

// ClearItemLine is one item as a short line: "ask 2 fix the flaky test",
// "plan n4 write the docs".
func ClearItemLine(it ClearItem) string {
	switch it.Kind {
	case "node":
		return "plan " + it.ID + " " + it.Title
	}
	return it.Kind + " " + it.ID + " " + it.Title
}
